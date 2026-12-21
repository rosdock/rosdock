package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/store"
)

// Options for New.
type Options struct {
	Config  *config.Config
	DB      *store.DB
	Audit   *audit.Log
	Log     *slog.Logger
	Version string
	Commit  string
	Debug   bool
	// Zones are the time zones of the UI (prompt 8.1), given to the browser with the session.
	Zones Zones
}

// Zones say in which time zone the UI shows times (prompt 8.1).
type Zones struct {
	Mode   string `json:"mode"`   // default of the UI: browser, server or host (ROSDOCK_UI_DEFAULT_TIMEZONE_MODE)
	Server string `json:"server"` // the server's zone from TZ, an IANA name; UTC without TZ
}

// Auth is the login of the server. It implements httpserver.Guard.
type Auth struct {
	mode       string
	creds      *Credentials
	sessions   *sessions
	limiter    *Limiter
	audit      *audit.Log
	log        *slog.Logger
	trusted    []netip.Prefix
	userHeader string
	logoutURL  string // mode proxy: sign-out address of the login proxy, may be empty (D-111)
	origin     string
	idle       time.Duration
	now        func() time.Time
	version    string
	commit     string
	debug      bool
	zones      Zones

	mu       sync.Mutex
	onLogout []func([32]byte)
	rateN    int
	rateLast time.Time
}

// New loads the credentials and returns the login. It ends every session if the login
// settings changed (prompt 5.2).
func New(ctx context.Context, o Options) (*Auth, error) {
	creds, err := LoadCredentials(ctx, o.Config, o.DB, o.Audit, o.Log)
	if err != nil {
		return nil, err
	}
	idle := time.Duration(o.Config.Int(config.AuthSessionIdleHours)) * time.Hour
	a := &Auth{
		mode:       o.Config.String(config.AuthMode),
		creds:      creds,
		sessions:   &sessions{db: o.DB, idle: idle, now: time.Now},
		limiter:    NewLimiter(),
		audit:      o.Audit,
		log:        o.Log,
		trusted:    o.Config.Prefixes(config.HTTPTrustedProxyCIDRs),
		userHeader: o.Config.String(config.AuthProxyUserHeader),
		logoutURL:  o.Config.String(config.AuthProxyLogoutURL),
		origin:     httpserver.Origin(o.Config.String(config.HTTPUIURL)),
		idle:       idle,
		now:        time.Now,
		version:    o.Version,
		commit:     o.Commit,
		debug:      o.Debug,
		zones:      o.Zones,
	}
	return a, nil
}

// OnLogout registers fn, called with the hash of a session that ended by logout, so that
// its streams close at once (M-AUTH-11).
func (a *Auth) OnLogout(fn func([32]byte)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.onLogout = append(a.onLogout, fn)
}

