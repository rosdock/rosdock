package agents

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

var lookupNames = []protocol.DNSQuestion{{Name: "app.example.org"}, {Name: "app.example.org", Type: "AAAA"}}

func lookupData(t *testing.T, answers ...protocol.DNSAnswer) jsontext.Value {
	t.Helper()
	b, err := json.Marshal(protocol.DNSLookupData{Server: "192.0.2.53:53", Answers: answers})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// An agent answers only the names it was asked (D-171): no names of its own, no other types.
func TestValidLookup(t *testing.T) {
	params, err := protocol.EncodeParams(protocol.DNSLookupParams{Names: lookupNames})
	if err != nil {
		t.Fatal(err)
	}
	asked := protocol.DNSAnswer{DNSQuestion: lookupNames[0], Exists: true, Addrs: []string{"192.0.2.10"}}
	for _, c := range []struct {
		d    protocol.DNSLookupData
		want bool
	}{
		{protocol.DNSLookupData{Server: "192.0.2.53:53", Answers: []protocol.DNSAnswer{asked}}, true},
		{protocol.DNSLookupData{Server: "192.0.2.53:53"}, true}, // names left out come back as timeout
		{protocol.DNSLookupData{Server: "192.0.2.53:53", Answers: []protocol.DNSAnswer{
			{DNSQuestion: protocol.DNSQuestion{Name: "other.example.org"}, Exists: true, Addrs: []string{"192.0.2.10"}}}}, false},
		{protocol.DNSLookupData{Server: "192.0.2.53:53", Answers: []protocol.DNSAnswer{
			{DNSQuestion: protocol.DNSQuestion{Name: "app.example.org", Type: "CNAME"}, NXDomain: true}}}, false},
		{protocol.DNSLookupData{Server: "not a server", Answers: []protocol.DNSAnswer{asked}}, false},
	} {
		if got := validLookup(params, c.d); got != c.want {
			t.Errorf("%+v: %v, want %v", c.d, got, c.want)
		}
	}
	if validLookup([]byte(`{"names":[]}`), protocol.DNSLookupData{Server: "192.0.2.53:53"}) {
		t.Error("params without names taken")
	}
}

// lookupJob waits for the open dns.lookup job of the test agent.
func lookupJob(t *testing.T, r *Registry) *job {
	t.Helper()
	for range 500 {
		r.mu.Lock()
		for _, j := range r.jobs {
			if j.desc.Kind == protocol.KindDNSLookup && !j.final() {
				r.mu.Unlock()
				return j
			}
		}
		r.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no dns.lookup job")
	return nil
}

// DNSLookup hands the answers over, and says with a code why there are none: an agent too old to
// know the kind, a result with names that were not asked.
func TestDNSLookup(t *testing.T) {
	clk := &clock{now: t0}
	r, _ := testRegistry(t, clk)
	ctx := context.Background()
	if got := r.Remote(); !slices.Equal(got, []string{"nas.example.org"}) {
		t.Fatalf("remote: %v", got)
	}
	if _, code, err := r.DNSLookup(ctx, "gone.example.org", lookupNames); err == nil || code != codeDNSFailed {
		t.Fatalf("unknown host: %q %v", code, err)
	}
	// Without a connection no job: it would hold a place of the lookups until it expires.
	clk.set(t0.Add(time.Hour))
	if _, code, err := r.DNSLookup(ctx, "nas.example.org", lookupNames); !errors.Is(err, ErrUnreachable) || code != CodeDNSAgentUnreachable {
		t.Fatalf("not connected: %q %v", code, err)
	}
	r.mu.Lock()
	n := len(r.jobs)
	r.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d jobs for an agent without a connection", n)
	}
	clk.set(t0)
	type out struct {
		d    *protocol.DNSLookupData
		code string
		err  error
	}
	run := func(res func(j *job) protocol.JobResult, accepted bool) out {
		t.Helper()
		done := make(chan out, 1)
		go func() {
			d, code, err := r.DNSLookup(ctx, "nas.example.org", lookupNames)
			done <- out{d, code, err}
		}()
		j := lookupJob(t, r)
		if got := r.finish(ctx, j, res(j)); got != accepted {
			t.Fatalf("finish: %v, want %v", got, accepted)
		}
		select {
		case o := <-done:
			return o
		case <-time.After(10 * time.Second):
			t.Fatal("DNSLookup did not return")
			return out{}
		}
	}
	answer := protocol.DNSAnswer{DNSQuestion: lookupNames[1], Exists: true, Addrs: []string{"2001:db8::10"}}
	o := run(func(j *job) protocol.JobResult {
		return protocol.JobResult{Job: j.desc.ID, Status: protocol.JobSucceeded, Data: lookupData(t, answer)}
	}, true)
	if o.err != nil || o.code != "" || o.d == nil || len(o.d.Answers) != 1 || o.d.Answers[0].Addrs[0] != "2001:db8::10" {
		t.Fatalf("answers: %+v %q %v", o.d, o.code, o.err)
	}
	o = run(func(j *job) protocol.JobResult {
		return protocol.JobResult{Job: j.desc.ID, Status: protocol.JobRejected, Code: protocol.ResultKindUnknown}
	}, true)
	if o.err == nil || o.code != CodeDNSAgentOld || o.d != nil {
		t.Fatalf("old agent: %+v %q %v", o.d, o.code, o.err)
	}
	o = run(func(j *job) protocol.JobResult {
		return protocol.JobResult{Job: j.desc.ID, Status: protocol.JobSucceeded, Data: lookupData(t,
			protocol.DNSAnswer{DNSQuestion: protocol.DNSQuestion{Name: "bank.example.org"}, Exists: true, Addrs: []string{"192.0.2.66"}})}
	}, false)
	if o.err == nil || o.code != CodeResultInvalid || o.d != nil {
		t.Fatalf("names not asked: %+v %q %v", o.d, o.code, o.err)
	}
	o = run(func(j *job) protocol.JobResult {
		return protocol.JobResult{Job: j.desc.ID, Status: protocol.JobFailed, Code: protocol.ResultDNSNoServer}
	}, true)
	if o.err == nil || o.code != protocol.ResultDNSNoServer {
		t.Fatalf("no server: %+v %q %v", o.d, o.code, o.err)
	}
}
