// Package netx is the only place where rosdock creates HTTP clients (threat model
// M-NET-03, prompt 5.12: no connections other than to registries, the Git remote,
// Prometheus, the server, and Docker over its local socket).
//
// Every client checks the destination of every request, redirects included, against its
// Policy before anything is sent. A test makes sure that no other package builds its own
// client, transport or dialer.
package netx

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// ErrDestination is wrapped by errors for requests to destinations outside the policy.
var ErrDestination = errors.New("destination not allowed")

// Policy says where a client may connect.
type Policy struct {
	Name    string   // used in errors, for example "healthcheck"
	Schemes []string // allowed schemes, for example "https"
	// Hosts are the allowed hosts, lowercase: "host" (any port) or "host:port". An entry
	// may start with "*" followed by "." or "-": the star stands for exactly one part of a
	// name without a dot ("*.quay.io" allows cdn01.quay.io, not a.b.quay.io nor quay.io).
	Hosts        []string
	Proxy        bool          // use HTTPS_PROXY and NO_PROXY from the environment
	Timeout      time.Duration // for the whole request, required
	MaxRedirects int           // 0 means: do not follow redirects
	// Redirect, if set, is asked for every redirect after the check of the policy; via[0]
	// is the first request. Registries use it to allow each registry only its own CDN.
	Redirect func(req *http.Request, via []*http.Request) error
	// ExtraRootsPEM are certificates accepted in addition to the system's (a private CA,
	// O-2), as PEM.
	ExtraRootsPEM []byte
	// InsecureTLS switches off the certificate check (D-30). Only for the agent's connection
	// to the server, where every message is signed and encrypted with the pinned key anyway.
	InsecureTLS bool
	// PublicOnly refuses every destination that resolves to an address other than a public
	// unicast one (prompt 5.9: no private, loopback or link-local address after DNS
	// resolution). The client resolves the name itself and connects to exactly the address
	// it checked, so a second DNS answer cannot point elsewhere. Through a proxy (Proxy),
	// the proxy resolves again; the name is checked before, which leaves a short window
	// (docs/security/reviews/A4.4.md).
	PublicOnly bool
}

// NewClient returns a client that only reaches the destinations of p.
func NewClient(p Policy) (*http.Client, error) {
	if p.Name == "" || len(p.Schemes) == 0 || len(p.Hosts) == 0 || p.Timeout <= 0 || p.MaxRedirects < 0 {
		return nil, errors.New("netx: incomplete policy")
	}
	for _, h := range p.Hosts {
		if h == "" || h != strings.ToLower(h) {
			return nil, fmt.Errorf("netx: host %q must be lowercase and not empty", h)
		}
		if strings.Contains(h, "*") && !validWildcard(h) {
			return nil, fmt.Errorf("netx: host %q: a star only as the first character, followed by . or - and a name", h)
		}
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	tlsConfig, err := tlsWith(p.ExtraRootsPEM)
	if err != nil {
		return nil, err
	}
	if p.InsecureTLS {
		tlsConfig.InsecureSkipVerify = true // #nosec G402 -- D-30: only when the operator switches it on; messages are signed and encrypted with the pinned key
	}
	dial := dialer.DialContext
	if p.PublicOnly {
		dial = publicDialer(p, dialer)
	}
	tr := &http.Transport{
		DialContext:           dial,
		TLSClientConfig:       tlsConfig,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: p.Timeout,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          16,
		ForceAttemptHTTP2:     true,
	}
	if p.Proxy {
		tr.Proxy = http.ProxyFromEnvironment
	}
	g := &guard{policy: p, next: tr}
	return &http.Client{
		Transport: g,
		Timeout:   p.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > p.MaxRedirects {
				return fmt.Errorf("%s: %w: too many redirects", p.Name, ErrDestination)
			}
			if err := g.check(req); err != nil {
				return err
			}
			if p.Redirect != nil {
				return p.Redirect(req, via)
			}
			return nil
		},
	}, nil
}

