package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/updates"
)

// NoSite is the value of the filter site for hosts without a site.
const NoSite = "-"

// SiteCard is a site with its numbers (prompt 9, D-99). Name "" holds the hosts without site.
type SiteCard struct {
	Name          string `json:"name"`
	Hosts         int    `json:"hosts"`
	Unreachable   int    `json:"unreachable"`    // agents not reachable and not muted
	DockerMissing int    `json:"docker_missing"` // hosts whose Docker does not answer
	Muted         int    `json:"muted"`
	Waiting       int    `json:"waiting"` // agents created but never connected: no problem (D-110)
	Containers    int    `json:"containers"`
	Running       int    `json:"running"`
	Machines      int    `json:"machines"`
	Errors        int    `json:"errors"`   // findings with level error of its hosts, not hidden (D-94, D-122)
	Updates       int    `json:"updates"`  // containers with a new image under their tag (D-85, D-129)
	Upgrades      int    `json:"upgrades"` // containers with a higher tag
}

func (c SiteCard) problems() int { return c.Unreachable + c.DockerMissing }

// Overview is the answer of GET /api/overview.
type Overview struct {
	Sites       []SiteCard        `json:"sites"`                  // problems first
	WithoutSite *SiteCard         `json:"without_site,omitempty"` // hosts without site, if any
	Machines    int               `json:"machines"`
	Notes       []rosdockyml.Note `json:"notes"` // contradictions of the settings (D-94)
}

func (v *View) cards(now time.Time) (map[string]*SiteCard, *rosdockyml.Config) {
	cfg := v.Reg.Config()
	cards := map[string]*SiteCard{}
	card := func(site string) *SiteCard {
		c := cards[site]
		if c == nil {
			c = &SiteCard{Name: site}
			cards[site] = c
		}
		return c
	}
	for _, s := range cfg.Sites {
		card(s)
	}
	for _, m := range cfg.Machines {
		card(m.Site).Machines++
	}
	for _, hs := range v.Reg.Hosts() {
		c := card(hs.Info.Site)
		c.Hosts++
		switch rank(hs.Info, now) {
		case 0:
			c.Unreachable++
		case 1:
			c.DockerMissing++
		}
		if hs.Info.Muted != nil && hs.Info.Muted.Active(now) {
			c.Muted++
		}
		if hs.Info.Reach == agents.Never {
			c.Waiting++
		}
		n := containerCounts(hs.Objects)
		c.Containers += n.Containers
		c.Running += n.Running
		if v.Findings != nil {
			c.Errors += findings.CountOf(v.Findings.Of(hs.Info.Name)).Errors
		}
		if v.Updates != nil {
			n := updates.Count(v.Updates.Statuses(HostImages(hs), cfg))
			c.Updates += n.Update + n.Moved
			c.Upgrades += n.Newer
		}
	}
	return cards, cfg
}

func sortCards(list []SiteCard) {
	slices.SortFunc(list, func(a, b SiteCard) int {
		return cmp.Or(cmp.Compare(b.problems(), a.problems()), cmp.Compare(b.Errors, a.Errors), cmp.Compare(a.Name, b.Name))
	})
}

