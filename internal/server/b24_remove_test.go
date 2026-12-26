package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
)

// B2.4, D-189: removing a stack goes only through the route of the class confirm, with the name
// of the stack typed; the job names what the person chose. The archive is listed and read, and
// an entry is deleted for good behind a reconfirmation and its typed name.
func TestRemoveAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS, "ROSDOCK_DOCKER_STACKS_DIR="+t.TempDir())
	commitFiles(t, p, map[string]string{
		ownHost + "/app/compose.yaml":                          "services:\n  app:\n    image: nginx\n",
		agents.ArchiveFolder(ownHost, "old") + "/compose.yaml": "services:\n  old:\n    image: nginx\n",
		agents.ArchiveFolder(ownHost, "old") + "/.env":         "sops_version=3.13.3\nX=ENC[AES256_GCM,data:x]\n",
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
	remove := "/api/confirm/stacks/" + ownHost + "/app/remove"
	deleteOld := "/api/confirm/archive/" + ownHost + "/old/delete"
	send(http.MethodPost, remove, api.RemoveInput{Confirm: "app", Archive: true}, http.StatusForbidden, "auth.reconfirm.required")
	send(http.MethodPost, deleteOld, api.ArchiveDeleteInput{Confirm: "old"}, http.StatusForbidden, "auth.reconfirm.required")

	var preview api.RemovePreview
	if err := json.Unmarshal(send(http.MethodGet, "/api/stacks/"+ownHost+"/app/remove/preview", nil, http.StatusOK, ""), &preview); err != nil ||
		preview.Project != "app" || !preview.InRepo || preview.Containers == nil || preview.Volumes == nil || preview.VolumesSure {
		t.Fatalf("preview %+v %v", preview, err)
	}
	send(http.MethodGet, "/api/stacks/"+ownHost+"/none/remove/preview", nil, http.StatusNotFound, api.CodeStackNotFound)

	// The archive, read like the files of a stack: the encrypted .env is listed, never sent.
	var list agents.ArchiveList
	if err := json.Unmarshal(send(http.MethodGet, "/api/archive", nil, http.StatusOK, ""), &list); err != nil ||
		len(list.Items) != 1 || list.Items[0].Host != ownHost || list.Items[0].Name != "old" || list.Items[0].Files != 2 {
		t.Fatalf("archive %+v %v", list, err)
	}
	var files agents.StackFiles
	if err := json.Unmarshal(send(http.MethodGet, "/api/archive/"+ownHost+"/old/files", nil, http.StatusOK, ""), &files); err != nil || len(files.Files) != 2 {
		t.Fatalf("files %+v %v", files, err)
	}
	var file agents.FileContent
	if err := json.Unmarshal(send(http.MethodGet, "/api/archive/"+ownHost+"/old/files/compose.yaml", nil, http.StatusOK, ""), &file); err != nil ||
		file.Content == "" {
		t.Fatalf("file %+v %v", file, err)
	}
	send(http.MethodGet, "/api/archive/"+ownHost+"/old/files/.env", nil, http.StatusUnprocessableEntity, api.CodeEditorRefused)
	send(http.MethodGet, "/api/archive/"+ownHost+"/none/files", nil, http.StatusNotFound, api.CodeArchiveNotFound)
	send(http.MethodGet, "/api/archive/"+ownHost+"/Bad/files", nil, http.StatusBadRequest, api.CodeEditorInvalid)

	w := call(p.handler, http.MethodPost, "/api/confirm/session", `{"password":"`+testPassword+`"}`,
		"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json")
	var session struct {
		CSRF string `json:"csrf"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &session); err != nil || w.Code != http.StatusOK {
		t.Fatalf("confirm: %d %v", w.Code, err)
	}
	csrf = session.CSRF
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName {
			cookie = c.Name + "=" + c.Value // confirming renews the session
		}
	}
	send(http.MethodPost, remove, api.RemoveInput{Confirm: "ap", Archive: true}, http.StatusBadRequest, api.CodeRemoveNameMismatch)
	send(http.MethodPost, "/api/confirm/stacks/"+ownHost+"/none/remove", api.RemoveInput{Confirm: "none", Archive: true},
		http.StatusConflict, agents.CodeRemoveNotInRepo)
	var answer api.DeployAnswer
	if err := json.Unmarshal(send(http.MethodPost, remove, api.RemoveInput{Confirm: "app", Archive: true, Volumes: true}, http.StatusAccepted, ""),
		&answer); err != nil || answer.Job == "" {
		t.Fatalf("remove: %+v %v", answer, err)
	}
	var job agents.JobView
	if err := json.Unmarshal(send(http.MethodGet, "/api/jobs/"+answer.Job, nil, http.StatusOK, ""), &job); err != nil {
		t.Fatal(err)
	}
	if job.Kind != protocol.KindStackRemove || job.Stack != "app" || job.Remove == nil || !job.Remove.Archive || !job.Remove.Volumes {
		t.Fatalf("job: %+v", job)
	}

	send(http.MethodPost, deleteOld, api.ArchiveDeleteInput{Confirm: "app"}, http.StatusBadRequest, api.CodeRemoveNameMismatch)
	send(http.MethodPost, deleteOld, api.ArchiveDeleteInput{Confirm: "old"}, http.StatusNoContent, "")
	send(http.MethodPost, deleteOld, api.ArchiveDeleteInput{Confirm: "old"}, http.StatusNotFound, api.CodeArchiveNotFound)
	if err := json.Unmarshal(send(http.MethodGet, "/api/archive", nil, http.StatusOK, ""), &list); err != nil || len(list.Items) != 0 {
		t.Fatalf("archive after delete %+v %v", list, err)
	}
}
