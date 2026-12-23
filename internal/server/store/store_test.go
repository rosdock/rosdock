package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func quiet() *slog.Logger {
	return slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
}

// dataDir returns a new data directory with mode 0700. t.TempDir creates its directories
// with 0777 minus the umask, which a runner with umask 0 leaves open to everyone, and
// checkDataDir refuses that.
func dataDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func open(t *testing.T, dir string) *DB {
	t.Helper()
	d, err := Open(context.Background(), dir, quiet())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestOpenCreatesPrivateFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	d := open(t, dir)
	if err := d.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO sessions (id_hash, actor, created, last_seen) VALUES (x'01', 'rosdock-user', 'a', 'b')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dir)
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("data directory: %v %v", st.Mode(), err)
	}
	for _, name := range []string{FileName, FileName + "-wal", FileName + "-shm"} {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v, want 0600", name, st.Mode().Perm())
		}
	}
	var mode string
	if err := d.Read().QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Errorf("journal mode %q %v", mode, err)
	}
}

func TestRefusedDataDirectories(t *testing.T) {
	base := t.TempDir()
	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), open, quiet()); err == nil {
		t.Error("world-writable data directory accepted")
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), file, quiet()); err == nil {
		t.Error("file as data directory accepted")
	}
	// The database file must not be a link: it could point anywhere.
	linked := filepath.Join(base, "linked")
	if err := os.Mkdir(linked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "elsewhere.db"), filepath.Join(linked, FileName)); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), linked, quiet()); err == nil {
		t.Error("database file as symlink accepted")
	}
}

