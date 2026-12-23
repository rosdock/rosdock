package rosdockyml

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/names"
)

// Checking DNS records (D-162): key dns_check of the global file and of the file of a host. Off
// unless switched on, as the names go to a DNS server.

// Bounds of dns_check.
const (
	MinDNSInterval     = 5 * time.Minute
	MaxDNSInterval     = 24 * time.Hour
	DefaultDNSInterval = time.Hour
	// MaxDNSServers is the most DNS servers the settings name (D-162).
	MaxDNSServers = 5
	// MaxDNSNames is the most names a host names by hand (D-162).
	MaxDNSNames = 100
	// MaxDNSAlsoFrom is the most names that agents of other sites look up too, and
	// MaxDNSAlsoAgents the most such agents of one name (D-186).
	MaxDNSAlsoFrom   = 500
	MaxDNSAlsoAgents = 20
	maxDNSNameRune   = 40
	maxDNSAddress    = 300 // bytes of an address, a URL of DoH included
	maxDNSPath       = 200 // bytes of the path of a URL of DoH
	// DNSSystem asks the DNS server of the system that the server runs on.
	DNSSystem = "system"
	// Ports of DNS by UDP and TCP, and of DNS over TLS (RFC 7858).
	dnsPort = 53
	dotPort = 853
	// dohPath is the path of DoH when the URL names none, as most DNS servers use it.
	dohPath = "/dns-query"
)

// Kinds of DNS servers.
const (
	DNSPlain = "dns"   // an IP address, by UDP and, for an answer cut short, TCP
	DNSTLS   = "tls"   // DNS over TLS: tls://name or address, port 853 unless given
	DNSHTTPS = "https" // DNS over HTTPS: https://name/path
)

// DNSCheck are the global settings of the check.
type DNSCheck struct {
	Enabled  bool          `json:"enabled"`
	Interval time.Duration `json:"-"`
	Servers  []DNSServer   `json:"servers"`
	// Agents: the agents look the names up too, at the DNS server of their own system; off by
	// default, each host can follow it or have its own (D-171).
	Agents bool `json:"agents"`
	// AgentFindings: a name missing or leading elsewhere for an agent makes a finding; else its
	// answers are only shown.
	AgentFindings bool `json:"agent_findings"`
	// AlsoFrom are the names that agents of other sites look up too (D-186), each name once in
	// the form dnsKey gives, the agents sorted. SetDNSCheck keeps them as the file has them.
	AlsoFrom []DNSAlsoFrom `json:"-"`
}

// DNSAlsoFrom is a name that agents look up too, besides the agents of its own site (D-186).
type DNSAlsoFrom struct {
	Name   string   `json:"name" yaml:"name"`
	Agents []string `json:"agents" yaml:"agents"`
}

// DNSServer is a DNS server the check asks: a name for the page and an address, DNSSystem, an IP
// address with an optional port, tls:// or https:// (D-162).
type DNSServer struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	// Target is where the names should lead at this DNS server, before the target of a name:
	// an IP address or a name; "" for none. A public DNS server often leads a name to the
	// address of the connection.
	Target string `json:"target"`
	// Findings: a name missing or leading elsewhere at this DNS server makes a finding; else
	// its answers are only shown. On for the first DNS server, off for the others by default.
	Findings bool `json:"findings"`
}

type dnsServerYAML struct {
	Name     string `yaml:"name"`
	Address  string `yaml:"address"`
	Target   string `yaml:"target,omitempty"`
	Findings *bool  `yaml:"findings,omitempty"`
}

type dnsCheckYAML struct {
	Enabled  bool            `yaml:"enabled,omitempty"`
	Interval string          `yaml:"interval,omitempty"`
	Servers  []dnsServerYAML `yaml:"servers,omitempty"`
	Agents   *dnsAgentsYAML  `yaml:"agents,omitempty"`    // D-171
	AlsoFrom []DNSAlsoFrom   `yaml:"also_from,omitempty"` // D-186
}

// empty reports whether the key can go: everything as without it.
func (d dnsCheckYAML) empty() bool {
	return !d.Enabled && d.Interval == "" && d.Servers == nil && d.Agents == nil && len(d.AlsoFrom) == 0
}

// dnsAgentsYAML is the lookup by the agents (D-171).
type dnsAgentsYAML struct {
	Enabled  bool `yaml:"enabled,omitempty"`
	Findings bool `yaml:"findings,omitempty"`
}

