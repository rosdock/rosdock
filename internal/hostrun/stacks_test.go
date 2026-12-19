package hostrun

import (
	"context"
	"encoding/json/v2"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/rosdock/rosdock/internal/protocol"
)

// listed is a Docker that only lists containers.
type listed struct {
	Docker
	containers []container.Summary
}

func (l listed) Containers(context.Context) ([]container.Summary, error) { return l.containers, nil }

// D-151: Docker names the file of a Compose secret as a mount like any other. The jobs do not
// read it, also when no Compose file says what it is.
func TestAdoptMountedSecret(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"compose.yaml": "services: {}\n", "nginx.conf": "x\n", "db.conf": "CANARY\n", "all.conf": "CANARY\n"} {
		p := filepath.Join(dir, "shop", name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := Host{StacksDir: dir, Log: slog.New(slog.DiscardHandler), Docker: listed{containers: []container.Summary{{Mounts: []container.MountPoint{
		{Type: "bind", Source: dir + "/shop/nginx.conf", Destination: "/etc/nginx/nginx.conf"},
		{Type: "bind", Source: dir + "/shop/db.conf", Destination: "/run/secrets/db"},
		{Type: "bind", Source: dir + "/shop/all.conf", Destination: "/run/secrets"},
	}}}}}
	res := adoptScan(context.Background(), h, job(t, protocol.ClassDirect, protocol.KindAdoptScan, protocol.AdoptScanParams{}, time.Now().Add(time.Minute)))
	var scan protocol.StackScan
	if err := json.Unmarshal(res.Data, &scan); err != nil || scan.Check() != nil || len(scan.Stacks) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	for _, f := range scan.Stacks[0].Files {
		if secret := f.Path == "db.conf" || f.Path == "all.conf"; secret != (f.Kind == protocol.FileSecret) || secret == (f.SHA256 != "") {
			t.Errorf("%+v", f)
		}
	}
	for p, want := range map[string]string{"nginx.conf": "", "db.conf": protocol.ResultFileGone, "all.conf": protocol.ResultFileGone} {
		res := adoptRead(context.Background(), h, job(t, protocol.ClassDirect, protocol.KindAdoptRead, protocol.AdoptReadParams{Stack: "shop", Paths: []string{p}}, time.Now().Add(time.Minute)))
		if res.Code != want || strings.Contains(string(res.Data), "CANARY") {
			t.Errorf("%s: %+v", p, res)
		}
	}
}
