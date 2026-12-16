package imageupd

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/netx"
)

// fakeRegistry answers like Docker Hub or ghcr: 401 with a bearer challenge, a token
// service, manifests, tags in pages, configs.
type fakeRegistry struct {
	srv        *httptest.Server
	realm      string // "" = the token service of the server itself
	basic      bool   // ask for Basic instead of Bearer
	tokenCalls atomic.Int32
	digest     string
	tagPages   [][]string
	linkHost   string // host for the Link of the next page, "" = relative
	manifests  map[string]any
	blobs      map[string]any
	status     int // answer every API request with this status
	bigBody    bool
}

func newFake(t *testing.T) *fakeRegistry {
	t.Helper()
	f := &fakeRegistry{digest: d2, manifests: map[string]any{}, blobs: map[string]any{}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRegistry) host() string { return strings.TrimPrefix(f.srv.URL, "https://") }

func (f *fakeRegistry) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/token" {
		f.tokenCalls.Add(1)
		repo := strings.Split(r.URL.Query().Get("scope"), ":")[1]
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "T-" + repo, "expires_in": 300})
		return
	}
	rest, _ := strings.CutPrefix(r.URL.Path, "/v2/")
	repo := rest
	for _, sep := range []string{"/manifests/", "/tags/list", "/blobs/"} {
		if i := strings.Index(rest, sep); i >= 0 {
			repo = rest[:i]
		}
	}
	if r.Header.Get("Authorization") != "Bearer T-"+repo {
		realm := f.realm
		if realm == "" {
			realm = f.srv.URL + "/token"
		}
		if f.basic {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		} else {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s",service=reg.test,scope="repository:%s:pull"`, realm, repo))
		}
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	if f.bigBody {
		_, _ = w.Write([]byte(`{"tags":["` + strings.Repeat("a", maxBody) + `"]}`))
		return
	}
	switch {
	case strings.Contains(rest, "/manifests/"):
		ref := rest[strings.LastIndex(rest, "/")+1:]
		if m, ok := f.manifests[ref]; ok {
			_ = json.NewEncoder(w).Encode(m)
			return
		}
		if strings.HasSuffix(ref, "gone") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Docker-Content-Digest", f.digest)
	case strings.Contains(rest, "/blobs/"):
		_ = json.NewEncoder(w).Encode(f.blobs[rest[strings.LastIndex(rest, "/")+1:]])
	case strings.Contains(rest, "/tags/list"):
		page := 0
		_, _ = fmt.Sscan(r.URL.Query().Get("last"), &page)
		if page+1 < len(f.tagPages) {
			prefix := ""
			if f.linkHost != "" {
				prefix = "https://" + f.linkHost
			}
			w.Header().Set("Link", fmt.Sprintf(`<%s/v2/%s/tags/list?n=1000&last=%d>; rel="next"`, prefix, repo, page+1))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tags": f.tagPages[page]})
	}
}

// client returns a Client for the fake registry that trusts its certificate and allows its
// loopback address (the production client refuses it, TestPublicOnlyInProduction).
func (f *fakeRegistry) client(t *testing.T, extra ...string) *Client {
	t.Helper()
	pemCert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.srv.Certificate().Raw})
	c, err := NewClient(append([]string{f.host()}, extra...), func(p netx.Policy) (*http.Client, error) {
		p.PublicOnly, p.Proxy, p.ExtraRootsPEM = false, false, pemCert
		return netx.NewClient(p)
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (f *fakeRegistry) ref(t *testing.T, s string) Ref {
	t.Helper()
	r, ok := ParseRef(f.host() + "/" + s)
	if !ok {
		t.Fatalf("ref %q", s)
	}
	return r
}

func wantCode(t *testing.T, what string, err error, code string) {
	t.Helper()
	if err == nil || ErrorCode(err) != code {
		t.Errorf("%s: err = %v, want code %s", what, err, code)
	}
}

func TestDigestWithToken(t *testing.T) {
	f := newFake(t)
	c := f.client(t)
	ref := f.ref(t, "team/app:1.0")
	for range 2 {
		d, err := c.Digest(context.Background(), ref)
		if err != nil || d != d2 {
			t.Fatalf("Digest = %q, %v", d, err)
		}
	}
	if n := f.tokenCalls.Load(); n != 1 {
		t.Errorf("token fetched %d times, want once (cached)", n)
	}
	// the token expires
	c.now = func() time.Time { return time.Now().Add(time.Hour) }
	if _, err := c.Digest(context.Background(), ref); err != nil || f.tokenCalls.Load() != 2 {
		t.Errorf("after expiry: %v, token calls %d", err, f.tokenCalls.Load())
	}
	_, err := c.Digest(context.Background(), f.ref(t, "team/app:gone"))
	wantCode(t, "missing tag", err, ErrNotFound)
	f.digest = "sha256:kaputt"
	_, err = c.Digest(context.Background(), ref)
	wantCode(t, "invalid digest", err, ErrNoDigest)
}

func TestRegistryErrors(t *testing.T) {
	f := newFake(t)
	c := f.client(t)
	ref := f.ref(t, "team/app:1.0")
	for st, code := range map[int]string{429: ErrRateLimited, 403: ErrUnauthorized, 500: ErrStatus} {
		f.status = st
		_, err := c.Digest(context.Background(), ref)
		wantCode(t, fmt.Sprint(st), err, code)
	}
	f.status = 0

	other, _ := ParseRef("ghcr.io/x/y:1")
	_, err := c.Digest(context.Background(), other)
	wantCode(t, "registry not allowed", err, ErrNotAllowed)

	f.basic = true
	_, err = f.client(t).Digest(context.Background(), ref) // a new client has no cached token
	wantCode(t, "basic", err, ErrUnauthorized)
	f.basic = false

	for _, realm := range []string{"https://auth.evil.test/token", "http://" + f.host() + "/token", "https://u:p@" + f.host() + "/token", ""} {
		f.realm = realm
		if realm == "" {
			f.realm = "not a url ::"
		}
		_, err = f.client(t).Digest(context.Background(), ref)
		wantCode(t, "realm "+realm, err, ErrAuthRefused)
	}
	f.realm = ""

	f.bigBody = true
	_, err = c.Tags(context.Background(), ref)
	wantCode(t, "big body", err, ErrBadResponse)
}

func TestTags(t *testing.T) {
	f := newFake(t)
	f.tagPages = [][]string{{"1.0", "1.1", "-bad", strings.Repeat("x", 200)}, {"2.0"}, {"3.0"}}
	c := f.client(t)
	tags, err := c.Tags(context.Background(), f.ref(t, "team/app:1.0"))
	if err != nil || strings.Join(tags, " ") != "1.0 1.1 2.0 3.0" {
		t.Errorf("Tags = %v, %v", tags, err)
	}
	// A link to another host ends the list instead of following it.
	f.linkHost = "evil.test"
	tags, err = c.Tags(context.Background(), f.ref(t, "team/app:1.0"))
	if err != nil || strings.Join(tags, " ") != "1.0 1.1" {
		t.Errorf("Tags with foreign link = %v, %v", tags, err)
	}
}

func TestCreated(t *testing.T) {
	f := newFake(t)
	c := f.client(t)
	ref := f.ref(t, "team/app:1.0")
	idx, idx2, single, cfg, old := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64), "sha256:"+strings.Repeat("c", 64),
		"sha256:"+strings.Repeat("d", 64), "sha256:"+strings.Repeat("e", 64)
	f.manifests[idx] = map[string]any{"manifests": []any{
		map[string]any{"digest": d1, "platform": map[string]any{"os": "linux", "architecture": "arm64"},
			"annotations": map[string]any{"org.opencontainers.image.created": "2026-11-05T18:00:01.123Z"}},
		map[string]any{"digest": single, "platform": map[string]any{"os": "linux", "architecture": "amd64"}},
		map[string]any{"digest": d3, "platform": map[string]any{"os": "linux", "architecture": "arm", "variant": "v7"}},
	}}
	f.manifests[single] = map[string]any{"config": map[string]any{"digest": cfg}}
	f.manifests[idx2] = map[string]any{"config": map[string]any{"digest": old}}
	f.blobs[cfg] = map[string]any{"created": "2026-10-01T12:00:00+02:00"}
	f.blobs[old] = map[string]any{"created": "1970-01-01T00:00:00Z"}

	got, err := c.Created(context.Background(), ref, idx, HostPlatform("aarch64"))
	if err != nil || !got.Equal(time.Date(2026, 11, 5, 18, 0, 1, 123e6, time.UTC)) {
		t.Errorf("annotation: %v, %v", got, err)
	}
	got, err = c.Created(context.Background(), ref, idx, HostPlatform("x86_64"))
	if err != nil || !got.Equal(time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("config: %v, %v", got, err)
	}
	_, err = c.Created(context.Background(), ref, idx, Platform{"linux", "arm", "v6"})
	wantCode(t, "platform missing", err, ErrNoPlatform)
	_, err = c.Created(context.Background(), ref, idx2, HostPlatform(""))
	wantCode(t, "reproducible build", err, ErrNoCreated)
}

// TestPublicOnlyInProduction: the client as the server builds it refuses a registry that
// resolves to a loopback address (5.9), even when it is in the allowed list.
func TestPublicOnlyInProduction(t *testing.T) {
	f := newFake(t)
	c, err := NewClient([]string{f.host()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Digest(context.Background(), f.ref(t, "team/app:1.0"))
	wantCode(t, "loopback", err, ErrRefused)
	if f.tokenCalls.Load() != 0 {
		t.Error("token service was asked")
	}
}

func TestCheckRedirect(t *testing.T) {
	c, err := NewClient(DefaultRegistries(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		from, to string
		ok       bool
	}{
		{"registry-1.docker.io", "production.cloudflare.docker.com", true},
		{"ghcr.io", "pkg-containers.githubusercontent.com", true},
		{"ghcr.io", "production.cloudflare.docker.com", false}, // the CDN of another registry
		{"quay.io", "cdn01.quay.io", true},
		{"registry.k8s.io", "europe-west4-docker.pkg.dev", true},
		{"mcr.microsoft.com", "westeurope.data.mcr.microsoft.com", true},
		{"mcr.microsoft.com", "evil.data.mcr.microsoft.com.evil.test", false},
		{"auth.docker.io", "production.cloudflare.docker.com", false}, // a token service has no CDN
		{"gcr.io", "gcr.io", true},
	} {
		via, _ := http.NewRequest(http.MethodGet, "https://"+x.from+"/v2/", nil)
		to, _ := http.NewRequest(http.MethodGet, "https://"+x.to+"/x", nil)
		if err := c.checkRedirect(to, []*http.Request{via}); (err == nil) != x.ok {
			t.Errorf("%s -> %s: %v", x.from, x.to, err)
		}
	}
}

func TestValidRegistryAndPlatform(t *testing.T) {
	for _, r := range []string{"ghcr.io", "registry.example.com:5000", "a.b"} {
		if !ValidRegistry(r) {
			t.Errorf("%q invalid", r)
		}
	}
	for _, r := range []string{"", "localhost", "GHCR.io", "ghcr.io:0", "ghcr.io:70000", "-a.b", "a..b", "a.b/c", "https://a.b"} {
		if ValidRegistry(r) {
			t.Errorf("%q valid", r)
		}
	}
	if HostPlatform("x86_64").String() != "linux/amd64" || HostPlatform("armv7l").String() != "linux/arm/v7" || HostPlatform("?").String() != "linux/amd64" {
		t.Error("HostPlatform")
	}
	if p, ok := ParsePlatform("linux/arm/v7"); !ok || p != (Platform{"linux", "arm", "v7"}) {
		t.Error("ParsePlatform")
	}
	for _, bad := range []string{"linux", "linux/", "linux/AMD64", "a/b/c/d", "linux/amd64 "} {
		if _, ok := ParsePlatform(bad); ok {
			t.Errorf("ParsePlatform(%q)", bad)
		}
	}
	scheme, kv := parseChallenge(`Bearer realm="https://gcr.io/v2/token",service=gcr.io`)
	if scheme != "bearer" || kv["realm"] != "https://gcr.io/v2/token" || kv["service"] != "gcr.io" {
		t.Errorf("challenge: %s %v", scheme, kv)
	}
}
