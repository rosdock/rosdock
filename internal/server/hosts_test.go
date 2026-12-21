package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
)

// ownHostServer is a server whose own host replays rec, with its repository worker and
// its collector running and the first state in.
func ownHostServer(t *testing.T, rec dockertest.Recording, env ...string) (*parts, *dockertest.Daemon) {
	t.Helper()
	d := dockertest.Start(t, rec)
	p := ownHostParts(t, filepath.Join(t.TempDir(), "data"), d, env...)
	ctx, cancel := context.WithCancel(context.Background())
	repoDone, localDone := make(chan struct{}), make(chan struct{})
	go func() { p.repo.Run(ctx); close(repoDone) }()
	go func() { p.agents.RunLocal(ctx); close(localDone) }()
	t.Cleanup(func() { cancel(); <-repoDone; <-localDone })
	waitFor(t, "state of the own host", func() bool { // the first state holds all containers
		objs, _, _ := p.agents.State(ownHost)
		return objs != nil && len(objs.Containers) > 0
	})
	return p, d
}

func getJSON(t *testing.T, h http.Handler, cookie, path string, v any) {
	t.Helper()
	w := call(h, http.MethodGet, path, "", "Cookie", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
}

// Prompt 6.18, 9, architecture 7.2: the host pages read the state of every host, agents
// and the own host alike, filtered, sorted and in pages on the server, with the hidden
// values as *** and what uses each volume, image and network.
func TestHostsAPI(t *testing.T) {
	p, d := ownHostServer(t, dockertest.LXCFS)
	invite(t, p, "a.example.org", "")
	id, _ := login(t, p.handler)
	cookie := auth.CookieName + "=" + id

	var hosts api.Page[api.HostRow]
	getJSON(t, p.handler, cookie, "/api/hosts", &hosts)
	if hosts.Total != 2 || hosts.Items[0].Name != "a.example.org" || hosts.Items[1].Name != ownHost {
		t.Fatalf("hosts: %+v", hosts)
	}
	own := hosts.Items[1]
	if !own.Own || own.Reach != "connected" || own.Counts.Containers != 3 || own.Counts.Running != 2 || own.DockerVersion != "29.10.2" {
		t.Fatalf("own host: %+v", own)
	}
	if a := hosts.Items[0]; a.Own || a.Reach != "never" || a.Counts.Containers != 0 {
		t.Fatalf("agent: %+v", a)
	}
	getJSON(t, p.handler, cookie, "/api/hosts?sort=-name&limit=1", &hosts)
	if hosts.Total != 2 || len(hosts.Items) != 1 || hosts.Items[0].Name != ownHost {
		t.Fatalf("sorted page: %+v", hosts)
	}
	getJSON(t, p.handler, cookie, "/api/hosts?q=ROSDOCK&offset=0", &hosts)
	if hosts.Total != 1 || hosts.Items[0].Name != ownHost {
		t.Fatalf("filter: %+v", hosts)
	}
	getJSON(t, p.handler, cookie, "/api/hosts?offset=5", &hosts)
	if hosts.Total != 2 || len(hosts.Items) != 0 || hosts.Items == nil {
		t.Fatalf("beyond the end: %+v", hosts)
	}
	for _, q := range []string{"sort=size", "limit=0", "limit=501", "offset=-1", "x=1", "q=a&q=b", "q=" + strings.Repeat("a", 300)} {
		if w := call(p.handler, http.MethodGet, "/api/hosts?"+q, "", "Cookie", cookie); w.Code != http.StatusBadRequest || errCode(w) != api.CodeListInvalid {
			t.Errorf("?%s: %d %s", q, w.Code, errCode(w))
		}
	}

	var host api.HostDetail
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost, &host)
	if host.Host == nil || host.Host.CPUs != 1 || host.Counts.Volumes != 2 || host.Counts.OrphanedVolumes != 1 ||
		host.Counts.Images != 2 || host.Counts.OrphanedImages != 0 || host.Counts.Networks != 5 || host.Collected.IsZero() {
		t.Fatalf("host: %+v %+v", host, host.Counts)
	}
	if w := call(p.handler, http.MethodGet, "/api/hosts/missing.example.org/containers", "", "Cookie", cookie); w.Code != http.StatusNotFound || errCode(w) != api.CodeHostNotFound {
		t.Fatalf("unknown host: %d %s", w.Code, errCode(w))
	}

	var containers api.Page[api.ContainerRow]
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/containers", &containers)
	if containers.Total != 3 || containers.Items[0].Name != "rosdock-sample-exited" || containers.Items[1].Project != "rosdock-sample" {
		t.Fatalf("containers: %+v", containers)
	}
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/containers?state=running&q=web", &containers)
	if containers.Total != 1 || containers.Items[0].Service != "web" {
		t.Fatalf("running web: %+v", containers)
	}
	for socket, want := range map[string]int{"true": 0, "false": 3} { // none of the recording has the socket
		if getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/containers?socket="+socket, &containers); containers.Total != want {
			t.Errorf("socket=%s: %d containers, want %d", socket, containers.Total, want)
		}
	}
	if w := call(p.handler, http.MethodGet, "/api/hosts/"+ownHost+"/containers?socket=maybe", "", "Cookie", cookie); w.Code != http.StatusBadRequest {
		t.Errorf("socket=maybe: %d", w.Code)
	}

	web := d.ID("rosdock-sample-web-1")
	for _, key := range []string{"rosdock-sample-web-1", web} {
		w := call(p.handler, http.MethodGet, "/api/hosts/"+ownHost+"/containers/"+key, "", "Cookie", cookie)
		var c api.ContainerDetail
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &c) != nil || c.Container.ID != web {
			t.Fatalf("container %s: %d", key, w.Code)
		}
		if strings.Contains(w.Body.String(), dockertest.Canary) || !slices.Contains(c.Container.Env, "DB_PASSWORD=***") {
			t.Fatalf("container %s shows a secret or hides too little", key)
		}
	}
	for _, key := range []string{"nothing", web[:12], strings.Repeat("0", 64)} {
		if w := call(p.handler, http.MethodGet, "/api/hosts/"+ownHost+"/containers/"+key, "", "Cookie", cookie); w.Code != http.StatusNotFound || errCode(w) != protocol.ResultNoContainer {
			t.Errorf("container %s: %d %s", key, w.Code, errCode(w))
		}
	}

	// D-78: the history of the stopped container, from StartedAt and FinishedAt of Docker.
	var hist agents.History
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/containers/rosdock-sample-exited/history", &hist)
	if len(hist.Entries) != 2 || hist.Entries[0].Kind != agents.HistoryStart || hist.Entries[1].Kind != agents.HistoryStop ||
		hist.Entries[1].ExitCode == nil || *hist.Entries[1].ExitCode != 3 ||
		hist.Entries[1].Time.Format(time.RFC3339Nano) != "2026-12-12T19:35:24.24Z" || len(hist.Unknown) != 0 {
		t.Fatalf("history: %+v", hist)
	}
	if w := call(p.handler, http.MethodGet, "/api/hosts/"+ownHost+"/containers/gone/history", "", "Cookie", cookie); w.Code != http.StatusNotFound {
		t.Fatalf("history of an unknown container: %d", w.Code)
	}

	var volumes api.Page[api.VolumeRow]
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/volumes?orphaned=true", &volumes)
	if volumes.Total != 1 || volumes.Items[0].Name != "rosdock-sample-orphan" || len(volumes.Items[0].UsedBy) != 0 {
		t.Fatalf("orphaned volumes: %+v", volumes)
	}
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/volumes?orphaned=false", &volumes)
	if volumes.Total != 1 || !slices.Equal(volumes.Items[0].UsedBy, []string{"rosdock-sample-web-1"}) || volumes.Items[0].Project != "rosdock-sample" {
		t.Fatalf("used volumes: %+v", volumes)
	}
	if w := call(p.handler, http.MethodGet, "/api/hosts/"+ownHost+"/volumes?orphaned=yes", "", "Cookie", cookie); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid flag: %d", w.Code)
	}

	var images api.Page[api.ImageRow]
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/images?sort=-size", &images)
	if images.Total != 2 {
		t.Fatalf("images: %+v", images)
	}
	for _, i := range images.Items {
		if i.Orphaned || len(i.UsedBy) == 0 {
			t.Fatalf("image %v: %+v", i.Tags, i)
		}
	}
	if images.Items[0].SizeBytes < images.Items[1].SizeBytes {
		t.Fatal("images not sorted by size")
	}

	var networks api.Page[api.NetworkRow]
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/networks?q=front", &networks)
	if networks.Total != 1 || len(networks.Items[0].Members) != 1 || networks.Items[0].Members[0].Container != "rosdock-sample-web-1" ||
		networks.Items[0].Members[0].IPv4 == "" {
		t.Fatalf("front network: %+v", networks)
	}
	getJSON(t, p.handler, cookie, "/api/hosts/"+ownHost+"/networks?empty=true", &networks)
	for _, n := range networks.Items {
		if !n.Empty || len(n.Members) != 0 || (n.Name != "host" && n.Name != "none") {
			t.Fatalf("empty networks: %+v", networks)
		}
	}
	if networks.Total != 2 {
		t.Fatalf("%d empty networks", networks.Total)
	}
}

