package stacks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
)

func sum(s string) string { return strings.Repeat(s, 64) }

func ctr(name, project, dir, state string) protocol.Container {
	c := protocol.Container{Name: name, State: state}
	if project != "" {
		c.Labels = map[string]string{labelProject: project, labelDir: dir}
	}
	return c
}

func folder(name string, files ...string) protocol.StackFolder {
	f := protocol.StackFolder{Name: name}
	for _, x := range files {
		p, s, _ := strings.Cut(x, "=")
		if s != "" {
			s = sum(s)
		}
		f.Files = append(f.Files, protocol.StackFile{Path: p, Kind: protocol.FileOther, SHA256: s})
	}
	return f
}

func show(h Host) string {
	var out []string
	for _, s := range h.Stacks {
		x := fmt.Sprintf("%s:%s:%d/%d", s.Name, s.State, s.Running, s.Containers)
		if s.Outside {
			x += ":outside"
		}
		for _, f := range s.Files {
			x += "," + f.Path + "=" + f.State
		}
		out = append(out, x)
	}
	return strings.Join(out, " ")
}

func files(m map[string]map[string]string) Repo { return Repo{Files: m} }

// Prompt 6.3: the state of a stack from its containers, its folder and the repository.
func TestBuild(t *testing.T) {
	objects := &protocol.StateObjects{Containers: []protocol.Container{
		ctr("shop-web-1", "shop", "/opt/docker/shop", "running"), ctr("shop-db-1", "shop", "/opt/docker/shop/", "exited"),
		ctr("w", "wiki-project", "/opt/docker/wiki", "running"), ctr("far", "shop", "/srv/shop", "running"),
		ctr("deep", "deep", "/opt/docker/a/deep", "running"), ctr("hand", "", "", "running"),
	}}
	scan := &protocol.StackScan{Dir: "/opt/docker", Stacks: []protocol.StackFolder{
		folder("shop", "compose.yaml=a", "conf=b", ".env"), folder("wiki", "compose.yaml=a"), folder("idle", "compose.yaml=a"),
	}}
	repo := map[string]map[string]string{
		"wiki": {"compose.yaml": sum("a")}, "shop": {"compose.yaml": sum("a"), "conf": sum("c"), "gone": sum("d"), ".env": sum("e")}, "new": {"compose.yaml": sum("a")},
	}
	got := Build(Input{Objects: objects, Scan: scan, Repo: files(repo)})
	want := "deep:not-in-repo:1/1:outside idle:not-in-repo:0/0,compose.yaml=only-host new:not-deployed:0/0,compose.yaml=missing " +
		"shop:changed-on-host:1/2,compose.yaml=same,conf=differs,.env=unknown,gone=missing shop:not-in-repo:1/1:outside wiki:in-sync:1/1,compose.yaml=same"
	if s := show(got); s != want {
		t.Errorf("got  %s\nwant %s", s, want)
	}
	if strings.Join(got.NoCompose, ",") != "hand" || got.Stacks[5].Project != "wiki-project" || got.Stacks[4].Dir != "/srv/shop" {
		t.Errorf("%+v", got)
	}

	// Without the files of the host nothing is called changed.
	for _, scan := range []*protocol.StackScan{nil, {Dir: "/opt/docker", Problem: protocol.ScanNoDir}} {
		for _, s := range Build(Input{Objects: objects, Scan: scan, Repo: files(repo)}).Stacks {
			if s.State == ChangedOnHost || s.State == InSync || s.State == NotDeployed {
				t.Errorf("scan %v: %+v", scan, s)
			}
		}
	}
	// A host whose files are not known, such as one with an old agent: the stack stands there
	// once, as not compared, and a second folder of the same name does not take its place.
	for _, scan := range []*protocol.StackScan{nil, {Dir: "/opt/none", Problem: protocol.ScanNoDir}} {
		old := Build(Input{Objects: objects, Scan: scan, Repo: files(map[string]map[string]string{"wiki": {"compose.yaml": sum("a")}, "shop": {"compose.yaml": sum("a")}})})
		s := strings.ReplaceAll(show(old), ":outside", "")
		if s != "deep:not-in-repo:1/1 shop:unknown:1/2,compose.yaml=unknown shop:not-in-repo:1/1 wiki:unknown:1/1,compose.yaml=unknown" {
			t.Errorf("files not known: %s", s)
		}
	}
	// A folder that a container mounts is not searched: its files are not missing. Neither is a
	// binary, nor a stack that a cut list does not reach.
	mounted := folder("proxy", "compose.yaml=a")
	mounted.Data = []string{"dynamic"}
	inRepo := map[string]map[string]string{"proxy": {"compose.yaml": sum("a"), "dynamic/x.yml": sum("b"), "logo.png": ""}, "other": {"compose.yaml": sum("a")}}
	part := Build(Input{Scan: &protocol.StackScan{Dir: "/d", Truncated: true, Stacks: []protocol.StackFolder{mounted}}, Repo: files(inRepo)})
	if s := show(part); s != "other:unknown:0/0,compose.yaml=unknown proxy:in-sync:0/0,compose.yaml=same,dynamic/x.yml=unknown,logo.png=unknown" {
		t.Errorf("not searched: %s", s)
	}
	// Containers run, but their Compose file is gone.
	gone := Build(Input{Objects: objects, Scan: &protocol.StackScan{Dir: "/opt/docker"}, Repo: files(map[string]map[string]string{"wiki": {"compose.yaml": sum("a")}})})
	if s := show(gone); !strings.Contains(s, "wiki:changed-on-host:1/1,compose.yaml=missing") {
		t.Errorf("gone: %s", s)
	}
	// Two folders of one name stay two stacks, whichever comes first.
	for _, dirs := range [][2]string{{"/opt/docker/shop", "/srv/shop"}, {"/srv/shop", "/opt/docker/shop"}} {
		two := Build(Input{Scan: &protocol.StackScan{Dir: "/opt/docker", Problem: protocol.ScanNoDir}, Repo: files(map[string]map[string]string{"shop": {"compose.yaml": sum("a")}}),
			Objects: &protocol.StateObjects{Containers: []protocol.Container{ctr("a", "shop", dirs[0], "running"), ctr("b", "shop", dirs[1], "running")}}})
		if s := show(two); s != "shop:unknown:1/1,compose.yaml=unknown shop:not-in-repo:1/1:outside" {
			t.Errorf("two folders: %s", s)
		}
	}
	cut := folder("shop", "compose.yaml=a")
	cut.Truncated = true
	if s := Build(Input{Scan: &protocol.StackScan{Dir: "/d", Stacks: []protocol.StackFolder{cut}}, Repo: files(map[string]map[string]string{"shop": {"compose.yaml": sum("a"), "z": sum("b")}})}); show(s) != "shop:in-sync:0/0,compose.yaml=same,z=unknown" {
		t.Errorf("cut list: %s", show(s))
	}
}

