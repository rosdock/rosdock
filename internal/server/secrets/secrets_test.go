package secrets

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/rosdock/rosdock/internal/server/keys"
)

func identity(t testing.TB) (id, recipient string) {
	t.Helper()
	id, recipient, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return id, recipient
}

// classic makes a classic key on purpose: the tests prove that rosdock still decrypts old files
// with it and refuses it as a recipient (D-27, R-19).
func classic(t testing.TB) (id, recipient string) {
	t.Helper()
	//lint:ignore SA1019 a classic key is the subject of these tests; rosdock itself never creates one
	x, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	return x.String(), x.Recipient().String()
}

// D-27: rosdock encrypts for the first post-quantum identity; a classic one only decrypts.
func TestParseKey(t *testing.T) {
	a, ra := identity(t)
	b, _ := identity(t)
	old, _ := classic(t)
	if !strings.HasPrefix(a, "AGE-SECRET-KEY-PQ-1") || !strings.HasPrefix(ra, "age1pq1") {
		t.Fatalf("not a post-quantum key: %.20s %.10s", a, ra)
	}
	k, err := ParseKey("# created: today\r\n" + old + "\n\n  " + a + "\n" + b)
	if err != nil {
		t.Fatal(err)
	}
	if k.Own() != ra || !k.Classic() || len(k.Identities()) != 3 || k.Text() != old+"\n"+a+"\n"+b+"\n" {
		t.Errorf("own %.20s, classic %v, %d identities", k.Own(), k.Classic(), len(k.Identities()))
	}
	if k, err := ParseKey(old); err != nil || k.Own() != "" || !k.Classic() {
		t.Errorf("classic only: %v", err)
	}
	if s := fmt.Sprintf("%v %+v %#v %s", k, k, k, k); strings.Contains(s, "AGE-SECRET") {
		t.Error("a key prints itself")
	}
	for name, text := range map[string]string{"empty": "", "comment": "# x\n", "public": ra, "cut": a[:len(a)-3], "two in a line": a + " " + b,
		"large": strings.Repeat("#", maxKeyBytes+1), "many": strings.Repeat(a+"\n", maxIdentities+1)} {
		if _, err := ParseKey(text); err == nil {
			t.Errorf("%s: accepted", name)
		} else if len(text) > 40 && strings.Contains(err.Error(), text[20:40]) {
			t.Errorf("%s: the error quotes the text: %v", name, err)
		}
	}
}

// M-SEC-06: the key file is private, or the start is aborted.
func TestLoadKey(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if k, err := LoadKey(dir, ""); k != nil || err != nil {
		t.Fatalf("no file: %v %v", k, err)
	}
	id, r := identity(t)
	if err := keys.Create(dir, KeyFile, []byte(id+"\n")); err != nil {
		t.Fatal(err)
	}
	k, err := LoadKey(dir, "")
	if err != nil || k.Own() != r || k.Source != SourceFile {
		t.Fatalf("file: %v", err)
	}
	if keys.Create(dir, KeyFile, []byte("x")) == nil {
		t.Error("an existing key was replaced")
	}
	other, ro := identity(t)
	if k, err := LoadKey(dir, other); err != nil || k.Own() != ro || k.Source != SourceVariable {
		t.Errorf("the variable does not go first: %v", err)
	}
	file := filepath.Join(dir, KeyFile)
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v", err)
	}
	for _, mode := range []os.FileMode{0o640, 0o604, 0o644} {
		if err := os.Chmod(file, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadKey(dir, ""); err == nil {
			t.Errorf("mode %o accepted", mode)
		}
	}
	if err := os.Rename(file, file+"2"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file+"2", 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file+"2", file); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKey(dir, ""); err == nil {
		t.Error("a symlink was accepted")
	}
}

// M-REPO-07: only post-quantum recipients.
func TestCheckRecipient(t *testing.T) {
	_, r := identity(t)
	_, c := classic(t)
	if err := CheckRecipient(r); err != nil {
		t.Error(err)
	}
	for s, want := range map[string]error{c: ErrClassic, "ssh-ed25519 AAAA": ErrClassic, "": ErrRecipient, r[:100]: ErrRecipient, r + "," + c: ErrRecipient, "AGE-SECRET-KEY-PQ-1X": ErrRecipient,
		// A cut post-quantum recipient as long as a classic one stays invalid; a classic one with a
		// character too many or one outside Bech32 is no classic recipient.
		r[:62]: ErrRecipient, c + "q": ErrRecipient, c[:61] + "b": ErrRecipient, strings.ToUpper(c): ErrRecipient,
		// Two Kelvin signs (U+212A), which age 1.3.1 folded to ASCII before checking the length:
		// its Bech32 decoder then cut a slice below zero and panicked. A .sops.yaml from the remote
		// with this recipient crashed the server through the count of the navigation.
		"LHAAXSLPF1\u212a\u212a": ErrRecipient} {
		if err := CheckRecipient(s); !errors.Is(err, want) {
			t.Errorf("%.30s: %v", s, err)
		}
	}
}

