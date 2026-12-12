package collect

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
)

func containerNamed(o *protocol.StateObjects, name string) *protocol.Container {
	for i := range o.Containers {
		if o.Containers[i].Name == name {
			return &o.Containers[i]
		}
	}
	return nil
}

// Prompt 6.18, 6.24: the real answers of Docker 29.10 in an LXC, read with the real
// client, become a valid state with every secret hidden; a reveal brings them back.
// Without lxcfs the host's memory is the machine's (docs/agents.md, "In an LXC").
func TestReadLXCRecording(t *testing.T) {
	memory := map[dockertest.Recording]int64{dockertest.LXCFS: 1 << 30, dockertest.NoLXCFS: 33022394368}
	for _, rec := range dockertest.Recordings {
		t.Run(string(rec), func(t *testing.T) {
			m, ok := memory[rec]
			if !ok {
				t.Fatal("no expectation for the recording")
			}
			testReadRecording(t, dockertest.Start(t, rec), m)
		})
	}
}

func testReadRecording(t *testing.T, d *dockertest.Daemon, memory int64) {
	c, err := dockerapi.New("unix://" + d.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	du, err := c.DiskUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rules := redact.Default()
	o, err := Read(ctx, c, rules, du.VolumeSizes)
	if err != nil {
		t.Fatal(err)
	}
	o.DiskUsage = DiskUsageOf(du, time.Now())
	b, _ := json.Marshal(o)
	if bytes.Contains(b, []byte(dockertest.Canary)) {
		t.Fatalf("the canary left the host: %s", b)
	}
	s := protocol.State{Mode: protocol.StateFull, Epoch: protocol.NewEpoch(), Seq: 1, Collected: protocol.FormatTime(time.Now()), Objects: o}
	if err := s.Check(); err != nil {
		t.Fatalf("not a valid state: %v", err)
	}
	if o.Host.CPUs != 1 || o.Host.MemoryBytes != memory || len(o.Containers) != 3 || len(o.Networks) != 5 ||
		len(o.Volumes) != 2 || len(o.Images) != 2 {
		t.Fatalf("objects: host %+v, %d containers, %d networks, %d volumes, %d images", o.Host,
			len(o.Containers), len(o.Networks), len(o.Volumes), len(o.Images))
	}

	web := containerNamed(o, "rosdock-sample-web-1")
	if web == nil || web.Health != "healthy" || web.State != "running" ||
		!slices.Equal(web.Ports, []protocol.Port{{Port: 80, Proto: "tcp", HostIP: "127.0.0.1", HostPort: 18080}}) ||
		web.Resources.MemoryBytes != 128<<20 || web.Resources.NanoCPUs != 500_000_000 ||
		!slices.Equal(web.CapDrop, []string{"CAP_NET_RAW"}) || len(web.Networks) != 2 ||
		len(web.Mounts) != 1 || web.Mounts[0].Name != "rosdock-sample_data" {
		t.Fatalf("web: %+v", web)
	}
	if !slices.Contains(web.Env, "DB_PASSWORD="+redact.Mask) || !slices.Contains(web.Env, "VIRTUAL_HOST=web.example.org") ||
		web.Labels["app.api_token"] != redact.Mask || web.Labels["traefik.http.middlewares.a.basicauth.users"] != redact.Mask ||
		web.Labels["backup.url"] != "s3://user:"+redact.Mask+"@backup.example.org/b" {
		t.Fatalf("web values: %v %v", web.Env, web.Labels)
	}
	worker := containerNamed(o, "rosdock-sample-worker-1")
	if worker == nil || worker.NetworkMode != "container:rosdock-sample-web-1" || !worker.ReadOnly ||
		!slices.Equal(worker.Cmd, []string{"sh", "-c", "while true; do sleep 3600; done", "--secret", redact.Mask}) {
		t.Fatalf("worker: %+v", worker)
	}
	exited := containerNamed(o, "rosdock-sample-exited")
	if exited == nil || exited.State != "exited" || exited.ExitCode != 3 {
		t.Fatalf("exited: %+v", exited)
	}
	sizes := map[string]int64{}
	for _, v := range o.Volumes {
		sizes[v.Name] = v.SizeBytes
	}
	if sizes["rosdock-sample_data"] != 1393 || sizes["rosdock-sample-orphan"] != 0 {
		t.Fatalf("volume sizes: %v", sizes)
	}

	all, code := Reveal(ctx, c, rules, protocol.RevealParams{Container: d.ID("rosdock-sample-web-1"), All: true})
	if code != "" {
		t.Fatal(code)
	}
	got := map[string]string{}
	for _, v := range all.Values {
		got[v.Kind+"/"+v.Name] = v.Value
	}
	if got["env/DB_PASSWORD"] != dockertest.Canary || got["label/app.api_token"] != dockertest.Canary ||
		got["label/traefik.http.middlewares.a.basicauth.users"] != "admin:"+dockertest.Canary ||
		got["healthcheck/"] != `wget -q -O /dev/null --header "X-Token: `+dockertest.Canary+`" http://localhost/ || exit 1` {
		t.Fatalf("revealed: %v", got)
	}
	if _, code := Reveal(ctx, c, rules, protocol.RevealParams{Container: d.ID("rosdock-sample-worker-1"),
		Value: &protocol.ValueRef{Kind: protocol.ValueCmd, Index: 4}}); code != "" {
		t.Fatal(code)
	}
}
