// Package httpserver is the HTTP side of rosdock-server: routes with their auth class
// (architecture 7), the check of the Host header (D-29), common response headers, JSON
// errors and the limits of every connection (threat model M-AUTH-09, M-AUTH-10, M-AUTH-12,
// M-AVAIL-01, M-UI-01, M-UI-03).
package httpserver

import (
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"
)

// Limits of every connection (M-AVAIL-01). ReadTimeout covers the whole request including
// a body nobody reads, so that a client cannot keep a connection open by trickling one.
// Body size limits come with the routes that read a body (ReadJSON). There is deliberately
// no WriteTimeout for the whole server: server-sent events, the agent long poll (A3) and
// WebSockets (B6) keep their responses open; those routes clear the deadlines they need to
// with http.ResponseController.
const (
	ReadHeaderTimeout = 10 * time.Second
	ReadTimeout       = 30 * time.Second
	IdleTimeout       = 120 * time.Second
	MaxHeaderBytes    = 16 << 10
)

// Class is the auth class of a route (architecture 7).
type Class uint8

// The auth classes. Token and agent routes come with stage A3.
const (
	Public    Class = iota + 1 // no login; contains no data
	Session                    // login; state-changing requests also need the CSRF token and the Origin
	Confirm                    // like Session, plus a valid reconfirmation; only under /api/confirm/
	Reconfirm                  // like Session; the one route that grants the reconfirmation
)

func (c Class) String() string {
	switch c {
	case Public:
		return "public"
	case Session:
		return "session"
	case Confirm:
		return "confirm"
	case Reconfirm:
		return "reconfirm"
	}
	return fmt.Sprintf("unknown(%d)", uint8(c))
}

// ConfirmPrefix is the path of every route that needs a reconfirmation (prompt 5.2).
const ConfirmPrefix = "/api/confirm/"

// ReconfirmRoute is the only route of class Reconfirm.
const ReconfirmRoute = "POST /api/confirm/session"

// publicRoutes are the only routes that may be Public (architecture 7.1). The UI shell is
// not a route of this list; it comes through Options.UI.
var publicRoutes = map[string]bool{
	"GET /healthz":         true,
	"POST /api/auth/login": true,
}

// Route is one endpoint.
type Route struct {
	Method  string
	Path    string
	Class   Class
	Handler http.HandlerFunc
}

// Key returns "METHOD /path", the pattern of the route.
func (r Route) Key() string {
	return r.Method + " " + r.Path
}

// Guard checks requests of the classes that need a login.
type Guard interface {
	// Wrap returns a handler that checks a request for class c and calls h only if it passes.
	Wrap(c Class, h http.Handler) http.Handler
}

// Options of the handler.
type Options struct {
	// UIURL is ROSDOCK_HTTP_UI_URL. Every request except /healthz and the agent paths must
	// carry its host in the Host header, otherwise 421 (D-29). X-Forwarded-Host is never read.
	UIURL string
	// Guard checks every route of a class other than Public.
	Guard Guard
	// Gate runs before routing, for every request. Mode proxy refuses other addresses there.
	Gate func(http.Handler) http.Handler
	// UI answers every GET and HEAD outside /api/, /agent/ and /healthz (D-42).
	UI http.Handler
}

// HostExempt reports whether path is answered under any host name: the health check of the
// container and the agent endpoints, which are protected by their keys (D-29). path is the
// escaped path (URL.EscapedPath): the mux matches escaped segments, so in the decoded path
// "/agent%2Fv1%2Fx" would look like an agent path that the mux does not route there. A path
// that is literally exempt in escaped form is so decoded as well.
func HostExempt(path string) bool {
	return path == "/healthz" || strings.HasPrefix(path, "/agent/v1/")
}