// hostDNSCheckYAML is dns_check of the file of a host: Enabled nil follows the global switch;
// Skip names the DNS servers of the global settings that this host leaves out; Target is where
// its names lead when a record names no target, such as the address of its reverse proxy; Names
// are names entered by hand, each with a target of its own or none.
type hostDNSCheckYAML struct {
	Enabled *bool     `yaml:"enabled,omitempty"`
	Agent   *bool     `yaml:"agent,omitempty"` // the lookup by its agent (D-171)
	Skip    []string  `yaml:"skip,omitempty"`
	Target  string    `yaml:"target,omitempty"`
	Names   []DNSName `yaml:"names,omitempty"`
}

// empty reports whether the key can go: everything as without it.
func (h hostDNSCheckYAML) empty() bool {
	return h.Enabled == nil && h.Agent == nil && len(h.Skip) == 0 && h.Target == "" && len(h.Names) == 0
}

// DNSName is a name a host names by hand for the check, with where it should lead: an IP
// address or a name; "" for the target of the host, or any (D-162).
type DNSName struct {
	Name   string `json:"name" yaml:"name"`
	Target string `json:"target" yaml:"target,omitempty"`
}

// DefaultDNSServers apply without servers: the DNS server of the system.
var DefaultDNSServers = []DNSServer{{Name: "System", Address: DNSSystem, Findings: true}}

// findingsByDefault reports whether the DNS server at position i makes findings without a
// findings key: the first one does, the others only show.
func findingsByDefault(i int) bool { return i == 0 }

func (d *dnsCheckYAML) compile() (DNSCheck, error) {
	out := DNSCheck{Interval: DefaultDNSInterval, Servers: DefaultDNSServers}
	if d == nil {
		return out, nil
	}
	out.Enabled = d.Enabled
	out.AlsoFrom = d.AlsoFrom // put in order and checked by parseGlobal, once per file
	if d.Agents != nil {
		out.Agents, out.AgentFindings = d.Agents.Enabled, d.Agents.Findings
	}
	if d.Interval != "" {
		iv, err := time.ParseDuration(d.Interval)
		if err != nil || iv < MinDNSInterval || iv > MaxDNSInterval {
			return out, fmt.Errorf("dns_check.interval: a duration from %s to %s, such as 1h", "5m", "24h")
		}
		out.Interval = iv
	}
	if len(d.Servers) > 0 {
		list := make([]DNSServer, len(d.Servers))
		for i, s := range d.Servers {
			list[i] = DNSServer{Name: s.Name, Address: s.Address, Target: s.Target, Findings: findingsByDefault(i)}
			if s.Findings != nil {
				list[i].Findings = *s.Findings
			}
		}
		if err := CheckDNSServers(list); err != nil {
			return out, err
		}
		out.Servers = list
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
		if !validServerName(s.Name) || seen[strings.ToLower(s.Name)] {
			return fmt.Errorf("dns_check.servers[%d].name: a name of 1 to %d characters on one line, each once", i, maxDNSNameRune)
		}
		seen[strings.ToLower(s.Name)] = true
		if _, err := ParseDNSServer(s.Address); err != nil {
			return fmt.Errorf("dns_check.servers[%d].address: %w", i, err)
		}
		if !ValidDNSTarget(s.Target) {
			return fmt.Errorf("dns_check.servers[%d].target: %w", i, ErrDNSTarget)
		}
	}
	return nil
}

// validServerName reports whether n can name a DNS server: 1 to 40 characters on one line,
// without spaces around.
func validServerName(n string) bool {
	t := strings.TrimSpace(n)
	return t != "" && t == n && utf8.RuneCountInString(n) <= maxDNSNameRune && OneLine(n)
}

// ErrDNSAddress: the address of a DNS server is none of the forms rosdock asks.
var ErrDNSAddress = errors.New("system, an IP address such as 192.168.1.1 or [fd00::1]:5353, tls://dns.example.org or https://dns.example.org/dns-query")

// ErrDNSTarget: a target is neither an IP address nor a DNS name.
var ErrDNSTarget = errors.New("an IP address such as 192.168.1.10 or a name such as proxy.example.org")

