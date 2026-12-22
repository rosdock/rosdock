package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The naming scheme of prompt 4.4.
var (
	namePattern = regexp.MustCompile(`^ROSDOCK_[A-Z]+(_[A-Z0-9]+)+$`)
	units       = []string{"SECONDS", "MINUTES", "HOURS", "DAYS", "BYTES"}
	needsUnit   = []string{"INTERVAL", "TIMEOUT", "DELAY", "AGE", "SIZE", "DURATION", "PERIOD", "TTL"}
	// Selection variables end in _MODE (rule 5). These names are given verbatim in prompt 6.16
	// and keep them (architecture D-38).
	modeExceptions = []string{LogLevel, LogFormat}
)

// serverEnv is the smallest valid server environment, plus extra.
func serverEnv(extra ...string) []string {
	return append([]string{
		"ROSDOCK_HTTP_UI_URL=https://rosdock.example.com",
		"ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/password",
		"ROSDOCK_CORE_HOST_NAME=rosdock.example.org",
	}, extra...)
}

// agentEnv is the smallest valid agent environment, plus extra.
func agentEnv(extra ...string) []string {
	return append([]string{"ROSDOCK_AGENT_SERVER_URLS=https://rosdock.example.com"}, extra...)
}

const testPassword = "correct horse battery staple"

var serverFiles = testFiles(map[string]string{
	"/run/secrets/password": testPassword + "\n",
	"/run/secrets/short":    "too short\n",
	"/run/secrets/hash":     "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy\n",
	"/run/secrets/totp":     "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP\n",
})

func loadServer(extra ...string) (*Config, error) {
	return Load(Server, serverEnv(extra...), serverFiles)
}

func TestAreasMatchPrompt(t *testing.T) {
	want := []string{"CORE", "HTTP", "AUTH", "AGENT", "DOCKER", "REPO", "SECRETS", "QUEUE", "AUDIT",
		"LOG", "UPDATE", "REGISTRY", "NET", "VIEW", "UI", "PROMETHEUS"}
	if !slices.Equal(Areas, want) {
		t.Fatalf("Areas = %v; a new area needs a reason in docs/configuration.md and a change here", Areas)
	}
}

