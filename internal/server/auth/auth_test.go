package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/httpserver"
)

const uiURL = "https://rosdock.example.com"

var proxyEnv = []string{"ROSDOCK_AUTH_MODE=proxy", "ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=10.0.0.1", "ROSDOCK_AUTH_PROXY_USER_HEADER=Remote-User"}

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func pwEnv(extra ...string) []string {
	return append([]string{"ROSDOCK_AUTH_PASSWORD=" + testPassword}, extra...)
}
func loginBody(pw, code string) string { return `{"password":"` + pw + `","totp":"` + code + `"}` }
func goodLogin() string                { return loginBody(testPassword, "") }
func wrongLogin() string               { return loginBody("wrong password, long enough", "") }
func passwordBody(pw string) string    { return `{"password":"` + pw + `"}` }
func okHandler(w http.ResponseWriter, r *http.Request) {
	httpserver.WriteJSON(w, http.StatusOK, map[string]string{"actor": SessionFrom(r.Context()).Actor})
}

// harness runs the login behind the real route table and middleware, with one clock.
type harness struct {
	t    *testing.T
	e    *env
	a    *Auth
	h    http.Handler
	clk  *clock
	logs *bytes.Buffer
	seen bytes.Buffer // every answer, for the secrets test
}

func newHarness(t *testing.T, extra ...string) *harness {
	t.Helper()
	e := newEnv(t)
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	a, err := New(context.Background(), Options{Config: cfgFor(t, extra...), DB: e.db, Audit: e.audit, Log: log, Version: "1.2.3", Commit: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	clk := &clock{t: time.Unix(1_800_000_000, 0).UTC()}
	a.now, a.sessions.now, a.limiter.now, a.creds.now = clk.now, clk.now, clk.now, clk.now
	routes := append([]httpserver.Route{
		{Method: http.MethodGet, Path: "/healthz", Class: httpserver.Public, Handler: httpserver.Healthz},
		{Method: http.MethodGet, Path: "/api/things", Class: httpserver.Session, Handler: okHandler},
		{Method: http.MethodPost, Path: "/api/things", Class: httpserver.Session, Handler: okHandler},
		{Method: http.MethodPost, Path: "/api/confirm/things", Class: httpserver.Confirm, Handler: okHandler},
	}, a.Routes()...)
	h, err := httpserver.NewHandler(routes, httpserver.Options{UIURL: uiURL, Guard: a, Gate: a.Gate})
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, e: e, a: a, h: h, clk: clk, logs: logs}
}

type opt func(*http.Request)

func origin(o string) opt { return func(r *http.Request) { r.Header.Set("Origin", o) } }
func cookie(id string) opt {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: CookieName, Value: id}) }
}
func csrf(tok string) opt      { return func(r *http.Request) { r.Header.Set(CSRFHeader, tok) } }
func from(addr string) opt     { return func(r *http.Request) { r.RemoteAddr = addr } }
func contentType(v string) opt { return func(r *http.Request) { r.Header.Set("Content-Type", v) } }
func header(k, v string) opt {
	return func(r *http.Request) {
		r.Header[http.CanonicalHeaderKey(k)] = append(r.Header[http.CanonicalHeaderKey(k)], v)
	}
}

// write sends a state-changing request of the session id from the UI.
func write(id string) opt {
	return func(r *http.Request) {
		origin(uiURL)(r)
		cookie(id)(r)
		csrf(csrfToken(id))(r)
	}
}

func (h *harness) do(method, path, body string, opts ...opt) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, uiURL+path, rd)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(r)
	}
	w := httptest.NewRecorder()
	h.h.ServeHTTP(w, r)
	_ = w.Header().Write(&h.seen)
	h.seen.Write(w.Body.Bytes())
	return w
}

