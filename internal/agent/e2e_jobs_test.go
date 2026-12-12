package agent

// End-to-end tests of the state of all Docker data and of jobs (stage A4.1): values that
// may hold a secret are hidden on the agent and reach the server only through a reveal, a
// job is run at most once and answered exactly once (prompt 1.2, 6.18, architecture 5.8,
// 5.10, 5.12).

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// The canary of prompt 6.18: it may appear nowhere but in the answer to a reveal.
const canary = "c4n4ry-s3cr3t-9f1e"

var (
	idApp  = strings.Repeat("a", 64)
	idHang = strings.Repeat("b", 64)
)

// appContainer has the canary in an environment variable, a label and an argument.
func appContainer(mode string) container.InspectResponse {
	return container.InspectResponse{ID: idApp, Name: "/shop-app-1", Image: "sha256:" + strings.Repeat("d", 64),
		Created: "2026-12-01T10:00:00Z",
		State:   &container.State{Status: "running", StartedAt: "2026-12-12T08:00:00Z", FinishedAt: "0001-01-01T00:00:00Z"},
		Config: &container.Config{Image: "shop:1",
			Env:    []string{"DB_PASSWORD=" + canary, "TZ=Europe/Berlin"},
			Labels: map[string]string{"com.docker.compose.project": "shop", "app.api_token": canary, "app.mode": mode},
			Cmd:    []string{"serve", "--secret", canary}},
		HostConfig: &container.HostConfig{NetworkMode: "bridge"}}
}

// container returns a container of the server's last state of agent, or nil.
func (s *server) container(t *testing.T, agent, id string) *protocol.Container {
	t.Helper()
	objs, _, err := s.reg.State(agent)
	if err != nil {
		t.Fatal(err)
	}
	if objs == nil {
		return nil
	}
	for i := range objs.Containers {
		if objs.Containers[i].ID == id {
			c := objs.Containers[i]
			return &c
		}
	}
	return nil
}

