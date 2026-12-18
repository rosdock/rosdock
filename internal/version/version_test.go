package version

import (
	"regexp"
	"testing"
)

// The agent image goes unquoted into the Compose file of the invite, so it must be a plain
// image reference: no space, quote, colon at the wrong place or line break (D-134).
var imageRef = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-][a-z0-9]+)*)+(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(@sha256:[0-9a-f]{64})?$`)

func TestAgentImage(t *testing.T) {
	if !imageRef.MatchString(AgentImage) {
		t.Errorf("AgentImage %q is no plain image reference", AgentImage)
	}
	for _, bad := range []string{"ghcr.io/rosdock/rosdock-agent:dev\n    privileged: true", "ghcr.io/x y", `ghcr.io/x"`, "ghcr.io/x:"} {
		if imageRef.MatchString(bad) {
			t.Errorf("%q passes", bad)
		}
	}
	for _, good := range []string{"registry.example.com/public/rosdock-agent:dev", "ghcr.io/rosdock/rosdock-agent:0.1.0", "registry.example.com:5000/a/b@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"} {
		if !imageRef.MatchString(good) {
			t.Errorf("%q fails", good)
		}
	}
}
