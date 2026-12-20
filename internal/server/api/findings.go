package api

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Error codes of the findings, translated by the UI.
const (
	CodeFindingNotFound    = "finding.not_found"
	CodeFindingNotHideable = "finding.not_hideable"   // a finding of a host or of the settings: fix it instead
	CodeFindingHidden      = "finding.already_hidden" // params: by
	CodeFindingElsewhere   = "finding.hidden_elsewhere"
)

// FindingCodes lists the codes, for the test of the translations.
var FindingCodes = []string{CodeFindingNotFound, CodeFindingNotHideable, CodeFindingHidden, CodeFindingElsewhere}

// maxFindingRows bounds a list of the findings page; the filters narrow it.
const maxFindingRows = 2000

// Findings are the endpoints of the findings (stage A4.3.2, D-118, D-122).
type Findings struct {
	Svc *findings.Service
	Reg *agents.Registry
	Log *slog.Logger
}

// FindingRow is a finding with the site of its host.
type FindingRow struct {
	findings.Finding
	Site string `json:"site,omitempty"`
}

// FindingsPage is the answer of GET /api/findings and GET /api/hosts/{agent}/findings: the
// findings shown, errors first, and the hidden ones as a list of their own.
type FindingsPage struct {
	Findings []FindingRow    `json:"findings"`
	Hidden   []FindingRow    `json:"hidden"`
	Counts   findings.Counts `json:"counts"`
	// Truncated: more findings match than the page lists; the filters narrow them.
	Truncated bool `json:"truncated,omitzero"`
	// Hosts, Sites and Codes are the values of the filters: those with findings.
	Hosts []string `json:"hosts"`
	Sites []string `json:"sites"`
	Codes []string `json:"codes"`
}

// page builds a page from findings that match keep.
func (f *Findings) page(all []findings.Finding, keep func(findings.Finding, string) bool) FindingsPage {
	cfg := f.Reg.Config()
	out := FindingsPage{Findings: []FindingRow{}, Hidden: []FindingRow{}, Hosts: []string{}, Sites: []string{}, Codes: []string{}}
	var kept []findings.Finding
	for _, x := range all {
		site := cfg.SiteOf[x.Agent]
		if x.Agent != "" && !slices.Contains(out.Hosts, x.Agent) {
			out.Hosts = append(out.Hosts, x.Agent)
		}
		if site != "" && !slices.Contains(out.Sites, site) {
			out.Sites = append(out.Sites, site)
		}
		if !slices.Contains(out.Codes, x.Code) {
			out.Codes = append(out.Codes, x.Code)
		}
		if !keep(x, site) {
			continue
		}
		kept = append(kept, x)
		row := FindingRow{Finding: x, Site: site}
		list := &out.Findings
		if x.Hidden != nil {
			list = &out.Hidden
		}
		if len(*list) < maxFindingRows {
			*list = append(*list, row)
		} else {
			out.Truncated = true
		}
	}
	out.Counts = findings.CountOf(kept)
	sort.Strings(out.Hosts)
	sort.Strings(out.Sites)
	sort.Strings(out.Codes)
	return out
}

// List is GET /api/findings: the findings of all hosts and of the settings, filtered by
// ?host=, ?site=, ?level= and ?code= (D-122). A filter by host or site leaves out the
// findings of the settings, which belong to no host. ?code= takes several codes separated by
// commas, and a group such as socket.* for all codes that start with socket. (D-159).
func (f *Findings) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	host, site, level := q.Get("host"), q.Get("site"), q.Get("level")
	codes := codeFilter(q.Get("code"))
	httpserver.WriteJSON(w, http.StatusOK, f.page(f.Svc.All(), func(x findings.Finding, s string) bool {
		return (host == "" || x.Agent == host) && (site == "" || s == site) && (level == "" || x.Level == level) &&
			(codes == nil || codes(x.Code))
	}))
}

// maxCodeFilters bounds the codes of one filter.
const maxCodeFilters = 32

