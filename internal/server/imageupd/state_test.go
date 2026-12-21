package imageupd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/buildbase"
)

var (
	id1 = "sha256:" + strings.Repeat("a", 64)
	id2 = "sha256:" + strings.Repeat("b", 64)
	idC = "sha256:" + strings.Repeat("c", 64)
	idD = "sha256:" + strings.Repeat("d", 64)
	idE = "sha256:" + strings.Repeat("e", 64)
	now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
)

// images of a host: nginx:latest moved on from id1 to id2, a local build, authentik.
var hostImages = []protocol.Image{
	{ID: id2, Tags: []string{"nginx:latest"}, Digests: []string{"nginx@" + d2}, Created: "2026-11-01T00:00:00Z"},
	{ID: id1, Digests: []string{"nginx@" + d1}},
	{ID: idC, Tags: []string{"meinbau:latest"}, Created: "2026-10-01T00:00:00Z"},
	{ID: idD, Tags: []string{"ghcr.io/goauthentik/proxy:2025.10.1"}, Digests: []string{"ghcr.io/goauthentik/proxy@" + d3}},
	{ID: idE, Tags: []string{"app:latest"}, Created: "2026-10-01T00:00:00Z", Labels: map[string]string{LabelBase: "docker.io/library/python:3.13"}},
}

func info(image, imageID string, labels map[string]string) Info {
	return InfoOf(protocol.Container{Image: image, ImageID: imageID, Labels: labels}, NewIndex(hostImages), now)
}

var allow = Rules{Enabled: true, Allowed: func(r string) bool { return r == "docker.io" || r == "ghcr.io" }}

func results(m map[string]Result) func(string) (Result, bool) {
	return func(ref string) (Result, bool) { r, ok := m[ref]; return r, ok }
}

func TestInfoOf(t *testing.T) {
	i := info("nginx", id2, nil)
	if i.Ref.String() != "docker.io/library/nginx:latest" || len(i.Digests) != 1 || i.Digests[0] != d2 || i.TagID != id2 || i.moved() ||
		!i.Created.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("current: %+v", i)
	}
	// Docker shows the image ID because nginx:latest is another image by now
	i = info(id1, id1, nil)
	if !i.Moved || i.Ref.String() != "docker.io/library/nginx:latest" || i.Digests[0] != d1 {
		t.Errorf("moved: %+v", i)
	}
	// the name is still there, but the tag points to another image locally
	if i = info("nginx", id1, nil); !i.moved() {
		t.Errorf("tag moved: %+v", i)
	}
	if i = info("nginx", id2, map[string]string{LabelMode: " OFF ", LabelTags: `1\.\d+`, LabelBase: "alpine:3.20"}); i.Mode != "off" || i.Pattern != `1\.\d+` ||
		i.Base.String() != "docker.io/library/alpine:3.20" {
		t.Errorf("labels: %+v", i)
	}
	for _, bad := range []string{"${BASE}", "alpine@" + d1, "http://evil/"} {
		if i = info("nginx", id2, map[string]string{LabelBase: bad}); !i.BadBase || i.Base.Registry != "" {
			t.Errorf("base %q: %+v", bad, i)
		}
	}
	if i = info("nginx", id2, map[string]string{LabelMode: "weg"}); i.Mode != "" {
		t.Errorf("unknown mode kept: %q", i.Mode)
	}
	if i = InfoOf(protocol.Container{Image: "nginx", ImageID: id2}, nil, now); i.Known || i.Ref.Registry == "" {
		t.Errorf("without image list: %+v", i)
	}
}

