package agents

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// An agent older than D-165 refuses a job with env_variants, which the server then calls too
// old, instead of hearing that .env.production is gone.
func TestAdoptReadVariants(t *testing.T) {
	r, _ := testRegistry(t, &clock{now: t0})
	ctx := context.Background()
	readJob := func() *job {
		t.Helper()
		for range 500 {
			r.mu.Lock()
			for _, j := range r.jobs {
				if j.desc.Kind == protocol.KindAdoptRead && !j.final() {
					r.mu.Unlock()
					return j
				}
			}
			r.mu.Unlock()
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("no adopt.read job")
		return nil
	}
	for _, c := range []struct {
		path     string
		variants bool
		code     string
		want     error
	}{
		{".env.production", true, protocol.ResultParamsInvalid, ErrAgentOld},
		{".env", false, protocol.ResultFileGone, ErrStackChanged},
	} {
		req := AdoptRequest{Host: "nas.example.org", Stack: "shop", Actor: "u"}
		offered := map[string]protocol.StackFile{c.path: {Path: c.path, Kind: protocol.FileSecret, Size: 10}}
		done := make(chan error, 1)
		go func() {
			_, err := r.adoptRead(ctx, req, []string{c.path}, offered, map[string]bool{c.path: true})
			done <- err
		}()
		j := readJob()
		var p protocol.AdoptReadParams
		if err := j.desc.DecodeParams(&p); err != nil || !p.Env || p.EnvVariants != c.variants {
			t.Fatalf("%s: params %+v %v", c.path, p, err)
		}
		status := protocol.JobFailed
		if c.code == protocol.ResultParamsInvalid {
			status = protocol.JobRejected
		}
		r.finish(ctx, j, protocol.JobResult{Job: j.desc.ID, Status: status, Code: c.code})
		select {
		case err := <-done:
			if !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", c.path, err, c.want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: adoptRead did not return", c.path)
		}
	}
}