// codeFilter reads ?code=: codes separated by commas, each a code or a group ending in ".*".
// It returns nil without a filter; an empty part is ignored, and more than maxCodeFilters
// parts keep the first ones.
func codeFilter(v string) func(string) bool {
	var exact []string
	var groups []string
	for p := range strings.SplitSeq(v, ",") {
		if p = strings.TrimSpace(p); p == "" || len(exact)+len(groups) >= maxCodeFilters {
			continue
		}
		if g, ok := strings.CutSuffix(p, "*"); ok && strings.HasSuffix(g, ".") {
			groups = append(groups, g)
			continue
		}
		exact = append(exact, p)
	}
	if exact == nil && groups == nil {
		return nil
	}
	return func(code string) bool {
		if slices.Contains(exact, code) {
			return true
		}
		for _, g := range groups {
			if strings.HasPrefix(code, g) {
				return true
			}
		}
		return false
	}
}

// Host is GET /api/hosts/{agent}/findings: the findings of one host.
func (f *Findings) Host(w http.ResponseWriter, r *http.Request) {
	hs, err := f.Reg.Host(r.PathValue("agent"))
	if err != nil {
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, f.page(f.Svc.Of(hs.Info.Name), func(findings.Finding, string) bool { return true }))
}

// findingRequest names a finding of a host, and for hiding the reason.
type findingRequest struct {
	Code   string `json:"code"`
	Kind   string `json:"kind"`
	Object string `json:"object"`
	Reason string `json:"reason"`
}

// target returns what to write into the file of the host for a finding: a network, a volume or
// the container of a container or route finding.
func target(x findings.Finding) (kind, name string, ok bool) {
	if k, ok := findings.IgnoreKind(x.Kind); ok {
		return k, x.Object, true
	}
	if c := x.Container(); c != "" {
		return rosdockyml.IgnoreContainer, c, true
	}
	return "", "", false
}

// lookup reads the request and finds the current finding of the host it names.
func (f *Findings) lookup(w http.ResponseWriter, r *http.Request) (findingRequest, findings.Finding, bool) {
	var req findingRequest
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return req, findings.Finding{}, false
	}
	hs, err := f.Reg.Host(r.PathValue("agent"))
	if err != nil {
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
		return req, findings.Finding{}, false
	}
	x, ok := f.Svc.Get(findings.Key{Agent: hs.Info.Name, Code: req.Code, Kind: req.Kind, Object: req.Object})
	if !ok {
		httpserver.WriteError(w, http.StatusNotFound, CodeFindingNotFound, nil)
		return req, findings.Finding{}, false
	}
	return req, x, true
}

// Hide is POST /api/hosts/{agent}/findings/hide: writes the finding with a reason into
// ignore of the host's file (D-118), a commit and an audit entry. It works without a
// deployment.
func (f *Findings) Hide(w http.ResponseWriter, r *http.Request) {
	req, x, ok := f.lookup(w, r)
	if !ok {
		return
	}
	kind, name, ok := target(x)
	if !ok {
		httpserver.WriteError(w, http.StatusConflict, CodeFindingNotHideable, nil)
		return
	}
	if x.Hidden != nil {
		httpserver.WriteError(w, http.StatusConflict, CodeFindingHidden, map[string]string{"by": x.Hidden.By})
		return
	}
	if err := f.Reg.HideFinding(r.Context(), x.Agent, kind, name, x.Code, req.Reason, actorOf(r)); err != nil {
		f.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Show is POST /api/hosts/{agent}/findings/show: removes the finding from ignore of the
// host's file. A finding hidden by a label or in the global file is changed there.
func (f *Findings) Show(w http.ResponseWriter, r *http.Request) {
	_, x, ok := f.lookup(w, r)
	if !ok {
		return
	}
	kind, name, ok := target(x)
	if !ok || x.Hidden == nil || x.Hidden.By != findings.HiddenByAgent {
		httpserver.WriteError(w, http.StatusConflict, CodeFindingElsewhere, nil)
		return
	}
	if err := f.Reg.ShowFinding(r.Context(), x.Agent, kind, name, x.Code, actorOf(r)); err != nil {
		if errors.Is(err, rosdockyml.ErrNotHidden) {
			httpserver.WriteError(w, http.StatusConflict, CodeFindingElsewhere, nil)
			return
		}
		f.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (f *Findings) fail(w http.ResponseWriter, err error) {
	(&View{Reg: f.Reg, Log: f.Log}).fail(w, err)
}
