package migrate

import (
	"context"
	"database/sql"
	"fmt"
)

var statements = []string{
	`CREATE EXTENSION IF NOT EXISTS pg_trgm;`,
	`CREATE TABLE IF NOT EXISTS users_login (
		id BIGSERIAL PRIMARY KEY,
		email TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
	);`,
	`CREATE TABLE IF NOT EXISTS auth_tokens (
		jti TEXT PRIMARY KEY,
		user_id BIGINT NOT NULL REFERENCES users_login(id) ON DELETE CASCADE,
		expires_at TIMESTAMPTZ NOT NULL,
		revoked_at TIMESTAMPTZ NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now()
	);`,
	`CREATE INDEX IF NOT EXISTS idx_auth_tokens_user_id ON auth_tokens (user_id);`,
	`CREATE INDEX IF NOT EXISTS idx_auth_tokens_expires_at ON auth_tokens (expires_at);`,
	`CREATE TABLE IF NOT EXISTS links (
		id BIGSERIAL PRIMARY KEY,
		name TEXT NOT NULL,
		code TEXT NOT NULL UNIQUE,
		long_url TEXT NOT NULL,
		short_url TEXT NOT NULL,
		description TEXT,
		clicks BIGINT NOT NULL DEFAULT 0,
		expiry TIMESTAMPTZ NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
	);`,
	`CREATE INDEX IF NOT EXISTS idx_links_name_created_at_desc ON links (name, created_at DESC);`,
	`CREATE INDEX IF NOT EXISTS idx_links_description_trgm ON links USING GIN (description gin_trgm_ops);`,
	`CREATE TABLE IF NOT EXISTS click_events (
		id BIGSERIAL PRIMARY KEY,
		link_id BIGINT NOT NULL REFERENCES links(id) ON DELETE CASCADE,
		clicked_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		ip INET NULL,
		user_agent TEXT NULL,
		referrer TEXT NULL
	);`,
	`CREATE INDEX IF NOT EXISTS idx_click_events_link_clicked_at_desc ON click_events (link_id, clicked_at DESC);`,
}

func Run(ctx context.Context, db *sql.DB) error {
	for _, stmt := range statements {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("run migration statement: %w", err)
		}
	}
	return nil
}