// login logs in with the password and returns the session ID.
func (h *harness) login(opts ...opt) string {
	h.t.Helper()
	w := h.do(http.MethodPost, "/api/auth/login", goodLogin(), append([]opt{origin(uiURL)}, opts...)...)
	c := sessionCookie(w)
	if w.Code != http.StatusOK || c == nil {
		h.t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	return c.Value
}

func (h *harness) entries(code string) []audit.Entry {
	h.t.Helper()
	es, _, err := h.e.audit.Query(context.Background(), audit.Filter{Code: code})
	if err != nil {
		h.t.Fatal(err)
	}
	return es
}

func sessionCookie(w *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == CookieName {
			return c
		}
	}
	return nil
}

type errorBody struct {
	Error httpserver.APIError `json:"error"`
}

func expect(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var b errorBody
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if w.Code != status || b.Error.Code != code {
		t.Errorf("got %d %q, want %d %q", w.Code, b.Error.Code, status, code)
	}
}

func info(t *testing.T, w *httptest.ResponseRecorder) SessionInfo {
	t.Helper()
	var i SessionInfo
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &i); err != nil {
		t.Fatal(err)
	}
	return i
}

// M-AUTH-01, M-AUTH-05: login with the password, cookie attributes, session rotation.
func TestLogin(t *testing.T) {
	h := newHarness(t, pwEnv()...)
	expect(t, h.do(http.MethodPost, "/api/auth/login", goodLogin()), http.StatusForbidden, codeOrigin)
	expect(t, h.do(http.MethodPost, "/api/auth/login", goodLogin(), origin("https://evil.example")), http.StatusForbidden, codeOrigin)
	expect(t, h.do(http.MethodPost, "/api/auth/login", goodLogin(), origin(uiURL), contentType("text/plain")),
		http.StatusUnsupportedMediaType, "http.content_type")
	expect(t, h.do(http.MethodPost, "/api/auth/login", `{"password":"x","admin":true}`, origin(uiURL)), http.StatusBadRequest, "http.bad_json")

	w := h.do(http.MethodPost, "/api/auth/login", wrongLogin(), origin(uiURL))
	expect(t, w, http.StatusUnauthorized, codeLoginInvalid)
	if sessionCookie(w) != nil {
		t.Error("cookie after a wrong password")
	}

	w = h.do(http.MethodPost, "/api/auth/login", goodLogin(), origin(uiURL))
	c := sessionCookie(w)
	if c == nil {
		t.Fatalf("no cookie: %d %s", w.Code, w.Body)
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" || c.MaxAge != 12*3600 {
		t.Errorf("cookie attributes: %+v", c)
	}
	i := info(t, w)
	if i.Actor != audit.ActorUser || i.Mode != config.ModePassword || i.CSRF != csrfToken(c.Value) ||
		!i.Confirm.Password || i.Confirm.TOTP || i.LogoutURL != "" || i.Version != "1.2.3" || i.ReconfirmedUntil != nil {
		t.Errorf("info: %+v", i)
	}

	w = h.do(http.MethodGet, "/api/auth/session", "", cookie(c.Value))
	if i2 := info(t, w); i2.CSRF != i.CSRF || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("session: %+v %q", i2, w.Header().Get("Cache-Control"))
	}

	// A login with an old cookie ends the old session (no session fixation).
	id2 := h.login(cookie(c.Value))
	if id2 == c.Value {
		t.Fatal("session ID not rotated")
	}
	expect(t, h.do(http.MethodGet, "/api/things", "", cookie(c.Value)), http.StatusUnauthorized, codeSessionMissing)

	failed := h.entries(audit.LoginFailed)
	if len(failed) != 1 || failed[0].Params["factor"] != FactorPassword || failed[0].Params["ip"] != "192.0.2.1" ||
		failed[0].Actor != audit.ActorUser || failed[0].Result != audit.Rejected || failed[0].Level != audit.Warn {
		t.Errorf("failed entries: %+v", failed)
	}
	if n := len(h.entries(audit.LoginSucceeded)); n != 2 {
		t.Errorf("succeeded entries: %d", n)
	}
}

