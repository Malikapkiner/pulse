package device

import (
	"time"

	"github.com/google/uuid"
)

type createRequest struct {
	Name     string `json:"name"`
	Platform string `json:"platform"`
}

type deviceResponse struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Platform   string     `json:"platform"`
	Status     Status     `json:"status"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

func toResponse(d *Device) deviceResponse {
	return deviceResponse{
		ID:         d.ID,
		Name:       d.Name,
		Platform:   d.Platform,
		Status:     d.Status,
		LastSeenAt: d.LastSeenAt,
		CreatedAt:  d.CreatedAt,
	}
}

func toResponseList(devices []Device) []deviceResponse {
	resp := make([]deviceResponse, 0, len(devices))
	for i := range devices {
		resp = append(resp, toResponse(&devices[i]))
	}
	return resp
}