func TestCache(t *testing.T) {
	reads := 0
	all := map[string]string{
		"nas/shop/compose.yaml": "x", "nas/shop/conf/a": "y", "nas/shop/logo.png": "\x00", "nas/shop/_rosdock.yml": "z", "nas/shop/.rosdockignore": "z", "nas/_rosdock.yml": "z",
		"nas/Bad Name/compose.yaml": "z", "nas2/shop/compose.yaml": "z", "_stacks/shop/compose.yaml": "z",
	}
	fail := false
	c := NewCache(func(_ context.Context, commit string, match func(string) bool) (map[string][]byte, error) {
		reads++
		if fail {
			return nil, errors.New("git")
		}
		out := map[string][]byte{}
		for p, s := range all {
			if match(p) {
				out[p] = []byte(commit + s)
			}
		}
		return out, nil
	})
	get := func(commit string) map[string]map[string]string {
		m, err := c.Get(context.Background(), commit, "nas")
		if err != nil {
			t.Fatal(err)
		}
		return m.Files
	}
	a := get("1")
	if len(a) != 1 || len(a["shop"]) != 3 || a["shop"]["logo.png"] != "" || len(a["shop"]["conf/a"]) != 64 {
		t.Fatalf("%v", a)
	}
	get("1")
	if b := get("2"); reads != 2 || b["shop"]["conf/a"] == a["shop"]["conf/a"] {
		t.Errorf("%d reads", reads)
	}
	if m := get(""); m != nil || reads != 2 {
		t.Error("read without a commit")
	}
	if r, _ := c.Get(context.Background(), "2", "nas"); len(r.Ignore) != 1 || !r.Ignore["shop"].Match("2z") {
		t.Errorf("ignore: %+v", r.Ignore)
	}
	fail = true
	if _, err := c.Get(context.Background(), "3", "nas"); err == nil {
		t.Error("no error")
	}
}