func TestWideModeIsNarrowed(t *testing.T) {
	dir := dataDir(t)
	if err := os.WriteFile(filepath.Join(dir, FileName), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	d, err := Open(context.Background(), dir, slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	st, _ := os.Stat(filepath.Join(dir, FileName))
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
	if !bytes.Contains(log.Bytes(), []byte("level=WARN")) {
		t.Errorf("no warning: %s", log.String())
	}
}

func TestMigrationsAreIdempotent(t *testing.T) {
	dir := dataDir(t)
	d := open(t, dir)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d = open(t, dir)
	var v int
	if err := d.Read().QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != SchemaVersion {
		t.Errorf("version %d %v", v, err)
	}
	var n int
	if err := d.Read().QueryRow("SELECT COUNT(*) FROM auth_state").Scan(&n); err != nil || n != 1 {
		t.Errorf("auth_state rows %d %v", n, err)
	}
}

func TestNewerSchemaRefused(t *testing.T) {
	dir := dataDir(t)
	d := open(t, dir)
	if err := d.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec("PRAGMA user_version = 999")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	if _, err := Open(context.Background(), dir, quiet()); err == nil {
		t.Error("database of a newer rosdock opened")
	}
}

func TestFailedWriteRollsBackOnlyItself(t *testing.T) {
	d := open(t, dataDir(t))
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make([]error, 50)
	for i := range errs {
		wg.Go(func() {
			errs[i] = d.Write(ctx, func(tx *sql.Tx) error {
				if _, err := tx.Exec(`INSERT INTO sessions (id_hash, actor, created, last_seen) VALUES (?, 'a', 'b', 'c')`, []byte{byte(i)}); err != nil {
					return err
				}
				if i%5 == 0 {
					return errors.New("refused")
				}
				if i%7 == 0 {
					panic("bad write")
				}
				return nil
			})
		})
	}
	wg.Wait()
	want := 0
	for i, err := range errs {
		bad := i%5 == 0 || i%7 == 0
		if bad != (err != nil) {
			t.Errorf("write %d: err %v", i, err)
		}
		if !bad {
			want++
		}
	}
	var n int
	if err := d.Read().QueryRow("SELECT COUNT(*) FROM sessions").Scan(&n); err != nil || n != want {
		t.Errorf("rows %d, want %d (%v)", n, want, err)
	}
}

func TestReadIsReadOnly(t *testing.T) {
	d := open(t, dataDir(t))
	if _, err := d.Read().Exec(`DELETE FROM auth_state`); err == nil {
		t.Error("write through the read connections succeeded")
	}
}

func TestClose(t *testing.T) {
	d := open(t, dataDir(t))
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.Write(context.Background(), func(*sql.Tx) error { return nil }); !errors.Is(err, ErrClosed) {
		t.Errorf("write after close: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Errorf("second close: %v", err)
	}
}

func TestCanceledWrite(t *testing.T) {
	d := open(t, dataDir(t))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM auth_state`)
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	var n int
	_ = d.Read().QueryRow("SELECT COUNT(*) FROM auth_state").Scan(&n)
	if n != 1 {
		t.Error("canceled write was committed")
	}
}

func TestTime(t *testing.T) {
	tm := time.Date(2026, 12, 12, 9, 30, 1, 234567890, time.FixedZone("CET", 3600))
	s := Time(tm)
	if s != "2026-12-12T08:30:01.234Z" {
		t.Errorf("Time = %s", s)
	}
	back, err := ParseTime(s)
	if err != nil || !back.Equal(tm.Truncate(time.Millisecond)) {
		t.Errorf("ParseTime = %v %v", back, err)
	}
}

// Migration 5 (D-113) keeps the tokens of a database of version 4 and lets the expiry be empty.
func TestMigrationKeepsTokens(t *testing.T) {
	dir := dataDir(t)
	all := migrations
	migrations = all[:4]
	d, err := Open(context.Background(), dir, quiet())
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO api_tokens (id, name, secret_hash, rights, scope_all, expires, created, created_by)
		VALUES (?, ?, x'00', '["agent:read"]', 1, ?, '2026-12-01T00:00:00Z', 'rosdock-user')`
	if err := d.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(insert, "a", "old", "2027-03-01T00:00:00Z")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	d = open(t, dir)
	var name, expires string
	if err := d.Read().QueryRow(`SELECT name, expires FROM api_tokens WHERE id = 'a'`).Scan(&name, &expires); err != nil ||
		name != "old" || expires != "2027-03-01T00:00:00Z" {
		t.Fatalf("after the migration: %q %q %v", name, expires, err)
	}
	if err := d.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(insert, "b", "forever", nil)
		return err
	}); err != nil {
		t.Fatalf("a token without an expiry: %v", err)
	}
}

// Migration 10 keeps the history and lets it take the changes of health (D-174).
func TestMigrationKeepsHistory(t *testing.T) {
	dir := dataDir(t)
	all := migrations
	migrations = all[:9]
	d, err := Open(context.Background(), dir, quiet())
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO container_history (agent, container_id, name, kind, time, exit_code) VALUES ('nas', 'x', 'web', ?, ?, ?)`
	if err := d.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(insert, "stop", "2026-12-01T00:00:00Z", 3)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	d = open(t, dir)
	var kind string
	var code int
	if err := d.Read().QueryRow(`SELECT kind, exit_code FROM container_history WHERE agent = 'nas'`).Scan(&kind, &code); err != nil ||
		kind != "stop" || code != 3 {
		t.Fatalf("after the migration: %q %d %v", kind, code, err)
	}
	for _, k := range []string{"unhealthy", "healthy"} {
		if err := d.Write(context.Background(), func(tx *sql.Tx) error {
			_, err := tx.Exec(insert, k, "2026-12-01T01:00:00Z", nil)
			return err
		}); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
	}
	if err := d.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(insert, "other", "2026-12-01T02:00:00Z", nil)
		return err
	}); err == nil {
		t.Fatal("an unknown kind was taken")
	}
	var n int
	if err := d.Read().QueryRow(`SELECT count(*) FROM sqlite_schema WHERE type = 'index' AND name IN ('container_history_name', 'container_history_time')`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("indexes %d %v", n, err)
	}
}
