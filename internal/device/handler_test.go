package device

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"pulse/internal/httpx"
)

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func newTestApp(maxPerOrg int) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: httpx.ErrorHandler})
	NewHandler(newTestService(maxPerOrg)).Register(app)
	return app
}

func doRequest(t *testing.T, app *fiber.App, method, path, body string) (int, []byte) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, data
}

func devicesPath(orgID uuid.UUID) string {
	return "/orgs/" + orgID.String() + "/devices"
}

func devicePath(orgID, deviceID uuid.UUID) string {
	return devicesPath(orgID) + "/" + deviceID.String()
}

func createViaAPI(t *testing.T, app *fiber.App, orgID uuid.UUID, name string) deviceResponse {
	t.Helper()
	status, body := doRequest(t, app, http.MethodPost, devicesPath(orgID), `{"name":"`+name+`","platform":"linux"}`)
	if status != http.StatusCreated {
		t.Fatalf("create %q: status = %d, body = %s", name, status, body)
	}
	var d deviceResponse
	if err := json.Unmarshal(body, &d); err != nil {
		t.Fatalf("decode device: %v", err)
	}
	return d
}

func assertError(t *testing.T, status int, body []byte, wantStatus int, wantCode string) {
	t.Helper()
	if status != wantStatus {
		t.Errorf("status = %d, want %d (body: %s)", status, wantStatus, body)
	}
	var e errorBody
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("decode error body %q: %v", body, err)
	}
	if e.Error.Code != wantCode {
		t.Errorf("error code = %q, want %q", e.Error.Code, wantCode)
	}
	if e.Error.Message == "" {
		t.Error("error message is empty")
	}
}

func TestAPI_CreateResponse(t *testing.T) {
	resetDevices(t)
	app := newTestApp(testMaxPerOrg)

	status, body := doRequest(t, app, http.MethodPost, devicesPath(orgA), `{"name":"build-server-01","platform":"linux"}`)
	if status != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", status, body)
	}

	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, field := range []string{"id", "name", "platform", "status", "last_seen_at", "created_at"} {
		if _, ok := raw[field]; !ok {
			t.Errorf("response missing field %q", field)
		}
	}
	if raw["name"] != "build-server-01" || raw["platform"] != "linux" || raw["status"] != "offline" {
		t.Errorf("unexpected response: %s", body)
	}
	if raw["last_seen_at"] != nil {
		t.Errorf("last_seen_at = %v, want null", raw["last_seen_at"])
	}
}

func TestAPI_CreateErrors(t *testing.T) {
	resetDevices(t)
	app := newTestApp(testMaxPerOrg)
	createViaAPI(t, app, orgA, "taken")

	tests := []struct {
		name       string
		path       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{"invalid org id", "/orgs/not-a-uuid/devices", `{"name":"a","platform":"linux"}`, http.StatusBadRequest, "invalid_input"},
		{"malformed json", devicesPath(orgA), `{"name":`, http.StatusBadRequest, "invalid_input"},
		{"missing name", devicesPath(orgA), `{"platform":"linux"}`, http.StatusBadRequest, "invalid_input"},
		{"missing platform", devicesPath(orgA), `{"name":"a"}`, http.StatusBadRequest, "invalid_input"},
		{"unknown org", devicesPath(unknownOrg), `{"name":"a","platform":"linux"}`, http.StatusNotFound, "org_not_found"},
		{"duplicate name", devicesPath(orgA), `{"name":"TAKEN","platform":"linux"}`, http.StatusConflict, "name_taken"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, body := doRequest(t, app, http.MethodPost, tc.path, tc.body)
			assertError(t, status, body, tc.wantStatus, tc.wantCode)
		})
	}
}

func TestAPI_DeviceLimit(t *testing.T) {
	resetDevices(t)
	app := newTestApp(2)
	createViaAPI(t, app, orgA, "d1")
	createViaAPI(t, app, orgA, "d2")

	status, body := doRequest(t, app, http.MethodPost, devicesPath(orgA), `{"name":"d3","platform":"linux"}`)
	assertError(t, status, body, http.StatusConflict, "device_limit_reached")
}

