CONFIG ?= server.dev.yml

.PHONY: run migrate-up migrate-down

run:
	go run ./cmd/server -config $(CONFIG)

# Applies all pending migrations.
migrate-up:
	go run ./cmd/migrate -config $(CONFIG) up

# Rolls back the most recently applied migration.
migrate-down:
	go run ./cmd/migrate -config $(CONFIG) down
