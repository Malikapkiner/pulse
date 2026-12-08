package device

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"pulse/internal/database"
)

type Service struct {
	repo      *Repository
	tx        *database.TxManager
	maxPerOrg int
}

func NewService(repo *Repository, tx *database.TxManager, maxPerOrg int) *Service {
	return &Service{repo: repo, tx: tx, maxPerOrg: maxPerOrg}
}

func (s *Service) Create(ctx context.Context, orgID uuid.UUID, name, platform string) (*Device, error) {
	name = strings.TrimSpace(name)
	platform = strings.TrimSpace(platform)
	if name == "" {
		return nil, invalidInput("name is required")
	}
	if platform == "" {
		return nil, invalidInput("platform is required")
	}

	d := &Device{OrgID: orgID, Name: name, Platform: platform}

	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := s.repo.LockOrg(ctx, orgID); err != nil {
			return err
		}

		count, err := s.repo.CountByOrg(ctx, orgID)
		if err != nil {
			return err
		}
		if count >= s.maxPerOrg {
			return ErrDeviceLimitReached
		}

		return s.repo.Create(ctx, d)
	})
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Service) GetAll(ctx context.Context, orgId uuid.UUID) ([]Device, error) {
	return s.repo.GetAllByOrg(ctx, orgId)
}

func (s *Service) GetById(ctx context.Context, orgId uuid.UUID, deviceId uuid.UUID) (*Device, error) {
	return s.repo.GetById(ctx, orgId, deviceId)
}

func (s *Service) DeleteByID(ctx context.Context, orgID, deviceID uuid.UUID) error {
	return s.repo.DeleteByID(ctx, orgID, deviceID)
}

func (s *Service) Heartbeat(ctx context.Context, orgId uuid.UUID, deviceId uuid.UUID) (*Device, error) {
	return s.repo.UpdateLastSeen(ctx, orgId, deviceId)
}
