package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

// M-AUTH-01: no start without credentials, in both modes, with one line naming the variable.
func TestAuthRules(t *testing.T) {
	ui := "ROSDOCK_HTTP_UI_URL=https://rosdock.example.com"
	proxy := []string{ui, "ROSDOCK_AUTH_MODE=proxy", "ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=172.18.0.5", "ROSDOCK_AUTH_PROXY_USER_HEADER=Remote-User"}
	cases := []struct {
		name string
		env  []string
		want string // "" = accepted
	}{
		{"password missing", []string{ui}, "ROSDOCK_AUTH_PASSWORD_FILE is not set"},
		{"password file", []string{ui, "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password"}, ""},
		{"password direct", []string{ui, "ROSDOCK_AUTH_PASSWORD=" + testPassword}, ""},
		{"hash file", []string{ui, "ROSDOCK_AUTH_PASSWORD_HASH_FILE=/run/secrets/hash"}, ""},
		{"password short", []string{ui, "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/short"}, "shorter than 16 characters"},
		{"password 15 runes", []string{ui, "ROSDOCK_AUTH_PASSWORD=äöüäöüäöüäöüäöü"}, "shorter than 16 characters"},
		{"password 16 runes", []string{ui, "ROSDOCK_AUTH_PASSWORD=äöüäöüäöüäöüäöüß"}, ""},
		{"hash invalid", []string{ui, "ROSDOCK_AUTH_PASSWORD_HASH_FILE=/run/secrets/password"}, "not an argon2id or bcrypt hash"},
		{"password and hash", []string{ui, "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password", "ROSDOCK_AUTH_PASSWORD_HASH_FILE=/run/secrets/hash"}, "are both set"},
		{"password twice", []string{ui, "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password", "ROSDOCK_AUTH_PASSWORD=" + testPassword}, "are both set"},
		{"header in password mode", []string{ui, "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password", "ROSDOCK_AUTH_PROXY_USER_HEADER=Remote-User"}, "only used in mode proxy"},
		{"totp", []string{ui, "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password", "ROSDOCK_AUTH_TOTP_SECRET_FILE=/run/secrets/totp"}, ""},
		{"totp alone", []string{ui, "ROSDOCK_AUTH_TOTP_SECRET_FILE=/run/secrets/totp"}, "ROSDOCK_AUTH_PASSWORD_FILE is not set"},
		{"ui url missing", []string{"ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password"}, "ROSDOCK_HTTP_UI_URL is required"},
		{"proxy", proxy, ""},
		{"proxy without ranges", []string{ui, "ROSDOCK_AUTH_MODE=proxy", "ROSDOCK_AUTH_PROXY_USER_HEADER=Remote-User"}, "ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS is required in mode proxy"},
		{"proxy without header", []string{ui, "ROSDOCK_AUTH_MODE=proxy", "ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=172.18.0.5"}, "ROSDOCK_AUTH_PROXY_USER_HEADER is required in mode proxy"},
		// D-111: in mode proxy the login proxy protects rosdock; password and TOTP are refused.
		{"proxy with totp", append(slices.Clone(proxy), "ROSDOCK_AUTH_TOTP_SECRET_FILE=/run/secrets/totp"), "ROSDOCK_AUTH_TOTP_SECRET is only used in mode password"},
		{"proxy with password", append(slices.Clone(proxy), "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password"), "ROSDOCK_AUTH_PASSWORD is only used in mode password"},
		{"proxy with hash", append(slices.Clone(proxy), "ROSDOCK_AUTH_PASSWORD_HASH_FILE=/run/secrets/hash"), "ROSDOCK_AUTH_PASSWORD_HASH is only used in mode password"},
		{"proxy logout authentik", append(slices.Clone(proxy), "ROSDOCK_AUTH_PROXY_LOGOUT_URL=https://rosdock.example.com/outpost.goauthentik.io/sign_out"), ""},
		{"proxy logout authelia", append(slices.Clone(proxy), "ROSDOCK_AUTH_PROXY_LOGOUT_URL=https://auth.example.com/logout"), ""},
		{"proxy logout http localhost", append(slices.Clone(proxy), "ROSDOCK_AUTH_PROXY_LOGOUT_URL=http://localhost:9000/logout"), ""},
		{"proxy logout http", append(slices.Clone(proxy), "ROSDOCK_AUTH_PROXY_LOGOUT_URL=http://auth.example.com/logout"), "http:// only for localhost"},
		{"proxy logout path", append(slices.Clone(proxy), "ROSDOCK_AUTH_PROXY_LOGOUT_URL=/oauth2/sign_out"), "scheme must be one of"},
		{"proxy logout no host", append(slices.Clone(proxy), "ROSDOCK_AUTH_PROXY_LOGOUT_URL=https:///logout"), "needs a host name"},
		{"proxy logout script", append(slices.Clone(proxy), "ROSDOCK_AUTH_PROXY_LOGOUT_URL=javascript:alert(1)"), "scheme must be one of"},
		{"proxy logout user", append(slices.Clone(proxy), "ROSDOCK_AUTH_PROXY_LOGOUT_URL=https://u:p@auth.example.com/logout"), "must not contain a user"},
		{"logout in password mode", []string{ui, "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password", "ROSDOCK_AUTH_PROXY_LOGOUT_URL=https://rosdock.example.com/oauth2/sign_out"}, "ROSDOCK_AUTH_PROXY_LOGOUT_URL is only used in mode proxy"},
		{"proxy with password and hash", append(slices.Clone(proxy), "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password", "ROSDOCK_AUTH_PASSWORD_HASH_FILE=/run/secrets/hash"), "are both set"},
	}
	for _, c := range cases {
		_, err := Load(Server, append(c.env, "ROSDOCK_CORE_HOST_NAME=rosdock.example.org"), serverFiles)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "" && err == nil:
			t.Errorf("%s: accepted", c.name)
		case c.want != "" && !strings.Contains(err.Error(), c.want):
			t.Errorf("%s: error %q does not contain %q", c.name, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), testPassword) {
			t.Errorf("%s: error contains the password", c.name)
		}
	}
	// The agent has none of these rules.
	if _, err := Load(Agent, agentEnv(), nil); err != nil {
		t.Errorf("agent: %v", err)
	}
}

