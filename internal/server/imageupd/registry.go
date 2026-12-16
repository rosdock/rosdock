package imageupd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/netx"
)

// Limits for answers of registries.
const (
	maxBody      = 4 << 20 // manifests, tag pages, configs, tokens
	maxTagPages  = 30
	maxTags      = 10000
	tagsPageSize = 1000
	minTokenTTL  = 20 * time.Second
	maxTokenTTL  = time.Hour
	httpTimeout  = 20 * time.Second
	maxRedirects = 5
)

// manifestAccept are the manifest types rosdock reads: index and single manifest, OCI and
// Docker.
const manifestAccept = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.manifest.v1+json"

// hostRules are the hosts a registry may use besides its own name (D-75): the host of its
// API, the hosts of its token service, and the hosts it may redirect to (CDNs, as patterns
// of netx.Policy.Hosts). The table is fixed and documented (docs/updates.md); a registry
// added in the UI has none of them.
type hostRules struct {
	api      string
	token    []string
	redirect []string
}

var knownRegistries = map[string]hostRules{
	"docker.io":           {api: "registry-1.docker.io", token: []string{"auth.docker.io"}, redirect: []string{"production.cloudflare.docker.com", "production.cloudfront.docker.com"}},
	"ghcr.io":             {redirect: []string{"pkg-containers.githubusercontent.com"}},
	"lscr.io":             {token: []string{"ghcr.io"}, redirect: []string{"pkg-containers.githubusercontent.com"}},
	"quay.io":             {redirect: []string{"*.quay.io"}},
	"mcr.microsoft.com":   {redirect: []string{"*.data.mcr.microsoft.com"}},
	"gcr.io":              {},
	"registry.k8s.io":     {redirect: []string{"*-docker.pkg.dev"}},
	"public.ecr.aws":      {redirect: []string{"*.cloudfront.net"}},
	"registry.gitlab.com": {token: []string{"gitlab.com"}, redirect: []string{"cdn.registry.gitlab-static.net"}},
}

// DefaultRegistries are the registries allowed without the key registries in /_rosdock.yml:
// the nine public ones of the old version (D-75).
func DefaultRegistries() []string {
	out := make([]string, 0, len(knownRegistries))
	for r := range knownRegistries {
		out = append(out, r)
	}
	slices.Sort(out)
	return out
}

// KnownRegistry is a row of the fixed table of D-75, for the UI.
type KnownRegistry struct {
	Registry string   `json:"registry"`
	API      string   `json:"api,omitempty"`     // host of the API, if not the registry itself
	Token    []string `json:"token,omitzero"`    // further hosts of the token service
	Redirect []string `json:"redirect,omitzero"` // CDN hosts it may redirect to
}

// KnownRegistries returns the fixed table, sorted by registry.
func KnownRegistries() []KnownRegistry {
	out := make([]KnownRegistry, 0, len(knownRegistries))
	for _, r := range DefaultRegistries() {
		h := knownRegistries[r]
		out = append(out, KnownRegistry{Registry: r, API: h.api, Token: h.token, Redirect: h.redirect})
	}
	return out
}

var registryNameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+(:[0-9]{1,5})?$`)

// ValidRegistry reports whether r can be an allowed registry: a lowercase host name with at
// least one dot and an optional port. IP addresses are names too here, but the client
// refuses any that is not public (5.9).
func ValidRegistry(r string) bool {
	if len(r) > 253 || !registryNameRE.MatchString(r) {
		return false
	}
	if _, p, ok := strings.Cut(r, ":"); ok {
		n, err := strconv.Atoi(p)
		return err == nil && n > 0 && n < 65536
	}
	return true
}

func rulesFor(reg string) hostRules {
	r := knownRegistries[reg]
	if r.api == "" {
		r.api = reg
	}
	return r
}

// Error is an error of a registry check. Code is shown translated in the UI.
type Error struct {
	Code   string // see the Err* constants
	Status int    // HTTP status, if any
	Detail string // for logs only
}

// Codes of Error.
const (
	ErrNotAllowed   = "not_allowed"   // the registry is not in the allowed list
	ErrUnauthorized = "unauthorized"  // 401 or 403: private, or credentials needed (B3)
	ErrNotFound     = "not_found"     // 404: the tag or repository is gone
	ErrRateLimited  = "rate_limited"  // 429
	ErrStatus       = "status"        // another HTTP status
	ErrUnreachable  = "unreachable"   // network error or timeout
	ErrRefused      = "refused"       // destination outside the rules (5.9)
	ErrAuthRefused  = "auth_refused"  // token service not allowed
	ErrNoDigest     = "no_digest"     // no digest in the answer
	ErrBadResponse  = "bad_response"  // answer too big or unreadable
	ErrNoPlatform   = "no_platform"   // no image for the platform
	ErrNoCreated    = "no_created"    // no build date
	ErrPattern      = "pattern"       // invalid pattern in rosdock.update.tags
	ErrUnknownLabel = "unknown_label" // invalid value of rosdock.update.base
)

func (e *Error) Error() string {
	s := "registry: " + e.Code
	if e.Status != 0 {
		s += fmt.Sprintf(" (HTTP %d)", e.Status)
	}
	if e.Detail != "" {
		s += ": " + e.Detail
	}
	return s
}

// ErrorCode returns the code of an *Error in err, or ErrUnreachable.
func ErrorCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ErrUnreachable
}

func statusError(st int) *Error {
	switch st {
	case http.StatusUnauthorized, http.StatusForbidden:
		return &Error{Code: ErrUnauthorized, Status: st}
	case http.StatusNotFound:
		return &Error{Code: ErrNotFound, Status: st}
	case http.StatusTooManyRequests:
		return &Error{Code: ErrRateLimited, Status: st}
	}
	return &Error{Code: ErrStatus, Status: st}
}

// HTTPFactory builds the HTTP client for a policy. Production uses netx.NewClient; tests
// replace it to reach a local registry.
type HTTPFactory func(netx.Policy) (*http.Client, error)

// Client asks registries for digests, tags and build dates, anonymously (credentials come
// in B3). Only the server uses it (5.9). It is safe for concurrent use.
type Client struct {
	rules map[string]hostRules // allowed registry -> rules
	byAPI map[string]string    // API host -> registry
	http  *http.Client
	now   func() time.Time

	mu     sync.Mutex
	tokens map[string]token // registry + " " + repo
}

type token struct {
	value   string
	expires time.Time
}

// NewClient returns a client for the allowed registries. mk may be nil for netx.NewClient.
func NewClient(registries []string, mk HTTPFactory) (*Client, error) {
	if mk == nil {
		mk = netx.NewClient
	}
	c := &Client{rules: map[string]hostRules{}, byAPI: map[string]string{}, now: time.Now, tokens: map[string]token{}}
	var hosts []string
	for _, r := range registries {
		if !ValidRegistry(r) {
			return nil, fmt.Errorf("imageupd: invalid registry %q", r)
		}
		rr := rulesFor(r)
		c.rules[r], c.byAPI[rr.api] = rr, r
		hosts = append(hosts, r, rr.api)
		hosts = append(hosts, rr.token...)
		hosts = append(hosts, rr.redirect...)
	}
	if len(hosts) == 0 {
		hosts = []string{"invalid.invalid"} // no registry: every request is refused
	}
	slices.Sort(hosts)
	hc, err := mk(netx.Policy{
		Name: "registry", Schemes: []string{"https"}, Hosts: slices.Compact(hosts), Proxy: true,
		Timeout: httpTimeout, MaxRedirects: maxRedirects, PublicOnly: true, Redirect: c.checkRedirect,
	})
	if err != nil {
		return nil, err
	}
	c.http = hc
	return c, nil
}

// Allowed reports whether the client may ask registry r.
func (c *Client) Allowed(r string) bool {
	_, ok := c.rules[r]
	return ok
}

// checkRedirect allows a registry to redirect only to itself, its API host and its own
// CDN hosts, and a token service only to itself.
func (c *Client) checkRedirect(req *http.Request, via []*http.Request) error {
	first := strings.ToLower(via[0].URL.Hostname())
	to := strings.ToLower(req.URL.Hostname())
	if to == first {
		return nil
	}
	if reg, ok := c.byAPI[first]; ok {
		r := c.rules[reg]
		if to == reg || to == r.api || slices.ContainsFunc(r.redirect, func(p string) bool { return netx.MatchHost(p, to) }) {
			return nil
		}
	}
	return &Error{Code: ErrRefused, Detail: "redirect from " + first + " to " + to}
}

// do sends a request to the API of a registry, with a token for the repository if one is
// cached, and fetches a token once when the registry asks for one.
func (c *Client) do(ctx context.Context, ref Ref, method, path, accept string) (*http.Response, error) {
	rules, ok := c.rules[ref.Registry]
	if !ok {
		return nil, &Error{Code: ErrNotAllowed, Detail: ref.Registry}
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, "https://"+rules.api+path, nil)
		if err != nil {
			return nil, &Error{Code: ErrBadResponse, Detail: err.Error()}
		}
		req.Header.Set("User-Agent", "rosdock")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if t := c.token(ref); t != "" {
			req.Header.Set("Authorization", t)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, netError(err)
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			challenge := resp.Header.Get("WWW-Authenticate")
			drain(resp)
			if err := c.auth(ctx, ref, challenge); err != nil {
				return nil, err
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			drain(resp)
			return nil, statusError(resp.StatusCode)
		}
		return resp, nil
	}
}

func netError(err error) error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, netx.ErrDestination) {
		return &Error{Code: ErrRefused, Detail: err.Error()}
	}
	return &Error{Code: ErrUnreachable, Detail: err.Error()}
}

func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
}

func readBody(resp *http.Response) ([]byte, error) {
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, netError(err)
	}
	if len(b) > maxBody {
		return nil, &Error{Code: ErrBadResponse, Detail: "answer too big"}
	}
	return b, nil
}

func (c *Client) token(ref Ref) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := ref.Registry + " " + ref.Repo
	t, ok := c.tokens[k]
	if !ok {
		return ""
	}
	if !c.now().Before(t.expires) {
		delete(c.tokens, k)
		return ""
	}
	return t.value
}

var challengeRE = regexp.MustCompile(`([A-Za-z]+)=(?:"([^"]*)"|([^,\s]*))`)