func TestNamingScheme(t *testing.T) {
	seen := map[string]bool{}
	for _, v := range vars {
		name := v.Name
		parts := strings.Split(name, "_")
		last := parts[len(parts)-1]
		if seen[name] {
			t.Errorf("%s: registered twice", name)
		}
		seen[name] = true
		if !namePattern.MatchString(name) {
			t.Errorf("%s: does not match %s", name, namePattern)
			continue
		}
		if parts[1] != v.Area || !slices.Contains(Areas, v.Area) {
			t.Errorf("%s: area %q is not the second part of the name or not in the fixed list", name, v.Area)
		}
		// Rule 2: units for time and size. In AGE_KEY, age is the program, not a time.
		if name != SecretsAgeKey && slices.ContainsFunc(parts, func(p string) bool { return slices.Contains(needsUnit, p) }) &&
			!slices.Contains(units, last) {
			t.Errorf("%s: time or size without a unit (%v)", name, units)
		}
		if slices.Contains(units, last) && v.Kind != Int {
			t.Errorf("%s: a value with a unit must be a whole number", name)
		}
		// Rule 3: yes/no ends in _ENABLED, always positive.
		if (v.Kind == Bool) != (last == "ENABLED") {
			t.Errorf("%s: Bool variables, and only they, end in _ENABLED", name)
		}
		if slices.ContainsFunc(parts, func(p string) bool { return p == "NO" || p == "DISABLE" || p == "DISABLED" || p == "NOT" }) {
			t.Errorf("%s: negative name", name)
		}
		// Rule 5: selection values are lowercase and the name ends in _MODE.
		if v.Kind == Enum {
			if last != "MODE" && !slices.Contains(modeExceptions, name) {
				t.Errorf("%s: selection variables end in _MODE", name)
			}
			if len(v.Values) == 0 {
				t.Errorf("%s: Enum without values", name)
			}
			for _, val := range v.Values {
				if val != strings.ToLower(val) || val == "" {
					t.Errorf("%s: value %q is not lowercase", name, val)
				}
			}
		} else if last == "MODE" {
			t.Errorf("%s: _MODE variables must be Enum", name)
		}
		// Rule 6: addresses end in _URL, ranges in _CIDRS (a list, rule 4), directories in _DIR.
		if (v.Kind == URL) != (last == "URL") {
			t.Errorf("%s: URL variables, and only they, end in _URL", name)
		}
		if (v.Kind == CIDRList) != (last == "CIDRS") {
			t.Errorf("%s: lists of ranges, and only they, end in _CIDRS", name)
		}
		if (v.Kind == Dir) != (last == "DIR") {
			t.Errorf("%s: directories, and only they, end in _DIR", name)
		}
		if (v.Kind == URLList) != (last == "URLS") {
			t.Errorf("%s: lists of addresses, and only they, end in _URLS", name)
		}
		if (v.Kind == File) != (last == "FILE" && !v.Secret) {
			t.Errorf("%s: files, and only they, end in _FILE", name)
		}
		if (v.Kind == URL || v.Kind == URLList) && len(v.Schemes) == 0 {
			t.Errorf("%s: URL without allowed schemes", name)
		}
		// Rule 7: every secret has a _FILE variant, which is not registered on its own.
		if v.Secret && (last == "FILE" || seen[name+FileSuffix]) {
			t.Errorf("%s: secret names must not end in _FILE, the variant is derived", name)
		}
		if strings.HasSuffix(name, FileSuffix) {
			base := strings.TrimSuffix(name, FileSuffix)
			if i := slices.IndexFunc(vars, func(o Var) bool { return o.Name == base }); i >= 0 && vars[i].Secret {
				t.Errorf("%s: collides with the _FILE variant of secret %s", name, base)
			}
		}
		if v.Programs == 0 {
			t.Errorf("%s: belongs to no program", name)
		}
		if v.Kind == Int && v.Min > v.Max {
			t.Errorf("%s: Min > Max", name)
		}
		if strings.TrimSpace(v.DescEN) == "" || strings.TrimSpace(v.DescDE) == "" {
			t.Errorf("%s: description en/de missing", name)
		}
		if v.Default != "" {
			if err := check(v, v.Default); err != nil {
				t.Errorf("%s: default %q is invalid: %v", name, v.Default, err)
			}
		}
		if v.Required && v.Default != "" {
			t.Errorf("%s: required and with default", name)
		}
		// Int has no "not set" value: Config.Int relies on a default or on Required.
		if v.Kind == Int && !v.Required && v.Default == "" {
			t.Errorf("%s: a whole number needs a default or must be required", name)
		}
	}
}

