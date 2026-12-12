package config

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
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
		{"proxy with totp", append(slices.Clone(proxy), "ROSDOCK_AUTH_TOTP_SECRET_FILE=/run/secrets/totp"), ""},
		{"proxy with password", append(slices.Clone(proxy), "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password"), ""},
		{"proxy with password and hash", append(slices.Clone(proxy), "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password", "ROSDOCK_AUTH_PASSWORD_HASH_FILE=/run/secrets/hash"), "are both set"},
	}
	for _, c := range cases {
		_, err := Load(Server, c.env, serverFiles)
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
	if _, err := Load(Agent, nil, nil); err != nil {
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
	// Mode proxy without password and TOTP: only a typed text protects dangerous actions (5.2).
	cfg, err := Load(Server, []string{"ROSDOCK_HTTP_UI_URL=https://r.example.com", "ROSDOCK_AUTH_MODE=proxy",
		"ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=172.18.0.5, fd00::5", "ROSDOCK_AUTH_PROXY_USER_HEADER=X-authentik-username"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := codes(cfg); !slices.Equal(got, []string{"config.proxy_confirm_text_only"}) {
		t.Errorf("notices = %v", got)
	}
	if !strings.Contains(cfg.Warnings()[0], "ROSDOCK_AUTH_TOTP_SECRET_FILE") {
		t.Errorf("warning = %q", cfg.Warnings()[0])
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

	// A secret set directly: notice with the name, never the value.
	cfg, err = Load(Server, []string{"ROSDOCK_HTTP_UI_URL=https://r.example.com", "ROSDOCK_AUTH_PASSWORD=" + testPassword}, nil)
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
		if _, err := loadServer("ROSDOCK_HTTP_UI_URL=" + u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	bad := []string{
		"http://rosdock.example.com", "http://192.168.1.10", "ftp://rosdock.example.com", "https://",
		"https://rosdock.example.com/rosdock", "https://user@rosdock.example.com", "https://rosdock.example.com?x=1",
		"https://rosdock.example.com#x", "rosdock.example.com", "https:rosdock.example.com", "https://rosdock.example.com/%2e%2e",
	}
	for _, u := range bad {
		if _, err := Load(Server, []string{"ROSDOCK_HTTP_UI_URL=" + u, "ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password"}, serverFiles); err == nil {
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