func TestStatusOf(t *testing.T) {
	none := results(nil)
	for _, c := range []struct {
		name string
		i    Info
		r    Rules
		res  func(string) (Result, bool)
		want string
	}{
		{"local build", info("meinbau:latest", idC, nil), allow, none, StateLocal},
		{"pinned", info("nginx@"+d2, id2, nil), allow, none, StatePinned},
		{"off", info("nginx", id2, map[string]string{LabelMode: "off"}), allow, none, StateOff},
		{"unknown", InfoOf(protocol.Container{Image: "nginx", ImageID: id2}, nil, now), allow, none, StateUnknown},
		{"moved", info(id1, id1, nil), allow, none, StateMoved},
		{"skip", info("ghcr.io/goauthentik/proxy:2025.10.1", idD, nil), Rules{Enabled: true, Allowed: func(string) bool { return false }}, none, StateSkip},
		{"nocheck", info("nginx", id2, nil), Rules{Allowed: allow.Allowed}, none, StateNoCheck},
		{"pending", info("nginx", id2, nil), allow, none, StatePending},
		{"ok", info("nginx", id2, nil), allow, results(map[string]Result{"docker.io/library/nginx:latest": {Digest: d2}}), StateOK},
		{"update", info("nginx", id2, nil), allow, results(map[string]Result{"docker.io/library/nginx:latest": {Digest: d3, DigestSince: now}}), StateUpdate},
		{"newer", info("ghcr.io/goauthentik/proxy:2025.10.1", idD, nil), allow,
			results(map[string]Result{"ghcr.io/goauthentik/proxy:2025.10.1": {Digest: d3, Newer: "2025.12.0"}}), StateNewer},
		{"error", info("nginx", id2, nil), allow, results(map[string]Result{"docker.io/library/nginx:latest": {Error: ErrRateLimited}}), StateError},
	} {
		if got := StatusOf(c.i, c.r, c.res); got.State != c.want {
			t.Errorf("%s: state %q, want %q (%+v)", c.name, got.State, c.want, got)
		}
	}
	// The result is shared: a higher tag another container asked for does not count for one
	// that watches only its tag (security review A4.4).
	shared := results(map[string]Result{"ghcr.io/goauthentik/proxy:2025.10.1": {Digest: d3, Newer: "2025.12.0", NewerSince: now}})
	digestOnly := info("ghcr.io/goauthentik/proxy:2025.10.1", idD, map[string]string{LabelMode: "digest"})
	if s := StatusOf(digestOnly, allow, shared); s.State != StateOK || s.Newer != "" {
		t.Errorf("rosdock.update: digest with a shared higher tag: %+v", s)
	}
	baseDigest := info("meinbau:latest", idC, map[string]string{LabelMode: "digest", LabelBase: "alpine:3.20@" + d2})
	if s := StatusOf(baseDigest, allow, results(map[string]Result{"docker.io/library/alpine:3.20": {Digest: d2, Newer: "3.21"}})); s.State != StateOK || s.Newer != "" {
		t.Errorf("base with rosdock.update: digest and a shared higher tag: %+v", s)
	}
	// an error after a known digest keeps the state and shows the error
	s := StatusOf(info("nginx", id2, nil), allow, results(map[string]Result{"docker.io/library/nginx:latest": {Digest: d3, Error: ErrRateLimited}}))
	if s.State != StateUpdate || s.Error != ErrRateLimited {
		t.Errorf("error with digest: %+v", s)
	}
}

