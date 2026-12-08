package device

import (
	"context"
	"log"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	tclog "github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"pulse/internal/database"
)

var (
	testPool *pgxpool.Pool

	orgA       = uuid.MustParse("00000000-0000-0000-0000-000000000001")
	orgB       = uuid.MustParse("00000000-0000-0000-0000-000000000002")
	unknownOrg = uuid.MustParse("00000000-0000-0000-0000-000000000099")
)

const testMaxPerOrg = 5

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()
	tclog.SetDefault(tclog.NewNoopLogger())
	slog.SetDefault(slog.New(slog.DiscardHandler))
	goose.SetLogger(goose.NopLogger())

	container, err := postgres.Run(ctx, "postgres:17-alpine",
		postgres.WithDatabase("pulse_test"),
		postgres.WithUsername("test"),
		postgres.WithPassword("test"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		log.Printf("start postgres container: %v", err)
		return 1
	}
	defer func() { _ = container.Terminate(ctx) }()

	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		log.Printf("connection string: %v", err)
		return 1
	}

	testPool, err = database.NewPostgresPool(ctx, dsn)
	if err != nil {
		log.Printf("create pool: %v", err)
		return 1
	}
	defer testPool.Close()

	if err := goose.SetDialect("postgres"); err != nil {
		log.Printf("goose dialect: %v", err)
		return 1
	}
	if err := goose.Up(stdlib.OpenDBFromPool(testPool), "../../migrations"); err != nil {
		log.Printf("migrate: %v", err)
		return 1
	}

	return m.Run()
}

func resetDevices(t *testing.T) {
	t.Helper()
	if _, err := testPool.Exec(context.Background(), "TRUNCATE devices"); err != nil {
		t.Fatalf("truncate devices: %v", err)
	}
}

func newTestService(maxPerOrg int) *Service {
	return NewService(NewRepository(testPool), database.NewTxManager(testPool), maxPerOrg)
}

func mustCreate(t *testing.T, svc *Service, orgID uuid.UUID, name string) *Device {
	t.Helper()
	d, err := svc.Create(context.Background(), orgID, name, "linux")
	if err != nil {
		t.Fatalf("create %q: %v", name, err)
	}
	return d
}

func setLastSeen(t *testing.T, deviceID uuid.UUID, ago time.Duration) {
	t.Helper()
	const query = `UPDATE devices
	SET status = 'online', last_seen_at = now() - make_interval(secs => $2)
	WHERE id = $1`
	if _, err := testPool.Exec(context.Background(), query, deviceID, ago.Seconds()); err != nil {
		t.Fatalf("set last_seen_at: %v", err)
	}
}

func statusOf(t *testing.T, deviceID uuid.UUID) Status {
	t.Helper()
	var s Status
	if err := testPool.QueryRow(context.Background(), "SELECT status FROM devices WHERE id = $1", deviceID).Scan(&s); err != nil {
		t.Fatalf("read status: %v", err)
	}
	return s
}

func countDevices(t *testing.T, orgID uuid.UUID) int {
	t.Helper()
	var n int
	if err := testPool.QueryRow(context.Background(), "SELECT count(*) FROM devices WHERE org_id = $1", orgID).Scan(&n); err != nil {
		t.Fatalf("count devices: %v", err)
	}
	return n
}