// parseChallenge reads a WWW-Authenticate header: the scheme and its parameters. Values
// may be quoted or not (gcr.io sends service=gcr.io).
func parseChallenge(h string) (string, map[string]string) {
	scheme, params, _ := strings.Cut(strings.TrimSpace(h), " ")
	kv := map[string]string{}
	for _, m := range challengeRE.FindAllStringSubmatch(params, 10) {
		kv[strings.ToLower(m[1])] = m[2] + m[3]
	}
	return strings.ToLower(scheme), kv
}

// auth fetches an anonymous pull token for the repository from the token service the
// registry names, if that service is allowed for this registry.
func (c *Client) auth(ctx context.Context, ref Ref, challenge string) error {
	scheme, kv := parseChallenge(challenge)
	if scheme != "bearer" {
		return &Error{Code: ErrUnauthorized, Status: http.StatusUnauthorized, Detail: "scheme " + scheme}
	}
	realm, err := url.Parse(kv["realm"])
	rules := c.rules[ref.Registry]
	if err != nil || realm.Scheme != "https" || realm.User != nil || realm.Fragment != "" {
		return &Error{Code: ErrAuthRefused, Detail: "realm"}
	}
	hostPort, host := strings.ToLower(realm.Host), strings.ToLower(realm.Hostname())
	own := []string{ref.Registry, rules.api}
	if !slices.Contains(own, hostPort) && !slices.Contains(own, host) && !slices.Contains(rules.token, hostPort) && !slices.Contains(rules.token, host) {
		return &Error{Code: ErrAuthRefused, Detail: hostPort}
	}
	q := realm.Query()
	q.Set("scope", "repository:"+ref.Repo+":pull")
	if s := kv["service"]; s != "" {
		q.Set("service", s)
	}
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return &Error{Code: ErrAuthRefused, Detail: err.Error()}
	}
	req.Header.Set("User-Agent", "rosdock")
	resp, err := c.http.Do(req)
	if err != nil {
		return netError(err)
	}
	if resp.StatusCode != http.StatusOK {
		drain(resp)
		return statusError(resp.StatusCode)
	}
	b, err := readBody(resp)
	if err != nil {
		return err
	}
	var d struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if json.Unmarshal(b, &d) != nil {
		return &Error{Code: ErrBadResponse, Detail: "token"}
	}
	t := d.Token
	if t == "" {
		t = d.AccessToken
	}
	if t == "" || len(t) > 16<<10 || strings.ContainsAny(t, "\r\n") {
		return &Error{Code: ErrBadResponse, Detail: "no token"}
	}
	ttl := time.Duration(d.ExpiresIn) * time.Second
	if d.ExpiresIn <= 0 {
		ttl = time.Minute
	}
	ttl = min(max(ttl, minTokenTTL), maxTokenTTL) - 10*time.Second
	c.mu.Lock()
	c.tokens[ref.Registry+" "+ref.Repo] = token{value: "Bearer " + t, expires: c.now().Add(ttl)}
	c.mu.Unlock()
	return nil
}