func TestNotices(t *testing.T) {
	codes := func(c *Config) []string {
		var out []string
		for _, n := range c.Notices() {
			out = append(out, n.Code)
		}
		return out
	}
	// Mode proxy without password and TOTP is the normal case (D-111): no notice.
	cfg, err := Load(Server, []string{"ROSDOCK_CORE_HOST_NAME=r.example.org", "ROSDOCK_HTTP_UI_URL=https://r.example.com", "ROSDOCK_AUTH_MODE=proxy",
		"ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=172.18.0.5, fd00::5", "ROSDOCK_AUTH_PROXY_USER_HEADER=X-authentik-username"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := codes(cfg); len(got) != 0 {
		t.Errorf("notices = %v", got)
	}
	want := []netip.Prefix{netip.MustParsePrefix("172.18.0.5/32"), netip.MustParsePrefix("fd00::5/128")}
	if got := cfg.Prefixes(HTTPTrustedProxyCIDRs); !slices.Equal(got, want) {
		t.Errorf("prefixes = %v", got)
	}

	// D-41: a range wider than one address gives one notice per range, in both modes.
	cfg, err = loadServer("ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=172.18.0.0/16,10.0.0.7,fd00::/64")
	if err != nil {
		t.Fatal(err)
	}
	var wide []string
	for _, n := range cfg.Notices() {
		if n.Code == "config.trusted_proxy_wide" {
			wide = append(wide, n.Params["cidr"])
		}
	}
	if !slices.Equal(wide, []string{"172.18.0.0/16", "fd00::/64"}) {
		t.Errorf("wide ranges = %v", wide)
	}

	// Prompt 6.8: readable passwords in the repository only with a warning.
	cfg, err = loadServer("ROSDOCK_SECRETS_REPO_MODE=plaintext")
	if err != nil {
		t.Fatal(err)
	}
	if got := codes(cfg); !slices.Contains(got, "config.secrets_plaintext") {
		t.Errorf("notices = %v", got)
	}

	// A secret set directly: notice with the name, never the value.
	cfg, err = Load(Server, []string{"ROSDOCK_CORE_HOST_NAME=r.example.org", "ROSDOCK_HTTP_UI_URL=https://r.example.com", "ROSDOCK_AUTH_PASSWORD=" + testPassword}, nil)
	if err != nil {
		t.Fatal(err)
	}
	n := cfg.Notices()
	if len(n) != 1 || n[0].Code != "config.secret_direct" || n[0].Params["name"] != AuthPassword {
		t.Errorf("notices = %+v", n)
	}
	n[0].Params["name"] = "changed"
	if cfg.Notices()[0].Params["name"] != AuthPassword {
		t.Error("Notices() returns shared maps")
	}
	for _, w := range cfg.Warnings() {
		if strings.Contains(w, testPassword) {
			t.Error("warning contains the password")
		}
	}
}

func TestUIURL(t *testing.T) {
	good := []string{
		"https://rosdock.example.com", "https://rosdock.example.com/", "https://rosdock.example.com:8443",
		"http://localhost:8080", "http://127.0.0.1:8080", "http://[::1]:8080", "https://192.168.88.1",
	}
	for _, u := range good {
		// First in the list: the first value of a name counts.
		if _, err := Load(Server, append([]string{"ROSDOCK_HTTP_UI_URL=" + u}, serverEnv()...), serverFiles); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	bad := []string{
		"http://rosdock.example.com", "http://192.168.1.10", "ftp://rosdock.example.com", "https://",
		"https://rosdock.example.com/rosdock", "https://user@rosdock.example.com", "https://rosdock.example.com?x=1",
		"https://rosdock.example.com#x", "rosdock.example.com", "https:rosdock.example.com", "https://rosdock.example.com/%2e%2e",
	}
	for _, u := range bad {
		if _, err := Load(Server, []string{"ROSDOCK_CORE_HOST_NAME=r.example.org", "ROSDOCK_HTTP_UI_URL=" + u, "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password"}, serverFiles); err == nil {
			t.Errorf("%s: accepted", u)
		}
	}
}

func TestHostOfURL(t *testing.T) {
	cases := map[string][2]string{
		"https://Rosdock.Example.com":       {"https", "rosdock.example.com"},
		"https://rosdock.example.com:443/":  {"https", "rosdock.example.com"},
		"https://rosdock.example.com:8443":  {"https", "rosdock.example.com:8443"},
		"http://localhost:80":               {"http", "localhost"},
		"http://127.0.0.1:8080":             {"http", "127.0.0.1:8080"},
		"http://[::1]:8080":                 {"http", "[::1]:8080"},
		"https://[2001:db8::1]":             {"https", "[2001:db8::1]"},
		"https://[2001:db8::1]:443":         {"https", "[2001:db8::1]"},
		"https://xn--rsdock-wxa.example.de": {"https", "xn--rsdock-wxa.example.de"},
	}
	for in, want := range cases {
		s, h := HostOfURL(in)
		if s != want[0] || h != want[1] {
			t.Errorf("%s: %s %s, want %v", in, s, h, want)
		}
	}
}

func TestTOTPSecret(t *testing.T) {
	good := []string{"JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP", "jbsw y3dp ehpk 3pxp jbsw y3dp ehpk 3pxp", "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP===="}
	for _, s := range good {
		b, err := DecodeTOTPSecret(s)
		if err != nil || len(b) != 20 {
			t.Errorf("%q: %v (%d bytes)", s, err, len(b))
		}
		if err := checkTOTPSecret(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	bad := map[string]string{
		"JBSWY3DPEHPK3PXP":                 "shorter than 160 bits", // 80 bits
		"JBSWY3DPEHPK3PX1JBSWY3DPEHPK3PXP": "not valid Base32",
		strings.Repeat("A", 210):           "longer than 1024 bits",
	}
	for s, want := range bad {
		if err := checkTOTPSecret(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", s, err, want)
		}
	}
}

func TestHeaderName(t *testing.T) {
	for _, h := range []string{"Remote-User", "X-authentik-username", "X-Forwarded-User", "X-Auth-Request-User"} {
		if err := checkHeaderName(h); err != nil {
			t.Errorf("%s: %v", h, err)
		}
	}
	for _, h := range []string{"", "Remote User", "Remote-User:", "X-Forwarded-For", "x-forwarded-for", "Cookie",
		"Authorization", "Host", "Origin", "X-CSRF-Token", strings.Repeat("a", 65), "Ü-User"} {
		if err := checkHeaderName(h); err == nil {
			t.Errorf("%q: accepted", h)
		}
	}
}

func TestLanguage(t *testing.T) {
	for _, l := range []string{"en", "de", "pt-BR", "gsw"} {
		if err := checkLanguage(l); err != nil {
			t.Errorf("%s: %v", l, err)
		}
	}
	for _, l := range []string{"", "EN", "e", "english", "de_DE", "de-de", "../en", "en/", "en.json"} {
		if err := checkLanguage(l); err == nil {
			t.Errorf("%q: accepted", l)
		}
	}
}

func testCert(t *testing.T) string {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// Rules of stage A3: server addresses of the agent (M-PROTO-08), the Git remote (D-32,
// D-46), the host name of the server, the agent port and the reachability times (6.23).
func TestA3Rules(t *testing.T) {
	cert := testCert(t)
	token := "rdi1.AAAAAAAAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA." + strings.Repeat("A", 64)
	files := testFiles(map[string]string{
		"/run/secrets/password": testPassword + "\n",
		"/run/secrets/token":    "glpat-abcdefghijklmnop\n",
		"/run/secrets/invite":   token + "\n",
		"/run/secrets/ca.pem":   cert,
		"/run/secrets/key.pem":  "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n",
		"/run/secrets/text":     "hello\n",
	})
	remote := []string{"ROSDOCK_REPO_REMOTE_URL=https://git.example.org/ops/rosdock.git", "ROSDOCK_REPO_REMOTE_TOKEN_FILE=/run/secrets/token"}
	server := []struct {
		name string
		env  []string
		want string
	}{
		{"remote", remote, ""},
		{"remote with CA and user", append(remote, "ROSDOCK_REPO_REMOTE_CA_FILE=/run/secrets/ca.pem", "ROSDOCK_REPO_REMOTE_USER=deploy"), ""},
		{"remote without token", remote[:1], "needs ROSDOCK_REPO_REMOTE_TOKEN_FILE"},
		{"token without remote", remote[1:], "only used with ROSDOCK_REPO_REMOTE_URL"},
		{"user without remote", []string{"ROSDOCK_REPO_REMOTE_USER=x"}, "only used with ROSDOCK_REPO_REMOTE_URL"},
		{"CA without remote", []string{"ROSDOCK_REPO_REMOTE_CA_FILE=/run/secrets/ca.pem"}, "only used with ROSDOCK_REPO_REMOTE_URL"},
		{"remote http", []string{"ROSDOCK_REPO_REMOTE_URL=http://git.example.org/a.git", "ROSDOCK_REPO_REMOTE_TOKEN_FILE=/run/secrets/token"}, "scheme"},
		{"remote ssh", []string{"ROSDOCK_REPO_REMOTE_URL=ssh://git@git.example.org/a.git"}, "scheme"},
		{"remote with user", []string{"ROSDOCK_REPO_REMOTE_URL=https://u:p@git.example.org/a.git"}, "must not contain a user"},
		{"remote without path", []string{"ROSDOCK_REPO_REMOTE_URL=https://git.example.org"}, "needs the path"},
		{"remote with quote", []string{"ROSDOCK_REPO_REMOTE_URL=https://git.example.org/a\".git"}, "invalid"},
		{"CA not PEM", append(remote, "ROSDOCK_REPO_REMOTE_CA_FILE=/run/secrets/text"), "PEM certificates"},
		{"CA is a key", append(remote, "ROSDOCK_REPO_REMOTE_CA_FILE=/run/secrets/key.pem"), "only certificates"},
		{"CA missing", append(remote, "ROSDOCK_REPO_REMOTE_CA_FILE=/run/secrets/none"), "cannot read"},
		{"CA relative", append(remote, "ROSDOCK_REPO_REMOTE_CA_FILE=ca.pem"), "absolute"},
		{"token with space", []string{"ROSDOCK_REPO_REMOTE_URL=https://git.example.org/a.git", "ROSDOCK_REPO_REMOTE_TOKEN=a b"}, "printable ASCII"},
		{"user with colon", append(remote, "ROSDOCK_REPO_REMOTE_USER=a:b"), "no colon"},
		{"branch", []string{"ROSDOCK_REPO_BRANCH=a..b"}, "branch"},
		{"branch dash", []string{"ROSDOCK_REPO_BRANCH=-x"}, "branch"},
		{"branch hidden part", []string{"ROSDOCK_REPO_BRANCH=main/.hidden"}, "branch"},
		{"branch lock part", []string{"ROSDOCK_REPO_BRANCH=a.lock/x"}, "branch"},
		{"branch HEAD", []string{"ROSDOCK_REPO_BRANCH=HEAD"}, "branch"},
		{"commit language", []string{"ROSDOCK_REPO_COMMIT_LANGUAGE=german"}, "language"},
		{"poll interval", []string{"ROSDOCK_REPO_POLL_INTERVAL_MINUTES=1441"}, "0 to 1440"},
		{"agent port", []string{"ROSDOCK_HTTP_AGENT_PORT=8443"}, ""},
		{"agent port = UI port", []string{"ROSDOCK_HTTP_AGENT_PORT=8080"}, "must differ"},
		{"stale too short", []string{"ROSDOCK_AGENT_STALE_AFTER_SECONDS=60"}, "at least ROSDOCK_AGENT_POLL_TIMEOUT_SECONDS plus 15"},
		{"metrics buffer past the retention", []string{"ROSDOCK_CORE_METRICS_RETENTION_DAYS=2", "ROSDOCK_CORE_METRICS_BUFFER_HOURS=49"}, "at most ROSDOCK_CORE_METRICS_RETENTION_DAYS times 24 (48)"},
		{"dead not longer", []string{"ROSDOCK_AGENT_DEAD_AFTER_SECONDS=120"}, "must be longer"},
		{"server URL list", []string{"ROSDOCK_AGENT_SERVER_URLS=https://a.example.org, https://192.168.88.1"}, ""},
		{"server URL with path", []string{"ROSDOCK_AGENT_SERVER_URLS=https://a.example.org/x"}, "must not contain a path"},
		{"agent setting on the server", []string{"ROSDOCK_AGENT_INSECURE_TLS_ENABLED=true"}, "setting of rosdock-agent"},
	}
	for _, c := range server {
		env := append(serverEnv(), c.env...)
		_, err := Load(Server, env, files)
		check := func() {
			switch {
			case c.want == "" && err != nil:
				t.Errorf("server %s: refused: %v", c.name, err)
			case c.want != "" && err == nil:
				t.Errorf("server %s: accepted", c.name)
			case c.want != "" && !strings.Contains(err.Error(), c.want):
				t.Errorf("server %s: %q does not contain %q", c.name, err, c.want)
			}
		}
		check()
		if err != nil && strings.Contains(err.Error(), "glpat-") {
			t.Errorf("server %s: error contains the token", c.name)
		}
	}
	for _, h := range []string{"Rosdock.example.org", "server", "-a.example.org", "a_b", "a..b"} {
		env := append([]string{"ROSDOCK_CORE_HOST_NAME=" + h}, serverEnv()...)
		if _, err := Load(Server, env, files); err == nil {
			t.Errorf("host name %q accepted", h)
		}
	}

	agent := []struct {
		name    string
		env     []string
		want    string
		notices []string
	}{
		{"https", agentEnv(), "", nil},
		{"no address", nil, "ROSDOCK_AGENT_SERVER_URLS is required", nil},
		{"http", []string{"ROSDOCK_AGENT_SERVER_URLS=http://rosdock:8080"}, "needs https://", nil},
		{"http allowed", []string{"ROSDOCK_AGENT_SERVER_URLS=http://rosdock:8080", "ROSDOCK_AGENT_INSECURE_HTTP_ENABLED=true"}, "", []string{"config.agent_insecure_http"}},
		{"insecure TLS", agentEnv("ROSDOCK_AGENT_INSECURE_TLS_ENABLED=true"), "", []string{"config.agent_insecure_tls"}},
		{"twice", []string{"ROSDOCK_AGENT_SERVER_URLS=https://a.example.org,https://a.example.org"}, "listed twice", nil},
		{"empty entry", []string{"ROSDOCK_AGENT_SERVER_URLS=https://a.example.org,,https://b.example.org"}, "empty entry", nil},
		{"too many", []string{"ROSDOCK_AGENT_SERVER_URLS=" + strings.Repeat("https://a.example.org,", 16) + "https://b.example.org"}, "at most 16", nil},
		{"ftp", []string{"ROSDOCK_AGENT_SERVER_URLS=ftp://a.example.org"}, "scheme", nil},
		{"no host", []string{"ROSDOCK_AGENT_SERVER_URLS=https://"}, "needs a host", nil},
		{"CA", agentEnv("ROSDOCK_AGENT_SERVER_CA_FILE=/run/secrets/ca.pem"), "", nil},
		{"CA not PEM", agentEnv("ROSDOCK_AGENT_SERVER_CA_FILE=/run/secrets/text"), "PEM certificates", nil},
		{"invite", agentEnv("ROSDOCK_AGENT_INVITE_TOKEN_FILE=/run/secrets/invite"), "", nil},
		{"invite gone", agentEnv("ROSDOCK_AGENT_INVITE_TOKEN_FILE=/run/secrets/gone"), "", nil},
		{"invite invalid", agentEnv("ROSDOCK_AGENT_INVITE_TOKEN_FILE=/run/secrets/text"), "not an invite token", nil},
		{"invite direct", agentEnv("ROSDOCK_AGENT_INVITE_TOKEN=" + token), "", []string{"config.secret_direct"}},
		{"data dir", agentEnv("ROSDOCK_CORE_DATA_DIR=/var/lib/rosdock-agent"), "", nil},
		{"server setting on the agent", agentEnv("ROSDOCK_CORE_HOST_NAME=a.example.org"), "setting of rosdock-server", nil},
	}
	for _, c := range agent {
		cfg, err := Load(Agent, c.env, files)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("agent %s: refused: %v", c.name, err)
			continue
		case c.want != "" && err == nil:
			t.Errorf("agent %s: accepted", c.name)
			continue
		case c.want != "":
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("agent %s: %q does not contain %q", c.name, err, c.want)
			}
			continue
		}
		var codes []string
		for _, n := range cfg.Notices() {
			codes = append(codes, n.Code)
		}
		if !slices.Equal(codes, c.notices) {
			t.Errorf("agent %s: notices %v, want %v", c.name, codes, c.notices)
		}
	}
	cfg, err := Load(Agent, agentEnv("ROSDOCK_AGENT_INVITE_TOKEN_FILE=/run/secrets/gone"), files)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IsSet(AgentInviteToken) || !cfg.Mentioned(AgentInviteToken) {
		t.Fatal("a missing invite file must count as mentioned, not as set")
	}
	cfg, _ = Load(Agent, []string{"ROSDOCK_AGENT_SERVER_URLS=https://a.example.org, https://192.168.88.1:8443"}, nil)
	if got := cfg.URLs(AgentServerURLs); !slices.Equal(got, []string{"https://a.example.org", "https://192.168.88.1:8443"}) {
		t.Fatalf("URLs = %q", got)
	}
}

// Prompt 6.8: a text that is no age key stops the start, and the message does not quote it.
func TestAgeKeyValue(t *testing.T) {
	const good = "AGE-SECRET-KEY-PQ-1EXAMPLE"
	for raw, ok := range map[string]bool{
		good: true, "# created by me\n\n" + good + "\n": true, "canary-text": false, "# only a comment": false, good + "\ncanary-text": false,
	} {
		_, err := loadServer("ROSDOCK_SECRETS_AGE_KEY=" + raw)
		if (err == nil) != ok {
			t.Errorf("%q: %v", raw, err)
		}
		if err != nil && strings.Contains(err.Error(), "canary") {
			t.Errorf("the message quotes the value: %v", err)
		}
	}
}
