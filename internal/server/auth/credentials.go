package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/store"
)

// Factors that can fail; they are recorded in the audit log, never shown at the login.
const (
	FactorPassword   = "password"
	FactorTOTP       = "totp"
	FactorTOTPReused = "totp_reused"
	FactorText       = "text"
)

// Credentials are the configured secrets for login and reconfirmation (prompt 5.2).
type Credentials struct {
	mode     string
	password *verifier // nil if none is set
	totp     []byte    // nil if none is set

	db  *store.DB
	now func() time.Time

	totpMu   sync.Mutex
	lastStep int64 // last accepted TOTP step, persisted (M-AUTH-03)
}

// LoadCredentials reads the login settings from cfg. A password given as plain text is
// hashed with argon2id and a salt kept in the database; only the hash stays in this
// struct (M-AUTH-02). If the login settings changed since the last start, every session
// ends (prompt 5.2) and the audit log says so.
func LoadCredentials(ctx context.Context, cfg *config.Config, db *store.DB, al *audit.Log, log *slog.Logger) (*Credentials, error) {
	c := &Credentials{mode: cfg.String(config.AuthMode), db: db, now: time.Now}
	var salt, stored []byte
	if err := db.Read().QueryRowContext(ctx, `SELECT password_salt, credential_fingerprint, totp_last_step FROM auth_state WHERE id = 1`).
		Scan(&salt, &stored, &c.lastStep); err != nil {
		return nil, fmt.Errorf("read the login state: %w", err)
	}

	switch {
	case cfg.IsSet(config.AuthPassword):
		if len(salt) == 0 {
			salt = make([]byte, hashSaltBytes)
			_, _ = rand.Read(salt)
			if err := db.Write(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec(`UPDATE auth_state SET password_salt = ? WHERE id = 1`, salt)
				return err
			}); err != nil {
				return nil, err
			}
		}
		v, err := newVerifier(hashWithSalt(cfg.String(config.AuthPassword), salt))
		if err != nil {
			return nil, err
		}
		c.password = v
	case cfg.IsSet(config.AuthPasswordHash):
		v, err := newVerifier(cfg.String(config.AuthPasswordHash))
		if err != nil {
			return nil, err
		}
		c.password = v
	}
	if cfg.IsSet(config.AuthTOTPSecret) {
		b, err := config.DecodeTOTPSecret(cfg.String(config.AuthTOTPSecret))
		if err != nil {
			return nil, err
		}
		c.totp = b
	}

	fp := c.fingerprint(cfg)
	if string(fp[:]) == string(stored) {
		return c, nil
	}
	var revoked int64
	if err := db.Write(ctx, func(tx *sql.Tx) error {
		if stored != nil {
			res, err := tx.Exec(`DELETE FROM sessions`)
			if err != nil {
				return err
			}
			if revoked, err = res.RowsAffected(); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE auth_state SET credential_fingerprint = ? WHERE id = 1`, fp[:])
		return err
	}); err != nil {
		return nil, err
	}
	if stored != nil {
		log.Info("the login settings changed; every session has ended", logx.KeyArea, "auth", "sessions", revoked)
		if err := al.Record(ctx, audit.Entry{
			Level: audit.Info, Code: audit.SessionsRevoked, Actor: audit.ActorBot, Result: audit.OK,
			Params: map[string]string{"count": fmt.Sprint(revoked), "reason": "credentials_changed"},
		}); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// fingerprint covers every setting whose change must end all sessions: mode, password,
// TOTP secret and user header. It holds only hashes: the password part is the SHA-256 of
// an argon2id or bcrypt hash, the TOTP part the SHA-256 of a random 160-bit secret.
func (c *Credentials) fingerprint(cfg *config.Config) [32]byte {
	h := sha256.New()
	field := func(b []byte) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	field([]byte("rosdock credentials v1"))
	field([]byte(c.mode))
	if c.password != nil {
		fp := c.password.fingerprint()
		field(fp[:])
	} else {
		field(nil)
	}
	if c.totp != nil {
		fp := sha256.Sum256(c.totp)
		field(fp[:])
	} else {
		field(nil)
	}
	field([]byte(cfg.String(config.AuthProxyUserHeader)))
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// HasPassword reports whether a password is set.
func (c *Credentials) HasPassword() bool { return c.password != nil }

// HasTOTP reports whether a TOTP secret is set.
func (c *Credentials) HasTOTP() bool { return c.totp != nil }

// Check checks password and code against what is set and returns "" or the factor that
// failed. The password is always checked first and in full; a TOTP code is used up only
// together with a right password, so that guessing passwords cannot burn the admin's code.
func (c *Credentials) Check(ctx context.Context, password, code string) (string, error) {
	if c.password != nil {
		ok, err := c.password.verify(ctx, password)
		if err != nil {
			return "", err
		}
		if !ok {
			return FactorPassword, nil
		}
	}
	if c.totp != nil {
		return c.useTOTP(ctx, code)
	}
	return "", nil
}

// useTOTP accepts a code only once: its step must be later than the last accepted one
// (M-AUTH-03). The step is stored before the answer, so a restart does not reopen it.
func (c *Credentials) useTOTP(ctx context.Context, code string) (string, error) {
	c.totpMu.Lock()
	defer c.totpMu.Unlock()
	step, ok := totpMatch(c.totp, code, c.now())
	if !ok {
		return FactorTOTP, nil
	}
	if step <= c.lastStep {
		return FactorTOTPReused, nil
	}
	// The condition in the database decides, not only the step kept here: no row changed
	// means another writer has used this step or a later one.
	used := false
	if err := c.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE auth_state SET totp_last_step = ? WHERE id = 1 AND totp_last_step < ?`, step, step)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		used = n == 0
		return err
	}); err != nil {
		return "", err
	}
	if used {
		return FactorTOTPReused, nil
	}
	c.lastStep = step
	return "", nil
}
