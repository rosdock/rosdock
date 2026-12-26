package api

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/imageupd"
	"github.com/rosdock/rosdock/internal/server/store"
	"github.com/rosdock/rosdock/internal/server/updates"
)

const canary = "canary password 7f3a9c1e"

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func load(t *testing.T, env []string, files map[string]string) *config.Config {
	t.Helper()
	cfg, err := config.Load(config.Server, append([]string{"ROSDOCK_CORE_HOST_NAME=rosdock.example.org", "ROSDOCK_HTTP_UI_URL=https://rosdock.example.com"}, env...),
		func(name string) ([]byte, error) { return []byte(files[name]), nil })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func settings(t *testing.T, cfg *config.Config) (SettingsPage, string) {
	t.Helper()
	w := httptest.NewRecorder()
	Settings(cfg)(w, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	var p SettingsPage
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p, w.Body.String()
}

func find(p SettingsPage, name string) Setting {
	for _, s := range p.Settings {
		if s.Name == name {
			return s
		}
	}
	return Setting{}
}

// M-SEC-01 for the settings: secrets only as ***, from the environment and from a file.
func TestSettings(t *testing.T) {
	// The TOTP secret of RFC 6238, appendix B, encoded at run time (gitleaks, see .gitleaksignore).
	totp := base32.StdEncoding.EncodeToString([]byte("12345678901234567890"))
	p, body := settings(t, load(t, []string{"ROSDOCK_AUTH_PASSWORD=" + canary, "ROSDOCK_AUTH_TOTP_SECRET=" + totp,
		"ROSDOCK_LOG_LEVEL=debug"}, nil))
	if strings.Contains(body, canary) || strings.Contains(body, totp[:16]) {
		t.Fatal("a secret is in the answer")
	}
	if s := find(p, config.AuthPassword); s.Value != "***" || s.Source != "env" || !s.Secret {
		t.Errorf("password: %+v", s)
	}
	if s := find(p, config.AuthPasswordHash); s.Value != "" || s.Source != "unset" {
		t.Errorf("unset hash: %+v", s)
	}
	if s := find(p, config.AuditRetentionDays); s.Value != "7" || s.Source != "default" || s.Description["en"] == "" || s.Description["de"] == "" {
		t.Errorf("retention: %+v", s)
	}
	if s := find(p, config.HTTPUIURL); s.Value != "https://rosdock.example.com" || s.Source != "env" {
		t.Errorf("UI URL: %+v", s)
	}
	if !p.Debug {
		t.Error("debug not reported")
	}
	var codes []string
	for _, n := range p.Notices {
		codes = append(codes, n.Code+":"+n.Params["name"])
	}
	if strings.Join(codes, ",") != "config.secret_direct:ROSDOCK_AUTH_PASSWORD,config.secret_direct:ROSDOCK_AUTH_TOTP_SECRET" {
		t.Errorf("notices: %v", codes)
	}

	p, body = settings(t, load(t, []string{"ROSDOCK_AUTH_PASSWORD_FILE=/run/secrets/pw"}, map[string]string{"/run/secrets/pw": canary}))
	if s := find(p, config.AuthPassword); s.Value != "***" || s.Source != "file" || strings.Contains(body, canary) {
		t.Errorf("password from file: %+v", s)
	}
	if p.Debug || len(p.Notices) != 0 {
		t.Errorf("debug %v, notices %v", p.Debug, p.Notices)
	}
}

func TestAudit(t *testing.T) {
	// A directory below t.TempDir: rosdock creates it with 0700. t.TempDir itself has 0777 minus
	// the umask, which a runner with umask 0 leaves open to everyone (refused by the store).
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "data"), quiet())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	al := audit.New(db, quiet())
	for i := range 5 {
		lv, code := audit.Info, audit.LoginSucceeded
		if i%2 == 1 {
			lv, code = audit.Warn, audit.LoginFailed
		}
		params := map[string]string{"ip": "192.0.2.1"}
		if code == audit.LoginFailed {
			params["factor"] = "password"
		}
		if err := al.Record(context.Background(), audit.Entry{Level: lv, Code: code, Actor: audit.ActorUser, Result: audit.OK, Params: params}); err != nil {
			t.Fatal(err)
		}
	}
	h := Audit(al, quiet())
	get := func(q string) (*httptest.ResponseRecorder, AuditPage) {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest(http.MethodGet, "/api/audit?"+q, nil))
		var p AuditPage
		_ = json.Unmarshal(w.Body.Bytes(), &p)
		return w, p
	}
	if w, p := get(""); w.Code != 200 || len(p.Entries) != 5 || p.Next != "" {
		t.Errorf("all: %d %d %q", w.Code, len(p.Entries), p.Next)
	}
	w, p := get("limit=2&level=info")
	if w.Code != 200 || len(p.Entries) != 2 || p.Next == "" || p.Entries[0].Code != audit.LoginSucceeded {
		t.Fatalf("page 1: %d %+v", w.Code, p)
	}
	if _, p2 := get("limit=2&level=info&before=" + p.Next); len(p2.Entries) != 1 || p2.Next != "" {
		t.Errorf("page 2: %+v", p2)
	}
	if _, p := get("code=auth.login.failed&actor=rosdock-user"); len(p.Entries) != 2 {
		t.Errorf("code filter: %d", len(p.Entries))
	}
	if _, p := get("code=auth.&from=" + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)); len(p.Entries) != 5 {
		t.Errorf("prefix and from: %d", len(p.Entries))
	}
	if w, p := get("actor=nobody"); w.Code != 200 || p.Entries == nil || len(p.Entries) != 0 {
		t.Errorf("empty result: %d %s", w.Code, w.Body)
	}
	for _, q := range []string{"limit=0", "limit=201", "limit=x", "level=fatal", "code=auth%25", "code=AUTH", "before=x",
		"from=yesterday", "to=2026-13-01T00:00:00Z", "sort=time", "actor=a&actor=b", "actor=" + strings.Repeat("a", 257)} {
		if w, _ := get(q); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), CodeFilterInvalid) {
			t.Errorf("%s: %d %s", q, w.Code, w.Body)
		}
	}
}

