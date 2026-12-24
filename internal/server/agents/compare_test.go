package agents

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/leaks"
)

// O-17: the lines of a comparison left out by the findings of gitleaks: a private key to its END
// line, on the side it was found; a file not checked whole shows nothing.
func TestHidden(t *testing.T) {
	host := "a\n-----BEGIN PRIVATE KEY-----\nMIIE\nabcd\n-----END PRIVATE KEY-----\nz\n"
	repo := "x\npassword: y\n"
	hh, hr, ok := hidden([]leaks.Leak{{Path: "host/k.pem", Line: 2, Rule: "private-key"}, {Path: "repo/k.pem", Line: 2, Rule: "rosdock-password"}}, host, repo)
	if !ok || !slices.Equal(slices.Sorted(maps.Keys(hh)), []int{2, 3, 4, 5}) || !slices.Equal(slices.Sorted(maps.Keys(hr)), []int{2, 3}) {
		t.Fatalf("host %v, repo %v, ok %v", hh, hr, ok)
	}
	// A key without its END line: everything after it.
	if hh, _, _ := hidden([]leaks.Leak{{Path: "host/k", Line: 2, Rule: "private-key"}}, "a\n-----BEGIN\nb\nc", ""); len(hh) != 3 {
		t.Fatalf("to the end: %v", hh)
	}
	// A finding over more lines, such as a password on the line after its key: every line of it.
	if hh, _, _ := hidden([]leaks.Leak{{Path: "host/c", Line: 2, End: 3, Rule: "rosdock-password-next-line"}}, "a\npassword:\n  v\nz\n", ""); !slices.Equal(slices.Sorted(maps.Keys(hh)), []int{2, 3}) {
		t.Fatalf("over two lines: %v", hh)
	}
	// Such a rule without its last line, as gitleaks may cut a large file: the next line too.
	if hh, _, _ := hidden([]leaks.Leak{{Path: "host/c", Line: 2, Rule: "rosdock-password-flag"}, {Path: "host/c", Line: 5, Rule: "github-pat"}, {Path: "host/c", Line: 7, Rule: "rosdock-url-password"}}, "", ""); !slices.Equal(slices.Sorted(maps.Keys(hh)), []int{2, 3, 5, 7}) {
		t.Fatalf("without the last line: %v", hh)
	}
	for _, l := range []leaks.Leak{{Path: "host/k", Line: 1, Rule: leaks.RuleUnchecked}, {Path: "repo/k", Line: 3, Rule: leaks.RuleMore}, {Path: "host/k", Line: 0, Rule: "x"}} {
		if _, _, ok := hidden([]leaks.Leak{l}, "a\n", "b\n"); ok {
			t.Errorf("%+v: shown", l)
		}
	}
}

// The values of the .env hide every line that holds them, also where gitleaks finds nothing;
// short values do not.
func TestSecretParts(t *testing.T) {
	parts := secretParts([]string{"q8Zr2mVxLw", "true", "line-one-x\n  line-two-y", "q8Zr2mVxLw"}, minSecret)
	if !slices.Equal(parts, []string{"line-one-x", "line-two-y", "q8Zr2mVxLw"}) {
		t.Fatalf("parts: %q", parts)
	}
	for text, want := range map[string]bool{"backup set q8Zr2mVxLw": true, "enabled: true": false, "  line-two-y": true, "": false} {
		if holdsAny(text, parts) != want {
			t.Errorf("%q: %v", text, !want)
		}
	}
}

// A file that the last deploy filled with values of the .env is never shown, also when the
// repository no longer fills it; the .env neither. Both are refused before the host is asked.
func TestCompareSecretFiles(t *testing.T) {
	e := deployRegistry(t)
	e.r.o.Adopt.Leaks = &leaks.Scanner{}
	ctx := context.Background()
	c1 := e.commit(t, map[string]string{
		nas + "/shop/compose.yaml": "services:\n  app:\n    image: nginx\n",
		nas + "/shop/conf/app.yml": "db:\n  password: ${DB_PW}\n",
		nas + "/shop/.env":         "DB_PW=pw-0123456789\n" + fakeEncrypted,
		nas + "/_rosdock.yml":      "moved_secrets:\n  shop/conf/app.yml: [DB_PW]\n",
	})
	refused := func(path, code string) {
		t.Helper()
		var ce *CompareError
		if _, err := e.r.CompareFile(ctx, nas, "shop", path, "admin"); !errors.As(err, &ce) || ce.Code != code {
			t.Fatalf("%s: %v, want %s", path, err, code)
		}
	}
	refused("conf/app.yml", CodeCompareSecret)
	refused(".env", CodeCompareSecret)
	refused("other.txt", CodeCompareNotInRepo)
	e.r.recordDeploy(ctx, &job{agent: nas, desc: protocol.Job{ID: "01000000-0000-7000-8000-000000000001", Stack: "shop"}, deploy: &deployJob{commit: c1}, actor: "x"}, nil)
	e.commit(t, map[string]string{nas + "/_rosdock.yml": "moved_secrets: {}\n"})
	refused("conf/app.yml", CodeCompareSecret)
	// The .env of the last deploy can no longer be decrypted: nothing is compared, as the host
	// may hold its values.
	e.commit(t, map[string]string{nas + "/shop/.env": "OTHER=plain-value-0\n"})
	plain := e.r.o.Deploy.Plain
	e.r.o.Deploy.Plain = func(context.Context, []byte) ([]byte, error) { return nil, errors.New("no key") }
	refused("compose.yaml", CodeCompareUnchecked)
	e.r.o.Deploy.Plain = plain
}

// What an env file may hold secret: values as written and as Compose reads them, lines it does
// not understand and the lines of a value over more lines.
func TestEnvSecrets(t *testing.T) {
	got := envSecrets([]byte("# comment\nA=plain-value-1 # note\nexport B='quoted-value-2' # don't\nC=\"esc\\\"aped-3\"\nD: colon-value-4\nE=\"first-line\nsecond-line-5\"\nXy+abc/9Qz==\nF=pa$$w0rd99\nG: abc=def-6\nH: \"q=uoted-7\"\n\n"))
	for _, want := range []string{"abc=def-6", "q=uoted-7", "plain-value-1", "quoted-value-2", `esc"aped-3`, "colon-value-4", "D: colon-value-4", "second-line-5", "first-line", "Xy+abc/9Qz==", "pa$w0rd99"} {
		if !slices.Contains(got, want) {
			t.Errorf("%q missing in %q", want, got)
		}
	}
	if slices.Contains(got, "# comment") {
		t.Errorf("comment in %q", got)
	}
}