func TestAPI_ListDevices(t *testing.T) {
	resetDevices(t)
	app := newTestApp(testMaxPerOrg)

	status, body := doRequest(t, app, http.MethodGet, devicesPath(orgA), "")
	if status != http.StatusOK || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("empty list: status = %d, body = %s, want 200 []", status, body)
	}

	createViaAPI(t, app, orgA, "a-1")
	createViaAPI(t, app, orgA, "a-2")
	createViaAPI(t, app, orgB, "b-1")

	status, body = doRequest(t, app, http.MethodGet, devicesPath(orgA), "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	var list []deviceResponse
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list) != 2 {
		t.Errorf("len = %d, want 2", len(list))
	}
}

func TestAPI_GetDevice(t *testing.T) {
	resetDevices(t)
	app := newTestApp(testMaxPerOrg)
	created := createViaAPI(t, app, orgA, "build-01")

	status, body := doRequest(t, app, http.MethodGet, devicePath(orgA, created.ID), "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", status, body)
	}
	var got deviceResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.ID != created.ID {
		t.Errorf("id = %s, want %s", got.ID, created.ID)
	}
}

func TestAPI_DeleteDevice(t *testing.T) {
	resetDevices(t)
	app := newTestApp(testMaxPerOrg)
	created := createViaAPI(t, app, orgA, "build-01")

	status, body := doRequest(t, app, http.MethodDelete, devicePath(orgA, created.ID), "")
	if status != http.StatusNoContent || len(body) != 0 {
		t.Fatalf("delete: status = %d, body = %s, want 204 with empty body", status, body)
	}

	status, body = doRequest(t, app, http.MethodGet, devicePath(orgA, created.ID), "")
	assertError(t, status, body, http.StatusNotFound, "device_not_found")
}

func TestAPI_Heartbeat(t *testing.T) {
	resetDevices(t)
	app := newTestApp(testMaxPerOrg)
	created := createViaAPI(t, app, orgA, "build-01")

	status, body := doRequest(t, app, http.MethodPost, devicePath(orgA, created.ID)+"/heartbeat", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", status, body)
	}
	var got deviceResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Status != StatusOnline || got.LastSeenAt == nil {
		t.Errorf("got status=%q last_seen_at=%v, want online with timestamp", got.Status, got.LastSeenAt)
	}
}

func TestAPI_DeviceRoutesErrors(t *testing.T) {
	resetDevices(t)
	app := newTestApp(testMaxPerOrg)
	other := createViaAPI(t, app, orgB, "b-1")

	paths := map[string]string{
		"get":       http.MethodGet,
		"delete":    http.MethodDelete,
		"heartbeat": http.MethodPost,
	}
	suffix := func(op string) string {
		if op == "heartbeat" {
			return "/heartbeat"
		}
		return ""
	}

	for op, method := range paths {
		t.Run(op+"/invalid org id", func(t *testing.T) {
			status, body := doRequest(t, app, method, "/orgs/bad/devices/"+uuid.NewString()+suffix(op), "")
			assertError(t, status, body, http.StatusBadRequest, "invalid_input")
		})
		t.Run(op+"/invalid device id", func(t *testing.T) {
			status, body := doRequest(t, app, method, devicesPath(orgA)+"/bad"+suffix(op), "")
			assertError(t, status, body, http.StatusBadRequest, "invalid_input")
		})
		t.Run(op+"/unknown device", func(t *testing.T) {
			status, body := doRequest(t, app, method, devicePath(orgA, uuid.New())+suffix(op), "")
			assertError(t, status, body, http.StatusNotFound, "device_not_found")
		})
		t.Run(op+"/device of another org", func(t *testing.T) {
			status, body := doRequest(t, app, method, devicePath(orgA, other.ID)+suffix(op), "")
			assertError(t, status, body, http.StatusNotFound, "device_not_found")
		})
	}
}
