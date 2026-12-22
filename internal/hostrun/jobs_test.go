package hostrun

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/ids"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
)

func job(t *testing.T, class, kind string, params any, expires time.Time) protocol.Job {
	t.Helper()
	raw, err := protocol.EncodeParams(params)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	return protocol.Job{ID: ids.At(now), Class: class, Kind: kind, Params: raw,
		Created: protocol.FormatTime(now), Expires: protocol.FormatTime(expires)}
}

// Architecture 5.8: an expired job and a job of an unknown kind or class are refused
// without running.
func TestCheck(t *testing.T) {
	now := time.Now()
	p := protocol.RevealParams{Container: strings.Repeat("a", 64), All: true}
	for _, c := range []struct {
		name         string
		class, kind  string
		expires      time.Time
		ok           bool
		status, code string
	}{
		{"reveal", protocol.ClassDirect, protocol.KindReveal, now.Add(time.Minute), true, "", ""},
		{"scan", protocol.ClassDirect, protocol.KindAdoptScan, now.Add(time.Minute), true, "", ""},
		{"read", protocol.ClassDirect, protocol.KindAdoptRead, now.Add(time.Minute), true, "", ""},
		{"dns", protocol.ClassDirect, protocol.KindDNSLookup, now.Add(time.Minute), true, "", ""},
		{"queued dns", protocol.ClassQueued, protocol.KindDNSLookup, now.Add(time.Minute), false, protocol.JobRejected, protocol.ResultKindUnknown},
		{"queued scan", protocol.ClassQueued, protocol.KindAdoptScan, now.Add(time.Minute), false, protocol.JobRejected, protocol.ResultKindUnknown},
		{"expired", protocol.ClassDirect, protocol.KindReveal, now, false, protocol.JobRejected, protocol.ResultExpired},
		{"queued reveal", protocol.ClassQueued, protocol.KindReveal, now.Add(time.Minute), false, protocol.JobRejected, protocol.ResultKindUnknown},
		{"unknown kind", protocol.ClassDirect, "dance", now.Add(time.Minute), false, protocol.JobRejected, protocol.ResultKindUnknown},
	} {
		j := job(t, c.class, c.kind, p, c.expires)
		res, ok := Check(j, now)
		if ok != c.ok || res.Job != j.ID || res.Status != c.status || res.Code != c.code {
			t.Errorf("%s: %v %+v", c.name, ok, res)
		}
	}
}

// Prompt 6.18, architecture 5.12: a reveal reads the real container again and returns the
// plaintext of the hidden values in its result, never in the log.
func TestRunReveal(t *testing.T) {
	for _, rec := range dockertest.Recordings {
		t.Run(string(rec), func(t *testing.T) {
			d, docker := recorded(t, rec)
			web := d.ID("rosdock-sample-web-1")
			var logs bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logs, nil))
			expires := time.Now().Add(time.Minute)
			run := func(p protocol.RevealParams) protocol.JobResult {
				return Run(context.Background(), Host{Docker: docker, Rules: redact.Default(), Log: log}, job(t, protocol.ClassDirect, protocol.KindReveal, p, expires))
			}

			res := run(protocol.RevealParams{Container: web, All: true})
			var data protocol.RevealData
			if res.Status != protocol.JobSucceeded || res.Check() != nil || res.DecodeData(&data) != nil || data.Check() != nil {
				t.Fatalf("reveal all: %+v", res)
			}
			found := false
			for _, v := range data.Values {
				if v.Kind == protocol.ValueEnv && v.Name == "DB_PASSWORD" && v.Value == dockertest.Canary {
					found = true
				}
			}
			if !found {
				t.Fatalf("DB_PASSWORD not revealed: %d values", len(data.Values))
			}
			res = run(protocol.RevealParams{Container: web, Value: &protocol.ValueRef{Kind: protocol.ValueLabel, Name: "app.api_token"}})
			if res.Status != protocol.JobSucceeded || res.DecodeData(&data) != nil || len(data.Values) != 1 || data.Values[0].Value != dockertest.Canary {
				t.Fatalf("reveal one label: %+v", res)
			}
			if !strings.Contains(logs.String(), "values revealed") || strings.Contains(logs.String(), dockertest.Canary) {
				t.Fatalf("log: %s", logs.String())
			}

			res = run(protocol.RevealParams{Container: strings.Repeat("0", 64), All: true})
			if res.Status != protocol.JobFailed || res.Code != protocol.ResultNoContainer || res.Data != nil {
				t.Fatalf("unknown container: %+v", res)
			}
			// A short ID or a name is not enough: only the exact ID of the state.
			res = run(protocol.RevealParams{Container: web[:12], All: true})
			if res.Status != protocol.JobRejected || res.Code != protocol.ResultParamsInvalid {
				t.Fatalf("short ID: %+v", res)
			}
		})
	}
}
