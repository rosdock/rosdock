package server

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/metricsdb"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// D-174, step 5: the read API gives the values of a host, its states per minute and the
// values of a container, from the server alone, for a range fitted into the retention.
func TestMetricsAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, _ := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	ctx := context.Background()

	// An hour two hours ago, where the own host measures nothing itself.
	from := time.Now().Add(-3 * time.Hour).Truncate(time.Hour).Unix()
	to := from + 3600
	var recs []protocol.MetricsRecord
	for i := range int64(60) {
		if i >= 30 && i < 40 {
			continue
		}
		t := from + i*60
		recs = append(recs, protocol.MetricsRecord{
			Host: &protocol.HostSample{Time: t, CPUs: 2, MemoryBytes: 4 << 30, ContainersCPUMilli: 500 + i, NetRxBytes: 1000},
			Containers: []protocol.ContainerWindow{{Name: "rosdock-sample-web-1", Start: t - t%protocol.WindowSeconds, Readings: 5,
				CPUMilli: protocol.Stat{Avg: 100, Max: 400}, MemoryLimit: 1 << 30, PIDs: 4}},
		})
	}
	if _, err := p.metrics.Add(ctx, ownHost, recs); err != nil {
		t.Fatal(err)
	}
	for i := range int64(60) {
		if i < 5 {
			continue
		}
		if err := p.metrics.AddStates(ctx, time.Unix(from+i*60, 0), map[string]metricsdb.States{ownHost: {Running: 2, Stopped: 1}}); err != nil {
			t.Fatal(err)
		}
	}

	q := fmt.Sprintf("?from=%d&to=%d", from, to)
	var h api.HostMetrics
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/metrics"+q, &h)
	if h.From != from || h.To != to || h.Oldest > from || h.Now < to {
		t.Fatalf("range %+v", h.MetricsRange)
	}
	if len(h.Host.T) != 50 || h.Host.T[0] != from || h.Host.ContainersCPUMilli.Avg[1] != 501 || h.Host.CPUs[0] != 2 || h.Host.NetRxBytes.Max[0] != 1000 {
		t.Fatalf("host %d points: %+v", len(h.Host.T), h.Host)
	}
	if len(h.States) != 2 || h.States[0].Counts != nil || h.States[0].Minutes != 5 || h.States[1].Counts == nil || h.States[1].Counts.Running != 2 || h.States[1].Minutes != 55 {
		t.Fatalf("states %+v", h.States)
	}

	var c api.ContainerMetrics
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/containers/rosdock-sample-web-1/metrics"+q, &c)
	if c.Name != "rosdock-sample-web-1" || c.Container.Step != 300 || len(c.Container.T) != 10 || c.Container.CPUMilli.Max[0] != 400 || c.Container.MemoryLimit[0] != 1<<30 {
		t.Fatalf("container %+v", c)
	}

	// Without a range the last 24 hours; a range before the retention or no range is refused.
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/metrics", &h)
	if h.To != h.Now || h.To-h.From != 24*3600 {
		t.Fatalf("default range %+v", h.MetricsRange)
	}
	// A to ahead of now, from a page whose clock is off, still gives the last 24 hours.
	getJSON(t, p.handler, cookie, fmt.Sprintf("/api/hosts/%s/metrics?to=%d", ownHost, time.Now().Add(48*time.Hour).Unix()), &h)
	if h.To != h.Now || h.To-h.From != 24*3600 {
		t.Fatalf("a to ahead of now: %+v", h.MetricsRange)
	}
	// A range longer than a month has no states: they come per minute.
	getJSON(t, p.handler, cookie, fmt.Sprintf("/api/hosts/%s/metrics?from=%d&to=%d", ownHost, to-api.MaxStateSpan-60, to), &h)
	if h.States != nil || h.Host.Step != 1800 || len(h.Host.T) != 2 {
		t.Fatalf("a long range: %d runs, %d points", len(h.States), len(h.Host.T))
	}
	getJSON(t, p.handler, cookie, fmt.Sprintf("/api/hosts/%s/metrics?from=%d&to=%d", ownHost, to-api.MaxStateSpan, to), &h)
	if h.States == nil {
		t.Fatal("a month has no states")
	}
	// A range longer than a year is cut at its old end: more day tables than SQLite puts
	// together in one query would fail.
	getJSON(t, p.handler, cookie, fmt.Sprintf("/api/hosts/%s/metrics?from=%d&to=%d", ownHost, to-3*api.MaxSpan, to), &h)
	if h.To != to || h.From != to-api.MaxSpan || h.States != nil || len(h.Host.T) != 1 {
		t.Fatalf("a range of three years: %+v, %d points", h.MetricsRange, len(h.Host.T))
	}
	// The limit of SQLite itself: values on 600 days are 600 daily tables, more than it puts
	// together in one query; a range over all of them is cut to a year and still answers.
	var days []protocol.MetricsRecord
	for d := range int64(600) {
		days = append(days, protocol.MetricsRecord{Host: &protocol.HostSample{Time: to - (d+1)*86400 - 1800, CPUs: 2, MemoryBytes: 4 << 30}})
	}
	if _, err := p.metrics.Add(ctx, ownHost, days); err != nil {
		t.Fatal(err)
	}
	getJSON(t, p.handler, cookie, fmt.Sprintf("/api/hosts/%s/metrics?from=%d", ownHost, to-600*86400-3600), &h)
	if h.To-h.From != api.MaxSpan || len(h.Host.T) < 365 {
		t.Fatalf("600 days of values: %+v, %d points", h.MetricsRange, len(h.Host.T))
	}
	for _, c := range []struct {
		path   string
		status int
	}{
		{"/api/hosts/" + ownHost + "/metrics?from=10&to=5", http.StatusBadRequest},
		{"/api/hosts/" + ownHost + "/metrics?from=x", http.StatusBadRequest},
		{"/api/hosts/" + ownHost + "/metrics?from=1&to=2", http.StatusBadRequest},
		{fmt.Sprintf("/api/hosts/%s/metrics?from=%d", ownHost, time.Now().Add(time.Hour).Unix()), http.StatusBadRequest},
		{"/api/hosts/missing.example.org/metrics", http.StatusNotFound},
		{"/api/hosts/" + ownHost + "/containers/missing/metrics", http.StatusNotFound},
	} {
		if w := call(p.handler, http.MethodGet, c.path, "", "Cookie", cookie); w.Code != c.status {
			t.Errorf("%s: %d, want %d", c.path, w.Code, c.status)
		}
	}
	// Only with a session.
	if w := call(p.handler, http.MethodGet, "/api/hosts/"+ownHost+"/metrics", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("without a session: %d", w.Code)
	}
}

