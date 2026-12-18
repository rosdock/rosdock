package imageupd

import (
	"context"
	"slices"
	"strings"
	"testing"
)

var (
	d1 = "sha256:" + strings.Repeat("1", 64)
	d2 = "sha256:" + strings.Repeat("2", 64)
	d3 = "sha256:" + strings.Repeat("3", 64)
)

func TestParseRef(t *testing.T) {
	for in, want := range map[string]Ref{
		"nginx":                               {"docker.io", "library/nginx", "latest", ""},
		"nginx:1.27-alpine":                   {"docker.io", "library/nginx", "1.27-alpine", ""},
		"ubuntu/squid:6.10-24.10_beta":        {"docker.io", "ubuntu/squid", "6.10-24.10_beta", ""},
		"ghcr.io/goauthentik/proxy:2025.10.1": {"ghcr.io", "goauthentik/proxy", "2025.10.1", ""},
		"registry.local:5000/app":             {"registry.local:5000", "app", "latest", ""},
		"index.docker.io/library/redis:7":     {"docker.io", "library/redis", "7", ""},
		"localhost/app:1":                     {"localhost", "app", "1", ""},
		"GHCR.io/x/y:1":                       {"ghcr.io", "x/y", "1", ""},
		"nginx@" + d1:                         {"docker.io", "library/nginx", "", d1},
		"nginx:1.27@" + d1:                    {"docker.io", "library/nginx", "1.27", d1},
	} {
		got, ok := ParseRef(in)
		if !ok || got != want {
			t.Errorf("ParseRef(%q) = %+v, %v; want %+v", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "sha256:" + strings.Repeat("a", 64), strings.Repeat("a", 64), "nginx@sha256:kaputt",
		"Nginx", "nginx:-x", "http://evil/", "${BASE}", "a b", strings.Repeat("a/", 300) + "b"} {
		if r, ok := ParseRef(bad); ok {
			t.Errorf("ParseRef(%q) = %+v, want false", bad, r)
		}
	}
	r, _ := ParseRef("nginx")
	if r.String() != "docker.io/library/nginx:latest" || r.Name() != "docker.io/library/nginx" {
		t.Errorf("String %q, Name %q", r.String(), r.Name())
	}
	r, _ = ParseRef("nginx:1.27@" + d1)
	if r.String() != "docker.io/library/nginx:1.27@"+d1 || r.WithTag("1.28").String() != "docker.io/library/nginx:1.28" {
		t.Errorf("String %q, WithTag %q", r.String(), r.WithTag("1.28").String())
	}
}

func TestNewerTag(t *testing.T) {
	for _, c := range []struct {
		cur     string
		tags    []string
		pattern string
		want    string
	}{
		{"2025.10.1", []string{"2025.10.1", "2025.10.2", "2025.12.0", "2025.12.0-rc1", "latest", "gh-main"}, "", "2025.12.0"},
		{"6.10-24.10_beta", []string{"6.10-24.10_edge", "6.13-25.04_beta", "6.13-25.04_edge", "6.6-24.04_beta"}, "", "6.13-25.04_beta"},
		{"1.27-alpine", []string{"1.28", "1.28-alpine", "1.28-bookworm", "1.27.3-alpine"}, "", "1.28-alpine"},
		{"v3.1", []string{"v3.2", "v3.10", "3.11", "v4"}, "", "v3.10"},
		{"16", []string{"15", "16", "17", "18", "17-alpine"}, "", "18"},
		{"2025.12.0", []string{"2025.10.1", "2025.12.0"}, "", ""},
		{"latest", []string{"1.0", "2.0"}, "", ""},
		{"abc1234", []string{"abc1235"}, "", ""}, // a commit hash is no version
		{"1.09", []string{"1.10"}, "", "1.10"},   // numbers, not text
		{"1.99999999999999999999", []string{"1.100000000000000000000"}, "", "1.100000000000000000000"},
		// own pattern (label rosdock.update.tags)
		{"2025.10.1", []string{"2025.12.0", "2026.1.0-rc1", "2026.1.0"}, `2025\.\d+\.\d+`, "2025.12.0"},
		{"1.0", []string{"1.1"}, `(\d+\.)+\d+`, "1.1"}, // linear in Go, so allowed
		{"1.0", []string{"1.1"}, `(x)\1`, ""},          // invalid in Go: finds nothing
		{"1.0", []string{"1.1"}, "(", ""},
		{"1.0", []string{"1.1"}, strings.Repeat("x", MaxPatternLen+1), ""},
		{"2.0", []string{"1.9"}, `\d+\.\d+`, ""},
	} {
		if got := NewerTag(c.cur, c.tags, c.pattern); got != c.want {
			t.Errorf("NewerTag(%q, %v, %q) = %q, want %q", c.cur, c.tags, c.pattern, got, c.want)
		}
	}
	for _, tag := range []string{"stable", "latest", "", "v", "deadbeef1"} {
		if _, ok := parseVersion(tag); ok {
			t.Errorf("parseVersion(%q) is a version", tag)
		}
	}
}

func TestPatternIsLinear(t *testing.T) {
	// The old version ran patterns in a process of their own because Python's engine could
	// take years on patterns like this one; Go's regexp cannot.
	evil := strings.Repeat(`\d*`, 12) + "[a-z]"
	if NewerTag("1", []string{strings.Repeat("1", 1000)}, evil) != "" {
		t.Fatal("unexpected match")
	}
}

// n8n-like repository: 3.4.x stable (latest), 3.5.x beta (beta, next), 2.50.x an old line.
var (
	betaTags = []string{"latest", "stable", "beta", "next", "2", "nightly", "3.4.1", "3.4.3", "3.4.4", "3.4.4-debian",
		"3.5.2", "3.5.3", "3.5.3-debian", "3.5.3-a35f09a", "2.50.7"}
	betaDigests = map[string]string{"latest": d1, "stable": d1, "3.4.4": d1, "beta": d2, "next": d2, "3.5.3": d2,
		"3.5.2": "sha256:" + strings.Repeat("4", 64), "3.4.3": "sha256:" + strings.Repeat("5", 64),
		"3.4.4-debian": "sha256:" + strings.Repeat("6", 64), "3.5.3-debian": "sha256:" + strings.Repeat("7", 64)}
)

type tagDigests struct {
	d     map[string]string
	calls []string
	fail  error // for every tag not in d, instead of not_found
}

func (td *tagDigests) digest(_ context.Context, tag string) (string, error) {
	td.calls = append(td.calls, tag)
	if d, ok := td.d[tag]; ok {
		return d, nil
	}
	if td.fail != nil {
		return "", td.fail
	}
	return "", &Error{Code: ErrNotFound}
}

func stable(t *testing.T, cur string, tags []string, dig map[string]string) (string, *tagDigests) {
	t.Helper()
	if tags == nil {
		tags = betaTags
	}
	if dig == nil {
		dig = betaDigests
	}
	td := &tagDigests{d: dig}
	got, err := StableNewer(context.Background(), td.digest, cur, tags)
	if err != nil {
		t.Fatalf("StableNewer(%q): %v", cur, err)
	}
	return got, td
}

func TestStableNewer(t *testing.T) {
	got, td := stable(t, "3.4.1", nil, nil)
	if got != "3.4.4" || slices.Contains(td.calls, "3.5.2") {
		t.Errorf("beta line not dropped: %q, calls %v", got, td.calls) // 3.5.2 goes with its line
	}
	if got, _ := stable(t, "3.4.1-debian", nil, nil); got != "3.4.4-debian" {
		t.Errorf("variant via plain form: %q", got) // 3.5.3-debian has its own digest, plain 3.5.3 is the beta
	}
	if got, _ := stable(t, "3.5.1", nil, nil); got != "3.5.3" {
		t.Errorf("own beta line: %q", got)
	}
	if got, _ := stable(t, "3.4.4", nil, nil); got != "" {
		t.Errorf("nothing newer: %q", got)
	}
	noChan := slices.DeleteFunc(slices.Clone(betaTags), func(s string) bool { return s == "beta" || s == "next" })
	if got, td := stable(t, "3.4.1", noChan, nil); got != "3.5.3" || len(td.calls) != 0 {
		t.Errorf("without channel tags: %q, calls %v", got, td.calls)
	}
	broken := map[string]string{}
	for k, v := range betaDigests {
		if k != "beta" && k != "next" {
			broken[k] = v
		}
	}
	if got, _ := stable(t, "3.4.1", nil, broken); got != "3.5.3" {
		t.Errorf("broken channel tags: %q", got)
	}
	released := map[string]string{"beta": d3, "next": d3, "3.6.0": d3}
	for k, v := range betaDigests {
		if _, ok := released[k]; !ok {
			released[k] = v
		}
	}
	if got, _ := stable(t, "3.4.1", append(slices.Clone(betaTags), "3.6.0"), released); got != "3.5.3" {
		t.Errorf("line released: %q", got)
	}
	// The channel tags cannot be read (rate limit): no answer rather than a beta as stable.
	td = &tagDigests{d: map[string]string{"3.5.3": d2, "3.4.4": d1}, fail: &Error{Code: ErrRateLimited}}
	if got, err := StableNewer(context.Background(), td.digest, "3.4.1", betaTags); ErrorCode(err) != ErrRateLimited || got != "" {
		t.Errorf("channel tags unreadable: %q, %v", got, err)
	}
	// error of the registry for the tag found
	td = &tagDigests{d: map[string]string{"beta": d2}}
	if _, err := StableNewer(context.Background(), td.digest, "3.4.1", betaTags); err == nil {
		t.Error("missing digest of the candidate gives no error")
	}
	// several pre-release lines: nothing rather than a beta
	all := map[string]string{"beta": d2}
	tags := []string{"beta", "1.0.0"}
	for _, v := range []string{"1.1.0", "1.2.0", "1.3.0", "1.4.0"} {
		all[v] = d2
		tags = append(tags, v)
	}
	if got, _ := stable(t, "1.0.0", tags, all); got != "" {
		t.Errorf("after %d beta lines: %q", stableTries, got)
	}
	// Two numbers: a beta 1.28 is no line of 1.27, only that tag is dropped (found by the AI review).
	two := map[string]string{"beta": d2, "1.28": d2, "1.27": d1, "1.27-alpine": d3, "1.28-alpine": "sha256:" + strings.Repeat("8", 64)}
	twoTags := []string{"beta", "1.26", "1.27", "1.28", "1.26-alpine", "1.27-alpine", "1.28-alpine"}
	if got, _ := stable(t, "1.26", twoTags, two); got != "1.27" {
		t.Errorf("two numbers, beta 1.28: %q", got)
	}
	if got, _ := stable(t, "1.26-alpine", twoTags, two); got != "1.27-alpine" {
		t.Errorf("two numbers, variant of beta 1.28: %q", got) // asked by its plain form 1.28
	}
}

func TestLinePlain(t *testing.T) {
	if line("3.5.3") != line("3.5.1") || line("3.5.3") == line("3.6.0") || line("3") != "" || line("1.28") != "" || line("latest") != "" {
		t.Error("line")
	}
	for in, want := range map[string]string{"3.5.3-debian": "3.5.3", "3.5.3": "3.5.3", "3.5.3-a35f09a": "3.5.3-a35f09a", "latest": "latest", "v1.2-x": "v1.2"} {
		if got := plain(in); got != want {
			t.Errorf("plain(%q) = %q, want %q", in, got, want)
		}
	}
}

// A pattern cannot close the group around it and lift the anchors (found by the AI review): "a)|(b"
// would match every tag that starts with "a" or ends with "b".
func TestPatternStaysAnchored(t *testing.T) {
	for _, p := range []string{"a)|(b", ")|(", "1)|(.*", "(?:x"} {
		if _, ok := CompilePattern(p); ok {
			t.Errorf("CompilePattern(%q) accepted", p)
		}
		if n := NewerTag("1.0", []string{"1.1", "abc", "zzb", "2.0"}, p); n != "" {
			t.Errorf("NewerTag with %q = %q", p, n)
		}
	}
	if rx, ok := CompilePattern(`\d+\.\d+|latest`); !ok || rx.MatchString("x1.2") || !rx.MatchString("1.2") || !rx.MatchString("latest") {
		t.Error("an alternation at the top stays inside the anchors")
	}
}
