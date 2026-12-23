package compose

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
)

// D-176: every kind of access to the host is found, in the paths of the host, and a path
// inside the stack counts only while no link is on its way.
func TestParseAccess(t *testing.T) {
	out := `{
  "name": "shop",
  "services": {
    "web": {
      "image": "nginx", "privileged": true, "cap_add": ["net_admin", "CAP_SYS_ADMIN"],
      "devices": [{"source": "/dev/fuse", "target": "/dev/fuse"}, "/dev/kvm:/dev/kvm"],
      "device_cgroup_rules": ["c 1:3 mr"],
      "network_mode": "host", "pid": "container:other", "ipc": "shareable", "uts": "host",
      "security_opt": ["seccomp:unconfined", "no-new-privileges:true", "label=disable", "apparmor=unconfined"],
      "volumes": [
        {"type": "bind", "source": "/work/check/conf/app.conf", "target": "/app.conf"},
        {"type": "bind", "source": "/work/check/linked", "target": "/l"},
        {"type": "bind", "source": "/var/run/docker.sock", "target": "/var/run/docker.sock"},
        {"type": "bind", "source": "/work/other", "target": "/other"},
        {"type": "volume", "source": "media", "target": "/media"},
        {"type": "volume", "source": "data", "target": "/data"},
        {"type": "tmpfs", "target": "/tmp"}
      ],
      "volumes_from": ["db", "container:rosdock-agent", "other:ro"],
      "configs": [{"source": "c"}], "secrets": [{"source": "s"}],
      "environment": {"PASSWORD": "never kept"}
    },
    "db": {"image": "postgres", "build": {"context": "/work/check/db", "dockerfile": "Dockerfile",
      "additional_contexts": {"base": "docker-image://alpine", "web": "service:web", "src": "/work/check/src"},
      "secrets": [{"source": "s"}], "ssh": ["default", "id=/work/check/key"], "cache_from": ["type=local,src=/work/check/cache"]}},
    "gpu": {"image": "cuda", "gpus": [{"count": -1}], "use_api_socket": true, "networks": {"hostnet": null, "default": null},
      "post_start": [{"command": ["true"], "privileged": true}], "pre_stop": [{"command": ["true"]}],
      "build": {"context": "https://github.com/a/b.git", "network": "host", "entitlements": ["security.insecure", "network.host"]}},
    "res": {"image": "x", "deploy": {"resources": {"reservations": {"devices": [{"driver": "nvidia", "count": 1}]}}}}
  },
  "volumes": {
    "media": {"name": "shop_media", "driver": "local", "driver_opts": {"type": "none", "o": "rbind,ro", "device": "/srv/media"}},
    "data": {"name": "shop_data"},
    "ext": {"name": "shared", "external": true}
  },
  "networks": {"proxy": {"name": "proxy", "external": true}, "default": {"name": "shop_default"}, "hostnet": {"name": "host", "external": true}},
  "configs": {"c": {"file": "/etc/hosts"}},
  "secrets": {"s": {"file": "/work/check/secret.txt"}}
}`
	m, access, err := Parse([]byte(out), "/work/check", "/opt/docker/shop", func(rel string) bool { return rel == "linked" })
	if err != nil {
		t.Fatal(err)
	}
	a := func(kind, detail string) protocol.Access {
		return protocol.Access{Service: "web", Kind: kind, Detail: detail}
	}
	want := []protocol.Access{
		a(protocol.AccessBind, "/etc/hosts"),
		a(protocol.AccessBind, "/opt/docker/other"),
		a(protocol.AccessBind, "/opt/docker/shop/linked"),
		a(protocol.AccessBind, "/srv/media"),
		a(protocol.AccessBind, "/var/run/docker.sock"),
		a(protocol.AccessCapability, "NET_ADMIN"),
		a(protocol.AccessCapability, "SYS_ADMIN"),
		a(protocol.AccessDevice, "/dev/fuse"),
		a(protocol.AccessDevice, "/dev/kvm"),
		a(protocol.AccessDevice, "c 1:3 mr"),
		a(protocol.AccessNamespace, "network_mode=host"),
		a(protocol.AccessNamespace, "pid=container:other"),
		a(protocol.AccessNamespace, "uts=host"),
		{Service: "web", Kind: protocol.AccessPrivileged},
		a(protocol.AccessSecurity, "apparmor=unconfined"),
		a(protocol.AccessSecurity, "label=disable"),
		a(protocol.AccessSecurity, "seccomp:unconfined"),
		a(protocol.AccessFrom, "other:ro"),
		a(protocol.AccessFrom, "rosdock-agent"),
		{Service: "gpu", Kind: protocol.AccessBind, Detail: "/var/run/docker.sock"},
		{Service: "gpu", Kind: protocol.AccessDevice, Detail: "gpus"},
		{Service: "gpu", Kind: protocol.AccessNamespace, Detail: "build.network=host"},
		{Service: "gpu", Kind: protocol.AccessNamespace, Detail: "network_mode=host"},
		{Service: "gpu", Kind: protocol.AccessPrivileged},
		{Service: "gpu", Kind: protocol.AccessSecurity, Detail: "build.entitlement=network.host"},
		{Service: "res", Kind: protocol.AccessDevice, Detail: "gpus"},
	}
	slices.SortFunc(want, protocol.CompareAccess)
	if !slices.Equal(access, want) {
		t.Errorf("access:\n%v\nwant\n%v", access, want)
	}
	if m.Name != "shop" || !slices.Equal(m.ExternalNetworks, []string{"host", "proxy"}) || !slices.Equal(m.ExternalVolumes, []string{"shared"}) ||
		!m.Services["db"].Build || m.Services["web"].Build {
		t.Errorf("model %+v", m)
	}
	mounts := m.Services["web"].Mounts
	if !slices.Contains(mounts, "/opt/docker/shop/conf/app.conf") || !slices.Contains(mounts, "/opt/docker/shop/secret.txt") ||
		slices.ContainsFunc(mounts, func(s string) bool { return strings.HasPrefix(s, "/work/check") }) {
		t.Errorf("mounts %v", mounts)
	}
}