// snapshot returns the state of agent stored in the database, as JSON; nil if none.
func (s *server) snapshot(t *testing.T, agent string) []byte {
	t.Helper()
	var blob []byte
	err := s.db.Read().QueryRowContext(context.Background(), `SELECT snapshot FROM host_snapshots WHERE agent = ?`, agent).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type jobRow struct {
	Status, Code, Params, Result string
}

// jobRows returns the jobs table, oldest first.
func (s *server) jobRows(t *testing.T) []jobRow {
	t.Helper()
	rows, err := s.db.Read().QueryContext(context.Background(),
		`SELECT status, COALESCE(result_code, ''), params, COALESCE(result, '') FROM jobs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []jobRow
	for rows.Next() {
		var r jobRow
		if err := rows.Scan(&r.Status, &r.Code, &r.Params, &r.Result); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func (s *server) jobStatus(t *testing.T, id string) string {
	t.Helper()
	var status string
	if err := s.db.Read().QueryRowContext(context.Background(), `SELECT status FROM jobs WHERE id = ?`, id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

// reveals returns the audit entries of reveals, oldest first.
func (s *server) reveals(t *testing.T) []audit.Entry {
	t.Helper()
	entries, _, err := s.audit.Query(context.Background(), audit.Filter{Code: audit.ContainerRevealed, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(entries)
	return entries
}

// noCanary fails if the canary is in a log, a file of the server or an agent, the audit
// log, the jobs table or a stored state (prompt 6.18).
func noCanary(t *testing.T, s *server, as ...*testAgent) {
	t.Helper()
	if strings.Contains(s.log.String(), canary) {
		t.Error("the canary is in the server's log")
	}
	dirs := []string{s.data}
	for _, a := range as {
		if strings.Contains(a.log.String(), canary) {
			t.Error("the canary is in the agent's log")
		}
		dirs = append(dirs, a.data)
	}
	for _, d := range dirs {
		_ = filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return nil
			}
			if b, err := os.ReadFile(p); err == nil && bytes.Contains(b, []byte(canary)) { // #nosec G304 -- test data
				t.Errorf("the canary is in %s", p)
			}
			return nil
		})
	}
	entries, _, err := s.audit.Query(context.Background(), audit.Filter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(entries); bytes.Contains(b, []byte(canary)) {
		t.Error("the canary is in the audit log")
	}
	if b, _ := json.Marshal(s.jobRows(t)); bytes.Contains(b, []byte(canary)) {
		t.Error("the canary is in the jobs table")
	}
	for _, a := range []string{"nas.example.org", "a.example.org"} {
		if bytes.Contains(s.snapshot(t, a), []byte(canary)) {
			t.Errorf("the canary is in the stored state of %s", a)
		}
	}
}

func valueKey(v protocol.RevealedValue) string {
	return v.Kind + "/" + v.Name + "/" + strconv.Itoa(v.Index)
}

// Prompt 6.18, architecture 5.10, 5.12: the state arrives with every value that may hold a
// secret hidden; changes arrive after Docker events as deltas, a removed container as a
// deletion. A reveal brings the plaintext to the caller only: the canary is nowhere else,
// the audit log records who revealed what, without the value.
func TestStateAndReveal(t *testing.T) {
	s := newServer(t, 30*time.Second)
	// Without a tick: changes arrive only through Docker events.
	a := startAgentTick(t, s, s.invite(t, "nas.example.org"), "", 0)
	eventually(t, "first state", func() bool { return s.info(t, "nas.example.org").Host != nil })
	a.docker.setContainer(appContainer("fast"))
	a.docker.event()
	eventually(t, "container delivered", func() bool { return s.container(t, "nas.example.org", idApp) != nil })
	c := s.container(t, "nas.example.org", idApp)
	if !slices.Equal(c.Env, []string{"DB_PASSWORD=" + redact.Mask, "TZ=" + redact.Mask}) ||
		c.Labels["app.api_token"] != redact.Mask || c.Labels["app.mode"] != "fast" ||
		!slices.Equal(c.Cmd, []string{"serve", "--secret", redact.Mask}) || c.Name != "shop-app-1" {
		t.Fatalf("values not hidden as expected: %+v", c)
	}
	// The database gets the state, hidden as well.
	eventually(t, "state stored", func() bool { return bytes.Contains(s.snapshot(t, "nas.example.org"), []byte(idApp)) })

	ctx := context.Background()
	all, err := s.reg.Reveal(ctx, "nas.example.org", protocol.RevealParams{Container: idApp, All: true}, "rosdock-user")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, v := range all.Values {
		got[valueKey(v)] = v.Value
	}
	if got["env/DB_PASSWORD/0"] != canary || got["env/TZ/0"] != "Europe/Berlin" || got["label/app.api_token/0"] != canary ||
		got["cmd//2"] != canary || len(got) != 4 {
		t.Fatalf("revealed: %v", got)
	}
	one, err := s.reg.Reveal(ctx, "nas.example.org", protocol.RevealParams{Container: idApp,
		Value: &protocol.ValueRef{Kind: protocol.ValueEnv, Name: "DB_PASSWORD"}}, "rosdock-user")
	if err != nil || len(one.Values) != 1 || one.Values[0].Value != canary {
		t.Fatalf("reveal of one value: %+v %v", one, err)
	}
	var je *agents.JobError
	if _, err := s.reg.Reveal(ctx, "nas.example.org", protocol.RevealParams{Container: strings.Repeat("9", 64), All: true}, "rosdock-user"); !errors.As(err, &je) ||
		je.Status != protocol.JobFailed || je.Code != protocol.ResultNoContainer {
		t.Fatalf("reveal of a missing container: %v", err)
	}
	if _, err := s.reg.Reveal(ctx, "x.example.org", protocol.RevealParams{Container: idApp, All: true}, "rosdock-user"); !errors.Is(err, agents.ErrNotFound) {
		t.Fatalf("reveal at an unknown agent: %v", err)
	}
	// One audit entry per reveal: who, which container, which value, never the value.
	rev := s.reveals(t)
	if len(rev) != 3 || rev[0].Actor != "rosdock-user" || rev[0].Container != "shop-app-1" || rev[0].Params["value"] != "all" ||
		rev[0].Result != audit.OK || rev[0].Job == "" || rev[1].Params["value"] != "env:DB_PASSWORD" ||
		rev[2].Result != audit.Failed || rev[2].Params["code"] != protocol.ResultNoContainer || rev[2].Container != strings.Repeat("9", 12) {
		t.Fatalf("audit of reveals: %+v", rev)
	}
	rows := s.jobRows(t)
	if len(rows) != 3 || rows[0].Status != protocol.JobSucceeded || rows[1].Status != protocol.JobSucceeded ||
		rows[2].Status != protocol.JobFailed || rows[2].Code != protocol.ResultNoContainer {
		t.Fatalf("jobs: %+v", rows)
	}

	// A change arrives as a delta of the same epoch, a removal as a deletion.
	a.r.mu.Lock()
	epoch, seq := a.r.epoch, a.r.seq
	a.r.mu.Unlock()
	stopped := appContainer("fast")
	stopped.State = &container.State{Status: "exited", ExitCode: 137, StartedAt: "2026-12-12T08:00:00Z", FinishedAt: "2026-12-12T09:00:00Z"}
	a.docker.setContainer(stopped)
	a.docker.event()
	eventually(t, "change delivered", func() bool {
		c := s.container(t, "nas.example.org", idApp)
		return c != nil && c.State == "exited" && c.ExitCode == 137
	})
	a.docker.removeContainer(idApp)
	a.docker.event()
	eventually(t, "removal delivered", func() bool { return s.container(t, "nas.example.org", idApp) == nil })
	// The agent takes the new sequence when the answer arrives, a moment after the server.
	eventually(t, "changes delivered as deltas", func() bool {
		a.r.mu.Lock()
		defer a.r.mu.Unlock()
		if a.r.epoch != epoch {
			t.Fatalf("a full state instead of deltas: epoch %s, then %s", epoch, a.r.epoch)
		}
		return a.r.seq >= seq+2
	})
	eventually(t, "removal stored", func() bool {
		b := s.snapshot(t, "nas.example.org")
		return b != nil && !bytes.Contains(b, []byte(idApp))
	})
	noCanary(t, s, a)
}

// commitFile writes one file of the repository.
func commitFile(t *testing.T, s *server, path, data string) {
	t.Helper()
	if _, err := s.repo.Commit(context.Background(), repo.Change{Action: "test", Author: "rosdock-user", Trigger: "rosdock-user",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
			return repo.Edit{Write: map[string]repo.File{path: {Data: []byte(data)}}, Subject: "test"}, nil
		}}); err != nil {
		t.Fatal(err)
	}
}

// D-80: new redact_patterns reach the agent at once, not with the end of its open poll;
// the agent sends everything again, hidden by them. A value they hide can be revealed.
func TestRedactPatternsChange(t *testing.T) {
	s := newServer(t, 30*time.Second)
	a := startAgent(t, s, s.invite(t, "nas.example.org"), "")
	a.docker.setContainer(appContainer("fast"))
	eventually(t, "container delivered", func() bool {
		c := s.container(t, "nas.example.org", idApp)
		return c != nil && c.Labels["app.mode"] == "fast"
	})
	a.r.mu.Lock()
	epoch := a.r.epoch
	a.r.mu.Unlock()
	commitFile(t, s, rosdockyml.AgentPath("nas.example.org"), "redact_patterns: ['*mode*']\n")
	s.reg.ReloadConfig(context.Background())
	if got := s.reg.Settings("nas.example.org").RedactPatterns; !slices.Equal(got, []string{"*mode*"}) {
		t.Fatalf("settings: %v", got)
	}
	// The poll is held for 30 s; the settings arrive at once.
	eventually(t, "hidden by the new pattern", func() bool {
		c := s.container(t, "nas.example.org", idApp)
		return c != nil && c.Labels["app.mode"] == redact.Mask
	})
	eventually(t, "everything sent again", func() bool {
		a.r.mu.Lock()
		defer a.r.mu.Unlock()
		return a.r.epoch != epoch
	})
	d, err := s.reg.Reveal(context.Background(), "nas.example.org", protocol.RevealParams{Container: idApp,
		Value: &protocol.ValueRef{Kind: protocol.ValueLabel, Name: "app.mode"}}, "rosdock-user")
	if err != nil || len(d.Values) != 1 || d.Values[0].Value != "fast" {
		t.Fatalf("reveal: %+v %v", d, err)
	}
	all, err := s.reg.Reveal(context.Background(), "nas.example.org", protocol.RevealParams{Container: idApp, All: true}, "rosdock-user")
	if err != nil || !slices.ContainsFunc(all.Values, func(v protocol.RevealedValue) bool { return v.Name == "app.mode" }) {
		t.Fatalf("reveal of all values lacks the new pattern: %+v %v", all, err)
	}
	noCanary(t, s, a)
}

// Architecture 5.8, 5.12: a job is offered until it is acknowledged; its result is taken
// once, only from the agent it was offered to; a result that has not the form of its kind
// fails the job.
func TestJobExactlyOnce(t *testing.T) {
	s := newServer(t, 30*time.Second)
	k := enrollRaw(t, s, "a.example.org")
	kb := enrollRaw(t, s, "b.example.org")
	settings := s.reg.Settings("a.example.org").Version
	poll := func(p protocol.Poll) protocol.PollOK {
		t.Helper()
		p.Platform = "linux/amd64"
		status, m := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, "a.example.org", p, s.clock.now(), 0)
		var ok protocol.PollOK
		if status != http.StatusOK || m.DecodeBody(&ok) != nil {
			t.Fatalf("poll: %d %s", status, errorCode(m))
		}
		return ok
	}
	result := func(from *protocol.PrivateKey, name string, res protocol.JobResult) (int, string) {
		t.Helper()
		status, m := raw(t, s, "/agent/v1/jobs/result", from, protocol.TypeJobResult, name, res, s.clock.now(), 0)
		if status == http.StatusOK && m.Type != protocol.TypeJobResultOK {
			t.Fatalf("answer to a result: %s", m.Type)
		}
		return status, errorCode(m)
	}
	type answer struct {
		data protocol.RevealData
		err  error
	}
	reveal := func() chan answer {
		ch := make(chan answer, 1)
		go func() {
			d, err := s.reg.Reveal(context.Background(), "a.example.org", protocol.RevealParams{Container: idApp, All: true}, "rosdock-user")
			ch <- answer{d, err}
		}()
		return ch
	}
	waitFor := func(ch chan answer) answer {
		t.Helper()
		select {
		case a := <-ch:
			return a
		case <-time.After(10 * time.Second):
			t.Fatal("the reveal did not end")
		}
		return answer{}
	}
	if ok := poll(protocol.Poll{}); ok.Settings == nil || ok.Settings.Version != settings || len(ok.Jobs) != 0 {
		t.Fatalf("first poll: %+v", ok)
	}
	res1 := reveal()
	// With the current settings the poll is held until the job is there.
	ok := poll(protocol.Poll{Settings: settings})
	if len(ok.Jobs) != 1 || ok.Jobs[0].Kind != protocol.KindReveal || ok.Jobs[0].Class != protocol.ClassDirect {
		t.Fatalf("jobs: %+v", ok.Jobs)
	}
	job := ok.Jobs[0]
	var p protocol.RevealParams
	if job.DecodeParams(&p) != nil || p.Container != idApp || !p.All {
		t.Fatalf("params: %s", job.Params)
	}
	if again := poll(protocol.Poll{}); len(again.Jobs) != 1 || again.Jobs[0].ID != job.ID {
		t.Fatal("a job that was not acknowledged is not offered again")
	}
	if acked := poll(protocol.Poll{Acks: []string{job.ID}}); len(acked.Jobs) != 0 || s.jobStatus(t, job.ID) != "acked" {
		t.Fatal("the acknowledgement was not recorded")
	}
	data, _ := json.Marshal(protocol.RevealData{Values: []protocol.RevealedValue{{Kind: protocol.ValueEnv, Name: "DB_PASSWORD", Value: canary}}})
	good := protocol.JobResult{Job: job.ID, Status: protocol.JobSucceeded, Data: data}
	if status, code := result(kb, "b.example.org", good); status != http.StatusNotFound || code != protocol.CodeJobUnknown {
		t.Fatalf("result from another agent: %d %s", status, code)
	}
	if status, code := result(k, "a.example.org", good); status != http.StatusOK {
		t.Fatalf("result: %d %s", status, code)
	}
	if status, code := result(k, "a.example.org", good); status != http.StatusConflict || code != protocol.CodeJobFinished {
		t.Fatalf("second result: %d %s", status, code)
	}
	if a := waitFor(res1); a.err != nil || len(a.data.Values) != 1 || a.data.Values[0].Value != canary {
		t.Fatalf("reveal: %+v %v", a.data, a.err)
	}
	// After the result was handed over the job is still known: a repeat is job.finished.
	if status, code := result(k, "a.example.org", good); status != http.StatusConflict || code != protocol.CodeJobFinished {
		t.Fatalf("result after the hand-over: %d %s", status, code)
	}
	unknown := good
	unknown.Job = ids.At(s.clock.now())
	if status, code := result(k, "a.example.org", unknown); status != http.StatusNotFound || code != protocol.CodeJobUnknown {
		t.Fatalf("result of an unknown job: %d %s", status, code)
	}

	// A result that is not reveal data fails the job.
	res2 := reveal()
	ok = poll(protocol.Poll{Settings: settings})
	if len(ok.Jobs) != 1 {
		t.Fatalf("jobs: %+v", ok.Jobs)
	}
	bad := protocol.JobResult{Job: ok.Jobs[0].ID, Status: protocol.JobSucceeded, Data: []byte(`{"values":[{"kind":"bogus","value":"x"}]}`)}
	if status, code := result(k, "a.example.org", bad); status != http.StatusBadRequest || code != protocol.CodeBodyInvalid {
		t.Fatalf("invalid result: %d %s", status, code)
	}
	var je *agents.JobError
	if a := waitFor(res2); !errors.As(a.err, &je) || je.Status != protocol.JobFailed || je.Code != "job.result_invalid" {
		t.Fatalf("reveal with an invalid result: %v", a.err)
	}
	rows := s.jobRows(t)
	if len(rows) != 2 || rows[0].Status != protocol.JobSucceeded || rows[1].Status != protocol.JobFailed {
		t.Fatalf("jobs: %+v", rows)
	}
	noCanary(t, s)
}

// D-82: without an open connection a reveal fails at once; a job that the agent does not
// fetch expires.
func TestRevealUnreachable(t *testing.T) {
	s := newServer(t, 30*time.Second)
	k := enrollRaw(t, s, "a.example.org")
	params := protocol.RevealParams{Container: idApp, All: true}
	s.clock.add(time.Minute) // no contact for a minute
	start := time.Now()
	if _, err := s.reg.Reveal(context.Background(), "a.example.org", params, "rosdock-user"); !errors.Is(err, agents.ErrUnreachable) || time.Since(start) > 2*time.Second {
		t.Fatalf("reveal without a connection: %v after %v", err, time.Since(start))
	}
	if rows := s.jobRows(t); len(rows) != 0 {
		t.Fatalf("a job for an unreachable agent: %+v", rows)
	}
	if rev := s.reveals(t); len(rev) != 1 || rev[0].Result != audit.Failed || rev[0].Level != audit.Warn || rev[0].Params["code"] != audit.AgentUnreachable {
		t.Fatalf("audit: %+v", rev)
	}
	// A poll makes the agent reachable; the job is never fetched.
	if status, m := raw(t, s, "/agent/v1/poll", k, protocol.TypePoll, "a.example.org", protocol.Poll{Platform: "linux/amd64"}, s.clock.now(), 0); status != http.StatusOK {
		t.Fatalf("poll: %d %s", status, errorCode(m))
	}
	errc := make(chan error, 1)
	go func() {
		_, err := s.reg.Reveal(context.Background(), "a.example.org", params, "rosdock-user")
		errc <- err
	}()
	eventually(t, "job created", func() bool { return len(s.jobRows(t)) == 1 })
	s.clock.add(protocol.DirectJobExpiry + time.Second)
	select {
	case err := <-errc:
		if !errors.Is(err, agents.ErrJobExpired) {
			t.Fatalf("expired job: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the job did not expire")
	}
	if rows := s.jobRows(t); rows[0].Status != "expired" || rows[0].Code != protocol.ResultExpired {
		t.Fatalf("jobs: %+v", rows)
	}
}

func readJobRecords(t *testing.T, data string) []jobRecord {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(data, JobsFile)) // #nosec G304 -- test data
	if err != nil {
		t.Fatal(err)
	}
	var recs []jobRecord
	if err := json.Unmarshal(b, &recs); err != nil {
		t.Fatal(err)
	}
	return recs
}

// Prompt 1.2: a job that was running when the agent stopped is reported as interrupted
// after the restart and not run again.
func TestJobInterrupted(t *testing.T) {
	s := newServer(t, 30*time.Second)
	a := startAgent(t, s, s.invite(t, "nas.example.org"), "")
	eventually(t, "connected", func() bool { return s.info(t, "nas.example.org").Reach == agents.Connected })
	a.docker.mu.Lock()
	a.docker.hang = idHang
	a.docker.mu.Unlock()
	errc := make(chan error, 1)
	go func() {
		_, err := s.reg.Reveal(context.Background(), "nas.example.org", protocol.RevealParams{Container: idHang, All: true}, "rosdock-user")
		errc <- err
	}()
	eventually(t, "the job runs", a.docker.hanging.Load)
	a.stop()
	if recs := readJobRecords(t, a.data); len(recs) != 1 || recs[0].State != recRunning || recs[0].Kind != protocol.KindReveal {
		t.Fatalf("jobs file after the stop: %+v", recs)
	}
	b := startAgent(t, s, "", a.data)
	select {
	case err := <-errc:
		var je *agents.JobError
		if !errors.As(err, &je) || je.Status != protocol.JobInterrupted || je.Code != protocol.ResultInterrupted {
			t.Fatalf("interrupted job: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the interruption was not reported")
	}
	eventually(t, "job recorded as done", func() bool {
		recs := readJobRecords(t, a.data)
		return len(recs) == 1 && recs[0].State == recDone
	})
	if n := b.docker.inspected(idHang); n != 0 {
		t.Fatalf("the interrupted job ran again (%d inspects)", n)
	}
	if !strings.Contains(b.log.String(), "interrupted by a restart") {
		t.Fatal("the agent did not log the interruption")
	}
	if rev := s.reveals(t); len(rev) != 1 || rev[0].Params["code"] != protocol.ResultInterrupted {
		t.Fatalf("audit: %+v", rev)
	}
}
