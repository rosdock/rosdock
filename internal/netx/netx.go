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
	"slices"
	"strings"
	"time"
)

// ErrDestination is wrapped by errors for requests to destinations outside the policy.
var ErrDestination = errors.New("destination not allowed")

// Policy says where a client may connect.
type Policy struct {
	Name         string        // used in errors, for example "healthcheck"
	Schemes      []string      // allowed schemes, for example "https"
	Hosts        []string      // allowed hosts, exact and lowercase: "host" (any port) or "host:port"
	Proxy        bool          // use HTTPS_PROXY and NO_PROXY from the environment
	Timeout      time.Duration // for the whole request, required
	MaxRedirects int           // 0 means: do not follow redirects
	// ExtraRootsPEM are certificates accepted in addition to the system's (a private CA,
	// O-2), as PEM.
	ExtraRootsPEM []byte
	// InsecureTLS switches off the certificate check (D-30). Only for the agent's connection
	// to the server, where every message is signed and encrypted with the pinned key anyway.
	InsecureTLS bool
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
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if len(p.ExtraRootsPEM) > 0 {
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(p.ExtraRootsPEM) {
			return nil, errors.New("netx: no certificate in the extra roots")
		}
		tlsConfig.RootCAs = roots
	}
	if p.InsecureTLS {
		tlsConfig.InsecureSkipVerify = true // #nosec G402 -- D-30: only when the operator switches it on; messages are signed and encrypted with the pinned key
	}
	tr := &http.Transport{
		DialContext:           dialer.DialContext,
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
			return g.check(req)
		},
	}, nil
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
	if slices.Contains(g.policy.Hosts, host) || slices.Contains(g.policy.Hosts, strings.ToLower(u.Hostname())) {
		return nil
	}
	return fmt.Errorf("%s: %w: host %s", g.policy.Name, ErrDestination, host)
}