func TestBaseStatus(t *testing.T) {
	base := "docker.io/library/alpine:3.20"
	labels := map[string]string{LabelBase: "alpine:3.20"}
	own := info("meinbau:latest", idC, labels) // built 2026-10-01
	at := func(r Result) func(string) (Result, bool) { return results(map[string]Result{base: r}) }
	for _, c := range []struct {
		name string
		i    Info
		res  func(string) (Result, bool)
		want string
	}{
		{"base newer than image", own, at(Result{Digest: d1, Created: now, CreatedFor: d1}), StateUpdate},
		{"base older", own, at(Result{Digest: d1, Created: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), CreatedFor: d1}), StateOK},
		{"higher base tag", own, at(Result{Digest: d1, Created: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), CreatedFor: d1, Newer: "3.21"}), StateNewer},
		{"date of another digest", own, at(Result{Digest: d1, Created: now, CreatedFor: d2}), StateError},
		{"pending", own, results(nil), StatePending},
		{"fixed digest differs", info("meinbau:latest", idC, map[string]string{LabelBase: "alpine:3.20@" + d1}), at(Result{Digest: d2}), StateUpdate},
		{"fixed digest same", info("meinbau:latest", idC, map[string]string{LabelBase: "alpine:3.20@" + d1}), at(Result{Digest: d1}), StateOK},
		{"own build date unknown", info("ghcr.io/goauthentik/proxy:2025.10.1", idD, labels), at(Result{Digest: d1, Created: now, CreatedFor: d1}), StateError},
		{"invalid label", info("meinbau:latest", idC, map[string]string{LabelBase: "${BASE}"}), results(nil), StateError},
	} {
		got := StatusOf(c.i, allow, c.res)
		if got.State != c.want || !got.Local {
			t.Errorf("%s: %+v, want %s", c.name, got, c.want)
		}
	}
	// containerd store: the local build has a registry digest, the base still counts
	withDigest := info("nginx", id2, labels)
	if got := StatusOf(withDigest, allow, at(Result{Digest: d1, Created: now, CreatedFor: d1})); got.State != StateUpdate || got.Base != base {
		t.Errorf("base with registry digest: %+v", got)
	}
	// rebuilt but not recreated: moved, not the base
	if got := StatusOf(info("nginx", id1, labels), allow, results(nil)); got.State != StateMoved {
		t.Errorf("rebuilt: %+v", got)
	}
}

func TestAddWanted(t *testing.T) {
	w := map[string]*Want{}
	amd, arm := HostPlatform("x86_64"), HostPlatform("aarch64")
	AddWanted(w, info("nginx", id2, nil), allow, amd)                                                                    // latest: no tag search
	AddWanted(w, info("ghcr.io/goauthentik/proxy:2025.10.1", idD, map[string]string{LabelTags: `2025\..*`}), allow, amd) // pattern
	AddWanted(w, info("meinbau:latest", idC, map[string]string{LabelBase: "alpine:3.20"}), allow, arm)                   // base
	AddWanted(w, info("meinbau:latest", idC, map[string]string{LabelBase: "alpine:3.20@" + d1}), allow, amd)             // fixed base
	AddWanted(w, info("meinbau:latest", idC, nil), allow, amd)                                                           // local: nothing
	AddWanted(w, info("nginx", id2, map[string]string{LabelMode: "off"}), allow, amd)                                    // off: nothing
	if len(w) != 3 {
		t.Fatalf("wanted: %v", w)
	}
	if n := w["docker.io/library/nginx:latest"]; n.TagSearch || !n.Digests[d2] {
		t.Errorf("nginx: %+v", n)
	}
	if a := w["ghcr.io/goauthentik/proxy:2025.10.1"]; !a.TagSearch || a.Pattern != `2025\..*` {
		t.Errorf("authentik: %+v", a)
	}
	if b := w["docker.io/library/alpine:3.20"]; !b.TagSearch || !b.Created || b.Platforms["linux/arm64"] != arm || !b.Digests[d1] {
		t.Errorf("alpine: %+v", b)
	}
	w = map[string]*Want{}
	AddWanted(w, info("ghcr.io/goauthentik/proxy:2025.10.1", idD, map[string]string{LabelMode: "digest"}), allow, amd)
	if a := w["ghcr.io/goauthentik/proxy:2025.10.1"]; a == nil || a.TagSearch {
		t.Errorf("digest mode: %+v", a)
	}
}

