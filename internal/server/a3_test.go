package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/server/admin"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/tokens"
)

func bearer(tok string) []string {
	return []string{"Authorization", "Bearer " + tok}
}

func mustToken(t *testing.T, p *parts, req tokens.CreateRequest) string {
	t.Helper()
	if req.ExpiresDays == 0 {
		req.ExpiresDays = 30
	}
	tok, _, err := p.tokens.Create(context.Background(), req, "rosdock-user")
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func invite(t *testing.T, p *parts, name, site string) {
	t.Helper()
	if _, err := p.agents.Invite(context.Background(), agents.InviteRequest{Name: name, Site: site, Actor: "rosdock-user", Trigger: "rosdock-user"}); err != nil {
		t.Fatal(err)
	}
}

// M-API-02: without a valid token, every path under /api/v1/, existing or not, gets the same
// answer, so that nobody can probe for agent names.
func TestAPIv1SameRefusal(t *testing.T) {
	p := testParts(t)
	invite(t, p, "a.example.org", "")
	valid := mustToken(t, p, tokens.CreateRequest{Name: "ansible", Rights: tokens.Rights, All: true})
	parts := strings.Split(valid, ".")
	wrongSecret := parts[0] + "." + parts[1] + "." + strings.Repeat("A", len(parts[2]))
	var first *httptest.ResponseRecorder
	for _, path := range []string{"/api/v1/agents", "/api/v1/agents/a.example.org", "/api/v1/agents/missing.example.org",
		"/api/v1/nothing", "/api/v1/", "/api/v1/agents/a.example.org/invite", "/api/v1/health/agents"} {
		for _, hdr := range [][]string{nil, bearer("x"), bearer(wrongSecret), bearer(valid + "x"), {"Authorization", "Basic " + valid}} {
			w := call(p.handler, http.MethodGet, path, "", hdr...)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("%s %v: %d", path, hdr, w.Code)
			}
			if first == nil {
				first = w
				continue
			}
			if w.Body.String() != first.Body.String() || w.Header().Get("WWW-Authenticate") != first.Header().Get("WWW-Authenticate") {
				t.Fatalf("%s: answer differs: %q vs %q", path, w.Body, first.Body)
			}
		}
	}
	// With a valid token an unknown path is 404.
	if w := call(p.handler, http.MethodGet, "/api/v1/nothing", "", bearer(valid)...); w.Code != http.StatusNotFound {
		t.Fatalf("unknown path with a token: %d", w.Code)
	}
	// A session cookie is no token.
	id, _ := login(t, p.handler)
	if w := call(p.handler, http.MethodGet, "/api/v1/agents", "", "Cookie", "__Host-rosdock-session="+id); w.Code != http.StatusUnauthorized {
		t.Fatal("session accepted as token")
	}
}

