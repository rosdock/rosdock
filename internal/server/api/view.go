package api

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/dnscheck"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/netview"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
	"github.com/rosdock/rosdock/internal/server/tasks"
	"github.com/rosdock/rosdock/internal/server/updates"
)

// Error codes of the endpoints of stage A4.2, translated by the UI.
const (
	CodeSettingsInvalid = "settings.invalid" // params: message (English, names the key)
	CodeMachineNotFound = "machine.not_found"
	CodeMachineInUse    = "machine.in_use" // params: agents
	CodeSiteNotFound    = "site.not_found"
)

// View are the endpoints of the graph, the IP plan, the settings written by the UI, the
// machines, the sites, the overview and the search (stage A4.2, architecture 7.2).
type View struct {
	Reg        *agents.Registry
	RouteCache *routes.Cache
	Findings   *findings.Service // nil: no counts of findings
	Updates    *updates.Service  // nil: no counts of updates (A4.4)
	Tasks      *tasks.Service    // nil: the search finds no tasks (A6)
	DNS        *dnscheck.Service // nil: no DNS check (D-162)
	// DNSNames returns the names of a host that the DNS check asks about, or would with the check
	// on for it (D-186); nil: the page of the domains lists none.
	DNSNames func(host string) []dnscheck.Job
	Log      *slog.Logger
}

// maxSettingsBody bounds the settings sent by the UI: 16 purposes and 200 guests fit.
const maxSettingsBody = 64 << 10

