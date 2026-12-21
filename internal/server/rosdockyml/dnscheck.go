package rosdockyml

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"
)

// Checking DNS records (D-162): key dns_check of the global file and of the file of a host. Off
// unless switched on, as the names go to a DNS server.

// Bounds of dns_check.
const (
	MinDNSInterval     = 5 * time.Minute
	MaxDNSInterval     = 24 * time.Hour
	DefaultDNSInterval = time.Hour
	// MaxDNSServers is the most DNS servers the settings name. This stage asks one; more,
	// with DoT and DoH, come later (D-162).
	MaxDNSServers  = 1
	maxDNSNameRune = 40
	// DNSSystem asks the DNS server of the system that the server runs on.
	DNSSystem = "system"
)

// DNSCheck are the global settings of the check.
type DNSCheck struct {
	Enabled  bool          `json:"enabled"`
	Interval time.Duration `json:"-"`
	Servers  []DNSServer   `json:"servers"`
}

// DNSServer is a DNS server the check asks: a name for the page and an address, DNSSystem or
// an IP address with an optional port.
type DNSServer struct {
	Name    string `json:"name" yaml:"name"`
	Address string `json:"address" yaml:"address"`
}

type dnsCheckYAML struct {
	Enabled  bool        `yaml:"enabled,omitempty"`
	Interval string      `yaml:"interval,omitempty"`
	Servers  []DNSServer `yaml:"servers,omitempty"`
}

// hostDNSCheckYAML is dns_check of the file of a host: nil follows the global switch.
type hostDNSCheckYAML struct {
	Enabled *bool `yaml:"enabled,omitempty"`
}

// DefaultDNSServers apply without servers: the DNS server of the system.
var DefaultDNSServers = []DNSServer{{Name: "System", Address: DNSSystem}}

func (d *dnsCheckYAML) compile() (DNSCheck, error) {
	out := DNSCheck{Interval: DefaultDNSInterval, Servers: DefaultDNSServers}
	if d == nil {
		return out, nil
	}
	out.Enabled = d.Enabled
	if d.Interval != "" {
		iv, err := time.ParseDuration(d.Interval)
		if err != nil || iv < MinDNSInterval || iv > MaxDNSInterval {
			return out, fmt.Errorf("dns_check.interval: a duration from %s to %s, such as 1h", "5m", "24h")
		}
		out.Interval = iv
	}
	if len(d.Servers) > 0 {
		if err := CheckDNSServers(d.Servers); err != nil {
			return out, err
		}
		out.Servers = d.Servers
	}
	return out, nil
}

// CheckDNSServers checks the DNS servers of the settings.
func CheckDNSServers(list []DNSServer) error {
	if len(list) > MaxDNSServers {
		return fmt.Errorf("dns_check.servers: at most %d", MaxDNSServers)
	}
	seen := map[string]bool{}
	for i, s := range list {
		n := strings.TrimSpace(s.Name)
		if n == "" || n != s.Name || utf8.RuneCountInString(n) > maxDNSNameRune || !OneLine(n) || seen[strings.ToLower(n)] {
			return fmt.Errorf("dns_check.servers[%d].name: a name of 1 to %d characters on one line, each once", i, maxDNSNameRune)
		}
		seen[strings.ToLower(n)] = true
		if _, err := DNSServerAddr(s.Address); err != nil {
			return fmt.Errorf("dns_check.servers[%d].address: %w", i, err)
		}
	}
	return nil
}

// ErrDNSAddress: the address of a DNS server is neither system nor an IP address with an
// optional port.
var ErrDNSAddress = errors.New("system, or an IP address such as 192.168.1.1 or [fd00::1]:5353")

// DNSServerAddr returns the IP address and port of a DNS server of the settings; for DNSSystem
// the zero value.
func DNSServerAddr(a string) (netip.AddrPort, error) {
	if a == DNSSystem {
		return netip.AddrPort{}, nil
	}
	ap, err := netip.ParseAddrPort(a)
	if ip, err2 := netip.ParseAddr(a); err2 == nil {
		ap, err = netip.AddrPortFrom(ip, 53), nil
	}
	if err != nil || ap.Port() == 0 || !oneHost(ap.Addr()) {
		return netip.AddrPort{}, ErrDNSAddress
	}
	return ap, nil
}

// oneHost reports whether ip names one machine: not 0.0.0.0, ::, a broadcast or multicast
// address, and without a zone.
func oneHost(ip netip.Addr) bool {
	u := ip.Unmap()
	return ip.Zone() == "" && !u.IsUnspecified() && !u.IsMulticast() && u != netip.AddrFrom4([4]byte{255, 255, 255, 255})
}

// DNSCheck returns the global settings of the check.
func (c *Config) DNSCheck() DNSCheck {
	g, _ := c.files[GlobalPath].(*global)
	var d *dnsCheckYAML
	if g != nil {
		d = g.DNSCheck
	}
	out, _ := d.compile() // checked in parseGlobal
	return out
}

// HostDNSCheck returns the switch of a host's own file: nil follows the global one.
func (c *Config) HostDNSCheck(host string) *bool {
	a, _ := c.files[AgentPath(host)].(*agentFile)
	if a == nil || a.DNSCheck == nil {
		return nil
	}
	return a.DNSCheck.Enabled
}

// DNSCheckFor reports whether the names of a host are checked: dnsweaver is on for it, and its
// own switch or else the global one is on.
func (c *Config) DNSCheckFor(host string) bool {
	if !c.IntegrationsFor(host).DNSWeaver {
		return false
	}
	if own := c.HostDNSCheck(host); own != nil {
		return *own
	}
	return c.DNSCheck().Enabled
}

// SetDNSCheck returns the global file with dns_check replaced; with the defaults the key goes.
func SetDNSCheck(data []byte, d DNSCheck) ([]byte, error) {
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	if d.Interval < MinDNSInterval || d.Interval > MaxDNSInterval {
		return nil, errors.New("dns_check.interval: from 5m to 24h")
	}
	if err := CheckDNSServers(d.Servers); err != nil {
		return nil, err
	}
	v := dnsCheckYAML{Enabled: d.Enabled}
	if d.Interval != DefaultDNSInterval {
		v.Interval = formatDuration(d.Interval)
	}
	if !sameServers(d.Servers, DefaultDNSServers) {
		v.Servers = d.Servers
	}
	none := v.Interval == "" && v.Servers == nil && !v.Enabled
	return checkedGlobal(setKey(data, "dns_check", v, none))
}

func sameServers(a, b []DNSServer) bool {
	if len(a) == 0 {
		return true // none is the default
	}
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// formatDuration writes 1h, 90m or 2h30m without the zero parts of time.Duration.String.
func formatDuration(d time.Duration) string {
	s := d.String() // such as 1h0m0s, 2h10m0s, 5m0s, 5m30s
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// SetHostDNSCheck returns the file of a host with its switch set; nil removes it.
func SetHostDNSCheck(data []byte, on *bool) ([]byte, error) {
	a, err := parseAgent(data)
	if err != nil {
		return nil, err
	}
	var cur *bool
	if a.DNSCheck != nil {
		cur = a.DNSCheck.Enabled
	}
	if same(cur, on) {
		return data, nil
	}
	return checkedAgent(setKey(data, "dns_check", hostDNSCheckYAML{Enabled: on}, on == nil))
}
