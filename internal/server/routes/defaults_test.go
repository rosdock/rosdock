package routes

import (
	"reflect"
	"testing"

	"github.com/rosdock/rosdock/internal/protocol"
)

// D-189: a new route takes the entry points and the TLS of most routes of the proxy, and for
// each login service the middleware most of its routes name on the router, with its provider.
func TestTraefikDefaults(t *testing.T) {
	outpost := ctr("authentik-proxy", "ghcr.io/goauthentik/proxy:2026.2",
		"traefik.http.middlewares.authentik.forwardauth.address=http://authentik-proxy:9000/outpost.goauthentik.io/auth/traefik",
		"traefik.http.middlewares.secure.chain.middlewares=headers,authentik",
		"traefik.http.middlewares.headers.headers.stsSeconds=31536000",
		"traefik.http.middlewares.redirect-https.redirectscheme.scheme=https")
	app := func(name string, labels ...string) protocol.Container {
		return ctr(name, "traefik/whoami", append([]string{
			"traefik.http.routers." + name + ".rule=Host(`" + name + ".example.org`)",
		}, labels...)...)
	}
	h := build(t, nil, traefikProxy(), outpost,
		app("a", "traefik.http.routers.a.entrypoints=websecure", "traefik.http.routers.a.tls.certresolver=le",
			"traefik.http.routers.a.middlewares=headers,secure"),
		app("b", "traefik.http.routers.b.entrypoints=websecure", "traefik.http.routers.b.tls.certresolver=le",
			"traefik.http.routers.b.middlewares=secure@docker"),
		app("c", "traefik.http.routers.c.entrypoints=websecure", "traefik.http.routers.c.tls.certresolver=le",
			"traefik.http.routers.c.middlewares=authentik"),
		app("d", "traefik.http.routers.d.entrypoints=web", "traefik.http.routers.d.tls=true"),
		// A redirect and a catch-all are no routes to a service: they count for nothing.
		app("e", "traefik.http.routers.e.entrypoints=web", "traefik.http.routers.e.middlewares=redirect-https"),
		ctr("f", "traefik/whoami", "traefik.http.routers.f.rule=PathPrefix(`/`)", "traefik.http.routers.f.entrypoints=web"),
	)
	got := h.Traefik()
	want := []TraefikDefaults{{
		Proxy: "traefik", Routes: 4, Entrypoints: []string{"websecure"}, TLS: true, CertResolver: "le",
		Logins: []Login{{Provider: "authentik", Middleware: "secure@docker", Routes: 3}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("defaults:\n got %+v\nwant %+v", got, want)
	}

	// Without routes nothing is known: every entry point, no TLS, no login.
	got = build(t, nil, traefikProxy()).Traefik()
	want = []TraefikDefaults{{Proxy: "traefik", Entrypoints: []string{}, Logins: []Login{}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("no routes:\n got %+v\nwant %+v", got, want)
	}

	// Without Traefik there are none.
	if got := build(t, nil, ctr("caddy", "caddy:2")).Traefik(); len(got) != 0 {
		t.Fatalf("caddy: %+v", got)
	}
}

// The entry points keep their spelling, as Traefik compares their names exactly: a router with
// websecure for an entry point webSecure is disabled, and no model for a new route (D-190).
func TestTraefikDefaultsSpelling(t *testing.T) {
	app := func(name, ep string) protocol.Container {
		return ctr(name, "traefik/whoami", "traefik.http.routers."+name+".rule=Host(`"+name+".example.org`)", "traefik.http.routers."+name+".entrypoints="+ep)
	}
	got := build(t, nil, spelled(), app("a", "webSecure"), app("b", "websecure"), app("c", "websecure"), app("d", "webSecure")).Traefik()
	if len(got) != 1 || !reflect.DeepEqual(got[0].Entrypoints, []string{"webSecure"}) || got[0].Routes != 2 {
		t.Fatalf("defaults: %+v", got)
	}
}

// Any tls.* label turns TLS on, as Traefik reads the labels; tls=false alone does not.
func TestTraefikTLSLabels(t *testing.T) {
	app := func(name, label string) protocol.Container {
		return ctr(name, "traefik/whoami", "traefik.http.routers."+name+".rule=Host(`"+name+".example.org`)", "traefik.http.routers."+name+"."+label)
	}
	h := build(t, nil, traefikProxy(), app("a", "tls.options=modern@file"), app("b", "tls.domains[0].main=example.org"),
		app("c", "tls=false"), app("d", "tls=true"), app("e", "tls.certresolver=le"))
	want := map[string]bool{"a": true, "b": true, "c": false, "d": true, "e": true}
	for name, tls := range want {
		if r := route(t, h, name); r.traefik == nil || r.traefik.tls != tls {
			t.Errorf("%s: %+v, want TLS %v", name, r.traefik, tls)
		}
	}
}

// TLS comes from the dynamic files too, with tls: {} or a certificate resolver.
func TestTraefikDefaultsFiles(t *testing.T) {
	conf := &traefikConf{middlewares: map[string]*middleware{}, services: map[string]*service{}, tlsOptions: map[string]bool{}}
	data := `http:
  routers:
    one:
      rule: Host(` + "`one.example.org`" + `)
      tls:
        certResolver: le
    two:
      rule: Host(` + "`two.example.org`" + `)
      tls: {}
    three:
      rule: Host(` + "`three.example.org`" + `)
`
	if !parseDynamic([]byte(data), "traefik/dynamic.yml", conf) {
		t.Fatal("the file is not read")
	}
	got := map[string][2]any{}
	for _, r := range conf.routers {
		got[r.name] = [2]any{r.tls, r.certResolver}
	}
	want := map[string][2]any{"one": {true, "le"}, "two": {true, ""}, "three": {false, ""}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
