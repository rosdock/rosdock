package routes

import (
	"strings"
)

// Recognition by image (6.15): which container is a reverse proxy, which one a login service,
// and which applications have a login of their own (D-121). The lists are fixed in the code
// and documented in docs/routes.md and docs/findings.md; a proxy that the list misses is set in
// _rosdock.yml (proxies.<container>.kind), a login service of one's own in auth_providers.

// Repository returns the repository of an image reference, without registry for Docker Hub,
// without "library/", tag and digest, in lower case: "traefik:v3.6" and
// "docker.io/library/traefik@sha256:…" give "traefik", "ghcr.io/goauthentik/server:2026.2"
// gives "ghcr.io/goauthentik/server".
func Repository(ref string) string {
	r := strings.ToLower(strings.TrimSpace(ref))
	if i := strings.Index(r, "@"); i >= 0 {
		r = r[:i]
	}
	// A colon after the last slash starts the tag; one before it belongs to a registry port.
	if i := strings.LastIndex(r, ":"); i > strings.LastIndex(r, "/") {
		r = r[:i]
	}
	for _, p := range []string{"docker.io/", "index.docker.io/", "registry-1.docker.io/"} {
		r = strings.TrimPrefix(r, p)
	}
	return strings.TrimPrefix(r, "library/")
}

// imageIs reports whether the repository of ref is one of repos. An entry ending in "/"
// matches every repository below it ("ghcr.io/goauthentik/").
func imageIs(ref string, repos ...string) bool {
	r := Repository(ref)
	for _, want := range repos {
		if strings.HasSuffix(want, "/") && strings.HasPrefix(r, want) || r == want {
			return true
		}
	}
	return false
}

// Kinds of proxies, as in rosdockyml.ProxyKinds.
const (
	KindTraefik     = "traefik"
	KindCaddy       = "caddy"
	KindNginxProxy  = "nginx-proxy"
	KindSWAG        = "swag"
	KindCloudflared = "cloudflared"
	KindNPM         = "npm"
	KindNone        = "none"
)

var proxyImages = []struct {
	kind  string
	repos []string
}{
	{KindTraefik, []string{"traefik", "traefik/traefik"}},
	{KindCaddy, []string{"caddy", "lucaslorentz/caddy-docker-proxy", "ghcr.io/lucaslorentz/caddy-docker-proxy", "homeall/caddy-reverse-proxy-cloudflare"}},
	{KindNginxProxy, []string{"nginxproxy/nginx-proxy", "jwilder/nginx-proxy", "nginx-proxy/nginx-proxy"}},
	{KindSWAG, []string{"linuxserver/swag", "lscr.io/linuxserver/swag", "ghcr.io/linuxserver/swag"}},
	{KindCloudflared, []string{"cloudflare/cloudflared"}},
	{KindNPM, []string{"jc21/nginx-proxy-manager"}},
}

// ProxyKindOf returns the kind of proxy an image is, or "".
func ProxyKindOf(image string) string {
	for _, p := range proxyImages {
		if imageIs(image, p.repos...) {
			return p.kind
		}
	}
	return ""
}

// Login services that rosdock recognises (6.15): by image, and by the path of the
// forward-auth address that a proxy sends its requests to.
const (
	ProviderAuthentik          = "authentik"
	ProviderAuthelia           = "authelia"
	ProviderOAuth2Proxy        = "oauth2-proxy"
	ProviderTinyauth           = "tinyauth"
	ProviderTraefikForwardAuth = "traefik-forward-auth"
	ProviderVouch              = "vouch"
)

var loginServices = []struct {
	name  string
	repos []string
	paths []string // in the forward-auth address
}{
	{ProviderAuthentik, []string{"ghcr.io/goauthentik/", "beryju/authentik-proxy", "goauthentik/"}, []string{"/outpost.goauthentik.io/"}},
	{ProviderAuthelia, []string{"authelia/authelia", "ghcr.io/authelia/authelia"}, []string{"/api/authz/", "/api/verify"}},
	{ProviderOAuth2Proxy, []string{"quay.io/oauth2-proxy/oauth2-proxy", "bitnami/oauth2-proxy"}, []string{"/oauth2/auth"}},
	{ProviderTinyauth, []string{"ghcr.io/steveiliop56/tinyauth"}, []string{"/api/auth/"}},
	{ProviderTraefikForwardAuth, []string{"thomseddon/traefik-forward-auth", "ghcr.io/italypaleale/traefik-forward-auth"}, nil},
	{ProviderVouch, []string{"voucher/vouch-proxy", "quay.io/vouch/vouch-proxy"}, []string{"/validate"}},
}

// LoginServiceOf returns the login service an image is, or "".
func LoginServiceOf(image string) string {
	for _, s := range loginServices {
		if imageIs(image, s.repos...) {
			return s.name
		}
	}
	return ""
}

// loginServiceByPath returns the login service whose forward-auth path the address contains.
// The path alone decides only together with a container of that service or for the services
// whose path is unmistakable (Authentik's outpost path); see forwardAuth.
func loginServiceByPath(address string) string {
	a := strings.ToLower(address)
	for _, s := range loginServices {
		for _, p := range s.paths {
			if strings.Contains(a, p) {
				return s.name
			}
		}
	}
	return ""
}

// appLoginImages are applications with a login of their own (D-121). An open route to one of
// them suggests the label rosdock.auth: app; rosdock never sets it itself (6.15).
var appLoginImages = []string{
	"vaultwarden/server", "ghcr.io/dani-garcia/vaultwarden",
	"nextcloud", "lscr.io/linuxserver/nextcloud", "linuxserver/nextcloud", "nextcloud/all-in-one",
	"gitea/gitea", "codeberg.org/forgejo/forgejo", "gitlab/gitlab-ce", "gitlab/gitlab-ee",
	"matrixdotorg/synapse", "ghcr.io/element-hq/synapse",
	"ghcr.io/goauthentik/server", "authelia/authelia", "ghcr.io/authelia/authelia",
	"quay.io/keycloak/keycloak", "ghcr.io/pocket-id/pocket-id", "ghcr.io/zitadel/zitadel", "kanidm/server",
	"ghcr.io/immich-app/immich-server", "ghcr.io/paperless-ngx/paperless-ngx",
	"homeassistant/home-assistant", "ghcr.io/home-assistant/home-assistant",
	"jellyfin/jellyfin", "lscr.io/linuxserver/jellyfin", "plexinc/pms-docker", "lscr.io/linuxserver/plex",
	"grafana/grafana", "grafana/grafana-oss", "portainer/portainer-ce", "portainer/portainer-ee",
	"jc21/nginx-proxy-manager", "louislam/uptime-kuma", "pihole/pihole", "adguard/adguardhome",
	"ghcr.io/linkwarden/linkwarden", "ghcr.io/mealie-recipes/mealie", "freshrss/freshrss",
	"lscr.io/linuxserver/sonarr", "lscr.io/linuxserver/radarr", "lscr.io/linuxserver/prowlarr",
	"fireflyiii/core", "ghcr.io/hoarder-app/hoarder", "ghcr.io/karakeep-app/karakeep",
	"ghcr.io/open-webui/open-webui", "n8nio/n8n", "docker.n8n.io/n8nio/n8n",
}

// HasAppLogin reports whether an image is a known application with a login of its own.
func HasAppLogin(image string) bool {
	return imageIs(image, appLoginImages...)
}
