package device

import (
	"context"
	"testing"
	"time"
)

func TestSetDeviceToOffline_Threshold(t *testing.T) {
	tests := []struct {
		name     string
		lastSeen time.Duration
		want     Status
	}{
		{"seen 10s ago stays online", 10 * time.Second, StatusOnline},
		{"seen 59s ago stays online", 59 * time.Second, StatusOnline},
		{"seen 61s ago goes offline", 61 * time.Second, StatusOffline},
		{"seen 10m ago goes offline", 10 * time.Minute, StatusOffline},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resetDevices(t)
			svc := newTestService(testMaxPerOrg)
			repo := NewRepository(testPool)
			d := mustCreate(t, svc, orgA, "build-01")
			setLastSeen(t, d.ID, tc.lastSeen)

			if _, err := repo.SetDeviceToOffline(context.Background(), 60*time.Second); err != nil {
				t.Fatalf("mark offline: %v", err)
			}
			if got := statusOf(t, d.ID); got != tc.want {
				t.Errorf("status = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSetDeviceToOffline_OnlyTouchesStaleOnlineDevices(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)
	repo := NewRepository(testPool)

	staleA := mustCreate(t, svc, orgA, "stale-a")
	staleB := mustCreate(t, svc, orgB, "stale-b")
	fresh := mustCreate(t, svc, orgA, "fresh")
	neverSeen := mustCreate(t, svc, orgA, "never-seen")
	setLastSeen(t, staleA.ID, 2*time.Minute)
	setLastSeen(t, staleB.ID, 2*time.Minute)
	setLastSeen(t, fresh.ID, 5*time.Second)

	n, err := repo.SetDeviceToOffline(context.Background(), time.Minute)
	if err != nil {
		t.Fatalf("mark offline: %v", err)
	}
	if n != 2 {
		t.Errorf("affected = %d, want 2", n)
	}
	if statusOf(t, staleA.ID) != StatusOffline || statusOf(t, staleB.ID) != StatusOffline {
		t.Error("stale devices in every org should be offline")
	}
	if statusOf(t, fresh.ID) != StatusOnline {
		t.Error("fresh device should stay online")
	}
	if statusOf(t, neverSeen.ID) != StatusOffline {
		t.Error("never seen device should stay offline")
	}

	n, err = repo.SetDeviceToOffline(context.Background(), time.Minute)
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if n != 0 {
		t.Errorf("second run affected = %d, want 0", n)
	}
}

func TestWorker_MarksStaleDevicesOffline(t *testing.T) {
	resetDevices(t)
	svc := newTestService(testMaxPerOrg)
	d := mustCreate(t, svc, orgA, "build-01")
	setLastSeen(t, d.ID, 2*time.Minute)

	ctx, cancel := context.WithCancel(context.Background())
	done := startWorker(ctx, NewDeviceWorker(NewRepository(testPool), time.Minute, 20*time.Millisecond))
	defer func() {
		cancel()
		<-done
	}()

	deadline := time.Now().Add(2 * time.Second)
	for statusOf(t, d.ID) != StatusOffline {
		if time.Now().After(deadline) {
			t.Fatal("worker did not mark the device offline in time")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWorker_StopsWhenContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := startWorker(ctx, NewDeviceWorker(NewRepository(testPool), time.Minute, 10*time.Millisecond))

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop after context cancellation")
	}
}

func startWorker(ctx context.Context, w *DeviceWorker) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()
	return done
}
