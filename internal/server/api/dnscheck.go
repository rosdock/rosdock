package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/rosdock/rosdock/internal/server/dnscheck"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// CodeDNSCheckTooSoon answers Check now within a minute of the last time (D-162).
const CodeDNSCheckTooSoon = "dns_check.too_soon"

// DNSCheckPage is the answer of GET /api/settings/dns-check (D-162).
type DNSCheckPage struct {
	Enabled bool                   `json:"enabled"`
	Minutes int                    `json:"interval_minutes"`
	Servers []rosdockyml.DNSServer `json:"servers"`
	// System is the DNS server of the system that the server runs on, as host:port; "" if
	// none is named.
	System string `json:"system"`
	// Status is the state of each DNS server; empty while the check is off everywhere.
	Status []dnscheck.Status `json:"status"`
	// Own counts the hosts with a switch of their own.
	Own     int                 `json:"own"`
	Problem *rosdockyml.Problem `json:"problem,omitempty"`
}

// dnsCheckBody is the body of PUT /api/settings/dns-check.
type dnsCheckBody struct {
	Enabled *bool                  `json:"enabled"`
	Minutes int                    `json:"interval_minutes"`
	Servers []rosdockyml.DNSServer `json:"servers"`
}

// GetDNSCheck is GET /api/settings/dns-check.
func (v *View) GetDNSCheck(w http.ResponseWriter, _ *http.Request) {
	cfg := v.Reg.Config()
	d := cfg.DNSCheck()
	out := DNSCheckPage{Enabled: d.Enabled, Minutes: int(d.Interval / time.Minute), Servers: d.Servers, Status: []dnscheck.Status{}}
	if v.DNS != nil {
		out.System = v.DNS.System()
		out.Status = append(out.Status, v.DNS.Servers()...)
	}
	for _, hs := range v.Reg.Hosts() {
		if cfg.HostDNSCheck(hs.Info.Name) != nil {
			out.Own++
		}
	}
	for _, p := range cfg.Problems {
		if p.Path == rosdockyml.GlobalPath {
			out.Problem = &p
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// PutDNSCheck is PUT /api/settings/dns-check with the switch, the interval in minutes and the
// DNS servers.
func (v *View) PutDNSCheck(w http.ResponseWriter, r *http.Request) {
	var req dnsCheckBody
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	if req.Enabled == nil || req.Servers == nil {
		httpserver.WriteError(w, http.StatusBadRequest, "http.bad_json", nil)
		return
	}
	d := rosdockyml.DNSCheck{Enabled: *req.Enabled, Interval: time.Duration(req.Minutes) * time.Minute, Servers: req.Servers}
	if err := v.Reg.SetDNSCheck(r.Context(), d, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	if v.DNS != nil {
		v.DNS.Wake()
	}
	w.WriteHeader(http.StatusNoContent)
}

// PutHostDNSCheck is PUT /api/hosts/{agent}/dns-check: true or false for this host alone, or
// null to follow the global switch. The key is needed: missing, it would fall back unnoticed.
func (v *View) PutHostDNSCheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled json.RawMessage `json:"enabled"`
	}
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	var on *bool
	if req.Enabled == nil || json.Unmarshal(req.Enabled, &on) != nil {
		httpserver.WriteError(w, http.StatusBadRequest, "http.bad_json", nil)
		return
	}
	if err := v.Reg.SetHostDNSCheck(r.Context(), r.PathValue("agent"), on, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	if v.DNS != nil {
		v.DNS.Wake()
	}
	w.WriteHeader(http.StatusNoContent)
}

// PostDNSCheckNow is POST /api/settings/dns-check/now: every name is asked again at once, at
// most once a minute.
func (v *View) PostDNSCheckNow(w http.ResponseWriter, _ *http.Request) {
	if v.DNS == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := v.DNS.Now(); errors.Is(err, dnscheck.ErrTooSoon) {
		httpserver.WriteError(w, http.StatusTooManyRequests, CodeDNSCheckTooSoon, nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