// M-AUTH-03 at the login: the code counts once, the answer does not tell which factor failed.
func TestLoginTOTP(t *testing.T) {
	h := newHarness(t, pwEnv("ROSDOCK_AUTH_TOTP_SECRET="+rfcSecret)...)
	secret, _ := config.DecodeTOTPSecret(rfcSecret)
	code := totpCode(secret, totpStepAt(h.clk.t))

	expect(t, h.do(http.MethodPost, "/api/auth/login", loginBody(testPassword, ""), origin(uiURL)), http.StatusUnauthorized, codeLoginInvalid)
	expect(t, h.do(http.MethodPost, "/api/auth/login", loginBody("wrong password, long enough", code), origin(uiURL)), http.StatusUnauthorized, codeLoginInvalid)
	w := h.do(http.MethodPost, "/api/auth/login", loginBody(testPassword, code), origin(uiURL))
	if i := info(t, w); !i.Confirm.Password || !i.Confirm.TOTP {
		t.Errorf("confirm: %+v", i.Confirm)
	}
	expect(t, h.do(http.MethodPost, "/api/auth/login", loginBody(testPassword, code), origin(uiURL)), http.StatusUnauthorized, codeLoginInvalid)

	var factors []string
	for _, e := range h.entries(audit.LoginFailed) {
		factors = append(factors, e.Params["factor"])
	}
	if strings.Join(factors, ",") != "totp_reused,password,totp" { // newest first
		t.Errorf("factors: %v", factors)
	}
}

// M-AUTH-06, M-AUTH-07: session, Origin, CSRF token and reconfirmation.
func TestGuard(t *testing.T) {
	h := newHarness(t, pwEnv()...)
	id := h.login()

	expect(t, h.do(http.MethodGet, "/api/things", ""), http.StatusUnauthorized, codeSessionMissing)
	expect(t, h.do(http.MethodGet, "/api/auth/session", ""), http.StatusUnauthorized, codeSessionMissing)
	expect(t, h.do(http.MethodGet, "/api/things", "", cookie("garbage")), http.StatusUnauthorized, codeSessionMissing)
	unknown := strings.Repeat("A", 43)
	w := h.do(http.MethodGet, "/api/things", "", cookie(unknown))
	expect(t, w, http.StatusUnauthorized, codeSessionMissing)
	if c := sessionCookie(w); c == nil || c.MaxAge >= 0 {
		t.Errorf("unknown session cookie not cleared: %+v", c)
	}
	if w := h.do(http.MethodGet, "/api/things", "", cookie(id)); w.Code != http.StatusOK {
		t.Errorf("GET with session: %d", w.Code)
	}

	expect(t, h.do(http.MethodPost, "/api/things", "", cookie(id), csrf(csrfToken(id))), http.StatusForbidden, codeOrigin)
	expect(t, h.do(http.MethodPost, "/api/things", "", cookie(id), csrf(csrfToken(id)), origin("https://evil.example")), http.StatusForbidden, codeOrigin)
	expect(t, h.do(http.MethodPost, "/api/things", "", cookie(id), csrf(csrfToken(id)), origin("null")), http.StatusForbidden, codeOrigin)
	expect(t, h.do(http.MethodPost, "/api/things", "", cookie(id), origin(uiURL)), http.StatusForbidden, codeCSRF)
	expect(t, h.do(http.MethodPost, "/api/things", "", cookie(id), origin(uiURL), csrf("x")), http.StatusForbidden, codeCSRF)
	other := h.login()
	expect(t, h.do(http.MethodPost, "/api/things", "", cookie(id), origin(uiURL), csrf(csrfToken(other))), http.StatusForbidden, codeCSRF)
	if w := h.do(http.MethodPost, "/api/things", "", write(id)); w.Code != http.StatusOK {
		t.Errorf("POST with session, Origin and CSRF: %d", w.Code)
	}

	// Class Confirm needs the reconfirmation of this session.
	expect(t, h.do(http.MethodPost, "/api/confirm/things", "", write(id)), http.StatusForbidden, codeReconfirmRequired)
	expect(t, h.do(http.MethodPost, "/api/confirm/session", passwordBody(testPassword), cookie(id), origin(uiURL)), http.StatusForbidden, codeCSRF)
	expect(t, h.do(http.MethodPost, "/api/confirm/session", passwordBody("wrong password, long enough"), write(id)), http.StatusForbidden, codeReconfirmInvalid)
	expect(t, h.do(http.MethodPost, "/api/confirm/session", passwordBody(""), write(id)), http.StatusForbidden, codeReconfirmInvalid)
	i := info(t, h.do(http.MethodPost, "/api/confirm/session", passwordBody(testPassword), write(id)))
	if i.ReconfirmedUntil == nil || !i.ReconfirmedUntil.Equal(h.clk.t.Add(10*time.Minute)) {
		t.Errorf("reconfirmed until: %v", i.ReconfirmedUntil)
	}
	if w := h.do(http.MethodPost, "/api/confirm/things", "", write(id)); w.Code != http.StatusOK {
		t.Errorf("confirm route after reconfirmation: %d", w.Code)
	}
	// Another session is not reconfirmed by it.
	expect(t, h.do(http.MethodPost, "/api/confirm/things", "", write(other)), http.StatusForbidden, codeReconfirmRequired)
	h.clk.add(10 * time.Minute)
	expect(t, h.do(http.MethodPost, "/api/confirm/things", "", write(id)), http.StatusForbidden, codeReconfirmRequired)

	if n := len(h.entries(audit.ReconfirmFailed)); n != 2 {
		t.Errorf("reconfirm failed entries: %d", n)
	}
	if n := len(h.entries(audit.Reconfirmed)); n != 1 {
		t.Errorf("reconfirmed entries: %d", n)
	}
}

