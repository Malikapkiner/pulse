package device

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"pulse/internal/apperr"
)

func TestCreate_NewDeviceStartsOffline(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)

	d := mustCreate(t, svc, orgA, "build-01")

	if d.ID == uuid.Nil {
		t.Error("expected generated ID")
	}
	if d.OrgID != orgA || d.Name != "build-01" || d.Platform != "linux" {
		t.Errorf("unexpected device fields: %+v", d)
	}
	if d.Status != StatusOffline {
		t.Errorf("status = %q, want %q", d.Status, StatusOffline)
	}
	if d.LastSeenAt != nil {
		t.Errorf("last_seen_at = %v, want nil", d.LastSeenAt)
	}
	if d.CreatedAt.IsZero() {
		t.Error("expected created_at to be set")
	}
}

func TestCreate_TrimsWhitespace(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)

	d, err := svc.Create(context.Background(), orgA, "  build-01  ", "  linux ")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if d.Name != "build-01" || d.Platform != "linux" {
		t.Errorf("got name=%q platform=%q, want trimmed values", d.Name, d.Platform)
	}
}

func TestCreate_ValidatesInput(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)

	tests := []struct {
		name, deviceName, platform string
	}{
		{"empty name", "", "linux"},
		{"blank name", "   ", "linux"},
		{"empty platform", "build-01", ""},
		{"blank platform", "build-01", "  "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Create(context.Background(), orgA, tc.deviceName, tc.platform)

			var appErr *apperr.Error
			if !errors.As(err, &appErr) || appErr.Kind != apperr.KindInvalid {
				t.Fatalf("err = %v, want invalid input error", err)
			}
		})
	}
	if n := countDevices(t, orgA); n != 0 {
		t.Errorf("devices created = %d, want 0", n)
	}
}

func TestCreate_UnknownOrg(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)

	_, err := svc.Create(context.Background(), unknownOrg, "build-01", "linux")
	if !errors.Is(err, ErrOrgNotFound) {
		t.Fatalf("err = %v, want ErrOrgNotFound", err)
	}
}

func TestCreate_NameUniqueWithinOrg(t *testing.T) {
	tests := []struct {
		name, first, second string
	}{
		{"same name", "build-01", "build-01"},
		{"different case", "build-01", "BUILD-01"},
		{"padded with whitespace", "build-01", " build-01 "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resetDevices(t)
			svc := newTestService(testMaxPerOrg)
			mustCreate(t, svc, orgA, tc.first)

			_, err := svc.Create(context.Background(), orgA, tc.second, "linux")
			if !errors.Is(err, ErrNameTaken) {
				t.Fatalf("err = %v, want ErrNameTaken", err)
			}
		})
	}
}

func TestCreate_SameNameAllowedInDifferentOrgs(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)

	mustCreate(t, svc, orgA, "build-01")
	mustCreate(t, svc, orgB, "build-01")
}

func TestCreate_NameReusableAfterDelete(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)

	d := mustCreate(t, svc, orgA, "build-01")
	if err := svc.DeleteByID(context.Background(), orgA, d.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	mustCreate(t, svc, orgA, "build-01")
}

func TestCreate_DeviceLimit(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)

	for i := range testMaxPerOrg {
		mustCreate(t, svc, orgA, fmt.Sprintf("device-%d", i))
	}

	_, err := svc.Create(context.Background(), orgA, "one-too-many", "linux")
	if !errors.Is(err, ErrDeviceLimitReached) {
		t.Fatalf("err = %v, want ErrDeviceLimitReached", err)
	}
	if n := countDevices(t, orgA); n != testMaxPerOrg {
		t.Errorf("devices = %d, want %d", n, testMaxPerOrg)
	}
}

func TestCreate_DeviceLimitIsConfigurable(t *testing.T) {
	resetDevices(t)
	svc := newTestService(2)

	mustCreate(t, svc, orgA, "device-1")
	mustCreate(t, svc, orgA, "device-2")

	_, err := svc.Create(context.Background(), orgA, "device-3", "linux")
	if !errors.Is(err, ErrDeviceLimitReached) {
		t.Fatalf("err = %v, want ErrDeviceLimitReached", err)
	}
}

func TestCreate_DeviceLimitIsPerOrg(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)

	for i := range testMaxPerOrg {
		mustCreate(t, svc, orgA, fmt.Sprintf("device-%d", i))
	}
	mustCreate(t, svc, orgB, "device-0")
}

func TestCreate_DeleteFreesLimitSlot(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)

	var last *Device
	for i := range testMaxPerOrg {
		last = mustCreate(t, svc, orgA, fmt.Sprintf("device-%d", i))
	}
	if err := svc.DeleteByID(context.Background(), orgA, last.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	mustCreate(t, svc, orgA, "replacement")
}

