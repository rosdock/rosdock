// Package httpserver is the HTTP side of rosdock-server: routes with their auth class
// (architecture 7), common response headers and the limits of every connection
// (threat model M-AUTH-10, M-AVAIL-01).
package httpserver

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"time"
)

// Limits of every connection (M-AVAIL-01). ReadTimeout covers the whole request including
// a body nobody reads, so that a client cannot keep a connection open by trickling one.
// Body size limits come with the routes that read a body. There is deliberately no
// WriteTimeout for the whole server: server-sent events (A2), the agent long poll and
// WebSockets (B6) keep their responses open, so write deadlines are set per route with
// http.ResponseController when those routes come.
const (
	ReadHeaderTimeout = 10 * time.Second
	ReadTimeout       = 30 * time.Second
	IdleTimeout       = 120 * time.Second
	MaxHeaderBytes    = 16 << 10
)

// Class is the auth class of a route (architecture 7). A1 has only public routes; the
// other classes come with the stages that add their routes.
type Class uint8

// The auth classes.
const (
	Public Class = iota + 1 // no login; contains no data
)

// Route is one endpoint.
type Route struct {
	Method  string
	Path    string
	Class   Class
	Handler http.HandlerFunc
}

// Routes returns every route of the server.
func Routes() []Route {
	return []Route{
		{Method: http.MethodGet, Path: "/healthz", Class: Public, Handler: healthz},
	}
}

// NewHandler builds the handler for routes. A route without a known class stops the start
// (default deny). Everything else answers 404.
func NewHandler(routes []Route) (http.Handler, error) {
	mux := http.NewServeMux()
	seen := map[string]bool{}
	for _, r := range routes {
		if r.Class != Public {
			return nil, fmt.Errorf("httpserver: route %s %s has no known auth class", r.Method, r.Path)
		}
		if r.Handler == nil || r.Method == "" || r.Path == "" {
			return nil, fmt.Errorf("httpserver: incomplete route %s %s", r.Method, r.Path)
		}
		key := r.Method + " " + r.Path
		if seen[key] {
			return nil, fmt.Errorf("httpserver: route %s registered twice", key)
		}
		seen[key] = true
		mux.HandleFunc(key, r.Handler)
	}
	mux.HandleFunc("/", notFound)
	return headers(mux), nil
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

// headers sets the headers every response carries. The UI gets its own policy in A2.
func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// healthz answers "ok" and nothing else (M-AUTH-10).
func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", "2")
	_, _ = io.WriteString(w, "ok")
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, "not found\n")
}