// FuzzAudit sends any query to GET /api/audit, down to the database: the answer is 200 with
// at most audit.MaxLimit entries or 400, never an error of the database (prompt 10).
func FuzzAudit(f *testing.F) {
	db, err := store.Open(context.Background(), filepath.Join(f.TempDir(), "data"), quiet())
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { _ = db.Close() })
	al := audit.New(db, quiet())
	if err := al.Record(context.Background(), audit.Entry{Level: audit.Info, Code: audit.LoginSucceeded, Actor: audit.ActorUser,
		Result: audit.OK, Params: map[string]string{"ip": "192.0.2.1"}}); err != nil {
		f.Fatal(err)
	}
	h := Audit(al, quiet())
	for _, q := range []string{"", "limit=2&level=info,warn", "code=auth.&from=2026-12-12T00:00:00Z", "before=01936b2e-1c00-7000-8000-000000000000",
		"actor=a%27%20OR%201%3D1--", "code=auth_%25.", "level=info,,error&to=2026-12-12T12:00:00.123456789%2B01:00", "limit=200&stack=%00"} {
		f.Add(q)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		r := httptest.NewRequest(http.MethodGet, "/api/audit", nil)
		r.URL.RawQuery = raw
		w := httptest.NewRecorder()
		h(w, r)
		switch w.Code {
		case http.StatusOK:
			var p AuditPage
			if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || len(p.Entries) > audit.MaxLimit {
				t.Fatalf("%q: %v, %d entries", raw, err, len(p.Entries))
			}
		case http.StatusBadRequest:
		default:
			t.Fatalf("%q: %d %s", raw, w.Code, w.Body)
		}
	})
}

// D-129, R-4: the command to copy names the folder of a stack between single quotes; a
// folder from the labels of an agent that could leave the quotes or the line gets none.
func TestUpdateCommand(t *testing.T) {
	for _, d := range []string{"/opt/stacks/nextcloud", "/srv/a b/c && rm -rf ~", "/x;$(id)`id`"} {
		if !safeDir(d) {
			t.Errorf("safeDir(%q) = false", d)
		}
		want := "cd '" + d + "' && docker compose pull --ignore-buildable && docker compose build --pull --no-cache && docker compose up -d"
		if got := updateCommand(d); got != want {
			t.Errorf("updateCommand(%q) = %q", d, got)
		}
	}
	for _, d := range []string{"", "relative/dir", "/a'b", "/a\nrm -rf /", "/a\x00b", "/a\rb", "/" + strings.Repeat("a", 512)} {
		if safeDir(d) {
			t.Errorf("safeDir(%q) = true", d)
		}
	}
}

