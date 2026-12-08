package device

import (
	"context"
	"log/slog"
	"time"
)

type DeviceWorker struct {
	repository   *Repository
	offlineAfter time.Duration
	interval     time.Duration
}

func NewDeviceWorker(repository *Repository, offlineAfter time.Duration, interval time.Duration) *DeviceWorker {
	return &DeviceWorker{
		repository:   repository,
		offlineAfter: offlineAfter,
		interval:     interval,
	}
}

func (dw *DeviceWorker) Run(ctx context.Context) {
	slog.Info("device worker started", "interval", dw.interval.String(), "offline_after", dw.offlineAfter.String())
	ticker := time.NewTicker(dw.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n, err := dw.repository.SetDeviceToOffline(ctx, dw.offlineAfter)
			if err != nil {
				slog.Error("device worker", "error", err)
				continue
			}
			if n > 0 {
				slog.Info("devices marked offline", "count", n)
			}
		}
	}
}