// M-API-01, M-API-03, M-API-04: rights, scope, client ranges, expiry, limit, audit.
func TestAPIv1Tokens(t *testing.T) {
	p := testParts(t)
	invite(t, p, "nas.zingst.example.org", "zingst")
	invite(t, p, "pi.berlin.example.org", "berlin")
	read := mustToken(t, p, tokens.CreateRequest{Name: "monitor", Rights: []string{tokens.RightRead}, Sites: []string{"zingst"}})
	inv := mustToken(t, p, tokens.CreateRequest{Name: "ansible", Rights: []string{tokens.RightInvite, tokens.RightRead}, Names: []string{"*.zingst.example.org"}})

	// Scope: an agent outside it is answered like a missing one.
	w := call(p.handler, http.MethodGet, "/api/v1/agents/pi.berlin.example.org", "", bearer(read)...)
	missing := call(p.handler, http.MethodGet, "/api/v1/agents/none.example.org", "", bearer(read)...)
	if w.Code != http.StatusNotFound || w.Body.String() != missing.Body.String() {
		t.Fatalf("agent outside the scope: %d %s", w.Code, w.Body)
	}
	if w := call(p.handler, http.MethodGet, "/api/v1/agents/nas.zingst.example.org", "", bearer(read)...); w.Code != http.StatusOK {
		t.Fatalf("agent in scope: %d", w.Code)
	}
	w = call(p.handler, http.MethodGet, "/api/v1/agents", "", bearer(read)...)
	if !strings.Contains(w.Body.String(), "nas.zingst") || strings.Contains(w.Body.String(), "pi.berlin") {
		t.Fatalf("list not scoped: %s", w.Body)
	}
	if w := call(p.handler, http.MethodGet, "/api/v1/agents?status=never", "", bearer(read)...); !strings.Contains(w.Body.String(), "nas.zingst") {
		t.Fatalf("status filter: %s", w.Body)
	}
	if w := call(p.handler, http.MethodGet, "/api/v1/agents?status=bad", "", bearer(read)...); w.Code != http.StatusBadRequest {
		t.Fatal("unknown status accepted")
	}
	// Rights: reading is not inviting.
	if w := call(p.handler, http.MethodPost, "/api/v1/agents/new.zingst.example.org/invite", "", bearer(read)...); w.Code != http.StatusForbidden {
		t.Fatalf("invite without the right: %d", w.Code)
	}
	// An invite outside the scope is 403; inside it 201 with the token and the fingerprint.
	if w := call(p.handler, http.MethodPost, "/api/v1/agents/x.berlin.example.org/invite", "", bearer(inv)...); w.Code != http.StatusForbidden {
		t.Fatalf("invite outside the scope: %d", w.Code)
	}
	// A token for a site cannot reach an agent of another site by naming its own site.
	siteInv := mustToken(t, p, tokens.CreateRequest{Name: "zingst", Rights: []string{tokens.RightInvite}, Sites: []string{"zingst"}})
	jsonH := append(bearer(siteInv), "Content-Type", "application/json")
	if w := call(p.handler, http.MethodPost, "/api/v1/agents/pi.berlin.example.org/invite", `{"site":"zingst"}`, jsonH...); w.Code != http.StatusForbidden {
		t.Fatalf("invite for an agent of another site: %d", w.Code)
	}
	// A token for name patterns cannot put a new agent into a site; one for the site can, and
	// a repeated invite with the site the agent already has stays possible (separate review A3).
	invJSON := append(bearer(inv), "Content-Type", "application/json")
	if w := call(p.handler, http.MethodPost, "/api/v1/agents/s1.zingst.example.org/invite", `{"site":"berlin"}`, invJSON...); w.Code != http.StatusForbidden {
		t.Fatalf("a name pattern chose a site: %d", w.Code)
	}
	if _, err := p.agents.Get(context.Background(), "s1.zingst.example.org"); !errors.Is(err, agents.ErrNotFound) {
		t.Fatal("refused invite created the agent")
	}
	if w := call(p.handler, http.MethodPost, "/api/v1/agents/s2.zingst.example.org/invite", `{"site":"zingst"}`, jsonH...); w.Code != http.StatusCreated {
		t.Fatalf("invite into the token's site: %d", w.Code)
	}
	if w := call(p.handler, http.MethodPost, "/api/v1/agents/nas.zingst.example.org/invite", `{"site":"zingst"}`, invJSON...); w.Code != http.StatusCreated {
		t.Fatalf("repeated invite with the agent's own site: %d", w.Code)
	}
	w = call(p.handler, http.MethodPost, "/api/v1/agents/new.zingst.example.org/invite", "", bearer(inv)...)
	var got struct {
		Token       string `json:"invite_token"`
		Fingerprint string `json:"server_fingerprint"`
	}
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &got) != nil || !strings.HasPrefix(got.Token, "rdi1.") ||
		got.Fingerprint != p.key.Public().Fingerprint().String() {
		t.Fatalf("invite: %d %s", w.Code, w.Body)
	}
	// Repeat for an agent that never enrolled: a new token (D-50); replace needs its right.
	if w := call(p.handler, http.MethodPost, "/api/v1/agents/new.zingst.example.org/invite", "", bearer(inv)...); w.Code != http.StatusCreated {
		t.Fatalf("second invite: %d", w.Code)
	}
	if w := call(p.handler, http.MethodPost, "/api/v1/agents/new.zingst.example.org/replace", "", bearer(inv)...); w.Code != http.StatusForbidden {
		t.Fatalf("replace without the right: %d", w.Code)
	}
	// The health numbers are scoped too: new.zingst.example.org has no site, so the token
	// for site zingst sees only nas and s2.
	w = call(p.handler, http.MethodGet, "/api/v1/health/agents", "", bearer(read)...)
	if !strings.Contains(w.Body.String(), `"total":2`) || !strings.Contains(w.Body.String(), `"never":2`) {
		t.Fatalf("health: %s", w.Body)
	}
	// Every request is in the audit log, as api:<name>.
	entries, _, err := p.audit.Query(context.Background(), audit.Filter{Code: audit.TokenUsed, Limit: 200})
	if err != nil || len(entries) < 8 || entries[0].Actor != "api:monitor" {
		t.Fatalf("audit: %d entries, %v", len(entries), err)
	}
	// Limit per token (M-API-04).
	limited := false
	for i := 0; i < 60; i++ {
		if call(p.handler, http.MethodGet, "/api/v1/agents", "", bearer(read)...).Code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("no limit per token")
	}
	if call(p.handler, http.MethodGet, "/api/v1/agents", "", bearer(inv)...).Code != http.StatusOK {
		t.Fatal("one token's limit hit another")
	}
	// Client ranges: a token for 10.0.0.0/8 is refused from 192.0.2.1 (the test client).
	ranged := mustToken(t, p, tokens.CreateRequest{Name: "ranged", Rights: []string{tokens.RightRead}, All: true, CIDRs: []string{"10.0.0.0/8"}})
	if call(p.handler, http.MethodGet, "/api/v1/agents", "", bearer(ranged)...).Code != http.StatusUnauthorized {
		t.Fatal("token used from outside its ranges")
	}
	// Revoked and expired tokens.
	list, _ := p.tokens.List(context.Background())
	for _, tk := range list {
		if tk.Name == "ansible" {
			if err := p.tokens.Revoke(context.Background(), tk.ID, "rosdock-user"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if call(p.handler, http.MethodGet, "/api/v1/agents", "", bearer(inv)...).Code != http.StatusUnauthorized {
		t.Fatal("revoked token accepted")
	}
	if _, err := p.db.Read().Exec(`SELECT 1`); err != nil {
		t.Fatal(err)
	}
	if err := p.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE api_tokens SET expires = ? WHERE name = 'monitor'`, "2000-01-01T00:00:00.000Z")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if call(p.handler, http.MethodGet, "/api/v1/agents/nas.zingst.example.org", "", bearer(read)...).Code != http.StatusUnauthorized {
		t.Fatal("expired token accepted")
	}
	// The database holds no token (M-API-01, prompt 5.11).
	dataDir := filepath.Dir(p.db.Path())
	for _, f := range []string{"rosdock.db", "rosdock.db-wal"} {
		b, _ := os.ReadFile(filepath.Join(dataDir, f))
		for _, tok := range []string{read, inv, ranged, got.Token} {
			if bytes.Contains(b, []byte(tok)) || bytes.Contains(b, []byte(strings.Split(tok, ".")[2])) {
				t.Fatalf("a token is in %s", f)
			}
		}
	}
}

func TestTokenRequests(t *testing.T) {
	p := testParts(t)
	bad := []tokens.CreateRequest{
		{Name: "Bad Name", Rights: tokens.Rights, All: true, ExpiresDays: 1},
		{Name: "a", Rights: nil, All: true, ExpiresDays: 1},
		{Name: "a", Rights: []string{"agent:delete"}, All: true, ExpiresDays: 1},
		{Name: "a", Rights: []string{tokens.RightRead, tokens.RightRead}, All: true, ExpiresDays: 1},
		{Name: "a", Rights: tokens.Rights, ExpiresDays: 1},                                           // no scope at all
		{Name: "a", Rights: tokens.Rights, All: true, Sites: []string{"x"}, ExpiresDays: 1},          // both
		{Name: "a", Rights: tokens.Rights, Names: []string{"[a-z]*"}, ExpiresDays: 1},                // no regular expressions
		{Name: "a", Rights: tokens.Rights, Sites: []string{"Zingst"}, ExpiresDays: 1},                // site name
		{Name: "a", Rights: tokens.Rights, All: true, ExpiresDays: 366},                              // too long
		{Name: "a", Rights: tokens.Rights, All: true, ExpiresDays: 0},                                // no expiry
		{Name: "a", Rights: tokens.Rights, All: true, ExpiresDays: 1, CIDRs: []string{"10.0.0.1/8"}}, // host bits
	}
	for i, req := range bad {
		if _, _, err := p.tokens.Create(context.Background(), req, "x"); err == nil {
			t.Errorf("request %d accepted", i)
		}
	}
	mustToken(t, p, tokens.CreateRequest{Name: "same", Rights: tokens.Rights, All: true})
	if _, _, err := p.tokens.Create(context.Background(), tokens.CreateRequest{Name: "same", Rights: tokens.Rights, All: true, ExpiresDays: 1}, "x"); err == nil {
		t.Fatal("name used twice")
	}
	// Creating needs the reconfirmation; the list never shows a secret.
	id, csrf := login(t, p.handler)
	cookie := "__Host-rosdock-session=" + id
	w := call(p.handler, http.MethodPost, "/api/confirm/tokens", `{"name":"x","rights":["agent:read"],"scope_all":true,"expires_days":1}`,
		"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
	if w.Code != http.StatusForbidden {
		t.Fatalf("token created without reconfirmation: %d", w.Code)
	}
	w = call(p.handler, http.MethodGet, "/api/tokens", "", "Cookie", cookie)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "rdt1.") || strings.Contains(w.Body.String(), "hash") {
		t.Fatalf("token list: %d %s", w.Code, w.Body)
	}
}

// M-AUTH-13, D-28: the agent port serves only the agent endpoints, whatever the Host header
// says; there is no login page, no UI and no API.
func TestAgentPort(t *testing.T) {
	p := testParts(t)
	h, err := httpserver.NewAgentHandler(p.routes)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/healthz", "/login", "/api/auth/session", "/api/auth/login", "/api/agents", "/api/v1/agents",
		"/api/confirm/session", "/assets/app.js", "/agent/v1/", "/agent/v1/x", "/agent", "/index.html", "/sw.js"} {
		for _, host := range []string{"rosdock.example.com", "192.168.88.1", "evil.example"} {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				r := httptest.NewRequest(method, "http://"+host+path, nil)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != http.StatusNotFound {
					t.Errorf("%s %s on %s: %d", method, path, host, w.Code)
				}
			}
		}
	}
	r := httptest.NewRequest(http.MethodGet, "http://192.168.88.1/agent/v1/server-key", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || w.Body.String() != p.key.Public().String() {
		t.Fatalf("server key on the agent port: %d", w.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "http://192.168.88.1/agent/v1/poll", strings.NewReader("x"))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("poll on the agent port: %d", w.Code)
	}
	// On the UI port the agent paths work under any host name too (D-29).
	r = httptest.NewRequest(http.MethodGet, "http://192.168.88.1/agent/v1/server-key", nil)
	w = httptest.NewRecorder()
	p.handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("server key on the UI port under another host: %d", w.Code)
	}
}

// The browser endpoints of the agents: create with an invite, reconfirmation for replace and
// revoke, mute as a commit.
func TestAgentEndpoints(t *testing.T) {
	p := testParts(t)
	id, csrf := login(t, p.handler)
	h := []string{"Cookie", "__Host-rosdock-session=" + id, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}
	w := call(p.handler, http.MethodPost, "/api/agents", `{"name":"nas.example.org","site":"zingst"}`, h...)
	var inv agents.Invite
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &inv) != nil || !strings.HasPrefix(inv.Token, "rdi1.") || !strings.Contains(inv.Commands, inv.Token) {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if w := call(p.handler, http.MethodPost, "/api/agents", `{"name":"rosdock.example.org"}`, h...); w.Code != http.StatusBadRequest || errCode(w) != "agent.name.invalid" {
		t.Fatalf("server's own name: %d %s", w.Code, errCode(w))
	}
	w = call(p.handler, http.MethodGet, "/api/agents", "", h...)
	if !strings.Contains(w.Body.String(), `"site":"zingst"`) || strings.Contains(w.Body.String(), inv.Token) {
		t.Fatalf("list: %s", w.Body)
	}
	for _, path := range []string{"/api/confirm/agents/nas.example.org/revoke", "/api/confirm/agents/nas.example.org/replace"} {
		if w := call(p.handler, http.MethodPost, path, `{}`, h...); w.Code != http.StatusForbidden || errCode(w) != "auth.reconfirm.required" {
			t.Fatalf("%s without reconfirmation: %d", path, w.Code)
		}
	}
	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if w := call(p.handler, http.MethodPut, "/api/agents/nas.example.org/mute", `{"until":"`+until+`","reason":"rack move"}`, h...); w.Code != http.StatusNoContent {
		t.Fatalf("mute: %d %s", w.Code, w.Body)
	}
	b, err := p.repo.Head().ReadFile(context.Background(), "nas.example.org/_rosdock.yml")
	if err != nil || !strings.Contains(string(b), "rack move") {
		t.Fatalf("mute not committed: %s %v", b, err)
	}
	if in, _ := p.agents.Get(context.Background(), "nas.example.org"); in.Muted == nil {
		t.Fatal("mute not in effect")
	}
	if w := call(p.handler, http.MethodPut, "/api/agents/nas.example.org/mute", `{"until":"2000-01-01T00:00:00Z"}`, h...); w.Code != http.StatusBadRequest {
		t.Fatal("mute in the past")
	}
	if w := call(p.handler, http.MethodDelete, "/api/agents/nas.example.org/mute", "", h...); w.Code != http.StatusNoContent {
		t.Fatalf("unmute: %d", w.Code)
	}
	if w := call(p.handler, http.MethodGet, "/api/repo/status", "", h...); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"head"`) {
		t.Fatalf("repo status: %s", w.Body)
	}
	if w := call(p.handler, http.MethodPost, "/api/repo/fetch", "", h...); w.Code != http.StatusOK {
		t.Fatalf("fetch now: %d", w.Code)
	}
}

// M-SEC-01 (stage A3): the invite token, a machine token, the token of the Git remote and the
// server's seed appear in no log (also at debug), no database file, no audit entry and no
// answer, except the one answer that creates the invite or the machine token.
func TestNoA3SecretsLeak(t *testing.T) {
	// A made-up canary, joined at run time so that the line does not look like a real token.
	remoteToken := "canary-repo-" + "token-canaryxremot"
	var logs syncBuffer
	p := testPartsWith(t, &logs, "ROSDOCK_REPO_REMOTE_URL=https://127.0.0.1:1/ops/rosdock.git", "ROSDOCK_REPO_REMOTE_TOKEN="+remoteToken)
	id, csrf := login(t, p.handler)
	h := []string{"Cookie", "__Host-rosdock-session=" + id, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}
	w := call(p.handler, http.MethodPost, "/api/agents", `{"name":"nas.example.org"}`, h...)
	var inv agents.Invite
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &inv) != nil {
		t.Fatalf("invite: %d", w.Code)
	}
	machine := mustToken(t, p, tokens.CreateRequest{Name: "ansible", Rights: tokens.Rights, All: true})
	_ = call(p.handler, http.MethodGet, "/api/v1/agents", "", bearer(machine)...)
	_ = call(p.handler, http.MethodPost, "/api/v1/agents/x.example.org/invite", "", bearer(machine)...)
	_, _ = p.repo.FetchNow(context.Background()) // the remote is unreachable: errors are logged
	seedFile, err := os.ReadFile(filepath.Join(filepath.Dir(p.db.Path()), "keys", "server.key"))
	if err != nil {
		t.Fatal(err)
	}
	seed := strings.TrimSpace(strings.TrimPrefix(string(seedFile), "rosdock-seed1:"))
	canaries := map[string]string{"invite token": inv.Token, "invite secret": strings.Split(inv.Token, ".")[2],
		"machine token": machine, "machine secret": strings.Split(machine, ".")[2], "remote token": remoteToken, "seed": seed}
	var answers bytes.Buffer
	for _, path := range []string{"/api/agents", "/api/agents/nas.example.org", "/api/tokens", "/api/settings", "/api/repo/status",
		"/api/trust/pending", "/api/audit?limit=200"} {
		answers.Write(call(p.handler, http.MethodGet, path, "", h...).Body.Bytes())
	}
	answers.Write(call(p.handler, http.MethodGet, "/api/v1/agents", "", bearer(machine)...).Body.Bytes())
	for name, c := range canaries {
		if strings.Contains(answers.String(), c) {
			t.Errorf("an answer contains the %s", name)
		}
		if strings.Contains(logs.String(), c) {
			t.Errorf("the log contains the %s", name)
		}
	}
	// Every file of the data directory except the key file itself.
	_ = filepath.Walk(filepath.Dir(p.db.Path()), func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || strings.HasSuffix(path, filepath.Join("keys", "server.key")) {
			return nil
		}
		b, _ := os.ReadFile(path)
		for name, c := range canaries {
			if bytes.Contains(b, []byte(c)) {
				t.Errorf("%s is in %s", name, path)
			}
		}
		return nil
	})
}

