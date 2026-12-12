package auth

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base32"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/passhash"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/store"
)

const testPassword = "correct horse battery staple"

// rfcSecret is the SHA-1 secret of RFC 6238, appendix B, in base32. Encoded at run time, so
// that gitleaks does not take the published test value for a key.
var rfcSecret = base32.StdEncoding.EncodeToString([]byte("12345678901234567890"))

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)) }

type env struct {
	db    *store.DB
	audit *audit.Log
	dir   string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	// A directory below t.TempDir: rosdock creates it with 0700. t.TempDir itself has 0777 minus
	// the umask, which a runner with umask 0 leaves open to everyone (refused by the store).
	dir := filepath.Join(t.TempDir(), "data")
	db, err := store.Open(context.Background(), dir, quiet())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &env{db: db, audit: audit.New(db, quiet()), dir: dir}
}

func (e *env) reopen(t *testing.T) {
	t.Helper()
	_ = e.db.Close()
	db, err := store.Open(context.Background(), e.dir, quiet())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	e.db, e.audit = db, audit.New(db, quiet())
}

func cfgFor(t *testing.T, extra ...string) *config.Config {
	t.Helper()
	env := append([]string{"ROSDOCK_CORE_HOST_NAME=rosdock.example.org", "ROSDOCK_HTTP_UI_URL=https://rosdock.example.com"}, extra...)
	cfg, err := config.Load(config.Server, env, func(string) ([]byte, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func (e *env) credentials(t *testing.T, cfg *config.Config) *Credentials {
	t.Helper()
	c, err := LoadCredentials(context.Background(), cfg, e.db, e.audit, quiet())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestHashPassword(t *testing.T) {
	h := HashPassword(testPassword)
	p, err := passhash.Parse(h)
	if err != nil {
		t.Fatalf("own hash refused: %v", err)
	}
	if p.Algorithm != passhash.Argon2id || p.MemoryKiB != hashMemoryKiB || p.Passes != hashPasses || len(p.Salt) != hashSaltBytes {
		t.Errorf("parameters %+v", p)
	}
	if HashPassword(testPassword) == h {
		t.Error("two hashes of the same password are equal: no random salt")
	}
	v, _ := newVerifier(h)
	for pw, want := range map[string]bool{testPassword: true, testPassword + " ": false, "": false, strings.ToUpper(testPassword): false} {
		if ok, err := v.verify(context.Background(), pw); err != nil || ok != want {
			t.Errorf("%q: %v %v", pw, ok, err)
		}
	}
}

func TestBcrypt(t *testing.T) {
	b, err := bcrypt.GenerateFromPassword([]byte(testPassword), 10)
	if err != nil {
		t.Fatal(err)
	}
	v, err := newVerifier(string(b))
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 100)
	for pw, want := range map[string]bool{testPassword: true, "wrong password for bcrypt": false, long: false} {
		if ok, err := v.verify(context.Background(), pw); err != nil || ok != want {
			t.Errorf("%q: %v %v", pw, ok, err)
		}
	}
}

func TestTOTPVectors(t *testing.T) {
	secret, _ := config.DecodeTOTPSecret(rfcSecret)
	cases := map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037"}
	for unix, want := range cases {
		if got := totpCode(secret, totpStepAt(time.Unix(unix, 0))); got != want {
			t.Errorf("t=%d: %s, want %s", unix, got, want)
		}
	}
}

func TestTOTPWindow(t *testing.T) {
	secret, _ := config.DecodeTOTPSecret(rfcSecret)
	now := time.Unix(1_800_000_000, 0)
	cur := totpStepAt(now)
	for d := int64(-3); d <= 3; d++ {
		code := totpCode(secret, cur+d)
		step, ok := totpMatch(secret, code, now)
		want := d >= -1 && d <= 1
		if ok != want || (ok && step != cur+d) {
			t.Errorf("step %+d: ok=%v step=%d", d, ok, step)
		}
	}
	for _, bad := range []string{"", "12345", "1234567", "abcdef", "12 34 5x", "-12345"} {
		if _, ok := totpMatch(secret, bad, now); ok {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, ok := totpMatch(secret, totpCode(secret, cur)[:3]+" "+totpCode(secret, cur)[3:], now); !ok {
		t.Error("code with a space refused")
	}
}

func TestNewTOTPSecret(t *testing.T) {
	s := NewTOTPSecret()
	b, err := config.DecodeTOTPSecret(s)
	if err != nil || len(b) != 20 {
		t.Fatalf("%s: %v %d", s, err, len(b))
	}
	u := OTPAuthURL(s, "rosdock.example.com")
	if !strings.HasPrefix(u, "otpauth://totp/rosdock:rosdock.example.com?") || !strings.Contains(u, "secret="+s) ||
		!strings.Contains(u, "issuer=rosdock") || !strings.Contains(u, "digits=6") || !strings.Contains(u, "period=30") {
		t.Errorf("url = %s", u)
	}
}

// M-AUTH-03: each code only once, also after a restart.
func TestTOTPOnlyOnce(t *testing.T) {
	e := newEnv(t)
	cfg := cfgFor(t, "ROSDOCK_AUTH_PASSWORD="+testPassword, "ROSDOCK_AUTH_TOTP_SECRET="+rfcSecret)
	c := e.credentials(t, cfg)
	now := time.Unix(1_800_000_000, 0)
	c.now = func() time.Time { return now }
	secret, _ := config.DecodeTOTPSecret(rfcSecret)
	code := totpCode(secret, totpStepAt(now))
	ctx := context.Background()

	if f, err := c.Check(ctx, testPassword, code); err != nil || f != "" {
		t.Fatalf("first use: %q %v", f, err)
	}
	if f, _ := c.Check(ctx, testPassword, code); f != FactorTOTPReused {
		t.Errorf("second use: %q", f)
	}
	// The code of the previous step is older than the used one: also refused.
	if f, _ := c.Check(ctx, testPassword, totpCode(secret, totpStepAt(now)-1)); f != FactorTOTPReused {
		t.Errorf("older code: %q", f)
	}
	// After a restart the step is still known.
	e.reopen(t)
	c = e.credentials(t, cfg)
	c.now = func() time.Time { return now }
	if f, _ := c.Check(ctx, testPassword, code); f != FactorTOTPReused {
		t.Errorf("after restart: %q", f)
	}
	// The next step works.
	if f, _ := c.Check(ctx, testPassword, totpCode(secret, totpStepAt(now)+1)); f != "" {
		t.Errorf("next step: %q", f)
	}
	// The database decides: a step that another writer has used is refused, even though
	// this Credentials has not seen it.
	if err := e.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE auth_state SET totp_last_step = ? WHERE id = 1`, totpStepAt(now)+5)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(4 * totpStep * time.Second)
	if f, _ := c.Check(ctx, testPassword, totpCode(secret, totpStepAt(now))); f != FactorTOTPReused {
		t.Errorf("step used by another writer: %q", f)
	}
}

// A wrong password does not use up the TOTP code.
func TestWrongPasswordKeepsCode(t *testing.T) {
	e := newEnv(t)
	c := e.credentials(t, cfgFor(t, "ROSDOCK_AUTH_PASSWORD="+testPassword, "ROSDOCK_AUTH_TOTP_SECRET="+rfcSecret))
	now := time.Unix(1_800_000_000, 0)
	c.now = func() time.Time { return now }
	secret, _ := config.DecodeTOTPSecret(rfcSecret)
	code := totpCode(secret, totpStepAt(now))
	if f, _ := c.Check(context.Background(), "wrong password, long enough", code); f != FactorPassword {
		t.Errorf("wrong password: %q", f)
	}
	if f, _ := c.Check(context.Background(), testPassword, code); f != "" {
		t.Errorf("right password after a wrong one: %q", f)
	}
	if f, _ := c.Check(context.Background(), testPassword, "000000"); f != FactorTOTP && f != FactorTOTPReused {
		t.Errorf("wrong code: %q", f)
	}
}

// M-AUTH-02: a plain password is hashed with a stored salt; the database never holds it.
func TestPlainPasswordIsHashed(t *testing.T) {
	e := newEnv(t)
	cfg := cfgFor(t, "ROSDOCK_AUTH_PASSWORD="+testPassword)
	c := e.credentials(t, cfg)
	if c.password.hash.Algorithm != passhash.Argon2id {
		t.Error("plain password not hashed with argon2id")
	}
	if f, _ := c.Check(context.Background(), testPassword, ""); f != "" {
		t.Errorf("password refused: %q", f)
	}
	// Same salt after a restart: the fingerprint is stable and sessions survive.
	addSession(t, e.db)
	e.reopen(t)
	_ = e.credentials(t, cfg)
	if n := countSessions(t, e.db); n != 1 {
		t.Errorf("sessions after restart with the same password: %d", n)
	}
}

// Prompt 5.2: a change of password or TOTP secret ends every session.
func TestCredentialChangeEndsSessions(t *testing.T) {
	e := newEnv(t)
	steps := [][]string{
		{"ROSDOCK_AUTH_PASSWORD=" + testPassword},
		{"ROSDOCK_AUTH_PASSWORD=another password, also long"},
		{"ROSDOCK_AUTH_PASSWORD=another password, also long", "ROSDOCK_AUTH_TOTP_SECRET=" + rfcSecret},
		{"ROSDOCK_AUTH_PASSWORD=another password, also long", "ROSDOCK_AUTH_TOTP_SECRET=" + strings.Repeat("A", 32)},
		{"ROSDOCK_AUTH_PASSWORD_HASH=" + HashPassword(testPassword), "ROSDOCK_AUTH_TOTP_SECRET=" + strings.Repeat("A", 32)},
		{"ROSDOCK_AUTH_MODE=proxy", "ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=10.0.0.1", "ROSDOCK_AUTH_PROXY_USER_HEADER=Remote-User"},
		{"ROSDOCK_AUTH_MODE=proxy", "ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=10.0.0.1", "ROSDOCK_AUTH_PROXY_USER_HEADER=X-Forwarded-User"},
	}
	_ = e.credentials(t, cfgFor(t, steps[0]...))
	for i, s := range steps[1:] {
		addSession(t, e.db)
		_ = e.credentials(t, cfgFor(t, s...))
		if n := countSessions(t, e.db); n != 0 {
			t.Errorf("step %d: %d sessions left", i+1, n)
		}
	}
	entries, _, err := e.audit.Query(context.Background(), audit.Filter{Code: audit.SessionsRevoked})
	if err != nil || len(entries) != len(steps)-1 || entries[0].Params["count"] != "1" {
		t.Errorf("audit: %d entries %v", len(entries), err)
	}
	// Changing only the proxy ranges does not end sessions.
	addSession(t, e.db)
	_ = e.credentials(t, cfgFor(t, "ROSDOCK_AUTH_MODE=proxy", "ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=10.0.0.2", "ROSDOCK_AUTH_PROXY_USER_HEADER=X-Forwarded-User"))
	if n := countSessions(t, e.db); n != 1 {
		t.Errorf("unrelated change ended sessions: %d left", n)
	}
}

func TestDatabaseHoldsNoSecret(t *testing.T) {
	e := newEnv(t)
	c := e.credentials(t, cfgFor(t, "ROSDOCK_AUTH_PASSWORD="+testPassword, "ROSDOCK_AUTH_TOTP_SECRET="+rfcSecret))
	now := time.Unix(1_800_000_000, 0)
	c.now = func() time.Time { return now }
	secret, _ := config.DecodeTOTPSecret(rfcSecret)
	_, _ = c.Check(context.Background(), testPassword, totpCode(secret, totpStepAt(now)))
	_ = e.db.Close()
	assertNoCanary(t, e.dir, testPassword, rfcSecret, string(secret))
}

func addSession(t *testing.T, db *store.DB) {
	t.Helper()
	if err := db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO sessions (id_hash, actor, created, last_seen) VALUES (randomblob(32), 'rosdock-user', 'a', 'b')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func countSessions(t *testing.T, db *store.DB) int {
	t.Helper()
	var n int
	if err := db.Read().QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
