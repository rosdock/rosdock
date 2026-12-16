package imageupd

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// FuzzParsers feeds what comes from outside (TB5, TB6) into the parsers of the update check:
// image references and labels from the agent, the challenge of a registry, its tags and a
// pattern from a label. None may panic; what they accept must hold its promises.
func FuzzParsers(f *testing.F) {
	f.Add("docker.io/library/nginx:1.27-alpine", `Bearer realm="https://auth.docker.io/token",service=registry.docker.io,scope="repository:library/nginx:pull"`,
		"1.27-alpine", "1.26-alpine\n1.28-alpine\n1.28\nlatest\nbeta", "", "linux/arm/v7")
	f.Add("ghcr.io/o/r:v2.3.1@sha256:"+strings.Repeat("a", 64), `Bearer realm=",",x="\"`, "v2.3.1", "v2.4.0-rc1\nv10.0.0\nv2.3.2", `^v\d+\.\d+\.\d+$`, "linux/amd64")
	f.Add("localhost:5000/x", "Basic", "2025.12.0-rc1", "2025.12.0-rc2\n00002025.12.1", `(a+)+$`, "/")
	f.Add("sha256:abc", `Bearer realm=`, "", "\x00\n\xff", "[", "linux//")
	f.Fuzz(func(t *testing.T, ref, challenge, tag, tagList, pattern, platform string) {
		if r, ok := ParseRef(ref); ok {
			if r.Registry == "" || r.Repo == "" || r.Name() == "" {
				t.Fatalf("ParseRef(%q) = %+v", ref, r)
			}
			again, ok := ParseRef(r.String())
			if !ok || again != r {
				t.Fatalf("ParseRef(%q).String() = %q parses to %+v, %v", ref, r.String(), again, ok)
			}
		}
		_, kv := parseChallenge(challenge)
		for k := range kv {
			if k != strings.ToLower(k) {
				t.Fatalf("challenge key %q not in lowercase", k)
			}
		}

		tags := strings.Split(tagList, "\n")
		if n := NewerTag(tag, tags, ""); n != "" && (n == tag || !slices.Contains(tags, n)) {
			t.Fatalf("NewerTag(%q, %q) = %q", tag, tags, n)
		}
		if n := NewerTag(tag, tags, pattern); pattern != "" && n != "" {
			re, ok := CompilePattern(pattern)
			if !ok || !re.MatchString(n) || !slices.Contains(tags, n) {
				t.Fatalf("NewerTag(%q, %q, %q) = %q", tag, tags, pattern, n)
			}
		}
		if p, ok := ParsePlatform(platform); ok {
			if again, ok := ParsePlatform(p.String()); !ok || again != p {
				t.Fatalf("ParsePlatform(%q) = %+v, String %q", platform, p, p.String())
			}
		}

		// The labels and the image name of a container come from the agent.
		c := protocol.Container{ID: "c", Image: ref, ImageID: "sha256:" + strings.Repeat("b", 64),
			Labels: map[string]string{LabelMode: tag, LabelTags: pattern, LabelBase: ref}}
		idx := NewIndex([]protocol.Image{{ID: c.ImageID, Tags: []string{ref}, Digests: tags}})
		i := InfoOf(c, idx, time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC))
		rules := Rules{Enabled: true, Allowed: func(string) bool { return true }}
		st := StatusOf(i, rules, func(string) (Result, bool) {
			return Result{Digest: "sha256:" + strings.Repeat("c", 64), Newer: tag}, true
		})
		if !slices.Contains([]string{StateUpdate, StateNewer, StateMoved, StateOK, StatePending, StateError, StateLocal, StatePinned,
			StateOff, StateSkip, StateNoCheck, StateUnknown, StateNone}, st.State) {
			t.Fatalf("unknown state %q", st.State)
		}
		AddWanted(map[string]*Want{}, i, rules, Platform{OS: "linux", Arch: "amd64"})
	})
}