// D-161: a file that rosdock, sops or Git would obey in the repository is not offered.
func TestReserved(t *testing.T) {
	for p, want := range map[string]bool{
		".sops.yaml": true, "conf/.SOPS.yml": true, ".gitattributes": true, "x/.gitmodules": true, ".rosdockignore": true, "_rosdock.yml": true,
		"sops.yaml": false, "compose.yaml": false, ".gitignore": false, ".sops.yaml/a": true, "x/_Rosdock.yml/a": true, ".sops.yaml.": true, ".sops.yaml ": true, "x.sops.yaml": false,
	} {
		if got := Reserved(p); got != want {
			t.Errorf("%s: %v", p, got)
		}
	}
	h := Build(Input{Scan: &protocol.StackScan{Dir: "/d", Stacks: []protocol.StackFolder{folder("shop", "compose.yaml=a", ".sops.yaml=b")}}})
	for _, f := range h.Stacks[0].Files {
		if own := f.Path == ".sops.yaml"; f.Reserved != own || f.Readable == own {
			t.Errorf("%+v", f)
		}
	}
}

// D-161: .rosdockignore names files of the host by path, pattern or folder; what it names is
// neither offered nor compared, unless the repository holds it.
func TestIgnore(t *testing.T) {
	ig := ParseIgnore([]byte("# comment\n\n*.log\r\nbackup/\n./notes.txt\nconf/*.local\n[bad\n\\#hash\n"))
	for p, want := range map[string]bool{
		"a.log": true, "sub/a.log": false, "backup/x/y": true, "backup": true, "notes.txt": true, "conf/a.local": true,
		"conf/deep/a.local": false, "compose.yaml": false, "#hash": true, "[bad": false, "x/notes.txt": false,
	} {
		if got := ig.Match(p); got != want {
			t.Errorf("%s: %v", p, got)
		}
	}
	out := AppendIgnore([]byte("*.log"), []string{"a.log", "my [1].txt", "#x", "conf/app.conf", "foo ", " #y"})
	if string(out) != "*.log\nmy \\[1\\].txt\n\\#x\nconf/app.conf\nfoo\\ \n\\ #y\n" {
		t.Errorf("append: %q", out)
	}
	back := ParseIgnore(out)
	for _, p := range []string{"my [1].txt", "#x", "conf/app.conf", "foo ", " #y"} {
		if !back.Match(p) {
			t.Errorf("appended %s does not match", p)
		}
	}
	if back.Match("foo") || back.Match("#y") {
		t.Error("a space at the end of a name is lost")
	}
	scan := &protocol.StackScan{Dir: "/d", Stacks: []protocol.StackFolder{folder("shop", "compose.yaml=a", "app.log=b", "conf=c")}}
	repo := Repo{Files: map[string]map[string]string{"shop": {"compose.yaml": sum("a"), "conf": sum("x")}}, Ignore: map[string]Ignore{"shop": ParseIgnore([]byte("*.log\nconf\n"))}}
	if s := show(Build(Input{Scan: scan, Repo: repo})); s != "shop:changed-on-host:0/0,compose.yaml=same,app.log=ignored,conf=differs" {
		t.Errorf("build: %s", s)
	}
}