// The admin socket (architecture 7.6): mode 0600, the same checks and an audit entry with the
// actor rosdock-cli; a file that is not a socket at its path stops the start.
func TestAdminSocket(t *testing.T) {
	p := testParts(t)
	dir, err := os.MkdirTemp("", "rd") // short: a socket path has at most 108 bytes
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ln, err := admin.Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Lstat(filepath.Join(dir, admin.SocketName))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v %v", st.Mode(), err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { admin.Serve(ctx, ln, p.agents, slog.New(slog.DiscardHandler)); close(done) }()
	defer func() { cancel(); <-done }()
	inv, err := admin.Invite(context.Background(), dir, admin.InviteRequest{Name: "cli.example.org"})
	if err != nil || !strings.HasPrefix(inv.Token, "rdi1.") {
		t.Fatalf("invite: %v", err)
	}
	entries, _, _ := p.audit.Query(context.Background(), audit.Filter{Code: audit.AgentInvited})
	if len(entries) != 1 || entries[0].Actor != admin.Actor {
		t.Fatalf("audit: %+v", entries)
	}
	if _, err := admin.Invite(context.Background(), dir, admin.InviteRequest{Name: "Bad"}); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("bad name: %v", err)
	}
	// A left-over socket is replaced; a regular file is not.
	other, _ := os.MkdirTemp("", "rd")
	defer os.RemoveAll(other)
	if err := os.WriteFile(filepath.Join(other, admin.SocketName), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Listen(other); err == nil {
		t.Fatal("a regular file at the socket path was replaced")
	}
}