// Overview is GET /api/overview: one card per site, problems first (prompt 9, D-99).
func (v *View) Overview(w http.ResponseWriter, _ *http.Request) {
	cards, cfg := v.cards(time.Now())
	out := Overview{Sites: []SiteCard{}, Machines: len(cfg.Machines), Notes: cfg.Notes}
	if out.Notes == nil {
		out.Notes = []rosdockyml.Note{}
	}
	for name, c := range cards {
		if name == "" {
			if c.Hosts > 0 || c.Machines > 0 {
				out.WithoutSite = c
			}
			continue
		}
		out.Sites = append(out.Sites, *c)
	}
	sortCards(out.Sites)
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// Sites is GET /api/sites: the cards of all sites.
func (v *View) Sites(w http.ResponseWriter, _ *http.Request) {
	cards, _ := v.cards(time.Now())
	out := []SiteCard{}
	for name, c := range cards {
		if name != "" {
			out = append(out, *c)
		}
	}
	sortCards(out)
	httpserver.WriteJSON(w, http.StatusOK, Page[SiteCard]{Items: out, Total: len(out)})
}

// SitePage is the answer of GET /api/sites/{site}; its hosts come from /api/hosts?site=.
type SitePage struct {
	SiteCard
	Timezone string            `json:"timezone,omitempty"`
	Machines []MachineRow      `json:"machines"`
	Notes    []rosdockyml.Note `json:"notes"`
	Routes   *RouteLevels      `json:"routes,omitempty"` // the route settings of a named site (D-117)
	// Thresholds are the thresholds of the metrics of a named site (D-174, step 6b).
	Thresholds *ThresholdLevels `json:"thresholds,omitempty"`
}

// Site is GET /api/sites/{site}; the site "-" holds the hosts and machines without site.
func (v *View) Site(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("site")
	site := name
	if name == NoSite {
		site = ""
	}
	cards, cfg := v.cards(time.Now())
	c, ok := cards[site]
	if !ok || (site != "" && !rosdockyml.SitePattern.MatchString(site)) {
		httpserver.WriteError(w, http.StatusNotFound, CodeSiteNotFound, nil)
		return
	}
	out := SitePage{SiteCard: *c, Timezone: cfg.SiteTimezone(site), Machines: []MachineRow{}, Notes: []rosdockyml.Note{}}
	if site != "" {
		l := levelsOf(cfg, site, "")
		out.Routes = &l
		tl := thresholdLevelsOf(cfg, site, "")
		out.Thresholds = &tl
	}
	hosts := v.Reg.Hosts()
	for _, m := range cfg.Machines {
		if m.Site == site {
			out.Machines = append(out.Machines, machineRow(m, hosts, time.Now()))
		}
	}
	slices.SortFunc(out.Machines, func(a, b MachineRow) int { return cmp.Compare(a.Name, b.Name) })
	for _, n := range cfg.Notes {
		// Only notes that name a site: for the page without site, site is "", and a note
		// without the key would match it too (A4.2 review).
		if s, ok := n.Params["site"]; ok && s == site {
			out.Notes = append(out.Notes, n)
		} else if s, ok := n.Params["machine_site"]; ok && s == site {
			out.Notes = append(out.Notes, n)
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// MachineRow is a machine with its guests (prompt 6.24): the hosts that name it, and the
// guests entered without rosdock, joined by VMID.
type MachineRow struct {
	Name   string     `json:"name"`
	Site   string     `json:"site,omitempty"`
	Guests []GuestRow `json:"guests"`
	// Hosts and Unreachable count the guests with rosdock.
	Hosts       int `json:"hosts"`
	Unreachable int `json:"unreachable"`
}

// GuestRow is a guest of a machine.
type GuestRow struct {
	Name string `json:"name"` // the host, or the name entered
	Kind string `json:"kind,omitempty"`
	VMID int    `json:"vmid,omitempty"`
	// Host is set for a guest with rosdock; Entered is the name entered for the same VMID.
	Host    bool         `json:"host"`
	Entered string       `json:"entered,omitempty"`
	Reach   agents.Reach `json:"reach,omitempty"`
	Muted   bool         `json:"muted,omitzero"`
	Own     bool         `json:"own,omitzero"`
	Since   time.Time    `json:"since,omitzero"`
}

func machineRow(m rosdockyml.Machine, hosts []agents.HostState, now time.Time) MachineRow {
	row := MachineRow{Name: m.Name, Site: m.Site, Guests: []GuestRow{}}
	byID := map[int]int{} // vmid → index in Guests
	for _, hs := range hosts {
		am := hs.Info.Machine
		if am == nil || am.Name != m.Name {
			continue
		}
		g := GuestRow{Name: hs.Info.Name, Kind: am.Kind, VMID: am.VMID, Host: true, Reach: hs.Info.Reach, Own: hs.Info.Own, Since: hs.Info.Since,
			Muted: hs.Info.Muted != nil && hs.Info.Muted.Active(now)}
		row.Hosts++
		if rank(hs.Info, now) == 0 {
			row.Unreachable++
		}
		if am.VMID != 0 {
			byID[am.VMID] = len(row.Guests)
		}
		row.Guests = append(row.Guests, g)
	}
	for _, e := range m.Guests {
		if i, ok := byID[e.VMID]; ok && e.VMID != 0 {
			row.Guests[i].Entered = e.Name
			if row.Guests[i].Kind == "" {
				row.Guests[i].Kind = e.Kind
			}
			continue
		}
		row.Guests = append(row.Guests, GuestRow{Name: e.Name, Kind: e.Kind, VMID: e.VMID})
	}
	slices.SortFunc(row.Guests, func(a, b GuestRow) int {
		return cmp.Or(cmp.Compare(noID(a.VMID), noID(b.VMID)), cmp.Compare(a.VMID, b.VMID), cmp.Compare(a.Name, b.Name))
	})
	return row
}

// noID sorts guests without a VMID last.
func noID(id int) int {
	if id == 0 {
		return 1
	}
	return 0
}

// Machines is GET /api/machines?q=&site=&sort=name|site|guests.
func (v *View) Machines(w http.ResponseWriter, r *http.Request) {
	lq, ok := parseList(r.URL.Query(), []string{"name", "site", "guests"}, "site")
	if !ok {
		httpserver.WriteError(w, http.StatusBadRequest, CodeListInvalid, nil)
		return
	}
	cfg, hosts, now := v.Reg.Config(), v.Reg.Hosts(), time.Now()
	var rows []MachineRow
	for _, m := range cfg.Machines {
		if !lq.matches(m.Name) || (lq.filter["site"] != "" && siteFilter(lq.filter["site"]) != m.Site) {
			continue
		}
		rows = append(rows, machineRow(m, hosts, now))
	}
	writePage(w, sortPage(rows, lq, map[string]func(a, b MachineRow) int{
		"site":   func(a, b MachineRow) int { return cmp.Compare(a.Site, b.Site) },
		"guests": func(a, b MachineRow) int { return cmp.Compare(len(a.Guests), len(b.Guests)) },
	}, func(x MachineRow) string { return x.Name }))
}

func siteFilter(s string) string {
	if s == NoSite {
		return ""
	}
	return s
}

// MachinePage is the answer of GET /api/machines/{machine}: the machine and what is written.
type MachinePage struct {
	MachineRow
	Settings rosdockyml.MachineSettings `json:"settings"`
	Notes    []rosdockyml.Note          `json:"notes"`
}

// Machine is GET /api/machines/{machine}.
func (v *View) Machine(w http.ResponseWriter, r *http.Request) {
	cfg := v.Reg.Config()
	m, ok := cfg.Machines[r.PathValue("machine")]
	if !ok {
		httpserver.WriteError(w, http.StatusNotFound, CodeMachineNotFound, nil)
		return
	}
	out := MachinePage{MachineRow: machineRow(m, v.Reg.Hosts(), time.Now()), Settings: rosdockyml.MachineSettings{Site: m.Site, Guests: m.Guests},
		Notes: []rosdockyml.Note{}}
	if out.Settings.Guests == nil {
		out.Settings.Guests = []rosdockyml.Guest{}
	}
	for _, n := range cfg.Notes {
		if n.Params["machine"] == m.Name {
			out.Notes = append(out.Notes, n)
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// PutMachine is PUT /api/machines/{machine}: create or change (D-98).
func (v *View) PutMachine(w http.ResponseWriter, r *http.Request) {
	var s rosdockyml.MachineSettings
	if !httpserver.ReadJSON(w, r, maxSettingsBody, &s) {
		return
	}
	if err := v.Reg.SetMachine(r.Context(), r.PathValue("machine"), s, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DeleteMachine is DELETE /api/machines/{machine}; refused while agents point to it (D-98).
func (v *View) DeleteMachine(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("machine")
	err := v.Reg.DeleteMachine(r.Context(), name, actorOf(r))
	switch {
	case errors.Is(err, agents.ErrNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeMachineNotFound, nil)
	case errors.Is(err, agents.ErrMachineInUse):
		httpserver.WriteError(w, http.StatusConflict, CodeMachineInUse,
			map[string]string{"agents": strings.Join(v.Reg.Config().AgentsOfMachine(name), ", ")})
	case err != nil:
		v.fail(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// PutHostMachine is PUT /api/hosts/{agent}/machine (6.24, D-98).
func (v *View) PutHostMachine(w http.ResponseWriter, r *http.Request) {
	var m rosdockyml.AgentMachine
	if !httpserver.ReadJSON(w, r, maxBody, &m) {
		return
	}
	if err := v.Reg.SetHostMachine(r.Context(), r.PathValue("agent"), m, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DeleteHostMachine is DELETE /api/hosts/{agent}/machine.
func (v *View) DeleteHostMachine(w http.ResponseWriter, r *http.Request) {
	if err := v.Reg.ClearHostMachine(r.Context(), r.PathValue("agent"), actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PutHostAccess is PUT /api/hosts/{agent}/access (D-145): the ssh address, the link and the
// command of one's own for updates by hand; what is empty is removed.
func (v *View) PutHostAccess(w http.ResponseWriter, r *http.Request) {
	var a rosdockyml.Access
	if !httpserver.ReadJSON(w, r, maxBody, &a) {
		return
	}
	switch err := v.Reg.SetHostAccess(r.Context(), r.PathValue("agent"), a, actorOf(r)); {
	case errors.Is(err, rosdockyml.ErrSSH):
		httpserver.WriteError(w, http.StatusBadRequest, CodeHostSSH, nil)
	case errors.Is(err, rosdockyml.ErrAccessURL):
		httpserver.WriteError(w, http.StatusBadRequest, CodeHostURL, nil)
	case errors.Is(err, rosdockyml.ErrAccessCommand):
		httpserver.WriteError(w, http.StatusBadRequest, CodeHostCommand, nil)
	case err != nil:
		v.fail(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// PutHostIntegrations is PUT /api/hosts/{agent}/integrations (D-158): for each integration
// true or false for this host alone, or null to follow the global switch. Both keys are needed:
// a switch that is missing would fall back to the global one unnoticed.
func (v *View) PutHostIntegrations(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Sablier   json.RawMessage `json:"sablier"`
		DNSWeaver json.RawMessage `json:"dnsweaver"`
	}
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	var o rosdockyml.IntegrationOverrides
	for _, f := range []struct {
		raw json.RawMessage
		to  **bool
	}{{req.Sablier, &o.Sablier}, {req.DNSWeaver, &o.DNSWeaver}} {
		if f.raw == nil || json.Unmarshal(f.raw, f.to) != nil {
			httpserver.WriteError(w, http.StatusBadRequest, "http.bad_json", nil)
			return
		}
	}
	if err := v.Reg.SetHostIntegrations(r.Context(), r.PathValue("agent"), o, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// siteRequest is the body of PUT /api/hosts/{agent}/site.
type siteRequest struct {
	Site string `json:"site"`
}

// PutHostSite is PUT /api/hosts/{agent}/site (D-93).
func (v *View) PutHostSite(w http.ResponseWriter, r *http.Request) {
	var req siteRequest
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	if req.Site == "" {
		httpserver.WriteError(w, http.StatusBadRequest, CodeSettingsInvalid, map[string]string{"message": "site: required; DELETE removes it"})
		return
	}
	if err := v.Reg.SetHostSite(r.Context(), r.PathValue("agent"), req.Site, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DeleteHostSite is DELETE /api/hosts/{agent}/site.
func (v *View) DeleteHostSite(w http.ResponseWriter, r *http.Request) {
	if err := v.Reg.SetHostSite(r.Context(), r.PathValue("agent"), "", actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