func TestMustEncrypt(t *testing.T) {
	for p, want := range map[string]bool{"_secrets.env": true, "nas/shop/.env": true, "nas/shop/conf/DB.ENV": true, "nas/shop/.env.example": false, "nas/env": false, ".sops.yaml": false,
		"nas/shop/.env.production": true, "nas/shop/.env.production.bak": false} {
		if MustEncrypt(p) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
}

// The part of a line before "=" stays readable in an encrypted file, so nothing may stand there
// that is not a name; an error never quotes the line.
func TestNormalize(t *testing.T) {
	out, err := normalize([]byte("\ufeff  # note\r\nA=1\r\n\r\n \nexport B = x=y#z\n  C=\"a b\" # c\nD='x\\'\nE=\n_f.g-h=1"))
	if want := "# note\nA=1\nexport B = x=y#z\nC=\"a b\" # c\nD='x\\'\nE=\n_f.g-h=1\n"; err != nil || string(out) != want {
		t.Errorf("%q %v", out, err)
	}
	for text, want := range map[string]LineError{
		"A=1\nhunter2\n":                  {2, ReasonLine},
		"A=1\nhunter2 word=x\n":           {2, ReasonLine},
		"KEY=\"-----BEGIN\nhunter2==\n\"": {1, ReasonQuote},
		"A='hunter2\nB=1'":                {1, ReasonQuote},
		"A=\"hunter2\\\"\nB=1":            {1, ReasonQuote},
		"hunter2/x+y==\n":                 {1, ReasonLine},
		"=hunter2":                        {1, ReasonLine},
		"sops_mac=hunter2":                {1, ReasonName},
		"SOPS_X=hunter2":                  {1, ReasonName},
		"PW_unencrypted=hunter2":          {1, ReasonName},
		"export sops_mac=hunter2":         {1, ReasonName},
		"export\tPW_unencrypted=hunter2":  {1, ReasonName},
		"A=hunter2\x00":                   {1, ReasonBinary},
		"A=\xff":                          {1, ReasonBinary},
		"A=hunter2\rB=1":                  {1, ReasonLine},
	} {
		_, err := normalize([]byte(text))
		var le *LineError
		if !errors.As(err, &le) || *le != want {
			t.Errorf("%q: %v", text, err)
		} else if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: the error quotes the line", text)
		}
	}
}

const encryptedEnv = "A=ENC[AES256_GCM,data:x,type:str]\n#ENC[AES256_GCM,x]\nB=\nsops_age__list_0__map_enc=x\nsops_age__list_0__map_recipient=age1pq1x\n" +
	"sops_lastmodified=2026-12-19T00:00:00Z\nsops_mac=ENC[AES256_GCM,x]\nsops_unencrypted_suffix=_unencrypted\nsops_version=3.13.3\n"

// M-REPO-07: a file that names a cloud, a vault or PGP is refused before sops runs, however it
// writes it.
func TestReadMeta(t *testing.T) {
	m, err := ReadMeta([]byte(encryptedEnv))
	if err != nil || m.Plain || !slices.Equal(m.Recipients, []string{"age1pq1x"}) || !Encrypted([]byte(encryptedEnv)) {
		t.Fatalf("%+v %v", m, err)
	}
	if m, err := ReadMeta([]byte("X=readable\n" + encryptedEnv)); err != nil || !m.Plain {
		t.Errorf("a readable value was not seen: %+v %v", m, err)
	}
	for _, line := range []string{
		"sops_kms__list_0__map_arn=arn:aws:kms:x", "sops_gcp_kms__list_0__map_resource_id=x", "sops_azure_kv__list_0__map_vault_url=https://x",
		"sops_hc_vault__list_0__map_vault_address=https://x", "sops_pgp__list_0__map_fp=x", "sops_key_groups__list_0__map_age__list_0__map_enc=x",
		"sops_shamir_threshold=1", " sops_kms__list_0__map_arn=x", "SOPS_KMS__list_0=x", "sops_age=x", "sops_age__list_0__map_recipient__x=y", "sops_new=x",
		// Rules about what stays readable are not covered by the checksum (D-154).
		"sops_unencrypted_comment_regex=^([^E]|E[^N])", "sops_encrypted_comment_regex=x", "sops_unencrypted_regex=.", "sops_encrypted_regex=x",
		"sops_encrypted_suffix=_enc", "sops_unencrypted_suffix=", "sops_unencrypted_suffix=_x", "sops_mac_only_encrypted=true",
	} {
		if _, err := ReadMeta([]byte(encryptedEnv + line + "\n")); !errors.Is(err, ErrForeign) {
			t.Errorf("%s: %v", line, err)
		}
	}
	// Readable values are seen also in a file that is refused.
	if text := "PW=x\nsops_x=1\n"; !Readable([]byte(text)) || !Encrypted([]byte(text)) {
		t.Error("a readable value in a refused file")
	}
	if Readable([]byte(encryptedEnv)) || !Readable([]byte("#OLD=x\n"+encryptedEnv)) || !Readable([]byte("hunter2\n"+encryptedEnv)) {
		t.Error("readable comments")
	}
	for _, text := range []string{"", "A=1\n", "sops_version=3.13.3\n", strings.Replace(encryptedEnv, "sops_mac=", "x=", 1)} {
		if _, err := ReadMeta([]byte(text)); err == nil {
			t.Errorf("%q: accepted", text)
		}
	}
}

