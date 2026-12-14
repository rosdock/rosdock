// Package tokens holds the machine tokens of the API for automation (prompt 5.8, threat
// model M-API-01 … M-API-05): created in the UI after reconfirmation, shown once, stored
// only as a hash; each with rights, a scope, an expiry and optional client ranges; limited
// per token; every request in the audit log.
package tokens

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/store"
)

// The rights of prompt 5.8.
const (
	RightRead    = "agent:read"
	RightInvite  = "agent:invite"
	RightReplace = "agent:replace"
)

// Rights lists every right.
var Rights = []string{RightRead, RightInvite, RightReplace}

// Limits.
const (
	Prefix          = "rdt1"
	MaxExpiryDays   = 365 // D-52; without an expiry only on purpose (D-113)
	DefaultDays     = 90
	// NeverParam stands for the expiry in the audit log of a token that never expires.
	NeverParam = "never"
	maxTokens       = 200
	perMinute       = 60.0 // requests per token (D-52) …
	burst           = 30.0 // … with this burst
	lastUsedEvery   = time.Minute
	idSize          = 16
	secretSize      = 32
	maxScopeEntries = 64
)

// Error codes, translated by the UI and shown to API clients.
const (
	CodeInvalid      = "token.invalid"       // the same answer for every request without a valid token (M-API-02)
	CodeRight        = "token.right_missing" // valid token without the right
	CodeRateLimited  = "token.rate_limited"
	CodeName         = "token.name.invalid"
	CodeNameTaken    = "token.name.taken"
	CodeRights       = "token.rights.invalid"
	CodeScope        = "token.scope.invalid"
	CodeExpiry       = "token.expiry.invalid"
	CodeCIDRs        = "token.cidrs.invalid"
	CodeTooMany      = "token.too_many"
	CodeTokenUnknown = "token.not_found"
)

// Codes lists the codes, for the test of the translations.
var Codes = []string{CodeInvalid, CodeRight, CodeRateLimited, CodeName, CodeNameTaken, CodeRights, CodeScope, CodeExpiry, CodeCIDRs, CodeTooMany, CodeTokenUnknown}

