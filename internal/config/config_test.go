package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const validConfig = `
server:
  port: 8080
database:
  host: localhost
  port: 5432
  user: admin
  password: secret
  name: pulse_db
  sslmode: disable
device:
  max_per_org: 7
  offline_after: 60s
  check_interval: 10s
`

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestLoad_Valid(t *testing.T) {
	cfg, err := Load(writeConfig(t, validConfig))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Device.MaxPerOrg != 7 {
		t.Errorf("max_per_org = %d, want 7", cfg.Device.MaxPerOrg)
	}
	if cfg.Device.OfflineAfter != 60*time.Second {
		t.Errorf("offline_after = %v, want 60s", cfg.Device.OfflineAfter)
	}
	if cfg.Device.CheckInterval != 10*time.Second {
		t.Errorf("check_interval = %v, want 10s", cfg.Device.CheckInterval)
	}
}

func TestLoad_InvalidMaxPerOrg(t *testing.T) {
	for _, value := range []string{"0", "-1"} {
		t.Run(value, func(t *testing.T) {
			content := strings.Replace(validConfig, "max_per_org: 7", "max_per_org: "+value, 1)
			_, err := Load(writeConfig(t, content))
			if err == nil || !strings.Contains(err.Error(), "device.max_per_org") {
				t.Fatalf("err = %v, want device.max_per_org error", err)
			}
		})
	}
}

func TestLoad_InvalidDeviceDurations(t *testing.T) {
	tests := []struct {
		name, old, new, field string
	}{
		{"zero offline_after", "offline_after: 60s", "offline_after: 0s", "device.offline_after"},
		{"negative offline_after", "offline_after: 60s", "offline_after: -5s", "device.offline_after"},
		{"missing offline_after", "  offline_after: 60s\n", "", "device.offline_after"},
		{"zero check_interval", "check_interval: 10s", "check_interval: 0s", "device.check_interval"},
		{"negative check_interval", "check_interval: 10s", "check_interval: -1s", "device.check_interval"},
		{"missing check_interval", "  check_interval: 10s\n", "", "device.check_interval"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			content := strings.Replace(validConfig, tc.old, tc.new, 1)
			_, err := Load(writeConfig(t, content))
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("err = %v, want %s error", err, tc.field)
			}
		})
	}
}

func TestLoad_ReportsAllMissingFields(t *testing.T) {
	_, err := Load(writeConfig(t, "server:\n  port: 0\n"))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, field := range []string{"server.port", "database.host", "database.port", "database.user", "database.name", "device.max_per_org", "device.offline_after", "device.check_interval"} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("error does not mention %s: %v", field, err)
		}
	}
}

func TestLoad_FileErrors(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yml")); err == nil {
		t.Error("missing file: expected error")
	}
	if _, err := Load(writeConfig(t, "server: [")); err == nil {
		t.Error("malformed yaml: expected error")
	}
}

func TestDSN_EscapesCredentials(t *testing.T) {
	d := DatabaseConfig{Host: "db", Port: 5432, User: "admin", Password: "p@ss:w/rd", Name: "pulse", SSLMode: "disable"}
	want := "postgres://admin:p%40ss%3Aw%2Frd@db:5432/pulse?sslmode=disable"
	if got := d.DSN(); got != want {
		t.Errorf("DSN = %q, want %q", got, want)
	}
}