// tlsWith returns the settings of TLS 1.2 and later, with extraRootsPEM accepted in addition to
// the certificates of the system.
func tlsWith(extraRootsPEM []byte) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if len(extraRootsPEM) > 0 {
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(extraRootsPEM) {
			return nil, errors.New("netx: no certificate in the extra roots")
		}
		cfg.RootCAs = roots
	}
	return cfg, nil
}

// DialDNS opens a connection to a DNS server of the DNS check (D-162), by "udp" or "tcp" to
// addr (host:port). Only the addresses of its settings come here, and the button that tests
// one of them.
func DialDNS(ctx context.Context, network, addr string) (net.Conn, error) {
	if network != "udp" && network != "tcp" {
		return nil, fmt.Errorf("dns: %w: network %s", ErrDestination, network)
	}
	d := &net.Dialer{Timeout: 10 * time.Second}
	return d.DialContext(ctx, network, addr)
}

// DialDNSOverTLS opens a connection of DNS over TLS (RFC 7858) to addr (host:port) for the DNS
// check (D-162). The certificate must name serverName and is always checked, against the
// certificates of the system and extraRootsPEM.
func DialDNSOverTLS(ctx context.Context, addr, serverName string, extraRootsPEM []byte) (net.Conn, error) {
	cfg, err := tlsWith(extraRootsPEM)
	if err != nil {
		return nil, err
	}
	cfg.ServerName = serverName
	d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second}, Config: cfg}
	return d.DialContext(ctx, "tcp", addr)
}

// NewUnixClient returns a client that reaches only the Unix socket at socketPath, whatever
// the URL of a request says. It is used for the Docker API: allow is called for every
// request before it is sent, and a request it refuses never reaches the socket. The client
// follows no redirects and has no overall timeout, because event and log streams stay
// open; callers bound each request with a context.
func NewUnixClient(socketPath string, allow func(*http.Request) error) (*http.Client, error) {
	if allow == nil {
		return nil, errors.New("netx: no check for the Unix socket")
	}
	if !strings.HasPrefix(socketPath, "/") {
		return nil, errors.New("netx: socket path must be absolute")
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
		Proxy:             nil,
		DisableKeepAlives: false,
		IdleConnTimeout:   90 * time.Second,
		MaxIdleConns:      8,
	}
	g := &guard{policy: Policy{Name: "docker", Schemes: []string{"http"}}, next: tr, anyHost: true, allow: allow}
	return &http.Client{
		Transport: g,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("docker: %w: redirect", ErrDestination)
		},
	}, nil
}

// guard checks each request before the transport sends it.
type guard struct {
	policy  Policy
	next    http.RoundTripper
	anyHost bool                      // the transport ignores the host (Unix socket)
	allow   func(*http.Request) error // further check, may be nil
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := g.check(req); err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	return g.next.RoundTrip(req)
}

func (g *guard) check(req *http.Request) error {
	u := req.URL
	if u == nil || !slices.Contains(g.policy.Schemes, u.Scheme) {
		return fmt.Errorf("%s: %w: scheme", g.policy.Name, ErrDestination)
	}
	if u.User != nil {
		return fmt.Errorf("%s: %w: credentials in the URL", g.policy.Name, ErrDestination)
	}
	if g.allow != nil {
		if err := g.allow(req); err != nil {
			return err
		}
	}
	if g.anyHost {
		return nil
	}
	host := strings.ToLower(u.Host)
	if !g.policy.allows(host, strings.ToLower(u.Hostname())) {
		return fmt.Errorf("%s: %w: host %s", g.policy.Name, ErrDestination, host)
	}
	if g.policy.PublicOnly && g.policy.Proxy {
		// The proxy resolves the name; check what it will most likely find.
		if _, err := publicAddrs(req.Context(), g.policy.Name, u.Hostname()); err != nil {
			return err
		}
	}
	return nil
}

func (p Policy) allows(hostPort, host string) bool {
	for _, h := range p.Hosts {
		if h == hostPort || h == host || strings.HasPrefix(h, "*") && (MatchHost(h, hostPort) || MatchHost(h, host)) {
			return true
		}
	}
	return false
}