func TestParseRefuses(t *testing.T) {
	for name, out := range map[string]string{
		"json":    `{"services":`,
		"service": `{"services":{"a b":{}}}`,
		"detail":  `{"services":{"web":{"cap_add":["a\nb"]}}}`,
	} {
		if _, _, err := Parse([]byte(out), "/d", "/d", nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, _, err := Parse([]byte(strings.Repeat(" ", maxModel+1)), "/d", "/d", nil); err == nil {
		t.Error("a huge output was read")
	}
}

// D-183: Compose runs a provider's program and reads the paths of a build in the container of
// the agent, so a provider and a build from outside the stack are refused, not confirmed.
func TestParseRefusesBuildsAndProviders(t *testing.T) {
	build := func(b string) string { return `{"services":{"a":{"build":` + b + `}}}` }
	for name, out := range map[string]string{
		"provider":       `{"services":{"p":{"provider":{"type":"sh","options":{"x":["y"]}}}}}`,
		"context":        build(`{"context":"/var/lib/rosdock"}`),
		"parent context": build(`{"context":"/stacks"}`),
		"sibling":        build(`{"context":"/stacks/other"}`),
		"dockerfile":     build(`{"context":"/stacks/web","dockerfile":"/etc/x/Dockerfile"}`),
		"dockerfile up":  build(`{"context":"/stacks/web","dockerfile":"../../etc/Dockerfile"}`),
		"additional":     build(`{"context":"/stacks/web","additional_contexts":{"x":"/srv"}}`),
		"oci layout":     build(`{"context":"/stacks/web","additional_contexts":{"x":"oci-layout:///srv/layout@sha256:00"}}`),
		"unknown form":   build(`{"context":"web"}`),
		"ssh key":        build(`{"context":"/stacks/web","ssh":["id=/stacks/web/k,/root/.ssh/id_rsa"]}`),
		"cache":          build(`{"context":"/stacks/web","cache_to":["type=local,dest=/var/lib/rosdock"]}`),
		"link":           build(`{"context":"/stacks/web/linked"}`),
		"secret":         `{"services":{"a":{"build":{"context":"/stacks/web","secrets":[{"source":"s"}]}}},"secrets":{"s":{"file":"/etc/shadow"}}}`,
	} {
		if _, _, err := Parse([]byte(out), "/stacks/web", "/stacks/web", func(rel string) bool { return rel == "linked" }); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	ok := build(`{"context":"/stacks/web","dockerfile":"docker/Dockerfile","additional_contexts":{"x":"oci-layout:///stacks/web/l@sha256:00"},` +
		`"ssh":["default"],"cache_from":["type=registry,ref=x/y"]}`)
	if _, access, err := Parse([]byte(ok), "/stacks/web", "/stacks/web", nil); err != nil || len(access) != 0 {
		t.Errorf("a build inside the stack: %v %v", access, err)
	}
}

// D-183: include, extends, env_file and label_file stay inside the stack, and no address
// reaches Compose, which would fetch it.
func TestCheckRefs(t *testing.T) {
	ok := map[string][]byte{
		"compose.yaml":         []byte("include:\n  - sub/compose.yaml\n  - path: [extra.yaml]\n    env_file: sub/x.env\nservices:\n  web:\n    extends: {file: base.yaml, service: b}\n    env_file: [a.env, {path: b.env, required: false}]\n"),
		"sub/compose.yaml":     []byte("services:\n  s:\n    env_file: ../a.env\n"),
		"extra.yaml":           []byte("services: {}\n"),
		"base.yaml":            []byte("services: {b: {image: x}}\n"),
		"compose.override.yml": []byte("services: {}\n"),
	}
	if err := CheckRefs(ok, nil); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		files map[string][]byte
		list  []string
	}{
		"url":          {map[string][]byte{"compose.yaml": []byte("include: [https://example.com/c.yaml]\n")}, nil},
		"git":          {map[string][]byte{"compose.yaml": []byte("include: [git@github.com:a/b.git]\n")}, nil},
		"oci":          {map[string][]byte{"compose.yaml": []byte("include: [\"oci://docker.io/a/b:1\"]\n")}, nil},
		"parent":       {map[string][]byte{"compose.yaml": []byte("include: [../x/compose.yaml]\n")}, nil},
		"absolute":     {map[string][]byte{"compose.yaml": []byte("services: {a: {extends: {file: /etc/c.yaml, service: a}}}\n")}, nil},
		"variable":     {map[string][]byte{"compose.yaml": []byte("services: {a: {env_file: \"${HOME}/x.env\"}}\n")}, nil},
		"home":         {map[string][]byte{"compose.yaml": []byte("services: {a: {label_file: ~/labels}}\n")}, nil},
		"nested":       {map[string][]byte{"compose.yaml": []byte("include: [sub/c.yaml]\n"), "sub/c.yaml": []byte("include: [../../x.yaml]\n")}, nil},
		"project dir":  {map[string][]byte{"compose.yaml": []byte("include: [{path: c.yaml, project_directory: ..}]\n")}, nil},
		"include env":  {map[string][]byte{"compose.yaml": []byte("include: [{path: c.yaml, env_file: /etc/x.env}]\n")}, nil},
		"by the list":  {map[string][]byte{"mine.yaml": []byte("include: [http://x/c.yaml]\n")}, []string{"mine.yaml"}},
		"alias":        {map[string][]byte{"compose.yaml": []byte("x: &u https://example.com/c.yaml\ninclude: [*u]\n")}, nil},
		"mapping path": {map[string][]byte{"compose.yaml": []byte("services: {a: {env_file: [{path: /root/.env}]}}\n")}, nil},
	} {
		err := CheckRefs(c.files, c.list)
		var re *RefError
		if !errors.As(err, &re) || !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A file that is no YAML is left to Compose; a loop of includes ends.
	if err := CheckRefs(map[string][]byte{"compose.yaml": []byte("::: no yaml")}, nil); err != nil {
		t.Errorf("no YAML: %v", err)
	}
	if err := CheckRefs(map[string][]byte{"compose.yaml": []byte("include: [b.yaml]\n"), "b.yaml": []byte("include: [compose.yaml]\n")}, nil); err != nil {
		t.Errorf("loop: %v", err)
	}
}

func FuzzCheckRefs(f *testing.F) {
	f.Add([]byte("include: [a.yaml]\nservices: {a: {extends: {file: b.yaml}}}\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		_ = CheckRefs(map[string][]byte{"compose.yaml": b, "a.yaml": b}, nil)
	})
}
