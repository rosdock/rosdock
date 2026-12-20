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

// D-158: a host follows the global switches unless its own file sets one; both ways.
func TestHostIntegrations(t *testing.T) {
	on, off := true, false
	host := "nas/" + FileName
	cfg, err := FromFiles(map[string]string{GlobalPath: "integrations: {sablier: false}\n", host: "integrations: {sablier: true, dnsweaver: false}\n"})
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.IntegrationsFor("nas"); got != (Integrations{Sablier: true}) {
		t.Errorf("own switches: %+v", got)
	}
	if got := cfg.IntegrationsFor("pi"); got != (Integrations{DNSWeaver: true}) {
		t.Errorf("a host without its own follows the global ones: %+v", got)
	}
	if o := cfg.HostIntegrations("nas"); o.Sablier == nil || !*o.Sablier || o.DNSWeaver == nil || *o.DNSWeaver {
		t.Errorf("%+v", o)
	}
	if o := cfg.HostIntegrations("pi"); o != (IntegrationOverrides{}) {
		t.Errorf("%+v", o)
	}

	const before = "# the NAS\ntimezone: Europe/Berlin\n"
	set, err := SetHostIntegrations([]byte(before), IntegrationOverrides{DNSWeaver: &off})
	if err != nil || !strings.Contains(string(set), "dnsweaver: false") || strings.Contains(string(set), "sablier") ||
		!strings.Contains(string(set), "# the NAS") || !strings.Contains(string(set), "timezone: Europe/Berlin") {
		t.Fatalf("%v\n%s", err, set)
	}
	both, err := SetHostIntegrations(set, IntegrationOverrides{Sablier: &on, DNSWeaver: &off})
	if err != nil || !strings.Contains(string(both), "sablier: true") || !strings.Contains(string(both), "dnsweaver: false") {
		t.Fatalf("%v\n%s", err, both)
	}
	cfg, err = FromFiles(map[string]string{host: string(both)})
	if err != nil || cfg.IntegrationsFor("nas") != (Integrations{Sablier: true}) {
		t.Fatalf("%v %+v", err, cfg.IntegrationsFor("nas"))
	}
	back, err := SetHostIntegrations(both, IntegrationOverrides{})
	if err != nil || strings.Contains(string(back), "integrations") || !strings.Contains(string(back), "timezone") {
		t.Fatalf("all as global removes the key: %v\n%s", err, back)
	}
	if out, err := SetHostIntegrations(both, IntegrationOverrides{Sablier: &on, DNSWeaver: &off}); err != nil || string(out) != string(both) {
		t.Errorf("the same switches leave the file as it is: %v\n%s", err, out)
	}
	if out, err := SetHostIntegrations(nil, IntegrationOverrides{}); err != nil || len(out) != 0 {
		t.Errorf("nothing to write into an empty file: %v %q", err, out)
	}
	for _, bad := range []string{"integrations: {sablier: maybe}\n", "integrations: {other: false}\n", "integrations: [sablier]\n"} {
		if _, err := FromFiles(map[string]string{host: bad}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
