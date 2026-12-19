package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/app"
	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/passhash"
)

const pw = "correct horse battery staple"

func TestPasswordHashFromStdin(t *testing.T) {
	for _, in := range []string{pw, pw + "\n", pw + "\r\n"} {
		var out, errOut bytes.Buffer
		if code := passwordHash(strings.NewReader(in), &out, &errOut, nil); code != app.ExitOK {
			t.Fatalf("%q: code %d: %s", in, code, errOut.String())
		}
		h := strings.TrimSpace(out.String())
		if _, err := passhash.Parse(h); err != nil {
			t.Errorf("%q: output is no valid hash: %v", in, err)
		}
		if strings.Contains(out.String()+errOut.String(), pw) {
			t.Error("the password was printed")
		}
		// The configuration accepts the hash.
		if _, err := config.Load(config.Server, []string{"ROSDOCK_CORE_HOST_NAME=r.example.org", "ROSDOCK_HTTP_UI_URL=https://r.example.com", "ROSDOCK_AUTH_PASSWORD_HASH=" + h}, nil); err != nil {
			t.Fatalf("hash refused by the configuration: %v", err)
		}
	}
}

func TestPasswordHashRefused(t *testing.T) {
	cases := map[string]string{
		"short":   "fifteen chars!!",
		"empty":   "",
		"invalid": strings.Repeat("\xff", 20),
		"long":    strings.Repeat("x", 5000),
	}
	for name, in := range cases {
		var out, errOut bytes.Buffer
		if code := passwordHash(strings.NewReader(in), &out, &errOut, nil); code == app.ExitOK || out.Len() != 0 {
			t.Errorf("%s: code %d, output %q", name, code, out.String())
		}
	}
}

func TestPasswordHashFromTerminal(t *testing.T) {
	answers := func(a ...string) terminal {
		return func(string) (string, error) {
			if len(a) == 0 {
				return "", errors.New("no input")
			}
			s := a[0]
			a = a[1:]
			return s, nil
		}
	}
	var out, errOut bytes.Buffer
	if code := passwordHash(nil, &out, &errOut, answers(pw, pw)); code != app.ExitOK {
		t.Fatalf("code %d: %s", code, errOut.String())
	}
	out.Reset()
	if code := passwordHash(nil, &out, &errOut, answers(pw, pw+"x")); code == app.ExitOK || out.Len() != 0 {
		t.Error("different repetitions accepted")
	}
	if code := passwordHash(nil, &out, &errOut, answers(pw)); code == app.ExitOK {
		t.Error("missing repetition accepted")
	}
}

func TestTOTPSecret(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := totpSecret([]string{"ROSDOCK_HTTP_UI_URL=https://rosdock.example.com"}, &out, &errOut); code != app.ExitOK {
		t.Fatal(code)
	}
	secret := strings.TrimSpace(out.String())
	if strings.Count(out.String(), "\n") != 1 {
		t.Errorf("stdout must hold only the secret: %q", out.String())
	}
	b, err := config.DecodeTOTPSecret(secret)
	if err != nil || len(b) < config.MinTOTPSecretBytes {
		t.Errorf("secret %q: %v", secret, err)
	}
	if !strings.Contains(errOut.String(), "otpauth://totp/rosdock:rosdock.example.com?") || !strings.Contains(errOut.String(), secret) {
		t.Errorf("stderr = %q", errOut.String())
	}
	// The key to type into the app, in groups of four; no QR code when stderr is no terminal.
	if !strings.Contains(errOut.String(), "  "+groups(secret, 4)+"\n") || strings.Contains(errOut.String(), "\x1b[") {
		t.Errorf("stderr = %q", errOut.String())
	}
	// The secret is accepted by the configuration.
	if _, err := config.Load(config.Server, []string{"ROSDOCK_CORE_HOST_NAME=r.example.org", "ROSDOCK_HTTP_UI_URL=https://r.example.com",
		"ROSDOCK_AUTH_PASSWORD=" + pw, "ROSDOCK_AUTH_TOTP_SECRET=" + secret}, nil); err != nil {
		t.Errorf("secret refused: %v", err)
	}
}

func TestAgentCommandUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"invite"}, {"remove", "a"}, {"invite", "--site", "x"}, {"invite", "a", "extra"}, {"invite", "a", "--nope"}} {
		var out, errOut bytes.Buffer
		if code := agentCommand(args, nil, &out, &errOut); code != app.ExitUsage {
			t.Errorf("%v: code %d", args, code)
		}
	}
	// Without a running server: a clear error, no token.
	var out, errOut bytes.Buffer
	env := []string{"ROSDOCK_CORE_HOST_NAME=r.example.org", "ROSDOCK_HTTP_UI_URL=https://r.example.com", "ROSDOCK_AUTH_PASSWORD=correct horse battery staple",
		"ROSDOCK_CORE_DATA_DIR=" + t.TempDir()}
	if code := agentCommand([]string{"invite", "a.example.org"}, env, &out, &errOut); code != app.ExitFailed || out.Len() != 0 ||
		!strings.Contains(errOut.String(), "cannot reach the running server") {
		t.Fatalf("code %d, out %q, err %q", code, out.String(), errOut.String())
	}
}

// D-152, M-API-05: the private key goes to the standard output only, so that it can be piped,
// and the explanation to the other one.
func TestAgeKey(t *testing.T) {
	run := func(env []string, args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		return ageKey(args, env, &out, &errOut), out.String(), errOut.String()
	}
	code, out, explain := run(nil, "new")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != app.ExitOK || len(lines) != 2 || !strings.HasPrefix(lines[0], "AGE-SECRET-KEY-PQ-1") || !strings.HasPrefix(lines[1], "age1pq1") || strings.Contains(explain, lines[0]) {
		t.Fatalf("new: %d", code)
	}
	dir := t.TempDir()
	env := []string{"ROSDOCK_CORE_HOST_NAME=r.example.org", "ROSDOCK_HTTP_UI_URL=https://r.example.com", "ROSDOCK_AUTH_PASSWORD=" + pw, "ROSDOCK_CORE_DATA_DIR=" + dir}
	if code, out, explain := run(env, "show"); code != app.ExitFailed || out != "" || !strings.Contains(explain, "no age key yet") {
		t.Errorf("show without a key: %d %q %q", code, out, explain)
	}
	if code, out, explain := run(append(env, "ROSDOCK_SECRETS_AGE_KEY="+lines[0]), "show"); code != app.ExitOK || out != lines[0]+"\n" || strings.Contains(explain, lines[0]) {
		t.Errorf("show: %d %q", code, explain)
	}
	if code, _, explain := run([]string{"ROSDOCK_SECRETS_AGE_KEY=" + lines[0]}, "show"); code != app.ExitFailed || strings.Contains(explain, lines[0]) {
		t.Errorf("show with an invalid configuration: %d %q", code, explain)
	}
	for _, args := range [][]string{nil, {"x"}, {"show", "x"}} {
		if code, out, _ := run(env, args...); code != app.ExitUsage || out != "" {
			t.Errorf("%v: %d", args, code)
		}
	}
}
