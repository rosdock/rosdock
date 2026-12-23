package server

import (
	"testing"

	"github.com/rosdock/rosdock/internal/server/routes"
)

// D-185: a name without a target of its own leads to the target of the host, but a name of
// cloudflared leads to Cloudflare, so for it any answer counts.
func TestDNSTarget(t *testing.T) {
	for _, c := range []struct {
		r    routes.DNSRecord
		want string
	}{
		{routes.DNSRecord{Name: "a.example.org", Source: routes.SourceDNSWeaver}, "192.168.1.10"},
		{routes.DNSRecord{Name: "a.example.org", Source: routes.KindCaddy}, "192.168.1.10"},
		{routes.DNSRecord{Name: "a.example.org", Source: routes.SourceDNSWeaver, Target: "10.0.0.5"}, "10.0.0.5"},
		{routes.DNSRecord{Name: "a.example.org", Source: routes.KindCloudflared}, ""},
	} {
		if got := dnsTarget(c.r, "192.168.1.10"); got != c.want {
			t.Errorf("%+v: %q, want %q", c.r, got, c.want)
		}
	}
}