func TestDefaults(t *testing.T) {
	cfg, err := loadServer()
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Int(HTTPPort); got != 8080 {
		t.Errorf("port = %d", got)
	}
	if cfg.String(CoreDataDir) != "/data" || cfg.String(AuthMode) != ModePassword ||
		cfg.Int(AuthSessionIdleHours) != 12 || cfg.Int(AuditRetentionDays) != 7 || cfg.String(UIDefaultLanguage) != "en" {
		t.Errorf("defaults: %+v", cfg.Values())
	}
	if cfg.IsSet(AuthTOTPSecret) || cfg.IsSet(HTTPTrustedProxyCIDRs) || cfg.Prefixes(HTTPTrustedProxyCIDRs) != nil {
		t.Error("unset variables reported as set")
	}
	if got := cfg.String(LogLevel); got != "warn" {
		t.Errorf("level = %q", got)
	}
	if got := cfg.String(LogFormat); got != "text" {
		t.Errorf("format = %q", got)
	}
	agent, err := Load(Agent, agentEnv(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := agent.String(DockerHostURL); got != "unix:///var/run/docker.sock" {
		t.Errorf("docker = %q", got)
	}
}

func TestEnvironmentOverrides(t *testing.T) {
	cfg, err := loadServer(
		"PATH=/bin", "HTTPS_PROXY=http://proxy:3128", "ROSDOCKX=1",
		"ROSDOCK_HTTP_PORT=9000", "ROSDOCK_LOG_LEVEL=debug", "ROSDOCK_LOG_FORMAT=json",
		"ROSDOCK_HTTP_PORT=1", // the first one counts, like os.Getenv
	)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Int(HTTPPort) != 9000 || cfg.String(LogLevel) != "debug" || cfg.String(LogFormat) != "json" {
		t.Errorf("values not taken from the environment: %+v", cfg.Values())
	}
	for _, v := range cfg.Values() {
		want := FromEnv
		switch v.Var.Name {
		case HTTPPort, LogLevel, LogFormat, HTTPUIURL:
		case AuthPassword:
			want = FromFile
		default:
			continue
		}
		if v.Source != want {
			t.Errorf("%s: source %v, want %v", v.Var.Name, v.Source, want)
		}
	}
}

func TestUnknownVariables(t *testing.T) {
	cases := []struct {
		env, want, notWant string
	}{
		{"ROSDOCK_HTTP_PROT=1", "did you mean ROSDOCK_HTTP_PORT?", ""},
		{"ROSDOCK_LOGLEVEL=debug", "did you mean ROSDOCK_LOG_LEVEL?", ""},
		{"ROSDOCK_PORT=8080", "did you mean ROSDOCK_HTTP_PORT?", ""},
		{"ROSDOCK_CORE_MODE=server", "ROSDOCK_CORE_MODE is not a rosdock variable", ""},
		{"ROSDOCK_SOMETHING_COMPLETELY_DIFFERENT=1", "is not a rosdock variable. Remove it", "did you mean"},
		// The value of an unknown variable may be a secret: it never appears.
		{"ROSDOCK_AUTH_PASSWORT=canary-4711-canary-4711", "did you mean ROSDOCK_AUTH_PASSWORD?", "canary-4711"},
		{"ROSDOCK_AUTH_PASSWORD_FIEL=/run/secrets/x", "did you mean ROSDOCK_AUTH_PASSWORD_FILE?", ""},
		// Variables of the other program.
		{"ROSDOCK_AGENT_INSECURE_TLS_ENABLED=true", "is a setting of rosdock-agent, not of rosdock-server", ""},
	}
	for _, c := range cases {
		_, err := loadServer(c.env)
		if err == nil {
			t.Errorf("%s: no error", c.env)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q does not contain %q", c.env, err, c.want)
		}
		if c.notWant != "" && strings.Contains(err.Error(), c.notWant) {
			t.Errorf("%s: error %q contains %q", c.env, err, c.notWant)
		}
	}
	_, err := Load(Agent, []string{"ROSDOCK_HTTP_PORT=8080"}, nil)
	if err == nil || !strings.Contains(err.Error(), "is a setting of rosdock-server, not of rosdock-agent") {
		t.Errorf("agent with server variable: %v", err)
	}
}

func TestInvalidValues(t *testing.T) {
	if _, err := loadServer(); err != nil {
		t.Fatalf("base environment refused: %v", err)
	}
	server := []string{
		"ROSDOCK_HTTP_PORT=0", "ROSDOCK_HTTP_PORT=65536", "ROSDOCK_HTTP_PORT=+80", "ROSDOCK_HTTP_PORT= 80",
		"ROSDOCK_HTTP_PORT=80 ", "ROSDOCK_HTTP_PORT=0x50", "ROSDOCK_HTTP_PORT=", "ROSDOCK_HTTP_PORT=99999999999999999999",
		"ROSDOCK_LOG_LEVEL=WARN", "ROSDOCK_LOG_LEVEL=verbose", "ROSDOCK_LOG_LEVEL=", "ROSDOCK_LOG_FORMAT=yaml",
		"ROSDOCK_CORE_DATA_DIR=data", "ROSDOCK_CORE_DATA_DIR=/", "ROSDOCK_CORE_DATA_DIR=/data/", "ROSDOCK_CORE_DATA_DIR=/a/../data",
		"ROSDOCK_AUTH_MODE=oidc", "ROSDOCK_AUTH_MODE=Password",
		"ROSDOCK_AUTH_SESSION_IDLE_HOURS=0", "ROSDOCK_AUTH_SESSION_IDLE_HOURS=721",
		"ROSDOCK_AUDIT_RETENTION_DAYS=-1", "ROSDOCK_AUDIT_RETENTION_DAYS=36501",
		"ROSDOCK_CORE_METRICS_INTERVAL_SECONDS=9", "ROSDOCK_CORE_METRICS_INTERVAL_SECONDS=3601",
		"ROSDOCK_CORE_METRICS_BUFFER_HOURS=0", "ROSDOCK_CORE_METRICS_BUFFER_HOURS=169",
		"ROSDOCK_UI_DEFAULT_LANGUAGE=german", "ROSDOCK_UI_DEFAULT_LANGUAGE=DE", "ROSDOCK_UI_DEFAULT_LANGUAGE=../en",
		"ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=10.0.0.1/8", "ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=10.0.0.0/33",
		"ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=proxy", "ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=10.0.0.1,,10.0.0.2",
		"ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=fe80::1%eth0", "ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=::ffff:10.0.0.1",
	}
	for _, e := range server {
		if _, err := loadServer(e); err == nil {
			t.Errorf("%s: accepted", e)
		}
	}
	agent := []string{
		"ROSDOCK_DOCKER_HOST_URL=tcp://10.0.0.1:2375", "ROSDOCK_DOCKER_HOST_URL=http://localhost:2375",
		"ROSDOCK_DOCKER_HOST_URL=unix://relative.sock", "ROSDOCK_DOCKER_HOST_URL=unix:///a/../b.sock",
		"ROSDOCK_DOCKER_HOST_URL=unix:///x.sock?y=1", "ROSDOCK_DOCKER_HOST_URL=unix://user@/x.sock",
		"ROSDOCK_DOCKER_HOST_URL=unix:relative", "ROSDOCK_DOCKER_HOST_URL=/var/run/docker.sock",
		"ROSDOCK_DOCKER_HOST_URL=unix:///x.sock#f", "ROSDOCK_DOCKER_HOST_URL=",
	}
	for _, e := range agent {
		if _, err := Load(Agent, []string{e}, nil); err == nil {
			t.Errorf("%s: accepted", e)
		}
	}
	if _, err := Load(Agent, agentEnv("ROSDOCK_DOCKER_HOST_URL=unix:///run/user/1000/docker.sock"), nil); err != nil {
		t.Errorf("valid socket refused: %v", err)
	}
	// The server reads its own host through a socket as well.
	if cfg, err := loadServer("ROSDOCK_DOCKER_HOST_URL=unix:///run/docker.sock"); err != nil || cfg.String(DockerHostURL) != "unix:///run/docker.sock" {
		t.Errorf("socket of the server: %v", err)
	}
	if _, err := loadServer("ROSDOCK_DOCKER_HOST_URL=tcp://10.0.0.1:2375"); err == nil {
		t.Error("the server accepts Docker over the network")
	}
}

// M-FS-05: the keys of rosdock never lie where files are taken over from.
func TestStacksDirApartFromData(t *testing.T) {
	for _, c := range []struct {
		data, stacks string
		ok           bool
	}{
		{"/data", "/opt/docker", true}, {"/opt/docker-data", "/opt/docker", true}, {"/opt/docker/rosdock/data", "/opt/docker", false},
		{"/opt/docker", "/opt/docker", false}, {"/opt", "/opt/docker", false}, {"/data", "/", false}, {"/opt/docker/", "/opt/docker", false},
	} {
		env := []string{"ROSDOCK_CORE_DATA_DIR=" + c.data, "ROSDOCK_DOCKER_STACKS_DIR=" + c.stacks}
		if _, err := loadServer(env...); (err == nil) != c.ok {
			t.Errorf("server, %s and %s: %v", c.data, c.stacks, err)
		}
		if _, err := Load(Agent, agentEnv(env...), nil); (err == nil) != c.ok {
			t.Errorf("agent, %s and %s: %v", c.data, c.stacks, err)
		}
	}
}

func TestAllProblemsReported(t *testing.T) {
	_, err := Load(Server, []string{"ROSDOCK_HTTP_PORT=x", "ROSDOCK_LOG_LEVEL=x", "ROSDOCK_FOO=1"}, nil)
	var cerr *Error
	if !errors.As(err, &cerr) {
		t.Fatalf("error type %T", err)
	}
	// The three above, the missing host name, the missing UI address and the missing password.
	if len(cerr.Problems) != 6 {
		t.Fatalf("problems = %q, want 6", cerr.Problems)
	}
}

// Secrets in general: these tests use their own registry, so they do not depend on the
// rules of the real secrets.
var testSecret = Var{
	Name: "ROSDOCK_AUTH_TEST_SECRET", Area: "AUTH", Kind: String, Secret: true, Programs: Server | Agent,
	DescEN: "test", DescDE: "Test",
}

func testFiles(files map[string]string) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		if c, ok := files[name]; ok {
			return []byte(c), nil
		}
		return nil, os.ErrNotExist
	}
}

