package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
)

// B2.4 PR 2a, D-189: the files of an archived stack are saved on the route of the editor's
// form, in a session, without a host; an entry whose .env cannot be decrypted is not saved, as
// rosdock cannot tell whether a value of it would stand readable.
func TestArchiveSaveAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS, "ROSDOCK_DOCKER_STACKS_DIR="+t.TempDir())
	commitFiles(t, p, map[string]string{
		agents.ArchiveFolder(ownHost, "notes") + "/compose.yaml": "services:\n  notes:\n    image: nginx\n",
		agents.ArchiveFolder(ownHost, "old") + "/compose.yaml":   "services:\n  old:\n    image: nginx\n",
		agents.ArchiveFolder(ownHost, "old") + "/.env":           "sops_version=3.13.3\nX=ENC[AES256_GCM,data:x]\n",
	})
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	send := func(method, path string, body any, want int, code string) []byte {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		w := call(p.handler, method, path, string(b), "Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
		if w.Code != want || code != "" && errCode(w) != code {
			t.Fatalf("%s %s %s: %d %s, want %d %s", method, path, b, w.Code, w.Body, want, code)
		}
		return w.Body.Bytes()
	}
	read := func(name string) agents.StackFiles {
		t.Helper()
		var files agents.StackFiles
		if err := json.Unmarshal(send(http.MethodGet, "/api/archive/"+ownHost+"/"+name+"/files", nil, http.StatusOK, ""), &files); err != nil {
			t.Fatal(err)
		}
		return files
	}
	oid := func(f agents.StackFiles, path string) string {
		for _, e := range f.Files {
			if e.Path == path {
				return e.OID
			}
		}
		t.Fatalf("no %s in %+v", path, f)
		return ""
	}

	// Refused before gitleaks runs: a stale object is a conflict, a reason is invalid here, an
	// entry that is not there is not found, and a .env that cannot be decrypted stops saving.
	notes := read("notes")
	var res agents.SaveResult
	stale := api.SaveInput{Base: notes.Commit, Files: api.SaveFiles{{Path: "compose.yaml", OID: strings.Repeat("0", 40), Content: "x\n"}}}
	if err := json.Unmarshal(send(http.MethodPut, "/api/archive/"+ownHost+"/notes/files", stale, http.StatusOK, ""), &res); err != nil ||
		res.Commit != "" || len(res.Conflicts) != 1 || res.Conflicts[0].OID != oid(notes, "compose.yaml") {
		t.Fatalf("conflict: %+v %v", res, err)
	}
	reasons := api.SaveInput{Base: notes.Commit, Files: api.SaveFiles{{Path: "a.txt", Content: "a\n"}}, Reasons: map[string]string{"a.txt": "a test value"}}
	send(http.MethodPut, "/api/archive/"+ownHost+"/notes/files", reasons, http.StatusBadRequest, api.CodeEditorInvalid)
	send(http.MethodPut, "/api/archive/"+ownHost+"/none/files", api.SaveInput{Base: notes.Commit, Files: api.SaveFiles{{Path: "a.txt", Content: "a\n"}}},
		http.StatusNotFound, api.CodeArchiveNotFound)
	old := read("old")
	send(http.MethodPut, "/api/archive/"+ownHost+"/old/files", api.SaveInput{Base: old.Commit, Files: api.SaveFiles{{Path: "notes.md", Content: "n\n"}}},
		http.StatusUnprocessableEntity, agents.CodeDeployDecrypt)
	restore := "/api/archive/" + ownHost + "/notes/files/restore"
	send(http.MethodPost, restore, api.RestoreInput{Path: "compose.yaml"}, http.StatusNotFound, api.CodeEditorNotFound)
	send(http.MethodPost, restore, api.RestoreInput{Path: "compose.yaml", Reasons: map[string]string{"compose.yaml": "a test value"}},
		http.StatusBadRequest, api.CodeEditorInvalid)
	send(http.MethodPost, "/api/archive/"+ownHost+"/none/files/restore", api.RestoreInput{Path: "a.txt"}, http.StatusNotFound, api.CodeArchiveNotFound)
	if p.repo.Head().Commit != notes.Commit {
		t.Fatal("a refused save made a commit")
	}

	// Saved: gitleaks checks the file, no host is asked.
	needPrograms(t, "ROSDOCK_TEST_GITLEAKS")
	body := api.SaveInput{Base: notes.Commit, Files: api.SaveFiles{{Path: "compose.yaml", OID: oid(notes, "compose.yaml"), Content: "services: {}\n"}}}
	if err := json.Unmarshal(send(http.MethodPut, "/api/archive/"+ownHost+"/notes/files", body, http.StatusOK, ""), &res); err != nil ||
		res.Commit == "" || len(res.Saved) != 1 {
		t.Fatalf("save: %+v %v", res, err)
	}
	// A made-up value, joined at run time, so that the scan of this repository finds no
	// assignment in the source; the project rule of gitleaks finds it in the file saved.
	const canary = "canary-pw-3b6e1d"
	var found agents.SaveResult
	leak := api.SaveInput{Base: res.Commit, Files: api.SaveFiles{{Path: "compose.yaml", OID: res.Objects["compose.yaml"],
		Content: "services:\n  db:\n    image: postgres\n    environment:\n      POSTGRES_PASSWORD: " + canary + "\n"}}}
	if err := json.Unmarshal(send(http.MethodPut, "/api/archive/"+ownHost+"/notes/files", leak, http.StatusOK, ""), &found); err != nil ||
		found.Commit != "" || len(found.Leaks) != 1 {
		t.Fatalf("finding: %+v %v", found, err)
	}
}
