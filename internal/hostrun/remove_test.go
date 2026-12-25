package hostrun

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/rosdock/rosdock/internal/protocol"
)

func (e *deployEnv) remove(params protocol.RemoveParams) protocol.JobResult {
	e.t.Helper()
	b, _ := json.Marshal(e.setup)
	if err := os.WriteFile(filepath.Join(e.data, "fake.json"), b, 0o600); err != nil {
		e.t.Fatal(err)
	}
	_ = os.Remove(e.docker.calls)
	j := job(e.t, protocol.ClassQueued, protocol.KindStackRemove, params, time.Now().Add(time.Hour))
	j.Stack = "shop"
	if _, ok := Check(j, time.Now()); !ok {
		e.t.Fatal("Check refused stack.remove")
	}
	return Run(context.Background(), e.host, j)
}

func removeData(t *testing.T, res protocol.JobResult) protocol.RemoveData {
	t.Helper()
	var d protocol.RemoveData
	if len(res.Data) > 0 {
		if err := res.DecodeData(&d); err != nil {
			t.Fatal(err)
		}
		if err := d.Check(); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// D-189: down for the project of the stack, the volumes only when asked; then the files rosdock
// wrote and nobody changed go, with the folders left empty; data and changed files stay.
func TestRemoveStack(t *testing.T) {
	for _, volumes := range []bool{false, true} {
		e := newDeployEnv(t)
		e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx"}}}`}
		e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n"), file("conf/app.conf", "a\n"),
			file("conf/edited.conf", "b\n")}}
		if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded {
			t.Fatal(res)
		}
		dir := filepath.Join(e.stacks, "shop")
		if err := os.WriteFile(filepath.Join(dir, "conf", "edited.conf"), []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "data", "db"), []byte("data\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		e.docker.before = []container.Summary{summary("01", "web", "running")}
		res := e.remove(protocol.RemoveParams{Volumes: volumes})
		d := removeData(t, res)
		if res.Status != protocol.JobSucceeded || d.Project != "shop" || d.Removed != 2 || !slices.Equal(d.Kept, []string{"conf/edited.conf"}) || d.Folder {
			t.Fatalf("volumes %v: %+v %+v", volumes, res, d)
		}
		want := "down --remove-orphans"
		if volumes {
			want += " --volumes"
		}
		if calls := e.calls(); !slices.Equal(calls, []string{want}) {
			t.Errorf("volumes %v: calls %q", volumes, calls)
		}
		raw := e.rawCalls()
		if len(raw) != 1 || !strings.Contains(raw[0], "--project-name shop") || strings.Contains(raw[0], "--file") {
			t.Errorf("down must name the project and no file: %q", raw)
		}
		for p, keep := range map[string]bool{"compose.yaml": false, "conf/app.conf": false, "conf/edited.conf": true, "data/db": true} {
			if _, err := os.Stat(filepath.Join(dir, p)); (err == nil) != keep {
				t.Errorf("%s: exists %v", p, err == nil)
			}
		}
		if _, err := os.Stat(filepath.Join(e.data, manifestName("shop"))); !os.IsNotExist(err) {
			t.Errorf("the manifest stays: %v", err)
		}
		if !strings.Contains(e.link.text(), "docker compose down") {
			t.Errorf("log %q", e.link.text())
		}
	}
}

// D-189: with nothing else in it the folder of the stack goes too.
func TestRemoveStackFolderGone(t *testing.T) {
	e := newDeployEnv(t)
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx"}}}`}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n"), file("a/b/c.conf", "c\n")}}
	if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded {
		t.Fatal(res)
	}
	res := e.remove(protocol.RemoveParams{})
	if d := removeData(t, res); res.Status != protocol.JobSucceeded || d.Removed != 2 || !d.Folder {
		t.Fatalf("%+v %+v", res, d)
	}
	if _, err := os.Stat(filepath.Join(e.stacks, "shop")); !os.IsNotExist(err) {
		t.Errorf("the folder stays: %v", err)
	}
}

