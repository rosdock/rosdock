package stackfiles

import (
	"context"
	"fmt"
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
		{Labels: map[string]string{labelDir: dir + "/shop", labelFiles: dir + "/shop/compose.yaml," + dir + "/shop/extra.yml,/etc/passwd," + dir + "/other/secret.conf"},
			Binds: []string{dir + "/shop/nginx.conf", dir + "/shop/media", "/etc/hosts"}},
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
	read := func(stack string, paths ...string) (protocol.StackContents, string) {
		c, code := Read(dir, protocol.AdoptReadParams{Stack: stack, Paths: paths}, evil)
		if err := c.Check(); err != nil {
			t.Fatal(err)
		}
		return c, code
	}
	if c, code := read("shop", "nginx.conf", "compose.yaml"); code != "" || len(c.Files) != 2 || c.Files[0].Content != "conf\n" || c.Files[1].Content != shop {
		t.Fatalf("read: %q %+v", code, c)
	}
	for _, p := range []string{".env", "data/agent.key", "data/x.conf", "data/x.yaml", "link.conf", "none", "data"} {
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
		"id_ed25519": true, "id_ed25519.pub": false, "acme.json": true, "secrets/db": true, "a/secrets/b/c.txt": true, "secrets.md": false, "compose.yaml": false,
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
		c, _ := Read(dir, protocol.AdoptReadParams{Stack: "shop", Paths: []string{"compose.yaml", file}}, cs)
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
	s := newScan(root, dir, "shop", nil)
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
