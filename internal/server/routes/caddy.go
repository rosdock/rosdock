package routes

import (
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
)

// The Caddy adapter (6.15): labels of caddy-docker-proxy (caddy, caddy_<n>) and the Caddyfile
// from the repository, a subset: reverse_proxy, forward_auth, basic_auth and remote_ip. A
// protection counts only at the top of a site; one inside a handle with a path, and every
// directive that rosdock does not know, leave the site "not evaluated".

// neutral are directives that neither protect nor open anything.
var neutral = map[string]bool{
	"reverse_proxy": true, "encode": true, "header": true, "tls": true, "log": true, "rewrite": true, "uri": true,
	"root": true, "file_server": true, "php_fastcgi": true, "templates": true, "try_files": true, "vars": true,
	"request_body": true, "request_header": true, "bind": true, "redir": true, "respond": true, "abort": true,
	"error": true, "push": true, "map": true, "method": true, "skip_log": true, "log_skip": true, "metrics": true,
	"tracing": true, "copy_response": true, "copy_response_headers": true, "intercept": true, "handle_errors": true,
	"import": true, "invoke": true, "fs": true, "log_append": true, "log_name": true, "forward_auth": true,
	"basic_auth": true, "basicauth": true, "route": true, "handle": true, "handle_path": true,
}

// site is one site of Caddy with what rosdock reads from it.
type caddySite struct {
	addresses  []string
	upstream   string // the first upstream of reverse_proxy
	container  *protocol.Container
	forward    string // forward_auth upstream and uri
	basic      bool
	ipFilter   bool
	redirect   bool
	unknown    []string // directives that may protect or open, not evaluated
	file, name string
}

var (
	orderPrefix = regexp.MustCompile(`^\d+_`)
	caddyGroup  = regexp.MustCompile(`^caddy_\d+$`)
)