// DNSEndpoint is a DNS server of the settings taken apart.
type DNSEndpoint struct {
	Kind string         // DNSSystem, DNSPlain, DNSTLS or DNSHTTPS
	Addr netip.AddrPort // DNSPlain
	// Host is what the certificate must name (DNSTLS, DNSHTTPS): a name or an IP address.
	Host string
	Port uint16 // DNSTLS, DNSHTTPS
	URL  string // DNSHTTPS: the URL asked, with the path
}

// String is the endpoint as the check asks it: host:port, tls://host:port or the URL.
func (e DNSEndpoint) String() string {
	switch e.Kind {
	case DNSPlain:
		return e.Addr.String()
	case DNSTLS:
		return "tls://" + net.JoinHostPort(e.Host, strconv.Itoa(int(e.Port)))
	case DNSHTTPS:
		return e.URL
	}
	return ""
}

// ParseDNSServer takes the address of a DNS server of the settings apart.
func ParseDNSServer(a string) (DNSEndpoint, error) {
	if a == DNSSystem {
		return DNSEndpoint{Kind: DNSSystem}, nil
	}
	if a == "" || len(a) > maxDNSAddress || !printableASCII(a) {
		return DNSEndpoint{}, ErrDNSAddress
	}
	switch {
	case strings.HasPrefix(a, "tls://"):
		host, port, ok := hostPort(strings.TrimPrefix(a, "tls://"), dotPort)
		if !ok {
			return DNSEndpoint{}, ErrDNSAddress
		}
		return DNSEndpoint{Kind: DNSTLS, Host: host, Port: port}, nil
	case strings.HasPrefix(a, "https://"):
		return parseDoH(a)
	}
	ap, err := netip.ParseAddrPort(a)
	if ip, err2 := netip.ParseAddr(a); err2 == nil {
		ap, err = netip.AddrPortFrom(ip, dnsPort), nil
	}
	if err != nil || ap.Port() == 0 || !oneHost(ap.Addr()) {
		return DNSEndpoint{}, ErrDNSAddress
	}
	return DNSEndpoint{Kind: DNSPlain, Addr: ap}, nil
}

// parseDoH takes a URL of DoH apart: https, a host, an optional port and path, nothing else.
// Without a path the URL asks /dns-query.
func parseDoH(a string) (DNSEndpoint, error) {
	u, err := url.Parse(a)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || strings.Contains(a, "#") || u.RawPath != "" {
		return DNSEndpoint{}, ErrDNSAddress
	}
	host, port, ok := hostPort(u.Host, 443)
	if !ok {
		return DNSEndpoint{}, ErrDNSAddress
	}
	p := u.Path
	if p == "" || p == "/" {
		p = dohPath
	}
	if len(p) > maxDNSPath || strings.ContainsAny(p, "{}\\") || strings.Contains(p, "/../") || strings.HasSuffix(p, "/..") {
		return DNSEndpoint{}, ErrDNSAddress
	}
	hp := host
	if strings.Contains(host, ":") {
		hp = "[" + host + "]"
	}
	if port != 443 {
		hp = net.JoinHostPort(host, strconv.Itoa(int(port)))
	}
	return DNSEndpoint{Kind: DNSHTTPS, Host: host, Port: port, URL: "https://" + hp + p}, nil
}

// hostPort takes host[:port] apart: an IP address of one machine (IPv6 in brackets with a port)
// or a DNS name, and a port from 1 to 65535, def if none is given.
func hostPort(s string, def uint16) (string, uint16, bool) {
	if s == "" {
		return "", 0, false
	}
	bracket := s[0] == '[' && strings.HasSuffix(s, "]")
	if ip, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")); err == nil && (bracket || !strings.ContainsAny(s, "[]")) {
		return ip.String(), def, oneHost(ip) && (!bracket || ip.Is6())
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().String(), ap.Port(), ap.Port() != 0 && oneHost(ap.Addr())
	}
	host, port := s, def
	if h, p, err := net.SplitHostPort(s); err == nil {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 || p != strconv.FormatUint(n, 10) {
			return "", 0, false
		}
		host, port = h, uint16(n)
	}
	if strings.ContainsAny(host, "[]:") || !validHostName(host) {
		return "", 0, false
	}
	return strings.ToLower(host), port, true
}