// Idle timeout, renewal of the cookie, cleanup and the bound per actor.
func TestSessionLifetime(t *testing.T) {
	h := newHarness(t, pwEnv()...)
	id := h.login()
	h.clk.add(30 * time.Second)
	if w := h.do(http.MethodGet, "/api/things", "", cookie(id)); w.Code != http.StatusOK || sessionCookie(w) != nil {
		t.Errorf("within a minute: %d, cookie %v", w.Code, sessionCookie(w))
	}
	h.clk.add(31 * time.Second)
	w := h.do(http.MethodGet, "/api/things", "", cookie(id))
	if c := sessionCookie(w); w.Code != http.StatusOK || c == nil || c.Value != id || c.MaxAge != 12*3600 {
		t.Errorf("after a minute: %d, cookie %+v", w.Code, c)
	}
	h.clk.add(12*time.Hour - time.Second)
	if w := h.do(http.MethodGet, "/api/things", "", cookie(id)); w.Code != http.StatusOK {
		t.Errorf("just before the idle time: %d", w.Code)
	}
	h.clk.add(12 * time.Hour)
	expect(t, h.do(http.MethodGet, "/api/things", "", cookie(id)), http.StatusUnauthorized, codeSessionMissing)
	if n := countSessions(t, h.e.db); n != 0 {
		t.Errorf("expired session kept: %d", n)
	}

	_ = h.login()
	h.clk.add(12 * time.Hour)
	if n, err := h.a.sessions.cleanup(context.Background()); n != 1 || err != nil {
		t.Errorf("cleanup: %d %v", n, err)
	}

	for range maxSessionsPerActor + 5 {
		h.clk.add(time.Millisecond)
		if _, err := h.a.sessions.create(context.Background(), "alice"); err != nil {
			t.Fatal(err)
		}
	}
	if n := countSessions(t, h.e.db); n != maxSessionsPerActor {
		t.Errorf("sessions of one actor: %d", n)
	}
}

