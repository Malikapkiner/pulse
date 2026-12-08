package httpx_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"

	"pulse/internal/apperr"
	"pulse/internal/httpx"
)

const secret = "pq: relation devices does not exist"

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func newApp() *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: httpx.ErrorHandler})
	app.Use(httpx.RequestLogger())
	app.Use(recover.New(recover.Config{PanicHandler: httpx.PanicHandler}))

	app.Get("/ok", func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) })
	app.Get("/raw-error", func(c fiber.Ctx) error { return errors.New(secret) })
	app.Get("/internal", func(c fiber.Ctx) error { return apperr.Internal("load devices", errors.New(secret)) })
	app.Get("/panic", func(c fiber.Ctx) error { panic(secret) })
	app.Get("/invalid", func(c fiber.Ctx) error { return apperr.Invalid("invalid_input", "name is required") })
	app.Get("/not-found", func(c fiber.Ctx) error { return apperr.NotFound("device_not_found", "device not found") })
	app.Get("/conflict", func(c fiber.Ctx) error { return apperr.Conflict("name_taken", "name taken") })
	app.Get("/wrapped", func(c fiber.Ctx) error {
		return fmt.Errorf("service: %w", apperr.Conflict("device_limit_reached", "limit reached"))
	})
	return app
}

func do(t *testing.T, app *fiber.App, method, path string) (int, []byte) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(method, path, nil), fiber.TestConfig{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, body
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestErrorResponses(t *testing.T) {
	captureLogs(t)
	app := newApp()

	tests := []struct {
		name        string
		method      string
		path        string
		wantStatus  int
		wantCode    string
		wantMessage string
	}{
		{"invalid input", http.MethodGet, "/invalid", http.StatusBadRequest, "invalid_input", "name is required"},
		{"not found", http.MethodGet, "/not-found", http.StatusNotFound, "device_not_found", "device not found"},
		{"conflict", http.MethodGet, "/conflict", http.StatusConflict, "name_taken", "name taken"},
		{"wrapped app error", http.MethodGet, "/wrapped", http.StatusConflict, "device_limit_reached", "limit reached"},
		{"unexpected error", http.MethodGet, "/raw-error", http.StatusInternalServerError, "internal_error", "internal server error"},
		{"internal app error", http.MethodGet, "/internal", http.StatusInternalServerError, "internal_error", "internal server error"},
		{"panic", http.MethodGet, "/panic", http.StatusInternalServerError, "internal_error", "internal server error"},
		{"unknown route", http.MethodGet, "/does-not-exist", http.StatusNotFound, "not_found", ""},
		{"wrong method", http.MethodPost, "/ok", http.StatusMethodNotAllowed, "method_not_allowed", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, body := do(t, app, tc.method, tc.path)
			if status != tc.wantStatus {
				t.Errorf("status = %d, want %d (body: %s)", status, tc.wantStatus, body)
			}

			var e errorBody
			if err := json.Unmarshal(body, &e); err != nil {
				t.Fatalf("body is not the error JSON shape: %q", body)
			}
			if e.Error.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", e.Error.Code, tc.wantCode)
			}
			if e.Error.Message == "" {
				t.Error("message is empty")
			}
			if tc.wantMessage != "" && e.Error.Message != tc.wantMessage {
				t.Errorf("message = %q, want %q", e.Error.Message, tc.wantMessage)
			}
			if strings.Contains(string(body), secret) {
				t.Errorf("response leaks internal error: %s", body)
			}
		})
	}
}

func TestPanicDoesNotStopServer(t *testing.T) {
	captureLogs(t)
	app := newApp()

	if status, _ := do(t, app, http.MethodGet, "/panic"); status != http.StatusInternalServerError {
		t.Fatalf("panic status = %d, want 500", status)
	}
	if status, _ := do(t, app, http.MethodGet, "/ok"); status != http.StatusOK {
		t.Fatalf("status after panic = %d, want 200", status)
	}
}

func TestRequestLogger(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantLevel  string
		wantError  bool
	}{
		{"success", http.MethodGet, "/ok", http.StatusOK, "INFO", false},
		{"client error", http.MethodGet, "/not-found", http.StatusNotFound, "WARN", true},
		{"server error", http.MethodGet, "/raw-error", http.StatusInternalServerError, "ERROR", true},
		{"panic", http.MethodGet, "/panic", http.StatusInternalServerError, "ERROR", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			app := newApp()

			do(t, app, tc.method, tc.path)

			var entry map[string]any
			if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
				t.Fatalf("expected one JSON log line, got %q", logs.String())
			}
			if entry["msg"] != "request" || entry["method"] != tc.method || entry["path"] != tc.path {
				t.Errorf("unexpected log entry: %v", entry)
			}
			if entry["level"] != tc.wantLevel {
				t.Errorf("level = %v, want %s", entry["level"], tc.wantLevel)
			}
			if got := int(entry["status"].(float64)); got != tc.wantStatus {
				t.Errorf("logged status = %d, want %d", got, tc.wantStatus)
			}
			if _, ok := entry["duration_ms"]; !ok {
				t.Error("missing duration_ms")
			}
			if _, hasErr := entry["error"]; hasErr != tc.wantError {
				t.Errorf("has error attr = %v, want %v", hasErr, tc.wantError)
			}
		})
	}
}

func TestRequestLogger_PanicLogIncludesStack(t *testing.T) {
	logs := captureLogs(t)
	app := newApp()

	do(t, app, http.MethodGet, "/panic")

	if !strings.Contains(logs.String(), secret) || !strings.Contains(logs.String(), "goroutine") {
		t.Errorf("panic log should contain the panic value and stack trace, got %s", logs.String())
	}
}