// Token is a machine token without its secret.
type Token struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Rights    []string  `json:"rights"`
	All       bool      `json:"scope_all"`
	Sites     []string  `json:"scope_sites"`
	Names     []string  `json:"scope_names"` // patterns with * and ?
	CIDRs     []string  `json:"allowed_cidrs"`
	Expires   time.Time `json:"expires,omitzero"` // zero: never expires (D-113)
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"created_by"`
	LastUsed  time.Time `json:"last_used,omitzero"`
	Revoked   time.Time `json:"revoked,omitzero"`

	hash     []byte
	prefixes []netip.Prefix
}

// Expired reports whether the token has expired at now; one without an expiry never does.
func (t *Token) Expired(now time.Time) bool {
	return !t.Expires.IsZero() && !now.Before(t.Expires)
}

// Actor is the name of the token in the audit log and in commits (prompt 5.2).
func (t *Token) Actor() string {
	return "api:" + t.Name
}

// Has reports whether the token has the right.
func (t *Token) Has(right string) bool {
	return slices.Contains(t.Rights, right)
}

// InScope reports whether an agent with this name and site is in the token's scope.
func (t *Token) InScope(agent, site string) bool {
	if t.All {
		return true
	}
	if site != "" && slices.Contains(t.Sites, site) {
		return true
	}
	for _, p := range t.Names {
		if ok, err := path.Match(p, agent); err == nil && ok {
			return true
		}
	}
	return false
}

// SiteInScope reports whether the token may put an agent into this site: only a token for
// all agents or one whose scope names the site. A name pattern alone does not choose sites
// (separate review of A3).
func (t *Token) SiteInScope(site string) bool {
	return t.All || slices.Contains(t.Sites, site)
}

// Service creates, checks and revokes tokens.
type Service struct {
	db      *store.DB
	audit   *audit.Log
	log     *slog.Logger
	trusted []netip.Prefix
	now     func() time.Time

	mu         sync.Mutex
	buckets    map[string]*bucket
	lastUsed   map[string]time.Time
	refused    map[string]*refusal
	swept      time.Time // last cleanup of refused
	maxRefused int       // bound of refused, maxRefused outside tests
}

type bucket struct {
	tokens  float64
	updated time.Time
}

type refusal struct {
	count int
	last  time.Time
}

// New returns the service.
func New(db *store.DB, al *audit.Log, log *slog.Logger, trusted []netip.Prefix) *Service {
	return &Service{db: db, audit: al, log: log.With(logx.KeyArea, "tokens"), trusted: trusted, now: time.Now,
		buckets: map[string]*bucket{}, lastUsed: map[string]time.Time{}, refused: map[string]*refusal{}, maxRefused: maxRefused}
}

// CreateRequest describes a new token.
type CreateRequest struct {
	Name        string   `json:"name"`
	Rights      []string `json:"rights"`
	All         bool     `json:"scope_all"`
	Sites       []string `json:"scope_sites"`
	Names       []string `json:"scope_names"`
	CIDRs       []string `json:"allowed_cidrs"`
	ExpiresDays int      `json:"expires_days"`
	// NeverExpires must be chosen on purpose, with no days (D-113): a client that forgets the
	// days gets an error, not a token without an end.
	NeverExpires bool `json:"never_expires"`
}

// RequestError is a refused request with its code.
type RequestError struct{ Code string }

func (e *RequestError) Error() string { return "tokens: " + e.Code }

var (
	namePattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)
	patternPattern = regexp.MustCompile(`^[a-z0-9.*?-]{1,253}$`)
)

func (req *CreateRequest) check() ([]netip.Prefix, error) {
	if !namePattern.MatchString(req.Name) {
		return nil, &RequestError{CodeName}
	}
	if len(req.Rights) == 0 || len(req.Rights) > len(Rights) {
		return nil, &RequestError{CodeRights}
	}
	seen := map[string]bool{}
	for _, r := range req.Rights {
		if !slices.Contains(Rights, r) || seen[r] {
			return nil, &RequestError{CodeRights}
		}
		seen[r] = true
	}
	// "All agents" must be chosen on purpose; otherwise sites or name patterns (D-52).
	if req.All == (len(req.Sites)+len(req.Names) > 0) || len(req.Sites) > maxScopeEntries || len(req.Names) > maxScopeEntries {
		return nil, &RequestError{CodeScope}
	}
	for _, s := range req.Sites {
		if !rosdockyml.SitePattern.MatchString(s) {
			return nil, &RequestError{CodeScope}
		}
	}
	for _, p := range req.Names {
		if !patternPattern.MatchString(p) {
			return nil, &RequestError{CodeScope}
		}
		if _, err := path.Match(p, ""); err != nil {
			return nil, &RequestError{CodeScope}
		}
	}
	if req.NeverExpires {
		if req.ExpiresDays != 0 {
			return nil, &RequestError{CodeExpiry}
		}
	} else if req.ExpiresDays < 1 || req.ExpiresDays > MaxExpiryDays {
		return nil, &RequestError{CodeExpiry}
	}
	if len(req.CIDRs) > maxScopeEntries {
		return nil, &RequestError{CodeCIDRs}
	}
	var out []netip.Prefix
	for _, c := range req.CIDRs {
		p, err := parsePrefix(c)
		if err != nil {
			return nil, &RequestError{CodeCIDRs}
		}
		out = append(out, p)
	}
	return out, nil
}

func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil || p.Masked() != p || p.Addr().Zone() != "" {
			return netip.Prefix{}, errors.New("invalid range")
		}
		return p, nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Prefix{}, errors.New("invalid address")
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

var b64 = base64.RawURLEncoding.Strict()

// Create makes a token. The whole token is returned only here (prompt 5.8); the database
// holds its SHA-256.
func (s *Service) Create(ctx context.Context, req CreateRequest, actor string) (string, *Token, error) {
	prefixes, err := req.check()
	if err != nil {
		return "", nil, err
	}
	// Revoked and expired tokens do not count: they no longer work.
	var n int
	if err := s.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM api_tokens WHERE revoked IS NULL AND (expires IS NULL OR expires > ?)`,
		store.Time(s.now())).Scan(&n); err != nil {
		return "", nil, err
	}
	if n >= maxTokens {
		return "", nil, &RequestError{CodeTooMany}
	}
	var id [idSize]byte
	var secret [secretSize]byte
	_, _ = rand.Read(id[:]) // crypto/rand.Read never fails (Go 1.24+)
	_, _ = rand.Read(secret[:])
	tok := Prefix + "." + b64.EncodeToString(id[:]) + "." + b64.EncodeToString(secret[:])
	sum := sha256.Sum256([]byte(tok))
	now := s.now().UTC()
	t := &Token{ID: b64.EncodeToString(id[:]), Name: req.Name, Rights: req.Rights, All: req.All, Sites: nonNil(req.Sites), Names: nonNil(req.Names),
		CIDRs: canonical(prefixes), Created: now, CreatedBy: actor, prefixes: prefixes}
	expires, expiresParam := sql.NullString{}, NeverParam
	if !req.NeverExpires {
		t.Expires = now.AddDate(0, 0, req.ExpiresDays)
		expires = sql.NullString{String: store.Time(t.Expires), Valid: true}
		expiresParam = expires.String
	}
	rights, _ := json.Marshal(t.Rights)
	sites, _ := json.Marshal(t.Sites)
	names, _ := json.Marshal(t.Names)
	cidrs, _ := json.Marshal(t.CIDRs)
	all := 0
	if t.All {
		all = 1
	}
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM api_tokens WHERE name = ?`, t.Name).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			return &RequestError{CodeNameTaken}
		}
		_, err := tx.Exec(`INSERT INTO api_tokens (id, name, secret_hash, rights, scope_all, scope_sites, scope_names, allowed_cidrs, expires, created, created_by)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, t.Name, sum[:], string(rights), all, string(sites), string(names), string(cidrs),
			expires, store.Time(now), actor)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	if err := s.audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.TokenCreated, Actor: actor, Result: audit.OK,
		Params: map[string]string{"name": t.Name, "rights": strings.Join(t.Rights, ","), "expires": expiresParam}}); err != nil {
		return "", nil, err
	}
	return tok, t, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func canonical(ps []netip.Prefix) []string {
	out := []string{}
	for _, p := range ps {
		out = append(out, p.String())
	}
	return out
}

