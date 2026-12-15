package routes

import (
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
)

// nginx-proxy and SWAG (6.15). nginx-proxy: the variables VIRTUAL_HOST, VIRTUAL_PORT and
// VIRTUAL_PATH of the containers, which the agent sends in plain text (6.18); basic auth from
// the files in /etc/nginx/htpasswd, own directives in /etc/nginx/vhost.d are not evaluated.
// SWAG: the labels of the mod swag-auto-proxy and the files nginx/proxy-confs/*.conf.

// env returns the variables of a container by name; hidden values stay "***".
func env(c *protocol.Container) map[string]string {
	out := map[string]string{}
	for _, e := range c.Env {
		k, v, _ := strings.Cut(e, "=")
		out[k] = v
	}
	return out
}

func (h *host) nginxProxy(p *proxyState) {
	htpasswd, _ := h.readFiles(p.c, "/etc/nginx/htpasswd")
	vhost, _ := h.readFiles(p.c, "/etc/nginx/vhost.d")
	names := h.sortedNames()
	for _, n := range names {
		c := h.byName[n]
		e := env(c)
		vh := e["VIRTUAL_HOST"]
		if vh == "" || vh == "***" || c.Name == p.Container {
			continue
		}
		r := Route{Proxy: p.Container, ProxyKind: KindNginxProxy, Name: c.Name, Proto: "http", Kind: KindService, Source: SourceLabel,
			Listeners: []string{"80", "443"}, Exposure: Wider(h.portExposure(p.c, 80), h.portExposure(p.c, 443))}
		for _, x := range splitList(vh) {
			r.Hosts = appendOnce(r.Hosts, strings.ToLower(x))
		}
		if vp := e["VIRTUAL_PATH"]; vp != "" && vp != "***" {
			r.Paths = []string{vp}
		}
		r.Target = Target{Container: c.Name}
		if port, err := strconv.Atoi(e["VIRTUAL_PORT"]); err == nil {
			r.Target.Port = port
		} else if len(c.Ports) == 1 {
			r.Target.Port = c.Ports[0].Port
		}
		for _, host := range r.Hosts {
			for f := range htpasswd {
				if path.Base(f) == host {
					r.Protection = appendProt(r.Protection, Protection{Kind: ProtBasic})
				}
			}
			for f := range vhost {
				if b := path.Base(f); b == host || b == host+"_location" || b == "default_location" {
					r.Protection = appendProt(r.Protection, Protection{Kind: ProtCustom, Provider: "vhost.d/" + clip(b, 100)})
				}
			}
		}
		if _, ok := e["NETWORK_ACCESS"]; ok {
			r.Protection = appendProt(r.Protection, Protection{Kind: ProtCustom, Provider: "NETWORK_ACCESS"}) // its value is hidden (6.18)
		}
		h.labelProtections(&r)
		h.routes = append(h.routes, r)
	}
	h.webListeners(p)
}

// webListeners records the usual ports 80 and 443 of a proxy.
func (h *host) webListeners(p *proxyState) {
	for _, pt := range []int{80, 443} {
		l := Listener{Name: strconv.Itoa(pt), Port: pt, Exposure: h.portExposure(p.c, pt)}
		p.Listeners = append(p.Listeners, l)
		p.Exposure = Wider(p.Exposure, l.Exposure)
	}
}

func appendProt(l []Protection, p Protection) []Protection {
	for _, x := range l {
		if x == p {
			return l
		}
	}
	return append(l, p)
}

