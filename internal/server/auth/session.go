package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"

	"github.com/rosdock/rosdock/internal/server/store"
)

// Session settings (prompt 5.2, M-AUTH-05).
const (
	// CookieName carries the session ID. The __Host- prefix makes the browser refuse the
	// cookie unless it is Secure, has Path=/ and no Domain, so no other host can set it.
	CookieName = "__Host-rosdock-session"
	// CSRFHeader carries the CSRF token of every state-changing request (M-AUTH-06).
	CSRFHeader = "X-CSRF-Token"

	sessionIDBytes      = 32
	reconfirmFor        = 10 * time.Minute
	touchEvery          = time.Minute // last_seen is written at most this often (prompt 7)
	maxSessionsPerActor = 50
)

// Session is a login. The session ID itself exists only in the cookie and, for one
// request, in memory; the database holds its SHA-256.
type Session struct {
	id               string
	hash             [32]byte
	Actor            string
	Created          time.Time
	LastSeen         time.Time
	ReconfirmedUntil time.Time
}

// Hash identifies the session without its ID, for example to end its streams at logout.
func (s *Session) Hash() [32]byte { return s.hash }

// CSRF returns the CSRF token of the session. It is derived from the session ID with
// HMAC-SHA256, so it is never stored, cannot be guessed without the ID, and does not reveal
// the ID (M-AUTH-06).
func (s *Session) CSRF() string {
	return csrfToken(s.id)
}

func csrfToken(id string) string {
	m := hmac.New(sha256.New, []byte(id))
	m.Write([]byte("rosdock csrf v1"))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Reconfirmed reports whether the reconfirmation of the session is valid at now.
func (s *Session) Reconfirmed(now time.Time) bool {
	return now.Before(s.ReconfirmedUntil)
}

func hashID(id string) [32]byte {
	return sha256.Sum256([]byte(id))
}

// validID reports whether id has the form of a session ID: 32 bytes, base64url without
// padding. Anything else is not looked up.
func validID(id string) bool {
	if len(id) != base64.RawURLEncoding.EncodedLen(sessionIDBytes) {
		return false
	}
	// The decoder skips \r and \n even in strict mode, so the length of the result counts.
	b, err := base64.RawURLEncoding.Strict().DecodeString(id)
	return err == nil && len(b) == sessionIDBytes
}

type sessions struct {
	db   *store.DB
	idle time.Duration
	now  func() time.Time
}

// create stores a new session for actor. An actor keeps at most maxSessionsPerActor
// sessions; the oldest ones end first.
func (s *sessions) create(ctx context.Context, actor string) (*Session, error) {
	b := make([]byte, sessionIDBytes)
	_, _ = rand.Read(b) // crypto/rand.Read never fails (Go 1.24+)
	now := s.now().UTC().Truncate(time.Millisecond)
	sess := &Session{id: base64.RawURLEncoding.EncodeToString(b), Actor: actor, Created: now, LastSeen: now}
	sess.hash = hashID(sess.id)
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO sessions (id_hash, actor, created, last_seen) VALUES (?, ?, ?, ?)`,
			sess.hash[:], actor, store.Time(now), store.Time(now)); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM sessions WHERE actor = ? AND id_hash NOT IN
			(SELECT id_hash FROM sessions WHERE actor = ? ORDER BY created DESC LIMIT ?)`, actor, actor, maxSessionsPerActor)
		return err
	})
	if err != nil {
		return nil, err
	}
	return sess, nil
}

// lookup returns the session with this ID, or nil if there is none or it has expired. An
// expired session is removed.
func (s *sessions) lookup(ctx context.Context, id string) (*Session, error) {
	if !validID(id) {
		return nil, nil
	}
	h := hashID(id)
	var actor, created, lastSeen string
	var reconfirmed sql.NullString
	err := s.db.Read().QueryRowContext(ctx, `SELECT actor, created, last_seen, reconfirmed_until FROM sessions WHERE id_hash = ?`, h[:]).
		Scan(&actor, &created, &lastSeen, &reconfirmed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sess := &Session{id: id, hash: h, Actor: actor}
	if sess.Created, err = store.ParseTime(created); err != nil {
		return nil, err
	}
	if sess.LastSeen, err = store.ParseTime(lastSeen); err != nil {
		return nil, err
	}
	if reconfirmed.Valid {
		if sess.ReconfirmedUntil, err = store.ParseTime(reconfirmed.String); err != nil {
			return nil, err
		}
	}
	if s.now().Sub(sess.LastSeen) >= s.idle {
		return nil, s.remove(ctx, h)
	}
	return sess, nil
}

// touch records activity. It writes only if the last write is older than touchEvery and
// reports whether it did, so that the caller can refresh the cookie.
func (s *sessions) touch(ctx context.Context, sess *Session) (bool, error) {
	now := s.now().UTC().Truncate(time.Millisecond)
	if now.Sub(sess.LastSeen) < touchEvery {
		return false, nil
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE sessions SET last_seen = ? WHERE id_hash = ?`, store.Time(now), sess.hash[:])
		return err
	})
	if err != nil {
		return false, err
	}
	sess.LastSeen = now
	return true, nil
}

func (s *sessions) remove(ctx context.Context, h [32]byte) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM sessions WHERE id_hash = ?`, h[:])
		return err
	})
}

func (s *sessions) setReconfirmed(ctx context.Context, sess *Session, until time.Time) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE sessions SET reconfirmed_until = ? WHERE id_hash = ?`, store.Time(until), sess.hash[:])
		return err
	})
	if err == nil {
		sess.ReconfirmedUntil = until
	}
	return err
}

// cleanup removes expired sessions.
func (s *sessions) cleanup(ctx context.Context) (int64, error) {
	var n int64
	cutoff := store.Time(s.now().Add(-s.idle))
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM sessions WHERE last_seen <= ?`, cutoff)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	return n, err
}
