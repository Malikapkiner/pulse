-- +goose Up
CREATE TABLE devices (
    id           UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       UUID        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    name         TEXT        NOT NULL,
    platform     TEXT        NOT NULL,
    status       TEXT        NOT NULL DEFAULT 'offline',
    last_seen_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT devices_status_check
        CHECK (status IN ('online', 'offline'))
);

-- Device name is unique within an org, case-insensitively ("Build-01" = "build-01").
-- Also serves lookups by org_id (leading column).
CREATE UNIQUE INDEX devices_org_id_name_key ON devices (org_id, lower(name));

-- Lets the offline worker find stale online devices without scanning offline ones.
CREATE INDEX devices_online_last_seen_at_idx ON devices (last_seen_at) WHERE status = 'online';

-- +goose Down
DROP TABLE devices;
