package agents

import (
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
)

// Which files a password can move out of (D-163, D-165), and who fills it in again.
func TestMoveTarget(t *testing.T) {
	f := func(path, kind string, compose bool) protocol.StackFile {
		return protocol.StackFile{Path: path, Kind: kind, Compose: compose}
	}
	for _, c := range []struct {
		f        protocol.StackFile
		target   bool
		onDeploy bool
	}{
		{f("compose.yaml", protocol.FileCompose, false), true, false},
		{f("sub/compose.yaml", protocol.FileCompose, false), false, false},
		{f("conf/app.yml", protocol.FileConfig, false), true, true},
		{f("app.YAML", protocol.FileConfig, false), true, true},
		// A configuration file that compose_files names too: Compose reads it, so it is one of
		// its files, right in the folder only (security review of D-165).
		{f("override.yml", protocol.FileConfig, true), true, false},
		{f("conf/override.yml", protocol.FileConfig, true), false, false},
		// Neither other formats, nor .env files, files named like a password or rosdock's own.
		{f("conf/app.json", protocol.FileConfig, false), false, false},
		{f("conf/.ENV.yml", protocol.FileConfig, false), false, false},
		{f("conf/.env", protocol.FileConfig, false), false, false},
		{f("conf/credentials.yml", protocol.FileConfig, false), false, false},
		{f("sub/_rosdock.yml", protocol.FileConfig, false), false, false},
		{f(".sops.yaml", protocol.FileConfig, false), false, false},
		{f("conf/app.yml", protocol.FileOther, false), false, false},
		{f("secrets.yml", protocol.FileSecret, true), false, false},
	} {
		if got := MoveTarget(c.f); got != c.target {
			t.Errorf("MoveTarget(%+v) = %v", c.f, got)
		}
		if got := OnDeploy(c.f); got != c.onDeploy {
			t.Errorf("OnDeploy(%+v) = %v", c.f, got)
		}
	}
	// A listed configuration file counts as a Compose file.
	off := offer([]protocol.StackFile{f("override.yml", protocol.FileConfig, false)}, true, []string{"override.yml"})
	if o := off["override.yml"]; !composeFile(o) || OnDeploy(o) {
		t.Errorf("listed configuration file: %+v", o)
	}
}
