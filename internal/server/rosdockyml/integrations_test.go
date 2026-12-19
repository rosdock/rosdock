package rosdockyml

import (
	"strings"
	"testing"
)

func TestIntegrations(t *testing.T) {
	if Empty().Integrations() != DefaultIntegrations {
		t.Error("without a file both are on")
	}
	const before = "# mine\nsites:\n  home: {}\n"
	off, err := SetIntegrations([]byte(before), Integrations{DNSWeaver: true})
	if err != nil || !strings.Contains(string(off), "integrations:\n") || !strings.Contains(string(off), "sablier: false") ||
		strings.Contains(string(off), "dnsweaver") || !strings.Contains(string(off), "# mine") {
		t.Fatalf("%v\n%s", err, off)
	}
	cfg, err := FromFiles(map[string]string{GlobalPath: string(off)})
	if err != nil || cfg.Integrations() != (Integrations{DNSWeaver: true}) {
		t.Fatalf("%v %+v", err, cfg.Integrations())
	}
	on, err := SetIntegrations(off, DefaultIntegrations)
	if err != nil || strings.Contains(string(on), "integrations") {
		t.Fatalf("everything on removes the key: %v\n%s", err, on)
	}
	if _, err := FromFiles(map[string]string{GlobalPath: "integrations: {sablier: maybe}\n"}); err == nil {
		t.Error("no switch")
	}
}