func TestNeedsRecheck(t *testing.T) {
	w := &Want{Digests: map[string]bool{d1: true, d2: true}}
	for _, c := range []struct {
		res  Result
		want bool
	}{
		{Result{Digest: d3, Seen: []string{d1, d2}}, false}, // nothing new on the hosts
		{Result{Digest: d3, Seen: []string{d1}}, true},      // d2 is new and not what the registry had
		{Result{Digest: d2, Seen: []string{d1}}, false},     // the host now runs what the registry had
		{Result{Seen: []string{}}, false},                   // never a digest
	} {
		if got := NeedsRecheck(c.res, w); got != c.want {
			t.Errorf("%+v: %v", c.res, got)
		}
	}
	// One host runs what the registry had, another a digest the check did not know: that
	// one is a reason (found by the AI review).
	w3 := &Want{Digests: map[string]bool{d1: true, d2: true, d3: true}}
	if !NeedsRecheck(Result{Digest: d2, Seen: []string{d1}}, w3) {
		t.Error("an unknown digest beside the registry's own is no reason")
	}
}

type fakeReg struct {
	digests map[string]string // tag -> digest
	tags    []string
	created time.Time
	err     error
	calls   []string
}

func (f *fakeReg) Digest(_ context.Context, r Ref) (string, error) {
	f.calls = append(f.calls, "digest "+r.Tag)
	if f.err != nil {
		return "", f.err
	}
	if d, ok := f.digests[r.Tag]; ok {
		return d, nil
	}
	return "", &Error{Code: ErrNotFound}
}

func (f *fakeReg) Tags(context.Context, Ref) ([]string, error) {
	f.calls = append(f.calls, "tags")
	return f.tags, nil
}

func (f *fakeReg) Created(_ context.Context, _ Ref, _ string, p Platform) (time.Time, error) {
	f.calls = append(f.calls, "created "+p.String())
	if p.Arch == "arm64" {
		return time.Time{}, &Error{Code: ErrNoPlatform}
	}
	return f.created, nil
}

func TestCheck(t *testing.T) {
	ref, _ := ParseRef("n8nio/n8n:3.4.1")
	reg := &fakeReg{digests: map[string]string{"3.4.1": d1, "3.4.4": d2}, tags: []string{"3.4.1", "3.4.4"}}
	w := &Want{TagSearch: true, Digests: map[string]bool{d1: true}, Platforms: map[string]Platform{}}
	r, err := Check(context.Background(), reg, ref, w, Result{}, now, "")
	if err != nil || r.Digest != d1 || !r.DigestSince.Equal(now) || r.Newer != "3.4.4" || !r.NewerSince.Equal(now) || len(r.Seen) != 1 {
		t.Fatalf("first: %+v, %v", r, err)
	}
	// unchanged values keep their time
	later := now.Add(time.Hour)
	r2, _ := Check(context.Background(), reg, ref, w, r, later, "")
	if !r2.DigestSince.Equal(now) || !r2.NewerSince.Equal(now) || !r2.Checked.Equal(later) {
		t.Errorf("times: %+v", r2)
	}
	// an error keeps the last digest and the higher tag
	reg.err = &Error{Code: ErrRateLimited}
	r3, err := Check(context.Background(), reg, ref, w, r2, later, "")
	if err == nil || r3.Error != ErrRateLimited || r3.Digest != d1 || r3.Newer != "3.4.4" {
		t.Errorf("error: %+v", r3)
	}
	reg.err = nil
	// an invalid pattern is an error of its own, the digest still counts
	w.Pattern = "("
	r4, err := Check(context.Background(), reg, ref, w, Result{}, now, "")
	if err == nil || r4.Error != ErrPattern || r4.Digest != d1 {
		t.Errorf("pattern: %+v, %v", r4, err)
	}
}

