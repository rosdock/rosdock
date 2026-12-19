package server

import (
	"net/http"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// D-145: how a person gets to a host, also to the server's own, is set in the UI with a commit
// and an audit entry without the link and the command; each wrong part has its own error.
func TestHostAccess(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	put := func(host, body string) (int, string) {
		w := call(p.handler, http.MethodPut, "/api/hosts/"+host+"/access", body, "Cookie", cookie, "X-CSRF-Token", csrf,
			"Origin", testUIURL, "Content-Type", "application/json")
		return w.Code, errCode(w)
	}
	get := func() *api.HostAccess {
		return getAs[api.HostDetail](t, p.handler, cookie, "/api/hosts/"+ownHost).Access
	}
	if a := get(); a != nil {
		t.Fatalf("at first: %+v", a)
	}
	want := rosdockyml.Access{SSH: "root@192.168.9.1", URL: "https://mesh.example.org/?node=1", Command: "./update.sh {stack}"}
	if code, e := put(ownHost, `{"ssh":"root@192.168.9.1","url":"https://mesh.example.org/?node=1","command":"./update.sh {stack}"}`); code != http.StatusNoContent {
		t.Fatalf("set: %d %s", code, e)
	}
	if a := get(); a == nil || a.Access != want || a.SSHLink != "ssh://root@192.168.9.1" {
		t.Fatalf("after the change: %+v", a)
	}
	if a, ok := getAs[api.UpdatesPage](t, p.handler, cookie, "/api/updates").Access[ownHost]; !ok || a.Access != want {
		t.Errorf("on the update page: %+v", a)
	}
	head := p.repo.Status().Head
	for body, want := range map[string]string{
		`{"ssh":"root@192.1768.9.1"}`:      api.CodeHostSSH,
		`{"ssh":"-oProxyCommand=id"}`:      api.CodeHostSSH,
		`{"url":"javascript:alert(1)"}`:    api.CodeHostURL,
		`{"url":"mesh.example.org"}`:       api.CodeHostURL,
		`{"command":"./a.sh\n./b.sh"}`:     api.CodeHostCommand,
		`{"command":"curl https://***@x"}`: api.CodeHostCommand,
	} {
		if code, e := put(ownHost, body); code != http.StatusBadRequest || e != want {
			t.Errorf("%s: %d %s", body, code, e)
		}
	}
	if code, e := put("gone.example.org", `{"ssh":"root@nas"}`); code != http.StatusNotFound {
		t.Errorf("unknown host: %d %s", code, e)
	}
	if a := get(); p.repo.Status().Head != head || a == nil || a.Access != want {
		t.Error("a refused change was written")
	}
	if code, _ := put(ownHost, `{}`); code != http.StatusNoContent || get() != nil || p.repo.Status().Head == head {
		t.Errorf("removed: %d, now %+v", code, get())
	}
	if n := auditCount(t, p, audit.HostAccessChanged); n != 2 {
		t.Errorf("%d audit entries", n)
	}
}
