package collect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	dockerspec "github.com/moby/docker-image-spec/specs-go/v1"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"

	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
)

// The canary of prompt 6.18: it may appear nowhere but in the answer to a reveal.
const canary = "c4n4ry-s3cr3t-9f1e"

var (
	idApp   = strings.Repeat("a", 64)
	idSide  = strings.Repeat("b", 64)
	idNet   = strings.Repeat("c", 64)
	idImage = "sha256:" + strings.Repeat("d", 64)
)

func port(t *testing.T, s string) network.Port {
	t.Helper()
	p, err := network.ParsePort(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func appContainer(t *testing.T) container.InspectResponse {
	t.Helper()
	return container.InspectResponse{
		ID: idApp, Name: "/app", Image: idImage, Created: "2026-12-01T10:00:00.123456789Z", RestartCount: 2,
		State: &container.State{Status: "running", Health: &container.Health{Status: "healthy"},
			StartedAt: "2026-12-12T08:00:00.5Z", FinishedAt: "0001-01-01T00:00:00Z"},
		Config: &container.Config{
			Image: "ghcr.io/example/app:1.2",
			Env:   []string{"DB_PASSWORD=" + canary, "TZ=Europe/Berlin", "VIRTUAL_HOST=app.example.org", "NOVALUE"},
			Labels: map[string]string{
				"com.docker.compose.project": "shop", "app.api_token": canary,
				"traefik.http.middlewares.a.basicauth.users": "admin:" + canary,
				"backup.url": "s3://user:" + canary + "@backup.example.org/b",
			},
			Entrypoint: []string{"/entry.sh"},
			Cmd:        []string{"serve", "--secret", canary, "--port=8080"},
			Healthcheck: &dockerspec.HealthcheckConfig{Test: []string{"CMD-SHELL", "curl -H 'X-Token: " + canary + "' http://localhost"},
				Interval: 30 * time.Second, Retries: 3},
			ExposedPorts: network.PortSet{port(t, "8080/tcp"): {}, port(t, "9090/tcp"): {}},
			User:         "1000:1000",
		},
		HostConfig: &container.HostConfig{
			NetworkMode:   "shop_default",
			RestartPolicy: container.RestartPolicy{Name: "unless-stopped"},
			CapAdd:        []string{"NET_ADMIN"},
			ExtraHosts:    []string{"proxy:172.20.0.2", "gw=host-gateway"},
			LogConfig:     container.LogConfig{Type: "splunk", Config: map[string]string{"splunk-token": canary, "splunk-url": "https://s"}},
			Resources:     container.Resources{Memory: 512 << 20, NanoCPUs: 1_500_000_000},
		},
		NetworkSettings: &container.NetworkSettings{
			Ports: network.PortMap{port(t, "8080/tcp"): {{HostIP: netip.MustParseAddr("0.0.0.0"), HostPort: "18080"}}},
			Networks: map[string]*network.EndpointSettings{
				"shop_default": {NetworkID: idNet, IPAddress: netip.MustParseAddr("172.20.0.5"), IPPrefixLen: 16,
					Gateway: netip.MustParseAddr("172.20.0.1"), Aliases: []string{"app"},
					IPAMConfig: &network.EndpointIPAMConfig{IPv4Address: netip.MustParseAddr("172.20.0.5")}},
			},
		},
		Mounts: []container.MountPoint{{Type: mount.TypeVolume, Name: "shop_data", Source: "/var/lib/docker/volumes/shop_data/_data",
			Destination: "/data", Driver: "local", RW: true}},
	}
}

type fakeDocker struct {
	containers map[string]container.InspectResponse
	list       []container.Summary
	nets       []network.Summary
	vols       []volume.Volume
	imgs       []image.Summary
	fail       error
	inspectErr error // the answer to every inspect, if set
}

func (f *fakeDocker) Host(context.Context) (dockerapi.HostInfo, error) {
	return dockerapi.HostInfo{Name: "nas\x1b[31m", CPUs: 4, MemoryBytes: 8 << 30, SystemTime: "2026-12-12T10:00:00.1+01:00"}, f.fail
}
func (f *fakeDocker) Containers(context.Context) ([]container.Summary, error) { return f.list, f.fail }
func (f *fakeDocker) Container(_ context.Context, id string) (container.InspectResponse, error) {
	c, ok := f.containers[id]
	if f.inspectErr != nil {
		return c, f.inspectErr
	}
	if !ok {
		return c, fmt.Errorf("no such container: %w", dockerapi.ErrNotFound)
	}
	return c, nil
}
func (f *fakeDocker) Networks(context.Context) ([]network.Summary, error) { return f.nets, f.fail }
func (f *fakeDocker) Volumes(context.Context) ([]volume.Volume, error)    { return f.vols, f.fail }
func (f *fakeDocker) Images(context.Context) ([]image.Summary, error)     { return f.imgs, f.fail }

func newFake(t *testing.T) *fakeDocker {
	app := appContainer(t)
	side := container.InspectResponse{ID: idSide, Name: "/side", State: &container.State{Status: "exited", ExitCode: 137},
		Config: &container.Config{Image: "alpine"}, HostConfig: &container.HostConfig{NetworkMode: container.NetworkMode("container:" + idApp)}}
	return &fakeDocker{
		containers: map[string]container.InspectResponse{idApp: app, idSide: side},
		list: []container.Summary{{ID: idSide, Names: []string{"/side"}}, {ID: idApp, Names: []string{"/app"}},
			{ID: strings.Repeat("e", 64), Names: []string{"/gone"}}},
		nets: []network.Summary{{Network: network.Network{ID: idNet, Name: "shop_default", Driver: "bridge",
			IPAM:   network.IPAM{Config: []network.IPAMConfig{{Subnet: netip.MustParsePrefix("172.20.0.0/16"), Gateway: netip.MustParseAddr("172.20.0.1")}}},
			Labels: map[string]string{"com.docker.compose.network": "default"}}}},
		vols: []volume.Volume{{Name: "shop_data", Driver: "local", Options: map[string]string{"o": "addr=nas,password=" + canary}},
			{Name: "empty", Driver: "local"}},
		imgs: []image.Summary{{ID: idImage, RepoTags: []string{"ghcr.io/example/app:1.2", "<none>:<none>"}, Size: 100, Created: 1765000000}},
	}
}

func TestRead(t *testing.T) {
	f := newFake(t)
	o, err := Read(context.Background(), f, redact.Default(), map[string]int64{"shop_data": 4096})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(o)
	if strings.Contains(string(b), canary) {
		t.Fatalf("the canary left the host: %s", b)
	}
	if err := (&protocol.State{Mode: protocol.StateFull, Epoch: protocol.NewEpoch(), Seq: 1,
		Collected: protocol.FormatTime(time.Now()), Objects: o}).Check(); err != nil {
		t.Fatalf("the server would refuse the state: %v", err)
	}
	if o.Host.Name != "nas?[31m" {
		t.Errorf("host name not made printable: %q", o.Host.Name)
	}
	if len(o.Containers) != 2 || o.Containers[0].Name != "app" || o.Containers[1].Name != "side" {
		t.Fatalf("containers: %+v", o.Containers)
	}
	app, side := o.Containers[0], o.Containers[1]
	if side.NetworkMode != "container:app" || side.ExitCode != 137 || side.State != "exited" {
		t.Errorf("side: %+v", side)
	}
	want := []string{"DB_PASSWORD=***", "TZ=***", "VIRTUAL_HOST=app.example.org", "NOVALUE"}
	if strings.Join(app.Env, "|") != strings.Join(want, "|") {
		t.Errorf("env = %q", app.Env)
	}
	if app.Labels["com.docker.compose.project"] != "shop" || app.Labels["app.api_token"] != redact.Mask ||
		app.Labels["backup.url"] != "s3://user:***@backup.example.org/b" {
		t.Errorf("labels = %v", app.Labels)
	}
	if strings.Join(app.Cmd, " ") != "serve --secret *** --port=8080" {
		t.Errorf("cmd = %q", app.Cmd)
	}
	if app.Healthcheck == nil || app.Healthcheck.IntervalMs != 30000 || app.Healthcheck.Test[1] != "curl -H 'X-Token: ***' http://localhost" {
		t.Errorf("healthcheck = %+v", app.Healthcheck)
	}
	if app.LogOptions["splunk-token"] != redact.Mask {
		t.Errorf("log options = %v", app.LogOptions)
	}
	if app.StartedAt != "2026-12-12T08:00:00.500Z" || app.FinishedAt != "" || app.Created != "2026-12-01T10:00:00.123Z" || app.Health != "healthy" {
		t.Errorf("times or health: %+v", app)
	}
	if len(app.Ports) != 2 || app.Ports[0] != (protocol.Port{Port: 8080, Proto: "tcp", HostIP: "0.0.0.0", HostPort: 18080}) ||
		app.Ports[1] != (protocol.Port{Port: 9090, Proto: "tcp"}) {
		t.Errorf("ports = %+v", app.Ports)
	}
	if len(app.Networks) != 1 || app.Networks[0].IPv4 != "172.20.0.5/16" || app.Networks[0].NetworkID != idNet ||
		app.Networks[0].FixedIPv4 != "172.20.0.5" || app.Networks[0].FixedIPv6 != "" {
		t.Errorf("networks = %+v", app.Networks)
	}
	if strings.Join(app.ExtraHosts, " ") != "proxy:172.20.0.2 gw=host-gateway" || side.ExtraHosts != nil {
		t.Errorf("extra hosts = %q, %q", app.ExtraHosts, side.ExtraHosts)
	}
	if app.Resources.MemoryBytes != 512<<20 || app.ImageID != idImage || app.Image != "ghcr.io/example/app:1.2" {
		t.Errorf("resources or image: %+v", app)
	}
	if len(o.Volumes) != 2 || o.Volumes[1].SizeBytes != 4096 || o.Volumes[0].SizeBytes != -1 ||
		o.Volumes[1].Options["o"] != "addr=nas,password=***" {
		t.Errorf("volumes = %+v", o.Volumes)
	}
	if len(o.Images) != 1 || len(o.Images[0].Tags) != 1 || o.Images[0].Created == "" {
		t.Errorf("images = %+v", o.Images)
	}
	if len(o.Networks) != 1 || o.Networks[0].Subnets[0].Subnet != "172.20.0.0/16" {
		t.Errorf("networks = %+v", o.Networks)
	}
}

func TestReadFails(t *testing.T) {
	f := newFake(t)
	f.fail = errors.New("socket gone")
	if _, err := Read(context.Background(), f, redact.Default(), nil); err == nil {
		t.Fatal("no error")
	}
}

// A container that is gone is container.not_found; a Docker that does not answer is
// docker.unavailable, not a missing container.
func TestRevealCodes(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	if _, code := Reveal(ctx, f, redact.Default(), protocol.RevealParams{Container: strings.Repeat("0", 64), All: true}); code != protocol.ResultNoContainer {
		t.Errorf("gone: %s", code)
	}
	f.inspectErr = errors.New("Cannot connect to the Docker daemon")
	if _, code := Reveal(ctx, f, redact.Default(), protocol.RevealParams{Container: idApp, All: true}); code != protocol.ResultDocker {
		t.Errorf("no Docker: %s", code)
	}
}

// A value that is not valid UTF-8 is revealed with replacement characters, not refused.
func TestRevealInvalidUTF8(t *testing.T) {
	f := newFake(t)
	c := f.containers[idApp]
	cfg := *c.Config
	cfg.Env = append(append([]string(nil), cfg.Env...), "BAD=a\xff\xfeb")
	c.Config = &cfg
	f.containers[idApp] = c
	d, code := Reveal(context.Background(), f, redact.Default(), protocol.RevealParams{Container: idApp,
		Value: &protocol.ValueRef{Kind: protocol.ValueEnv, Name: "BAD"}})
	if code != "" || len(d.Values) != 1 || d.Values[0].Value != "a\uFFFDb" || d.Check() != nil {
		t.Fatalf("%+v %s", d, code)
	}
}

func TestReveal(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	d, code := Reveal(ctx, f, redact.Default(), protocol.RevealParams{Container: idApp, All: true})
	if code != "" {
		t.Fatal(code)
	}
	if err := d.Check(); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, v := range d.Values {
		got[v.Kind+"/"+v.Name+"/"+string(rune('0'+v.Index))] = v.Value
	}
	for k, want := range map[string]string{
		"env/DB_PASSWORD/0": canary, "env/TZ/0": "Europe/Berlin", "label/app.api_token/0": canary,
		"label/backup.url/0": "s3://user:" + canary + "@backup.example.org/b", "cmd//2": canary,
		"healthcheck//1": "curl -H 'X-Token: " + canary + "' http://localhost",
	} {
		if got[k] != want {
			t.Errorf("%s = %q, want %q", k, got[k], want)
		}
	}
	if _, ok := got["env/VIRTUAL_HOST/0"]; ok {
		t.Error("a visible value was revealed with all")
	}
	if len(d.Values) != 7 { // 2 env, 3 labels, 1 cmd, 1 healthcheck
		t.Errorf("values = %+v", d.Values)
	}
	one, code := Reveal(ctx, f, redact.Default(), protocol.RevealParams{Container: idApp, Value: &protocol.ValueRef{Kind: protocol.ValueCmd, Index: 2}})
	if code != "" || len(one.Values) != 1 || one.Values[0].Value != canary {
		t.Errorf("one = %+v, %s", one, code)
	}
	for _, c := range []struct {
		p    protocol.RevealParams
		code string
	}{
		{protocol.RevealParams{Container: strings.Repeat("f", 64), All: true}, protocol.ResultNoContainer},
		{protocol.RevealParams{Container: idApp, Value: &protocol.ValueRef{Kind: protocol.ValueEnv, Name: "NOPE"}}, protocol.ResultNoValue},
		{protocol.RevealParams{Container: idApp, Value: &protocol.ValueRef{Kind: protocol.ValueCmd, Index: 9}}, protocol.ResultNoValue},
		{protocol.RevealParams{Container: idSide, Value: &protocol.ValueRef{Kind: protocol.ValueHealthcheck}}, protocol.ResultNoValue},
	} {
		if _, code := Reveal(ctx, f, redact.Default(), c.p); code != c.code {
			t.Errorf("%+v: code %q, want %q", c.p, code, c.code)
		}
	}
	// Nothing hidden: an empty list.
	if d, code := Reveal(ctx, f, redact.Default(), protocol.RevealParams{Container: idSide, All: true}); code != "" || d.Values == nil || len(d.Values) != 0 {
		t.Errorf("side: %+v %s", d, code)
	}
	// Docker answers with another container than the one asked for: refused.
	x := f.containers[idSide]
	x.ID = idApp
	f.containers[idSide] = x
	if _, code := Reveal(ctx, f, redact.Default(), protocol.RevealParams{Container: idSide, All: true}); code != protocol.ResultNoContainer {
		t.Errorf("another container's answer was accepted: %q", code)
	}
}

func TestRevealTooLarge(t *testing.T) {
	f := newFake(t)
	x := f.containers[idApp]
	for i := range 200 {
		x.Config.Env = append(x.Config.Env, "BIG"+strings.Repeat("x", i)+"="+strings.Repeat("v", 4096))
	}
	f.containers[idApp] = x
	if _, code := Reveal(context.Background(), f, redact.Default(), protocol.RevealParams{Container: idApp, All: true}); code != protocol.ResultTooLarge {
		t.Errorf("code = %q", code)
	}
}

func TestLimits(t *testing.T) {
	x := appContainer(t)
	x.Config.Labels = map[string]string{}
	for i := range protocol.MaxLabels + 5 {
		x.Config.Labels["l"+strings.Repeat("x", i)] = "v"
	}
	x.Config.Cmd = make([]string, protocol.MaxListItems+1)
	x.Config.Env = []string{"A=" + strings.Repeat("ä", protocol.MaxLongText)}
	c, ok := ContainerOf(x, redact.Default(), nil)
	if !ok || !c.Truncated || len(c.Labels) != protocol.MaxLabels || len(c.Cmd) != protocol.MaxListItems {
		t.Fatalf("not cut: %v %d %d", c.Truncated, len(c.Labels), len(c.Cmd))
	}
	o := &protocol.StateObjects{Containers: []protocol.Container{c}}
	if err := (&protocol.State{Mode: protocol.StateFull, Epoch: protocol.NewEpoch(), Seq: 1,
		Collected: protocol.FormatTime(time.Now()), Objects: o}).Check(); err != nil {
		t.Fatalf("refused after cutting: %v", err)
	}
	if _, ok := ContainerOf(container.InspectResponse{ID: "short"}, redact.Default(), nil); ok {
		t.Error("an invalid ID was accepted")
	}
}

// As Docker gave it on 2026-12-26 for a container whose image has a check: Compose
// healthcheck.disable writes the test NONE with the times of the image, and Docker marks a paused
// or stopped container unhealthy, even when its last check passed.
func TestHealthOf(t *testing.T) {
	// Docker reads the kind of a check from the first word of its test: NONE runs none, whatever follows.
	for _, test := range [][]string{{"NONE"}, {"NONE", "x"}} {
		off := appContainer(t)
		off.Config.Healthcheck = &dockerspec.HealthcheckConfig{Test: test, Interval: 30 * time.Second, Timeout: 3 * time.Second, Retries: 2}
		off.State.Health = nil
		c, ok := ContainerOf(off, redact.Default(), nil)
		if !ok || c.Healthcheck == nil || !c.Healthcheck.Disabled || len(c.Healthcheck.Test) != 0 || c.Healthcheck.IntervalMs != 0 || c.Healthcheck.Retries != 0 {
			t.Errorf("switched off %v: %+v", test, c.Healthcheck)
		}
		if b, _ := json.Marshal(c.Healthcheck); string(b) != `{"disabled":true,"test":[]}` {
			t.Errorf("switched off %v, as sent: %s", test, b)
		}
	}
	// A check without a test is no check.
	empty := appContainer(t)
	empty.Config.Healthcheck = &dockerspec.HealthcheckConfig{Interval: time.Second}
	if c, _ := ContainerOf(empty, redact.Default(), nil); c.Healthcheck != nil {
		t.Errorf("without a test: %+v", c.Healthcheck)
	}
	for state, want := range map[container.ContainerState]string{
		container.StateRunning: "unhealthy", container.StatePaused: "", container.StateExited: "",
		container.StateRestarting: "", container.StateDead: "", container.StateCreated: "", container.StateRemoving: "",
	} {
		x := appContainer(t)
		x.State.Status, x.State.Health = state, &container.Health{Status: container.Unhealthy}
		if c, _ := ContainerOf(x, redact.Default(), nil); c.Health != want {
			t.Errorf("%s: health %q, want %q", state, c.Health, want)
		}
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"a\x00b":       "a?b",
		"a\u202eb":     "a?b", // right-to-left override
		"ok äöü":       "ok äöü",
		"bad\xffutf8":  "bad?utf8",
		"line\nbreak":  "line?break",
		"tab\tvisible": "tab?visible",
	} {
		if got := Short(in); got != want {
			t.Errorf("Short(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Long("line\nbreak\ttab"); got != "line\nbreak\ttab" {
		t.Errorf("Long = %q", got)
	}
}
