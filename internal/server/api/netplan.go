package api

import (
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/netplan"
	"github.com/rosdock/rosdock/internal/server/netview"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
	"github.com/rosdock/rosdock/internal/server/secretmove"
)

// The networks of a new stack (B2.4, D-189, D-95) and its way in through Traefik: planned into
// its Compose files before they go into the editor. Nothing is saved.

// CodeNetplanNoService: the chosen service is in no Compose file of the stack.
const CodeNetplanNoService = "netplan.no_service"

// NoteUnreadable warns of a file that could not be read as YAML, so nothing was planned in it.
const NoteUnreadable = "net.unreadable"

// PlanFile is a file of a new stack.
type PlanFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// PlanInput is the body of POST /api/stacks/{agent}/{stack}/plan.
type PlanInput struct {
	Files []PlanFile `json:"files"`
	// Service joins the networks; "" only gives the subnets that are taken free ones.
	Service  string   `json:"service"`
	Purposes []string `json:"purposes"`
	StackNet bool     `json:"stack_net"`
	// Proxy asks for a way in through Traefik to Service.
	Proxy *PlanProxy `json:"proxy,omitempty"`
}

// PlanProxy is the way in through Traefik that the person asked for: the address and the port
// of the service, and the login service, or public on purpose with a reason.
type PlanProxy struct {
	// Proxy is the container of the Traefik proxy; "" for the one with the most routes.
	Proxy   string `json:"proxy"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	Login   string `json:"login"`
	Public  bool   `json:"public"`
	Reason  string `json:"reason"`
}

// ProxyDefaults is GET /api/hosts/{agent}/proxy-defaults: what a new route through each Traefik
// proxy of the host takes from its routes, and the kinds of the other proxies, for which a new
// stack writes no labels.
type ProxyDefaults struct {
	Traefik []routes.TraefikDefaults `json:"traefik"`
	Others  []string                 `json:"others"`
}

// maxReason bounds the reason of a public route, as the route lists show it (D-121).
const maxReason = 200

// ProxyDefaults is GET /api/hosts/{agent}/proxy-defaults.
func (x *StacksAPI) ProxyDefaults(w http.ResponseWriter, r *http.Request) {
	hs, err := x.View.Reg.Host(r.PathValue("agent"))
	if err != nil {
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
		return
	}
	rh := x.View.RouteCache.Get(hs.Info.Name, hs.Objects, x.View.Reg.Config())
	out := ProxyDefaults{Traefik: rh.Traefik(), Others: []string{}}
	if out.Traefik == nil {
		out.Traefik = []routes.TraefikDefaults{}
	}
	for _, p := range rh.Proxies {
		if p.Kind != routes.KindTraefik && !slices.Contains(out.Others, p.Kind) {
			out.Others = append(out.Others, p.Kind)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// wayIn checks the way in that was asked for and makes it the route of the plan: the router
// and its service get a name that no router or service of the host and the files uses, and the
// entry points, the TLS and the middleware of the login service come from the routes of the
// proxy.
func wayIn(in *PlanProxy, stack, service string, rh *routes.Host, containers []protocol.Container, files []PlanFile) (*netplan.Route, string) {
	if service == "" {
		return nil, "proxy: a service is needed"
	}
	if !names.DNS(in.Address) {
		return nil, "proxy: the address is no DNS name such as app.example.org"
	}
	if in.Port < 1 || in.Port > 65535 {
		return nil, "proxy: the port is not between 1 and 65535"
	}
	var d *routes.TraefikDefaults
	for _, t := range rh.Traefik() {
		if in.Proxy == "" || t.Proxy == in.Proxy {
			d = &t
			break
		}
	}
	if d == nil {
		return nil, "proxy: the host has no such Traefik proxy"
	}
	out := &netplan.Route{Address: in.Address, Port: in.Port, Entrypoints: d.Entrypoints, TLS: d.TLS, CertResolver: d.CertResolver}
	if in.Public {
		reason := strings.TrimSpace(in.Reason)
		if reason == "" || utf8.RuneCountInString(reason) > maxReason || strings.ContainsFunc(reason, unicode.IsControl) || in.Login != "" {
			return nil, "proxy: a public route needs a reason of one line, at most 200 characters, and no login"
		}
		out.Public, out.Reason = true, reason
	} else {
		for _, l := range d.Logins {
			if l.Provider == in.Login {
				out.Middleware = l.Middleware
			}
		}
		if out.Middleware == "" {
			return nil, "proxy: the login service protects no route of the proxy"
		}
	}
	// The router names its service too: both names must be free in the Docker provider.
	taken := map[string]bool{}
	for _, c := range containers {
		netplan.TraefikNames(c.Name, c.Labels, taken)
		if c.Name == d.Proxy {
			for _, e := range c.Networks {
				out.Networks = append(out.Networks, e.Network)
			}
		}
	}
	for _, f := range composeFiles(files) {
		netplan.FileNames([]byte(f.Content), taken)
	}
	out.Router = netplan.RouterName(stack, service, taken)
	return out, ""
}

// PlanAnswer has the files that changed, what changed in them and the warnings, each with the
// path of its file, and the commands that connect the hubs once the stack runs. A file that
// cannot be read is a warning, not an error.
type PlanAnswer struct {
	Files    []PlanFile     `json:"files"`
	Changes  []netplan.Note `json:"changes"`
	Warnings []netplan.Note `json:"warnings"`
	Connect  []string       `json:"connect"`
}

// maxPurposes bounds the purposes of a plan; a host has far fewer.
const maxPurposes = 32

// Plan is POST /api/stacks/{agent}/{stack}/plan.
func (x *StacksAPI) Plan(w http.ResponseWriter, r *http.Request) {
	stack := r.PathValue("stack")
	if err := names.Stack(stack); err != nil {
		httpserver.WriteError(w, http.StatusBadRequest, CodeEditorInvalid, map[string]string{"message": "stack: " + err.Error()})
		return
	}
	hs, err := x.View.Reg.Host(r.PathValue("agent"))
	if err != nil {
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
		return
	}
	var in PlanInput
	if !httpserver.ReadJSON(w, r, maxSaveBody, &in) {
		return
	}
	if len(in.Files) > protocol.MaxPayloadFiles || len(in.Purposes) > maxPurposes {
		httpserver.WriteError(w, http.StatusBadRequest, CodeEditorInvalid, map[string]string{"message": "files or purposes: too many"})
		return
	}
	cfg := x.View.Reg.Config()
	rh := x.View.RouteCache.Get(hs.Info.Name, hs.Objects, cfg)
	m := netview.Build(hs.Info.Name, hs.Objects, cfg, rh)
	plan := netview.BuildIPPlan(m, cfg)
	h := &netplan.Host{Plan: cfg.IPPlan(), Number: plan.NextNumber, Networks: map[string][]netip.Prefix{}}
	if nrs := plan.ServiceNumbers[stack]; len(nrs) > 0 {
		h.Number = nrs[0]
	}
	for _, n := range m.Networks {
		var list []netip.Prefix
		for _, s := range n.Subnets {
			if p, err := netip.ParsePrefix(s); err == nil {
				list = append(list, p.Masked())
			}
		}
		h.Networks[n.Name] = list
	}
	for _, p := range rh.Proxies {
		if p.Kind == routes.KindTraefik {
			h.Traefik = append(h.Traefik, p.Container)
		}
	}
	// A host that has not sent its state yet has no containers.
	var containers []protocol.Container
	if hs.Objects != nil {
		containers = hs.Objects.Containers
	}
	h.Routers = map[string]bool{}
	for _, c := range containers {
		netplan.RouterNames(c.Labels, h.Routers)
	}
	var way *netplan.Route
	if in.Proxy != nil {
		var why string
		if way, why = wayIn(in.Proxy, stack, in.Service, rh, containers, in.Files); way == nil {
			httpserver.WriteError(w, http.StatusBadRequest, CodeEditorInvalid, map[string]string{"message": why})
			return
		}
	}
	out := PlanAnswer{Files: []PlanFile{}, Changes: []netplan.Note{}, Warnings: []netplan.Note{}, Connect: []string{}}
	choice := netplan.Choice{Stack: stack, Service: in.Service, Purposes: in.Purposes, StackNet: in.StackNet, Proxy: way}
	served := in.Service == ""
	unreadable := false
	for _, f := range composeFiles(in.Files) {
		c := choice
		if served {
			c.Service, c.Proxy = "", nil
		}
		res, err := netplan.Apply([]byte(f.Content), c, h)
		if errors.Is(err, netplan.ErrNoService) {
			c.Service, c.Proxy = "", nil
			res, err = netplan.Apply([]byte(f.Content), c, h)
		} else if err == nil && c.Service != "" {
			served = true
		}
		if err != nil {
			// A file that cannot be read is left as it is: a YAML file is guessed to be one of
			// Compose when it cannot be read, and the check of the host names a real error.
			out.Warnings = append(out.Warnings, netplan.Note{Code: NoteUnreadable, Params: map[string]string{"path": f.Path}})
			unreadable = true
			continue
		}
		if res.Content != "" {
			out.Files = append(out.Files, PlanFile{Path: f.Path, Content: res.Content})
		}
		out.Changes = append(out.Changes, withPath(res.Changes, f.Path)...)
		out.Warnings = append(out.Warnings, withPath(res.Warnings, f.Path)...)
		out.Connect = append(out.Connect, res.Connect...)
	}
	// The service may be in a file that cannot be read: then its warning tells why, not an error
	// that the service is nowhere.
	if !served && !unreadable {
		httpserver.WriteError(w, http.StatusBadRequest, CodeNetplanNoService, map[string]string{"service": in.Service})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// composeFiles are the Compose files among files, in their order: those that compose_files of
// the settings of the stack names and the YAML files that read like one, as the check of the
// values counts them.
func composeFiles(files []PlanFile) []PlanFile {
	var named []string
	for _, f := range files {
		if f.Path == rosdockyml.FileName {
			if list, err := rosdockyml.ReadComposeFiles([]byte(f.Content)); err == nil {
				named = list
			}
		}
	}
	var out []PlanFile
	for _, f := range files {
		b := strings.ToLower(f.Path)
		yml := (strings.HasSuffix(b, ".yaml") || strings.HasSuffix(b, ".yml")) && f.Path != rosdockyml.FileName
		if slices.Contains(named, f.Path) || (yml && secretmove.IsCompose([]byte(f.Content))) {
			out = append(out, f)
		}
	}
	return out
}

// withPath adds the path of the file to the notes.
func withPath(list []netplan.Note, path string) []netplan.Note {
	out := make([]netplan.Note, 0, len(list))
	for _, n := range list {
		p := map[string]string{"path": path}
		for k, v := range n.Params {
			p[k] = v
		}
		out = append(out, netplan.Note{Code: n.Code, Params: p})
	}
	return out
}