// M-AUTH-11: logout ends the session and its streams at once.
func TestLogout(t *testing.T) {
	h := newHarness(t, pwEnv()...)
	id := h.login()
	var ended [][32]byte
	h.a.OnLogout(func(x [32]byte) { ended = append(ended, x) })
	expect(t, h.do(http.MethodPost, "/api/auth/logout", "", cookie(id), origin(uiURL)), http.StatusForbidden, codeCSRF)
	w := h.do(http.MethodPost, "/api/auth/logout", "", write(id))
	if c := sessionCookie(w); w.Code != http.StatusNoContent || c == nil || c.MaxAge >= 0 {
		t.Errorf("logout: %d, cookie %+v", w.Code, c)
	}
	if len(ended) != 1 || ended[0] != hashID(id) {
		t.Errorf("streams not ended: %v", ended)
	}
	expect(t, h.do(http.MethodGet, "/api/things", "", cookie(id)), http.StatusUnauthorized, codeSessionMissing)
	if n := len(h.entries(audit.Logout)); n != 1 {
		t.Errorf("logout entries: %d", n)
	}
}

// M-AUTH-04: growing delay, lock per address, other addresses unaffected, X-Forwarded-For
// only from the proxy.
func TestLoginLock(t *testing.T) {
	h := newHarness(t, pwEnv("ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=10.0.0.1")...)
	for range delayAfter {
		expect(t, h.do(http.MethodPost, "/api/auth/login", wrongLogin(), origin(uiURL)), http.StatusUnauthorized, codeLoginInvalid)
	}
	w := h.do(http.MethodPost, "/api/auth/login", goodLogin(), origin(uiURL))
	expect(t, w, http.StatusTooManyRequests, codeRateLimited)
	if w.Header().Get("Retry-After") != "1" {
		t.Errorf("Retry-After after %d failures: %q", delayAfter, w.Header().Get("Retry-After"))
	}
	for range lockAfter - delayAfter {
		h.clk.add(maxDelay)
		expect(t, h.do(http.MethodPost, "/api/auth/login", wrongLogin(), origin(uiURL)), http.StatusUnauthorized, codeLoginInvalid)
	}
	w = h.do(http.MethodPost, "/api/auth/login", goodLogin(), origin(uiURL))
	expect(t, w, http.StatusTooManyRequests, codeRateLimited)
	var b errorBody
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if w.Header().Get("Retry-After") != "900" || b.Error.Params["seconds"] != "900" {
		t.Errorf("lock: Retry-After %q, params %v", w.Header().Get("Retry-After"), b.Error.Params)
	}
	locked := h.entries(audit.Locked)
	if len(locked) != 1 || locked[0].Params["minutes"] != "15" || locked[0].Params["ip"] != "192.0.2.1" {
		t.Errorf("lock entries: %+v", locked)
	}
	// A forged X-Forwarded-For does not help; through the proxy the address still counts.
	other := header("X-Forwarded-For", "198.51.100.50")
	expect(t, h.do(http.MethodPost, "/api/auth/login", goodLogin(), origin(uiURL), other), http.StatusTooManyRequests, codeRateLimited)
	expect(t, h.do(http.MethodPost, "/api/auth/login", goodLogin(), origin(uiURL), from("10.0.0.1:1"),
		header("X-Forwarded-For", "192.0.2.1")), http.StatusTooManyRequests, codeRateLimited)
	_ = h.login(from("10.0.0.1:1"), other)
	// Other addresses are not locked; the lock ends after its time.
	_ = h.login(from("198.51.100.7:1000"))
	h.clk.add(lockDuration - time.Second)
	_ = h.login(from("198.51.100.7:1000"))
	expect(t, h.do(http.MethodPost, "/api/auth/login", goodLogin(), origin(uiURL)), http.StatusTooManyRequests, codeRateLimited)
	h.clk.add(time.Second)
	_ = h.login()
}

