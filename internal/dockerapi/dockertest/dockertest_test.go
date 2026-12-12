package dockertest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"slices"
	"testing"
)

func client(d *Daemon) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", d.Socket)
	}}}
}

func get(t *testing.T, d *Daemon, method, path string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, "http://d"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client(d).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, b
}

// The stats of the recordings show what lxcfs changes for the metrics (prompt 6.22, 6.24):
// without it, a container sees the machine's CPUs, and one without a memory limit of its
// own the machine's memory.
func TestRecordedStats(t *testing.T) {
	want := map[Recording]struct {
		cpus  int
		limit int64 // of the worker, which has no limit of its own
	}{LXCFS: {1, 1 << 30}, NoLXCFS: {4, 33022394368}}
	for _, rec := range Recordings {
		t.Run(string(rec), func(t *testing.T) {
			w, ok := want[rec]
			if !ok {
				t.Fatal("no expectation for the recording")
			}
			d := Start(t, rec)
			for name, limit := range map[string]int64{"rosdock-sample-web-1": 128 << 20, "rosdock-sample-worker-1": w.limit} {
				for _, q := range []string{"?stream=false", "?stream=false&one-shot=true", "?stream=false&one-shot=1"} {
					code, b := get(t, d, http.MethodGet, "/v1.57/containers/"+d.ID(name)+"/stats"+q)
					var s struct {
						ID  string `json:"id"`
						CPU struct {
							Online int `json:"online_cpus"`
						} `json:"cpu_stats"`
						PreCPU struct {
							System uint64 `json:"system_cpu_usage"`
						} `json:"precpu_stats"`
						Memory struct {
							Limit int64 `json:"limit"`
						} `json:"memory_stats"`
					}
					if err := json.Unmarshal(b, &s); err != nil || code != http.StatusOK {
						t.Fatalf("%s%s: %d %v", name, q, code, err)
					}
					if s.ID != d.ID(name) || s.CPU.Online != w.cpus || s.Memory.Limit != limit {
						t.Fatalf("%s%s: %+v", name, q, s)
					}
					// One-shot stats have no previous sample to compute a CPU share from.
					if oneShot := q != "?stream=false"; oneShot != (s.PreCPU.System == 0) {
						t.Fatalf("%s%s: previous sample %d", name, q, s.PreCPU.System)
					}
				}
			}
		})
	}
}

func TestReplay(t *testing.T) {
	d := Start(t, NoLXCFS)
	code, b := get(t, d, http.MethodGet, "/_ping")
	if code != http.StatusOK || string(b) != "OK" {
		t.Fatalf("ping: %d %s", code, b)
	}
	code, b = get(t, d, http.MethodGet, "/v1.57/containers/rosdock-sample-web-1/json")
	if code != http.StatusOK || !bytes.Contains(b, []byte(Canary)) || bytes.Contains(b, []byte(placeholder)) {
		t.Fatalf("inspect by name: %d, canary %v", code, bytes.Contains(b, []byte(Canary)))
	}
	if code, _ := get(t, d, http.MethodGet, "/containers/"+d.ID("rosdock-sample-exited")+"/json"); code != http.StatusOK {
		t.Fatalf("inspect by ID without version: %d", code)
	}
	for _, r := range [][2]string{
		{http.MethodPost, "/v1.57/containers/rosdock-sample-web-1/stop"},
		{http.MethodDelete, "/v1.57/containers/rosdock-sample-web-1/json"},
		{http.MethodGet, "/v1.57/containers/rosdock-sample-exited/stats"}, // not running: not recorded
		{http.MethodGet, "/v1.57/containers/nothing/json"},
	} {
		if code, _ := get(t, d, r[0], r[1]); code != http.StatusNotFound {
			t.Fatalf("%s %s: %d", r[0], r[1], code)
		}
	}
	if seen := d.Requests(); len(seen) != 7 || !slices.Contains(seen, "POST /v1.57/containers/rosdock-sample-web-1/stop") {
		t.Fatalf("requests: %v", seen)
	}
}
