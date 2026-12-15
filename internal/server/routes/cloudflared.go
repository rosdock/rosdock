package routes

import (
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/yamlx"
)

// The cloudflared adapter (6.15): the ingress rules of config.yml from the repository. A tunnel
// is reachable from the internet without a published port. Whether Cloudflare Access protects a
// route is not visible without Cloudflare's API: a route without originRequest.access stays
// "not evaluated". A tunnel managed in the Cloudflare dashboard (--token) is public with
// unknown targets.

func (h *host) cloudflared(p *proxyState) {
	p.Exposure = rosdockyml.ExposureInternet
	p.Listeners = []Listener{{Name: "tunnel", Exposure: rosdockyml.ExposureInternet}}
	args := append(append([]string{}, p.c.Entrypoint...), p.c.Cmd...)
	where, explicit, token := "", false, false
	for i, a := range args {
		switch {
		case a == "--config" && i+1 < len(args):
			where, explicit = args[i+1], true
		case strings.HasPrefix(a, "--config="):
			where, explicit = strings.TrimPrefix(a, "--config="), true
		case a == "--token" || strings.HasPrefix(a, "--token="):
			token = true
		}
	}
	if _, ok := env(p.c)["TUNNEL_TOKEN"]; ok {
		token = true
	}
	candidates := []string{where}
	if !explicit {
		candidates = []string{"/etc/cloudflared/config.yml", "/etc/cloudflared/config.yaml", "/home/nonroot/.cloudflared/config.yml", "/root/.cloudflared/config.yml"}
	}
	for _, f := range candidates {
		files, st := h.readFiles(p.c, f)
		if st.Note == NoteMissing && st.Path == "" && !explicit {
			continue
		}
		p.Files = append(p.Files, st)
		if !st.Read {
			break
		}
		if !h.ingress(p, files[st.Path], st.Path) {
			p.Files[len(p.Files)-1].Read, p.Files[len(p.Files)-1].Note = false, NoteInvalid
			break
		}
		return
	}
	if token {
		p.NotEvaluated = "proxy.tunnel_remote" // public, targets unknown
	} else {
		p.NotEvaluated = "proxy.no_config"
	}
}

// ingress adds the routes of the ingress rules; false if the file cannot be read.
func (h *host) ingress(p *proxyState, data []byte, file string) bool {
	doc, err := yamlx.Parse(data, fileLimits)
	if err != nil {
		return false
	}
	rules := get(doc, "ingress")
	if rules == nil || rules.Kind != yaml.SequenceNode {
		return false
	}
	for i, n := range rules.Content {
		svc := str(get(n, "service"))
		r := Route{Proxy: p.Container, ProxyKind: KindCloudflared, Name: strconv.Itoa(i + 1), Proto: "http", Listeners: []string{"tunnel"},
			Exposure: rosdockyml.ExposureInternet, Kind: KindService, Source: SourceFile, File: file}
		if host := strings.ToLower(str(get(n, "hostname"))); host != "" {
			r.Hosts = []string{host}
		}
		if pth := str(get(n, "path")); pth != "" {
			r.Paths = []string{pth}
		}
		switch {
		case strings.HasPrefix(svc, "http_status:") || svc == "hello_world":
			r.Kind = KindCatchAll
			if len(r.Hosts) > 0 {
				r.Kind = KindService
				r.Protection = []Protection{{Kind: ProtPublic}} // answers itself
			}
		default:
			if strings.HasPrefix(svc, "tcp://") || strings.HasPrefix(svc, "ssh://") || strings.HasPrefix(svc, "rdp://") {
				r.Proto = "tcp"
			}
			r.Target = h.urlTarget(svc)
			if r.Target.Container != "" && h.isProxyContainer(r.Target.Container) && r.Target.Container != p.Container {
				h.tunnel(r.Target.Container, r.Target.Port)
				continue // the routes of that proxy carry on from here
			}
			access := get(get(n, "originRequest"), "access")
			if strings.EqualFold(str(get(access, "required")), "true") {
				r.Protection = []Protection{{Kind: ProtLogin, Provider: "cloudflare-access"}}
			} else {
				r.Protection = []Protection{{Kind: ProtCustom, Provider: "cloudflare-access"}}
			}
		}
		if r.Kind == KindService {
			h.labelProtections(&r)
		}
		h.routes = append(h.routes, r)
	}
	return true
}

// isProxyContainer reports whether a container is one of the recognised proxies.
func (h *host) isProxyContainer(name string) bool {
	for _, p := range h.proxies {
		if p.Container == name {
			return true
		}
	}
	return false
}

// tunnel records that a tunnel leads to a port of another proxy: that port is reachable from
// the internet (port 0: every port).
func (h *host) tunnel(container string, port int) {
	if h.tunnels == nil {
		h.tunnels = map[string]map[int]bool{}
	}
	if h.tunnels[container] == nil {
		h.tunnels[container] = map[int]bool{}
	}
	h.tunnels[container][port] = true
}
