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

// Error codes of the DNS check (D-162).
const (
	// CodeDNSCheckTooSoon answers Check now within a minute of the last time.
	CodeDNSCheckTooSoon = "dns_check.too_soon"
	// CodeDNSCheckBusy answers Test while another test runs.
	CodeDNSCheckBusy = "dns_check.busy"
	// CodeDNSCheckAddress: the address to test is none rosdock asks.
	CodeDNSCheckAddress = "dns_check.address"
	// CodeDNSCheckName: the name to test is no DNS name, or the target is neither an IP address
	// nor a name; the text names both.
	CodeDNSCheckName = "dns_check.name"
)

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
	Own int `json:"own"`
	// Agents: the agents look the names up too; AgentFindings: their answers make findings
	// (D-171).
	Agents        bool `json:"agents"`
	AgentFindings bool `json:"agent_findings"`
	// Views is the state of the lookup by each agent that looks names up now; Remote counts the
	// agents that could, OwnAgent the hosts with a switch of their own for it.
	Views    []dnscheck.ViewStatus `json:"views"`
	Remote   int                   `json:"remote"`
	OwnAgent int                   `json:"own_agent"`
	Problem  *rosdockyml.Problem   `json:"problem,omitempty"`
}

// dnsCheckBody is the body of PUT /api/settings/dns-check.
type dnsCheckBody struct {
	Enabled *bool                  `json:"enabled"`
	Minutes int                    `json:"interval_minutes"`
	Servers []rosdockyml.DNSServer `json:"servers"`
	// Agents and AgentFindings stay as they are when missing (D-171).
	Agents        *bool `json:"agents"`
	AgentFindings *bool `json:"agent_findings"`
}

// GetDNSCheck is GET /api/settings/dns-check.
func (v *View) GetDNSCheck(w http.ResponseWriter, _ *http.Request) {
	cfg := v.Reg.Config()
	d := cfg.DNSCheck()
	out := DNSCheckPage{Enabled: d.Enabled, Minutes: int(d.Interval / time.Minute), Servers: d.Servers, Status: []dnscheck.Status{},
		Agents: d.Agents, AgentFindings: d.AgentFindings, Views: []dnscheck.ViewStatus{}}
	if v.DNS != nil {
		out.System = v.DNS.System()
		out.Status = append(out.Status, v.DNS.Servers()...)
		out.Views = append(out.Views, v.DNS.Views()...)
	}
	for _, hs := range v.Reg.Hosts() {
		if cfg.HostDNSCheck(hs.Info.Name) != nil {
			out.Own++
		}
	}
	for _, a := range v.Reg.Remote() {
		out.Remote++
		if cfg.HostDNSAgent(a) != nil {
			out.OwnAgent++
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
	cur := v.Reg.Config().DNSCheck()
	d := rosdockyml.DNSCheck{Enabled: *req.Enabled, Interval: time.Duration(req.Minutes) * time.Minute, Servers: req.Servers,
		Agents: cur.Agents, AgentFindings: cur.AgentFindings}
	if req.Agents != nil {
		d.Agents = *req.Agents
	}
	if req.AgentFindings != nil {
		d.AgentFindings = *req.AgentFindings
	}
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

// PutHostDNSAgent is PUT /api/hosts/{agent}/dns-check/agent: whether the agent of this host
// looks the names up, true or false for this host alone or null to follow the global switch
// (D-171). The key is needed, as for PutHostDNSCheck.
func (v *View) PutHostDNSAgent(w http.ResponseWriter, r *http.Request) {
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
	if err := v.Reg.SetHostDNSAgent(r.Context(), r.PathValue("agent"), on, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	if v.DNS != nil {
		v.DNS.Wake()
	}
	w.WriteHeader(http.StatusNoContent)
}

// PutHostDNSSkip is PUT /api/hosts/{agent}/dns-check/skip with the names of the DNS servers
// that this host leaves out; an empty list asks them all.
func (v *View) PutHostDNSSkip(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Skip []string `json:"skip"`
	}
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	if req.Skip == nil {
		httpserver.WriteError(w, http.StatusBadRequest, "http.bad_json", nil)
		return
	}
	if err := v.Reg.SetHostDNSSkip(r.Context(), r.PathValue("agent"), req.Skip, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	if v.DNS != nil {
		v.DNS.Wake()
	}
	w.WriteHeader(http.StatusNoContent)
}

// maxDNSNamesBody holds 100 names of 253 bytes with targets as long, in JSON.
const maxDNSNamesBody = 64 << 10

// PutHostDNSNames is PUT /api/hosts/{agent}/dns-check/names with where the names of the host
// lead when a record names no target, and the names it names by hand.
func (v *View) PutHostDNSNames(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Target string               `json:"target"`
		Names  []rosdockyml.DNSName `json:"names"`
	}
	if !httpserver.ReadJSON(w, r, maxDNSNamesBody, &req) {
		return
	}
	if req.Names == nil {
		httpserver.WriteError(w, http.StatusBadRequest, "http.bad_json", nil)
		return
	}
	if err := v.Reg.SetHostDNSNames(r.Context(), r.PathValue("agent"), req.Target, req.Names, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	if v.DNS != nil {
		v.DNS.Wake()
	}
	w.WriteHeader(http.StatusNoContent)
}

// dnsTestBody is the body of POST /api/settings/dns-check/test.
type dnsTestBody struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	Target  string `json:"target"`
}

// PostDNSCheckTest is POST /api/settings/dns-check/test: the button Test asks one DNS server, as
// the form names it, about one name, once; one test at a time. Nothing it finds stays.
func (v *View) PostDNSCheckTest(w http.ResponseWriter, r *http.Request) {
	var req dnsTestBody
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	if _, err := rosdockyml.ParseDNSServer(req.Address); err != nil {
		httpserver.WriteError(w, http.StatusBadRequest, CodeDNSCheckAddress, nil)
		return
	}
	if dnscheck.Skip(dnscheck.Record{Name: req.Name}) != "" || !rosdockyml.ValidDNSTarget(req.Target) {
		httpserver.WriteError(w, http.StatusBadRequest, CodeDNSCheckName, nil)
		return
	}
	if v.DNS == nil {
		httpserver.WriteJSON(w, http.StatusOK, dnscheck.Outcome{State: dnscheck.StateFailed, Code: dnscheck.CodeNoServer})
		return
	}
	out, err := v.DNS.Test(r.Context(), req.Address, req.Name, req.Target)
	if errors.Is(err, dnscheck.ErrBusy) {
		httpserver.WriteError(w, http.StatusTooManyRequests, CodeDNSCheckBusy, nil)
		return
	}
	if err != nil {
		v.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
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
