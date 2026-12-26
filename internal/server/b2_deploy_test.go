package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// B2.1, D-176: a deploy that gains access to the host is refused on the route of the session
// and taken on the route of the class confirm after a reconfirmation; the job can be read.
func TestDeployAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS, "ROSDOCK_DOCKER_STACKS_DIR="+t.TempDir())
	commitFiles(t, p, map[string]string{
		rosdockyml.GlobalPath:         "queue:\n  max_parallel: 1\n",
		ownHost + "/app/compose.yaml": "services:\n  app:\n    image: nginx\n",
	})
	commit := p.agents.Config().Commit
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
	priv := []protocol.Access{{Service: "app", Kind: protocol.AccessPrivileged}}
	stack := "/api/stacks/" + ownHost + "/app/deploy"

	send(http.MethodPost, stack, api.DeployInput{Commit: "abc"}, http.StatusBadRequest, api.CodeDeployInvalid)
	send(http.MethodPost, "/api/stacks/"+ownHost+"/none/deploy", api.DeployInput{Commit: commit}, http.StatusUnprocessableEntity, agents.CodeDeployNotInRepo)
	send(http.MethodPost, stack, api.DeployInput{Commit: commit, Allowed: priv}, http.StatusConflict, agents.CodeDeployConfirmNeeded)
	// The route of the class confirm needs the reconfirmation (prompt 5.2).
	send(http.MethodPost, "/api/confirm"+stack[len("/api"):], api.DeployInput{Commit: commit, Allowed: priv}, http.StatusForbidden, "auth.reconfirm.required")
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
	var answer api.DeployAnswer
	if err := json.Unmarshal(send(http.MethodPost, "/api/confirm"+stack[len("/api"):], api.DeployInput{Commit: commit, Allowed: priv, RemoveOrphans: true},
		http.StatusAccepted, ""), &answer); err != nil || answer.Job == "" {
		t.Fatalf("deploy: %+v %v", answer, err)
	}
	send(http.MethodPost, stack, api.DeployInput{Commit: commit}, http.StatusConflict, "stack.busy")

	var job agents.JobView
	if err := json.Unmarshal(send(http.MethodGet, "/api/jobs/"+answer.Job, nil, http.StatusOK, ""), &job); err != nil {
		t.Fatal(err)
	}
	if job.Kind != protocol.KindStackDeploy || job.Agent != ownHost || job.Stack != "app" || job.Commit != commit ||
		job.Confirmed == nil || len(job.Confirmed.Gained) != 1 || job.Confirmed.Gained[0] != priv[0] || !job.Confirmed.RemoveOrphans {
		t.Fatalf("job: %+v", job)
	}
	var page agents.LogPage
	if err := json.Unmarshal(send(http.MethodGet, "/api/jobs/"+answer.Job+"/log?after=0", nil, http.StatusOK, ""), &page); err != nil || page.Entries == nil {
		t.Fatalf("log: %+v %v", page, err)
	}
	send(http.MethodGet, "/api/jobs/"+answer.Job+"/log?after=x", nil, http.StatusBadRequest, api.CodeJobInvalid)
	send(http.MethodGet, "/api/jobs/nope", nil, http.StatusNotFound, api.CodeJobNotFound)
	send(http.MethodGet, "/api/jobs/nope/log", nil, http.StatusNotFound, api.CodeJobNotFound)
	// The deploy is open and does not watch: no deploy of the stack watched yet (D-187).
	if b := bytes.TrimSpace(send(http.MethodGet, "/api/stacks/"+ownHost+"/app/last-deploy", nil, http.StatusOK, "")); string(b) != "null" {
		t.Fatalf("last deploy without one: %s", b)
	}
}
