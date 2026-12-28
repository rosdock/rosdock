package routes

import (
	"cmp"
	"slices"
	"strings"
)

// What a new route through a Traefik proxy takes from the routes the proxy has (B2.4, D-189):
// the entry points and the TLS of most of its routes, and for each login service the
// middleware that most of the routes behind it name. Only routes of the proxy's own labels and
// files to a service count, not redirects and catch-alls.

// traefikUse is what a Traefik router gives a new route.
type traefikUse struct {
	entrypoints  []string // as listed on the router; none: every entry point
	tls          bool
	certResolver string
	login        string // the login service that the middleware brings
	middleware   string // the middleware named on the router, with its provider
}

// TraefikDefaults are what a new route through one Traefik proxy takes over.
type TraefikDefaults struct {
	Proxy string `json:"proxy"`
	// Routes counts the routes of the proxy the defaults come from.
	Routes int `json:"routes"`
	// Entrypoints, TLS and CertResolver are those of most of its routes; no entry points: every
	// entry point, as in Traefik.
	Entrypoints  []string `json:"entrypoints"`
	TLS          bool     `json:"tls"`
	CertResolver string   `json:"cert_resolver,omitempty"`
	// Logins are the login services in front of its routes, the one of most routes first.
	Logins []Login `json:"logins"`
}

// Login is a login service and the middleware through which most of its routes use it.
type Login struct {
	Provider   string `json:"provider"`
	Middleware string `json:"middleware"`
	Routes     int    `json:"routes"`
}

// Traefik returns the defaults of every Traefik proxy of the host, the one with the most
// routes first.
func (x *Host) Traefik() []TraefikDefaults {
	var out []TraefikDefaults
	for _, p := range x.Proxies {
		if p.Kind == KindTraefik {
			out = append(out, x.traefikDefaults(p.Container))
		}
	}
	slices.SortStableFunc(out, func(a, b TraefikDefaults) int { return cmp.Compare(b.Routes, a.Routes) })
	return out
}

func (x *Host) traefikDefaults(proxy string) TraefikDefaults {
	d := TraefikDefaults{Proxy: proxy, Entrypoints: []string{}, Logins: []Login{}}
	type tlsKey struct {
		entrypoints  string
		tls          bool
		certResolver string
	}
	seen := map[tlsKey]int{}
	var order []tlsKey
	logins := map[string]map[string]int{} // login → middleware → routes
	var loginOrder []string
	for _, r := range x.Routes {
		if r.Proxy != proxy || r.ProxyKind != KindTraefik || r.Proto != "http" || r.Kind != KindService || r.traefik == nil {
			continue
		}
		// A route that names an entry point the proxy does not have is no model: Traefik turns
		// its router off or leaves the name out (D-190).
		if len(r.MissingEntrypoints) > 0 {
			continue
		}
		d.Routes++
		u := r.traefik
		// As written: Traefik compares the names of entry points exactly (webSecure is not websecure).
		k := tlsKey{strings.Join(u.entrypoints, ","), u.tls, u.certResolver}
		if seen[k] == 0 {
			order = append(order, k)
		}
		seen[k]++
		if u.login != "" {
			if logins[u.login] == nil {
				logins[u.login] = map[string]int{}
				loginOrder = append(loginOrder, u.login)
			}
			logins[u.login][u.middleware]++
		}
	}
	// The most frequent wins; between equals the first in the order of the routes.
	best, n := tlsKey{}, 0
	for _, k := range order {
		if seen[k] > n {
			best, n = k, seen[k]
		}
	}
	if best.entrypoints != "" {
		d.Entrypoints = strings.Split(best.entrypoints, ",")
	}
	d.TLS, d.CertResolver = best.tls, best.certResolver
	for _, l := range loginOrder {
		mw, count, total := "", 0, 0
		for m, c := range logins[l] {
			total += c
			if c > count || c == count && m < mw {
				mw, count = m, c
			}
		}
		d.Logins = append(d.Logins, Login{Provider: l, Middleware: mw, Routes: total})
	}
	slices.SortStableFunc(d.Logins, func(a, b Login) int { return cmp.Compare(b.Routes, a.Routes) })
	return d
}