// validHostName reports whether n is a DNS name of a machine: labels of 1 to 63 letters, digits
// and -, not starting or ending with -, at most 253 characters, the last label not a number.
func validHostName(n string) bool {
	if n == "" || len(n) > 253 {
		return false
	}
	labels := strings.Split(n, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for i := 0; i < len(l); i++ {
			c := l[i] | 0x20
			if !(c >= 'a' && c <= 'z' || l[i] >= '0' && l[i] <= '9' || l[i] == '-') {
				return false
			}
		}
	}
	_, err := strconv.Atoi(labels[len(labels)-1])
	return err != nil
}

// ValidDNSTarget reports whether t can be the target of a DNS server: empty, an IP address of
// one machine, or a DNS name (with _ as in records, an optional final dot).
func ValidDNSTarget(t string) bool {
	if t == "" {
		return true
	}
	if ip, err := netip.ParseAddr(t); err == nil {
		return oneHost(ip)
	}
	n := strings.TrimSuffix(t, ".")
	return validHostName(strings.ReplaceAll(n, "_", "x"))
}

// printableASCII reports whether s holds only printable ASCII without spaces.
func printableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] >= 0x7f {
			return false
		}
	}
	return true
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

// HostDNSAgent returns the switch of the lookup by the agent of a host as its file has it:
// nil follows the global setting (D-171).
func (c *Config) HostDNSAgent(host string) *bool {
	a, _ := c.files[AgentPath(host)].(*agentFile)
	if a == nil || a.DNSCheck == nil {
		return nil
	}
	return a.DNSCheck.Agent
}

// DNSAgentFor reports whether the agent of a host looks the names up (D-171): its own switch,
// else the global one.
func (c *Config) DNSAgentFor(host string) bool {
	if own := c.HostDNSAgent(host); own != nil {
		return *own
	}
	return c.DNSCheck().Agents
}

// HostDNSSkip returns the names of the DNS servers that a host leaves out, as its file names
// them; names that the global settings do not have count for nothing.
func (c *Config) HostDNSSkip(host string) []string {
	a, _ := c.files[AgentPath(host)].(*agentFile)
	if a == nil || a.DNSCheck == nil {
		return nil
	}
	return a.DNSCheck.Skip
}

// DNSCheckFor reports whether the names of a host are checked: its own switch or else the
// global one is on. It does not need dnsweaver: the host names of the routes of every proxy are
// checked too (D-185).
func (c *Config) DNSCheckFor(host string) bool {
	if own := c.HostDNSCheck(host); own != nil {
		return *own
	}
	return c.DNSCheck().Enabled
}

// SetDNSCheck returns the global file with dns_check replaced; with the defaults the key goes.
func SetDNSCheck(data []byte, d DNSCheck) ([]byte, error) {
	g, err := parseGlobal(data)
	if err != nil {
		return nil, err
	}
	if d.Interval < MinDNSInterval || d.Interval > MaxDNSInterval {
		return nil, errors.New("dns_check.interval: from 5m to 24h")
	}
	if err := CheckDNSServers(d.Servers); err != nil {
		return nil, err
	}
	v := dnsCheckYAML{Enabled: d.Enabled}
	if d.Agents || d.AgentFindings {
		v.Agents = &dnsAgentsYAML{Enabled: d.Agents, Findings: d.AgentFindings}
	}
	if d.Interval != DefaultDNSInterval {
		v.Interval = formatDuration(d.Interval)
	}
	if !sameServers(d.Servers, DefaultDNSServers) {
		for i, s := range d.Servers {
			y := dnsServerYAML{Name: s.Name, Address: s.Address, Target: s.Target}
			if s.Findings != findingsByDefault(i) {
				y.Findings = &s.Findings
			}
			v.Servers = append(v.Servers, y)
		}
	}
	if g.DNSCheck != nil {
		v.AlsoFrom = g.DNSCheck.AlsoFrom // changed only by SetDNSAlsoFrom (D-186)
	}
	return checkedGlobal(setKey(data, "dns_check", v, v.empty()))
}

