package compose

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/yamlx"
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
	m, access, err := Parse([]byte(out), "/work/check", "/opt/docker/shop", func(rel string) bool { return rel == "linked" }, nil)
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
		if _, _, err := Parse([]byte(out), "/d", "/d", nil, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, _, err := Parse([]byte(strings.Repeat(" ", maxModel+1)), "/d", "/d", nil, nil); err == nil {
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
		// buildx reads these paths from the container of the agent (D-183)
		"remote dockerfile": build(`{"context":"https://github.com/a/b.git","dockerfile":"/var/lib/rosdock/agent.key"}`),
		"cache upper case":  build(`{"context":"/stacks/web","cache_to":["type=local,DEST=/var/lib/rosdock"]}`),
		"cache space":       build(`{"context":"/stacks/web","cache_from":["type=local, src=/var/lib/rosdock"]}`),
		"cache value space": build(`{"context":"/stacks/web","cache_from":["type=local,src= /var/lib/rosdock"]}`),
		"cache quoted":      build(`{"context":"/stacks/web","cache_from":["type=local,\"src=/var/lib/rosdock\""]}`),
		"cache line":        build(`{"context":"/stacks/web","cache_from":["type=local\nsrc=/var/lib/rosdock"]}`),
		"secret comma":      `{"services":{"a":{"build":{"context":"/stacks/web","secrets":[{"source":"s"}]}}},"secrets":{"s":{"file":"/stacks/web/x,src=/var/lib/rosdock/agent.key"}}}`,
		"secret variable":   `{"services":{"a":{"build":{"context":"/stacks/web","secrets":[{"source":"s"}]}}},"secrets":{"s":{"environment":"A,type=file,src=/var/lib/rosdock/agent.key"}}}`,
		"secret target":     `{"services":{"a":{"build":{"context":"/stacks/web","secrets":[{"source":"s","target":"t,src=/var/lib/rosdock/agent.key"}]}}},"secrets":{"s":{"environment":"A"}}}`,
		"entitlement fs":    build(`{"context":"/stacks/web","entitlements":["fs.read=/var/lib/rosdock"]}`),
		"entitlement write": build(`{"context":"/stacks/web","entitlements":["fs.write=/stacks"]}`),
		"ssh quote":         build(`{"context":"/stacks/web","ssh":["id=\"/stacks/web/k,/root/.ssh/id_rsa\""]}`),
		// Compose sets the variable of a build secret for buildx, which runs git (B2 review)
		"secret PATH":      `{"services":{"a":{"build":{"context":"/stacks/web","secrets":[{"source":"s"}]}}},"secrets":{"s":{"environment":"PATH"}}}`,
		"secret git":       `{"services":{"a":{"build":{"context":"/stacks/web","secrets":[{"source":"s"}]}}},"secrets":{"s":{"environment":"GIT_CONFIG_GLOBAL"}}}`,
		"secret ssh agent": `{"services":{"a":{"build":{"context":"/stacks/web","secrets":[{"source":"s"}]}}},"secrets":{"s":{"environment":"SSH_AUTH_SOCK"}}}`,
		"secret proxy":     `{"services":{"a":{"build":{"context":"/stacks/web","secrets":[{"source":"s"}]}}},"secrets":{"s":{"environment":"https_proxy"}}}`,
		"secret loader":    `{"services":{"a":{"build":{"context":"/stacks/web","secrets":[{"source":"s"}]}}},"secrets":{"s":{"environment":"ld_preload"}}}`,
	} {
		if _, _, err := Parse([]byte(out), "/stacks/web", "/stacks/web", func(rel string) bool { return rel == "linked" }, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	ok := build(`{"context":"/stacks/web","dockerfile":"docker/Dockerfile","additional_contexts":{"x":"oci-layout:///stacks/web/l@sha256:00"},` +
		`"ssh":["default"],"cache_from":["type=registry,ref=x/y","type=local,SRC=/stacks/web/cache"]}`)
	if _, access, err := Parse([]byte(ok), "/stacks/web", "/stacks/web", nil, nil); err != nil || len(access) != 0 {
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
		"a.env":                []byte("A=1\n"),
		"b.env":                []byte("B=1\n"),
		"sub/x.env":            []byte("X=1\n"),
	}
	if _, err := CheckRefs(ok, nil); err != nil {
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
		// Fails closed, follows merges, takes no project_directory and no file the host alone has.
		"merge":           {map[string][]byte{"compose.yaml": []byte("x-b: &b {env_file: ../other/.env}\nservices:\n  a: {<<: *b, image: x}\n")}, nil},
		"merge list":      {map[string][]byte{"compose.yaml": []byte("x-b: &b {env_file: ../o/.env}\nx-c: &c {image: x}\nservices:\n  a: {<<: [*c, *b]}\n")}, nil},
		"merged services": {map[string][]byte{"compose.yaml": []byte("x-s: &s {a: {env_file: ../o/.env}}\nservices: {<<: *s}\n")}, nil},
		"two documents":   {map[string][]byte{"compose.yaml": []byte("services: {}\n---\nservices: {a: {env_file: ../o/.env}}\n")}, nil},
		"too deep":        {map[string][]byte{"compose.yaml": []byte("x-d: " + strings.Repeat("[", 70) + strings.Repeat("]", 70) + "\nservices: {a: {env_file: ../o/.env}}\n")}, nil},
		"no yaml":         {map[string][]byte{"compose.yaml": []byte("services: {a: [\n")}, nil},
		"project dir .": {map[string][]byte{"compose.yaml": []byte("include: [{path: a/b/inc.yaml, project_directory: .}]\n"),
			"a/b/inc.yaml": []byte("services: {i: {env_file: ../../x}}\n"), "x": []byte("X=1\n")}, nil},
		"missing env":     {map[string][]byte{"compose.yaml": []byte("services: {a: {env_file: [{path: only-on-host.env, required: false}]}}\n")}, nil},
		"missing include": {map[string][]byte{"compose.yaml": []byte("include: [other.yaml]\n")}, nil},
		// A tag would hide a key or a path that Compose decodes.
		"binary key": {map[string][]byte{"compose.yaml": []byte("!!binary aW5jbHVkZQ== : [../x.yaml]\n")}, nil},
		"binary env_file": {map[string][]byte{"compose.yaml": []byte("include: [{path: a.yaml, !!binary ZW52X2ZpbGU= : ../o/.env}]\n"),
			"a.yaml": []byte("services: {}\n")}, nil},
		"binary value": {map[string][]byte{"compose.yaml": []byte("services: {a: {env_file: !!binary Li4vby8uZW52}}\n")}, nil},
		"custom tag":   {map[string][]byte{"compose.yaml": []byte("services: {a: !mine {image: x}}\n")}, nil},
	} {
		_, err := CheckRefs(c.files, c.list)
		var re *RefError
		if !errors.As(err, &re) || !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A loop of includes ends, and the files read come back, with the env files of includes
	// and the .env beside an included file that the repository does not hold.
	refs, err := CheckRefs(map[string][]byte{"compose.yaml": []byte("include: [b.yaml, {path: sub/c.yaml, env_file: c.env}, d/d.yaml]\n"),
		"b.yaml": []byte("include: [compose.yaml]\n"), "sub/c.yaml": []byte("services: {}\n"), "c.env": []byte("C=1\n"),
		"d/d.yaml": []byte("services: {}\n"), "d/.env": []byte("D=1\n")}, nil)
	if err != nil || !slices.Equal(refs.Read, []string{"b.yaml", "c.env", "compose.yaml", "d/.env", "d/d.yaml", "sub/c.yaml"}) ||
		!slices.Equal(refs.Absent, []string{".env"}) {
		t.Errorf("loop: %+v %v", refs, err)
	}
	// The tags of Compose itself are taken.
	if _, err := CheckRefs(map[string][]byte{"compose.yaml": []byte("services: {a: {ports: !reset [], image: !override x}}\n")}, nil); err != nil {
		t.Errorf("reset and override: %v", err)
	}
}

// D-183: Compose takes its own settings from the .env; only those for the name, the profiles and
// the files may be there.
func TestCheckEnv(t *testing.T) {
	if err := CheckEnv([]byte("# x\nCOMPOSE_PROJECT_NAME=shop\nCOMPOSE_PROFILES=a\nDB=1\nexport TZ=UTC\nDOCKER_DATA=/srv\n" +
		"COMPOSE_HTTP_TIMEOUT=120\nURL=http://example.com\n")); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"COMPOSE_REMOVE_ORPHANS=true", "export COMPOSE_ENV_FILES=../x/.env", "DOCKER_HOST=tcp://x:2375",
		" compose_bake = true", "BUILDKIT_HOST=tcp://x", "DOCKER_CONFIG=/data", "export\tCOMPOSE_IGNORE_ORPHANS=1",
		`A="x" COMPOSE_REMOVE_ORPHANS=yes`, "A='x' DOCKER_HOST=tcp://x", "COMPOSE_REMOVE_ORPHANS: true", "BUILDX_BUILDER=remote"} {
		if err := CheckEnv([]byte("A=1\n" + env + "\n")); err == nil {
			t.Errorf("%q accepted", env)
		}
	}
}

// D-183, D-176: below a folder that a container may write, a link can appear after the check:
// a bind source there counts as outside, and a build, an env file or a profile there is refused.
// Volumes that are not the stack's own count, as do weakened security options.
func TestParseWritableVolumesSecurity(t *testing.T) {
	out := `{"name": "web", "services": {
    "a": {"volumes": [{"type": "bind", "source": "/stacks/web/data", "target": "/data"},
                      {"type": "bind", "source": "/stacks/web/conf", "target": "/conf", "read_only": true}]},
    "b": {"volumes": [{"type": "bind", "source": "/stacks/web/data/x", "target": "/host"},
                      {"type": "bind", "source": "/stacks/web/conf/y", "target": "/y"},
                      {"type": "bind", "source": "/stacks/web/old/z", "target": "/z"}],
          "env_file": [{"path": "/stacks/web/conf/b.env"}], "label_file": ["/stacks/web/l.txt"]},
    "c": {"volumes": [{"type": "bind", "source": "/stacks/web/data", "target": "/d", "read_only": true},
                      {"type": "volume", "source": "disk", "target": "/disk"}, {"type": "volume", "source": "tmp", "target": "/t"},
                      {"type": "volume", "source": "nas", "target": "/n"}, {"type": "volume", "source": "foreign", "target": "/f"},
                      {"type": "volume", "source": "shared", "target": "/s"}, {"type": "volume", "source": "plugin", "target": "/p"},
                      {"type": "volume", "source": "own", "target": "/o"}],
          "security_opt": ["writable-cgroups=true", "label=type:spc_t", "seccomp=/stacks/web/conf/profile.json", "apparmor=custom", "seccomp=builtin",
                           "apparmor=docker-default", "no-new-privileges:true"]}
  },
  "volumes": {
    "disk": {"name": "web_disk", "driver_opts": {"type": "ext4", "device": "/dev/sda1"}},
    "tmp": {"name": "web_tmp", "driver_opts": {"type": "tmpfs", "device": "tmpfs"}},
    "nas": {"name": "web_nas", "driver_opts": {"type": "nfs", "o": "addr=10.0.0.2", "device": ":/export"}},
    "foreign": {"name": "other_db"},
    "shared": {"name": "certs", "external": true},
    "plugin": {"name": "web_plugin", "driver": "rclone"},
    "own": {"name": "web_own"}
  }}`
	m, access, err := Parse([]byte(out), "/stacks/web", "/stacks/web", nil, []string{"/stacks/web/old", "/elsewhere"})
	if err != nil {
		t.Fatal(err)
	}
	want := []protocol.Access{
		{Service: "b", Kind: protocol.AccessBind, Detail: "/stacks/web/data/x"},
		{Service: "b", Kind: protocol.AccessBind, Detail: "/stacks/web/old/z"},
		{Service: "c", Kind: protocol.AccessSecurity, Detail: "apparmor=custom"},
		{Service: "c", Kind: protocol.AccessSecurity, Detail: "label=type:spc_t"},
		{Service: "c", Kind: protocol.AccessSecurity, Detail: "seccomp=/stacks/web/conf/profile.json"},
		{Service: "c", Kind: protocol.AccessSecurity, Detail: "writable-cgroups=true"},
		{Service: "c", Kind: protocol.AccessVolume, Detail: "certs"},
		{Service: "c", Kind: protocol.AccessVolume, Detail: "other_db"},
		{Service: "c", Kind: protocol.AccessVolume, Detail: "web_disk (type ext4, device /dev/sda1)"},
		{Service: "c", Kind: protocol.AccessVolume, Detail: "web_plugin (driver rclone)"},
	}
	if !slices.Equal(access, want) {
		t.Errorf("access:\n%v\nwant\n%v", access, want)
	}
	if !slices.Equal(m.Writable, []string{"/stacks/web/conf/y", "/stacks/web/data", "/stacks/web/data/x", "/stacks/web/old", "/stacks/web/old/z"}) || !slices.Equal(m.EnvFiles, []string{"conf/b.env", "l.txt"}) {
		t.Errorf("writable %v, env files %v", m.Writable, m.EnvFiles)
	}
	svc := func(s string) string {
		return `{"name": "web", "services": {"a": {"volumes": [{"type": "bind", "source": "/stacks/web/data", "target": "/d"}]}, "b": ` + s + `}}`
	}
	for name, out := range map[string]string{
		"build in writable":   svc(`{"build": {"context": "/stacks/web/data"}}`),
		"dockerfile writable": svc(`{"build": {"context": "/stacks/web", "dockerfile": "data/Dockerfile"}}`),
		"env file writable":   svc(`{"env_file": [{"path": "/stacks/web/data/b.env"}]}`),
		"env file outside":    svc(`{"env_file": [{"path": "/x.env"}]}`),
		"env file sibling":    svc(`{"env_file": [{"path": "/stacks/other/.env"}]}`),
		"label file outside":  svc(`{"label_file": ["/data/agent.json"]}`),
		"profile outside":     svc(`{"security_opt": ["seccomp=/etc/profile.json"]}`),
		"profile writable":    svc(`{"security_opt": ["seccomp:/stacks/web/data/p.json"]}`),
		"profile relative":    svc(`{"security_opt": ["seccomp=p.json"]}`),
		"build old writable":  `{"name": "web", "services": {"b": {"build": {"context": "/stacks/web/old/app"}}}}`,
		"relative device": `{"name": "web", "services": {"b": {"volumes": [{"type": "volume", "source": "rel", "target": "/r"}]}},
			"volumes": {"rel": {"name": "web_rel", "driver_opts": {"o": "bind", "device": "./etc"}}}}`,
	} {
		if _, _, err := Parse([]byte(out), "/stacks/web", "/stacks/web", nil, []string{"/stacks/web/old"}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A file that grows by aliases and merge keys is refused fast: the limits of yamlx count the
// nodes after the aliases are expanded, so the merges that CheckRefs follows stay bounded.
func TestCheckRefsAliasBomb(t *testing.T) {
	var b strings.Builder
	b.WriteString("a0: &a0 {env_file: x.env}\n")
	for i := 1; i < 30; i++ {
		fmt.Fprintf(&b, "a%d: &a%d {<<: [*a%d, *a%d], k%d: [*a%d, *a%d]}\n", i, i, i-1, i-1, i, i-1, i-1)
	}
	b.WriteString("services: {web: {<<: *a29}}\n")
	start := time.Now()
	if _, err := CheckRefs(map[string][]byte{"compose.yaml": []byte(b.String()), "x.env": []byte("X=1\n")}, nil); err == nil || !strings.Contains(err.Error(), yamlx.ErrLimit.Error()) {
		t.Fatalf("alias bomb: %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("alias bomb took %v", d)
	}
}

func FuzzCheckRefs(f *testing.F) {
	f.Add([]byte("include: [a.yaml]\nservices: {a: {extends: {file: b.yaml}}}\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = CheckRefs(map[string][]byte{"compose.yaml": b, "a.yaml": b}, nil)
	})
}

// buildx would run git in every folder of a build; the server image has git (B2 review).
func TestRunnerEnviron(t *testing.T) {
	// environ is the whole environment (execx inherits nothing): every name once, so no value
	// of another can win.
	env := Runner{Config: "/data/run/j/docker", Host: "unix:///var/run/docker.sock"}.environ()
	seen := map[string]bool{}
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if seen[k] {
			t.Errorf("%s twice in %v", k, env)
		}
		seen[k] = true
	}
	for _, want := range []string{"BUILDX_GIT_INFO=0", "BUILDX_GIT_LABELS=0", "DOCKER_CONFIG=/data/run/j/docker", "HOME=/data/run/j/docker",
		"DOCKER_HOST=unix:///var/run/docker.sock"} {
		if !slices.Contains(env, want) {
			t.Errorf("%s missing in %v", want, env)
		}
	}
	ok := `{"services":{"a":{"build":{"context":"/stacks/web","secrets":[{"source":"s"}]}}},"secrets":{"s":{"environment":"NPM_TOKEN"}}}`
	if _, _, err := Parse([]byte(ok), "/stacks/web", "/stacks/web", nil, nil); err != nil {
		t.Errorf("a build secret from an ordinary variable: %v", err)
	}
}