// D-189: a failed down deletes nothing.
func TestRemoveDownFailed(t *testing.T) {
	e := newDeployEnv(t)
	e.setup = fakeSetup{Config: `{"name":"shop","services":{"web":{"image":"nginx"}}}`}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n")}}
	if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded {
		t.Fatal(res)
	}
	e.setup.Fail = "down"
	res := e.remove(protocol.RemoveParams{})
	// No data: the server takes data with a failed job only from a deploy.
	if res.Status != protocol.JobFailed || res.Code != protocol.ResultStepFailed || res.Params["step"] != protocol.StepDown || len(res.Data) != 0 {
		t.Fatalf("%+v", res)
	}
	if _, err := os.Stat(filepath.Join(e.stacks, "shop", "compose.yaml")); err != nil {
		t.Errorf("a file went: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.data, manifestName("shop"))); err != nil {
		t.Errorf("the manifest went: %v", err)
	}
}

// D-189: the project is that of the containers of the folder, else the one the last deploy
// noted, else the name of the stack; refused are two projects in one folder, a project with
// containers of another folder and the project of rosdock's own container.
func TestRemoveProject(t *testing.T) {
	dir := "/stacks/shop"
	c := func(id, project, wd string) container.Summary {
		return container.Summary{ID: (id + strings.Repeat("0", 64))[:64], Labels: map[string]string{labelProject: project, labelWorkingDir: wd}}
	}
	for _, tc := range []struct {
		name        string
		all         []container.Summary
		noted, self string
		project     string
		tied        bool
		code        string
	}{
		{"containers", []container.Summary{c("a1", "myshop", dir), c("a2", "myshop", dir+"/")}, "", "", "myshop", true, ""},
		{"noted", nil, "noted", "", "noted", true, ""},
		{"stack", nil, "", "", "shop", false, ""},
		{"two projects", []container.Summary{c("a1", "one", dir), c("a2", "two", dir)}, "", "", "", false, ResultRemoveAmbiguous},
		{"foreign", []container.Summary{c("a1", "shop", "/elsewhere")}, "", "", "shop", false, protocol.ResultProjectForeign},
		{"foreign noted", []container.Summary{c("a1", "noted", "/elsewhere")}, "noted", "", "noted", false, protocol.ResultProjectForeign},
		{"self", []container.Summary{c("abcdef012345", "shop", dir)}, "", "abcdef012345", "shop", false, ResultRemoveSelf},
		{"self by full ID", []container.Summary{c("abcdef012345", "shop", dir)}, "", ("abcdef012345" + strings.Repeat("0", 64))[:64], "shop", false, ResultRemoveSelf},
		{"not self", []container.Summary{c("a1", "shop", dir)}, "", "abcdef012345", "shop", true, ""},
		{"bad label", []container.Summary{c("a1", "Bad Name", dir)}, "", "", "", false, ResultRemoveProjectInvalid},
	} {
		project, tied, code := removeProject(tc.all, dir, "shop", tc.noted, tc.self)
		if project != tc.project || tied != tc.tied || code != tc.code {
			t.Errorf("%s: %q %v %q, want %q %v %q", tc.name, project, tied, code, tc.project, tc.tied, tc.code)
		}
	}
}

// D-189: --volumes only for a project that a container in the folder or a deploy of rosdock
// ties to it; else volumes of that name may be another's, and nothing is taken down.
func TestRemoveVolumesUnsure(t *testing.T) {
	e := newDeployEnv(t)
	res := e.remove(protocol.RemoveParams{Volumes: true})
	if res.Status != protocol.JobFailed || res.Code != ResultRemoveVolumesUnsure || len(res.Data) != 0 {
		t.Fatalf("%+v", res)
	}
	if calls := e.calls(); len(calls) != 0 {
		t.Errorf("calls %q", calls)
	}
	// Without the volumes it goes: down by the name of the stack.
	if res := e.remove(protocol.RemoveParams{}); res.Status != protocol.JobSucceeded {
		t.Fatalf("%+v", res)
	}
}

// The ID of the own container comes from the mounts Docker makes from its folder.
func TestContainerOfMounts(t *testing.T) {
	id := strings.Repeat("ab12", 16)
	mounts := "22 1 0:21 / / rw - overlay overlay rw\n" +
		"30 22 8:1 /var/lib/docker/containers/" + id + "/resolv.conf /etc/resolv.conf rw - ext4 /dev/sda1 rw\n"
	if got := containerOfMounts(mounts); got != id {
		t.Errorf("got %q", got)
	}
	for _, m := range []string{"", "22 1 0:21 / / rw - overlay overlay rw\n",
		"30 22 8:1 /var/lib/docker/containers/" + id[:60] + "/hosts /etc/hosts rw - ext4 /dev/sda1 rw\n",
		"30 22 8:1 /var/lib/docker/containers/" + id + "/config.v2.json /x rw - ext4 /dev/sda1 rw\n"} {
		if got := containerOfMounts(m); got != "" {
			t.Errorf("%q: got %q", m, got)
		}
	}
}

// D-189: the project of a deploy stays in the manifest, for a remove without containers.
func TestDeployNotesProject(t *testing.T) {
	e := newDeployEnv(t)
	e.setup = fakeSetup{Config: `{"name":"myshop","services":{"web":{"image":"nginx"}}}`}
	e.link.payload = protocol.Payload{Files: []protocol.PayloadFile{file("compose.yaml", "services: {}\n")}}
	if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded {
		t.Fatal(res)
	}
	if man, err := loadManifest(e.host.Data, "shop"); err != nil || man.Project != "myshop" {
		t.Fatalf("%+v %v", man, err)
	}
	// The next deploy keeps it.
	if res := e.run(protocol.DeployParams{}); res.Status != protocol.JobSucceeded {
		t.Fatal(res)
	}
	if man, _ := loadManifest(e.host.Data, "shop"); man.Project != "myshop" {
		t.Fatalf("%+v", man)
	}
	res := e.remove(protocol.RemoveParams{})
	if d := removeData(t, res); res.Status != protocol.JobSucceeded || d.Project != "myshop" {
		t.Fatalf("%+v %+v", res, d)
	}
}