func validWildcard(h string) bool {
	rest := h[1:]
	return len(rest) > 2 && (rest[0] == '.' || rest[0] == '-') && !strings.Contains(rest, "*") && strings.Contains(rest[1:], ".")
}

// MatchHost reports whether host matches a pattern of Policy.Hosts: equal, or for a pattern
// "*<rest>", host ends in <rest> and the part before it is one non-empty label of letters,
// digits and dashes. Both are expected in lowercase.
func MatchHost(pattern, host string) bool {
	if !strings.HasPrefix(pattern, "*") {
		return pattern == host
	}
	label, ok := strings.CutSuffix(host, pattern[1:])
	if !ok || label == "" {
		return false
	}
	for _, c := range label {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// publicDialer resolves the name of a destination of the policy, refuses it if any of its
// addresses is not public, and connects to the checked addresses. Any other name is the
// proxy (the guard lets only hosts of the policy through), which comes from the
// environment and may be internal.
func publicDialer(p Policy, d *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if !p.allows(strings.ToLower(addr), strings.ToLower(host)) {
			return d.DialContext(ctx, network, addr) // the proxy
		}
		addrs, err := publicAddrs(ctx, p.Name, host)
		if err != nil {
			return nil, err
		}
		var last error
		for _, a := range addrs {
			c, err := d.DialContext(ctx, network, net.JoinHostPort(a.String(), port))
			if err == nil {
				return c, nil
			}
			last = err
		}
		return nil, last
	}
}

// publicAddrs resolves host and returns its addresses, or an error wrapping ErrDestination
// if one of them is not public. One bad address refuses the whole name, so that the order
// of the answer does not matter.
func publicAddrs(ctx context.Context, name, host string) ([]netip.Addr, error) {
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else {
		addrs, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%s: no address for %s", name, host)
	}
	for _, a := range addrs {
		if !IsPublic(a) {
			return nil, fmt.Errorf("%s: %w: %s resolves to %s, which is not public", name, ErrDestination, host, a)
		}
	}
	return addrs, nil
}

// notPublic are ranges that IsGlobalUnicast and IsPrivate do not cover, from the IANA
// special-purpose registries (RFC 6890 and later).
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // this network
	netip.MustParsePrefix("100.64.0.0/10"),   // shared address space (CGNAT)
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // documentation
	netip.MustParsePrefix("192.88.99.0/24"),  // 6to4 relay anycast (deprecated)
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // documentation
	netip.MustParsePrefix("203.0.113.0/24"),  // documentation
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved, broadcast
	netip.MustParsePrefix("::/96"),           // IPv4-compatible (deprecated)
	netip.MustParsePrefix("64:ff9b:1::/48"),  // NAT64 for local use (RFC 8215)
	netip.MustParsePrefix("100::/64"),        // discard
	netip.MustParsePrefix("2001::/23"),       // IETF protocol assignments (Teredo, ORCHID …)
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	netip.MustParsePrefix("2002::/16"),       // 6to4, carries any IPv4 address
	netip.MustParsePrefix("3fff::/20"),       // documentation
	netip.MustParsePrefix("5f00::/16"),       // segment routing
	netip.MustParsePrefix("fec0::/10"),       // site-local (deprecated)
}

// nat64 is the well-known prefix of NAT64 (RFC 6052): the IPv4 address in the last 32 bits
// is checked.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// IsPublic reports whether a is a public unicast address: not loopback, private, link-local,
// multicast, unspecified, nor one of the special-purpose ranges. IPv4-mapped addresses are
// checked as IPv4, NAT64 addresses by the IPv4 address they carry.
func IsPublic(a netip.Addr) bool {
	a = a.Unmap()
	if a.Zone() != "" || !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	if nat64.Contains(a) {
		b := a.As16()
		return IsPublic(netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}))
	}
	for _, p := range notPublic {
		if p.Contains(a) {
			return false
		}
	}
	return true
}