// The reconfirmation shares the limits of the login.
func TestReconfirmLimited(t *testing.T) {
	h := newHarness(t, pwEnv()...)
	id := h.login()
	for range delayAfter {
		expect(t, h.do(http.MethodPost, "/api/confirm/session", passwordBody("wrong password, long enough"), write(id)), http.StatusForbidden, codeReconfirmInvalid)
	}
	expect(t, h.do(http.MethodPost, "/api/confirm/session", passwordBody(testPassword), write(id)), http.StatusTooManyRequests, codeRateLimited)
	expect(t, h.do(http.MethodPost, "/api/auth/login", goodLogin(), origin(uiURL)), http.StatusTooManyRequests, codeRateLimited)
}

// D-43: the global rate answers 429 and records the refusals at most once a minute.
func TestGlobalRate(t *testing.T) {
	h := newHarness(t, pwEnv()...)
	h.a.limiter.tokens, h.a.limiter.updated = 0, h.clk.t
	for i := range 3 {
		w := h.do(http.MethodPost, "/api/auth/login", goodLogin(), origin(uiURL), from(fmt.Sprintf("198.51.100.%d:1", i+1)))
		expect(t, w, http.StatusTooManyRequests, codeRateLimited)
		if w.Header().Get("Retry-After") != "1" {
			t.Errorf("Retry-After: %q", w.Header().Get("Retry-After"))
		}
	}
	if es := h.entries(audit.RateLimited); len(es) != 1 || es[0].Params["attempts"] != "1" {
		t.Errorf("entries after the first refusals: %+v", es)
	}
	later := h.clk.t.Add(61 * time.Second)
	h.a.now = func() time.Time { return later }
	expect(t, h.do(http.MethodPost, "/api/auth/login", goodLogin(), origin(uiURL)), http.StatusTooManyRequests, codeRateLimited)
	if es := h.entries(audit.RateLimited); len(es) != 2 || es[0].Params["attempts"] != "3" {
		t.Errorf("entries a minute later: %+v", es)
	}
}