// RunCleanup removes expired sessions at once and then every hour until ctx ends.
func (a *Auth) RunCleanup(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if n, err := a.sessions.cleanup(ctx); err == nil && n > 0 {
			a.log.Debug("expired sessions removed", logx.KeyArea, "auth", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Error codes of the login, translated by the UI.
const (
	codeSessionMissing    = "auth.session.missing"
	codeCSRF              = "auth.csrf.invalid"
	codeOrigin            = "auth.origin.invalid"
	codeReconfirmRequired = "auth.reconfirm.required"
	codeReconfirmInvalid  = "auth.reconfirm.invalid"
	codeReconfirmUnneeded = "auth.reconfirm.unneeded"
	codeLoginInvalid      = "auth.login.invalid"
	codeLoginUnavailable  = "auth.login.unavailable"
	codeRateLimited       = "auth.rate_limited"
	codeProxyUntrusted    = "auth.proxy.untrusted"
	codeProxyHeader       = "auth.proxy.header_missing"
	codeProxyUser         = "auth.proxy.user_invalid"
	codeInternal          = "http.internal"
)

// Codes lists every error code of this package, so that a test can check the UI
// translations.
var Codes = []string{codeSessionMissing, codeCSRF, codeOrigin, codeReconfirmRequired, codeReconfirmInvalid, codeReconfirmUnneeded,
	codeLoginInvalid, codeLoginUnavailable, codeRateLimited, codeProxyUntrusted, codeProxyHeader, codeProxyUser}

type ctxKey int

const (
	sessionKey ctxKey = iota
	proxyUserKey
)

// SessionFrom returns the session of a request that passed the guard.
func SessionFrom(ctx context.Context) *Session {
	s, _ := ctx.Value(sessionKey).(*Session)
	return s
}

// SessionKey returns the hash of the session of a request that passed the guard.
func SessionKey(r *http.Request) ([32]byte, bool) {
	s := SessionFrom(r.Context())
	if s == nil {
		return [32]byte{}, false
	}
	return s.hash, true
}

// Alive reports whether the session of a request that passed the guard is still valid, for
// streams that stay open: it may have expired, ended by logout or by a change of the login
// settings.
func (a *Auth) Alive(r *http.Request) bool {
	s := SessionFrom(r.Context())
	if s == nil {
		return false
	}
	cur, err := a.sessions.lookup(r.Context(), s.id)
	return err == nil && cur != nil && cur.Actor == s.Actor
}

func proxyUserFrom(ctx context.Context) string {
	s, _ := ctx.Value(proxyUserKey).(string)
	return s
}

func stateChanging(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// sessionRoute is the only route that starts a session in mode proxy: the UI calls it first.
const sessionRoute = "/api/auth/session"

// Wrap checks a request of class c (M-AUTH-05 … M-AUTH-07): a valid session; for a
// state-changing request also the Origin of the UI and the CSRF token; for class Confirm a
// valid reconfirmation of this session.
func (a *Auth) Wrap(c httpserver.Class, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		sess, err := a.sessionFor(w, r)
		if err != nil {
			a.internal(w, err)
			return
		}
		if sess == nil && a.mode == config.ModeProxy && r.Method == http.MethodGet && r.URL.EscapedPath() == sessionRoute {
			if sess, err = a.startSession(ctx, w, r, proxyUserFrom(ctx)); err != nil {
				a.internal(w, err)
				return
			}
			if err := a.record(ctx, audit.Info, audit.SessionStarted, sess.Actor, audit.OK, r, nil); err != nil {
				a.abort(ctx, w, sess, err)
				return
			}
		}
		if sess == nil {
			httpserver.WriteError(w, http.StatusUnauthorized, codeSessionMissing, nil)
			return
		}
		if stateChanging(r.Method) {
			if r.Header.Get("Origin") != a.origin {
				httpserver.WriteError(w, http.StatusForbidden, codeOrigin, nil)
				return
			}
			if subtle.ConstantTimeCompare([]byte(r.Header.Get(CSRFHeader)), []byte(sess.CSRF())) != 1 {
				httpserver.WriteError(w, http.StatusForbidden, codeCSRF, nil)
				return
			}
		}
		// D-111: in mode proxy the login proxy alone protects rosdock; there is nothing to
		// reconfirm with, and the UI asks before dangerous actions itself.
		if c == httpserver.Confirm && a.mode != config.ModeProxy && !sess.Reconfirmed(a.now()) {
			httpserver.WriteError(w, http.StatusForbidden, codeReconfirmRequired, nil)
			return
		}
		refreshed, err := a.sessions.touch(ctx, sess)
		if err != nil {
			a.internal(w, err)
			return
		}
		if refreshed {
			a.setCookie(w, sess.id)
		}
		h.ServeHTTP(w, r.WithContext(context.WithValue(ctx, sessionKey, sess)))
	})
}

// sessionFor returns the session of the cookie. In mode proxy a session belongs to the user
// the proxy names; a session of another user is ended (M-AUTH-05).
func (a *Auth) sessionFor(w http.ResponseWriter, r *http.Request) (*Session, error) {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return nil, nil
	}
	sess, err := a.sessions.lookup(r.Context(), c.Value)
	if err != nil || sess == nil {
		if err == nil {
			a.clearCookie(w)
		}
		return nil, err
	}
	if a.mode == config.ModeProxy && sess.Actor != proxyUserFrom(r.Context()) {
		a.clearCookie(w)
		return nil, a.sessions.remove(r.Context(), sess.hash)
	}
	return sess, nil
}

func (a *Auth) startSession(ctx context.Context, w http.ResponseWriter, r *http.Request, actor string) (*Session, error) {
	// A session cookie from before is replaced, so that nobody can plant a session ID.
	if old, err := r.Cookie(CookieName); err == nil && validID(old.Value) {
		if err := a.sessions.remove(ctx, hashID(old.Value)); err != nil {
			return nil, err
		}
	}
	sess, err := a.sessions.create(ctx, actor)
	if err != nil {
		return nil, err
	}
	a.setCookie(w, sess.id)
	return sess, nil
}

// setCookie sets the session cookie: HttpOnly, Secure, SameSite=Strict, Path=/ (prompt 5.2).
// It lives as long as the idle time and is renewed with activity.
func (a *Auth) setCookie(w http.ResponseWriter, id string) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: id, Path: "/", MaxAge: int(a.idle.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func (a *Auth) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: "", Path: "/", MaxAge: -1,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

// reservedActors cannot come from a login proxy: they would pose as rosdock itself in the
// audit log and in commits (prompt 5.2).
var reservedActors = []string{audit.ActorUser, audit.ActorBot, "rosdock-cli"}

// Gate restricts mode proxy (M-AUTH-08): every request except /healthz, the agent paths and
// the machine API must come from ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS (D-13) and carry exactly
// one valid user header. In mode password the user header is never read.
func (a *Auth) Gate(next http.Handler) http.Handler {
	if a.mode != config.ModeProxy {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The escaped path, as for httpserver.HostExempt: "/api%2Fv1%2Fx" is not a machine API
		// path for the mux, so it must not be one here.
		p := r.URL.EscapedPath()
		if p == "/healthz" || strings.HasPrefix(p, "/agent/v1/") || strings.HasPrefix(p, "/api/v1/") {
			next.ServeHTTP(w, r)
			return
		}
		if !IsTrusted(r, a.trusted) {
			a.log.Warn("a request from an address outside ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS was refused; let only the login proxy reach rosdock",
				logx.KeyArea, "auth", "peer", r.RemoteAddr)
			httpserver.WriteError(w, http.StatusForbidden, codeProxyUntrusted, nil)
			return
		}
		values := r.Header.Values(a.userHeader)
		if len(values) == 0 {
			a.log.Warn("a request from the login proxy came without the user header and was refused; check the proxy's middleware for rosdock",
				logx.KeyArea, "auth", "header", a.userHeader)
			httpserver.WriteError(w, http.StatusForbidden, codeProxyHeader, nil)
			return
		}
		user, ok := validProxyUser(values)
		if !ok {
			a.log.Warn("the login proxy sent an invalid or reserved user name; the request was refused", logx.KeyArea, "auth")
			httpserver.WriteError(w, http.StatusForbidden, codeProxyUser, nil)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), proxyUserKey, user)))
	})
}

