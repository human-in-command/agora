package httpapi

import (
	"context"
)

func (rt *Router) ensureReconnectTable(ctx context.Context) error {
	if err := rt.requireDB(); err != nil {
		return err
	}
	_, err := rt.deps.DB.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS reconnect_streams (
			id            TEXT PRIMARY KEY,
			owner_user_id BIGINT NOT NULL REFERENCES users(id),
			machine_id    BIGINT REFERENCES machines(id),
			card_id       BIGINT,
			tool          TEXT NOT NULL DEFAULT '',
			step          TEXT NOT NULL DEFAULT 'request',
			url           TEXT,
			user_code     TEXT,
			awaiting_code BOOLEAN NOT NULL DEFAULT FALSE,
			pasted_code   TEXT,
			message       TEXT,
			created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			expires_at    TIMESTAMPTZ NOT NULL DEFAULT (now() + interval '15 minutes')
		);
		ALTER TABLE reconnect_streams ADD COLUMN IF NOT EXISTS card_id BIGINT;
		ALTER TABLE reconnect_streams ADD COLUMN IF NOT EXISTS pasted_code TEXT;
		ALTER TABLE reconnect_streams ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ DEFAULT (now() + interval '15 minutes');
	`)
	return err
}
