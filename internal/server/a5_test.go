package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/export"
)

// 6.17, D-140: the export from the real answers of Docker. Each export is in the audit log
// with its scope and options; the anonymised one holds no name of the host, and none holds
// the secret of the recording.
func TestExportAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.Proxy)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	h := []string{"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}
	post := func(body string) (int, string) {
		w := call(p.handler, http.MethodPost, "/api/export", body, h...)
		return w.Code, w.Body.String()
	}

	code, body := post(`{"scope":"host","hosts":["` + ownHost + `"],"format":"json","anonymized":false,"stack_names":true}`)
	var plain export.Export
	if code != http.StatusOK || json.Unmarshal([]byte(body), &plain) != nil {
		t.Fatalf("plain: %d %s", code, body)
	}
	if plain.Instance != ownHost || plain.Anonymized || len(plain.Hosts) != 1 || plain.Hosts[0].Name != ownHost || len(plain.Hosts[0].Containers) == 0 ||
		len(plain.Hosts[0].Routes) == 0 || strings.Contains(body, dockertest.Canary) {
		t.Fatalf("plain export: %s", body)
	}

	code, body = post(`{"scope":"all","hosts":[],"format":"svg","anonymized":true,"stack_names":false,"pictures":"each"}`)
	var anon export.Export
	if code != http.StatusOK || json.Unmarshal([]byte(body), &anon) != nil {
		t.Fatalf("anonymised: %d %s", code, body)
	}
	if anon.Instance != export.AnonInstance || !anon.Anonymized || len(anon.Hosts) != 1 || strings.Contains(body, dockertest.Canary) {
		t.Fatalf("anonymised export: %s", body)
	}
	for _, real := range []string{"rosdock.example", "example.org"} {
		if strings.Contains(body, real) {
			t.Errorf("%q in the anonymised export", real)
		}
	}
	for _, c := range plain.Hosts[0].Containers {
		if strings.Contains(body, `"`+c.Name+`"`) {
			t.Errorf("container %s in the anonymised export", c.Name)
		}
	}

	// The report and the table of the findings, and the table of the hosts, are made from the
	// same data by the browser (D-146).
	for _, f := range []string{api.FormatMarkdown, api.FormatCSV, api.FormatHostsCSV} {
		if code, body := post(`{"scope":"all","hosts":[],"format":"` + f + `","anonymized":true,"stack_names":true}`); code != http.StatusOK ||
			!strings.Contains(body, `"anonymized":true`) || !strings.Contains(body, `"findings":`) {
			t.Errorf("%s: %d %s", f, code, body)
		}
		// What the host list shows, for the table of the hosts.
		if !strings.Contains(body, `"reach":"connected"`) || !strings.Contains(body, `"own":true`) {
			t.Errorf("%s without the state of the host: %s", f, body)
		}
	}

	for _, bad := range []string{
		`{"scope":"all","format":"md","anonymized":true,"pictures":"one"}`,
		`{"scope":"host","hosts":[],"format":"json","anonymized":true}`,
		`{"scope":"all","hosts":["` + ownHost + `"],"format":"json","anonymized":true}`,
		`{"scope":"selection","hosts":[],"format":"json","anonymized":true}`,
		`{"scope":"all","format":"pdf","anonymized":true}`,
		`{"scope":"all","format":"png","anonymized":true}`,
		`{"scope":"all","format":"json","anonymized":true,"pictures":"one"}`,
		`{"scope":"all","format":"json","anonymized":false,"stack_names":false}`,
		`{"scope":"all","format":"json","anonymized":true,"unknown":1}`,
	} {
		if code, body := post(bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", bad, code, body)
		}
	}
	if code, body := post(`{"scope":"selection","hosts":["missing.example.org"],"format":"json","anonymized":true}`); code != http.StatusNotFound ||
		!strings.Contains(body, api.CodeHostNotFound) {
		t.Fatalf("unknown host: %d %s", code, body)
	}
	if w := call(p.handler, http.MethodPost, "/api/export", `{"scope":"all","format":"json","anonymized":true}`, "Cookie", cookie,
		"Content-Type", "application/json"); w.Code == http.StatusOK {
		t.Fatal("exported without the CSRF token")
	}
	if w := call(p.handler, http.MethodPost, "/api/export", `{"scope":"all","format":"json","anonymized":true}`, "Origin", testUIURL,
		"Content-Type", "application/json"); w.Code == http.StatusOK {
		t.Fatal("exported without a session")
	}

	entries, _, err := p.audit.Query(context.Background(), audit.Filter{Code: audit.ExportCreated})
	if err != nil || len(entries) != 5 {
		t.Fatalf("audit: %v %+v", err, entries)
	}
	byFormat := map[string]audit.Entry{}
	for _, e := range entries {
		byFormat[e.Params["format"]] = e
	}
	if e := byFormat["json"]; e.Agent != ownHost || e.Params["anonymized"] != "false" || e.Params["scope"] != "host" || e.Params["hosts"] != "1" ||
		e.Params["stack_names"] != "true" {
		t.Errorf("audit of the plain export: %+v", e)
	}
	if e := byFormat["svg"]; e.Agent != "" || e.Params["anonymized"] != "true" || e.Params["stack_names"] != "false" || e.Params["pictures"] != "each" ||
		e.Params["scope"] != "all" {
		t.Errorf("audit of the anonymised export: %+v", e)
	}
	if e := byFormat["md"]; e.Params["scope"] != "all" || e.Params["hosts"] != "1" || e.Params["pictures"] != "" || byFormat["csv"].Code == "" || byFormat[api.FormatHostsCSV].Code == "" {
		t.Errorf("audit of the findings: %+v", byFormat)
	}
}
