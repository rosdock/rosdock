package agent

// End-to-end tests of reading the stacks of a host (stage B1, architecture D-150, D-151).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
)

func (s *server) stacks(t *testing.T, agent string) agents.Stacks {
	t.Helper()
	h, err := s.reg.Host(agent)
	if err != nil {
		t.Fatal(err)
	}
	return h.Stacks
}

// The server gets the list of files with checksums; a file that may hold secrets and what
// containers store are not read, and the content of no file is sent or stored.
func TestScanStacks(t *testing.T) {
	s := newServer(t, 30*time.Second)
	s.stacksDir = t.TempDir()
	for name, content := range map[string]string{
		"shop/compose.yaml": "services: {app: {image: shop, environment: {X: " + canary + "}}}\n",
		"shop/.env":         "DB_PASSWORD=" + canary + "\n",
		"shop/data/x.conf":  canary + "\n",
	} {
		p := filepath.Join(s.stacksDir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	if err := s.reg.ScanStacks(ctx, "nas.example.org"); !errors.Is(err, agents.ErrNotFound) {
		t.Fatalf("scan of an unknown agent: %v", err)
	}
	a := startAgent(t, s, s.invite(t, "nas.example.org"), "")
	c := appContainer("fast")
	c.Config.Labels["com.docker.compose.project.working_dir"] = s.stacksDir + "/shop"
	c.Mounts = []container.MountPoint{{Type: "bind", Source: s.stacksDir + "/shop/data", Destination: "/data"}}
	a.docker.setContainer(c)
	eventually(t, "container delivered", func() bool { return s.container(t, "nas.example.org", idApp) != nil })
	if st := s.stacks(t, "nas.example.org"); st.Scan != nil || st.Scanning {
		t.Fatalf("scanned without being asked: %+v", st)
	}
	if err := s.reg.ScanStacks(ctx, "nas.example.org"); err != nil {
		t.Fatal(err)
	}
	st := s.stacks(t, "nas.example.org")
	if st.Scan == nil || st.Code != "" || st.Scanning || st.At.IsZero() || st.Scan.Dir != s.stacksDir || len(st.Scan.Stacks) != 1 {
		t.Fatalf("scan: %+v", st)
	}
	f := st.Scan.Stacks[0].Files
	if len(f) != 2 || f[0].Path != "compose.yaml" || !f[0].Readable() || f[1].Path != ".env" || f[1].Readable() {
		t.Fatalf("files: %+v", f)
	}
	if b, _ := json.Marshal(st); strings.Contains(string(b), canary) {
		t.Error("a content in the list")
	}
	noCanary(t, s, a)
	if codes := strings.Join(s.auditCodes(t), " "); strings.Contains(codes, "job") || strings.Contains(codes, "stack") {
		t.Errorf("a scan in the audit log: %s", codes)
	}
}

// An agent of an older version does not know the job: the server says so instead of failing,
// and takes nothing that has not the form of a scan.
func TestScanStacksOfOthers(t *testing.T) {
	s := newServer(t, 30*time.Second)
	k := enrollRaw(t, s, "a.example.org")
	settings := s.reg.Settings("a.example.org").Version
	scan := func(answer protocol.JobResult) (int, error) {
		t.Helper()
		// The first poll makes the agent reachable.
		if status, _ := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, "a.example.org", protocol.Poll{Platform: "linux/amd64"}, s.clock.now(), 0); status != http.StatusOK {
			t.Fatal(status)
		}
		errc := make(chan error, 1)
		go func() { errc <- s.reg.ScanStacks(context.Background(), "a.example.org") }()
		status, m := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, "a.example.org", protocol.Poll{Platform: "linux/amd64", Settings: settings}, s.clock.now(), 0)
		var ok protocol.PollOK
		if status != http.StatusOK || m.DecodeBody(&ok) != nil || len(ok.Jobs) != 1 || ok.Jobs[0].Kind != protocol.KindAdoptScan {
			t.Fatalf("poll: %d %+v", status, ok)
		}
		if !s.stacks(t, "a.example.org").Scanning {
			t.Error("not shown as running")
		}
		answer.Job = ok.Jobs[0].ID
		status, _ = raw(t, s, "/agent/v1/jobs/result", k, protocol.TypeJobResult, "a.example.org", answer, s.clock.now(), 0)
		return status, <-errc
	}
	good, _ := json.Marshal(protocol.StackScan{Dir: "/opt/docker", Stacks: []protocol.StackFolder{{Name: "shop", Files: []protocol.StackFile{}}}})
	if status, err := scan(protocol.JobResult{Status: protocol.JobSucceeded, Data: good}); err != nil || status != http.StatusOK {
		t.Fatal(err, status)
	}
	var je *agents.JobError
	if _, err := scan(protocol.JobResult{Status: protocol.JobRejected, Code: protocol.ResultKindUnknown}); !errors.As(err, &je) || s.stacks(t, "a.example.org").Code != agents.CodeScanOld {
		t.Fatalf("old agent: %v %+v", err, s.stacks(t, "a.example.org"))
	}
	bad := []byte(`{"dir":"/x","stacks":[{"name":"../etc","files":[]}]}`)
	if status, err := scan(protocol.JobResult{Status: protocol.JobSucceeded, Data: bad}); !errors.As(err, &je) || status != http.StatusBadRequest {
		t.Fatalf("invalid scan: %v %d", err, status)
	}
	// The last good answer stays, with the reason why there is no newer one.
	if st := s.stacks(t, "a.example.org"); st.Code != agents.CodeResultInvalid || st.Scan == nil || len(st.Scan.Stacks) != 1 {
		t.Fatalf("%+v", st)
	}
	s.clock.add(time.Minute)
	if err := s.reg.ScanStacks(context.Background(), "a.example.org"); !errors.Is(err, agents.ErrUnreachable) {
		t.Fatalf("unreachable: %v", err)
	}
}