func (v *View) fail(w http.ResponseWriter, err error) {
	var inv *agents.InvalidError
	switch {
	case errors.As(err, &inv):
		httpserver.WriteError(w, http.StatusBadRequest, CodeSettingsInvalid, map[string]string{"message": clip(inv.Msg, 300)})
	case errors.Is(err, agents.ErrNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
	case errors.Is(err, agents.ErrSiteNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeSiteNotFound, nil)
	default:
		v.Log.Error("a change of the settings could not be written; see the error and check the repository", logx.KeyArea, "settings", "err", err)
		httpserver.WriteError(w, http.StatusInternalServerError, CodeRepoUnwritable, nil)
	}
}

// clip shortens s to at most n bytes without cutting a character in two.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// GraphPage is the answer of GET /api/hosts/{agent}/graph.
type GraphPage struct {
	Host      string                   `json:"host"`
	Collected time.Time                `json:"collected,omitzero"`
	Settings  rosdockyml.GraphSettings `json:"settings"`
	Palette   []string                 `json:"palette"` // the tones of the colour picker (D-97)
	*netview.Model
}

// Graph is GET /api/hosts/{agent}/graph: containers and networks with purpose, hub and
// colour (D-101); the browser lays them out.
func (v *View) Graph(w http.ResponseWriter, r *http.Request) {
	hs, err := v.Reg.Host(r.PathValue("agent"))
	if err != nil {
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
		return
	}
	cfg := v.Reg.Config()
	rh := v.RouteCache.Get(hs.Info.Name, hs.Objects, cfg)
	httpserver.WriteJSON(w, http.StatusOK, GraphPage{Host: hs.Info.Name, Collected: hs.Info.Collected, Settings: cfg.Graph(),
		Palette: netview.Tones(), Model: netview.Build(hs.Info.Name, hs.Objects, cfg, rh)})
}

// IPPlanPage is the answer of GET /api/hosts/{agent}/ip-plan.
type IPPlanPage struct {
	Host string `json:"host"`
	// Traefik are the Traefik proxies of the host: the planner names the label
	// traefik.docker.network when one of them is a hub (D-95).
	Traefik []string `json:"traefik"`
	// Proxies are all reverse proxies of the host: the planner offers an alias at one that is
	// a hub (D-124).
	Proxies []string `json:"proxies"`
	*netview.IPPlan
}

// IPPlan is GET /api/hosts/{agent}/ip-plan (D-95, D-96).
func (v *View) IPPlan(w http.ResponseWriter, r *http.Request) {
	hs, err := v.Reg.Host(r.PathValue("agent"))
	if err != nil {
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
		return
	}
	cfg := v.Reg.Config()
	rh := v.RouteCache.Get(hs.Info.Name, hs.Objects, cfg)
	m := netview.Build(hs.Info.Name, hs.Objects, cfg, rh)
	page := IPPlanPage{Host: hs.Info.Name, IPPlan: netview.BuildIPPlan(m, cfg), Traefik: []string{}, Proxies: []string{}}
	for _, p := range rh.Proxies {
		page.Proxies = append(page.Proxies, p.Container)
		if p.Kind == routes.KindTraefik {
			page.Traefik = append(page.Traefik, p.Container)
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, page)
}

// RoutesPage is the answer of GET /api/hosts/{agent}/routes.
type RoutesPage struct {
	Agent     string              `json:"host"`
	Collected time.Time           `json:"collected,omitzero"`
	Internet  rosdockyml.Internet `json:"internet"` // how the host is reached from the internet and reaches it (D-66)
	Levels    RouteLevels         `json:"levels"`   // the settings behind it, by level (D-117)
	// DNSCheck are the results of the DNS check (D-162); null while it is off for the host.
	DNSCheck []dnscheck.Result `json:"dns_check"`
	*routes.Host
}

// RouteLevels are the route settings of a host or a site by level (D-117), so that a form
// can show what its level inherits from the levels above.
type RouteLevels struct {
	Global    rosdockyml.RouteLevel  `json:"global"`
	Site      string                 `json:"site,omitempty"`
	SiteLevel *rosdockyml.RouteLevel `json:"site_level,omitempty"`
	Agent     *rosdockyml.RouteLevel `json:"agent,omitempty"`
}

// levelsOf returns the levels of a site, and with agent also those of the host.
func levelsOf(cfg *rosdockyml.Config, site, agent string) RouteLevels {
	out := RouteLevels{Global: cfg.GlobalRoutes(), Site: site}
	if site != "" {
		s := cfg.SiteRoutes(site)
		out.SiteLevel = &s
	}
	if agent != "" {
		a := cfg.AgentRoutes(agent)
		out.Agent = &a
	}
	return out
}

// Routes is GET /api/hosts/{agent}/routes?container=: the reverse proxies and routes of the
// host (6.15, D-123); with container only the routes to and through that container.
func (v *View) Routes(w http.ResponseWriter, r *http.Request) {
	hs, err := v.Reg.Host(r.PathValue("agent"))
	if err != nil {
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
		return
	}
	cfg := v.Reg.Config()
	rh := v.RouteCache.Get(hs.Info.Name, hs.Objects, cfg)
	if c := r.URL.Query().Get("container"); c != "" {
		rh = rh.ForContainer(c)
	} else {
		rh = rh.Overview()
	}
	name := hs.Info.Name
	page := RoutesPage{Agent: name, Collected: hs.Info.Collected, Internet: cfg.Internet(name),
		Levels: levelsOf(cfg, cfg.SiteOf[name], name), Host: rh}
	if v.DNS != nil && cfg.DNSCheckFor(name) {
		page.DNSCheck = []dnscheck.Result{}
		c := r.URL.Query().Get("container")
		for _, res := range v.DNS.Of(name) {
			if c == "" || res.Container == c {
				page.DNSCheck = append(page.DNSCheck, res)
			}
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, page)
}

// RouteSettingsPage is the answer of GET /api/settings/routes: the global level, and the
// problem of the global file if it cannot be read (D-48).
type RouteSettingsPage struct {
	RouteLevels
	Problem *rosdockyml.Problem `json:"problem,omitempty"`
}

// GetRouteSettings is GET /api/settings/routes (D-117).
func (v *View) GetRouteSettings(w http.ResponseWriter, _ *http.Request) {
	cfg := v.Reg.Config()
	out := RouteSettingsPage{RouteLevels: levelsOf(cfg, "", "")}
	for _, p := range cfg.Problems {
		if p.Path == rosdockyml.GlobalPath {
			out.Problem = &p
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// PutRouteSettings is PUT /api/settings/routes: internet, vpn_cidrs and auth_providers of
// the global file (D-117).
func (v *View) PutRouteSettings(w http.ResponseWriter, r *http.Request) {
	var l rosdockyml.RouteLevel
	if !httpserver.ReadJSON(w, r, maxSettingsBody, &l) {
		return
	}
	if err := v.Reg.SetGlobalRoutes(r.Context(), l, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PutSiteRouteSettings is PUT /api/sites/{site}/route-settings: internet and vpn_cidrs of a
// site (D-117).
func (v *View) PutSiteRouteSettings(w http.ResponseWriter, r *http.Request) {
	site := r.PathValue("site")
	if !rosdockyml.SitePattern.MatchString(site) {
		httpserver.WriteError(w, http.StatusNotFound, CodeSiteNotFound, nil)
		return
	}
	var l rosdockyml.RouteLevel
	if !httpserver.ReadJSON(w, r, maxSettingsBody, &l) {
		return
	}
	if err := v.Reg.SetSiteRoutes(r.Context(), site, l, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PutHostRouteSettings is PUT /api/hosts/{agent}/route-settings: the four keys of A4.3.1 in
// the file of the host (D-117).
func (v *View) PutHostRouteSettings(w http.ResponseWriter, r *http.Request) {
	var l rosdockyml.RouteLevel
	if !httpserver.ReadJSON(w, r, maxSettingsBody, &l) {
		return
	}
	if err := v.Reg.SetHostRoutes(r.Context(), r.PathValue("agent"), l, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ViewSettings is the answer of GET /api/settings/ip-plan and /api/settings/graph: the
// settings as written, and the problem of the global file if it cannot be read (D-48).
type ViewSettings struct {
	IPPlan  rosdockyml.IPPlanSettings `json:"ip_plan"`
	Graph   rosdockyml.GraphSettings  `json:"graph"`
	Palette []string                  `json:"palette"` // the tones of the colour picker (D-97)
	Problem *rosdockyml.Problem       `json:"problem,omitempty"`
}

// GetViewSettings is GET /api/settings/ip-plan and GET /api/settings/graph.
func (v *View) GetViewSettings(w http.ResponseWriter, _ *http.Request) {
	cfg := v.Reg.Config()
	out := ViewSettings{IPPlan: cfg.IPPlanSettings(), Graph: cfg.Graph(), Palette: netview.Tones()}
	for _, p := range cfg.Problems {
		if p.Path == rosdockyml.GlobalPath {
			out.Problem = &p
		}
	}
	if out.IPPlan.Purposes == nil {
		out.IPPlan.Purposes = []rosdockyml.PurposeSettings{}
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// IPPlanAnswer names the purposes whose colour is close to a protection colour (D-97).
type IPPlanAnswer struct {
	NearProtection []string `json:"near_protection"`
}

// PutIPPlan is PUT /api/settings/ip-plan with the whole key ip_plan (D-92).
func (v *View) PutIPPlan(w http.ResponseWriter, r *http.Request) {
	var s rosdockyml.IPPlanSettings
	if !httpserver.ReadJSON(w, r, maxSettingsBody, &s) {
		return
	}
	if err := v.Reg.SetIPPlan(r.Context(), s, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	out := IPPlanAnswer{NearProtection: []string{}}
	for _, p := range s.Purposes {
		if p.Color != "" && netview.NearProtection(strings.ToLower(p.Color)) {
			out.NearProtection = append(out.NearProtection, p.Name)
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// PutGraph is PUT /api/settings/graph (D-92).
func (v *View) PutGraph(w http.ResponseWriter, r *http.Request) {
	var g rosdockyml.GraphSettings
	if !httpserver.ReadJSON(w, r, maxBody, &g) {
		return
	}
	if err := v.Reg.SetGraph(r.Context(), g, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// colorRequest is the body of PUT /api/networks/colors: host "" sets the colour for all
// hosts; color "" goes back to automatic.
type colorRequest struct {
	Network string `json:"network"`
	Color   string `json:"color"`
	Host    string `json:"host"`
}

// ColorAnswer says whether the colour is close to a protection colour (D-97).
type ColorAnswer struct {
	NearProtection bool `json:"near_protection"`
}

// PutNetworkColor is PUT /api/networks/colors (6.21, D-97).
func (v *View) PutNetworkColor(w http.ResponseWriter, r *http.Request) {
	var req colorRequest
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	if err := v.Reg.SetNetworkColor(r.Context(), req.Host, req.Network, req.Color, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, ColorAnswer{NearProtection: req.Color != "" && netview.NearProtection(strings.ToLower(req.Color))})
}

// dnsCompare orders host names like a DNS tree: by their labels from the right, so that
// the hosts of one domain stand together (D-99).
func dnsCompare(a, b string) int {
	la, lb := strings.Split(a, "."), strings.Split(b, ".")
	slices.Reverse(la)
	slices.Reverse(lb)
	return slices.Compare(la, lb)
}
