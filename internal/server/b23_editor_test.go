package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
)

// B2.3, D-188: the routes of the editor read the files of a stack from the repository, never the
// content of a file with secrets; saving needs the CSRF token, names the state it was edited from
// and refuses what it must not write. The check of the host itself is tested in package agents.
func TestEditorAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS, "ROSDOCK_DOCKER_STACKS_DIR="+t.TempDir())
	const canary = "canary-pw-77a1"
	commitFiles(t, p, map[string]string{
		ownHost + "/app/compose.yaml": "services:\n  app:\n    image: nginx\n",
		ownHost + "/app/conf/a.conf":  "a\n",
		ownHost + "/app/db.key":       canary + "\n",
		ownHost + "/app/.env":         "PW=" + canary + "\n",
	})
	commitFiles(t, p, map[string]string{ownHost + "/app/conf/a.conf": "a2\n"})
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	stack := "/api/stacks/" + ownHost + "/app"
	var all strings.Builder
	send := func(method, path string, body any, want int, code string, hdr ...string) []byte {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		h := append([]string{"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}, hdr...)
		w := call(p.handler, method, path, string(b), h...)
		all.WriteString(w.Body.String())
		if w.Code != want || code != "" && errCode(w) != code {
			t.Fatalf("%s %s %s: %d %s, want %d %s", method, path, b, w.Code, w.Body, want, code)
		}
		if want == http.StatusOK && method == http.MethodGet && w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control %q", path, w.Header().Get("Cache-Control"))
		}
		return w.Body.Bytes()
	}

	var files agents.StackFiles
	if err := json.Unmarshal(send(http.MethodGet, stack+"/files", nil, http.StatusOK, ""), &files); err != nil {
		t.Fatal(err)
	}
	oid := map[string]string{}
	for _, f := range files.Files {
		oid[f.Path] = f.OID
	}
	if files.Commit == "" || len(files.Files) != 4 || oid["conf/a.conf"] == "" || oid[".env"] != "" || oid["db.key"] != "" {
		t.Fatalf("files: %+v", files)
	}
	var fc agents.FileContent
	if err := json.Unmarshal(send(http.MethodGet, stack+"/files/conf/a.conf", nil, http.StatusOK, ""), &fc); err != nil || fc.Content != "a2\n" {
		t.Fatalf("file: %+v %v", fc, err)
	}
	send(http.MethodGet, stack+"/files/.env", nil, http.StatusUnprocessableEntity, api.CodeEditorRefused)
	send(http.MethodGet, stack+"/files/db.key", nil, http.StatusUnprocessableEntity, api.CodeEditorRefused)
	send(http.MethodGet, stack+"/files/conf%2F..%2F..%2Fother%2Fx", nil, http.StatusUnprocessableEntity, api.CodeEditorRefused)
	send(http.MethodGet, stack+"/files/nope.txt", nil, http.StatusNotFound, api.CodeEditorNotFound)
	send(http.MethodGet, stack+"/files/conf/a.conf?commit="+strings.Repeat("a", 40), nil, http.StatusNotFound, api.CodeEditorCommit)
	send(http.MethodGet, "/api/stacks/nope.example.org/app/files", nil, http.StatusNotFound, api.CodeHostNotFound)
	send(http.MethodGet, "/api/stacks/"+ownHost+"/none/files", nil, http.StatusNotFound, api.CodeStackNotFound)

	raw := send(http.MethodGet, stack+"/history?limit=1", nil, http.StatusOK, "")
	var h agents.StackHistory
	if err := json.Unmarshal(raw, &h); err != nil || h.Total != 2 || len(h.Items) != 1 {
		t.Fatalf("history: %+v %v", h, err)
	}
	// The names of the API: status and path of each change, as the browser reads them.
	var names struct {
		Items []struct {
			Changes []map[string]string `json:"changes"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &names); err != nil || len(names.Items[0].Changes) == 0 ||
		names.Items[0].Changes[0]["status"] == "" || names.Items[0].Changes[0]["path"] == "" {
		t.Fatalf("history changes: %s %v", raw, err)
	}
	send(http.MethodGet, stack+"/history?limit=x", nil, http.StatusBadRequest, api.CodeEditorInvalid)
	send(http.MethodGet, stack+"/history?offset=-1", nil, http.StatusBadRequest, api.CodeEditorInvalid)
	var first agents.CommitChanges
	if err := json.Unmarshal(send(http.MethodGet, stack+"/commits/"+h.Items[0].Commit, nil, http.StatusOK, ""), &first); err != nil ||
		len(first.Files) != 1 || first.Files[0].Path != "conf/a.conf" || first.Files[0].Old == nil || *first.Files[0].Old != "a\n" {
		t.Fatalf("commit: %+v %v", first, err)
	}
	send(http.MethodGet, stack+"/commits/abc", nil, http.StatusBadRequest, api.CodeEditorInvalid)

	// Saving: a stale state is a conflict, a file with secrets is refused, a request out of form
	// is invalid; none of them saves anything.
	head := p.repo.Head().Commit
	var res agents.SaveResult
	if err := json.Unmarshal(send(http.MethodPut, stack+"/files", api.SaveInput{Base: files.Commit, Files: []api.SaveFileInput{
		{Path: "conf/a.conf", OID: strings.Repeat("0", 40), Content: "mine\n"}}}, http.StatusOK, ""), &res); err != nil ||
		res.Commit != "" || len(res.Conflicts) != 1 || res.Conflicts[0].OID != oid["conf/a.conf"] {
		t.Fatalf("conflict: %+v %v", res, err)
	}
	send(http.MethodPut, stack+"/files", api.SaveInput{Base: files.Commit, Files: []api.SaveFileInput{{Path: ".env", Content: "PW=x\n"}}},
		http.StatusUnprocessableEntity, api.CodeEditorRefused)
	send(http.MethodPut, stack+"/files", api.SaveInput{Base: "HEAD", Files: []api.SaveFileInput{{Path: "a", Content: "x"}}},
		http.StatusBadRequest, api.CodeEditorInvalid)
	send(http.MethodPut, stack+"/files", map[string]any{"base": files.Commit, "files": []any{}, "extra": 1}, http.StatusBadRequest, "http.bad_json")
	if err := json.Unmarshal(send(http.MethodPut, stack+"/files", api.SaveInput{Base: files.Commit, Files: []api.SaveFileInput{
		{Path: "conf/a.conf", OID: oid["conf/a.conf"], Content: "a2\n"}}}, http.StatusOK, ""), &res); err != nil || !res.Unchanged {
		t.Fatalf("unchanged: %+v %v", res, err)
	}
	send(http.MethodPost, stack+"/files/restore", api.RestoreInput{Path: "never.txt"}, http.StatusNotFound, api.CodeEditorNotFound)
	send(http.MethodPost, stack+"/files/restore", api.RestoreInput{Path: ".env"}, http.StatusUnprocessableEntity, api.CodeEditorRefused)
	// Without the CSRF token nothing is saved (M-UI-03).
	w := call(p.handler, http.MethodPut, stack+"/files", `{"base":"`+files.Commit+`","files":[{"path":"b.txt","content":"b"}]}`,
		"Cookie", cookie, "Origin", testUIURL, "Content-Type", "application/json")
	if w.Code != http.StatusForbidden {
		t.Errorf("without CSRF: %d %s", w.Code, w.Body)
	}
	if p.repo.Head().Commit != head {
		t.Error("something was saved")
	}

	// A body names at most 200 files and 200 reasons: reading stops there, before the rest
	// becomes values in memory (M-AVAIL-01).
	many := strings.Repeat("{},", 200) + "{}"
	send(http.MethodPut, stack+"/files", json.RawMessage(`{"base":"`+files.Commit+`","files":[`+many+`]}`), http.StatusBadRequest, "http.bad_json")
	var reasons strings.Builder
	for i := range 201 {
		fmt.Fprintf(&reasons, `"f%d":"x",`, i)
	}
	send(http.MethodPost, stack+"/files/restore", json.RawMessage(`{"path":"a","reasons":{`+strings.TrimSuffix(reasons.String(), ",")+`}}`),
		http.StatusBadRequest, "http.bad_json")
	huge := `{"base":"` + files.Commit + `","files":[` + strings.Repeat("{},", 8<<20/3) + `{}]}`
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	w = call(p.handler, http.MethodPut, stack+"/files", huge, "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
	runtime.ReadMemStats(&after)
	if w.Code != http.StatusBadRequest {
		t.Errorf("8 MiB of files: %d %s", w.Code, w.Body)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 64<<20 {
		t.Errorf("8 MiB of files took %d MiB", n>>20)
	}

	// Old texts come with the values of the secret files the stack has now blacked out (D-188).
	commitFiles(t, p, map[string]string{ownHost + "/app/conf/b.conf": "pw " + canary + "\n"})
	oldCommit := p.repo.Head().Commit
	commitFiles(t, p, map[string]string{ownHost + "/app/conf/b.conf": "pw ${PW}\n"})
	if err := json.Unmarshal(send(http.MethodGet, stack+"/files/conf/b.conf?commit="+oldCommit, nil, http.StatusOK, ""), &fc); err != nil ||
		fc.Content != "pw ***\n" || !fc.Masked {
		t.Errorf("old file: %+v %v", fc, err)
	}
	var masked agents.CommitChanges
	if err := json.Unmarshal(send(http.MethodGet, stack+"/commits/"+p.repo.Head().Commit, nil, http.StatusOK, ""), &masked); err != nil ||
		len(masked.Files) != 1 || masked.Files[0].Old == nil || *masked.Files[0].Old != "pw ***\n" || !masked.Files[0].Masked {
		t.Errorf("commit: %+v %v", masked, err)
	}
	if strings.Contains(all.String(), canary) {
		t.Error("an answer holds the content of a file with secrets")
	}
}