// D-141, R-4: the command for one container names its service after the folder; a name that
// Compose would not accept (and that could leave the command) gets no command.
func TestServiceCommand(t *testing.T) {
	want := "cd '/opt/web' && docker compose pull --ignore-buildable app && docker compose build --pull --no-cache app && docker compose up -d --no-deps app"
	if got := serviceCommand("/opt/web", "app"); got != want {
		t.Errorf("serviceCommand = %q", got)
	}
	for _, ok := range []string{"app", "web_1", "db.main", "A-b"} {
		if !safeService(ok) {
			t.Errorf("safeService(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "-x", "a b", "a;id", "a&&b", "a'b", "a\nb", "$(id)", strings.Repeat("a", 129)} {
		if safeService(bad) {
			t.Errorf("safeService(%q) = true", bad)
		}
	}
}

// D-141: a rule on the server weighs more than the label of a container; a stack with a
// rule of its own gives its containers no command beyond rules; the fixed Compose command
// comes last.
func TestUpdateCommands(t *testing.T) {
	compose := map[string]string{"com.docker.compose.project": "immich", "com.docker.compose.project.working_dir": "/opt/immich",
		"com.docker.compose.service": "server"}
	withLabel := map[string]string{"rosdock.update.command": "./update.sh"}
	for k, v := range compose {
		withLabel[k] = v
	}
	none := []imageupd.CommandRule(nil)
	stackRule := []imageupd.CommandRule{{Host: "h1", Stack: "immich", Command: "ansible-playbook immich.yml"}}
	imageRule := []imageupd.CommandRule{{Image: "ghcr.io/immich-app/*", Command: "ssh h1 ./immich.sh"}}
	for _, c := range []struct {
		name      string
		rules     []imageupd.CommandRule
		labels    map[string]string
		cmd, from string
	}{
		{"compose", none, compose, serviceCommand("/opt/immich", "server"), ""},
		{"label before compose", none, withLabel, "./update.sh", "label"},
		{"image rule before label", imageRule, withLabel, "ssh h1 ./immich.sh", "rule"},
		{"stack rule hides label and compose", stackRule, withLabel, "", ""},
		{"loose container without anything", none, map[string]string{}, "", ""},
		{"loose container with label", none, map[string]string{"rosdock.update.command": "./x"}, "./x", "label"},
	} {
		cmd, from := containerCommand(c.rules, "h1", "immich-server", "ghcr.io/immich-app/immich-server:v2", c.labels)
		if cmd != c.cmd || from != c.from {
			t.Errorf("%s: %q (%s), want %q (%s)", c.name, cmd, from, c.cmd, c.from)
		}
	}
	if cmd, from := stackCommand(stackRule, "h1", "immich", "C:\\Docker\\immich"); cmd != "ansible-playbook immich.yml" || from != "rule" {
		t.Errorf("stack rule: %q (%s)", cmd, from)
	}
	if cmd, from := stackCommand(stackRule, "h2", "immich", "/opt/immich"); cmd != updateCommand("/opt/immich") || from != "" {
		t.Errorf("other host: %q (%s)", cmd, from)
	}
	// D-145: the command of a host for each of its stacks, after a rule for the stack.
	every := append([]imageupd.CommandRule{{Host: "h1", EveryStack: true, Command: "./update.sh {stack}"}}, stackRule...)
	if cmd, from := stackCommand(every, "h1", "web", "/opt/web"); cmd != "./update.sh web" || from != "host" {
		t.Errorf("command of the host: %q (%s)", cmd, from)
	}
	if cmd, from := stackCommand(every, "h1", "immich", "/opt/immich"); cmd != "ansible-playbook immich.yml" || from != "rule" {
		t.Errorf("rule before the command of the host: %q (%s)", cmd, from)
	}
	if cmd, from := stackCommand(every, "h2", "web", "/opt/web"); cmd != updateCommand("/opt/web") || from != "" {
		t.Errorf("command of another host: %q (%s)", cmd, from)
	}
	if cmd, _ := stackCommand(every, "h1", "web$(id)", "/opt/web"); strings.Contains(cmd, "$(id)") {
		t.Errorf("a name Compose does not accept: %q", cmd)
	}
	if cmd, _ := containerCommand(every, "h1", "loose", "nginx:1", nil); cmd != "" {
		t.Errorf("a container outside a stack: %q", cmd)
	}
	if cmd, _ := stackCommand(none, "h1", "immich", "C:\\Docker\\immich"); cmd != "" {
		t.Errorf("unknown folder: %q", cmd)
	}
}

// D-145: with an ssh address of the host the fixed Compose command runs over it; a command of
// one's own stays as written, and so does everything without an address.
func TestOverSSH(t *testing.T) {
	cmd := updateCommand("/opt/web")
	for _, c := range []struct{ address, cmd, from, want string }{
		{"root@192.168.9.1", cmd, "", `ssh root@192.168.9.1 "` + cmd + `"`},
		{"root@192.168.9.1", "./x", "rule", "./x"},
		{"root@192.168.9.1", "./x", "label", "./x"},
		{"root@192.168.9.1", "", "", ""},
		// The folder comes from a label: nothing of it may run on the computer of the person.
		{"root@192.168.9.1", updateCommand("/opt/$(id)&x"), "", updateCommand("/opt/$(id)&x")},
		{"", cmd, "", cmd},
	} {
		got, there := overSSH(c.address, c.cmd, c.from)
		if got != c.want || (there == "") != (got == c.cmd) || there != "" && there != c.cmd {
			t.Errorf("%+v: %q, there %q", c, got, there)
		}
	}
}

// D-142: one command per stack for an image, with all services that use it; a command of
// one's own once; a stack with a rule of its own only as a whole; nothing without a command.
func TestImageCommands(t *testing.T) {
	n := func(host, project, name, service string) needed {
		return needed{host: host, project: project, name: name, dir: "/opt/" + project, service: service,
			cmd: serviceCommand("/opt/"+project, service)}
	}
	own := func(name, cmd, from string) needed { return needed{host: "h1", name: name, cmd: cmd, from: from} }
	got := imageCommands([]needed{
		n("h2", "n8n", "n8n", "n8n"), n("h1", "n8n", "n8n-worker", "worker"), n("h1", "n8n", "n8n", "n8n"),
		n("h1", "n8n", "n8n-worker-2", "worker"), // the same service twice (scaled)
		own("loose-b", "./x", "label"), own("loose-a", "./x", "label"), own("loose-c", "", ""),
		{host: "h1", project: "immich", name: "immich-server", stack: "ansible-playbook immich.yml", stackFrom: "rule"},
	})
	want := []ImageCommand{
		{Host: "h1", Project: "immich", Containers: []string{"immich-server"}, Command: "ansible-playbook immich.yml", CommandFrom: "rule", Stack: true},
		{Host: "h1", Project: "n8n", Containers: []string{"n8n", "n8n-worker", "n8n-worker-2"}, Command: serviceCommand("/opt/n8n", "n8n", "worker")},
		{Host: "h1", Containers: []string{"loose-a", "loose-b"}, Command: "./x", CommandFrom: "label"},
		{Host: "h2", Project: "n8n", Containers: []string{"n8n"}, Command: serviceCommand("/opt/n8n", "n8n")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if c := serviceCommand("/opt/n8n", "n8n", "worker"); !strings.HasSuffix(c, "up -d --no-deps n8n worker") {
		t.Errorf("serviceCommand = %q", c)
	}
}

// D-142: in the stack view every container of an image gets the command for all of them in
// its stack, the other stacks and images stay out of it.
func TestCommandsByContainer(t *testing.T) {
	c := func(id, project, service, image string) protocol.Container {
		return protocol.Container{ID: id, Name: id, Image: image, Labels: map[string]string{"com.docker.compose.project": project,
			"com.docker.compose.project.working_dir": "/opt/" + project, "com.docker.compose.service": service}}
	}
	h := updates.HostImages{Name: "h1", Containers: []protocol.Container{c("a", "n8n", "n8n", "n8n:1"), c("b", "n8n", "worker", "n8n:1"),
		c("c", "n8n", "db", "postgres:17"), c("d", "other", "n8n", "n8n:1"), c("e", "immich", "server", "immich:2"), c("f", "n8n", "old", "n8n:1")}}
	upd := imageupd.Status{State: imageupd.StateUpdate}
	st := map[string]imageupd.Status{"a": upd, "b": {State: imageupd.StateMoved}, "c": upd, "d": upd, "e": upd, "f": {State: imageupd.StateOK}}
	got := commandsByContainer([]imageupd.CommandRule{{Stack: "immich", Command: "./immich.sh"}}, h, st)
	for id, want := range map[string]string{"a": serviceCommand("/opt/n8n", "n8n", "worker"), "b": serviceCommand("/opt/n8n", "n8n", "worker"),
		"c": serviceCommand("/opt/n8n", "db"), "d": serviceCommand("/opt/other", "n8n"), "e": "", "f": ""} {
		if got[id].Command != want {
			t.Errorf("%s: %q, want %q", id, got[id].Command, want)
		}
	}
	if !slices.Equal(got["a"].Containers, []string{"a", "b"}) {
		t.Errorf("a: for %v", got["a"].Containers)
	}
}

// D-142: the stacks of a host with all their containers, those outside a stack last.
func TestStackCounts(t *testing.T) {
	c := func(project, state string) protocol.Container {
		return protocol.Container{State: state, Labels: map[string]string{"com.docker.compose.project": project}}
	}
	got := stackCounts([]protocol.Container{{State: "running"}, c("web", "running"), c("ai", "running"), c("ai", "exited")})
	want := []StackCount{{"ai", 2, 1}, {"web", 1, 1}, {"", 1, 1}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// D-141: "no update for a long time" only for an up-to-date image whose newest version (for
// a self-built image its base) is older than the setting; 0 switches it off.
func TestStaleOf(t *testing.T) {
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	old, young := now.AddDate(0, 0, -200), now.AddDate(0, 0, -10)
	after := 180 * 24 * time.Hour
	for _, c := range []struct {
		s    imageupd.Status
		days time.Duration
		want bool
	}{
		{imageupd.Status{State: imageupd.StateOK, Created: old}, after, true},
		{imageupd.Status{State: imageupd.StateOK, Created: young}, after, false},
		{imageupd.Status{State: imageupd.StateOK, Created: old}, 0, false},
		{imageupd.Status{State: imageupd.StateUpdate, Created: old}, after, false},
		{imageupd.Status{State: imageupd.StateNewer, Created: old}, after, false},
		{imageupd.Status{State: imageupd.StateOK}, after, false},
		{imageupd.Status{State: imageupd.StateOK, Base: "python:3", Created: old, BaseCreated: young}, after, false},
		{imageupd.Status{State: imageupd.StateOK, Base: "python:3", Created: young, BaseCreated: old}, after, true},
	} {
		if got := staleOf(c.s, c.days, now); got != c.want {
			t.Errorf("staleOf(%+v, %v) = %v", c.s, c.days, got)
		}
	}
}

// D-144: how many containers have the Docker socket.
func TestSocketCount(t *testing.T) {
	sock := protocol.Mount{Type: "bind", Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock", RW: true}
	o := &protocol.StateObjects{Containers: []protocol.Container{
		{Name: "traefik", State: "running", Mounts: []protocol.Mount{sock}},
		{Name: "web", State: "running", Mounts: []protocol.Mount{{Type: "volume", Name: "data", Destination: "/data"}}},
		{Name: "agent", State: "exited", Mounts: []protocol.Mount{sock}},
	}}
	if c := containerCounts(o); c.Sockets != 2 || c.Containers != 3 || c.Running != 2 {
		t.Errorf("counts: %+v", c)
	}
}

// a stopped container is not unhealthy, also when an agent sends the health Docker kept.
func TestUnhealthyCount(t *testing.T) {
	o := &protocol.StateObjects{Containers: []protocol.Container{
		{Name: "web", State: "running", Health: "unhealthy"},
		{Name: "db", State: "running", Health: "healthy"},
		{Name: "old", State: "exited", Health: "unhealthy"},
		{Name: "rest", State: "paused", Health: "unhealthy"},
	}}
	if c := containerCounts(o); c.Unhealthy != 1 || c.Running != 2 {
		t.Errorf("counts: %+v", c)
	}
}
