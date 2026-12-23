package stackfiles

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
)

// tree writes files below a new directory; a name that ends with "/" is a directory, a content
// that starts with "-> " a symlink.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, name)
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(p, 0o750); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if to, ok := strings.CutPrefix(content, "-> "); ok {
			if err := os.Symlink(to, p); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func list(f protocol.StackFolder) string {
	var out []string
	for _, x := range f.Files {
		s := x.Path + ":" + x.Kind
		if !x.Readable() {
			s += "!"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

const shop = `
services:
  web:
    build: { context: ./web, dockerfile: Dockerfile.prod }
    env_file: [web.env, { path: prod/settings }]
    volumes:
      - ./nginx.conf:/etc/nginx/nginx.conf:ro
      - ./data:/data
      - named:/x
      - ${WHERE}/y:/y
      - ../other/secret.conf:/z
      - { type: bind, source: ./app.toml, target: /app.toml }
  job:
    build: .
configs:
  c: { file: ./conf/c.yaml }
secrets:
  token: { file: ./token.txt }
`

// Prompt 6.4: the proposal knows Compose files, Dockerfiles and single mounted files, offers
// other small texts, and leaves data, binaries, databases and logs out. What may hold secrets is
// named, but has no checksum.
func TestScan(t *testing.T) {
	dir := tree(t, map[string]string{
		"shop/compose.yaml": shop, "shop/compose.override.yaml": "services: {}\n", "shop/extra.yml": "services: {}\n",
		"shop/web/Dockerfile.prod": "FROM scratch\n", "shop/Dockerfile": "FROM scratch\n",
		"shop/nginx.conf": "x", "shop/app.toml": "a=1\n", "shop/conf/c.yaml": "a: 1\n", "shop/README.md": "hi\n",
		"shop/.env": "A=1\n", "shop/web.env": "B=1\n", "shop/prod/settings": "C=1\n", "shop/token.txt": "t", "shop/tls.key": "k",
		"shop/data/db.conf": "in a data directory\n", "shop/media/a.txt": "mounted by a container only\n",
		"shop/app.db": "x", "shop/app.log": "x", "shop/pic.png": "\x89PNG\x00", "shop/latin.txt": "\xe4\n",
		"shop/big.txt": strings.Repeat("x", protocol.MaxStackFile+1), "shop/.git/config": "x", "shop/a/b/c/d/e/f.txt": "too deep\n",
		"shop/link.txt": "-> ../other/secret.conf", "shop/linkdir": "-> ../other",
		"other/secret.conf": "outside\n", "Big/compose.yml": "services: {}\n", "rosdock/compose.yaml": "services: {}\n",
		"file.txt": "x", "linked": "-> shop", "empty/": "",
	})
	got := Scan(context.Background(), dir, []Container{
		{Labels: map[string]string{labelDir: dir + "/shop", labelFiles: dir + "/shop/compose.yaml," + dir + "/shop/extra.yml"},
			// Docker names the files under secrets and a mounted env_file like any other mount.
			Binds:   []string{dir + "/shop/nginx.conf", dir + "/shop/media", "/etc/hosts", dir + "/shop/token.txt", dir + "/shop/prod/settings"},
			Secrets: []string{dir + "/shop/token.txt"}},
		{Labels: map[string]string{labelDir: "/etc"}, Binds: []string{"relative"}},
	})
	if err := got.Check(); err != nil {
		t.Fatal(err)
	}
	if len(got.Stacks) != 1 || got.Stacks[0].Name != "shop" || strings.Join(got.Skipped, " ") != "Big" || got.Truncated || got.Problem != "" {
		t.Fatalf("scan: %+v", got)
	}
	want := "compose.yaml:compose compose.override.yaml:compose extra.yml:compose " +
		"web/Dockerfile.prod:dockerfile Dockerfile:dockerfile " +
		"app.toml:config conf/c.yaml:config nginx.conf:config " +
		"prod/settings:secret! token.txt:secret! web.env:secret! " +
		".env:secret! README.md:other tls.key:secret!"
	have := list(got.Stacks[0])
	for _, f := range strings.Fields(want) {
		if !strings.Contains(" "+have+" ", " "+f+" ") {
			t.Errorf("missing %s", f)
		}
	}
	if n := len(strings.Fields(want)); n != len(got.Stacks[0].Files) {
		t.Errorf("%d files instead of %d:\n%s", len(got.Stacks[0].Files), n, have)
	}
	if d := strings.Join(got.Stacks[0].Data, " "); d != "data media" {
		t.Errorf("mounted folders: %s", d)
	}
	// Without the directory there is a reason, not an empty list.
	if got := Scan(context.Background(), dir+"/none", nil); got.Problem != protocol.ScanNoDir || got.Check() != nil {
		t.Errorf("no directory: %+v", got)
	}
}

// Threat model M-FS-05: only what a scan offers is read, whatever a path or a label says.
func TestRead(t *testing.T) {
	dir := tree(t, map[string]string{
		"shop/compose.yaml": shop, "shop/nginx.conf": "conf\n", "shop/.env": "SECRET=1\n", "shop/data/agent.key": "k", "shop/data/x.conf": "d\n", "shop/data/x.yaml": "d: 1\n", "other/x.yaml": "d: 1\n",
		"shop/link.conf": "-> ../other/secret.conf", "other/secret.conf": "outside\n", "plain/notes.txt": "no stack\n",
	})
	// A label that calls files elsewhere, data or keys Compose files of the stack.
	evil := []Container{{Labels: map[string]string{labelDir: dir + "/shop", labelFiles: dir + "/shop/data/agent.key," + dir + "/shop/data/x.yaml," + dir + "/shop/.env,../other/secret.conf,../other/x.yaml"}}}
	cs := []Container(nil)
	read := func(stack string, paths ...string) (protocol.StackContents, string) {
		c, code := Read(context.Background(), dir, protocol.AdoptReadParams{Stack: stack, Paths: paths}, cs)
		if err := c.Check(); err != nil {
			t.Fatal(err)
		}
		return c, code
	}
	if c, code := read("shop", "nginx.conf", "compose.yaml"); code != "" || len(c.Files) != 2 || c.Files[0].Content != "conf\n" || c.Files[1].Content != shop {
		t.Fatalf("read: %q %+v", code, c)
	}
	// Such labels make the scan unclear besides: nginx.conf is no longer read either.
	cs = evil
	for _, p := range []string{"nginx.conf", ".env", "data/agent.key", "data/x.conf", "data/x.yaml", "link.conf", "none", "data"} {
		if c, code := read("shop", "compose.yaml", p); code != protocol.ResultFileGone || len(c.Files) != 0 {
			t.Errorf("%s: %q, %d files", p, code, len(c.Files))
		}
	}
	for _, s := range []string{"plain", "other", "none"} {
		if _, code := read(s, "notes.txt"); code != protocol.ResultNoStack {
			t.Errorf("%s: %q", s, code)
		}
	}
	for _, s := range []string{"..", "shop/data", "", "rosdock"} {
		if _, code := read(s, "x"); code != protocol.ResultParamsInvalid {
			t.Errorf("stack %q: %q", s, code)
		}
	}
	for _, p := range []string{"/etc/passwd", "../other/secret.conf", "./nginx.conf", "a/../../other/secret.conf"} {
		if _, code := read("shop", p); code != protocol.ResultParamsInvalid {
			t.Errorf("path %s: %q", p, code)
		}
	}
}

// D-161: with Env the environment files of a stack are read for a takeover that encrypts
// them; other files with secrets, their old copies and templates' look-alikes never are.
func TestReadEnv(t *testing.T) {
	dir := tree(t, map[string]string{
		"shop/compose.yaml": shop, "shop/.env": "A=1\n", "shop/web.env": "B=2\n", "shop/.env.production": "E=5\n", "shop/.env.bak": "C=3\n", "shop/token.txt": "t\n",
		"shop/agent.key": "k\n", "shop/data/db.env": "D=4\n", "shop/big.env": strings.Repeat("x", protocol.MaxStackFile+1),
	})
	read := func(env bool, paths ...string) (protocol.StackContents, string) {
		return Read(context.Background(), dir, protocol.AdoptReadParams{Stack: "shop", Paths: paths, Env: env, EnvVariants: env}, nil)
	}
	// A variant only when the server says that it means them too: so it knows the agent's age.
	if _, code := Read(context.Background(), dir, protocol.AdoptReadParams{Stack: "shop", Paths: []string{".env.production"}, Env: true}, nil); code != protocol.ResultFileGone {
		t.Errorf("variant without EnvVariants: %q", code)
	}
	if c, code := read(true, "compose.yaml", ".env", "web.env", ".env.production"); code != "" || len(c.Files) != 4 || c.Files[1].Content != "A=1\n" ||
		c.Files[2].Content != "B=2\n" || c.Files[3].Content != "E=5\n" {
		t.Fatalf("env: %q %+v", code, c)
	}
	if _, code := read(false, ".env"); code != protocol.ResultFileGone {
		t.Errorf("without Env: %q", code)
	}
	for _, p := range []string{".env.bak", "token.txt", "agent.key", "data/db.env", "big.env"} {
		if c, code := read(true, p); code != protocol.ResultFileGone || len(c.Files) != 0 {
			t.Errorf("%s: %q, %d files", p, code, len(c.Files))
		}
	}
}

// D-151: a file that a Compose file or a container uses as a secret is never read, whatever
// else it is: mounted, a Dockerfile, named through an alias, an included or an extended file,
// or in a project that starts in a folder of the stack.
func TestSecretWins(t *testing.T) {
	for name, c := range map[string]struct {
		files      map[string]string
		containers func(dir string) []Container
	}{
		"mounted secret": {files: map[string]string{"compose.yaml": "services: {a: {secrets: [pw]}}\nsecrets: {pw: {file: ./x.conf}}\n"},
			containers: func(d string) []Container { return []Container{{Binds: []string{d + "/s/x.conf"}}} }},
		"secret known only from the container": {files: map[string]string{"compose.yaml": "services: {}\n"},
			containers: func(d string) []Container {
				return []Container{{Binds: []string{d + "/s/x.conf"}, Secrets: []string{d + "/s/x.conf"}}}
			}},
		"env_file under volumes": {files: map[string]string{"compose.yaml": "services: {a: {env_file: x.conf, volumes: ['./x.conf:/x']}}\n"}},
		"secret as a Dockerfile": {files: map[string]string{"compose.yaml": "services: {a: {build: {context: ., dockerfile: x.conf}, env_file: [{path: x.conf}]}}\n"}},
		"alias":                  {files: map[string]string{"compose.yaml": "x-e: &e [x.conf]\nservices: {a: {env_file: *e}}\n"}},
		"alias in a list":        {files: map[string]string{"compose.yaml": "x-e: &e x.conf\nservices: {a: {env_file: [*e]}}\n"}},
		"merged mapping":         {files: map[string]string{"compose.yaml": "x-e: &e {path: x.conf}\nservices: {a: {env_file: [{<<: *e, required: false}]}}\n"}},
		"include":                {files: map[string]string{"compose.yaml": "include: [sub/more.yaml]\nservices: {}\n", "sub/more.yaml": "secrets: {pw: {file: ../x.conf}}\n"}},
		"include with a folder":  {files: map[string]string{"compose.yaml": "include: [{path: [sub/more.yaml], project_directory: .}]\n", "sub/more.yaml": "secrets: {pw: {file: x.conf}}\n"}},
		"env_file of include":    {files: map[string]string{"compose.yaml": "include: [{path: sub/more.yaml, env_file: x.conf}]\n", "sub/more.yaml": "services: {}\n"}},
		"extends":                {files: map[string]string{"compose.yaml": "services: {a: {extends: {file: sub/base.yaml, service: b}}}\n", "sub/base.yaml": "services: {b: {env_file: ../x.conf}}\n"}},
		"folder is a variable":   {files: map[string]string{"compose.yaml": "services: {a: {env_file: '${CONF_DIR}/x.conf'}}\n"}},
		"only a variable":        {files: map[string]string{"compose.yaml": "services: {a: {env_file: $ENV_FILE}}\n"}},
		"name with a variable":   {files: map[string]string{"compose.yaml": "services: {}\nsecrets: {pw: {file: './${NAME:-x}.conf'}}\n"}},
		"include is a variable":  {files: map[string]string{"compose.yaml": "include: ['${MORE}']\n"}},
		"include from outside":   {files: map[string]string{"compose.yaml": "include: [{path: ../more.yaml, project_directory: .}]\n"}},
		"folder of include":      {files: map[string]string{"compose.yaml": "include: [{path: more.yaml, project_directory: $D}]\n", "more.yaml": "services: {}\n"}},
		"broken Compose file":    {files: map[string]string{"compose.yaml": "services: [\n"}},
		"broken included file":   {files: map[string]string{"compose.yaml": "include: more.yaml\n", "more.yaml": "a: [\n"}},
		"project in a subfolder": {files: map[string]string{"compose.yaml": "services: {}\n", "deploy/app.yaml": "services: {a: {env_file: ../x.conf}}\n"},
			containers: func(d string) []Container {
				return []Container{{Labels: map[string]string{labelDir: d + "/s/deploy", labelFiles: "app.yaml"}}}
			}},
	} {
		files := map[string]string{"s/x.conf": "hunter2\n"}
		for n, x := range c.files {
			files["s/"+n] = x
		}
		dir := tree(t, files)
		var cs []Container
		if c.containers != nil {
			cs = c.containers(dir)
		}
		found := false
		for _, f := range Scan(context.Background(), dir, cs).Stacks[0].Files {
			if f.Path == "x.conf" {
				found = true
				if f.Kind != protocol.FileSecret || f.SHA256 != "" || f.Readable() {
					t.Errorf("%s: %+v", name, f)
				}
			}
		}
		if !found {
			t.Errorf("%s: not listed", name)
		}
		if got, code := Read(context.Background(), dir, protocol.AdoptReadParams{Stack: "s", Paths: []string{"x.conf"}}, cs); code != protocol.ResultFileGone || len(got.Files) != 0 {
			t.Errorf("%s: read %q %+v", name, code, got)
		}
	}
}

// Compose files that include each other end, and many of them leave nothing readable that a
// file not looked at might call a secret.
func TestIncludes(t *testing.T) {
	files := map[string]string{"s/compose.yaml": "include: [a.yaml]\n", "s/a.yaml": "include: [compose.yaml, a.yaml]\n", "s/x.conf": "x\n"}
	if got := list(Scan(context.Background(), tree(t, files), nil).Stacks[0]); got != "compose.yaml:compose a.yaml:compose x.conf:other" {
		t.Errorf("circle: %s", got)
	}
	for i := range 60 {
		files[fmt.Sprintf("s/i%02d.yaml", i)] = fmt.Sprintf("include: [i%02d.yaml]\n", i+1)
	}
	files["s/compose.yaml"] = "include: [i00.yaml]\n"
	if got := list(Scan(context.Background(), tree(t, files), nil).Stacks[0]); !strings.Contains(got, "x.conf:secret!") {
		t.Errorf("many: %s", got)
	}
}

// COMPOSE_FILE in the .env names Compose files; also a folder with no file of Compose's own
// names is a stack then.
func TestComposeFileEnv(t *testing.T) {
	files := map[string]string{
		"s/compose.yaml": "services: {}\n", "s/extra.yaml": "include: [more.yml]\n", "s/more.yml": "services: {}\n",
		"s/prod/app.yml": "services: {}\n", "s/x.conf": "x\n",
		"s/.env":         "PW=secret\nexport COMPOSE_FILE=\"compose.yaml:extra.yaml:./prod/app.yml::\" # comment\n",
		"t/compose.yaml": "services: {}\n",
		"u/app.yaml":     "services: {}\n", "u/.env": "COMPOSE_PATH_SEPARATOR=;\nCOMPOSE_FILE=app.yaml;other.yaml\n", "u/other.yaml": "a: 1\n",
	}
	dir := tree(t, files)
	got := Scan(context.Background(), dir, nil)
	if err := got.Check(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"s": "compose.yaml:compose extra.yaml:compose prod/app.yml:compose more.yml:compose .env:secret! x.conf:other",
		"t": "compose.yaml:compose",
		"u": "app.yaml:compose other.yaml:compose .env:secret!",
	}
	if len(got.Stacks) != len(want) {
		t.Fatalf("stacks: %+v", got.Stacks)
	}
	for _, st := range got.Stacks {
		if have := list(st); have != want[st.Name] {
			t.Errorf("%s: %s, want %s", st.Name, have, want[st.Name])
		}
	}
	// An absolute path into the folder of the stack counts too.
	if err := os.WriteFile(filepath.Join(dir, "s", ".env"), []byte("COMPOSE_FILE="+dir+"/s/prod/app.yml\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, st := range Scan(context.Background(), dir, nil).Stacks {
		if have := " " + list(st) + " "; st.Name == "s" && (!strings.Contains(have, " prod/app.yml:compose ") || !strings.Contains(have, " extra.yaml:other ")) {
			t.Errorf("absolute: %s", have)
		}
	}
}

// What leaves open which files COMPOSE_FILE names makes the scan unclear, so every file but
// Compose files and Dockerfiles is named, not read (security review of the COMPOSE_FILE change).
func TestComposeFileEnvUnclear(t *testing.T) {
	many := strings.Repeat("compose.yaml:", maxEnvFiles+1)
	// Each in a tree of its own: an unclear scan makes the others unclear too.
	kind := func(t *testing.T, dir string) string {
		t.Helper()
		got := Scan(context.Background(), dir, nil)
		if err := got.Check(); err != nil || len(got.Stacks) != 1 {
			t.Fatalf("scan: %v %+v", err, got)
		}
		for _, f := range got.Stacks[0].Files {
			if f.Path == "x.conf" {
				return f.Kind
			}
		}
		return ""
	}
	for stack, env := range map[string]string{
		"git":    "COMPOSE_FILE=compose.yaml:.git/config\n",
		"noyaml": "COMPOSE_FILE=compose.yaml:compose.prod\n",
		"open":   "COMPOSE_FILE=\"compose.yaml:\nb.yaml\"\n",
		"escape": "COMPOSE_FILE=\"compose.yaml\\\"\"\n",
		"many":   "COMPOSE_FILE=" + many + "\n",
		"colon":  "COMPOSE_FILE: compose.yaml:prod.yaml\n",
		"hidden": "COMPOSE_FILE=compose.yaml:prod.yaml\nNOTE=\"\nCOMPOSE_FILE=compose.yaml\n\"\n",
		"single": "COMPOSE_PATH_SEPARATOR='\\'\nCOMPOSE_FILE=compose.yaml\n",
		"after":  "NOTE=\"x\" COMPOSE_FILE=compose.yaml:prod.yaml\n",
		"sepvar": "S=,\nCOMPOSE_PATH_SEPARATOR=${S}\nCOMPOSE_FILE=compose.yaml,prod.yaml\n",
		"nbsp":   "COMPOSE_PATH_SEPARATOR=;\u00a0\nCOMPOSE_FILE=compose.yaml;prod.yaml\n",
		"vtab":   "COMPOSE_PATH_SEPARATOR=\v;\nCOMPOSE_FILE=compose.yaml;prod.yaml\n",
		"tab":    "COMPOSE_FILE=compose.yaml\t#:prod.yaml\n",
		"space":  "COMPOSE_FILE=compose.yaml: compose.yaml\n",
		"gone":   "COMPOSE_FILE=compose.yaml:prod.yaml\n",
		"up":     "COMPOSE_FILE=compose.yaml:../shared.yaml\n",
		"abs":    "COMPOSE_FILE=compose.yaml:/etc/x.yaml\n",
		"var":    "COMPOSE_FILE=compose.yaml:${EXTRA}\n",
		"clear":  "COMPOSE_FILE='compose.yaml' # note\n",
		"cert":   "KEY=\"-----BEGIN\nabc\n\"\n",
	} {
		t.Run(stack, func(t *testing.T) {
			dir := tree(t, map[string]string{stack + "/compose.yaml": "services: {}\n", stack + "/x.conf": "x\n", stack + "/.env": env})
			if want := map[bool]string{true: protocol.FileOther, false: protocol.FileSecret}[stack == "clear" || stack == "cert"]; kind(t, dir) != want {
				t.Errorf("x.conf is %q, want %q", kind(t, dir), want)
			}
		})
	}
	// A .env that the agent cannot read: a link (Compose follows it, the agent does not).
	dir := tree(t, map[string]string{"link/compose.yaml": "services: {}\n", "link/x.conf": "x\n", "shared.env": "COMPOSE_FILE=compose.yaml\n"})
	if err := os.Symlink(filepath.Join(dir, "shared.env"), filepath.Join(dir, "link", ".env")); err != nil {
		t.Skip("no links here:", err)
	}
	if k := kind(t, dir); k != protocol.FileSecret {
		t.Errorf("link: x.conf is %q", k)
	}
}

// The scan names the files Compose starts a stack with, in their order (D-169): those of the
// labels, else those of COMPOSE_FILE, else the first of its own names and of its overrides; not
// the files they include.
func TestStartedCompose(t *testing.T) {
	dir := tree(t, map[string]string{
		"own/compose.yaml": "include: [inc.yaml]\n", "own/docker-compose.yml": "services: {}\n", "own/compose.override.yml": "services: {}\n",
		"own/inc.yaml":     "services: {}\n",
		"env/compose.yaml": "services: {}\n", "env/prod.yaml": "services: {}\n", "env/.env": "COMPOSE_FILE=prod.yaml:compose.yaml\n",
		"run/compose.yaml": "services: {}\n", "run/credentials.yaml": "services: {}\n",
	})
	got := map[string]string{}
	for _, st := range Scan(context.Background(), dir, []Container{
		{Labels: map[string]string{labelDir: dir + "/run", labelFiles: dir + "/run/compose.yaml," + dir + "/run/credentials.yaml"}},
	}).Stacks {
		got[st.Name] = strings.Join(st.Compose, " ")
	}
	want := map[string]string{"own": "compose.yaml compose.override.yml", "env": "prod.yaml compose.yaml", "run": "compose.yaml credentials.yaml"}
	if !maps.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A Compose file named like a password is a secret file that says it is a Compose file; a YAML
// file named so that Compose does not read is none.
func TestSecretCompose(t *testing.T) {
	got := Scan(context.Background(), tree(t, map[string]string{
		"s/compose.yaml": "include: [passwords.yaml]\n", "s/passwords.yaml": "services: {}\n", "s/credentials.yaml": "a: 1\n",
	}), nil)
	if err := got.Check(); err != nil {
		t.Fatal(err)
	}
	compose := map[string]bool{}
	for _, f := range got.Stacks[0].Files {
		if f.Kind == protocol.FileSecret {
			compose[f.Path] = f.Compose
		}
	}
	if len(compose) != 2 || !compose["passwords.yaml"] || compose["credentials.yaml"] {
		t.Errorf("secret files: %v in %s", compose, list(got.Stacks[0]))
	}
}

// In an unclear scan every file but Compose files and Dockerfiles is secret, and one named like
// YAML may be a Compose file that nobody knows: it says so (security review).
func TestSecretComposeUnclear(t *testing.T) {
	got := Scan(context.Background(), tree(t, map[string]string{
		"s/compose.yaml": "services: {}\n", "s/compose.prod.yaml": "services: {}\n", "s/app.conf": "x\n",
		"s/.env": "STAGE=prod\nCOMPOSE_FILE=compose.yaml:compose.${STAGE}.yaml\n",
	}), nil)
	if err := got.Check(); err != nil {
		t.Fatal(err)
	}
	compose := map[string]bool{}
	for _, f := range got.Stacks[0].Files {
		if f.Kind == protocol.FileSecret {
			compose[f.Path] = f.Compose
		}
	}
	if !compose["compose.prod.yaml"] || compose["app.conf"] || compose[".env"] {
		t.Errorf("secret files: %v in %s", compose, list(got.Stacks[0]))
	}
}

func TestDotenv(t *testing.T) {
	v, odd := dotenv([]byte("\ufeffM=1\nA=1\nB = 'x y' \n\n# A=2\n# a \"note\nexport C=z # note\nA=3\r\nE=\"a:b\" # note\nF=\nexport\tL=t\nN=a#b\n"),
		"A", "B", "C", "E", "F", "L", "M", "N")
	if len(odd) != 0 {
		t.Errorf("odd: %v", odd)
	}
	if want := map[string]string{"A": "3", "B": "x y", "C": "z", "E": "a:b", "F": "", "L": "t", "M": "1", "N": "a#b"}; !maps.Equal(v, want) {
		t.Errorf("dotenv: %q", v)
	}
	// Any line of another form makes the keys odd that the .env holds anywhere, also one that a
	// line seems to give to another name.
	for _, line := range []string{
		"COMPOSE_FILE", "COMPOSE_FILE: x.yaml", "H=\"a\\\"b\"", "J='a\\'", "I='a\\b'", "G=\"open", "NOTE=\"x\" COMPOSE_FILE=b.yaml",
		"NOTE=\"x\\\"", "X=a\"b", "X=#a", "X=a\\b", "export\fCOMPOSE_FILE=b.yaml", "1X=2", "X.Y=1", "=1",
		"X=a\u00a0", "X=\u3000a", "X=a\vb", "X=a\t#b", "X=a\rb", "X=a\u0085",
	} {
		_, odd := dotenv([]byte("COMPOSE_FILE=a.yaml\n"+line+"\n"), "COMPOSE_FILE", "COMPOSE_PATH_SEPARATOR")
		if !odd["COMPOSE_FILE"] || odd["COMPOSE_PATH_SEPARATOR"] {
			t.Errorf("%q: odd %v", line, odd)
		}
	}
	// Without the key a line of another form says nothing.
	if _, odd := dotenv([]byte("KEY=\"-----BEGIN\nabc\n\"\n"), "COMPOSE_FILE"); len(odd) != 0 {
		t.Errorf("a value over several lines of another key: %v", odd)
	}
}

// A container that mounts the whole folder of the stack makes everything in it data, except
// what Compose needs.
func TestWholeFolderMounted(t *testing.T) {
	dir := tree(t, map[string]string{"ide/compose.yaml": "services: {a: {build: ., volumes: ['.:/work']}}\n", "ide/Dockerfile": "FROM scratch\n", "ide/notes.txt": "x\n"})
	if got := list(Scan(context.Background(), dir, nil).Stacks[0]); got != "compose.yaml:compose Dockerfile:dockerfile" {
		t.Errorf("files: %s", got)
	}
}

// Threat model A6: many files, stacks and odd names stay within the limits of the protocol.
func TestScanIsBounded(t *testing.T) {
	files := map[string]string{}
	for i := range 30 {
		s := fmt.Sprintf("s%02d", i)
		files[s+"/compose.yaml"] = "services: {}\n"
		for j := range 220 {
			files[fmt.Sprintf("%s/f%03d.txt", s, j)] = "x"
		}
	}
	files["odd/compose.yaml"], files["odd/a\nb.txt"] = "services: {}\n", "x"
	got := Scan(context.Background(), tree(t, files), nil)
	if err := got.Check(); err != nil {
		t.Fatal(err)
	}
	if !got.Truncated || !got.Stacks[len(got.Stacks)-1].Truncated {
		t.Errorf("not marked as cut: %d stacks", len(got.Stacks))
	}
	for _, s := range got.Stacks {
		if strings.Contains(list(s), "\n") {
			t.Error("a control character in a path")
		}
	}
}

func TestSecret(t *testing.T) {
	for p, want := range map[string]bool{
		".env": true, "a/.env.prod": true, "db.env": true, ".env.example": false, "env.txt": false, "tls/server.KEY": true, "server.crt": false,
		".envrc": true, ".env-prod": true, "prod.env.old": true, "server.key.bak~": true, ".env.example.old": false, "wg0.conf": true, "wg.conf": false, ".npmrc": true,
		"db_password.txt": true, "api-key": true, "apikey.json": true, "token": true, "tokenizer.json": false, "passage.md": false, "password.example": false,
		"compose.secrets.yaml": false, "credentials.json": true, "db.env.local": true, "db.env.example": false,
		"compose.env.yaml": false, "prometheus.env.yml": false, "db.env.local.bak": true,
		"id_ed25519": true, "id_ed25519.pub": false, "acme.json": true, "secrets/db": true, "a/secrets/b/c.txt": true, "secrets.md": true, "compose.yaml": false,
	} {
		if Secret(p) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
}

// FuzzScan feeds Compose files and labels of others: nothing outside the folder is offered and
// the answer always has the form of the protocol.
func FuzzScan(f *testing.F) {
	f.Add(shop, "/x/shop", "compose.yaml")
	f.Add("services: {a: {volumes: ['../other/secret.conf:/x', {type: bind, source: ../../etc}], build: {context: .., dockerfile: other/secret.conf}}}", "..", "../other/secret.conf")
	f.Add("&a [*a]", "", "\x00")
	f.Add("services: {a: {build: {dockerfile: /etc/passwd}, env_file: /etc/passwd}}", "/", "/etc/passwd")
	dir := f.TempDir()
	for _, d := range []string{"shop", "other"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o700); err != nil {
			f.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "other/secret.conf"), []byte("CANARY\n"), 0o600); err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, compose, wd, file string) {
		if err := os.WriteFile(filepath.Join(dir, "shop/compose.yaml"), []byte(compose), 0o600); err != nil {
			t.Fatal(err)
		}
		cs := []Container{{Labels: map[string]string{labelDir: wd, labelFiles: file}, Binds: []string{wd, path.Join(dir, "shop", file)}}}
		got := Scan(context.Background(), dir, cs)
		if err := got.Check(); err != nil {
			t.Fatal(err)
		}
		for _, s := range got.Stacks {
			if s.Name != "shop" {
				t.Fatalf("stack %q", s.Name)
			}
			for _, x := range s.Files {
				if x.Path != "compose.yaml" {
					t.Fatalf("file %q", x.Path)
				}
			}
		}
		c, _ := Read(context.Background(), dir, protocol.AdoptReadParams{Stack: "shop", Paths: []string{"compose.yaml", file}}, cs)
		for _, x := range c.Files {
			if strings.Contains(x.Content, "CANARY") && !strings.Contains(compose, "CANARY") {
				t.Fatal("read outside the stack")
			}
		}
	})
}

// Many small binaries are not read again and again: the bytes are bounded, and the list says
// that it is cut.
func TestReadIsBounded(t *testing.T) {
	files := map[string]string{"shop/compose.yaml": "services: {}\n"}
	bin := "\x00" + strings.Repeat("x", protocol.MaxStackFile-1)
	for i := range 100 {
		files[fmt.Sprintf("shop/p%03d.bin", i)] = bin
	}
	dir := tree(t, files)
	root, err := safefs.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	budget := maxComposeRead
	s := newScan(root, dir, "shop", nil, &budget)
	if got := s.files(); len(got) != 1 || !s.truncated || s.read > maxStackRead+protocol.MaxStackFile {
		t.Errorf("%d files, %d bytes, truncated %v", len(got), s.read, s.truncated)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := Scan(ctx, dir, nil); !got.Truncated || len(got.Stacks) != 0 {
		t.Errorf("after the end of the time: %+v", got)
	}
}

func TestOffered(t *testing.T) {
	data := []string{"dynamic", "a/b"}
	for p, want := range map[string]bool{
		"compose.yaml": true, "a/x": true, "dynamic/x.yml": false, "dynamic/sub/x.yml": false, "dynamic.yml": true, "a/b/c": false,
		".env": false, "dump.sql": false, "1/2/3/4/5/6": false,
	} {
		if Offered(p, data) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
	if Offered("x", []string{"."}) {
		t.Error("the whole folder is mounted")
	}
}

// A running project that started a Compose file outside its folder, not named like YAML or
// gone since makes the scan unclear: that file may name files of the folder as secrets.
func TestLabelComposeUnclear(t *testing.T) {
	dir := tree(t, map[string]string{"shop/compose.yaml": "services: {}\n", "shop/x.conf": "x\n"})
	for _, files := range []string{"/etc/shared.yaml", "compose.yaml,stack.conf", "compose.yaml,gone.yaml", "../shared.yaml"} {
		cs := []Container{{Labels: map[string]string{labelDir: dir + "/shop", labelFiles: files}}}
		for _, f := range Scan(context.Background(), dir, cs).Stacks[0].Files {
			if f.Path == "x.conf" && f.Kind != protocol.FileSecret {
				t.Errorf("%s: x.conf is %q", files, f.Kind)
			}
		}
	}
	cs := []Container{{Labels: map[string]string{labelDir: dir + "/shop", labelFiles: "compose.yaml"}}}
	for _, f := range Scan(context.Background(), dir, cs).Stacks[0].Files {
		if f.Path == "x.conf" && f.Kind != protocol.FileOther {
			t.Errorf("clear: x.conf is %q", f.Kind)
		}
	}
}

// kindsOf scans dir and returns the kind of each file as <stack>/<path>, and the scan.
func kindsOf(t *testing.T, dir string, cs []Container) (map[string]string, protocol.StackScan) {
	t.Helper()
	got := Scan(context.Background(), dir, cs)
	if err := got.Check(); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, st := range got.Stacks {
		for _, f := range st.Files {
			kinds[st.Name+"/"+f.Path] = f.Kind
		}
	}
	return kinds, got
}

// A secret that one stack names in the folder of another counts there too, in a scan and in a
// read, also through a file it includes or extends from a third folder, and through
// project_directory; one whose folder is a variable counts by its name in every folder.
func TestForeignSecrets(t *testing.T) {
	dir := tree(t, map[string]string{
		"app/compose.yaml": "services: {a: {image: x, env_file: [../db/db.conf, ../app/own.conf, ../db/data/x.env]}}\nsecrets: {k: {file: /DIR/db/key.txt}}\n",
		"app/own.conf":     "PW=0\n",
		"db/compose.yaml":  "services: {db: {image: x}}\n", "db/db.conf": "PW=1\n", "db/key.txt": "k\n", "db/web.conf": "x\n",
		"db/inc.conf": "PW=3\n", "db/pd.conf": "PW=4\n", "db/data/x.env": "PW=5\n",
		"var/compose.yaml":   "services: {a: {image: x, env_file: ['${CONF}/shared.conf']}}\n",
		"other/compose.yaml": "services: {o: {image: x}}\n", "other/shared.conf": "PW=2\n", "other/x.conf": "x\n",
		"inc/compose.yaml": "include: [../common/base.yaml]\n", "inc/x.conf": "x\n",
		"ext/compose.yaml": "services: {e: {extends: {file: ../common/base.yaml, service: b}}}\n", "ext/x.conf": "x\n",
		"common/base.yaml":    "services: {b: {image: x, env_file: [../db/inc.conf]}}\n",
		"pd/compose.yaml":     "include: [{path: sub/compose.yaml, project_directory: ../db}]\n",
		"pd/sub/compose.yaml": "services: {p: {image: x, env_file: [pd.conf]}}\n",
	})
	b, err := os.ReadFile(filepath.Join(dir, "app", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app", "compose.yaml"), []byte(strings.ReplaceAll(string(b), "/DIR", filepath.ToSlash(dir))), 0o600); err != nil {
		t.Fatal(err)
	}
	data := []Container{{Binds: []string{dir + "/db/data"}}}
	kinds, got := kindsOf(t, dir, data)
	for f, want := range map[string]string{
		"db/db.conf": protocol.FileSecret, "db/key.txt": protocol.FileSecret, "db/web.conf": protocol.FileOther,
		"db/inc.conf": protocol.FileSecret, "db/pd.conf": protocol.FileSecret, "app/own.conf": protocol.FileSecret,
		"other/shared.conf": protocol.FileSecret, "other/x.conf": protocol.FileOther,
		"inc/x.conf": protocol.FileOther, "ext/x.conf": protocol.FileOther, "db/data/x.env": "",
	} {
		if kinds[f] != want {
			t.Errorf("%s is %q, want %q", f, kinds[f], want)
		}
	}
	for _, st := range got.Stacks {
		if st.Unclear {
			t.Errorf("%s: unclear", st.Name)
		}
	}
	for _, p := range []string{"db.conf", "key.txt", "inc.conf", "pd.conf"} {
		if _, code := Read(context.Background(), dir, protocol.AdoptReadParams{Stack: "db", Paths: []string{p}}, data); code != protocol.ResultFileGone {
			t.Errorf("read %s: %q", p, code)
		}
	}
	if c, code := Read(context.Background(), dir, protocol.AdoptReadParams{Stack: "db", Paths: []string{"web.conf"}}, data); code != "" || len(c.Files) != 1 {
		t.Errorf("read web.conf: %q", code)
	}
}

// A Compose file that points where the scan cannot follow makes every stack unclear, with the
// stack that is the cause.
func TestWideUnclear(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		cause string
	}{
		"variable":    {map[string]string{"y/compose.yaml": "services: {a: {image: x, env_file: ['${ENV_FILE:-.env}']}}\n"}, "y"},
		"outside":     {map[string]string{"y/compose.yaml": "include: [/etc/compose.yaml]\n"}, "y"},
		"gone":        {map[string]string{"y/compose.yaml": "include: [../common/none.yaml]\n"}, "y"},
		"link":        {map[string]string{"y/compose.yaml": "include: [shared.yaml]\n", "y/shared.yaml": "-> ../common/base.yaml", "common/base.yaml": "services: {}\n"}, "y"},
		"linked":      {map[string]string{"y/compose.yaml": "-> ../common/base.yaml", "common/base.yaml": "services: {}\n"}, "y"},
		"broken":      {map[string]string{"y/compose.yaml": "services: [\n"}, "y"},
		"projvar":     {map[string]string{"y/compose.yaml": "include: [{path: sub.yaml, project_directory: '${D}'}]\n", "y/sub.yaml": "services: {}\n"}, "y"},
		"namevar":     {map[string]string{"y/compose.yaml": "services: {a: {image: x, env_file: ['../db/${F}.conf']}}\n"}, "y"},
		"envlink":     {map[string]string{"y/compose.yaml": "services: {a: {image: x, env_file: [conf/db.conf]}}\n", "y/conf": "-> real", "y/real/db.conf": "PW=1\n"}, "y"},
		"filelink":    {map[string]string{"y/compose.yaml": "services: {a: {image: x, env_file: [db.conf]}}\n", "y/db.conf": "-> prod.conf", "y/prod.conf": "PW=1\n"}, "y"},
		"foreignlink": {map[string]string{"y/compose.yaml": "services: {a: {image: x, env_file: [../db/link.conf]}}\n", "db/link.conf": "-> web.conf"}, "y"},
		// A folder named ~ in the stack is not the home folder that Compose reads.
		"homeinclude": {map[string]string{"y/compose.yaml": "include: [~/compose/base.yaml]\n", "y/~/compose/base.yaml": "services: {}\n"}, "y"},
		"homeextends": {map[string]string{"y/compose.yaml": "services: {a: {extends: {file: ~user/base.yaml, service: b}}}\n", "y/~user/base.yaml": "services: {b: {image: x}}\n"}, "y"},
		"homeenv":     {map[string]string{"y/compose.yaml": "services: {}\n", "y/.env": "COMPOSE_FILE=~/x.yaml\n", "y/~/x.yaml": "services: {}\n"}, "y"},
		"homeproject": {map[string]string{"y/compose.yaml": "include: [{path: sub.yaml, project_directory: ~/x}]\n", "y/sub.yaml": "services: {}\n"}, "y"},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"db/compose.yaml": "services: {}\n", "db/web.conf": "x\n", "z/compose.yaml": "services: {}\n", "z/x.conf": "x\n"}
			maps.Copy(files, c.files)
			kinds, got := kindsOf(t, tree(t, files), nil)
			if kinds["db/web.conf"] != protocol.FileSecret {
				t.Errorf("db/web.conf is %q", kinds["db/web.conf"])
			}
			if want := map[bool]string{true: protocol.FileSecret, false: protocol.FileOther}[c.cause != ""]; kinds["z/x.conf"] != want {
				t.Errorf("z/x.conf is %q, want %q", kinds["z/x.conf"], want)
			}
			for _, st := range got.Stacks {
				if st.Name == "db" && (!st.Unclear || st.Cause != c.cause) {
					t.Errorf("db: unclear %v, cause %q", st.Unclear, st.Cause)
				}
			}
		})
	}
}

// docker compose --env-file: the file in the label is a secret, also in another stack.
func TestEnvFileLabel(t *testing.T) {
	dir := tree(t, map[string]string{
		"shop/compose.yaml": "services: {}\n", "shop/stack.conf": "PW=1\n", "shop/x.conf": "x\n",
		"db/compose.yaml": "services: {}\n", "db/shared.conf": "PW=2\n",
	})
	cs := []Container{{Labels: map[string]string{labelDir: dir + "/shop", labelFiles: dir + "/shop/compose.yaml",
		labelEnv: dir + "/shop/stack.conf," + dir + "/db/shared.conf,/etc/outside.env"}}}
	kinds := map[string]string{}
	for _, st := range Scan(context.Background(), dir, cs).Stacks {
		for _, f := range st.Files {
			kinds[st.Name+"/"+f.Path] = f.Kind
		}
	}
	for f, want := range map[string]string{"shop/stack.conf": protocol.FileSecret, "db/shared.conf": protocol.FileSecret, "shop/x.conf": protocol.FileOther} {
		if kinds[f] != want {
			t.Errorf("%s is %q, want %q", f, kinds[f], want)
		}
	}
}

// A Compose file that a running project started from the folder of another stack is read from
// there: what it names counts, and the scan stays clear.
func TestLabelComposeElsewhere(t *testing.T) {
	dir := tree(t, map[string]string{
		"shop/compose.yaml": "services: {}\n", "shop/x.conf": "x\n", "shop/app.conf": "PW=1\n",
		"common/compose.yaml": "services: {}\n", "common/shop.yaml": "services: {a: {image: x, env_file: [app.conf]}}\n",
	})
	cs := []Container{{Labels: map[string]string{labelDir: dir + "/shop", labelFiles: dir + "/shop/compose.yaml," + dir + "/common/shop.yaml"}}}
	kinds, got := kindsOf(t, dir, cs)
	if kinds["shop/app.conf"] != protocol.FileSecret || kinds["shop/x.conf"] != protocol.FileOther || kinds["common/shop.yaml"] != protocol.FileOther {
		t.Errorf("kinds: %v", kinds)
	}
	for _, st := range got.Stacks {
		if st.Unclear {
			t.Errorf("%s: unclear", st.Name)
		}
	}
}

// The paths of the files of COMPOSE_FILE start in the folder of its first entry, as Compose's do.
func TestComposeFileEnvBase(t *testing.T) {
	dir := tree(t, map[string]string{
		"y/.env": "COMPOSE_FILE=deploy/compose.yaml:extra.yaml\n", "y/deploy/compose.yaml": "services: {}\n",
		"y/extra.yaml": "services: {a: {image: x, env_file: [db.conf]}}\n", "y/deploy/db.conf": "PW=1\n", "y/x.conf": "x\n",
	})
	kinds, _ := kindsOf(t, dir, nil)
	if kinds["y/deploy/db.conf"] != protocol.FileSecret || kinds["y/x.conf"] != protocol.FileOther {
		t.Errorf("kinds: %v", kinds)
	}
}

// A file of docker compose --env-file that is a link makes the host unclear: the file it leads
// to would be listed under its own name.
func TestEnvFileLabelLink(t *testing.T) {
	dir := tree(t, map[string]string{"shop/compose.yaml": "services: {}\n", "shop/stack.conf": "-> real.conf", "shop/real.conf": "PW=1\n"})
	cs := []Container{{Labels: map[string]string{labelDir: dir + "/shop", labelFiles: dir + "/shop/compose.yaml", labelEnv: dir + "/shop/stack.conf"}}}
	if kinds, _ := kindsOf(t, dir, cs); kinds["shop/real.conf"] != protocol.FileSecret {
		t.Errorf("kinds: %v", kinds)
	}
}

// The Compose files of all folders are read within one budget; past it the host is unclear.
func TestComposeReadBudget(t *testing.T) {
	big := "services: {a: {image: x}}\n#" + strings.Repeat("x", 200<<10) + "\n"
	files := map[string]string{"z/compose.yaml": "services: {}\n", "z/x.conf": "x\n"}
	for i := range maxComposeRead/(200<<10) + 2 {
		files[fmt.Sprintf("s%03d/compose.yaml", i)] = big
	}
	kinds, got := kindsOf(t, tree(t, files), nil)
	if kinds["z/x.conf"] != protocol.FileSecret {
		t.Errorf("z/x.conf is %q", kinds["z/x.conf"])
	}
	if len(got.Stacks) == 0 || !got.Stacks[0].Unclear {
		t.Error("not unclear")
	}
}

// ~ is the home folder of whoever starts Compose, which the agent does not know: a secret there
// counts by its name in every stack, as one whose folder is a variable.
func TestHomePaths(t *testing.T) {
	dir := tree(t, map[string]string{
		"shop/compose.yaml": "services: {a: {image: x, env_file: [~/stacks/shop/db.conf]}}\nsecrets: {k: {file: ~/k.txt}}\n",
		"shop/db.conf":      "PW=1\n", "shop/k.txt": "k\n", "shop/x.conf": "x\n",
		"other/compose.yaml": "services: {}\n", "other/db.conf": "PW=2\n", "other/y.conf": "y\n",
	})
	kinds, got := kindsOf(t, dir, nil)
	for f, want := range map[string]string{
		"shop/db.conf": protocol.FileSecret, "shop/k.txt": protocol.FileSecret, "other/db.conf": protocol.FileSecret,
		"shop/x.conf": protocol.FileOther, "other/y.conf": protocol.FileOther,
	} {
		if kinds[f] != want {
			t.Errorf("%s is %q, want %q", f, kinds[f], want)
		}
	}
	for _, st := range got.Stacks {
		if st.Unclear {
			t.Errorf("%s: unclear", st.Name)
		}
	}
}

// A Compose file at the top of the stacks directory is read like a stack: what it names below,
// directly or through a file it includes, counts in that folder; the scan stays clear. One it
// cannot follow makes every stack unclear, with no stack as the cause.
func TestTopCompose(t *testing.T) {
	files := map[string]string{
		"shop/compose.yaml": "services: {s: {image: x}}\n", "shop/db.conf": "PW=1\n", "shop/key.txt": "k\n",
		"shop/inc.conf": "PW=3\n", "shop/web.conf": "x\n", "shop/data/x.conf": "x\n",
		"db/compose.yaml": "services: {}\n", "db/abs.conf": "PW=4\n", "db/z.conf": "z\n",
	}
	for name, c := range map[string]struct {
		top     map[string]string
		unclear bool
	}{
		"compose": {map[string]string{"compose.yaml": "include: [shop/compose.yaml, common/base.yaml]\n" +
			"services: {b: {image: x, env_file: ./shop/db.conf, volumes: ['./shop/data:/d']}}\nsecrets: {s: {file: shop/key.txt}}\n" +
			"configs: {c: {file: /DIR/db/abs.conf}}\n", "common/base.yaml": "services: {i: {image: x, env_file: [../shop/inc.conf]}}\n"}, false},
		"env": {map[string]string{".env": "COMPOSE_FILE=main.yaml\n", "main.yaml": "services: {b: {image: x, env_file: [shop/db.conf, shop/key.txt, shop/inc.conf]}}\n" +
			"volumes: {}\n", "common/compose.yaml": "services: {}\n"}, false},
		"back":    {map[string]string{"compose.yaml": "services: {b: {image: x, env_file: [../BASE/shop/db.conf, ../BASE/shop/key.txt, ../BASE/shop/inc.conf]}}\n"}, false},
		"link":    {map[string]string{"compose.yaml": "-> shop/compose.yaml"}, true},
		"home":    {map[string]string{"compose.yaml": "include: [~/base.yaml]\n"}, true},
		"broken":  {map[string]string{"docker-compose.yml": "services: [\n"}, true},
		"envlink": {map[string]string{"compose.yaml": "services: {b: {image: x, env_file: [shop/lnk.conf]}}\n", "shop/lnk.conf": "-> web.conf"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			all := maps.Clone(files)
			maps.Copy(all, c.top)
			dir := tree(t, all)
			if b, err := os.ReadFile(filepath.Join(dir, "compose.yaml")); err == nil && strings.ContainsAny(string(b), "/B") {
				text := strings.NewReplacer("/DIR", filepath.ToSlash(dir), "BASE", filepath.Base(dir)).Replace(string(b))
				if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			kinds, got := kindsOf(t, dir, nil)
			for _, f := range []string{"shop/db.conf", "shop/key.txt", "shop/inc.conf"} {
				if kinds[f] != protocol.FileSecret {
					t.Errorf("%s is %q", f, kinds[f])
				}
			}
			if want := map[bool]string{true: protocol.FileSecret, false: protocol.FileOther}[c.unclear]; kinds["shop/web.conf"] != want || kinds["db/z.conf"] != want {
				t.Errorf("web.conf %q, z.conf %q, want %q", kinds["shop/web.conf"], kinds["db/z.conf"], want)
			}
			if name == "compose" && (kinds["shop/data/x.conf"] != "" || kinds["db/abs.conf"] != protocol.FileConfig) {
				t.Errorf("data/x.conf %q, abs.conf %q", kinds["shop/data/x.conf"], kinds["db/abs.conf"])
			}
			for _, st := range got.Stacks {
				if st.Unclear != c.unclear || st.Cause != "" {
					t.Errorf("%s: unclear %v, cause %q", st.Name, st.Unclear, st.Cause)
				}
			}
			if !c.unclear {
				if _, code := Read(context.Background(), dir, protocol.AdoptReadParams{Stack: "shop", Paths: []string{"db.conf"}}, nil); code != protocol.ResultFileGone {
					t.Errorf("read db.conf: %q", code)
				}
			}
		})
	}
}

// A project started at the top of the stacks directory counts like a Compose file there; one
// started elsewhere from a Compose file of the directory makes every stack unclear.
func TestTopProject(t *testing.T) {
	dir := tree(t, map[string]string{
		"main.yaml":         "services: {b: {image: x, env_file: [shop/db.conf]}}\n",
		"shop/compose.yaml": "services: {}\n", "shop/db.conf": "PW=1\n", "shop/web.conf": "x\n",
	})
	at := []Container{{Labels: map[string]string{labelDir: dir, labelFiles: dir + "/main.yaml"}}}
	kinds, got := kindsOf(t, dir, at)
	if kinds["shop/db.conf"] != protocol.FileSecret || kinds["shop/web.conf"] != protocol.FileOther || got.Stacks[0].Unclear {
		t.Errorf("at the top: %v, unclear %v", kinds, got.Stacks[0].Unclear)
	}
	for name, cs := range map[string][]Container{
		"elsewhere": {{Labels: map[string]string{labelDir: "/home/x", labelFiles: dir + "/shop/compose.yaml"}}},
		"top file":  {{Labels: map[string]string{labelDir: "/home/x", labelFiles: dir + "/main.yaml"}}},
	} {
		kinds, got := kindsOf(t, dir, cs)
		if kinds["shop/web.conf"] != protocol.FileSecret || !got.Stacks[0].Unclear || got.Truncated {
			t.Errorf("%s: %v, unclear %v, truncated %v", name, kinds, got.Stacks[0].Unclear, got.Truncated)
		}
	}
}

// build.ssh names keys for the build: they are secrets, whether as "id=path" or as a mapping; an
// id alone is the SSH agent and names no file.
func TestBuildSSH(t *testing.T) {
	dir := tree(t, map[string]string{
		"app/compose.yaml": "services:\n  a: {build: {context: ., ssh: ['default=./deploy_key', other]}}\n  b: {build: {context: ., ssh: {gh: ./gh_key}}}\n",
		"app/deploy_key":   "k\n", "app/gh_key": "k\n", "app/other": "x\n",
	})
	kinds, _ := kindsOf(t, dir, nil)
	for f, want := range map[string]string{"app/deploy_key": protocol.FileSecret, "app/gh_key": protocol.FileSecret, "app/other": protocol.FileOther} {
		if kinds[f] != want {
			t.Errorf("%s is %q, want %q", f, kinds[f], want)
		}
	}
}

// A file at the top of the stacks directory that a stack names (a shared .env) is never listed,
// so it leaves the host clear; a link there does not.
func TestTopFileShared(t *testing.T) {
	files := map[string]string{
		"shop/compose.yaml": "services: {a: {image: x, env_file: [../shared.env]}}\n", "shop/x.conf": "x\n",
		"db/compose.yaml": "services: {}\n", "db/real.env": "PW=1\n",
	}
	for name, c := range map[string]struct {
		shared  string
		unclear bool
	}{"file": {"PW=1\n", false}, "link": {"-> db/real.env", true}} {
		t.Run(name, func(t *testing.T) {
			all := maps.Clone(files)
			all["shared.env"] = c.shared
			kinds, got := kindsOf(t, tree(t, all), nil)
			if want := map[bool]string{true: protocol.FileSecret, false: protocol.FileOther}[c.unclear]; kinds["shop/x.conf"] != want {
				t.Errorf("x.conf is %q, want %q", kinds["shop/x.conf"], want)
			}
			for _, st := range got.Stacks {
				if st.Unclear != c.unclear {
					t.Errorf("%s: unclear %v", st.Name, st.Unclear)
				}
			}
		})
	}
}