// D-174, step 5b: the host list carries what the containers of each host use, now and over
// 24 hours, sorts by it and keeps only hosts above a share.
func TestHostListUsage(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, _ := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	// Ahead of the values the own host measures itself, so that it is the newest.
	at := time.Now().Add(4 * time.Minute).Unix()
	if _, err := p.metrics.Add(context.Background(), ownHost, []protocol.MetricsRecord{{Host: &protocol.HostSample{
		Time: at, CPUs: 4, MemoryBytes: 1000, ContainersCPUMilli: 1000, ContainersMemoryBytes: 750}}}); err != nil {
		t.Fatal(err)
	}
	var page api.Page[api.HostRow]
	getJSON(t, p.handler, cookie, "/api/hosts?sort=-memory", &page)
	if len(page.Items) != 1 || page.Items[0].Usage == nil {
		t.Fatalf("list %+v", page.Items)
	}
	u := page.Items[0].Usage
	// The value may lie in the next quarter hour, past the line; the line is TestUsage's.
	if u.At != at-at%10 || u.Stale || *u.CPU != 25 || *u.Memory != 75 || len(u.CPU24h) != 96 || len(u.Memory24h) != 96 {
		t.Fatalf("usage %+v", u)
	}
	for _, c := range []struct {
		filter string
		hosts  int
	}{
		{"memory-50", 1}, {"memory-80", 0}, {"cpu-20", 1}, {"cpu-50", 0},
	} {
		getJSON(t, p.handler, cookie, "/api/hosts?sort=-cpu&usage="+c.filter, &page)
		if page.Total != c.hosts {
			t.Errorf("usage=%s: %d hosts, want %d", c.filter, page.Total, c.hosts)
		}
	}
	for _, bad := range []string{"disk-80", "memory-0", "memory-100", "memory", "memory-x", "memory-080", "memory-+80"} {
		if w := call(p.handler, http.MethodGet, "/api/hosts?usage="+bad, "", "Cookie", cookie); w.Code != http.StatusBadRequest {
			t.Errorf("usage=%s: %d, want 400", bad, w.Code)
		}
	}
}

// D-174, step 6a: a threshold in the file of the host and a value above it make a finding,
// told by the check of the thresholds; the value below again takes it away.
func TestThresholdFinding(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, _ := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	commitFiles(t, p, map[string]string{rosdockyml.AgentPath(ownHost): "metrics:\n  threshold_minutes: 1\n  thresholds:\n    host_cpu_percent: { warning: 50, error: 95 }\n"})
	// Ahead of the values the own host measures itself, so that it is the newest; one minute is
	// a single value of the interval of 60 seconds.
	add := func(at int64, cpuMilli int64) {
		t.Helper()
		if _, err := p.metrics.Add(context.Background(), ownHost, []protocol.MetricsRecord{{Host: &protocol.HostSample{
			Time: at, CPUs: 4, MemoryBytes: 1000, ContainersCPUMilli: cpuMilli, ContainersMemoryBytes: 100}}}); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().Add(3 * time.Minute).Unix()
	add(at, 3000) // 75 %
	p.thresholds.Flush(context.Background())
	flushFindings(p)
	page := getAs[api.FindingsPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/findings")
	var got *api.FindingRow
	for i := range page.Findings {
		if page.Findings[i].Code == findings.CodeMetricsHostCPU {
			got = &page.Findings[i]
		}
	}
	if got == nil || got.Level != findings.Warning || got.Kind != findings.KindHost || got.Object != ownHost ||
		got.Params["limit"] != "50" || got.Params["minutes"] != "1" {
		t.Fatalf("finding %+v in %+v", got, page.Findings)
	}
	add(at+60, 1000) // 25 %
	p.thresholds.Flush(context.Background())
	flushFindings(p)
	page = getAs[api.FindingsPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/findings")
	for _, f := range page.Findings {
		if f.Code == findings.CodeMetricsHostCPU {
			t.Fatalf("still there: %+v", f)
		}
	}
	// A change of the settings checks again, without a delivery.
	commitFiles(t, p, map[string]string{rosdockyml.AgentPath(ownHost): "metrics:\n  threshold_minutes: 1\n  thresholds:\n    host_cpu_percent: { warning: 20 }\n"})
	p.thresholds.Flush(context.Background())
	flushFindings(p)
	page = getAs[api.FindingsPage](t, p.handler, cookie, "/api/hosts/"+ownHost+"/findings")
	got = nil
	for i := range page.Findings {
		if page.Findings[i].Code == findings.CodeMetricsHostCPU {
			got = &page.Findings[i]
		}
	}
	if got == nil || got.Params["limit"] != "20" {
		t.Fatalf("after the change: %+v in %+v", got, page.Findings)
	}
}
