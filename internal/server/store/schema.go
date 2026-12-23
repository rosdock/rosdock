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
	// 2, stage A3: agents, invites, trust changes from the remote, machine tokens, the state
	// of each host, small server states (architecture 6.4).
	`
CREATE TABLE agents (
	name          TEXT PRIMARY KEY,
	created       TEXT NOT NULL,
	created_by    TEXT NOT NULL,
	key_id        TEXT UNIQUE,       -- the accepted key (trust state, architecture 6.3); NULL before enrollment and after revocation
	public_key    TEXT,              -- the accepted key string, mirrored in _agents/<name>.pub
	enrolled      TEXT,              -- enrollment of the current key
	revoked       TEXT,              -- last revocation; NULL if never revoked
	reach_state   TEXT NOT NULL DEFAULT 'never',
	reach_since   TEXT,              -- start of reach_state
	last_contact  TEXT,              -- written when reach_state changes, not at every poll (prompt 7)
	server_url    TEXT,              -- the server address the agent uses, written on change
	version       TEXT,
	platform      TEXT,
	docker_ok     INTEGER,
	clock_skew_ms INTEGER,           -- set while the clock is off by more than 5 minutes
	warning_code  TEXT,              -- security warning (prompt 5.3), until acknowledged
	warning_time  TEXT,
	CHECK ((key_id IS NULL) = (public_key IS NULL))
) WITHOUT ROWID;

CREATE TABLE invites (
	id          TEXT PRIMARY KEY,    -- the id part of the token; not secret
	token_hash  BLOB NOT NULL,       -- SHA-256 of the whole token; the token itself is never stored
	agent       TEXT NOT NULL,
	purpose     TEXT NOT NULL CHECK (purpose IN ('new', 'replace')),
	created     TEXT NOT NULL,
	created_by  TEXT NOT NULL,
	expires     TEXT NOT NULL,
	used        TEXT,
	used_key_id TEXT,
	invalidated TEXT                 -- a newer invite or a revocation ended it
) WITHOUT ROWID;
CREATE INDEX invites_agent ON invites (agent);

CREATE TABLE pending_trust_changes (
	id         TEXT PRIMARY KEY,
	kind       TEXT NOT NULL CHECK (kind IN ('agent_key')),
	scope      TEXT NOT NULL,        -- the agent
	old        TEXT,                 -- key ID accepted when the change was found
	new        TEXT,                 -- the new key string from the remote; NULL if removed
	commit_id  TEXT NOT NULL,
	detected   TEXT NOT NULL,
	decided    TEXT,
	decided_by TEXT,
	decision   TEXT CHECK (decision IN ('accepted', 'rejected', 'superseded'))
) WITHOUT ROWID;
CREATE INDEX pending_trust_open ON pending_trust_changes (scope) WHERE decided IS NULL;

CREATE TABLE api_tokens (
	id            TEXT PRIMARY KEY,  -- the id part of the token; not secret
	name          TEXT NOT NULL UNIQUE,
	secret_hash   BLOB NOT NULL,     -- SHA-256 of the whole token
	rights        TEXT NOT NULL CHECK (json_valid(rights)),
	scope_all     INTEGER NOT NULL CHECK (scope_all IN (0, 1)),
	scope_sites   TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(scope_sites)),
	scope_names   TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(scope_names)),
	allowed_cidrs TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(allowed_cidrs)),
	expires       TEXT NOT NULL,
	created       TEXT NOT NULL,
	created_by    TEXT NOT NULL,
	last_used     TEXT,              -- written at most once a minute
	revoked       TEXT
) WITHOUT ROWID;

CREATE TABLE host_snapshots (
	agent     TEXT PRIMARY KEY,
	epoch     TEXT NOT NULL,
	seq       INTEGER NOT NULL,
	collected TEXT NOT NULL,
	received  TEXT NOT NULL,
	snapshot  BLOB NOT NULL          -- gzip JSON, already redacted by the agent
) WITHOUT ROWID;

CREATE TABLE kv (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
) WITHOUT ROWID;
`,
	// 3, stage A4.1: jobs (architecture 5.8, 6.4). Direct jobs only for now (reveal); the
	// columns for queued jobs (stack, commit, wave, log) are there from the start.
	`
CREATE TABLE jobs (
	id          TEXT PRIMARY KEY,    -- time-ordered ID (package ids); travels only in signed bodies
	class       TEXT NOT NULL CHECK (class IN ('queued', 'direct')),
	kind        TEXT NOT NULL,
	agent       TEXT NOT NULL,
	stack       TEXT,
	params      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(params)), -- never secret
	commit_id   TEXT,
	actor       TEXT NOT NULL,
	reason      TEXT,
	status      TEXT NOT NULL CHECK (status IN ('queued', 'ready', 'offered', 'acked', 'running',
	                                            'succeeded', 'failed', 'rejected', 'interrupted', 'expired', 'cancelled')),
	created     TEXT NOT NULL,
	offered     TEXT,
	acked       TEXT,
	finished    TEXT,
	expires     TEXT NOT NULL,
	wave        TEXT,
	result_code TEXT,
	result      TEXT CHECK (result IS NULL OR json_valid(result)), -- parameters of the result; never the data of a reveal
	log_file    TEXT
) WITHOUT ROWID;
CREATE INDEX jobs_agent ON jobs (agent, created);
CREATE INDEX jobs_finished ON jobs (finished);
`,
	// 4, stage A4.1: starts and stops of containers, derived from the delivered state, and the
	// times a host was not reachable (D-78). Kept for ROSDOCK_CORE_METRICS_RETENTION_DAYS.
	`
CREATE TABLE container_history (
	agent        TEXT NOT NULL,
	container_id TEXT NOT NULL,
	name         TEXT NOT NULL,      -- the history of a name continues across new containers
	kind         TEXT NOT NULL CHECK (kind IN ('start', 'stop', 'gone')),
	time         TEXT NOT NULL,      -- StartedAt or FinishedAt of Docker; for gone the time of the state
	exit_code    INTEGER,            -- for stop
	PRIMARY KEY (agent, container_id, kind, time)
) WITHOUT ROWID;
CREATE INDEX container_history_name ON container_history (agent, name, time);
CREATE INDEX container_history_time ON container_history (time);

CREATE TABLE host_gaps (
	agent TEXT NOT NULL,
	start TEXT NOT NULL,             -- last contact before the host became unreachable
	end   TEXT,                      -- NULL while it is still unreachable
	PRIMARY KEY (agent, start)
) WITHOUT ROWID;
`,
	// 5: a machine token may never expire (D-113). SQLite cannot drop NOT NULL from
	// a column, so the table is built anew with the same rows.
	`
CREATE TABLE api_tokens_new (
	id            TEXT PRIMARY KEY,
	name          TEXT NOT NULL UNIQUE,
	secret_hash   BLOB NOT NULL,
	rights        TEXT NOT NULL CHECK (json_valid(rights)),
	scope_all     INTEGER NOT NULL CHECK (scope_all IN (0, 1)),
	scope_sites   TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(scope_sites)),
	scope_names   TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(scope_names)),
	allowed_cidrs TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(allowed_cidrs)),
	expires       TEXT,              -- NULL: never expires (D-113)
	created       TEXT NOT NULL,
	created_by    TEXT NOT NULL,
	last_used     TEXT,
	revoked       TEXT
) WITHOUT ROWID;
INSERT INTO api_tokens_new (id, name, secret_hash, rights, scope_all, scope_sites, scope_names, allowed_cidrs,
	expires, created, created_by, last_used, revoked)
SELECT id, name, secret_hash, rights, scope_all, scope_sites, scope_names, allowed_cidrs,
	expires, created, created_by, last_used, revoked FROM api_tokens;
DROP TABLE api_tokens;
ALTER TABLE api_tokens_new RENAME TO api_tokens;
`,
	// 6, stage A4.3.2: the current findings of every host (D-120). A finding that is gone is
	// deleted; its history comes with the notifications (B3.1).
	`
CREATE TABLE findings (
	agent      TEXT NOT NULL,        -- '' for a finding of the settings of all hosts (D-94)
	code       TEXT NOT NULL,        -- docs/findings.md
	kind       TEXT NOT NULL,        -- container, network, route, host, machine
	object     TEXT NOT NULL,
	level      TEXT NOT NULL CHECK (level IN ('info', 'warning', 'error')),
	params     TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(params)),  -- never secret
	hidden_by  TEXT,                 -- label, agent or global (D-118); NULL while shown
	reason     TEXT,                 -- why it is hidden
	first_seen TEXT NOT NULL,
	last_seen  TEXT NOT NULL,
	PRIMARY KEY (agent, code, kind, object)
) WITHOUT ROWID;
`,
	// 7, stage A4.4: the last check of every image reference at its registry (D-129), so
	// that a restart does not ask every registry again. Rows of references no host uses any
	// more are deleted after 30 days.
	`
CREATE TABLE image_checks (
	ref           TEXT PRIMARY KEY,           -- registry/repo:tag
	digest        TEXT NOT NULL DEFAULT '',   -- what the tag points to; an error keeps the last one
	digest_since  TEXT,
	newer         TEXT NOT NULL DEFAULT '',   -- higher tag, '' if none
	newer_since   TEXT,
	checked       TEXT NOT NULL,
	error         TEXT NOT NULL DEFAULT '',   -- code (docs/updates.md)
	created       TEXT,                       -- build date of a base for created_for
	created_for   TEXT NOT NULL DEFAULT '',
	created_error TEXT NOT NULL DEFAULT '',
	seen          TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(seen)),  -- local digests the check knew
	last_wanted   TEXT NOT NULL               -- last time a host used the reference
) WITHOUT ROWID;
`,
	// 8, stage B3: who can decrypt the secrets of the repository, as accepted by a person
	// (architecture 6.3, D-152). Public keys only.
	`
CREATE TABLE trusted_recipients (
	recipient TEXT PRIMARY KEY,   -- age1pq1…
	name      TEXT NOT NULL,      -- '' for the key of the server
	added     TEXT NOT NULL,
	added_by  TEXT NOT NULL
) WITHOUT ROWID;
`,
	// 9, M1: the series of the metrics (architecture 6.4, D-174): one number per host and per
	// container name of a host. The daily tables metrics_host_YYYYMMDD and
	// metrics_container_YYYYMMDD refer to it; package metricsdb makes and drops them.
	`
CREATE TABLE series (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,  -- never used again, so that no old row joins a new series
	agent     TEXT NOT NULL,
	container TEXT NOT NULL,      -- '' for the host
	seen      INTEGER NOT NULL,   -- the latest day with values, as YYYYMMDD; older than the retention: removed
	UNIQUE (agent, container)
);
`,
	// 10, M1: the history of a container also gets the changes of its health (D-174), so that
	// the page of a container shows when it was unhealthy. SQLite cannot change a CHECK, so
	// the table is built anew with the same rows.
	`
CREATE TABLE container_history_new (
	agent        TEXT NOT NULL,
	container_id TEXT NOT NULL,
	name         TEXT NOT NULL,      -- the history of a name continues across new containers
	kind         TEXT NOT NULL CHECK (kind IN ('start', 'stop', 'gone', 'unhealthy', 'healthy')),
	time         TEXT NOT NULL,      -- StartedAt or FinishedAt of Docker; for gone and health the time of the state
	exit_code    INTEGER,            -- for stop
	PRIMARY KEY (agent, container_id, kind, time)
) WITHOUT ROWID;
INSERT INTO container_history_new (agent, container_id, name, kind, time, exit_code)
SELECT agent, container_id, name, kind, time, exit_code FROM container_history;
DROP TABLE container_history;
ALTER TABLE container_history_new RENAME TO container_history;
CREATE INDEX container_history_name ON container_history (agent, name, time);
CREATE INDEX container_history_time ON container_history (time);
`,
	// 11, B2.1: the last successful deploy of every stack on every host (D-176, O-17): the commit
	// whose files the next deploy expects on the host, and what the services could reach on the
	// host then, which the next deploy is compared with. Never a value of a secret.
	`
CREATE TABLE stack_deploys (
	agent     TEXT NOT NULL,
	stack     TEXT NOT NULL,
	job       TEXT NOT NULL,
	commit_id TEXT NOT NULL,
	access    TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(access)), -- protocol.Access, sorted
	deployed  TEXT NOT NULL,
	actor     TEXT NOT NULL,
	PRIMARY KEY (agent, stack)
) WITHOUT ROWID;
`,
	// 12, B2.1: a deploy keeps the access a person allowed it and what of it was new (D-176), and
	// what the host reported at its end: files written, kept and changed on the host, services
	// restarted and left stopped, the error of Compose (protocol.DeployData). Never a value of
	// a secret: the host blacks them out before it sends.
	`
ALTER TABLE jobs ADD COLUMN confirmed TEXT CHECK (confirmed IS NULL OR json_valid(confirmed));
ALTER TABLE jobs ADD COLUMN data TEXT CHECK (data IS NULL OR json_valid(data));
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
