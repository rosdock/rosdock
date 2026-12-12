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
		// Rule 2: units for time and size.
		if slices.ContainsFunc(parts, func(p string) bool { return slices.Contains(needsUnit, p) }) &&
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
		// Rule 6: addresses end in _URL.
		if (v.Kind == URL) != (last == "URL") {
			t.Errorf("%s: URL variables, and only they, end in _URL", name)
		}
		if v.Kind == URL && len(v.Schemes) == 0 {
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
	cfg, err := Load(Server, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Int(HTTPPort); got != 8080 {
		t.Errorf("port = %d", got)
	}
	if got := cfg.String(LogLevel); got != "warn" {
		t.Errorf("level = %q", got)
	}
	if got := cfg.String(LogFormat); got != "text" {
		t.Errorf("format = %q", got)
	}
	agent, err := Load(Agent, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := agent.String(DockerHostURL); got != "unix:///var/run/docker.sock" {
		t.Errorf("docker = %q", got)
	}
}

func TestEnvironmentOverrides(t *testing.T) {
	cfg, err := Load(Server, []string{
		"PATH=/bin", "HTTPS_PROXY=http://proxy:3128", "ROSDOCKX=1",
		"ROSDOCK_HTTP_PORT=9000", "ROSDOCK_LOG_LEVEL=debug", "ROSDOCK_LOG_FORMAT=json",
		"ROSDOCK_HTTP_PORT=1", // the first one counts, like os.Getenv
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Int(HTTPPort) != 9000 || cfg.String(LogLevel) != "debug" || cfg.String(LogFormat) != "json" {
		t.Errorf("values not taken from the environment: %+v", cfg.Values())
	}
	for _, v := range cfg.Values() {
		if v.Source != FromEnv {
			t.Errorf("%s: source %v, want variable", v.Var.Name, v.Source)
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
		{"ROSDOCK_AUTH_PASSWORD=canary-4711", "ROSDOCK_AUTH_PASSWORD", "canary-4711"},
		// Variables of the other program.
		{"ROSDOCK_DOCKER_HOST_URL=unix:///x", "is a setting of rosdock-agent, not of rosdock-server", ""},
	}
	for _, c := range cases {
		_, err := Load(Server, []string{c.env}, nil)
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
	server := []string{
		"ROSDOCK_HTTP_PORT=0", "ROSDOCK_HTTP_PORT=65536", "ROSDOCK_HTTP_PORT=+80", "ROSDOCK_HTTP_PORT= 80",
		"ROSDOCK_HTTP_PORT=80 ", "ROSDOCK_HTTP_PORT=0x50", "ROSDOCK_HTTP_PORT=", "ROSDOCK_HTTP_PORT=99999999999999999999",
		"ROSDOCK_LOG_LEVEL=WARN", "ROSDOCK_LOG_LEVEL=verbose", "ROSDOCK_LOG_LEVEL=", "ROSDOCK_LOG_FORMAT=yaml",
	}
	for _, e := range server {
		if _, err := Load(Server, []string{e}, nil); err == nil {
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
	if _, err := Load(Agent, []string{"ROSDOCK_DOCKER_HOST_URL=unix:///run/user/1000/docker.sock"}, nil); err != nil {
		t.Errorf("valid socket refused: %v", err)
	}
}

func TestAllProblemsReported(t *testing.T) {
	_, err := Load(Server, []string{"ROSDOCK_HTTP_PORT=x", "ROSDOCK_LOG_LEVEL=x", "ROSDOCK_FOO=1"}, nil)
	var cerr *Error
	if !errors.As(err, &cerr) {
		t.Fatalf("error type %T", err)
	}
	if len(cerr.Problems) != 3 {
		t.Fatalf("problems = %q, want 3", cerr.Problems)
	}
}

// Secrets: the A1 registry has none yet, so these tests use their own.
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
	cfg, err := Load(Agent, nil, nil)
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
	cfg, err := Load(Server, []string{"ROSDOCK_LOG_LEVEL=info"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := cfg.Print(&out); err != nil {
		t.Fatal(err)
	}
	want := "ROSDOCK_HTTP_PORT=8080\t(default)\nROSDOCK_LOG_LEVEL=info\t(variable)\nROSDOCK_LOG_FORMAT=text\t(default)\n"
	if out.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", out.String(), want)
	}
}

func FuzzLoad(f *testing.F) {
	f.Add("ROSDOCK_HTTP_PORT", "8080")
	f.Add("ROSDOCK_DOCKER_HOST_URL", "unix:///var/run/docker.sock")
	f.Add("ROSDOCK_LOG_LEVEL", "debug")
	f.Fuzz(func(t *testing.T, name, value string) {
		for _, p := range []Program{Server, Agent} {
			cfg, err := Load(p, []string{name + "=" + value}, testFiles(nil))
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
