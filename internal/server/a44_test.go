package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/dockerapi/dockertest"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/imageupd"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/updates"
)

// D-129: the update page groups every container of the recording by its image, with no
// secret in the answer; "Check now" says why it cannot run (the loop of the service does
// not run in this test, so no registry is asked); all images come with their age.
func TestUpdatesAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.Proxy)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id

	w := call(p.handler, http.MethodGet, "/api/updates", "", "Cookie", cookie)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), dockertest.Canary) {
		t.Fatalf("updates: %d %s", w.Code, w.Body)
	}
	page := getAs[api.UpdatesPage](t, p.handler, cookie, "/api/updates")
	containers := 0
	for _, g := range page.Groups {
		if g.Image == "" || len(g.Containers) == 0 {
			t.Fatalf("group without image or containers: %+v", g)
		}
		for _, c := range g.Containers {
			containers++
			if c.Host != ownHost || c.Update.State == "" {
				t.Fatalf("container of a group: %+v", c)
			}
			// Nothing was checked: no container can have an update yet.
			if c.Update.State == imageupd.StateUpdate || c.Update.State == imageupd.StateNewer {
				t.Fatalf("an update without a check: %+v", c)
			}
		}
	}
	objs, _, _ := p.agents.State(ownHost)
	if containers != len(objs.Containers) || page.Counts.Update != 0 || page.Counts.Newer != 0 {
		t.Fatalf("%d containers in groups, host has %d; counts %+v", containers, len(objs.Containers), page.Counts)
	}

	// D-139: the same containers by stack; without an update no stack has a command, and a
	// container of a stack carries its project.
	inStacks := 0
	for i, st := range page.Stacks {
		if st.Host != ownHost || len(st.Containers) == 0 || st.Command != "" {
			t.Fatalf("stack %d: %+v", i, st)
		}
		for _, c := range st.Containers {
			inStacks++
			if c.Project != st.Project || c.Image == "" {
				t.Fatalf("container of stack %q: %+v", st.Project, c)
			}
		}
	}
	if inStacks != len(objs.Containers) {
		t.Fatalf("%d containers in stacks, host has %d", inStacks, len(objs.Containers))
	}

	h := []string{"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf}
	if w := call(p.handler, http.MethodPost, "/api/updates/check", "", h...); w.Code != http.StatusConflict || errCode(w) != api.CodeUpdatesOff {
		t.Fatalf("check now without the loop: %d %s", w.Code, w.Body)
	}
	if w := call(p.handler, http.MethodPost, "/api/updates/check", "", "Cookie", cookie); w.Code == http.StatusConflict || w.Code == http.StatusAccepted {
		t.Fatalf("check now without the CSRF token: %d", w.Code)
	}

	// D-141: a stack or an image checked by hand; the list is checked first.
	hj := append([]string{"Content-Type", "application/json"}, h...)
	for _, body := range []string{`{"refs":[]}`, `{"refs":["a b"]}`, `{"refs":["nginx` + strings.Repeat("x", 520) + `"]}`} {
		if w := call(p.handler, http.MethodPost, "/api/updates/check/refs", body, hj...); w.Code != http.StatusBadRequest || errCode(w) != api.CodeUpdatesRefsInvalid {
			t.Errorf("check refs %s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := call(p.handler, http.MethodPost, "/api/updates/check/refs", `{"refs":["docker.io/library/nginx:1"]}`, hj...); w.Code != http.StatusConflict || errCode(w) != api.CodeUpdatesOff {
		t.Fatalf("check refs without the loop: %d %s", w.Code, w.Body)
	}

	// D-141: the containers of a host by stack keep a stack together, those outside last.
	byStack := getAs[api.Page[api.ContainerRow]](t, p.handler, cookie, "/api/hosts/"+ownHost+"/containers?group=stack&sort=-name&limit=500")
	seen, last := map[string]bool{}, ""
	for i, c := range byStack.Items {
		if c.Project != last && seen[c.Project] || last == "" && i > 0 && c.Project != "" {
			t.Fatalf("stack %q not in one piece or after those outside: %+v", c.Project, byStack.Items)
		}
		seen[c.Project], last = true, c.Project
	}
	if byStack.Total != len(objs.Containers) {
		t.Fatalf("by stack: %d of %d", byStack.Total, len(objs.Containers))
	}
	if w := call(p.handler, http.MethodGet, "/api/hosts/"+ownHost+"/containers?group=image", "", "Cookie", cookie); w.Code != http.StatusBadRequest {
		t.Errorf("unknown group: %d", w.Code)
	}

	images := getAs[api.Page[api.AllImageRow]](t, p.handler, cookie, "/api/images?sort=-age")
	if images.Total != len(objs.Images) || images.Total == 0 {
		t.Fatalf("all images: %d, host has %d", images.Total, len(objs.Images))
	}
	for i, im := range images.Items {
		if im.Host != ownHost || im.UsedBy == nil || i > 0 && im.AgeDays > images.Items[i-1].AgeDays {
			t.Fatalf("image %d: %+v", i, im)
		}
	}
	for _, q := range []string{"?sort=state", "?stale=maybe", "?orphaned=1", "?host=a&host=b"} {
		if w := call(p.handler, http.MethodGet, "/api/images"+q, "", "Cookie", cookie); w.Code != http.StatusBadRequest || errCode(w) != api.CodeListInvalid {
			t.Errorf("images%s: %d %s", q, w.Code, w.Body)
		}
	}
	// The images of the host carry the update state of their containers, as all images do.
	byID := map[string]string{}
	for _, im := range images.Items {
		byID[im.ID] = im.State
	}
	own := getAs[api.Page[api.ImageRow]](t, p.handler, cookie, "/api/hosts/"+ownHost+"/images?limit=500")
	used := 0
	for _, im := range own.Items {
		if im.Update != byID[im.ID] {
			t.Errorf("image %s of the host: update %q, all images %q", im.ID, im.Update, byID[im.ID])
		}
		if !im.Orphaned {
			used++
			if im.Update == "" {
				t.Errorf("image %s is used, but has no update state", im.ID)
			}
		}
	}
	if used == 0 {
		t.Fatal("no image in use on the host")
	}
	none := getAs[api.Page[api.AllImageRow]](t, p.handler, cookie, "/api/images?host=missing.example.org")
	if none.Total != 0 {
		t.Fatalf("images of an unknown host: %+v", none)
	}
}

// D-75, D-129: the update settings and the allowed registries are written by the UI into
// the global file, each change one commit and one audit entry; the defaults take the keys
// out again. Invalid values are refused with the key named.
func TestUpdateSettingsAPI(t *testing.T) {
	p, _ := ownHostServer(t, dockertest.LXCFS)
	id, csrf := login(t, p.handler)
	cookie := auth.CookieName + "=" + id
	h := []string{"Cookie", cookie, "Origin", testUIURL, "X-CSRF-Token", csrf, "Content-Type", "application/json"}
	put := func(path, body string) int {
		w := call(p.handler, http.MethodPut, path, body, h...)
		if w.Code != http.StatusNoContent && errCode(w) != api.CodeSettingsInvalid {
			t.Fatalf("%s %s: %d %s", path, body, w.Code, w.Body)
		}
		return w.Code
	}
	global := func() string {
		t.Helper()
		b, err := p.repo.Head().ReadFile(context.Background(), rosdockyml.GlobalPath)
		if err != nil {
			return ""
		}
		return string(b)
	}

	s := getAs[api.UpdateSettingsPage](t, p.handler, cookie, "/api/settings/updates")
	if s.Updates != rosdockyml.DefaultUpdates || s.Defaults != rosdockyml.DefaultUpdates || s.RegistriesSet ||
		len(s.Registries) != len(imageupd.DefaultRegistries()) || len(s.Known) != len(s.Registries) {
		t.Fatalf("defaults: %+v", s)
	}

	if put("/api/settings/updates", `{"check_interval_hours":12,"request_pause_seconds":5,"stale_after_days":365,"platform":"linux/arm64"}`) != http.StatusNoContent {
		t.Fatal("valid update settings refused")
	}
	for _, bad := range []string{
		`{"check_interval_hours":721,"request_pause_seconds":10,"stale_after_days":180}`,
		`{"check_interval_hours":24,"request_pause_seconds":0,"stale_after_days":180}`,
		`{"check_interval_hours":24,"request_pause_seconds":10,"stale_after_days":-1}`,
		`{"check_interval_hours":24,"request_pause_seconds":10,"stale_after_days":180,"platform":"Linux/AMD64"}`,
		`{"check_interval_hours":24,"request_pause_seconds":10,"stale_after_days":180,"platform":"linux/amd64\nregistries: []"}`,
	} {
		if put("/api/settings/updates", bad) != http.StatusBadRequest {
			t.Errorf("accepted: %s", bad)
		}
	}
	if put("/api/settings/registries", `{"registries":["ghcr.io","registry.example.org:5000"]}`) != http.StatusNoContent {
		t.Fatal("valid registries refused")
	}
	many := make([]string, rosdockyml.MaxRegistries+1)
	for i := range many {
		many[i] = `"r` + strings.Repeat("x", i%5) + string(rune('a'+i%26)) + `.example.org"`
	}
	for _, bad := range []string{
		`{"registries":["https://ghcr.io"]}`,
		`{"registries":["GHCR.io"]}`,
		`{"registries":["localhost"]}`,
		`{"registries":["ghcr.io","ghcr.io"]}`,
		`{"registries":["ghcr.io\n- evil.example.org"]}`,
		`{"registries":[` + strings.Join(many, ",") + `]}`,
	} {
		if put("/api/settings/registries", bad) != http.StatusBadRequest {
			t.Errorf("accepted: %.80s", bad)
		}
	}
	if w := call(p.handler, http.MethodPut, "/api/settings/registries", `{"registries":[]}`, "Cookie", cookie, "Content-Type", "application/json"); w.Code == http.StatusNoContent {
		t.Fatal("written without the CSRF token")
	}

	s = getAs[api.UpdateSettingsPage](t, p.handler, cookie, "/api/settings/updates")
	if s.Updates.CheckIntervalHours != 12 || s.Updates.Platform != "linux/arm64" || !s.RegistriesSet ||
		strings.Join(s.Registries, ",") != "ghcr.io,registry.example.org:5000" || s.Problem != nil {
		t.Fatalf("after saving: %+v", s)
	}
	if f := global(); !strings.Contains(f, "registries:") || !strings.Contains(f, "check_interval_hours: 12") || strings.Contains(f, "evil") {
		t.Fatalf("global file:\n%s", f)
	}
	if n, m := auditCount(t, p, audit.UpdatesChanged), auditCount(t, p, audit.RegistriesChanged); n != 1 || m != 1 {
		t.Fatalf("audit entries: %d updates, %d registries", n, m)
	}
	// Only allowed registries are checked: docker.io is not in the list any more.
	if updates.Rules(p.agents.Config()).Allowed("docker.io") || !updates.Rules(p.agents.Config()).Allowed("ghcr.io") {
		t.Fatal("the rules do not follow the list")
	}

	// The defaults take both keys out again.
	if put("/api/settings/updates", `{"check_interval_hours":24,"request_pause_seconds":10,"stale_after_days":180,"platform":""}`) != http.StatusNoContent ||
		put("/api/settings/registries", `{"registries":["`+strings.Join(imageupd.DefaultRegistries(), `","`)+`"]}`) != http.StatusNoContent {
		t.Fatal("defaults refused")
	}
	if f := global(); strings.Contains(f, "registries:") || strings.Contains(f, "updates:") {
		t.Fatalf("keys left after the defaults:\n%s", f)
	}
	s = getAs[api.UpdateSettingsPage](t, p.handler, cookie, "/api/settings/updates")
	if s.RegistriesSet || s.Updates != rosdockyml.DefaultUpdates {
		t.Fatalf("after the defaults: %+v", s)
	}

	// D-139: the links to changelogs keep their order; an invalid pattern or link is refused,
	// and an empty list takes the key out.
	if put("/api/settings/changelogs", `{"changelogs":[{"image":"ghcr.io/immich-app/*","url":"https://github.com/immich-app/immich/releases"},{"image":"nginx","url":"https://nginx.org/en/CHANGES"}]}`) != http.StatusNoContent {
		t.Fatal("valid changelogs refused")
	}
	for _, bad := range []string{
		`{"changelogs":[{"image":"nginx","url":"javascript:alert(1)"}]}`,
		`{"changelogs":[{"image":"nginx","url":"https://user:pw@example.org/"}]}`,
		`{"changelogs":[{"image":"Nginx","url":"https://nginx.org/"}]}`,
		`{"changelogs":[{"image":"nginx","url":"https://a.example/"},{"image":"docker.io/library/nginx","url":"https://b.example/"}]}`,
		`{"changelogs":[{"image":"nginx\nregistries: []","url":"https://nginx.org/"}]}`,
		`{"changelogs":[{"image":"[a-","url":"https://nginx.org/"}]}`,
	} {
		if put("/api/settings/changelogs", bad) != http.StatusBadRequest {
			t.Errorf("accepted: %s", bad)
		}
	}
	s = getAs[api.UpdateSettingsPage](t, p.handler, cookie, "/api/settings/updates")
	if len(s.Changelogs) != 2 || s.Changelogs[0].Image != "ghcr.io/immich-app/*" || s.Changelogs[1].URL != "https://nginx.org/en/CHANGES" {
		t.Fatalf("changelogs: %+v", s.Changelogs)
	}
	if n := auditCount(t, p, audit.ChangelogsChanged); n != 1 {
		t.Fatalf("audit entries for changelogs: %d", n)
	}
	if put("/api/settings/changelogs", `{"changelogs":[]}`) != http.StatusNoContent || strings.Contains(global(), "changelogs:") {
		t.Fatalf("changelogs left:\n%s", global())
	}

	// D-141: update commands of one's own, with the same checks; an empty list takes the key out.
	if put("/api/settings/update-commands", `{"update_commands":[{"stack":"immich","command":"ansible-playbook immich.yml"},{"host":"henry.example.org","container":"gitea-runner","command":"ssh henry ./runner.sh"}]}`) != http.StatusNoContent {
		t.Fatal("valid update commands refused")
	}
	for _, bad := range []string{
		`{"update_commands":[{"command":"x"}]}`,
		`{"update_commands":[{"stack":"a","image":"nginx","command":"x"}]}`,
		`{"update_commands":[{"stack":"a","command":"x\ny"}]}`,
		`{"update_commands":[{"stack":"a\nregistries: []","command":"x"}]}`,
		`{"update_commands":[{"host":"Henry!","stack":"a","command":"x"}]}`,
		`{"update_commands":[{"stack":"a","command":"curl https://***@example.org"}]}`,
	} {
		if put("/api/settings/update-commands", bad) != http.StatusBadRequest {
			t.Errorf("accepted: %s", bad)
		}
	}
	s = getAs[api.UpdateSettingsPage](t, p.handler, cookie, "/api/settings/updates")
	if len(s.Commands) != 2 || s.Commands[0].Stack != "immich" || s.Commands[1].Host != "henry.example.org" {
		t.Fatalf("update commands: %+v", s.Commands)
	}
	if n := auditCount(t, p, audit.UpdateCommandsChanged); n != 1 {
		t.Fatalf("audit entries for update commands: %d", n)
	}
	if put("/api/settings/update-commands", `{"update_commands":[]}`) != http.StatusNoContent || strings.Contains(global(), "update_commands:") {
		t.Fatalf("update commands left:\n%s", global())
	}

	// An empty list allows no registry.
	if put("/api/settings/registries", `{"registries":[]}`) != http.StatusNoContent {
		t.Fatal("empty list refused")
	}
	s = getAs[api.UpdateSettingsPage](t, p.handler, cookie, "/api/settings/updates")
	if !s.RegistriesSet || len(s.Registries) != 0 || updates.Rules(p.agents.Config()).Allowed("ghcr.io") {
		t.Fatalf("empty list: %+v", s)
	}
}
