package api

import "testing"

// D-139: one service of a stack is pulled or, if built on the host, built with its base
// pulled; a service name Compose would not allow gets no command.
func TestServiceCommand(t *testing.T) {
	if got := serviceCommand("/opt/stacks/immich", "immich-server", false); got != "cd '/opt/stacks/immich' && docker compose pull immich-server && docker compose up -d immich-server" {
		t.Errorf("pulled: %s", got)
	}
	if got := serviceCommand("/opt/stacks/app", "web", true); got != "cd '/opt/stacks/app' && docker compose build --pull --no-cache web && docker compose up -d web" {
		t.Errorf("built: %s", got)
	}
	for s, want := range map[string]bool{
		"web": true, "immich_server.1": true, "a-b": true,
		"": false, "-rm": false, "a b": false, "a;rm": false, "a'b": false, "a$(x)": false, "a\nb": false,
	} {
		if safeService(s) != want {
			t.Errorf("safeService(%q) = %v", s, !want)
		}
	}
}
