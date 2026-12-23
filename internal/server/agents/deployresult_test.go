package agents

import (
	"context"
	"encoding/json/v2"
	"testing"

	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/protocol"
)

// A failed stack.deploy keeps its data: it says why the deploy failed (the conflicts, the
// access not confirmed, the error of Compose). Data that is out of form ends the job as
// failed with job.result_invalid; so does data of a failed job of another kind.
func TestFinishDeployData(t *testing.T) {
	r, _ := testRegistry(t, &clock{now: t0})
	ctx := context.Background()
	data := func(v any) []byte {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, c := range []struct {
		name   string
		kind   string
		status string
		data   []byte
		ok     bool
	}{
		{"deploy failed with data", protocol.KindStackDeploy, protocol.JobFailed,
			data(protocol.DeployData{Error: "service web: image is empty"}), true},
		{"deploy succeeded with data", protocol.KindStackDeploy, protocol.JobSucceeded, data(protocol.DeployData{Written: 2}), true},
		{"deploy data out of form", protocol.KindStackDeploy, protocol.JobFailed, data(protocol.DeployData{Written: -1}), false},
		{"deploy data no json", protocol.KindStackDeploy, protocol.JobFailed, []byte(`"x"`), false},
		{"check with data", protocol.KindStackCheck, protocol.JobSucceeded, data(protocol.CheckData{Error: "bad"}), true},
		{"check data out of form", protocol.KindStackCheck, protocol.JobSucceeded, data(protocol.CheckData{Error: "a\x00b"}), false},
		{"lookup failed with data", protocol.KindDNSLookup, protocol.JobFailed, data(protocol.DNSLookupData{}), false},
	} {
		j := &job{desc: protocol.Job{ID: ids.New(), Kind: c.kind}, agent: "nas.example.org", status: jobAcked, done: make(chan struct{})}
		res := protocol.JobResult{Job: j.desc.ID, Status: c.status, Data: c.data}
		if got := r.finish(ctx, j, res); got != c.ok {
			t.Errorf("%s: finish %v, want %v", c.name, got, c.ok)
			continue
		}
		switch {
		case c.ok && (j.status != c.status || j.result == nil || string(j.result.Data) != string(c.data)):
			t.Errorf("%s: %q %v", c.name, j.status, j.result)
		case !c.ok && (j.status != protocol.JobFailed || j.code != CodeResultInvalid || j.result != nil):
			t.Errorf("%s: %q %q %v", c.name, j.status, j.code, j.result)
		}
	}
}
