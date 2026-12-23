package api

import (
	"cmp"
	"net/http"
	"slices"

	"github.com/rosdock/rosdock/internal/server/dnscheck"
	"github.com/rosdock/rosdock/internal/server/httpserver"
)

// maxAgentProblems is the most hosts named in the summary of the agents of one domain.
const maxAgentProblems = 10

// DomainRow is one name of the page of the domains (D-186): a host name of a route, a name of
// the labels of dnsweaver or a name entered by hand at a host, with where it should lead and what
// the DNS servers and the agents answer.
type DomainRow struct {
	Host string `json:"host"`
	Site string `json:"site,omitempty"`
	// Container is the container the name counts at (D-185), "" for a name entered by hand.
	Container string `json:"container,omitempty"`
	dnscheck.Record
	// Checked: the DNS check is on for the host; without it Results and Agents are empty.
	Checked bool `json:"checked"`
	// Skip says why the name is not asked about (dnscheck.Skip*), "" if it is.
	Skip string `json:"skip,omitempty"`
	// Results are the answers of the DNS servers of the settings.
	Results []dnscheck.Result `json:"results"`
	// Agents sums up the answers of the agents that look the name up (D-171).
	Agents DomainAgents `json:"agents"`
	// Problem: a DNS server or an agent answered that it is missing or leads elsewhere.
	Problem bool `json:"problem"`

	key string // name, host and container, the last order of the sort, built once
}

// DomainAgents are the answers of the agents to one name, counted by state.
type DomainAgents struct {
	OK      int `json:"ok"`
	Missing int `json:"missing"`
	Other   int `json:"other"`
	Failed  int `json:"failed"`
	Pending int `json:"pending"`
	// Problems are the hosts of the agents that found it missing or elsewhere, at most 10.
	Problems []string `json:"problems"`
	More     bool     `json:"more,omitzero"`
}

// DomainsPage is the answer of GET /api/domains: a page of the names, whether the check is on,
// and the sites and hosts for the filters.
type DomainsPage struct {
	Page[DomainRow]
	Enabled bool     `json:"enabled"`
	Sites   []string `json:"sites"`
	Hosts   []string `json:"hosts"`
}

// Domains is GET /api/domains?q=&site=&host=&problem=true|false&sort=name|host|site&offset=&limit=
// (D-186): the names of all hosts that the DNS check asks about or would ask about, whether the
// check is on for their host or not.
func (v *View) Domains(w http.ResponseWriter, r *http.Request) {
	lq, ok := parseList(r.URL.Query(), []string{"name", "host", "site"}, "site", "host", "problem")
	problem, filtered, okFlag := lq.flag("problem")
	if !ok || !okFlag {
		httpserver.WriteError(w, http.StatusBadRequest, CodeListInvalid, nil)
		return
	}
	cfg := v.Reg.Config()
	page := DomainsPage{Enabled: cfg.DNSCheck().Enabled, Sites: slices.Clone(cfg.Sites), Hosts: []string{}}
	if page.Sites == nil {
		page.Sites = []string{}
	}
	var rows []DomainRow
	var all map[string][]dnscheck.Result // the results of every host, read once when the list is not of one host
	if v.DNS != nil && lq.filter["host"] == "" {
		all = v.DNS.OfAll()
	}
	for _, h := range v.Reg.Hosts() {
		name := h.Info.Name
		page.Hosts = append(page.Hosts, name)
		site := cfg.SiteOf[name]
		if f := lq.filter["host"]; f != "" && f != name {
			continue
		}
		if f := lq.filter["site"]; f != "" && f != site {
			continue
		}
		if v.DNSNames == nil {
			continue
		}
		checked := v.DNS != nil && cfg.DNSCheckFor(name)
		type key struct {
			container string
			rec       dnscheck.Record
		}
		results := map[key][]dnscheck.Result{}
		if checked {
			of := all[name]
			if all == nil {
				of = v.DNS.Of(name)
			}
			for _, res := range of {
				k := key{res.Container, res.Record}
				results[k] = append(results[k], res)
			}
		}
		for _, j := range v.DNSNames(name) {
			if !lq.matches(j.Name, name, j.Container) {
				continue
			}
			row := domainRow(name, site, j, checked, results[key{j.Container, j.Record}])
			if filtered && row.Problem != problem {
				continue
			}
			row.key = row.Name + "\x00" + row.Host + "\x00" + row.Container
			rows = append(rows, row)
		}
	}
	slices.Sort(page.Hosts)
	page.Page = sortPage(rows, lq, map[string]func(a, b DomainRow) int{
		"host": func(a, b DomainRow) int { return cmp.Compare(a.Host, b.Host) },
		"site": func(a, b DomainRow) int { return cmp.Or(cmp.Compare(a.Site, b.Site), cmp.Compare(a.Host, b.Host)) },
	}, func(x DomainRow) string { return x.key })
	httpserver.WriteJSON(w, http.StatusOK, page)
}

// domainRow puts the answers of one name together: those of the DNS servers as they are, those
// of the agents counted.
func domainRow(host, site string, j dnscheck.Job, checked bool, results []dnscheck.Result) DomainRow {
	row := DomainRow{Host: host, Site: site, Container: j.Container, Record: j.Record, Checked: checked,
		Skip: dnscheck.Skip(j.Record), Results: []dnscheck.Result{}, Agents: DomainAgents{Problems: []string{}}}
	bad := func(state string) bool { return state == dnscheck.StateMissing || state == dnscheck.StateOther }
	for _, res := range results {
		if res.View == "" {
			row.Results = append(row.Results, res)
			row.Problem = row.Problem || bad(res.State)
			continue
		}
		a := &row.Agents
		switch res.State {
		case dnscheck.StateOK:
			a.OK++
		case dnscheck.StateMissing:
			a.Missing++
		case dnscheck.StateOther:
			a.Other++
		case dnscheck.StateFailed:
			a.Failed++
		default:
			a.Pending++
		}
		if bad(res.State) {
			row.Problem = true
			if len(a.Problems) < maxAgentProblems {
				a.Problems = append(a.Problems, res.View)
			} else {
				a.More = true
			}
		}
	}
	slices.SortFunc(row.Results, func(a, b dnscheck.Result) int { return cmp.Compare(a.Server, b.Server) })
	slices.Sort(row.Agents.Problems)
	return row
}