func (h *host) sortedNames() []string {
	names := make([]string, 0, len(h.byName))
	for n := range h.byName {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// swagAuth maps the label swag_auth to a protection.
func swagAuth(v string) (Protection, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "authelia":
		return Protection{Kind: ProtLogin, Provider: ProviderAuthelia}, true
	case "authentik":
		return Protection{Kind: ProtLogin, Provider: ProviderAuthentik}, true
	case "tinyauth":
		return Protection{Kind: ProtLogin, Provider: ProviderTinyauth}, true
	case "ldap":
		return Protection{Kind: ProtLogin, Provider: "ldap"}, true
	case "http", "basic":
		return Protection{Kind: ProtBasic}, true
	case "", "none":
		return Protection{}, false
	}
	return Protection{Kind: ProtCustom, Provider: "swag_auth"}, true
}

func (h *host) swag(p *proxyState) {
	for _, n := range h.sortedNames() {
		c := h.byName[n]
		if !strings.EqualFold(c.Labels["swag"], "enable") {
			continue
		}
		r := Route{Proxy: p.Container, ProxyKind: KindSWAG, Name: c.Name, Proto: "http", Kind: KindService, Source: SourceLabel,
			Listeners: []string{"80", "443"}, Exposure: Wider(h.portExposure(p.c, 80), h.portExposure(p.c, 443))}
		if u := strings.TrimSpace(c.Labels["swag_url"]); u != "" {
			r.Hosts = []string{strings.ToLower(u)}
		} else {
			r.Hosts = []string{strings.ToLower(c.Name) + ".*"}
		}
		r.Target = Target{Container: c.Name}
		r.Target.Port, _ = strconv.Atoi(c.Labels["swag_port"])
		if pr, ok := swagAuth(c.Labels["swag_auth"]); ok {
			r.Protection = append(r.Protection, pr)
		}
		for _, k := range []string{"swag_server_custom_directive", "swag_location_custom_directive"} {
			if c.Labels[k] != "" {
				r.Protection = append(r.Protection, Protection{Kind: ProtCustom, Provider: k})
			}
		}
		h.labelProtections(&r)
		h.routes = append(h.routes, r)
		if bypass := splitList(c.Labels["swag_auth_bypass"]); len(bypass) > 0 && len(r.Protection) > 0 {
			b := r
			b.Name, b.Paths, b.Protection = c.Name+"-bypass", bypass, nil
			h.labelProtections(&b)
			h.routes = append(h.routes, b)
		}
	}
	files, st := h.readFiles(p.c, "/config/nginx/proxy-confs")
	if st.Path != "" || st.Note != NoteMissing {
		p.Files = append(p.Files, st)
	}
	paths := make([]string, 0, len(files))
	for f := range files {
		if strings.HasSuffix(f, ".conf") {
			paths = append(paths, f)
		}
	}
	sort.Strings(paths)
	for _, f := range paths {
		h.routes = append(h.routes, h.swagConf(p, string(files[f]), f)...)
	}
	h.webListeners(p)
}

// nstmt is a statement of an nginx configuration: a directive, or a block with children.
type nstmt struct {
	args     []string
	children []*nstmt
}

// nginxParse reads an nginx configuration into statements; comments end at the line break.
func nginxParse(src string) []*nstmt {
	root := &nstmt{}
	stack := []*nstmt{root}
	var cur []string
	var tok strings.Builder
	quote := rune(0)
	comment := false
	flush := func() {
		if tok.Len() > 0 {
			cur = append(cur, tok.String())
			tok.Reset()
		}
	}
	for _, r := range src {
		switch {
		case comment:
			if r == '\n' {
				comment = false
			}
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				tok.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '#':
			flush()
			comment = true
		case r == ';':
			flush()
			if len(cur) > 0 {
				top := stack[len(stack)-1]
				top.children = append(top.children, &nstmt{args: cur})
			}
			cur = nil
		case r == '{':
			flush()
			n := &nstmt{args: cur}
			top := stack[len(stack)-1]
			top.children = append(top.children, n)
			stack = append(stack, n)
			cur = nil
		case r == '}':
			flush()
			cur = nil
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush()
		default:
			tok.WriteRune(r)
		}
	}
	return root.children
}

// nginxProtections reads what protects the requests of a block (server or location).
func nginxProtections(ss []*nstmt) []Protection {
	var out []Protection
	allow, denyAll := false, false
	for _, s := range ss {
		if len(s.args) == 0 || s.children != nil {
			continue
		}
		switch s.args[0] {
		case "include":
			if len(s.args) < 2 {
				continue
			}
			f := path.Base(s.args[1])
			for _, x := range []struct{ file, provider string }{
				{"authelia-location.conf", ProviderAuthelia}, {"authentik-location.conf", ProviderAuthentik},
				{"tinyauth-location.conf", ProviderTinyauth}, {"ldap-location.conf", "ldap"},
			} {
				if f == x.file {
					out = appendProt(out, Protection{Kind: ProtLogin, Provider: x.provider})
				}
			}
		case "auth_basic":
			if len(s.args) > 1 && s.args[1] != "off" {
				out = appendProt(out, Protection{Kind: ProtBasic})
			}
		case "auth_request":
			if len(s.args) > 1 && s.args[1] != "off" && len(out) == 0 {
				out = appendProt(out, Protection{Kind: ProtCustom, Provider: "auth_request"})
			}
		case "allow":
			allow = true
		case "deny":
			denyAll = denyAll || len(s.args) > 1 && s.args[1] == "all"
		}
	}
	if allow && denyAll {
		out = appendProt(out, Protection{Kind: ProtIPAllowlist})
	}
	return out
}

// basicOff reports whether a block sets "auth_basic off;".
func basicOff(ss []*nstmt) bool {
	for _, s := range ss {
		if s.children == nil && len(s.args) == 2 && s.args[0] == "auth_basic" && s.args[1] == "off" {
			return true
		}
	}
	return false
}

// withoutBasic drops the basic login from a list of protections.
func withoutBasic(ps []Protection) []Protection {
	var out []Protection
	for _, p := range ps {
		if p.Kind != ProtBasic {
			out = append(out, p)
		}
	}
	return out
}

// swagConf reads the routes of one proxy configuration of SWAG.
func (h *host) swagConf(p *proxyState, src, file string) []Route {
	var out []Route
	for _, srv := range nginxParse(src) {
		if len(srv.args) == 0 || srv.args[0] != "server" {
			continue
		}
		base := Route{Proxy: p.Container, ProxyKind: KindSWAG, Name: path.Base(file), Proto: "http", Kind: KindService, Source: SourceFile, File: file}
		var serverProt []Protection
		for _, s := range srv.children {
			switch {
			case len(s.args) > 1 && s.args[0] == "server_name":
				for _, n := range s.args[1:] {
					if n != "_" {
						base.Hosts = appendOnce(base.Hosts, strings.ToLower(n))
					}
				}
			case len(s.args) > 1 && s.args[0] == "listen":
				if pt := addressPort("x:" + strings.TrimPrefix(s.args[1], "[::]:")); pt != 0 {
					base.Listeners = appendOnce(base.Listeners, strconv.Itoa(pt))
					base.Exposure = Wider(base.Exposure, h.portExposure(p.c, pt))
				}
			}
		}
		if base.Exposure == "" {
			base.Exposure = Wider(h.portExposure(p.c, 80), h.portExposure(p.c, 443))
		}
		serverProt = nginxProtections(srv.children)
		for _, loc := range srv.children {
			if len(loc.args) < 2 || loc.args[0] != "location" || loc.children == nil {
				continue
			}
			r := base
			where := strings.Join(loc.args[1:], " ")
			if where != "/" {
				r.Paths = []string{where}
				r.Name = base.Name + " " + clip(where, 60)
			}
			inherited := serverProt
			if basicOff(loc.children) {
				inherited = withoutBasic(serverProt) // nginx: auth_basic off in a location ends the inherited login
			}
			r.Protection = append(append([]Protection{}, inherited...), nginxProtections(loc.children)...)
			vars := map[string]string{}
			for _, s := range loc.children {
				if len(s.args) == 3 && s.args[0] == "set" {
					vars[s.args[1]] = s.args[2]
				}
				if len(s.args) == 2 && s.args[0] == "proxy_pass" && !strings.Contains(s.args[1], "$") {
					r.Target = h.urlTarget(s.args[1])
				}
			}
			if app := vars["$upstream_app"]; app != "" {
				proto := vars["$upstream_proto"]
				if proto == "" {
					proto = "http"
				}
				r.Target = h.urlTarget(proto + "://" + app + ":" + vars["$upstream_port"])
			}
			if r.Target == (Target{}) {
				continue // a location that serves files or answers itself
			}
			h.labelProtections(&r)
			out = append(out, r)
		}
	}
	return out
}