// M-AUTH-08: mode proxy accepts only the proxy, exactly one valid user name, and binds the
// session to it.
func TestProxy(t *testing.T) {
	h := newHarness(t, proxyEnv...)
	proxy := from("10.0.0.1:4000")
	alice := header("Remote-User", "alice")

	expect(t, h.do(http.MethodGet, "/api/auth/session", "", alice), http.StatusForbidden, codeProxyUntrusted)
	expect(t, h.do(http.MethodGet, "/api/auth/session", "", alice, header("X-Forwarded-For", "10.0.0.1")), http.StatusForbidden, codeProxyUntrusted)
	expect(t, h.do(http.MethodGet, "/", "", alice), http.StatusForbidden, codeProxyUntrusted)
	// Escaped paths are not exceptions: the mux keeps %2F inside one segment, so
	// "/api%2Fv1%2Fx" would reach the shell, not the machine API.
	for _, p := range []string{"/api%2Fv1%2Fx", "/agent%2Fv1%2Fx", "/%61pi/v1/x", "/health%7A"} {
		expect(t, h.do(http.MethodGet, p, "", alice), http.StatusForbidden, codeProxyUntrusted)
	}
	if w := h.do(http.MethodGet, "/healthz", ""); w.Code != http.StatusOK {
		t.Errorf("/healthz from outside the proxy: %d", w.Code)
	}
	for _, p := range []string{"/api/v1/anything", "/agent/v1/anything"} {
		if w := h.do(http.MethodGet, p, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s from outside the proxy: %d", p, w.Code)
		}
	}

	expect(t, h.do(http.MethodGet, "/api/auth/session", "", proxy), http.StatusForbidden, codeProxyHeader)
	expect(t, h.do(http.MethodGet, "/api/auth/session", "", proxy, alice, header("Remote-User", "bob")), http.StatusForbidden, codeProxyUser)
	for _, u := range []string{"", "  ", "rosdock-user", "ROSDOCK-BOT", "rosdock-cli", "api:ci", "API:x", "a\x00b", "a\nb", "\xff", strings.Repeat("a", 129),
		"rosdock-user\u200b", "a\u202eb", "a\u00a0b", "a\u2028b", "a\tb"} {
		expect(t, h.do(http.MethodGet, "/api/auth/session", "", proxy, header("Remote-User", u)), http.StatusForbidden, codeProxyUser)
	}

	// Only GET /api/auth/session starts a session.
	expect(t, h.do(http.MethodGet, "/api/things", "", proxy, alice), http.StatusUnauthorized, codeSessionMissing)
	w := h.do(http.MethodGet, "/api/auth/session", "", proxy, alice)
	c := sessionCookie(w)
	i := info(t, w)
	if c == nil || i.Actor != "alice" || i.Mode != config.ModeProxy || i.Confirm.Password || i.Confirm.TOTP || i.LogoutURL != "" {
		t.Fatalf("session: %+v %+v", c, i)
	}
	if es := h.entries(audit.SessionStarted); len(es) != 1 || es[0].Actor != "alice" || es[0].Params["ip"] != "10.0.0.1" {
		t.Errorf("session started: %+v", es)
	}
	if w := h.do(http.MethodGet, "/api/things", "", proxy, alice, cookie(c.Value)); w.Code != http.StatusOK {
		t.Errorf("alice with her session: %d", w.Code)
	}

	// D-111: no reconfirmation in mode proxy. Routes of class Confirm need only the
	// session, Origin and CSRF token; the reconfirmation itself is refused.
	proxyWrite := func(id string) []opt { return []opt{proxy, alice, write(id)} }
	expect(t, h.do(http.MethodPost, "/api/confirm/things", "", proxy, alice, cookie(c.Value), origin(uiURL)), http.StatusForbidden, codeCSRF)
	if w := h.do(http.MethodPost, "/api/confirm/things", "", proxyWrite(c.Value)...); w.Code != http.StatusOK {
		t.Errorf("confirm route in mode proxy: %d", w.Code)
	}
	expect(t, h.do(http.MethodPost, "/api/confirm/session", passwordBody(testPassword), proxyWrite(c.Value)...), http.StatusConflict, codeReconfirmUnneeded)
	if n := len(h.entries(audit.Reconfirmed)) + len(h.entries(audit.ReconfirmFailed)); n != 0 {
		t.Errorf("reconfirmation entries in mode proxy: %d", n)
	}

	// The session of alice is not bob's: it ends.
	expect(t, h.do(http.MethodGet, "/api/things", "", proxy, header("Remote-User", "bob"), cookie(c.Value)), http.StatusUnauthorized, codeSessionMissing)
	expect(t, h.do(http.MethodGet, "/api/things", "", proxy, alice, cookie(c.Value)), http.StatusUnauthorized, codeSessionMissing)

	expect(t, h.do(http.MethodPost, "/api/auth/login", goodLogin(), proxy, alice, origin(uiURL)), http.StatusConflict, codeLoginUnavailable)
}

// D-111: the sign-out address of the login proxy reaches the UI in the session info.
func TestProxyLogoutURL(t *testing.T) {
	h := newHarness(t, append(append([]string{}, proxyEnv...), "ROSDOCK_AUTH_PROXY_LOGOUT_URL=https://rosdock.example.com/outpost.goauthentik.io/sign_out")...)
	w := h.do(http.MethodGet, "/api/auth/session", "", from("10.0.0.1:4000"), header("Remote-User", "alice"))
	if i := info(t, w); i.LogoutURL != "https://rosdock.example.com/outpost.goauthentik.io/sign_out" {
		t.Errorf("logout url: %q", i.LogoutURL)
	}
}

// In mode password the user header means nothing.
func TestPasswordModeIgnoresUserHeader(t *testing.T) {
	h := newHarness(t, pwEnv("ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=10.0.0.1")...)
	for _, hd := range []string{"Remote-User", "X-Forwarded-User", "X-Remote-User"} {
		expect(t, h.do(http.MethodGet, "/api/auth/session", "", from("10.0.0.1:1"), header(hd, "admin")), http.StatusUnauthorized, codeSessionMissing)
	}
}