func TestSecretDirect(t *testing.T) {
	cfg, err := load([]Var{testSecret}, Server, []string{"ROSDOCK_AUTH_TEST_SECRET=s3cret-value"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Warnings()) != 1 || !strings.Contains(cfg.Warnings()[0], "ROSDOCK_AUTH_TEST_SECRET_FILE") {
		t.Errorf("warnings = %q", cfg.Warnings())
	}
	if strings.Contains(strings.Join(cfg.Warnings(), ""), "s3cret-value") {
		t.Error("warning contains the secret")
	}
}

func TestSecretFile(t *testing.T) {
	files := testFiles(map[string]string{"/run/secrets/a": "s3cret-value\n\n", "/run/secrets/empty": "\n", "/run/secrets/crlf": "abc\r\n"})
	cfg, err := load([]Var{testSecret}, Server, []string{"ROSDOCK_AUTH_TEST_SECRET_FILE=/run/secrets/a"}, files)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.String(testSecret.Name); got != "s3cret-value\n" {
		t.Errorf("value = %q: exactly one trailing line break is removed", got)
	}
	if len(cfg.Warnings()) != 0 {
		t.Errorf("warnings = %q", cfg.Warnings())
	}
	if !slices.Contains(cfg.Secrets(), "s3cret-value\n") {
		t.Error("Secrets() misses the value")
	}
	var out bytes.Buffer
	if err := cfg.Print(&out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "s3cret") || !strings.Contains(out.String(), "ROSDOCK_AUTH_TEST_SECRET=***\t(file /run/secrets/a)") {
		t.Errorf("config output = %q", out.String())
	}

	cfg, err = load([]Var{testSecret}, Server, []string{"ROSDOCK_AUTH_TEST_SECRET_FILE=/run/secrets/crlf"}, files)
	if err != nil || cfg.String(testSecret.Name) != "abc" {
		t.Errorf("CRLF: %v", err)
	}

	bad := []string{
		"ROSDOCK_AUTH_TEST_SECRET_FILE=relative/path",
		"ROSDOCK_AUTH_TEST_SECRET_FILE=/run/secrets/missing",
		"ROSDOCK_AUTH_TEST_SECRET_FILE=/run/secrets/empty",
		"ROSDOCK_AUTH_TEST_SECRET_FILE=",
	}
	for _, e := range bad {
		if _, err := load([]Var{testSecret}, Server, []string{e}, files); err == nil {
			t.Errorf("%s: accepted", e)
		}
	}
}

func TestSecretBothSet(t *testing.T) {
	_, err := load([]Var{testSecret}, Server, []string{
		"ROSDOCK_AUTH_TEST_SECRET=canary-1", "ROSDOCK_AUTH_TEST_SECRET_FILE=/run/secrets/a",
	}, testFiles(map[string]string{"/run/secrets/a": "canary-2"}))
	if err == nil || !strings.Contains(err.Error(), "are both set") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "canary") {
		t.Error("error contains a secret")
	}
}

