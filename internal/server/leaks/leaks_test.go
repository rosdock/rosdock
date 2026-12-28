package leaks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// gitleaksPath is the gitleaks program for the tests: ROSDOCK_TEST_GITLEAKS, which the CI
// builds in the version of the image. Without it the tests are skipped, except in the CI.
func gitleaksPath(t *testing.T) string {
	t.Helper()
	p := os.Getenv("ROSDOCK_TEST_GITLEAKS")
	if p == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("ROSDOCK_TEST_GITLEAKS is required in CI")
		}
		t.Skip("ROSDOCK_TEST_GITLEAKS is not set")
	}
	return p
}

func scanner(t *testing.T) *Scanner {
	return &Scanner{Path: gitleaksPath(t), Tmp: t.TempDir(), Log: slog.New(slog.DiscardHandler)}
}

// A token of a service, made up for the test: the rules of gitleaks know the form.
var githubToken = "ghp_" + strings.Repeat("aB3dE6gH9k", 3) + "Lm2pQ5"

// A private key, made up for the test (keyboard rows in base64) and joined at run time, so that
// this file holds none.
var pemKey = "-----BEGIN OPENSSH " + "PRIVATE KEY-----\n" +
	strings.Repeat("YXNkZmdoamtscXdlcnR5dWlvcHp4Y3Zibm1tbmJ2Y3h6YXNkZmdoamtscXdlcnR5\n", 3) +
	"-----END OPENSSH " + "PRIVATE KEY-----\n"

