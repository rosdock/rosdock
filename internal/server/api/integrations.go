package api

import (
	"net/http"

	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// IntegrationsPage is the answer of GET /api/settings/integrations: which services rosdock
// reads the labels of (D-147), and the problem of the global file if it cannot be read (D-48).
type IntegrationsPage struct {
	rosdockyml.Integrations
	// Hosts are the hosts on which the labels of an integration are in use.
	Hosts IntegrationHosts `json:"hosts"`
	// Own counts the hosts with a switch of their own for an integration (D-158).
	Own     IntegrationHosts    `json:"own"`
	Problem *rosdockyml.Problem `json:"problem,omitempty"`
}

// IntegrationHosts counts, for an integration that is on, the hosts with containers it looks after.
type IntegrationHosts struct {
	Sablier   int `json:"sablier"`
	DNSWeaver int `json:"dnsweaver"`
}

// GetIntegrations is GET /api/settings/integrations.
func (v *View) GetIntegrations(w http.ResponseWriter, _ *http.Request) {
	cfg := v.Reg.Config()
	out := IntegrationsPage{Integrations: cfg.Integrations()}
	for _, hs := range v.Reg.Hosts() {
		own := cfg.HostIntegrations(hs.Info.Name)
		if own.Sablier != nil {
			out.Own.Sablier++
		}
		if own.DNSWeaver != nil {
			out.Own.DNSWeaver++
		}
		if hs.Objects == nil {
			continue
		}
		rh := v.RouteCache.Get(hs.Info.Name, hs.Objects, cfg)
		if len(rh.Sablier) > 0 {
			out.Hosts.Sablier++
		}
		if rh.DNS != nil {
			out.Hosts.DNSWeaver++
		}
	}
	for _, p := range cfg.Problems {
		if p.Path == rosdockyml.GlobalPath {
			out.Problem = &p
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// PutIntegrations is PUT /api/settings/integrations with both switches.
func (v *View) PutIntegrations(w http.ResponseWriter, r *http.Request) {
	// Pointers: a switch that is missing would turn an integration off unnoticed.
	var req struct {
		Sablier   *bool `json:"sablier"`
		DNSWeaver *bool `json:"dnsweaver"`
	}
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	if req.Sablier == nil || req.DNSWeaver == nil {
		httpserver.WriteError(w, http.StatusBadRequest, "http.bad_json", nil)
		return
	}
	if err := v.Reg.SetIntegrations(r.Context(), rosdockyml.Integrations{Sablier: *req.Sablier, DNSWeaver: *req.DNSWeaver}, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