// NewHandler builds the handler for routes. An invalid route table stops the start
// (default deny, M-AUTH-09): a route without a known class, a Public route outside the
// list of architecture 7.1, a route under /api/confirm/ that is not of class Confirm, or
// the other way round. Unknown paths under /api/ and /agent/ answer 404.
func NewHandler(routes []Route, o Options) (http.Handler, error) {
	mux := http.NewServeMux()
	seen := map[string]bool{}
	for _, r := range routes {
		if r.Handler == nil || r.Method == "" || !strings.HasPrefix(r.Path, "/") {
			return nil, fmt.Errorf("httpserver: incomplete route %s", r.Key())
		}
		key := r.Key()
		if seen[key] {
			return nil, fmt.Errorf("httpserver: route %s registered twice", key)
		}
		seen[key] = true
		confirmPath := strings.HasPrefix(r.Path, ConfirmPrefix)
		var h http.Handler = r.Handler
		switch r.Class {
		case Public:
			if !publicRoutes[key] {
				return nil, fmt.Errorf("httpserver: route %s must not be public", key)
			}
		case Session, Confirm, Reconfirm:
			if o.Guard == nil {
				return nil, fmt.Errorf("httpserver: route %s needs a guard", key)
			}
			if confirmPath != (r.Class == Confirm || r.Class == Reconfirm) {
				return nil, fmt.Errorf("httpserver: route %s: every route under %s, and only those, needs a reconfirmation", key, ConfirmPrefix)
			}
			if (r.Class == Reconfirm) != (key == ReconfirmRoute) {
				return nil, fmt.Errorf("httpserver: route %s: only %s grants a reconfirmation", key, ReconfirmRoute)
			}
			h = o.Guard.Wrap(r.Class, r.Handler)
		default:
			return nil, fmt.Errorf("httpserver: route %s has no known auth class", key)
		}
		mux.Handle(key, h)
	}
	// Without the exact paths the mux would redirect /api to /api/.
	for _, p := range []string{"/api", "/api/", "/agent", "/agent/"} {
		mux.HandleFunc(p, notFound)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if o.UI == nil {
			notFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			WriteError(w, http.StatusMethodNotAllowed, "http.method_not_allowed", nil)
			return
		}
		o.UI.ServeHTTP(w, r)
	})
	var h http.Handler = mux
	if o.Gate != nil {
		h = o.Gate(h)
	}
	if o.UIURL != "" {
		h = hostCheck(o.UIURL, h)
	}
	return headers(h), nil
}

// New returns the server with the limits of every connection.
func New(addr string, h http.Handler, errorLog *log.Logger) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: ReadHeaderTimeout,
		ReadTimeout:       ReadTimeout,
		IdleTimeout:       IdleTimeout,
		MaxHeaderBytes:    MaxHeaderBytes,
		ErrorLog:          errorLog,
	}
}

// APIPolicy is the Content-Security-Policy of every response that is not the UI: nothing
// may load, nothing may frame it.
const APIPolicy = "default-src 'none'; frame-ancestors 'none'"

// PermissionsPolicy switches off every browser feature rosdock does not use (prompt 5.10).
const PermissionsPolicy = "accelerometer=(), autoplay=(), camera=(), display-capture=(), encrypted-media=(), " +
	"geolocation=(), gyroscope=(), hid=(), idle-detection=(), magnetometer=(), microphone=(), midi=(), payment=(), " +
	"picture-in-picture=(), publickey-credentials-get=(), screen-wake-lock=(), serial=(), usb=(), xr-spatial-tracking=()"

// headers sets the headers every response carries (prompt 5.10, M-UI-01). The UI handler
// replaces the Content-Security-Policy and the caching of its files. There is no HSTS:
// rosdock never does TLS itself, the reverse proxy in front of it does (D-30).
func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", APIPolicy)
		h.Set("Cache-Control", "no-store")
		if r.URL.Path != "/healthz" {
			h.Set("X-Frame-Options", "DENY")
			h.Set("Permissions-Policy", PermissionsPolicy)
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
		}
		next.ServeHTTP(w, r)
	})
}

// hostCheck answers 421 to every request whose Host is not the host of the UI address,
// except /healthz and the agent paths (D-29, M-AUTH-12). Together with the Origin check of
// the guard this stops DNS rebinding.
func hostCheck(uiURL string, next http.Handler) http.Handler {
	scheme, want := hostOf(uiURL)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !HostExempt(r.URL.EscapedPath()) && normalizeHost(r.Host, scheme) != want {
			WriteError(w, http.StatusMisdirectedRequest, "http.host.misdirected", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func hostOf(rawURL string) (scheme, host string) {
	scheme, rest, ok := strings.Cut(rawURL, "://")
	if !ok {
		return "", ""
	}
	host, _, _ = strings.Cut(rest, "/")
	return scheme, normalizeHost(host, scheme)
}

// normalizeHost lowercases a host and drops the default port of scheme.
func normalizeHost(h, scheme string) string {
	h = strings.ToLower(h)
	host, port, err := net.SplitHostPort(h)
	if err != nil {
		return h
	}
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}
		return host
	}
	return h
}

// Origin returns the origin of the UI address, as browsers send it in the Origin header.
func Origin(uiURL string) string {
	scheme, host := hostOf(uiURL)
	return scheme + "://" + host
}

// Healthz answers "ok" and nothing else (M-AUTH-10).
func Healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", "2")
	_, _ = io.WriteString(w, "ok")
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	WriteError(w, http.StatusNotFound, "http.not_found", nil)
}