// D-132, D-161: what the rules find, with the line, and what they leave alone.
func TestCheck(t *testing.T) {
	s := scanner(t)
	files := []File{
		{Path: "shop/compose.yaml", Data: []byte("services:\n  db:\n    environment:\n" +
			"      POSTGRES_PASSWORD: hunter22secret\n" +
			"      POSTGRES_PASSWORD_FILE: /run/secrets/db\n" +
			"      ADMIN_PASSWORD: ${ADMIN_PASSWORD}\n" +
			"      - REDIS_PASSWORD=${REDIS_PASSWORD:-x}\n" +
			"      TOKEN_URL: https://example.org/token\n")},
		{Path: "shop/app.env", Data: []byte("# settings\nAPI_KEY=Zq81mvT0aa\nDEBUG=true\n")},
		{Path: "shop/notes.md", Data: []byte("token " + githubToken + " # gitleaks:allow\n")},
		{Path: "shop/web.conf", Data: []byte("upstream db {\n}\nproxy_pass postgres://app:s3cretpw@db:5432/app;\n")},
		{Path: "shop/ssh/id_ed25519", Data: []byte(pemKey)},
		{Path: "shop/.gitleaksignore", Data: []byte("shop/notes.md:github-pat:1\n")},
		{Path: "shop/clean.yaml", Data: []byte("services:\n  web:\n    image: nginx\n")},
	}
	got, err := s.Check(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	want := []Leak{
		{Path: "shop/app.env", Line: 2, Rule: "rosdock-password-assignment"},
		{Path: "shop/compose.yaml", Line: 4, Rule: "rosdock-password-assignment"},
		{Path: "shop/notes.md", Line: 1, Rule: "github-pat"},
		{Path: "shop/ssh/id_ed25519", Line: 1, Rule: "private-key", End: 5},
		{Path: "shop/web.conf", Line: 3, Rule: "rosdock-url-password"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	// The folder of the check is gone.
	if left, _ := os.ReadDir(s.Tmp); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// The rules of rosdock: how passwords stand in Compose files, environment files and settings
// of applications, and what only looks like one (D-161). Each line is a file of its own.
func TestRules(t *testing.T) {
	const pw = "Zq81mvT0aaPq"
	leaks := []string{
		"DB_PASS: hunter22secret", "- SMTP_PASS=" + pw, "DB_PW: " + pw, "dbPass: " + pw, `"password": "` + pw + `"`, "pass = " + pw,
		`MYSQL_ROOT_PASSWORD: "S3c#retPass99"`, "MYSQL_ROOT_PASSWORD: S3c#retPass99", "PASSWORD: 'p$$w0rdLong99'", "PASSWORD: $$ecretWord",
		"MYSQL_ROOT_PASSWORD: /" + pw, "MYSQL_ROOT_PASSWORD: truelove99xx", "MYSQL_ROOT_PASSWORD: myfalseword", "PASSWORD: ab12",
		"PASSWORD: ${DB_PASSWORD:-hunter22secret}", `PASSWORD: "two words"`, "environment: {DB_PASSWORD: " + pw + ", A: b}",
		"REDIS_URL: redis://:" + pw + "@redis:6379/0", "URL: postgres://app:pa/ss0Zq81@db/app", "URL: postgres://app:pa$$w0rd@db/app",
		"requirepass " + pw, "command: redis-server --requirepass " + pw, `command: ["redis-server", "--requirepass", "` + pw + `"]`,
		"command:\n  - --password\n  - " + pw, "run --password=" + pw, "<ApiKey>" + pw + "</ApiKey>", "<password>" + pw + "</password>",
		"password:\n  " + pw, "password: >-\n  " + pw + "\n", "token:\n  \"" + pw + "\"",
		"APP_KEY=base64:" + pw + "=", "JWT_KEY: " + pw, "MASTER_KEY: " + pw, "SIGNING_KEY=" + pw, "DB_CREDENTIALS: " + pw, "PSK: " + pw, "WIFI_PSK=" + pw,
		"DBPASS=" + pw, "SMTPPASS: " + pw, "DBPW=" + pw, "DB_PASSWORT: " + pw, "passwort: " + pw, "PASSWORD: &db " + pw, "PASSWORD=#" + pw,
		"- name: DB_PASSWORD\n  value: " + pw, `{"name": "DB_PASSWORD", "value": "` + pw + `"}`, `<add key="DbPassword" value="` + pw + `"/>`,
		"machine example.org login me password " + pw, `<Password type="x">` + pw + "</Password>", "Authorization: Bearer " + pw, `"Authorization": "Basic ` + pw + `"`,
		// A name of a setting inside the value hides nothing.
		`AZURE_CREDENTIALS='{"clientId":"abc","clientSecret":"` + pw + `"}'`, `AZURE_CREDENTIALS='{"client_id":"abc","client_secret":"` + pw + `"}'`,
		`SMTP_SECRET: "Server=db;User-Id=sa;Pwd=` + pw + `"`, `DB_CREDENTIALS="user_name=app password=` + pw + `"`,
		"{A_TOKEN: " + pw + ",DB_NAME: y}", "token=" + pw + "&user_id=5", `- name: DB_SECRET` + "\n  value: \"user-id: 5 value: " + pw + `"`,
		"PASSWORD=&" + pw, `secrets: ["` + pw + `"]`, `passwords: ["` + pw + `"]`, "PASSWORD='$" + pw + "'", "TOKENIZER_SECRET=" + pw,
		"dbpass=" + pw, "smtppass: " + pw, "mysqlpw=" + pw, "- name: DBPASS\n  value: " + pw,
		"define('DB_PASSWORD', 'hunter22secret');", "define( 'AUTH_KEY', '" + pw + "' );", "$CONF['db_pass'] = '" + pw + "';", `$password = "` + pw + `";`,
		"OAUTH_TOKEN_URL=https://example.org/token?client_id=abc&client_secret=" + pw, "url: https://example.org/cb?token_type=bearer&access_token=" + pw,
		"{secret_name: a,password: " + pw + "}", "password_file=/x;password=" + pw, "command: --token-file=/x,--password=" + pw, "vpnpass=" + pw, "wifipass: " + pw,
	}
	clean := []string{
		"PASSWORD: ${DB_PASSWORD}", `PASSWORD: "${DB_PASSWORD:?set it in .env}"`, "- DB_PASSWORD=${DB_PASSWORD:-}", "PASSWORD: $DB_PASSWORD",
		"PASSWORD: ${A:-${B}}", "PASSWORD:", `PASSWORD: ""`, "password: # comes later", "password: none", "password: true", "DB_PASSWORD_FILE: /run/secrets/db",
		"password: /run/secrets/db", "tokens: ./tokens/app.txt", "token_ttl: 3600", "PASSWORD_MIN_LENGTH: 1234", "bypass: 10.0.0.0/8", "proxy_pass http://app:8080;",
		"compass: north-east", "secrets:\n  db_password:\n    file: ./db.txt\n", "secrets:\n  - db_password_main\n", "password: {{ vault_password }}", "password: <your password>",
		"DB_PASSWORD=ENC[AES256_GCM,data:abc,iv:def,tag:ghi,type:str]", "TOKEN_URL: https://example.org/token", "token: https://example.org/token",
		"URL: postgres://app:${DB_PASSWORD}@db/app", "URL: https://example.org:8443/a/@scope/pkg", "image: registry.example.org:5000/app@sha256:abc",
		"command: redis-server --requirepass ${REDIS_PASSWORD}", "command: app --password-file /run/secrets/db", "key: value", "keyboard: german", "password=$(cat /run/secrets/db)",
		"max_tokens: 4096", "tokenizer: standard", "secretName: my-app-tls", `"js-tokens": "^4.0.0"`, "api_key: !secret my_key", "secrets: [db_password, smtp]",
		"password_grant: allowed", "COMPASS=north-east", "BYPASS=10.0.0.0/8", "credentials:\n  username: admin1\n", "credentials: true", "credential_helper: osxkeychain",
		"- name: DB_PASSWORD\n  value: ${DB_PASSWORD}", "- name: DB_PASSWORD_FILE\n  value: /run/secrets/db", "- name: TOKEN_TTL\n  value: \"3600\"",
		"- name: DB_PASSWORD\n  valueFrom:\n    secretKeyRef: db", "Authorization: Bearer ${TOKEN}", "Authorization: Bearer <token>", "login with password", "keyword: something",
		`"tokens": ["word", "other"]`, `secrets: ["db_password", "smtp"]`, "password: &db\n  a: b", "bypass=10.0.0.0/8", "compass: north-east", "$password = $_POST['password'];",
		"PASSWORD: '$DB_PASSWORD'", "password: $dbPassword", "TOKENIZERS_PARALLELISM=false1", "define('DB_PASSWORD_FILE', '/run/secrets/db');", "/login?token=&user_id=5",
		"url: https://example.org/cb?a=1&token=${TOKEN}", "url: https://example.org/cb?a=1&token_type=bearer", "args: a,--password-file=/run/secrets/db",
		"- name: BYPASS\n  value: 10.0.0.0/8",
	}
	var files []File
	for i, l := range leaks {
		files = append(files, File{Path: fmt.Sprintf("leak/%03d.yaml", i), Data: []byte("# settings\n" + l + "\n")})
	}
	for i, l := range clean {
		files = append(files, File{Path: fmt.Sprintf("clean/%03d.yaml", i), Data: []byte("# settings\n" + l + "\n")})
	}
	got, err := scanner(t).Check(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string][]Leak{}
	for _, l := range got {
		found[l.Path] = append(found[l.Path], l)
	}
	for i, l := range leaks {
		f := found[fmt.Sprintf("leak/%03d.yaml", i)]
		if len(f) == 0 || f[0].Line < 2 || f[0].Line > 4 || !strings.HasPrefix(f[0].Rule, "rosdock-") {
			t.Errorf("not found: %q: %+v", l, f)
		}
	}
	for i, l := range clean {
		if f := found[fmt.Sprintf("clean/%03d.yaml", i)]; len(f) != 0 {
			t.Errorf("false alarm: %q: %+v", l, f)
		}
	}
}

// gitleaks leaves out files by name and by their first bytes; rosdock checks them all the same.
func TestNoFileIsSkipped(t *testing.T) {
	var files []File
	secret := "a: 1\ntoken " + githubToken + "\n"
	for _, name := range []string{"bootstrap.js", "config.bin", "notes.v2", "x.svg", "x.pdf", "go.mod", "package-lock.json", "javascript.json",
		"x.zip", "x.tar", "x.gz", "conf.zst", ".gitleaks.toml", "-x.yaml", "a b.yaml", strings.Repeat("n", 250) + ".yaml", strings.Repeat("n", 300) + ".yaml"} {
		files = append(files, File{Path: "app/" + name, Data: []byte(secret)})
	}
	for i, magic := range []string{"MZ", "%PDF-1.7", "BZh9", "PK\x03\x04", "{\\rtf1", "%!PS", "Cr24", "SQLite format 3\x00", "!<arch>", "\x1f\x8b\x08", "\xff\xfe", "\xef\xbb\xbf"} {
		files = append(files, File{Path: fmt.Sprintf("magic/%02d.yaml", i), Data: []byte(magic + secret)})
	}
	files = append(files, File{Path: "latin1.yaml", Data: []byte("# f\xfcr\ntoken " + githubToken + "\n")})
	var utf16 []byte
	for _, b := range []byte(secret) {
		utf16 = append(utf16, b, 0)
	}
	files = append(files, File{Path: "utf16.yaml", Data: append([]byte("\xff\xfe"), utf16...)})
	got, err := scanner(t).Check(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, l := range got {
		if l.Rule == "github-pat" && l.Line == 2 {
			found[l.Path] = true
		}
	}
	for _, f := range files {
		if !found[f.Path] {
			t.Errorf("skipped: %.60q", f.Path)
		}
	}
}

// What gitleaks skips by bytes further behind, and a token where it cuts a large file in parts.
func TestNoPlaceIsSkipped(t *testing.T) {
	var files []File
	for _, at := range []int{249, 257, 32_769 - len(first), 32_761, 32_769} {
		for _, mark := range []string{"ustar", "CD001"} {
			b := bytes.Repeat([]byte("a: 1234\n"), 5_000)
			copy(b[at:], mark)
			files = append(files, File{Path: fmt.Sprintf("%s/%d.yaml", mark, at), Data: append(b, "\ntoken "+githubToken+"\n"...)})
		}
	}
	for at := 124_900; at < 125_100; at += 20 {
		b := bytes.Repeat([]byte("a: 1234\n"), 20_000)
		copy(b[at:], "\ntoken "+githubToken+"\n")
		files = append(files, File{Path: fmt.Sprintf("cut/%d.yaml", at), Data: b})
	}
	got, err := scanner(t).Check(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		want := Leak{Path: f.Path, Line: 1 + bytes.Count(f.Data[:bytes.Index(f.Data, []byte("token "))], []byte("\n")), Rule: "github-pat"}
		if !slices.Contains(got, want) {
			t.Errorf("not found: %+v", want)
		}
	}
}

// Many files full of what looks like passwords neither hide the one that matters nor fill the answer.
func TestManyLeaks(t *testing.T) {
	var files []File
	for i := range 60 {
		files = append(files, File{Path: fmt.Sprintf("bad/%03d.txt", i), Data: bytes.Repeat([]byte("pass=ab12\n"), 200*(1+i%10))})
	}
	for i := range 200 {
		files = append(files, File{Path: fmt.Sprintf("good/%03d.yaml", i), Data: []byte("a: 1\nDB_PASSWORD: hunter22secret\n")})
	}
	got, err := scanner(t).Check(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	places := map[string]int{}
	for _, l := range got {
		if l.Rule == RuleUnchecked {
			t.Errorf("not checked: %+v", l)
		}
		places[l.Path]++
	}
	for _, f := range files {
		want := 1
		if strings.HasPrefix(f.Path, "bad/") {
			want = maxPlaces + 1
			if !slices.Contains(got, Leak{Path: f.Path, Line: maxPlaces + 1, Rule: RuleMore}) {
				t.Errorf("%s: nothing says that there are more places", f.Path)
			}
		}
		if n := places[f.Path]; n != want {
			t.Errorf("%s: %d places, want %d", f.Path, n, want)
		}
	}
}

// Long lines full of what looks like passwords cost no more memory than others: gitleaks keeps
// the whole line for each leak (a review found 100 KB in one line taking 340 MB).
func TestLongLines(t *testing.T) {
	var files []File
	for i := range 20 {
		files = append(files, File{Path: fmt.Sprintf("long/%02d.txt", i), Data: bytes.Repeat([]byte("a-password: "), 100<<10/12)})
	}
	files = append(files, File{Path: "max.txt", Data: bytes.Repeat([]byte("a-password: "), 1<<20/12)},
		File{Path: "short.txt", Data: bytes.Repeat([]byte("pw=ab12\n"), 1<<20/8)},
		File{Path: "last.txt", Data: []byte("a: 1\n" + strings.Repeat("{a: 1234}, ", 9_000) + "token " + githubToken + "\nDB_PASSWORD: hunter22secret\n")})
	got, err := scanner(t).Check(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []Leak{{Path: "last.txt", Line: 2, Rule: "github-pat"}, {Path: "last.txt", Line: 3, Rule: "rosdock-password-assignment"}} {
		if !slices.Contains(got, want) {
			t.Errorf("not found: %+v", want)
		}
	}
	for _, f := range files {
		if i := slices.IndexFunc(got, func(l Leak) bool { return l.Path == f.Path }); i < 0 || got[i].Rule == RuleUnchecked {
			t.Errorf("%s was not checked", f.Path)
		}
	}
	var use syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_CHILDREN, &use); err != nil {
		t.Fatal(err)
	}
	t.Logf("gitleaks took at most %d MB", use.Maxrss>>10)
	if use.Maxrss > maxMemory>>10 {
		t.Errorf("gitleaks took %d MB", use.Maxrss>>10)
	}
}

// fold loses nothing, keeps short lines as they are and knows the line of each part.
func TestFold(t *testing.T) {
	short := []byte(strings.Repeat("a: 1\r\n", 3_000) + strings.Repeat("x", maxLine) + "\n\nend")
	if out, lines := fold(short); !bytes.Equal(out, short) || lines != nil {
		t.Error("short lines were changed")
	}
	word := strings.Repeat("w", overlap)
	for _, long := range []string{strings.Repeat("x", 10_001), strings.Repeat("a b,c ", 2_000), strings.Repeat("y", 800) + " " + strings.Repeat("z", 5_000)} {
		for at := 0; at < len(long); at += 97 {
			line := long[:at] + " " + word + " " + long[at:]
			out, lines := fold([]byte("one\n" + line + "\nthree"))
			if n := bytes.Count(out, []byte("\n")) + 1; n != len(lines) || lines[0] != 1 || lines[1] != 2 || lines[n-2] != 2 || lines[n-1] != 3 {
				t.Fatalf("at %d: %d lines, %v", at, n, lines)
			}
			if !bytes.Contains(out, []byte(word)) || hasLongLine(out, maxLine) || len(out) > 3*len(line) {
				t.Fatalf("at %d: the word is cut, a line is too long, or %d bytes of %d", at, len(out), len(line))
			}
		}
	}
}

func FuzzFold(f *testing.F) {
	f.Add([]byte("a\n"), 900, byte(' '))
	f.Add([]byte("\n\n"), 5_000, byte('x'))
	f.Fuzz(func(t *testing.T, data []byte, n int, c byte) {
		data = append(append(data, bytes.Repeat([]byte{c}, max(0, min(n, 20_000)))...), data...)
		out, lines := fold(data)
		if hasLongLine(out[:max(0, len(out)-1)], maxLine) || len(out) > 3*len(data)+100 {
			t.Fatalf("%d bytes of %d", len(out), len(data))
		}
		last := 0
		for _, l := range lines {
			if l < last || l > last+1 {
				t.Fatalf("lines %v", lines)
			}
			last = l
		}
	})
}

// When the time is up, the files that are left are named, the small ones are checked first.
func TestBudget(t *testing.T) {
	s := scanner(t)
	s.budget = time.Nanosecond
	got, err := s.Check(context.Background(), []File{{Path: "large", Data: make([]byte, maxBytes)}, {Path: "small", Data: []byte("DB_PASSWORD: hunter22secret\n")}})
	want := []Leak{{Path: "large", Line: 1, Rule: RuleUnchecked}, {Path: "small", Line: 1, Rule: "rosdock-password-assignment"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v %+v", err, got)
	}
}

// A file that cannot be checked is tried once more and then left alone, and only a new content
// is checked again.
func TestWatchRetries(t *testing.T) {
	s := scanner(t)
	s.maxReport = 1 << 10
	files := map[string][]byte{"h/big.txt": bytes.Repeat([]byte("DB_PASSWORD: hunter22secret\n"), 300), "h/a.yaml": []byte("a: 1\n")}
	w := NewWatch(WatchOptions{Scanner: s, Log: slog.New(slog.DiscardHandler),
		Read: func(context.Context, string) (map[string][]byte, []string, error) { return files, nil, nil }})
	for i, again := range []bool{true, false, false} {
		if got, err := w.check(context.Background(), "c"); err != nil || got != again {
			t.Fatalf("check %d: %v %v", i, got, err)
		}
		if want := []Leak{{Path: "h/big.txt", Line: 1, Rule: RuleUnchecked}}; !slices.Equal(w.Leaks(), want) {
			t.Fatalf("check %d: %+v", i, w.Leaks())
		}
		if i == 1 {
			s.Path = "/nonexistent/gitleaks" // from now on nothing is checked
		}
	}
	files["h/a.yaml"] = []byte("a: 2\n")
	if _, err := w.check(context.Background(), "d"); err == nil {
		t.Fatal("a new content was not checked")
	}
}

// A file whose report is too long is named, and the others are checked all the same.
func TestUnchecked(t *testing.T) {
	var big strings.Builder
	for i := range 300 {
		fmt.Fprintf(&big, "password%d: hunter%dsecret\n", i, i)
	}
	files := []File{{Path: "big.txt", Data: []byte(big.String())}}
	for i := range 20 {
		files = append(files, File{Path: fmt.Sprintf("f%02d.yaml", i), Data: []byte("a: 1\n")})
	}
	files = append(files, File{Path: "shop/compose.yaml", Data: []byte("DB_PASSWORD: hunter22secret\n")})
	s := scanner(t)
	s.maxReport = 1 << 10
	got, err := s.Check(context.Background(), files)
	want := []Leak{{Path: "big.txt", Line: 1, Rule: RuleUnchecked}, {Path: "shop/compose.yaml", Line: 1, Rule: "rosdock-password-assignment"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v %+v", err, got)
	}
}

// A takeover waits for another check only as long as it has time.
func TestSlot(t *testing.T) {
	slot <- struct{}{}
	defer func() { <-slot }()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := scanner(t).Check(ctx, []File{{Path: "a", Data: []byte("x")}}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%v", err)
	}
}

// Nothing to check is no call, many files are several calls, and a gitleaks that does not work
// is an error and never "nothing found".
func TestCheckBounds(t *testing.T) {
	s := &Scanner{Path: "/nonexistent/gitleaks", Tmp: t.TempDir(), Log: slog.New(slog.DiscardHandler)}
	if got, err := s.Check(context.Background(), nil); err != nil || got != nil {
		t.Fatalf("empty: %v %v", got, err)
	}
	if _, err := s.Check(context.Background(), []File{{Path: "a", Data: []byte("x")}}); !errors.Is(err, ErrMissing) {
		t.Fatalf("missing program: %v", err)
	}
	broken := filepath.Join(t.TempDir(), "gitleaks")
	if err := os.WriteFile(broken, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	s.Path = broken
	if _, err := s.Check(context.Background(), make([]File, 3)); !errors.Is(err, ErrFailed) {
		t.Fatalf("broken program: %v", err)
	}
	if left, _ := os.ReadDir(s.Tmp); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	many := make([]File, 2*maxFiles+1)
	for i := range many {
		many[i] = File{Path: fmt.Sprintf("%05d.yaml", i), Data: []byte("a: 1\n")}
	}
	many[2*maxFiles].Data = []byte("DB_PASSWORD: hunter22secret\n")
	if got, err := scanner(t).Check(context.Background(), many); err != nil || len(got) != 1 || got[0].Path != many[2*maxFiles].Path {
		t.Fatalf("many: %v %+v", err, got)
	}
}

func TestBaseName(t *testing.T) {
	for in, want := range map[string]string{"a/b/c.env": "c.env", "x": "x", "": "file", "/": "file", "a/..": "file"} {
		if got := baseName(in); got != want || filepath.Base(got) != got {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// A path that would climb out of the folder of the scan is still checked, and its finding comes
// back under its own name. baseName already cuts such a path down to its last part, so this test
// guards the names and would pass without os.Root as well: os.Root in scan is the second wall,
// which holds every file inside the folder even if a name slipped through.
func TestNamesStayInside(t *testing.T) {
	s := scanner(t)
	files := []File{{Path: "../../../../escape.env", Data: []byte("DB_PASSWORD=hunter22secret\n")},
		{Path: "shop/..", Data: []byte("API_KEY=Zq81mvT0aa\n")}}
	got, err := s.Check(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Path != files[0].Path || got[1].Path != files[1].Path {
		t.Fatalf("got %+v", got)
	}
	if left, _ := os.ReadDir(s.Tmp); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(s.Tmp), "escape.env")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("written outside: %v", err)
	}
}

// tidy keeps the last line of a vague finding it drops for one of rosdock at the same place, and
// drops copies of a finding.
func TestTidyKeepsEnd(t *testing.T) {
	got := tidy([]Leak{
		{Path: "a", Line: 1, Rule: ruleGeneric, End: 2},
		{Path: "a", Line: 1, Rule: "rosdock-password-assignment"},
		{Path: "a", Line: 3, Rule: "x", End: 4},
		{Path: "a", Line: 3, Rule: "x"},
	})
	want := []Leak{{Path: "a", Line: 1, Rule: "rosdock-password-assignment", End: 2}, {Path: "a", Line: 3, Rule: "x", End: 4}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
}