// Prompt 6.18, D-82, M-DOCKER-03: a reveal answers the plaintext once, with no-store,
// audited without the value; at most 30 a minute per session.
func TestRevealAPI(t *testing.T) {
	p, d := ownHostServer(t, dockertest.NoLXCFS)
	id, csrf := login(t, p.handler)
	h := []string{"Cookie", auth.CookieName + "=" + id, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}
	path := "/api/hosts/" + ownHost + "/containers/rosdock-sample-web-1/reveal"

	start := time.Now()
	w := call(p.handler, http.MethodPost, path, `{"value":{"kind":"env","name":"DB_PASSWORD"}}`, h...)
	var data protocol.RevealData
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &data) != nil || len(data.Values) != 1 || data.Values[0].Value != dockertest.Canary {
		t.Fatalf("reveal: %d %s", w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control %q", w.Header().Get("Cache-Control"))
	}
	w = call(p.handler, http.MethodPost, path, `{"all":true}`, h...)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &data) != nil || len(data.Values) < 5 {
		t.Fatalf("reveal all: %d %s", w.Code, w.Body)
	}
	for body, want := range map[string]string{
		`{}`: api.CodeRevealInvalid,
		`{"all":true,"value":{"kind":"env","name":"TZ"}}`: api.CodeRevealInvalid,
		`{"value":{"kind":"env","name":"NOPE"}}`:          protocol.ResultNoValue,
	} {
		if w := call(p.handler, http.MethodPost, path, body, h...); errCode(w) != want {
			t.Errorf("%s: %d %s, want %s", body, w.Code, errCode(w), want)
		}
	}
	if w := call(p.handler, http.MethodPost, "/api/hosts/"+ownHost+"/containers/gone/reveal", `{"all":true}`, h...); w.Code != http.StatusNotFound || errCode(w) != protocol.ResultNoContainer {
		t.Fatalf("unknown container: %d %s", w.Code, errCode(w))
	}
	entries, _, err := p.audit.Query(context.Background(), audit.Filter{Code: audit.ContainerRevealed})
	if err != nil || len(entries) != 3 {
		t.Fatalf("audit: %d %v", len(entries), err)
	}
	if b, _ := json.Marshal(entries); strings.Contains(string(b), dockertest.Canary) {
		t.Fatal("the canary is in the audit log")
	}

	// 3 of 30 are used; the 31st within the minute is refused, before any job. The limit fills
	// up again with the real clock, one every 2 seconds: on a slow runner a few more pass.
	for i := 3; i < 30; i++ {
		if w := call(p.handler, http.MethodPost, path, `{"value":{"kind":"env","name":"TZ"}}`, h...); w.Code != http.StatusOK {
			t.Fatalf("reveal %d: %d %s", i+1, w.Code, errCode(w))
		}
	}
	extra := 0
	for w = call(p.handler, http.MethodPost, path, `{"all":true}`, h...); w.Code == http.StatusOK; w = call(p.handler, http.MethodPost, path, `{"all":true}`, h...) {
		if extra++; time.Duration(extra) > time.Since(start)/(2*time.Second)+1 {
			t.Fatalf("%d reveals over the limit passed within %v", extra, time.Since(start))
		}
	}
	if w.Code != http.StatusTooManyRequests || errCode(w) != api.CodeRevealLimited || w.Header().Get("Retry-After") == "" {
		t.Fatalf("reveal over the limit: %d %s", w.Code, errCode(w))
	}
	// Another session has its own limit.
	id2, csrf2 := login(t, p.handler)
	if w := call(p.handler, http.MethodPost, path, `{"all":true}`, "Cookie", auth.CookieName+"="+id2, "Origin", testUIURL,
		"X-CSRF-Token", csrf2, "Content-Type", "application/json"); w.Code != http.StatusOK {
		t.Fatalf("other session: %d %s", w.Code, errCode(w))
	}
	_ = d
}

// Prompt 9: a host page follows its host through the event stream, topic hosts.
func TestHostEvents(t *testing.T) {
	d := dockertest.Start(t, dockertest.LXCFS)
	p := ownHostParts(t, filepath.Join(t.TempDir(), "data"), d)
	srv := httptest.NewServer(p.handler)
	defer srv.Close()
	id, _ := login(t, p.handler)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/events?topics=hosts", nil)
	req.Host = "rosdock.example.com"
	req.Header.Set("Cookie", auth.CookieName+"="+id)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream: %d", resp.StatusCode)
	}
	found := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		event := ""
		for sc.Scan() {
			line := sc.Text()
			if e, ok := strings.CutPrefix(line, "event: "); ok {
				event = e
			}
			if data, ok := strings.CutPrefix(line, "data: "); ok && event == "host" && strings.Contains(data, `"name":"`+ownHost+`"`) {
				found <- true
				return
			}
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.agents.RunLocal(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	select {
	case <-found:
	case <-time.After(10 * time.Second):
		t.Fatal("no host event for the own host")
	}
}
