// Package store is the server's SQLite database (architecture 6.4): WAL mode, one writer
// goroutine that batches writes, a pool of read-only connections, and the schema with its
// migrations.
//
// No secret, password, token or private key is ever written here (prompt 5.11); only the
// hashes that architecture 6.4 names.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"

	_ "modernc.org/sqlite" // the SQLite driver without cgo (prompt 4.1)
)

// FileName is the database file inside the data directory.
const FileName = "rosdock.db"

// maxBatch is the largest number of writes committed in one transaction.
const maxBatch = 64

// ErrClosed is returned for writes after Close.
var ErrClosed = errors.New("store: closed")

// DB is the open database.
type DB struct {
	path string
	w    *sql.DB // exactly one connection, used only by the writer goroutine
	r    *sql.DB // read-only connections
	log  *slog.Logger

	jobs    chan job
	stop    chan struct{}
	stopped chan struct{}
	mu      sync.RWMutex // guards closed against concurrent Write and Close
	closed  bool
}

type job struct {
	ctx context.Context
	fn  func(*sql.Tx) error
	res chan error
}

// Open opens or creates the database in dataDir and brings its schema up to date. The data
// directory is created with mode 0700 if it does not exist; a directory that others may
// write to is refused. The database files get mode 0600.
func Open(ctx context.Context, dataDir string, log *slog.Logger) (*DB, error) {
	if err := checkDataDir(dataDir); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, FileName)
	if err := prepareFile(path, log); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path}
	base := u.String() + "?_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"

	w, err := sql.Open("sqlite", base+"&_pragma=journal_mode(WAL)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	if err := w.PingContext(ctx); err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("open %s: %w", FileName, err)
	}
	if err := migrate(ctx, w); err != nil {
		_ = w.Close()
		return nil, err
	}
	// SQLite creates -wal and -shm with the mode of the database file; make sure of it.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Chmod(path+suffix, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
			_ = w.Close()
			return nil, err
		}
	}

	r, err := sql.Open("sqlite", base+"&_pragma=query_only(1)")
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(8)
	if err := r.PingContext(ctx); err != nil {
		_ = w.Close()
		_ = r.Close()
		return nil, err
	}

	d := &DB{
		path: path, w: w, r: r, log: log,
		jobs: make(chan job, maxBatch), stop: make(chan struct{}), stopped: make(chan struct{}),
	}
	go d.writer()
	return d, nil
}

// checkDataDir creates the data directory if needed and refuses one that group or others
// may write to: they could replace the database.
func checkDataDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("cannot create the data directory: %w", err)
	}
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("the data directory is not a directory")
	}
	if st.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("the data directory may be written by others (mode %04o); allow only its owner", st.Mode().Perm())
	}
	return nil
}

// prepareFile creates the database file with mode 0600, or checks the existing one: a
// regular file, not a link. A wider mode is narrowed with a warning.
func prepareFile(path string, log *slog.Logger) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // #nosec G304 -- fixed name in the data directory
	if err == nil {
		return f.Close()
	}
	if !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("cannot create %s: %w", FileName, err)
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", FileName)
	}
	if st.Mode().Perm() != 0o600 {
		if err := os.Chmod(path, 0o600); err != nil {
			return err
		}
		log.Warn("the database file was readable by others; its mode is now 0600", logx.KeyArea, "store",
			"mode", fmt.Sprintf("%04o", st.Mode().Perm()))
	}
	return nil
}

// Path returns the path of the database file.
func (d *DB) Path() string {
	return d.path
}

// Read returns the read-only connections.
func (d *DB) Read() *sql.DB {
	return d.r
}

// Write runs fn in a transaction of the writer goroutine and waits until it is committed.
// Writes that arrive together share one transaction; each runs in its own savepoint, so an
// error rolls back only its own changes.
func (d *DB) Write(ctx context.Context, fn func(*sql.Tx) error) error {
	d.mu.RLock()
	if d.closed {
		d.mu.RUnlock()
		return ErrClosed
	}
	j := job{ctx: ctx, fn: fn, res: make(chan error, 1)}
	select {
	case d.jobs <- j:
		d.mu.RUnlock()
	case <-ctx.Done():
		d.mu.RUnlock()
		return ctx.Err()
	}
	// The writer always answers, also after ctx ends: the change may be committed.
	return <-j.res
}

func (d *DB) writer() {
	defer close(d.stopped)
	for {
		var first job
		select {
		case first = <-d.jobs:
		case <-d.stop:
			// Close waits for writes already queued.
			for {
				select {
				case j := <-d.jobs:
					d.commit([]job{j})
				default:
					return
				}
			}
		}
		batch := []job{first}
	fill:
		for len(batch) < maxBatch {
			select {
			case j := <-d.jobs:
				batch = append(batch, j)
			default:
				break fill
			}
		}
		d.commit(batch)
	}
}

func (d *DB) commit(batch []job) {
	errs := make([]error, len(batch))
	finish := func(common error) {
		for i, j := range batch {
			if errs[i] == nil {
				errs[i] = common
			}
			j.res <- errs[i]
		}
	}
	tx, err := d.w.Begin()
	if err != nil {
		d.log.Error("cannot write to the database; check the data directory and free disk space", logx.KeyArea, "store", "err", err)
		finish(err)
		return
	}
	for i, j := range batch {
		if err := j.ctx.Err(); err != nil {
			errs[i] = err
			continue
		}
		if _, err := tx.Exec("SAVEPOINT w"); err != nil {
			errs[i] = err
			continue
		}
		errs[i] = run(j.fn, tx)
		if errs[i] != nil {
			if _, err := tx.Exec("ROLLBACK TO w"); err != nil {
				_ = tx.Rollback()
				d.log.Error("cannot roll back a failed write; this is a bug in rosdock, please report it", logx.KeyArea, "store", "err", err)
				finish(err)
				return
			}
		}
		if _, err := tx.Exec("RELEASE w"); err != nil {
			_ = tx.Rollback()
			finish(err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		d.log.Error("cannot write to the database; check the data directory and free disk space", logx.KeyArea, "store", "err", err)
		finish(err)
		return
	}
	finish(nil)
}

// run calls fn and turns a panic into an error, so that one bad write cannot stop the writer.
func run(fn func(*sql.Tx) error, tx *sql.Tx) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("store: write panicked: %v", r)
		}
	}()
	return fn(tx)
}

// Close finishes queued writes and closes the database.
func (d *DB) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	d.mu.Unlock()
	close(d.stop)
	<-d.stopped
	return errors.Join(d.r.Close(), d.w.Close())
}

// TimeFormat is how times are stored: UTC, ISO 8601 with Z and milliseconds, fixed width so
// that text order is time order (prompt 8.1).
const TimeFormat = "2006-01-02T15:04:05.000Z"

// Time formats t for the database.
func Time(t time.Time) string {
	return t.UTC().Format(TimeFormat)
}

// ParseTime reads a time written by Time.
func ParseTime(s string) (time.Time, error) {
	return time.Parse(TimeFormat, s)
}