// List returns every token, newest first, without secrets.
func (s *Service) List(ctx context.Context) ([]Token, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT id, name, secret_hash, rights, scope_all, scope_sites, scope_names, allowed_cidrs,
		expires, created, created_by, last_used, revoked FROM api_tokens ORDER BY created DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		t, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

type scanner interface {
	Scan(dest ...any) error
}

func scan(row scanner) (*Token, error) {
	var t Token
	var rights, sites, names, cidrs, created string
	var all int
	var expires, lastUsed, revoked sql.NullString
	if err := row.Scan(&t.ID, &t.Name, &t.hash, &rights, &all, &sites, &names, &cidrs, &expires, &created, &t.CreatedBy, &lastUsed, &revoked); err != nil {
		return nil, err
	}
	t.All = all == 1
	for _, f := range []struct {
		raw string
		dst *[]string
	}{{rights, &t.Rights}, {sites, &t.Sites}, {names, &t.Names}, {cidrs, &t.CIDRs}} {
		if err := json.Unmarshal([]byte(f.raw), f.dst); err != nil {
			return nil, err
		}
	}
	for _, c := range t.CIDRs {
		p, err := parsePrefix(c)
		if err != nil {
			return nil, fmt.Errorf("tokens: stored range: %w", err)
		}
		t.prefixes = append(t.prefixes, p)
	}
	var err error
	if expires.Valid {
		if t.Expires, err = store.ParseTime(expires.String); err != nil {
			return nil, err
		}
	}
	if t.Created, err = store.ParseTime(created); err != nil {
		return nil, err
	}
	if lastUsed.Valid {
		t.LastUsed, _ = store.ParseTime(lastUsed.String)
	}
	if revoked.Valid {
		t.Revoked, _ = store.ParseTime(revoked.String)
	}
	return &t, nil
}

// Revoke ends a token at once. No reconfirmation: it is the safe direction (D-52).
func (s *Service) Revoke(ctx context.Context, id, actor string) error {
	var name string
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT name FROM api_tokens WHERE id = ? AND revoked IS NULL`, id).Scan(&name); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return &RequestError{CodeTokenUnknown}
			}
			return err
		}
		_, err := tx.Exec(`UPDATE api_tokens SET revoked = ? WHERE id = ?`, store.Time(s.now()), id)
		return err
	})
	if err != nil {
		return err
	}
	return s.audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.TokenRevoked, Actor: actor, Result: audit.OK,
		Params: map[string]string{"name": name}})
}

type ctxKey struct{}

// From returns the token of a request that passed WrapToken.
func From(ctx context.Context) *Token {
	t, _ := ctx.Value(ctxKey{}).(*Token)
	return t
}

// check returns the token of the Authorization header, or nil. Every way to fail looks the
// same from outside.
func (s *Service) check(ctx context.Context, r *http.Request, ip netip.Addr) *Token {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return nil
	}
	raw, ok := strings.CutPrefix(values[0], "Bearer ")
	if !ok || len(raw) > 200 {
		return nil
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 || parts[0] != Prefix {
		return nil
	}
	if id, err := b64.DecodeString(parts[1]); err != nil || len(id) != idSize {
		return nil
	}
	if secret, err := b64.DecodeString(parts[2]); err != nil || len(secret) != secretSize {
		return nil
	}
	t, err := scan(s.db.Read().QueryRowContext(ctx, `SELECT id, name, secret_hash, rights, scope_all, scope_sites, scope_names, allowed_cidrs,
		expires, created, created_by, last_used, revoked FROM api_tokens WHERE id = ?`, parts[1]))
	sum := sha256.Sum256([]byte(raw))
	if err != nil {
		// Compare anyway, so that a missing token takes the same time as a wrong one.
		subtle.ConstantTimeCompare(sum[:], make([]byte, len(sum)))
		return nil
	}
	if subtle.ConstantTimeCompare(t.hash, sum[:]) != 1 || !t.Revoked.IsZero() || t.Expired(s.now()) {
		return nil
	}
	if len(t.prefixes) > 0 && !slices.ContainsFunc(t.prefixes, func(p netip.Prefix) bool { return p.Contains(ip) }) {
		return nil
	}
	return t
}

// statusWriter records the status of an answer for the audit log.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// WrapToken implements httpserver.TokenGuard (prompt 5.8, M-API-01 … M-API-04).
func (s *Service) WrapToken(right string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		ip := auth.ClientAddr(r, s.trusted)
		t := s.check(ctx, r, ip)
		if t == nil {
			s.refuse(ctx, ip)
			w.Header().Set("WWW-Authenticate", `Bearer realm="rosdock"`)
			httpserver.WriteError(w, http.StatusUnauthorized, CodeInvalid, nil)
			return
		}
		sw := &statusWriter{ResponseWriter: w}
		defer func() { s.used(context.WithoutCancel(ctx), t, r, sw.status, ip) }()
		if wait, ok := s.allow(t.ID); !ok {
			secs := int(wait.Seconds()) + 1
			sw.Header().Set("Retry-After", strconv.Itoa(secs))
			httpserver.WriteError(sw, http.StatusTooManyRequests, CodeRateLimited, map[string]string{"seconds": strconv.Itoa(secs)})
			return
		}
		if right != "" && !t.Has(right) {
			httpserver.WriteError(sw, http.StatusForbidden, CodeRight, map[string]string{"right": right})
			return
		}
		h.ServeHTTP(sw, r.WithContext(context.WithValue(ctx, ctxKey{}, t)))
	})
}

// allow applies the limit of one token.
func (s *Service) allow(id string) (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	b := s.buckets[id]
	if b == nil {
		b = &bucket{tokens: burst, updated: now}
		s.buckets[id] = b
	}
	b.tokens = min(burst, b.tokens+now.Sub(b.updated).Minutes()*perMinute)
	b.updated = now
	if b.tokens < 1 {
		return time.Duration((1 - b.tokens) / perMinute * float64(time.Minute)), false
	}
	b.tokens--
	return 0, true
}

// used writes every request to the audit log (prompt 5.8) and the last use at most once a
// minute.
func (s *Service) used(ctx context.Context, t *Token, r *http.Request, status int, ip netip.Addr) {
	if status == 0 {
		status = http.StatusOK
	}
	result := audit.OK
	if status >= 400 {
		result = audit.Rejected
	}
	_ = s.audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.TokenUsed, Actor: t.Actor(), Result: result,
		Params: map[string]string{"method": r.Method, "path": clip(r.URL.EscapedPath(), 300), "status": strconv.Itoa(status), "ip": ip.String()}})
	s.mu.Lock()
	due := s.now().Sub(s.lastUsed[t.ID]) >= lastUsedEvery
	if due {
		s.lastUsed[t.ID] = s.now()
	}
	s.mu.Unlock()
	if due {
		_ = s.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE api_tokens SET last_used = ? WHERE id = ?`, store.Time(s.now()), t.ID)
			return err
		})
	}
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// maxRefused bounds the addresses whose refusals are counted one by one.
const maxRefused = 10_000