// SetDNSAlsoFrom returns the global file with the agents that look a name up too (D-186); none
// removes the name. The other settings of the check stay.
func SetDNSAlsoFrom(data []byte, name string, agents []string) ([]byte, error) {
	g, err := parseGlobal(data)
	if err != nil {
		return nil, err
	}
	cur := dnsCheckYAML{}
	if g.DNSCheck != nil {
		cur = *g.DNSCheck
	}
	key := dnsKey(name)
	next := slices.Clone(agents)
	slices.Sort(next)
	list := slices.DeleteFunc(slices.Clone(cur.AlsoFrom), func(a DNSAlsoFrom) bool { return a.Name == key })
	if len(next) > 0 {
		list = append(list, DNSAlsoFrom{Name: key, Agents: next})
		slices.SortFunc(list, func(a, b DNSAlsoFrom) int { return strings.Compare(a.Name, b.Name) })
	}
	if err := CheckDNSAlsoFrom(list); err != nil {
		return nil, err
	}
	if slices.EqualFunc(list, cur.AlsoFrom, func(a, b DNSAlsoFrom) bool { return a.Name == b.Name && slices.Equal(a.Agents, b.Agents) }) {
		return data, nil
	}
	cur.AlsoFrom = list
	if len(list) == 0 {
		cur.AlsoFrom = nil
	}
	return checkedGlobal(setKey(data, "dns_check", cur, cur.empty()))
}

// orderDNSAlsoFrom puts a list as a person may write it in the form the check compares: each
// name in lower case without the final dot, its agents sorted and each once (D-186).
func orderDNSAlsoFrom(list []DNSAlsoFrom) []DNSAlsoFrom {
	if list == nil {
		return nil
	}
	out := make([]DNSAlsoFrom, len(list))
	for i, a := range list {
		agents := slices.Clone(a.Agents)
		slices.Sort(agents)
		out[i] = DNSAlsoFrom{Name: dnsKey(a.Name), Agents: slices.Compact(agents)}
	}
	return out
}

// CheckDNSAlsoFrom checks the names that agents of other sites look up too (D-186): at most
// MaxDNSAlsoFrom, each a DNS name once, lower case and without the final dot, with 1 to
// MaxDNSAlsoAgents names of agents, sorted, each once.
func CheckDNSAlsoFrom(list []DNSAlsoFrom) error {
	if len(list) > MaxDNSAlsoFrom {
		return fmt.Errorf("dns_check.also_from: at most %d", MaxDNSAlsoFrom)
	}
	seen := map[string]bool{}
	for i, a := range list {
		if !ValidDNSName(a.Name) || a.Name != dnsKey(a.Name) || seen[a.Name] {
			return fmt.Errorf("dns_check.also_from[%d].name: %w, in lower case without the final dot, each once", i, ErrDNSName)
		}
		seen[a.Name] = true
		if len(a.Agents) == 0 || len(a.Agents) > MaxDNSAlsoAgents {
			return fmt.Errorf("dns_check.also_from[%d].agents: 1 to %d", i, MaxDNSAlsoAgents)
		}
		for j, n := range a.Agents {
			if names.Agent(n) != nil || j > 0 && a.Agents[j-1] >= n {
				return fmt.Errorf("dns_check.also_from[%d].agents[%d]: the name of an agent, sorted, each once", i, j)
			}
		}
	}
	return nil
}

// DNSKey is a name as the check compares it: lower case, without the final dot.
func DNSKey(n string) string { return dnsKey(n) }