func FuzzEnv(f *testing.F) {
	f.Add([]byte(encryptedEnv))
	f.Add([]byte("A=1\n# x\nB=\"2\"\n"))
	f.Add([]byte("A=\"1\nhunter2==\n\""))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = ReadMeta(b)
		out, err := normalize(b)
		if err != nil {
			return
		}
		again, err := normalize(out)
		if err != nil || string(again) != string(out) {
			t.Errorf("%q: not stable: %q %v", b, again, err)
		}
		for line := range strings.Lines(string(out)) {
			if name, _, ok := strings.Cut(line, "="); !strings.HasPrefix(line, "#") && (!ok || !envName.MatchString(name)) {
				t.Errorf("%q: line %q", b, line)
			}
		}
	})
}

func TestStrayConfig(t *testing.T) {
	for p, want := range map[string]bool{
		".sops.yaml": false, ".sops.yml": true, "a/.sops.yaml": true, "a/b/.SOPS.YAML": true, "a/.sops.yml": true,
		"a/sops.yaml": false, "a/.sops.yaml.bak": false, "a/x.sops.yaml": false,
	} {
		if StrayConfig(p) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
}

func TestConfig(t *testing.T) {
	_, a := identity(t)
	_, b := identity(t)
	_, old := classic(t)
	set := sortedSet([]string{a, b})
	out, err := RenderConfig(nil, []string{b, a})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ParseConfig(out); err != nil || !slices.Equal(got, set) {
		t.Errorf("%v %v", len(got), err)
	}
	if !strings.HasPrefix(string(out), "# Who can decrypt") || strings.Contains(string(out), "SECRET") {
		t.Errorf("%.200s", out)
	}
	// Rules of others stay, with the accepted recipients in every one.
	mine := "# mine\nstores: {yaml: {indent: 2}}\ncreation_rules:\n  # compose secrets\n  - path_regex: secrets/.*\\.yaml$\n    age: " + old + "\n  - path_regex: x\n    age:\n      - " + a + "\n"
	out, err = RenderConfig([]byte(mine), set)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ParseConfig(out); err != nil || !slices.Equal(got, set) {
		t.Errorf("%v", err)
	}
	s := string(out)
	if !strings.Contains(s, "# mine") || !strings.Contains(s, "# compose secrets") || strings.Contains(s, old) ||
		strings.Count(s, "path_regex") != 3 || strings.Index(s, pathRegex) > strings.Index(s, "secrets/") {
		t.Errorf("%s", s)
	}
	if again, err := RenderConfig(out, set); err != nil || string(again) != s {
		t.Errorf("not stable: %v", err)
	}
	// A rule that misses a .env in the top folder does not count as covering.
	if out, err := RenderConfig([]byte("creation_rules:\n  - path_regex: '.+[.]env$'\n    age: "+a+"\n"), set); err != nil || strings.Count(string(out), "path_regex") != 2 {
		t.Errorf("top folder: %v %s", err, out)
	}
	// A rule that misses .env.production does not either.
	if out, err := RenderConfig([]byte("creation_rules:\n  - path_regex: '(^|/)[^/]*[.]env$'\n    age: "+a+"\n"), set); err != nil || strings.Count(string(out), "path_regex") != 2 {
		t.Errorf("variant: %v %s", err, out)
	}
	// The pattern of rosdock holds for every file that has to be encrypted, and for no file
	// that does not end like one.
	re := regexp.MustCompile(pathRegex)
	for _, p := range append(slices.Clone(coverSamples), "a/.env.prod.local", "a/db.env.x") {
		if !MustEncrypt(p) || !re.MatchString(p) {
			t.Errorf("pattern: %s", p)
		}
	}
	for _, p := range []string{"compose.yaml", "a/.envrc", "a/env", ".env/compose.yaml"} {
		if re.MatchString(p) {
			t.Errorf("pattern holds for %s", p)
		}
	}
	// An old rule of rosdock gets the new pattern, and only it; its comment stays.
	if OutdatedConfig(out) || !OutdatedConfig(nil) || OutdatedConfig([]byte("creation_rules: [{kms: x}]")) {
		t.Error("outdated")
	}
	for _, rule := range oldPathRegexes {
		before := "creation_rules:\n  - path_regex: '" + rule + "' # rosdock\n    age: " + a + "\n  - path_regex: secrets/.*\\.yaml$\n    age: " + a + "\n"
		if !OutdatedConfig([]byte(before)) {
			t.Errorf("%s: not outdated", rule)
		}
		out, err := RenderConfig([]byte(before), set)
		if err != nil || strings.Count(string(out), "path_regex") != 2 || !strings.Contains(string(out), pathRegex) ||
			!strings.Contains(string(out), "# rosdock") || !strings.Contains(string(out), `secrets/.*\.yaml$`) || OutdatedConfig(out) {
			t.Errorf("old rule %s: %v %s", rule, err, out)
		}
	}
	if got, err := ParseConfig([]byte("creation_rules: [{age: '" + a + ", " + old + "'}]")); err != nil || len(got) != 2 {
		t.Errorf("classic: %v", err)
	}
	if got, err := ParseConfig(nil); err != nil || got != nil {
		t.Errorf("empty: %v %v", got, err)
	}
	for text, want := range map[string]error{
		"creation_rules: [{kms: arn}]": ErrForeign, "creation_rules: [{pgp: x}]": ErrForeign, "creation_rules: [{key_groups: []}]": ErrForeign,
		"creation_rules: [{hc_vault_transit_uri: https://x}]": ErrForeign, "destination_rules: []\ncreation_rules: []": ErrForeign,
		// A rule that leaves values readable, for .env files (D-154).
		"creation_rules: [{unencrypted_regex: .}]": ErrForeign, "creation_rules: [{path_regex: '\\.env$', encrypted_regex: x}]": ErrForeign,
		"creation_rules: [{path_regex: '.*', unencrypted_comment_regex: x}]": ErrForeign, "creation_rules: [{path_regex: '^nas\\.home/shop/\\.env$', unencrypted_regex: .}]": ErrForeign,
		"creation_rules: [{path_regex: 'secrets/.*\\.yaml$', encrypted_regex: x}]": ErrForeign, "creation_rules: [{path_regex: '(', mac_only_encrypted: true}]": ErrForeign,
		// YAML that rosdock would read otherwise than sops (security review): a key that is an
		// alias of an anchor named path_regex is unencrypted_regex or age for sops.
		"stores:\n  x: &path_regex unencrypted_regex\ncreation_rules:\n  - path_regex: '\\.env$'\n    age: " + a + "\n    *path_regex : '.*'\n":             ErrConfig,
		"stores:\n  x: &path_regex age\ncreation_rules:\n  - path_regex: '\\.env$'\n    *path_regex : " + old + "\n  - path_regex: x\n    age: " + a + "\n": ErrConfig,
		"stores: &s {}\ncreation_rules: []": ErrConfig, "creation_rules: [{path_regex: x, <<: {age: y}}]": ErrConfig,
		"creation_rules: [{path_regex: x, age: !!binary YWdlMQ==}]": ErrConfig, "creation_rules: [{path_regex: x, !x age: y}]": ErrConfig,
		"creation_rules: [{path_regex: x, ? [age] : y}]": ErrConfig, "creation_rules: [{path_regex: x, 1: y}]": ErrConfig,
		"creation_rules: x": ErrConfig, "creation_rules: [{path_regex: [a], age: x}]": ErrConfig, "creation_rules: [x]": ErrConfig, "[]": ErrConfig, "a: [": ErrConfig, "stores: {}": ErrConfig, "creation_rules: [{age: {a: b}}]": ErrConfig,
	} {
		if _, err := ParseConfig([]byte(text)); !errors.Is(err, want) {
			t.Errorf("%s: %v", text, err)
		}
	}
	if got := string(RenderAttributes([]byte("* text"))); got != "* text\n*.env diff=sopsdiffer\n" || string(RenderAttributes([]byte(got))) != got {
		t.Errorf("%q", got)
	}
}