// Digest returns the digest the tag of ref points to. It asks with HEAD, which Docker Hub
// does not count as a pull.
func (c *Client) Digest(ctx context.Context, ref Ref) (string, error) {
	resp, err := c.do(ctx, ref, http.MethodHead, "/v2/"+ref.Repo+"/manifests/"+ref.Tag, manifestAccept)
	if err != nil {
		return "", err
	}
	drain(resp)
	d := strings.TrimSpace(resp.Header.Get("Docker-Content-Digest"))
	if !ValidDigest(d) {
		return "", &Error{Code: ErrNoDigest}
	}
	return d, nil
}

var linkNextRE = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="?next"?`)

// Tags returns the tags of the repository of ref, page by page as the registry links them,
// at most maxTags. Tags that are not valid tag names are left out.
func (c *Client) Tags(ctx context.Context, ref Ref) ([]string, error) {
	path := "/v2/" + ref.Repo + "/tags/list?n=" + strconv.Itoa(tagsPageSize)
	var out []string
	for range maxTagPages {
		resp, err := c.do(ctx, ref, http.MethodGet, path, "")
		if err != nil {
			return nil, err
		}
		link := resp.Header.Get("Link")
		b, err := readBody(resp)
		if err != nil {
			return nil, err
		}
		var d struct {
			Tags []string `json:"tags"`
		}
		if json.Unmarshal(b, &d) != nil {
			return nil, &Error{Code: ErrBadResponse, Detail: "tags"}
		}
		for _, t := range d.Tags {
			if tagRE.MatchString(t) && len(out) < maxTags {
				out = append(out, t)
			}
		}
		m := linkNextRE.FindStringSubmatch(link)
		if m == nil || len(out) >= maxTags {
			break
		}
		next, err := url.Parse(m[1])
		if err != nil || next.IsAbs() || next.Host != "" || !strings.HasPrefix(next.Path, "/v2/"+ref.Repo+"/tags/list") {
			break
		}
		path = next.RequestURI()
	}
	return out, nil
}

// Platform is a platform as in an image index: "linux/amd64", "linux/arm/v7".
type Platform struct{ OS, Arch, Variant string }

func (p Platform) String() string {
	s := p.OS + "/" + p.Arch
	if p.Variant != "" {
		s += "/" + p.Variant
	}
	return s
}

// ParsePlatform reads "os/arch[/variant]".
func ParsePlatform(s string) (Platform, bool) {
	parts := strings.Split(s, "/")
	if len(parts) < 2 || len(parts) > 3 {
		return Platform{}, false
	}
	for _, p := range parts {
		if p == "" || len(p) > 32 || strings.ContainsFunc(p, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') }) {
			return Platform{}, false
		}
	}
	p := Platform{OS: parts[0], Arch: parts[1]}
	if len(parts) == 3 {
		p.Variant = parts[2]
	}
	return p, true
}

// archOf maps the architecture Docker reports for a host (uname) to that of an image index.
var archOf = map[string]Platform{
	"x86_64": {"linux", "amd64", ""}, "amd64": {"linux", "amd64", ""},
	"aarch64": {"linux", "arm64", ""}, "arm64": {"linux", "arm64", ""},
	"armv7l": {"linux", "arm", "v7"}, "armv6l": {"linux", "arm", "v6"},
	"i386": {"linux", "386", ""}, "i686": {"linux", "386", ""},
	"ppc64le": {"linux", "ppc64le", ""}, "s390x": {"linux", "s390x", ""}, "riscv64": {"linux", "riscv64", ""},
}

// HostPlatform is the platform of a host from the architecture Docker reports, or linux/amd64.
func HostPlatform(arch string) Platform {
	if p, ok := archOf[strings.ToLower(arch)]; ok {
		return p
	}
	return Platform{"linux", "amd64", ""}
}

// minCreated is the earliest build date taken as real: reproducible builds set 1970 or
// 1980-01-01, which says nothing about the age.
var minCreated = time.Date(1980, 1, 2, 0, 0, 0, 0, time.UTC)

// ValidCreated reports whether t is a real build date: after 1980-01-01 and not in the
// future (one day of clock skew allowed).
func ValidCreated(t, now time.Time) bool {
	return t.After(minCreated) && !t.After(now.Add(24*time.Hour))
}

type indexEntry struct {
	Digest      string            `json:"digest"`
	Annotations map[string]string `json:"annotations"`
	Platform    *struct {
		OS      string `json:"os"`
		Arch    string `json:"architecture"`
		Variant string `json:"variant"`
	} `json:"platform"`
}

type manifest struct {
	Manifests []indexEntry `json:"manifests"`
	Config    *struct {
		Digest string `json:"digest"`
	} `json:"config"`
}

func (c *Client) manifest(ctx context.Context, ref Ref, digest string) (manifest, error) {
	var m manifest
	resp, err := c.do(ctx, ref, http.MethodGet, "/v2/"+ref.Repo+"/manifests/"+digest, manifestAccept)
	if err != nil {
		return m, err
	}
	b, err := readBody(resp)
	if err != nil {
		return m, err
	}
	if json.Unmarshal(b, &m) != nil {
		return m, &Error{Code: ErrBadResponse, Detail: "manifest"}
	}
	return m, nil
}

// Created returns the build date of the image behind digest for the platform. Official
// images carry it in the index (annotation org.opencontainers.image.created), others in
// their config. A GET of a manifest counts as a pull at Docker Hub, so callers ask only
// when the digest changed.
func (c *Client) Created(ctx context.Context, ref Ref, digest string, p Platform) (time.Time, error) {
	if !ValidDigest(digest) {
		return time.Time{}, &Error{Code: ErrNoDigest}
	}
	m, err := c.manifest(ctx, ref, digest)
	if err != nil {
		return time.Time{}, err
	}
	if m.Manifests != nil {
		i := slices.IndexFunc(m.Manifests, func(e indexEntry) bool {
			// The variant counts only when asked for: Docker reports only "arm" for a host.
			return e.Platform != nil && e.Platform.OS == p.OS && e.Platform.Arch == p.Arch && (p.Variant == "" || e.Platform.Variant == p.Variant)
		})
		if i < 0 || !ValidDigest(m.Manifests[i].Digest) {
			return time.Time{}, &Error{Code: ErrNoPlatform, Detail: p.String()}
		}
		if t, err := time.Parse(time.RFC3339Nano, m.Manifests[i].Annotations["org.opencontainers.image.created"]); err == nil && ValidCreated(t, c.now()) {
			return t.UTC(), nil
		}
		if m, err = c.manifest(ctx, ref, m.Manifests[i].Digest); err != nil {
			return time.Time{}, err
		}
	}
	if m.Config == nil || !ValidDigest(m.Config.Digest) {
		return time.Time{}, &Error{Code: ErrBadResponse, Detail: "manifest without config"}
	}
	resp, err := c.do(ctx, ref, http.MethodGet, "/v2/"+ref.Repo+"/blobs/"+m.Config.Digest, "")
	if err != nil {
		return time.Time{}, err
	}
	b, err := readBody(resp)
	if err != nil {
		return time.Time{}, err
	}
	var cfg struct {
		Created string `json:"created"`
	}
	if json.Unmarshal(b, &cfg) != nil {
		return time.Time{}, &Error{Code: ErrBadResponse, Detail: "config"}
	}
	t, err := time.Parse(time.RFC3339Nano, cfg.Created)
	if err != nil || !ValidCreated(t, c.now()) {
		return time.Time{}, &Error{Code: ErrNoCreated}
	}
	return t.UTC(), nil
}
