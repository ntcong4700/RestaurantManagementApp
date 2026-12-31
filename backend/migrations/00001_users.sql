-- +goose Up
CREATE TABLE users (
    id UUID PRIMARY KEY,
    username VARCHAR(64) NOT NULL,
    password_hash TEXT NOT NULL CHECK (length(btrim(password_hash)) > 0),
    role TEXT NOT NULL CHECK (role IN ('root', 'staff')),
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    must_change_password BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    disabled_at TIMESTAMPTZ,
    CONSTRAINT users_username_format CHECK (username ~ '^[A-Za-z0-9][A-Za-z0-9_.-]{2,63}$'),
    CONSTRAINT users_disabled_timestamp CHECK (
        (status = 'disabled' AND disabled_at IS NOT NULL AND disabled_at >= created_at)
        OR (status = 'active' AND disabled_at IS NULL)
    ),
    CONSTRAINT users_root_stays_active CHECK (role <> 'root' OR status = 'active')
);

CREATE UNIQUE INDEX users_username_unique ON users (lower(username));
CREATE UNIQUE INDEX users_one_active_root ON users (role) WHERE role = 'root' AND status = 'active';
CREATE INDEX users_status_created_at_idx ON users (status, created_at, id);

-- +goose Down
DROP TABLE users;