// M-SEC-01: neither the password, the TOTP secret, nor a session ID reach the database, the
// log or an answer (except the session cookie itself).
func TestNoSecretsLeak(t *testing.T) {
	h := newHarness(t, pwEnv("ROSDOCK_AUTH_TOTP_SECRET="+rfcSecret)...)
	secret, _ := config.DecodeTOTPSecret(rfcSecret)
	code := totpCode(secret, totpStepAt(h.clk.t))
	_ = h.do(http.MethodPost, "/api/auth/login", loginBody(testPassword, "000000"), origin(uiURL))
	_ = h.do(http.MethodPost, "/api/auth/login", loginBody(testPassword+"x", code), origin(uiURL))
	w := h.do(http.MethodPost, "/api/auth/login", loginBody(testPassword, code), origin(uiURL))
	id := sessionCookie(w).Value
	h.clk.add(time.Minute)
	code2 := totpCode(secret, totpStepAt(h.clk.t))
	_ = h.do(http.MethodPost, "/api/confirm/session", passwordBody(testPassword), write(id))
	_ = h.do(http.MethodPost, "/api/confirm/session", loginBody(testPassword, code2), write(id))
	_ = h.do(http.MethodGet, "/api/auth/session", "", cookie(id))

	for _, c := range []string{testPassword, rfcSecret, string(secret)} {
		if bytes.Contains(h.seen.Bytes(), []byte(c)) {
			t.Errorf("an answer contains %q…", c[:4])
		}
	}
	for _, c := range []string{testPassword, rfcSecret, string(secret), id, csrfToken(id)} {
		if strings.Contains(h.logs.String(), c) {
			t.Errorf("the log contains %q…", c[:4])
		}
	}
	_ = h.e.db.Close()
	assertNoCanary(t, h.e.dir, testPassword, rfcSecret, string(secret), id, csrfToken(id))
}

// Alive keeps long-lived streams honest: an expired or ended session is no longer alive.
func TestAlive(t *testing.T) {
	h := newHarness(t, pwEnv()...)
	id := h.login()
	var alive []bool
	probe := httpserver.Route{Method: http.MethodGet, Path: "/api/probe", Class: httpserver.Session,
		Handler: func(w http.ResponseWriter, r *http.Request) {
			if k, ok := SessionKey(r); !ok || k != hashID(id) {
				t.Error("SessionKey")
			}
			alive = append(alive, h.a.Alive(r))
			h.clk.add(12 * time.Hour)
			alive = append(alive, h.a.Alive(r))
		}}
	hd, err := httpserver.NewHandler([]httpserver.Route{probe}, httpserver.Options{UIURL: uiURL, Guard: h.a})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, uiURL+"/api/probe", nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: id})
	hd.ServeHTTP(httptest.NewRecorder(), r)
	if len(alive) != 2 || !alive[0] || alive[1] {
		t.Errorf("alive: %v", alive)
	}
	if _, ok := SessionKey(httptest.NewRequest(http.MethodGet, "/", nil)); ok {
		t.Error("SessionKey without a session")
	}
}

// TestInternalCanceled: a request whose browser left is no error in the log.
func TestInternalCanceled(t *testing.T) {
	h := newHarness(t, pwEnv()...)
	for _, c := range []struct {
		err   error
		level string
	}{{fmt.Errorf("read session: %w", context.Canceled), "level=DEBUG"}, {errors.New("disk full"), "level=ERROR"}} {
		h.logs.Reset()
		w := httptest.NewRecorder()
		h.a.internal(w, c.err)
		if w.Code != http.StatusInternalServerError || !strings.Contains(h.logs.String(), c.level) || strings.Count(h.logs.String(), "\n") != 1 {
			t.Errorf("%v: %d %q", c.err, w.Code, h.logs.String())
		}
	}
}
