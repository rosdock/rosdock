package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/ui"
)

const (
	testUIURL    = "https://rosdock.example.com"
	testPassword = "correct horse battery staple"
)

func testParts(t *testing.T) *parts {
	t.Helper()
	return testPartsWith(t, io.Discard)
}

// testPartsWith builds the server with its log in out (at debug) and extra variables.
func testPartsWith(t *testing.T, out io.Writer, extra ...string) *parts {
	t.Helper()
	cfg, err := config.Load(config.Server, append([]string{
		"ROSDOCK_CORE_HOST_NAME=rosdock.example.org",
		"ROSDOCK_HTTP_UI_URL=" + testUIURL,
		"ROSDOCK_AUTH_PASSWORD=" + testPassword,
		// Below t.TempDir, so that rosdock creates it with 0700 also under umask 0.
		"ROSDOCK_CORE_DATA_DIR=" + filepath.Join(t.TempDir(), "data"),
	}, extra...), nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := setup(context.Background(), cfg, slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug})), testAssets(t))
	if err != nil {
		t.Fatal(err)
	}
	// The repository's worker does the commits.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.repo.Run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		<-done
		p.close()
	})
	return p
}

func call(h http.Handler, method, path, body string, hdr ...string) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, testUIURL+path, rd)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func errCode(w *httptest.ResponseRecorder) string {
	var b struct {
		Error httpserver.APIError `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	return b.Error.Code
}

// login returns the session ID and the CSRF token.
func login(t *testing.T, h http.Handler) (string, string) {
	t.Helper()
	w := call(h, http.MethodPost, "/api/auth/login", `{"password":"`+testPassword+`"}`, "Origin", testUIURL, "Content-Type", "application/json")
	var info auth.SessionInfo
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil || w.Code != http.StatusOK {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName {
			return c.Value, info.CSRF
		}
	}
	t.Fatal("no session cookie")
	return "", ""
}

// M-AUTH-09, M-AUTH-06, M-AUTH-07: every route of the server, enumerated. Without a login
// only the public list answers; with a session, every state-changing route still needs the
// CSRF token and the Origin of the UI; every confirm route needs a reconfirmation.
func TestRouteClasses(t *testing.T) {
	p := testParts(t)
	var keys []string
	for _, r := range p.routes {
		keys = append(keys, r.Key()+" "+r.Class.String())
	}
	slices.Sort(keys)
	// A new route must be added here on purpose, with its class (architecture 7).
	want := []string{
		"DELETE /api/agents/{agent}/mute session",
		"DELETE /api/confirm/secrets/recipients/{id} confirm",
		"DELETE /api/hosts/{agent}/machine session",
		"DELETE /api/hosts/{agent}/site session",
		"DELETE /api/machines/{machine} session",
		"DELETE /api/tokens/{id} session",
		"GET /agent/v1/server-key public",
		"GET /api/agents session",
		"GET /api/agents/{agent} session",
		"GET /api/archive session",
		"GET /api/archive/{agent}/{name}/files session",
		"GET /api/archive/{agent}/{name}/files/{path...} session",
		"GET /api/audit session",
		"GET /api/auth/session session",
		"GET /api/domains session",
		"GET /api/events session",
		"GET /api/findings session",
		"GET /api/hosts session",
		"GET /api/hosts/{agent} session",
		"GET /api/hosts/{agent}/containers session",
		"GET /api/hosts/{agent}/containers/{container} session",
		"GET /api/hosts/{agent}/containers/{container}/history session",
		"GET /api/hosts/{agent}/containers/{container}/metrics session",
		"GET /api/hosts/{agent}/findings session",
		"GET /api/hosts/{agent}/graph session",
		"GET /api/hosts/{agent}/images session",
		"GET /api/hosts/{agent}/ip-plan session",
		"GET /api/hosts/{agent}/metrics session",
		"GET /api/hosts/{agent}/networks session",
		"GET /api/hosts/{agent}/proxy-defaults session",
		"GET /api/hosts/{agent}/routes session",
		"GET /api/hosts/{agent}/stacks session",
		"GET /api/hosts/{agent}/thresholds session",
		"GET /api/hosts/{agent}/volumes session",
		"GET /api/images session",
		"GET /api/jobs/{id} session",
		"GET /api/jobs/{id}/log session",
		"GET /api/machines session",
		"GET /api/machines/{machine} session",
		"GET /api/overview session",
		"GET /api/repo/status session",
		"GET /api/search session",
		"GET /api/secrets session",
		"GET /api/settings session",
		"GET /api/settings/dns-check session",
		"GET /api/settings/graph session",
		"GET /api/settings/integrations session",
		"GET /api/settings/ip-plan session",
		"GET /api/settings/routes session",
		"GET /api/settings/thresholds session",
		"GET /api/settings/updates session",
		"GET /api/settings/watch session",
		"GET /api/sites session",
		"GET /api/sites/{site} session",
		"GET /api/stacks/{agent}/{stack} session",
		"GET /api/stacks/{agent}/{stack}/commits/{sha} session",
		"GET /api/stacks/{agent}/{stack}/files session",
		"GET /api/stacks/{agent}/{stack}/files/{path...} session",
		"GET /api/stacks/{agent}/{stack}/history session",
		"GET /api/stacks/{agent}/{stack}/last-deploy session",
		"GET /api/stacks/{agent}/{stack}/remove/preview session",
		"GET /api/stacks/{agent}/{stack}/secret session",
		"GET /api/stacks/{agent}/{stack}/taken session",
		"GET /api/tasks session",
		"GET /api/tasks/{id} session",
		"GET /api/templates session",
		"GET /api/templates/{name}/files session",
		"GET /api/templates/{name}/files/{path...} session",
		"GET /api/tokens session",
		"GET /api/trust/pending session",
		"GET /api/updates session",
		"GET /api/v1/agents token",
		"GET /api/v1/agents/{agent} token",
		"GET /api/v1/health/agents token",
		"GET /healthz public",
		"POST /agent/v1/enroll agent",
		"POST /agent/v1/jobs/log agent",
		"POST /agent/v1/jobs/payload agent",
		"POST /agent/v1/jobs/result agent",
		"POST /agent/v1/metrics agent",
		"POST /agent/v1/poll agent",
		"POST /agent/v1/state agent",
		"POST /api/agents session",
		"POST /api/agents/{agent}/security-warning/acknowledge session",
		"POST /api/archive/{agent}/{name}/files/restore session",
		"POST /api/archive/{agent}/{name}/unarchive session",
		"POST /api/auth/login public",
		"POST /api/auth/logout session",
		"POST /api/confirm/agents/{agent}/replace confirm",
		"POST /api/confirm/agents/{agent}/revoke confirm",
		"POST /api/confirm/archive/{agent}/{name}/delete confirm",
		"POST /api/confirm/secrets/key confirm",
		"POST /api/confirm/secrets/key-backed-up confirm",
		"POST /api/confirm/secrets/recipients confirm",
		"POST /api/confirm/secrets/recipients/review confirm",
		"POST /api/confirm/session reconfirm",
		"POST /api/confirm/stacks/{agent}/{stack}/deploy confirm",
		"POST /api/confirm/stacks/{agent}/{stack}/remove confirm",
		"POST /api/confirm/tokens confirm",
		"POST /api/confirm/trust/{id}/accept confirm",
		"POST /api/confirm/trust/{id}/reject confirm",
		"POST /api/export session",
		"POST /api/hosts/{agent}/containers/{container}/reveal session",
		"POST /api/hosts/{agent}/findings/hide session",
		"POST /api/hosts/{agent}/findings/show session",
		"POST /api/hosts/{agent}/stacks/scan session",
		"POST /api/repo/fetch session",
		"POST /api/secrets/encrypt session",
		"POST /api/settings/dns-check/now session",
		"POST /api/settings/dns-check/test session",
		"POST /api/stacks/{agent}/{stack}/adopt session",
		"POST /api/stacks/{agent}/{stack}/compare session",
		"POST /api/stacks/{agent}/{stack}/compose-files session",
		"POST /api/stacks/{agent}/{stack}/create session",
		"POST /api/stacks/{agent}/{stack}/deploy session",
		"POST /api/stacks/{agent}/{stack}/deploy/preview session",
		"POST /api/stacks/{agent}/{stack}/files/restore session",
		"POST /api/stacks/{agent}/{stack}/plan session",
		"POST /api/stacks/{agent}/{stack}/secret session",
		"POST /api/tasks session",
		"POST /api/tasks/{id}/check session",
		"POST /api/tasks/{id}/delete session",
		"POST /api/tasks/{id}/done session",
		"POST /api/tasks/{id}/next session",
		"POST /api/trust/imported/acknowledge session",
		"POST /api/updates/check session",
		"POST /api/updates/check/refs session",
		"POST /api/v1/agents/{agent}/invite token",
		"POST /api/v1/agents/{agent}/replace token",
		"PUT /api/agents/{agent}/mute session",
		"PUT /api/archive/{agent}/{name}/files session",
		"PUT /api/domains/also-from session",
		"PUT /api/hosts/{agent}/access session",
		"PUT /api/hosts/{agent}/dns-check session",
		"PUT /api/hosts/{agent}/dns-check/agent session",
		"PUT /api/hosts/{agent}/dns-check/names session",
		"PUT /api/hosts/{agent}/dns-check/skip session",
		"PUT /api/hosts/{agent}/integrations session",
		"PUT /api/hosts/{agent}/machine session",
		"PUT /api/hosts/{agent}/route-settings session",
		"PUT /api/hosts/{agent}/site session",
		"PUT /api/hosts/{agent}/thresholds session",
		"PUT /api/machines/{machine} session",
		"PUT /api/networks/colors session",
		"PUT /api/settings/changelogs session",
		"PUT /api/settings/dns-check session",
		"PUT /api/settings/graph session",
		"PUT /api/settings/integrations session",
		"PUT /api/settings/ip-plan session",
		"PUT /api/settings/registries session",
		"PUT /api/settings/routes session",
		"PUT /api/settings/thresholds session",
		"PUT /api/settings/update-commands session",
		"PUT /api/settings/updates session",
		"PUT /api/settings/watch session",
		"PUT /api/sites/{site}/route-settings session",
		"PUT /api/sites/{site}/thresholds session",
		"PUT /api/stacks/{agent}/{stack}/files session",
		"PUT /api/tasks/{id} session",
	}
	if !slices.Equal(keys, want) {
		t.Errorf("routes:\n%s", strings.Join(keys, "\n"))
	}

	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	for _, r := range p.routes {
		path := r.Path
		switch r.Class {
		case httpserver.Public:
			continue
		case httpserver.Token:
			// No cookie counts here: without a token, every path is the same 401 (M-API-02).
			w := call(p.handler, r.Method, path, "", "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf)
			if w.Code != http.StatusUnauthorized || errCode(w) != "token.invalid" {
				t.Errorf("%s with a session but no token: %d %s", r.Key(), w.Code, errCode(w))
			}
			continue
		case httpserver.Agent:
			// Only a sealed message counts; a session or a CSRF token gives nothing.
			w := call(p.handler, r.Method, path, "", "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf)
			if w.Code != http.StatusBadRequest || w.Body.Len() != 0 {
				t.Errorf("%s with a session but no message: %d %q", r.Key(), w.Code, w.Body)
			}
			continue
		}
		w := call(p.handler, r.Method, path, "", "Origin", testUIURL, "X-CSRF-Token", csrf)
		if w.Code != http.StatusUnauthorized || errCode(w) != "auth.session.missing" {
			t.Errorf("%s without session: %d %s", r.Key(), w.Code, errCode(w))
		}
		if r.Method == http.MethodGet {
			continue
		}
		w = call(p.handler, r.Method, path, "", "Cookie", cookie, "Origin", testUIURL)
		if w.Code != http.StatusForbidden || errCode(w) != "auth.csrf.invalid" {
			t.Errorf("%s without CSRF token: %d %s", r.Key(), w.Code, errCode(w))
		}
		w = call(p.handler, r.Method, path, "", "Cookie", cookie, "Origin", "https://evil.example", "X-CSRF-Token", csrf)
		if w.Code != http.StatusForbidden || errCode(w) != "auth.origin.invalid" {
			t.Errorf("%s from another origin: %d %s", r.Key(), w.Code, errCode(w))
		}
		if r.Class == httpserver.Confirm {
			w = call(p.handler, r.Method, path, "", "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf)
			if w.Code != http.StatusForbidden || errCode(w) != "auth.reconfirm.required" {
				t.Errorf("%s without reconfirmation: %d %s", r.Key(), w.Code, errCode(w))
			}
		}
	}
}

func TestShell(t *testing.T) {
	p := testParts(t)
	w := call(p.handler, http.MethodGet, "/audit", "")
	if w.Code != 200 || w.Header().Get("Content-Security-Policy") != ui.Policy || !strings.Contains(w.Body.String(), `<html lang="en"`) {
		t.Errorf("shell: %d %v", w.Code, w.Header())
	}
	for path, code := range map[string]string{"/api/nothing": "http.not_found", "/assets/missing.js": "http.not_found", "/agent/v1/x": "http.not_found"} {
		w := call(p.handler, http.MethodGet, path, "")
		if w.Code != http.StatusNotFound || errCode(w) != code || w.Header().Get("Content-Security-Policy") != httpserver.APIPolicy {
			t.Errorf("%s: %d %s", path, w.Code, errCode(w))
		}
	}
	r := httptest.NewRequest(http.MethodGet, "http://evil.example/", nil)
	w = httptest.NewRecorder()
	p.handler.ServeHTTP(w, r)
	if w.Code != http.StatusMisdirectedRequest {
		t.Errorf("foreign host: %d", w.Code)
	}
}

// The event stream over real HTTP: audit entries arrive, logout closes it (M-AUTH-11).
func TestEventStream(t *testing.T) {
	p := testParts(t)
	srv := httptest.NewServer(p.handler)
	defer srv.Close()
	id, csrf := login(t, p.handler)

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/events?topics=audit,nav", nil)
	req.Host = "rosdock.example.com"
	req.Header.Set("Cookie", auth.CookieName+"="+id)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %d %v", resp.StatusCode, resp.Header)
	}
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "event: ") {
				lines <- strings.TrimPrefix(sc.Text(), "event: ")
			}
		}
		close(lines)
	}()
	expectEvent := func(want string) {
		t.Helper()
		select {
		case got, ok := <-lines:
			if !ok || got != want {
				t.Fatalf("event %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("no event %q", want)
		}
	}
	expectEvent("version")
	expectEvent("nav")

	// A new error entry updates the number of errors in the navigation.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.nav.run(ctx)
	if err := p.audit.Record(ctx, audit.Entry{Level: audit.Error, Code: audit.Cleaned, Actor: audit.ActorBot, Result: audit.Failed,
		Params: map[string]string{"count": "0", "days": "7"}}); err != nil {
		t.Fatal(err)
	}
	expectEvent("audit")
	expectEvent("nav")

	w := call(p.handler, http.MethodPost, "/api/auth/logout", "", "Cookie", auth.CookieName+"="+id, "Origin", testUIURL, "X-CSRF-Token", csrf)
	if w.Code != http.StatusNoContent {
		t.Fatalf("logout: %d", w.Code)
	}
	// The logout entry may arrive before the stream closes; then the stream ends.
	for {
		select {
		case got, ok := <-lines:
			if !ok {
				return
			}
			if got != "audit" {
				t.Fatalf("unexpected event %q", got)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("stream not closed at logout")
		}
	}
}
