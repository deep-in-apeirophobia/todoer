package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// migrations run in order, each once. Append; never edit one that shipped.
var migrations = []string{`
CREATE TABLE users (
	did        text PRIMARY KEY,
	handle     text NOT NULL DEFAULT '',
	tz         text NOT NULL DEFAULT 'UTC',
	created_at timestamptz NOT NULL DEFAULT now()
);

-- Only hashes of session and agent tokens are stored.
CREATE TABLE sessions (
	hash       bytea PRIMARY KEY,
	did        text NOT NULL REFERENCES users ON DELETE CASCADE,
	expires_at timestamptz NOT NULL
);

CREATE TABLE tokens (
	id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	did          text NOT NULL REFERENCES users ON DELETE CASCADE,
	name         text NOT NULL,
	hash         bytea NOT NULL UNIQUE,
	created_at   timestamptz NOT NULL DEFAULT now(),
	last_used_at timestamptz
);
CREATE INDEX tokens_did ON tokens (did);

-- A todo with a day is (or was) on that day's list. Without one it is in the
-- inbox. So "today" becomes "the past" when the date changes, with no job
-- that could fail to run.
CREATE TABLE todos (
	id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	did        text NOT NULL REFERENCES users ON DELETE CASCADE,
	day        date,
	position   bigint NOT NULL DEFAULT 0,
	title      text NOT NULL,
	notes      text NOT NULL DEFAULT '',
	urgent     boolean NOT NULL DEFAULT false,
	deadline   date,
	project    text NOT NULL DEFAULT '',
	source     text NOT NULL DEFAULT '',
	source_ref text NOT NULL DEFAULT '',
	source_url text NOT NULL DEFAULT '',
	added_by   text NOT NULL DEFAULT '',
	done_at    timestamptz,
	created_at timestamptz NOT NULL DEFAULT now(),
	deleted_at timestamptz
);
CREATE INDEX todos_list ON todos (did, day, position) WHERE deleted_at IS NULL;
-- Covers deleted rows too: a message that was dismissed stays dismissed when
-- an agent reads the same mailbox again.
CREATE UNIQUE INDEX todos_source ON todos (did, source, source_ref) WHERE source_ref <> '';

CREATE TABLE subitems (
	id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	todo_id  bigint NOT NULL REFERENCES todos ON DELETE CASCADE,
	position bigint NOT NULL DEFAULT 0,
	title    text NOT NULL,
	done     boolean NOT NULL DEFAULT false
);
CREATE INDEX subitems_todo ON subitems (todo_id, position);
`, `
-- Where a user's todos are: in a space on their own PDS, or in this database.
-- Accounts from before there was a choice have theirs here.
ALTER TABLE users ADD COLUMN storage text NOT NULL DEFAULT 'server' CHECK (storage IN ('atproto', 'server'));
ALTER TABLE users ALTER COLUMN storage SET DEFAULT 'atproto';
-- Set while the space may hold records of todos that have moved here.
ALTER TABLE users ADD COLUMN stale_space boolean NOT NULL DEFAULT false;

-- What this server needs to reach a user's space while they are away, for
-- their agents. One per user, only for those whose todos are in a space.
CREATE TABLE oauth_sessions (
	did  text PRIMARY KEY REFERENCES users ON DELETE CASCADE,
	data jsonb NOT NULL
);

-- Keys the server made for itself.
CREATE TABLE server_keys (
	name   text PRIMARY KEY,
	secret text NOT NULL
);
`, `
-- Todos that go along to the next day until they are done.
ALTER TABLE todos ADD COLUMN keep boolean NOT NULL DEFAULT false;
CREATE INDEX todos_keep ON todos (did) WHERE keep AND done_at IS NULL;
`, `
-- The color of the todo's project, 1 and up. 0: none, or not given out yet.
ALTER TABLE todos ADD COLUMN color smallint NOT NULL DEFAULT 0;
CREATE INDEX todos_uncolored ON todos (did) WHERE project <> '' AND color = 0;
`, `
-- A browser that shows notifications. It goes with its session, so signing out
-- ends them.
CREATE TABLE push_subscriptions (
	session  bytea PRIMARY KEY REFERENCES sessions ON DELETE CASCADE,
	endpoint text NOT NULL UNIQUE,
	p256dh   text NOT NULL,
	auth     text NOT NULL
);
-- The last day whose deadlines the user was reminded of.
ALTER TABLE users ADD COLUMN reminded_on date;
`, `
-- Apps the user connected through OAuth, such as Claude or ChatGPT. Several
-- can be the same app on different computers.
CREATE TABLE apps (
	id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	did          text NOT NULL REFERENCES users ON DELETE CASCADE,
	client_id    text NOT NULL,
	name         text NOT NULL,
	created_at   timestamptz NOT NULL DEFAULT now(),
	last_used_at timestamptz
);
CREATE INDEX apps_did ON apps (did);
CREATE TABLE app_tokens (
	hash       bytea PRIMARY KEY,
	app        bigint NOT NULL REFERENCES apps ON DELETE CASCADE,
	refresh    boolean NOT NULL,
	expires_at timestamptz NOT NULL,
	-- When a refresh token was exchanged for the next one.
	used_at    timestamptz
);
CREATE INDEX app_tokens_app ON app_tokens (app);
`, `
ALTER TABLE todos ADD COLUMN agent_goahead boolean NOT NULL DEFAULT false;
`}

func (s *Store) migrate(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7363001)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version int NOT NULL)`); err != nil {
			return err
		}
		var have int
		if err := tx.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM schema_version`).Scan(&have); err != nil {
			return err
		}
		for v := have; v < len(migrations); v++ {
			if _, err := tx.Exec(ctx, migrations[v]); err != nil {
				return fmt.Errorf("migration %d: %w", v+1, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO schema_version VALUES ($1)`, v+1); err != nil {
				return err
			}
		}
		return nil
	})
}