func TestCreate_ConcurrentRequestsRespectLimit(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)
	const attempts = 20

	errs := runConcurrently(attempts, func(i int) error {
		_, err := svc.Create(context.Background(), orgA, fmt.Sprintf("device-%d", i), "linux")
		return err
	})

	var created, limited int
	for _, err := range errs {
		switch {
		case err == nil:
			created++
		case errors.Is(err, ErrDeviceLimitReached):
			limited++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if created != testMaxPerOrg || limited != attempts-testMaxPerOrg {
		t.Errorf("created=%d limited=%d, want created=%d limited=%d", created, limited, testMaxPerOrg, attempts-testMaxPerOrg)
	}
	if n := countDevices(t, orgA); n != testMaxPerOrg {
		t.Errorf("devices in db = %d, want %d", n, testMaxPerOrg)
	}
}

func TestCreate_ConcurrentSameNameCreatesOne(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)
	const attempts = 10

	errs := runConcurrently(attempts, func(i int) error {
		name := "build-01"
		if i%2 == 1 {
			name = "BUILD-01"
		}
		_, err := svc.Create(context.Background(), orgA, name, "linux")
		return err
	})

	var created, taken int
	for _, err := range errs {
		switch {
		case err == nil:
			created++
		case errors.Is(err, ErrNameTaken):
			taken++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if created != 1 || taken != attempts-1 {
		t.Errorf("created=%d taken=%d, want created=1 taken=%d", created, taken, attempts-1)
	}
}

func TestGetAll_ReturnsOnlyOrgDevices(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)
	mustCreate(t, svc, orgA, "a-1")
	mustCreate(t, svc, orgA, "a-2")
	mustCreate(t, svc, orgB, "b-1")

	devices, err := svc.GetAll(context.Background(), orgA)
	if err != nil {
		t.Fatalf("get all: %v", err)
	}
	if len(devices) != 2 {
		t.Fatalf("len = %d, want 2", len(devices))
	}
	for _, d := range devices {
		if d.OrgID != orgA {
			t.Errorf("device %s belongs to org %s", d.Name, d.OrgID)
		}
	}
}

func TestGetAll_EmptyOrg(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)

	devices, err := svc.GetAll(context.Background(), orgA)
	if err != nil {
		t.Fatalf("get all: %v", err)
	}
	if len(devices) != 0 {
		t.Errorf("len = %d, want 0", len(devices))
	}
}

func TestGetById(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)
	created := mustCreate(t, svc, orgA, "build-01")

	got, err := svc.GetById(context.Background(), orgA, created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ID != created.ID || got.Name != "build-01" {
		t.Errorf("got %+v, want device %s", got, created.ID)
	}
}

func TestDeviceNotFound(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)
	other := mustCreate(t, svc, orgB, "b-1")

	cases := []struct {
		name     string
		orgID    uuid.UUID
		deviceID uuid.UUID
	}{
		{"unknown device", orgA, uuid.New()},
		{"device of another org", orgA, other.ID},
	}
	ops := map[string]func(orgID, deviceID uuid.UUID) error{
		"get": func(o, d uuid.UUID) error {
			_, err := svc.GetById(context.Background(), o, d)
			return err
		},
		"delete": func(o, d uuid.UUID) error {
			return svc.DeleteByID(context.Background(), o, d)
		},
		"heartbeat": func(o, d uuid.UUID) error {
			_, err := svc.Heartbeat(context.Background(), o, d)
			return err
		},
	}

	for _, tc := range cases {
		for opName, op := range ops {
			t.Run(tc.name+"/"+opName, func(t *testing.T) {
				if err := op(tc.orgID, tc.deviceID); !errors.Is(err, ErrDeviceNotFound) {
					t.Fatalf("err = %v, want ErrDeviceNotFound", err)
				}
			})
		}
	}

	if statusOf(t, other.ID) != StatusOffline {
		t.Error("device of another org was modified")
	}
	if countDevices(t, orgB) != 1 {
		t.Error("device of another org was deleted")
	}
}

func TestDeleteByID(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)
	d := mustCreate(t, svc, orgA, "build-01")

	if err := svc.DeleteByID(context.Background(), orgA, d.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.GetById(context.Background(), orgA, d.ID); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("get after delete: err = %v, want ErrDeviceNotFound", err)
	}
	if err := svc.DeleteByID(context.Background(), orgA, d.ID); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("second delete: err = %v, want ErrDeviceNotFound", err)
	}
}

func TestHeartbeat_MarksOnline(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)
	d := mustCreate(t, svc, orgA, "build-01")

	got, err := svc.Heartbeat(context.Background(), orgA, d.ID)
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if got.Status != StatusOnline {
		t.Errorf("status = %q, want %q", got.Status, StatusOnline)
	}
	if got.LastSeenAt == nil {
		t.Fatal("last_seen_at not set")
	}
	if statusOf(t, d.ID) != StatusOnline {
		t.Error("status not persisted")
	}
}

func TestHeartbeat_AdvancesLastSeen(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)
	d := mustCreate(t, svc, orgA, "build-01")
	setLastSeen(t, d.ID, 30*time.Second)

	before, err := svc.GetById(context.Background(), orgA, d.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	after, err := svc.Heartbeat(context.Background(), orgA, d.ID)
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if !after.LastSeenAt.After(*before.LastSeenAt) {
		t.Errorf("last_seen_at did not advance: before=%v after=%v", before.LastSeenAt, after.LastSeenAt)
	}
}

func TestHeartbeat_BringsOfflineDeviceBackOnline(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)
	repo := NewRepository(testPool)
	d := mustCreate(t, svc, orgA, "build-01")
	setLastSeen(t, d.ID, 2*time.Minute)

	if _, err := repo.SetDeviceToOffline(context.Background(), time.Minute); err != nil {
		t.Fatalf("mark offline: %v", err)
	}
	if statusOf(t, d.ID) != StatusOffline {
		t.Fatal("precondition: device should be offline")
	}

	got, err := svc.Heartbeat(context.Background(), orgA, d.ID)
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if got.Status != StatusOnline {
		t.Errorf("status = %q, want %q", got.Status, StatusOnline)
	}
}

func runConcurrently(n int, fn func(i int) error) []error {
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			errs[i] = fn(i)
		})
	}
	close(start)
	wg.Wait()
	return errs
}
