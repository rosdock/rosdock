package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/tokens"
)

// commitFiles writes files into the repository as a person would and reloads the settings.
func commitFiles(t *testing.T, p *parts, files map[string]string) {
	t.Helper()
	ctx := context.Background()
	if _, err := p.repo.Commit(ctx, repo.Change{Action: "test", Author: "rosdock-user", Trigger: "rosdock-user",
		Build: func(context.Context, *repo.Snapshot) (repo.Edit, error) {
			e := repo.Edit{Write: map[string]repo.File{}, Subject: "test"}
			for path, data := range files {
				e.Write[path] = repo.File{Data: []byte(data)}
			}
			return e, nil
		}}); err != nil {
		t.Fatal(err)
	}
	p.agents.ReloadConfig(ctx)
}

// D-93, D-98: the site of an agent comes from its machine; a site in sites that contradicts
// it counts for the scope of no token.
func TestMachineSiteScope(t *testing.T) {
	p := testParts(t)
	invite(t, p, "nas.zingst.example.org", "zingst")
	invite(t, p, "vm.example.org", "")
	commitFiles(t, p, map[string]string{
		rosdockyml.GlobalPath:                          "sites:\n  zingst:\n    agents: [nas.zingst.example.org]\nmachines:\n  pve2:\n    site: berlin\n",
		rosdockyml.AgentPath("nas.zingst.example.org"): "machine:\n  name: pve2\n",
		rosdockyml.AgentPath("vm.example.org"):         "machine:\n  name: pve2\n  kind: vm\n  vmid: 101\n",
	})
	zingst := mustToken(t, p, tokens.CreateRequest{Name: "zingst", Rights: []string{tokens.RightRead}, Sites: []string{"zingst"}})
	berlin := mustToken(t, p, tokens.CreateRequest{Name: "berlin", Rights: []string{tokens.RightRead}, Sites: []string{"berlin"}})
	byName := mustToken(t, p, tokens.CreateRequest{Name: "names", Rights: []string{tokens.RightRead}, Names: []string{"nas.*"}})
	for _, c := range []struct {
		token, agent string
		want         int
	}{
		{zingst, "nas.zingst.example.org", http.StatusNotFound}, // contradiction: no site counts
		{berlin, "nas.zingst.example.org", http.StatusNotFound},
		{byName, "nas.zingst.example.org", http.StatusOK}, // a name pattern still does
		{berlin, "vm.example.org", http.StatusOK},         // the site of its machine
		{zingst, "vm.example.org", http.StatusNotFound},
	} {
		if w := call(p.handler, http.MethodGet, "/api/v1/agents/"+c.agent, "", bearer(c.token)...); w.Code != c.want {
			t.Errorf("%s with token %s: %d, want %d", c.agent, c.token[:8], w.Code, c.want)
		}
	}
	// A contradicting site cannot be used to invite the agent again either.
	inv := mustToken(t, p, tokens.CreateRequest{Name: "inv", Rights: []string{tokens.RightInvite}, Sites: []string{"zingst"}})
	if w := call(p.handler, http.MethodPost, "/api/v1/agents/nas.zingst.example.org/invite", `{"site":"zingst"}`,
		append(bearer(inv), "Content-Type", "application/json")...); w.Code != http.StatusForbidden && w.Code != http.StatusNotFound {
		t.Errorf("invite with a contradicting site: %d %s", w.Code, w.Body)
	}
}
