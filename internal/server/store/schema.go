package store

import (
	"context"
	"database/sql"
	"fmt"
)

// migrations bring the schema from version i to i+1. They are only ever appended; a
// released migration never changes. PRAGMA user_version holds the current version.
var migrations = []string{
	// 1, stage A2: sessions, login state and the audit log (architecture 6.4).
	`
CREATE TABLE sessions (
	id_hash           BLOB PRIMARY KEY,  -- SHA-256 of the session ID; the ID itself is never stored
	actor             TEXT NOT NULL,     -- rosdock-user or the name from the login proxy
	created           TEXT NOT NULL,
	last_seen         TEXT NOT NULL,     -- updated at most once a minute
	reconfirmed_until TEXT               -- end of the reconfirmation, NULL if none
) WITHOUT ROWID;
CREATE INDEX sessions_actor ON sessions (actor, created);
CREATE INDEX sessions_last_seen ON sessions (last_seen);

CREATE TABLE auth_state (
	id                     INTEGER PRIMARY KEY CHECK (id = 1),
	password_salt          BLOB,               -- salt for hashing a password set as plain text
	credential_fingerprint BLOB,               -- SHA-256 over the login settings; a change ends all sessions
	totp_last_step         INTEGER NOT NULL DEFAULT 0
);
INSERT INTO auth_state (id) VALUES (1);

CREATE TABLE audit (
	id        TEXT PRIMARY KEY,      -- time-ordered ID
	time      TEXT NOT NULL,
	level     TEXT NOT NULL CHECK (level IN ('info', 'warn', 'error')),
	code      TEXT NOT NULL,         -- event code, translated by the UI (prompt 6.14)
	params    TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(params)),
	agent     TEXT,
	stack     TEXT,
	container TEXT,
	actor     TEXT NOT NULL,
	reason    TEXT,
	result    TEXT NOT NULL CHECK (result IN ('ok', 'rejected', 'failed')),
	commit_id TEXT,
	digests   TEXT,
	job_id    TEXT
) WITHOUT ROWID;
CREATE INDEX audit_time ON audit (time);
CREATE INDEX audit_level_time ON audit (level, time);
`,
}

// SchemaVersion is the version Open brings every database to.
var SchemaVersion = len(migrations)

func migrate(ctx context.Context, db *sql.DB) error {
	var v int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return fmt.Errorf("read the schema version: %w", err)
	}
	if v > len(migrations) {
		return fmt.Errorf("the database has schema version %d, but this rosdock knows only %d; it was written by a newer rosdock", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("schema migration %d: %w", i+1, err)
		}
		// PRAGMA takes no parameters; i+1 is a number from this program.
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