// validProxyUser accepts exactly one value: printable UTF-8, at most 128 bytes, not a name
// of rosdock itself and not api:… (the actor of machine tokens). Two values could mean that
// the proxy appends to a header the client sent. Printable as in unicode.IsPrint: no control
// characters, and no invisible ones such as U+200B, with which "rosdock-user\u200b" would
// look like rosdock's own actor in the audit log.
func validProxyUser(values []string) (string, bool) {
	if len(values) != 1 {
		return "", false
	}
	u := strings.TrimSpace(values[0])
	if u == "" || len(u) > 128 || !utf8.ValidString(u) {
		return "", false
	}
	for _, c := range u {
		if !unicode.IsPrint(c) {
			return "", false
		}
	}
	if slices.Contains(reservedActors, strings.ToLower(u)) || strings.HasPrefix(strings.ToLower(u), "api:") {
		return "", false
	}
	return u, true
}

func (a *Auth) internal(w http.ResponseWriter, err error) {
	if errors.Is(err, context.Canceled) { // the browser left before the answer: nothing is wrong
		a.log.Debug("a request ended early because the browser left", logx.KeyArea, "auth")
		httpserver.WriteError(w, http.StatusInternalServerError, codeInternal, nil)
		return
	}
	a.log.Error("a request failed inside rosdock; see the error and check the data directory", logx.KeyArea, "auth", "err", err)
	httpserver.WriteError(w, http.StatusInternalServerError, codeInternal, nil)
}

// tooMany answers 429 and records a refusal of the global limit, at most once a minute with
// the number of refusals since the last entry (D-43).
func (a *Auth) tooMany(ctx context.Context, w http.ResponseWriter, d Decision) {
	secs := int(math.Ceil(d.RetryAfter.Seconds()))
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	httpserver.WriteError(w, http.StatusTooManyRequests, codeRateLimited, map[string]string{"seconds": strconv.Itoa(secs)})
	if !d.Global {
		return
	}
	a.mu.Lock()
	a.rateN++
	now := a.now()
	due := now.Sub(a.rateLast) >= time.Minute
	n := a.rateN
	if due {
		a.rateN, a.rateLast = 0, now
	}
	a.mu.Unlock()
	if due {
		a.log.Warn("too many login attempts from many addresses; logins are slowed down for everyone; do not expose the login to the internet",
			logx.KeyArea, "auth", "refused", n)
		_ = a.audit.Record(ctx, audit.Entry{
			Level: audit.Warn, Code: audit.RateLimited, Actor: audit.ActorBot, Result: audit.Rejected,
			Params: map[string]string{"attempts": strconv.Itoa(n)},
		})
	}
}

func (a *Auth) record(ctx context.Context, level audit.Level, code, actor string, result audit.Result, r *http.Request, extra map[string]string) error {
	params := map[string]string{"ip": ClientAddr(r, a.trusted).String()}
	for k, v := range extra {
		params[k] = v
	}
	return a.audit.Record(ctx, audit.Entry{Level: level, Code: code, Actor: actor, Result: result, Params: params})
}
