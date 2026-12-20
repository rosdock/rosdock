package rosdockyml

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestIgnore(t *testing.T) {
	c := configOf(t, map[string]string{
		GlobalPath: "ignore:\n  networks:\n    shared: {codes: [network.empty], reason: Reserve für später}\n",
		AgentPath("nas"): "ignore:\n  networks:\n    shared: {codes: [network.name], reason: alt}\n" +
			"  containers:\n    pihole: {codes: [port.bypass, socket.mounted], reason: DNS für das LAN}\n" +
			"  volumes:\n    spare: {codes: [volume.orphaned], reason: Für das Backup}\n",
	})
	for _, tc := range []struct {
		agent, kind, name, code, reason, by string
	}{
		{"nas", IgnoreNetwork, "shared", "network.name", "alt", HiddenByAgent},
		{"nas", IgnoreNetwork, "shared", "network.empty", "Reserve für später", HiddenByGlobal},
		{"pi", IgnoreNetwork, "shared", "network.empty", "Reserve für später", HiddenByGlobal},
		{"nas", IgnoreContainer, "pihole", "socket.mounted", "DNS für das LAN", HiddenByAgent},
		{"nas", IgnoreContainer, "pihole", "port.open", "", ""},
		{"pi", IgnoreContainer, "pihole", "port.bypass", "", ""},
		{"nas", IgnoreContainer, "shared", "network.name", "", ""},
		{"nas", IgnoreVolume, "spare", "volume.orphaned", "Für das Backup", HiddenByAgent},
		{"nas", IgnoreNetwork, "spare", "volume.orphaned", "", ""},
		{"pi", IgnoreVolume, "spare", "volume.orphaned", "", ""},
	} {
		reason, by, ok := c.Hidden(tc.agent, tc.kind, tc.name, tc.code)
		if reason != tc.reason || by != tc.by || ok != (tc.by != "") {
			t.Errorf("%+v: %q %q %v", tc, reason, by, ok)
		}
	}

	for name, src := range map[string]string{
		"containers in the global file": "ignore:\n  containers:\n    a: {codes: [x], reason: r}\n",
		"no reason":                     "ignore:\n  networks:\n    a: {codes: [network.empty]}\n",
		"no codes":                      "ignore:\n  networks:\n    a: {codes: [], reason: r}\n",
		"bad code":                      "ignore:\n  networks:\n    a: {codes: [Port Bypass], reason: r}\n",
		"two lines":                     "ignore:\n  networks:\n    a: {codes: [x], reason: \"a\\nb\"}\n",
		"bad name":                      "ignore:\n  networks:\n    \"-a\": {codes: [x], reason: r}\n",
		"volumes in the global file":    "ignore:\n  volumes:\n    a: {codes: [x], reason: r}\n",
		"unknown key":                   "ignore:\n  images:\n    a: {codes: [x], reason: r}\n",
	} {
		if _, err := FromFiles(map[string]string{GlobalPath: src}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// D-161: ignore.files hides a finding of a file: in the file of the host relative to its
// folder, in the global file by the whole path.
func TestIgnoreFiles(t *testing.T) {
	c := configOf(t, map[string]string{
		GlobalPath:       "ignore:\n  files:\n    pi/web/app.conf: {codes: [repo.secret], reason: Testwert}\n    docs/setup.md: {codes: [repo.secret], reason: Beispiel}\n",
		AgentPath("nas"): "ignore:\n  files:\n    shop/compose.yaml: {codes: [repo.secret], reason: Nur im LAN}\n",
	})
	for _, tc := range []struct {
		agent, name, reason, by string
	}{
		{"nas", "shop/compose.yaml", "Nur im LAN", HiddenByAgent},
		{"pi", "shop/compose.yaml", "", ""},
		{"pi", "web/app.conf", "Testwert", HiddenByGlobal},
		{"", "docs/setup.md", "Beispiel", HiddenByGlobal},
		{"nas", "docs/setup.md", "", ""},
		{"", "shop/compose.yaml", "", ""},
	} {
		reason, by, ok := c.Hidden(tc.agent, IgnoreFile, tc.name, "repo.secret")
		if reason != tc.reason || by != tc.by || ok != (tc.by != "") {
			t.Errorf("%+v: %q %q %v", tc, reason, by, ok)
		}
	}
	for _, name := range []string{"/etc/passwd", "../x", "a//b", "./a", "a\tb"} {
		src := "ignore:\n  files:\n    \"" + name + "\": {codes: [repo.secret], reason: r}\n"
		if _, err := FromFiles(map[string]string{AgentPath("nas"): src}); err == nil {
			t.Errorf("%q: accepted", name)
		}
	}
	out, err := Hide([]byte("timezone: Europe/Berlin\n"), IgnoreFile, "shop/compose.yaml", "repo.secret", "Nur im LAN")
	if err != nil {
		t.Fatal(err)
	}
	if want := "timezone: Europe/Berlin\nignore:\n  files:\n    shop/compose.yaml:\n      codes:\n      - repo.secret\n      reason: Nur im LAN\n"; string(out) != want {
		t.Errorf("hide:\n%s", out)
	}
	if _, err := Hide(nil, IgnoreFile, "../x", "repo.secret", "r"); err == nil {
		t.Error("a path outside: accepted")
	}
}

func TestHideUnhide(t *testing.T) {
	src := []byte("# Settings of nas\ntimezone: Europe/Berlin\n")
	out, err := Hide(src, IgnoreContainer, "pihole", "port.bypass", " DNS für das LAN ")
	if err != nil {
		t.Fatal(err)
	}
	out, err = Hide(out, IgnoreContainer, "pihole", "socket.mounted", "DNS und Updates")
	if err != nil {
		t.Fatal(err)
	}
	out, err = Hide(out, IgnoreNetwork, "shared", "network.empty", "Reserve")
	if err != nil {
		t.Fatal(err)
	}
	out, err = Hide(out, IgnoreVolume, "spare", "volume.orphaned", "Für das Backup")
	if err != nil {
		t.Fatal(err)
	}
	c := configOf(t, map[string]string{AgentPath("nas"): string(out)})
	if r, _, ok := c.Hidden("nas", IgnoreContainer, "pihole", "port.bypass"); !ok || r != "DNS und Updates" {
		t.Fatalf("%q %v\n%s", r, ok, out)
	}
	if e, ok := c.IgnoreEntryOf("nas", IgnoreContainer, "pihole"); !ok || len(e.Codes) != 2 {
		t.Fatalf("%+v", e)
	}
	if r, by, ok := c.Hidden("nas", IgnoreVolume, "spare", "volume.orphaned"); !ok || r != "Für das Backup" || by != HiddenByAgent {
		t.Fatalf("volume: %q %q %v\n%s", r, by, ok, out)
	}
	if !strings.HasPrefix(string(out), "# Settings of nas") || !strings.Contains(string(out), "timezone: Europe/Berlin") {
		t.Fatalf("%s", out)
	}
	for _, bad := range []struct{ kind, name, code, reason string }{
		{IgnoreContainer, "pihole", "port.bypass", " "},
		{IgnoreContainer, "-x", "port.bypass", "r"},
		{IgnoreNetwork, "shared", "Bad", "r"},
		{"image", "data", "x", "r"},
		{IgnoreVolume, "-data", "volume.orphaned", "r"},
	} {
		if _, err := Hide(out, bad.kind, bad.name, bad.code, bad.reason); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}

	out, err = Unhide(out, IgnoreContainer, "pihole", "port.bypass")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Unhide(out, IgnoreContainer, "pihole", "port.bypass"); !errors.Is(err, ErrNotHidden) {
		t.Fatalf("twice: %v", err)
	}
	out, err = Unhide(out, IgnoreContainer, "pihole", "socket.mounted")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "containers") || !strings.Contains(string(out), "shared") {
		t.Fatalf("%s", out)
	}
	out, err = Unhide(out, IgnoreNetwork, "shared", "network.empty")
	if err != nil {
		t.Fatal(err)
	}
	out, err = Unhide(out, IgnoreVolume, "spare", "volume.orphaned")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "ignore") || !strings.Contains(string(out), "timezone") {
		t.Fatalf("%s", out)
	}
}

// A name that yaml would read as a number or a bool is written in quotes, so it can be hidden and
// shown again like any other.
func TestHideNameThatLooksLikeANumber(t *testing.T) {
	for _, name := range []string{"2024", "123", "true", "null", "1e3", "0x1F", "1.5"} {
		out, err := Hide([]byte("timezone: Europe/Berlin\n"), IgnoreVolume, name, "volume.orphaned", "Backup")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		c := configOf(t, map[string]string{AgentPath("nas"): string(out)})
		if _, _, ok := c.Hidden("nas", IgnoreVolume, name, "volume.orphaned"); !ok {
			t.Fatalf("%s not hidden\n%s", name, out)
		}
		if out, err = Unhide(out, IgnoreVolume, name, "volume.orphaned"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(string(out), "ignore") {
			t.Fatalf("%s\n%s", name, out)
		}
	}
}

// A reason counts characters, as the input in the UI does: 500 umlauts fit, though they are
// 1 000 bytes; the 501st character, a line break or invalid UTF-8 do not. Mute uses the same rule.
func TestReasonLength(t *testing.T) {
	ok := strings.Repeat("ü", MaxReasonRunes)
	for s, want := range map[string]bool{ok: true, ok + "a": false, "a\nb": false, "a\x00": false, "\xff": false, " ": false} {
		if got := CheckReason(s) == nil; got != want {
			t.Errorf("%.12q: %v", s, got)
		}
	}
	file := NewAgentFile("a.example.org")
	if _, err := SetMute(file, Mute{Until: time.Now().Add(time.Hour), Reason: ok}); err != nil {
		t.Fatal(err)
	}
	if _, err := SetMute(file, Mute{Until: time.Now().Add(time.Hour), Reason: ok + "a"}); err == nil {
		t.Fatal("501 characters")
	}
}