// refusalKey groups addresses like the login limits: one IPv4 address, or one IPv6 /64,
// which a single sender usually has in full.
func refusalKey(ip netip.Addr) string {
	ip = ip.Unmap().WithZone("")
	if ip.Is4() {
		return ip.String()
	}
	p, _ := ip.Prefix(64)
	return p.String()
}

// refuse records requests without a valid token, at most once a minute per address with
// their number, so that guessing fills neither the audit log nor the console. The table is
// swept at most once a minute and never holds more than maxRefused addresses: beyond that,
// new addresses share the entry "*", so that a flood from many addresses costs neither
// memory nor time under the lock.
func (s *Service) refuse(ctx context.Context, ip netip.Addr) {
	key := refusalKey(ip)
	s.mu.Lock()
	now := s.now()
	if now.Sub(s.swept) >= time.Minute {
		s.swept = now
		for k, v := range s.refused {
			if now.Sub(v.last) >= time.Minute {
				delete(s.refused, k)
			}
		}
	}
	if s.refused[key] == nil && len(s.refused) >= s.maxRefused {
		key = "*"
	}
	e := s.refused[key]
	due := false
	n := 0
	switch {
	case e == nil:
		s.refused[key] = &refusal{last: now}
		due, n = true, 1
	default:
		e.count++
		if now.Sub(e.last) >= time.Minute {
			due, n = true, e.count
			e.count, e.last = 0, now
		}
	}
	s.mu.Unlock()
	if due {
		s.log.Warn("a request to the machine API without a valid token was refused", "ip", key, "count", n)
		_ = s.audit.Record(ctx, audit.Entry{Level: audit.Warn, Code: audit.TokenRefused, Actor: audit.ActorBot, Result: audit.Rejected,
			Params: map[string]string{"ip": key, "count": strconv.Itoa(n)}})
	}
}
