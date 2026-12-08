package device

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"pulse/internal/database"
)

type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) conn(ctx context.Context) DBTX {
	if tx, ok := database.TxFromContext(ctx); ok {
		return tx
	}
	return r.pool
}

func (r *Repository) Create(ctx context.Context, d *Device) error {
	const query = `
		INSERT INTO devices (org_id, name, platform)
		VALUES ($1, $2, $3)
		RETURNING id, status, created_at`

	err := r.conn(ctx).QueryRow(ctx, query, d.OrgID, d.Name, d.Platform).
		Scan(&d.ID, &d.Status, &d.CreatedAt)
	if isUniqueViolation(err, "devices_org_id_name_key") {
		return ErrNameTaken
	}
	if err != nil {
		return fmt.Errorf("insert device: %w", err)
	}
	return nil
}

func (r *Repository) LockOrg(ctx context.Context, orgID uuid.UUID) error {
	const query = `SELECT id FROM orgs WHERE id = $1 FOR UPDATE`

	var id uuid.UUID
	err := r.conn(ctx).QueryRow(ctx, query, orgID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrOrgNotFound
	}
	if err != nil {
		return fmt.Errorf("lock org: %w", err)
	}
	return nil
}

func (r *Repository) CountByOrg(ctx context.Context, orgID uuid.UUID) (int, error) {
	const query = `SELECT count(*) FROM devices WHERE org_id = $1`

	var count int
	if err := r.conn(ctx).QueryRow(ctx, query, orgID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count devices: %w", err)
	}
	return count, nil
}

func isUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}

func (r *Repository) GetAllByOrg(ctx context.Context, orgId uuid.UUID) ([]Device, error) {
	const query = `SELECT id, org_id, name, platform, status, last_seen_at, created_at FROM devices where org_id = $1`

	rows, err := r.conn(ctx).Query(ctx, query, orgId)
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	devices, err := pgx.CollectRows(rows, pgx.RowToStructByName[Device])
	if err != nil {
		return nil, fmt.Errorf("scan devices: %w", err)
	}
	return devices, err
}

func (r *Repository) GetById(ctx context.Context, orgId uuid.UUID, deviceId uuid.UUID) (*Device, error) {
	const query = `SELECT id, org_id, name, platform, status, last_seen_at, created_at FROM devices where org_id = $1 and id = $2`

	rows, err := r.conn(ctx).Query(ctx, query, orgId, deviceId)
	if err != nil {
		return nil, fmt.Errorf("get device: %w", err)
	}

	device, err := pgx.CollectOneRow(rows, pgx.RowToAddrOfStructByName[Device])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrDeviceNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get device: %w", err)
	}
	return device, nil
}

func (r *Repository) DeleteByID(ctx context.Context, orgID, deviceID uuid.UUID) error {
	const query = `DELETE FROM devices WHERE org_id = $1 AND id = $2`

	tag, err := r.conn(ctx).Exec(ctx, query, orgID, deviceID)
	if err != nil {
		return fmt.Errorf("delete device: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrDeviceNotFound
	}
	return nil
}

func (r *Repository) UpdateLastSeen(ctx context.Context, orgId uuid.UUID, deviceId uuid.UUID) (*Device, error) {
	const query = `UPDATE devices
	SET last_seen_at = now(), status = 'online'
	WHERE org_id = $1 AND id = $2
	RETURNING id, org_id, name, platform, status, last_seen_at, created_at
	`

	rows, err := r.conn(ctx).Query(ctx, query, orgId, deviceId)
	if err != nil {
		return nil, fmt.Errorf("heartbeat device: %w", err)
	}

	device, err := pgx.CollectOneRow(rows, pgx.RowToAddrOfStructByName[Device])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrDeviceNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("heartbeat device: %w", err)
	}
	return device, nil
}

func (r *Repository) SetDeviceToOffline(ctx context.Context, after time.Duration) (int64, error) {
	//last seen < now - offline_after
	const query = `UPDATE devices 
	SET status = 'offline'
	WHERE status = 'online' AND last_seen_at < now() - make_interval(secs => $1)
	`

	result, err := r.conn(ctx).Exec(ctx, query, after.Seconds())
	if err != nil {
		return 0, fmt.Errorf("mark stale devices offline: %w", err)
	}

	return result.RowsAffected(), nil

}