// caddyLabels reads the sites from the labels of every container (caddy-docker-proxy).
func (h *host) caddyLabels() []caddySite {
	var out []caddySite
	names := make([]string, 0, len(h.byName))
	for n := range h.byName {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c := h.byName[n]
		groups := map[string]map[string]string{} // caddy, caddy_0 → rest → value
		for k, v := range c.Labels {
			if k != "caddy" && !strings.HasPrefix(k, "caddy.") && !strings.HasPrefix(k, "caddy_") {
				continue
			}
			prefix, rest, _ := strings.Cut(k, ".")
			if prefix != "caddy" && !caddyGroup.MatchString(prefix) {
				continue
			}
			if groups[prefix] == nil {
				groups[prefix] = map[string]string{}
			}
			groups[prefix][rest] = v
		}
		keys := make([]string, 0, len(groups))
		for k := range groups {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, prefix := range keys {
			g := groups[prefix]
			site := strings.TrimSpace(g[""])
			if site == "" {
				continue // global options on the proxy itself, or a snippet
			}
			s := caddySite{addresses: splitAddresses(site), container: c, name: prefix}
			matchers := map[string]string{}
			var top []string
			withSub := map[string]bool{}
			rests := make([]string, 0, len(g))
			for rest := range g {
				rests = append(rests, rest)
			}
			sort.Strings(rests) // the parts of a matcher in the same order on every run
			for _, rest := range rests {
				v := g[rest]
				if rest == "" {
					continue
				}
				first, sub, _ := strings.Cut(rest, ".")
				first = orderPrefix.ReplaceAllString(first, "")
				if sub != "" {
					withSub[first] = true
				}
				switch {
				case strings.HasPrefix(first, "@"):
					matchers[first] += " " + strings.ReplaceAll(sub, ".", " ") + " " + v
				case sub == "":
					top = append(top, first+" "+v)
				case first == "forward_auth" && sub == "uri":
					s.forward += " " + v
				case first == "handle" || first == "handle_path" || first == "route":
					if strings.Contains(sub, "forward_auth") || strings.Contains(sub, "basic") {
						s.unknown = append(s.unknown, first)
					}
				}
			}
			for _, d := range []string{"basic_auth", "basicauth"} {
				if withSub[d] && g[d] == "" {
					top = append(top, d) // users as sub-keys: basic_auth for the whole site
				}
			}
			sort.Strings(top)
			for _, line := range top {
				s.directive(strings.Fields(line), matchers)
			}
			out = append(out, s)
		}
	}
	return out
}

// isAllowlist reports whether a matcher is "not remote_ip …": a request outside the listed
// ranges is refused, so the ranges are an allowlist. A plain "remote_ip …" refuses the listed
// ranges themselves, which protects nothing from the internet.
//
// The matcher must hold nothing else: the conditions of a matcher all have to hold, so with
// "path /admin/*" next to it only /admin is refused, not the site. Every word after remote_ip
// must therefore be an address, a range or private_ranges.
func isAllowlist(matcher string) bool {
	f := strings.Fields(matcher)
	if len(f) < 3 || f[0] != "not" || f[1] != "remote_ip" {
		return false
	}
	for _, x := range f[2:] {
		if x == "private_ranges" {
			continue
		}
		if _, err := netip.ParsePrefix(x); err == nil {
			continue
		}
		if _, err := netip.ParseAddr(x); err != nil {
			return false
		}
	}
	return true
}

// directive reads one directive at the top of a site.
func (s *caddySite) directive(f []string, matchers map[string]string) {
	if len(f) == 0 {
		return
	}
	name := orderPrefix.ReplaceAllString(f[0], "")
	args := f[1:]
	switch name {
	case "reverse_proxy":
		if len(args) > 0 && strings.HasPrefix(args[0], "@") || len(args) > 0 && strings.HasPrefix(args[0], "/") {
			args = args[1:] // a matcher: the first upstream still names the target
		}
		if s.upstream == "" {
			s.upstream = strings.Join(args, " ")
		}
	case "forward_auth":
		if len(args) > 0 && (strings.HasPrefix(args[0], "@") || strings.HasPrefix(args[0], "/")) {
			s.unknown = append(s.unknown, "forward_auth") // only for some requests
			return
		}
		s.forward = strings.Join(args, " ") + s.forward
	case "basic_auth", "basicauth":
		if len(args) > 0 && (strings.HasPrefix(args[0], "@") || strings.HasPrefix(args[0], "/")) {
			s.unknown = append(s.unknown, name)
			return
		}
		s.basic = true
	case "abort", "respond", "error":
		if len(args) > 0 && strings.HasPrefix(args[0], "@") && isAllowlist(matchers[args[0]]) {
			s.ipFilter = true
		}
	case "redir":
		s.redirect = true
	default:
		if !neutral[name] && !strings.HasPrefix(name, "@") {
			s.unknown = append(s.unknown, name)
		}
	}
}

// splitAddresses splits the address list of a site: "a.example.org, b.example.org" or
// "a.example.org b.example.org".
func splitAddresses(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
}

// addressParts returns host name and port of a site address such as "https://a.x:8443",
// ":8080" or "a.x"; port 0 means Caddy's defaults, 80 and 443.
func addressParts(a string) (string, int) {
	scheme := ""
	if i := strings.Index(a, "://"); i >= 0 {
		scheme, a = a[:i], a[i+3:]
	}
	a, _, _ = strings.Cut(a, "/")
	host, port := a, 0
	// An IPv6 address without brackets ("::1") has no port: its colons belong to the address.
	bare6 := strings.Count(a, ":") > 1 && !strings.HasPrefix(a, "[")
	if i := strings.LastIndex(a, ":"); i >= 0 && !strings.HasSuffix(a, "]") && !bare6 {
		host = a[:i]
		port, _ = strconv.Atoi(a[i+1:])
	}
	if port == 0 {
		port = map[string]int{"http": 80, "https": 443}[scheme]
	}
	return strings.ToLower(host), port
}

// caddy builds the routes of one Caddy container from labels and its Caddyfile.
func (h *host) caddy(p *proxyState) {
	sites := h.caddyLabels()
	sites = append(sites, h.caddyfile(p)...)
	ports := map[int]bool{}
	for _, s := range sites {
		r := Route{Proxy: p.Container, ProxyKind: KindCaddy, Name: s.name, Proto: "http", Kind: KindService, Source: SourceLabel}
		if s.file != "" {
			r.Source, r.File = SourceFile, s.file
		}
		for _, a := range s.addresses {
			host, port := addressParts(a)
			if host != "" && host != "*" && !contains(r.Hosts, host) {
				r.Hosts = append(r.Hosts, host)
			}
			if port == 0 {
				ports[80], ports[443] = true, true
				r.Listeners = appendOnce(r.Listeners, "80", "443")
				r.Exposure = Wider(r.Exposure, Wider(h.portExposure(p.c, 80), h.portExposure(p.c, 443)))
				continue
			}
			ports[port] = true
			r.Listeners = appendOnce(r.Listeners, strconv.Itoa(port))
			r.Exposure = Wider(r.Exposure, h.portExposure(p.c, port))
		}
		r.Target = h.upstreamTarget(s.upstream, s.container)
		if s.forward != "" {
			addr := strings.Fields(h.forwardUpstreams(s.forward, s.container))
			full := ""
			if len(addr) > 0 {
				full = addr[0]
				if !strings.Contains(full, "://") {
					full = "http://" + full
				}
				if len(addr) > 1 {
					full += addr[len(addr)-1]
				}
			}
			r.Protection = append(r.Protection, h.forwardAuth(full, "forward_auth"))
		}
		if s.basic {
			r.Protection = append(r.Protection, Protection{Kind: ProtBasic})
		}
		if s.ipFilter {
			r.Protection = append(r.Protection, Protection{Kind: ProtIPAllowlist})
		}
		for _, u := range s.unknown {
			r.Protection = append(r.Protection, Protection{Kind: ProtCustom, Provider: clip(u, 128)})
		}
		if s.redirect && s.upstream == "" && len(r.Protection) == 0 {
			r.Kind = KindRedirect
		}
		if r.Kind == KindService && len(r.Hosts) == 0 && s.upstream == "" {
			r.Kind = KindCatchAll
		}
		if r.Kind == KindService {
			h.labelProtections(&r)
		}
		h.routes = append(h.routes, r)
	}
	ps := make([]int, 0, len(ports))
	for pt := range ports {
		ps = append(ps, pt)
	}
	sort.Ints(ps)
	for _, pt := range ps {
		l := Listener{Name: strconv.Itoa(pt), Port: pt, Exposure: h.portExposure(p.c, pt)}
		p.Listeners = append(p.Listeners, l)
		p.Exposure = Wider(p.Exposure, l.Exposure)
	}
	if p.Exposure == "" {
		p.Exposure = h.portExposure(p.c, 0)
	}
}

// upstreamTarget resolves the upstream of reverse_proxy: "{{upstreams 80}}" of
// caddy-docker-proxy is the container with the labels, an address names another one.
func (h *host) upstreamTarget(up string, owner *protocol.Container) Target {
	f := strings.Fields(strings.NewReplacer("{{", " ", "}}", " ").Replace(up))
	if len(f) > 0 && f[0] == "upstreams" && owner != nil {
		t := Target{Container: owner.Name}
		for _, x := range f[1:] {
			if n, err := strconv.Atoi(x); err == nil {
				t.Port = n
			}
		}
		return t
	}
	if len(f) == 0 {
		return Target{}
	}
	a := f[0]
	if !strings.Contains(a, "://") {
		a = "http://" + a
	}
	return h.urlTarget(a)
}

// forwardUpstreams replaces "{{upstreams 9091}}" in the address of forward_auth by the container
// that carries the label, as upstreamTarget does for reverse_proxy. Without that container the
// whole address is dropped: it stays not evaluated, and its path alone does not name a service.
func (h *host) forwardUpstreams(forward string, owner *protocol.Container) string {
	i := strings.Index(forward, "{{")
	if i < 0 {
		return forward
	}
	j := strings.Index(forward[i:], "}}")
	if j < 0 {
		return forward
	}
	end := i + j + 2
	t := h.upstreamTarget(forward[i:end], owner)
	if t.Container == "" {
		return ""
	}
	addr := t.Container
	if t.Port > 0 {
		addr += ":" + strconv.Itoa(t.Port)
	}
	return forward[:i] + addr + forward[end:]
}

func appendOnce(l []string, items ...string) []string {
	for _, x := range items {
		if !contains(l, x) {
			l = append(l, x)
		}
	}
	return l
}