func TestSecretInvalidValueNotShown(t *testing.T) {
	v := testSecret
	v.Kind = Enum
	v.Values = []string{"a"}
	_, err := load([]Var{v}, Server, []string{"ROSDOCK_AUTH_TEST_SECRET=canary-3"}, nil)
	if err == nil || strings.Contains(err.Error(), "canary-3") {
		t.Errorf("err = %v", err)
	}
}

func TestRequired(t *testing.T) {
	v := testSecret
	v.Required = true
	if _, err := load([]Var{v}, Server, nil, nil); err == nil || !strings.Contains(err.Error(), "is required") {
		t.Errorf("err = %v", err)
	}
}

func TestReadLimited(t *testing.T) {
	dir := t.TempDir()
	small := filepath.Join(dir, "small")
	big := filepath.Join(dir, "big")
	if err := os.WriteFile(small, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, bytes.Repeat([]byte("x"), MaxFileBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := readLimited(small); err != nil || string(b) != "x" {
		t.Errorf("small: %q %v", b, err)
	}
	if _, err := readLimited(big); err == nil {
		t.Error("big file accepted")
	}
	if _, err := readLimited(dir); err == nil {
		t.Error("directory accepted")
	}
	// A FIFO must be refused without blocking.
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := readLimited(fifo); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("FIFO accepted")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading a FIFO blocked")
	}
}

func TestGetterMisuse(t *testing.T) {
	cfg, err := Load(Agent, agentEnv(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recover() == nil {
			t.Error("no panic for a server variable in the agent")
		}
	}()
	cfg.Int(HTTPPort)
}

func TestPrint(t *testing.T) {
	cfg, err := loadServer("ROSDOCK_LOG_LEVEL=info")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := cfg.Print(&out); err != nil {
		t.Fatal(err)
	}
	want := `ROSDOCK_CORE_DATA_DIR=/data	(default)
ROSDOCK_CORE_HOST_NAME=rosdock.example.org	(variable)
ROSDOCK_CORE_COLLECT_INTERVAL_SECONDS=30	(default)
ROSDOCK_CORE_DISK_USAGE_INTERVAL_SECONDS=3600	(default)
ROSDOCK_CORE_METRICS_RETENTION_DAYS=7	(default)
ROSDOCK_CORE_METRICS_INTERVAL_SECONDS=60	(default)
ROSDOCK_CORE_METRICS_BUFFER_HOURS=24	(default)
ROSDOCK_HTTP_PORT=8080	(default)
ROSDOCK_HTTP_AGENT_PORT=0	(default)
ROSDOCK_HTTP_UI_URL=https://rosdock.example.com	(variable)
ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS=	(not set)
ROSDOCK_AUTH_MODE=password	(default)
ROSDOCK_AUTH_PASSWORD=***	(file /run/secrets/password)
ROSDOCK_AUTH_PASSWORD_HASH=	(not set)
ROSDOCK_AUTH_TOTP_SECRET=	(not set)
ROSDOCK_AUTH_PROXY_USER_HEADER=	(not set)
ROSDOCK_AUTH_PROXY_LOGOUT_URL=	(not set)
ROSDOCK_AUTH_SESSION_IDLE_HOURS=12	(default)
ROSDOCK_AGENT_SERVER_URLS=	(not set)
ROSDOCK_AGENT_POLL_TIMEOUT_SECONDS=55	(default)
ROSDOCK_AGENT_STALE_AFTER_SECONDS=120	(default)
ROSDOCK_AGENT_DEAD_AFTER_SECONDS=300	(default)
ROSDOCK_DOCKER_HOST_URL=unix:///var/run/docker.sock	(default)
ROSDOCK_DOCKER_STACKS_DIR=/opt/docker	(default)
ROSDOCK_REPO_REMOTE_URL=	(not set)
ROSDOCK_REPO_REMOTE_TOKEN=	(not set)
ROSDOCK_REPO_REMOTE_USER=rosdock	(default)
ROSDOCK_REPO_REMOTE_CA_FILE=	(not set)
ROSDOCK_REPO_BRANCH=main	(default)
ROSDOCK_REPO_POLL_INTERVAL_MINUTES=15	(default)
ROSDOCK_REPO_COMMIT_LANGUAGE=en	(default)
ROSDOCK_SECRETS_REPO_MODE=encrypted	(default)
ROSDOCK_SECRETS_AGE_KEY=	(not set)
ROSDOCK_AUDIT_RETENTION_DAYS=7	(default)
ROSDOCK_LOG_LEVEL=info	(variable)
ROSDOCK_LOG_FORMAT=text	(default)
ROSDOCK_NET_DNS_CHECK_CA_FILE=	(not set)
ROSDOCK_UI_DEFAULT_LANGUAGE=en	(default)
ROSDOCK_UI_DEFAULT_TIMEZONE_MODE=browser	(default)
`
	if out.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", out.String(), want)
	}
	if strings.Contains(out.String(), testPassword) {
		t.Error("config output contains the password")
	}
}

func FuzzLoad(f *testing.F) {
	f.Add("ROSDOCK_HTTP_PORT", "8080")
	f.Add("ROSDOCK_DOCKER_HOST_URL", "unix:///var/run/docker.sock")
	f.Add("ROSDOCK_LOG_LEVEL", "debug")
	f.Add("ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS", "10.0.0.0/8, ::1")
	f.Add("ROSDOCK_HTTP_UI_URL", "https://rosdock.example.com:8443")
	f.Add("ROSDOCK_AUTH_TOTP_SECRET", "JBSW Y3DP EHPK 3PXP JBSW Y3DP EHPK 3PXP")
	f.Fuzz(func(t *testing.T, name, value string) {
		envs := map[Program][]string{
			Server: append([]string{name + "=" + value}, serverEnv()...),
			Agent:  {name + "=" + value},
		}
		for p, env := range envs {
			cfg, err := Load(p, env, serverFiles)
			if err != nil {
				continue
			}
			// Whatever is accepted is valid for its variable.
			for _, v := range cfg.Values() {
				if v.Source != Unset {
					if cerr := check(v.Var, v.Raw); cerr != nil {
						t.Fatalf("%s=%q accepted but invalid: %v", v.Var.Name, v.Raw, cerr)
					}
				}
			}
		}
	})
}