func TestCheckBaseCreated(t *testing.T) {
	ref, _ := ParseRef("alpine:3.20")
	built := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	reg := &fakeReg{digests: map[string]string{"3.20": d1}, created: built}
	w := &Want{Created: true, Digests: map[string]bool{}, Platforms: map[string]Platform{"linux/amd64": HostPlatform("x86_64"), "linux/arm64": HostPlatform("aarch64")}}
	r, err := Check(context.Background(), reg, ref, w, Result{}, now, "")
	if err != nil || !r.Created.Equal(built) || r.CreatedFor != d1 {
		t.Fatalf("created: %+v, %v", r, err)
	}
	// the first platform (amd64) answers; the date is asked only when the digest changes
	reg.calls = nil
	if _, err := Check(context.Background(), reg, ref, w, r, now, ""); err != nil || strings.Contains(strings.Join(reg.calls, ","), "created") {
		t.Errorf("asked again: %v", reg.calls)
	}
	// the set platform wins; one the base lacks is an error of the build date only
	reg.calls = nil
	r, err = Check(context.Background(), reg, ref, w, Result{}, now, "linux/arm64")
	if err != nil || r.CreatedError != ErrNoPlatform || r.Digest != d1 || strings.Join(reg.calls, ",") != "digest 3.20,created linux/arm64" {
		t.Errorf("set platform: %+v, %v, %v", r, err, reg.calls)
	}
}