func sameServers(a, b []DNSServer) bool {
	if len(a) == 0 {
		return true // none is the default
	}
	return slices.Equal(a, b)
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

// SetHostDNSCheck returns the file of a host with its switch set; nil removes it. The DNS
// servers it leaves out stay.
func SetHostDNSCheck(data []byte, on *bool) ([]byte, error) {
	a, err := parseAgent(data)
	if err != nil {
		return nil, err
	}
	cur := hostDNSCheckYAML{}
	if a.DNSCheck != nil {
		cur = *a.DNSCheck
	}
	if same(cur.Enabled, on) {
		return data, nil
	}
	cur.Enabled = on
	return checkedAgent(setKey(data, "dns_check", cur, cur.empty()))
}

// SetHostDNSAgent returns the file of a host with the switch of the lookup by its agent: true,
// false, or nil to follow the global setting (D-171).
func SetHostDNSAgent(data []byte, on *bool) ([]byte, error) {
	a, err := parseAgent(data)
	if err != nil {
		return nil, err
	}
	cur := hostDNSCheckYAML{}
	if a.DNSCheck != nil {
		cur = *a.DNSCheck
	}
	if same(cur.Agent, on) {
		return data, nil
	}
	cur.Agent = on
	return checkedAgent(setKey(data, "dns_check", cur, cur.empty()))
}

// SetHostDNSSkip returns the file of a host with the DNS servers it leaves out; none removes
// the list. The switch stays.
func SetHostDNSSkip(data []byte, skip []string) ([]byte, error) {
	if err := CheckDNSSkip(skip); err != nil {
		return nil, err
	}
	a, err := parseAgent(data)
	if err != nil {
		return nil, err
	}
	cur := hostDNSCheckYAML{}
	if a.DNSCheck != nil {
		cur = *a.DNSCheck
	}
	next := slices.Clone(skip)
	slices.Sort(next)
	if slices.Equal(cur.Skip, next) || len(cur.Skip) == 0 && len(next) == 0 {
		return data, nil
	}
	cur.Skip = next
	if len(next) == 0 {
		cur.Skip = nil
	}
	return checkedAgent(setKey(data, "dns_check", cur, cur.empty()))
}

// CheckDNSSkip checks the DNS servers a host leaves out: names as DNS servers have, each once,
// at most MaxDNSServers.
func CheckDNSSkip(skip []string) error {
	if len(skip) > MaxDNSServers {
		return fmt.Errorf("dns_check.skip: at most %d", MaxDNSServers)
	}
	seen := map[string]bool{}
	for i, n := range skip {
		if !validServerName(n) || seen[strings.ToLower(n)] {
			return fmt.Errorf("dns_check.skip[%d]: the name of a DNS server of the global settings, each once", i)
		}
		seen[strings.ToLower(n)] = true
	}
	return nil
}

// ErrDNSName: a name entered by hand is no DNS name rosdock asks about.
var ErrDNSName = errors.New("a DNS name such as app.example.org, without *")

// ValidDNSName reports whether n is a name the check asks about: a DNS name of at least two
// labels of letters, digits, - and _, an optional final dot, no wildcard.
func ValidDNSName(n string) bool {
	t := strings.TrimSuffix(n, ".")
	return strings.Contains(t, ".") && validHostName(strings.ReplaceAll(t, "_", "x"))
}

// dnsKey is a name as the check compares it: lower case, without the final dot.
func dnsKey(n string) string { return strings.ToLower(strings.TrimSuffix(n, ".")) }

// CheckDNSNames checks the target of a host and its names entered by hand: at most MaxDNSNames,
// each a DNS name once, each target an IP address or a name.
func CheckDNSNames(target string, names []DNSName) error {
	if !ValidDNSTarget(target) {
		return fmt.Errorf("dns_check.target: %w", ErrDNSTarget)
	}
	if len(names) > MaxDNSNames {
		return fmt.Errorf("dns_check.names: at most %d", MaxDNSNames)
	}
	seen := map[string]bool{}
	for i, n := range names {
		if !ValidDNSName(n.Name) || seen[dnsKey(n.Name)] {
			return fmt.Errorf("dns_check.names[%d].name: %w, each once", i, ErrDNSName)
		}
		seen[dnsKey(n.Name)] = true
		if !ValidDNSTarget(n.Target) {
			return fmt.Errorf("dns_check.names[%d].target: %w", i, ErrDNSTarget)
		}
	}
	return nil
}

// HostDNSTarget returns where the names of a host lead when a record names no target; "" for
// none.
func (c *Config) HostDNSTarget(host string) string {
	a, _ := c.files[AgentPath(host)].(*agentFile)
	if a == nil || a.DNSCheck == nil {
		return ""
	}
	return a.DNSCheck.Target
}

// HostDNSNames returns the names a host names by hand.
func (c *Config) HostDNSNames(host string) []DNSName {
	a, _ := c.files[AgentPath(host)].(*agentFile)
	if a == nil || a.DNSCheck == nil {
		return nil
	}
	return a.DNSCheck.Names
}

// SetHostDNSNames returns the file of a host with its target and its names entered by hand;
// the switch and the DNS servers left out stay.
func SetHostDNSNames(data []byte, target string, names []DNSName) ([]byte, error) {
	if err := CheckDNSNames(target, names); err != nil {
		return nil, err
	}
	a, err := parseAgent(data)
	if err != nil {
		return nil, err
	}
	cur := hostDNSCheckYAML{}
	if a.DNSCheck != nil {
		cur = *a.DNSCheck
	}
	if cur.Target == target && slices.Equal(cur.Names, names) {
		return data, nil
	}
	cur.Target, cur.Names = target, slices.Clone(names)
	if len(names) == 0 {
		cur.Names = nil
	}
	return checkedAgent(setKey(data, "dns_check", cur, cur.empty()))
}