// D-130: the base of a self-built image comes from the Dockerfile of the stack; the label goes
// before it, and an image that the host pulled stays one.
func TestUseDockerfile(t *testing.T) {
	local, pulled := info("meinbau:latest", idC, nil), info("nginx", id2, nil)
	labelled := info("meinbau:latest", idC, map[string]string{LabelBase: "alpine:3.20"})
	const file = "nas/shop/Dockerfile"
	res := results(map[string]Result{"docker.io/library/python:3.13": {Digest: d2, Created: now, CreatedFor: d2}, "docker.io/library/nginx:latest": {Digest: d2}})
	for _, c := range []struct {
		name string
		i    Info
		b    buildbase.Base
		want Status
	}{
		{"base of a local build", local, buildbase.Base{Image: "python:3.13", File: file},
			Status{State: StateUpdate, Base: "docker.io/library/python:3.13", BaseFrom: FromDockerfile, BaseFile: file}},
		{"the label goes first", labelled, buildbase.Base{Image: "python:3.13", File: file},
			Status{State: StatePending, Base: "docker.io/library/alpine:3.20", BaseFrom: FromLabel}},
		{"a wrong label is not replaced", info("meinbau:latest", idC, map[string]string{LabelBase: "${X}"}), buildbase.Base{Image: "python:3.13", File: file},
			Status{State: StateError, Error: ErrUnknownLabel}},
		{"pulled, its service also names an image", pulled, buildbase.Base{Image: "python:3.13", File: file}, Status{State: StateOK}},
		{"built, with a digest from the containerd store", pulled, buildbase.Base{Image: "python:3.13", File: file, Always: true},
			Status{State: StateUpdate, Base: "docker.io/library/python:3.13", BaseFrom: FromDockerfile, BaseFile: file}},
		{"a reason", local, buildbase.Base{Reason: buildbase.ReasonVariable, File: file}, Status{State: StateLocal, BaseFile: file, BaseWhy: buildbase.ReasonVariable}},
		{"only a digest", local, buildbase.Base{Image: "python@" + d1, File: file}, Status{State: StateLocal, BaseFile: file, BaseWhy: buildbase.ReasonFixed}},
		{"no reference", local, buildbase.Base{Image: "http://evil/", File: file}, Status{State: StateLocal, BaseFile: file, BaseWhy: buildbase.ReasonImage}},
	} {
		got := StatusOf(c.i.UseDockerfile(c.b), allow, res)
		if got.State != c.want.State || got.Base != c.want.Base || got.BaseFrom != c.want.BaseFrom || got.BaseFile != c.want.BaseFile || got.BaseWhy != c.want.BaseWhy || got.Error != c.want.Error {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// D-164: LABEL rosdock.update.base in the Dockerfile reaches the container; the image list
// fills it in when the agent leaves it out. The standard label org.opencontainers.image.base.name
// is not read: official images set it, and an image inherits it. A container started without
// Compose says why no Dockerfile belongs to it.
func TestBaseOfImage(t *testing.T) {
	compose := map[string]string{labelProject: "shop"}
	res := results(map[string]Result{"docker.io/library/python:3.13": {Digest: d2, Created: now, CreatedFor: d2}})
	for _, c := range []struct {
		name string
		i    Info
		want Status
	}{
		{"label of the image", info("app:latest", idE, nil),
			Status{State: StateUpdate, Base: "docker.io/library/python:3.13", BaseFrom: FromLabel}},
		{"the container goes first", info("app:latest", idE, map[string]string{LabelBase: "alpine:3.20"}),
			Status{State: StatePending, Base: "docker.io/library/alpine:3.20", BaseFrom: FromLabel}},
		{"inherited standard label", info("meinbau:latest", idC, map[string]string{"org.opencontainers.image.base.name": "nginx:1.29.8-alpine-slim"}),
			Status{State: StateLocal, BaseWhy: buildbase.ReasonNoCompose}},
		{"none, without Compose", info("meinbau:latest", idC, nil), Status{State: StateLocal, BaseWhy: buildbase.ReasonNoCompose}},
		{"none, with Compose", info("meinbau:latest", idC, compose), Status{State: StateLocal}},
		{"a reason of the Dockerfile", info("meinbau:latest", idC, compose).UseDockerfile(buildbase.Base{Reason: buildbase.ReasonMissing}),
			Status{State: StateLocal, BaseWhy: buildbase.ReasonMissing}},
		{"an empty label on the container hides the image's", info("app:latest", idE, map[string]string{LabelBase: ""}),
			Status{State: StateLocal, BaseWhy: buildbase.ReasonNoCompose}},
		// The label of the image may be inherited from an own base image: the Dockerfile in the
		// repository knows better. One set on the container goes first.
		{"the Dockerfile beats the label of the image", info("app:latest", idE, compose).UseDockerfile(buildbase.Base{Image: "alpine:3.20", File: "nas/shop/Dockerfile"}),
			Status{State: StatePending, Base: "docker.io/library/alpine:3.20", BaseFrom: FromDockerfile, BaseFile: "nas/shop/Dockerfile"}},
		{"the same value on the container counts as the image's", info("app:latest", idE, map[string]string{labelProject: "shop", LabelBase: "docker.io/library/python:3.13"}).UseDockerfile(buildbase.Base{Image: "alpine:3.20", File: "nas/shop/Dockerfile"}),
			Status{State: StatePending, Base: "docker.io/library/alpine:3.20", BaseFrom: FromDockerfile, BaseFile: "nas/shop/Dockerfile"}},
		{"a label on the container beats the Dockerfile", info("app:latest", idE, map[string]string{labelProject: "shop", LabelBase: "alpine:3.21"}).UseDockerfile(buildbase.Base{Image: "alpine:3.20", File: "nas/shop/Dockerfile"}),
			Status{State: StatePending, Base: "docker.io/library/alpine:3.21", BaseFrom: FromLabel}},
		{"a label that the Dockerfile sets itself stays first", info("app:latest", idE, compose).UseDockerfile(buildbase.Base{Image: "mybase:1", File: "nas/shop/Dockerfile", Label: true}),
			Status{State: StateUpdate, Base: "docker.io/library/python:3.13", BaseFrom: FromLabel}},
		{"the label of the image stays without a base in the Dockerfile", info("app:latest", idE, compose).UseDockerfile(buildbase.Base{Reason: buildbase.ReasonVariable, File: "nas/shop/Dockerfile"}),
			Status{State: StateUpdate, Base: "docker.io/library/python:3.13", BaseFrom: FromLabel}},
	} {
		got := StatusOf(c.i, allow, res)
		if got.State != c.want.State || got.Base != c.want.Base || got.BaseFrom != c.want.BaseFrom || got.BaseFile != c.want.BaseFile || got.BaseWhy != c.want.BaseWhy {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
