package api

import (
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/export"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/routes"
	"github.com/rosdock/rosdock/internal/server/tasks"
	"github.com/rosdock/rosdock/internal/server/updates"
)

// CodeExportInvalid is the error of a request for an export that cannot be made.
const CodeExportInvalid = "export.invalid"

// Formats of an export and how pictures of several hosts are made (D-140).
const (
	FormatJSON = "json"
	FormatSVG  = "svg"
	FormatPNG  = "png"
	// The findings as a report to read and as a table, made by the browser (D-146).
	FormatMarkdown = "md"
	FormatCSV      = "csv"
	// The table of the hosts, made by the browser.
	FormatHostsCSV = "hosts_csv"

	PicturesOne  = "one"  // one picture, the hosts one below the other
	PicturesEach = "each" // one picture per host, in a ZIP file
)

// maxExportBody bounds the request: the names of 1000 hosts fit many times.
const maxExportBody = 1 << 20

// ExportAPI is POST /api/export (6.17, D-140).
type ExportAPI struct {
	Tasks      *tasks.Service // nil: no tasks in the export
	Reg        *agents.Registry
	RouteCache *routes.Cache
	Findings   *findings.Service // nil: no findings
	Updates    *updates.Service  // nil: no counts of updates
	Audit      *audit.Log
	Log        *slog.Logger
	Now        func() time.Time // nil: time.Now
}

// ExportRequest is the body of POST /api/export.
type ExportRequest struct {
	Scope      string   `json:"scope"` // host, selection or all
	Hosts      []string `json:"hosts"` // one for host, at least one for selection, none for all
	Format     string   `json:"format"`
	Anonymized bool     `json:"anonymized"`
	// StackNames keeps the real stack names in an anonymised export (D-140).
	StackNames bool `json:"stack_names"`
	// Pictures: one or each, for SVG and PNG of more than one host.
	Pictures string `json:"pictures,omitempty"`
}

func (q *ExportRequest) valid() bool {
	switch q.Format {
	case FormatJSON, FormatMarkdown, FormatCSV, FormatHostsCSV:
		if q.Pictures != "" {
			return false
		}
	case FormatSVG, FormatPNG:
		if q.Pictures != PicturesOne && q.Pictures != PicturesEach {
			return false
		}
	default:
		return false
	}
	// A plain export (not anonymised) is a choice of the dialog and shows every real name, so
	// it must say stack_names: true; false there would promise what it does not do.
	if !q.Anonymized && !q.StackNames {
		return false
	}
	switch q.Scope {
	case export.ScopeHost:
		return len(q.Hosts) == 1
	case export.ScopeSelection:
		return len(q.Hosts) > 0 && !slices.Contains(q.Hosts, "")
	case export.ScopeAll:
		return len(q.Hosts) == 0
	}
	return false
}

// Export builds the data set of the chosen hosts, anonymised if asked, and writes the export
// to the audit log. Without the entry there is no export (6.17). The browser makes the file.
func (x *ExportAPI) Export(w http.ResponseWriter, r *http.Request) {
	var q ExportRequest
	if !httpserver.ReadJSON(w, r, maxExportBody, &q) {
		return
	}
	if !q.valid() {
		httpserver.WriteError(w, http.StatusBadRequest, CodeExportInvalid, nil)
		return
	}
	var hosts []agents.HostState
	if q.Scope == export.ScopeAll {
		hosts = x.Reg.Hosts()
	} else {
		seen := map[string]bool{}
		for _, name := range q.Hosts {
			if seen[name] {
				continue
			}
			seen[name] = true
			hs, err := x.Reg.Host(name)
			if err != nil {
				httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
				return
			}
			hosts = append(hosts, hs)
		}
	}
	slices.SortFunc(hosts, func(a, b agents.HostState) int { return dnsCompare(a.Info.Name, b.Info.Name) })

	cfg := x.Reg.Config()
	now := time.Now
	if x.Now != nil {
		now = x.Now
	}
	in := export.Input{Scope: q.Scope, Now: now(), Config: cfg}
	for _, hs := range x.Reg.Hosts() {
		if hs.Info.Own {
			in.Instance = hs.Info.Name
		}
	}
	for _, hs := range hosts {
		h := export.HostInput{Name: hs.Info.Name, Site: hs.Info.Site, Collected: hs.Info.Collected, Objects: hs.Objects,
			Reach: string(hs.Info.Reach), Muted: hs.Info.Muted != nil && hs.Info.Muted.Active(in.Now), Own: hs.Info.Own,
			Routes: x.RouteCache.Get(hs.Info.Name, hs.Objects, cfg)}
		if m := hs.Info.Machine; m != nil {
			h.Machine = &export.Machine{Name: m.Name, Kind: m.Kind, VMID: m.VMID}
		}
		if x.Updates != nil && hs.Objects != nil {
			n := updates.Count(x.Updates.Statuses(HostImages(hs), cfg))
			h.Updates = &export.Updates{Update: n.Update + n.Moved, Newer: n.Newer}
		}
		if x.Findings != nil {
			h.Findings = x.Findings.Of(hs.Info.Name)
		}
		in.Hosts = append(in.Hosts, h)
	}
	if x.Findings != nil && q.Scope == export.ScopeAll {
		in.Findings = x.Findings.Of("") // of the settings, which belong to no host
	}
	if x.Tasks != nil && !q.Anonymized {
		all, err := x.Tasks.All(r.Context())
		if err != nil {
			x.Log.Error("an export was refused: the tasks could not be read; check the repository", logx.KeyArea, "export", "err", err)
			httpserver.WriteError(w, http.StatusInternalServerError, codeInternal, nil)
			return
		}
		in.Tasks = tasksOf(all, q.Scope, in.Hosts)
	}

	entry := audit.Entry{Level: audit.Info, Code: audit.ExportCreated, Actor: actorOf(r), Result: audit.OK, Params: map[string]string{
		"scope": q.Scope, "hosts": strconv.Itoa(len(hosts)), "format": q.Format, "anonymized": strconv.FormatBool(q.Anonymized),
		"stack_names": strconv.FormatBool(q.StackNames || !q.Anonymized), "pictures": q.Pictures,
	}}
	if q.Scope == export.ScopeHost {
		entry.Agent = hosts[0].Info.Name
	}
	if err := x.Audit.Record(r.Context(), entry); err != nil {
		x.Log.Error("an export was refused: the audit log could not be written; check the data directory", logx.KeyArea, "export", "err", err)
		httpserver.WriteError(w, http.StatusInternalServerError, codeInternal, nil)
		return
	}
	e := export.Make(in, export.Options{Anonymize: q.Anonymized, StackNames: q.StackNames}, export.Random())
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, e)
}

// tasksOf returns the tasks of an export (6.26): all with scope all, else those linked to one of
// its hosts.
func tasksOf(all []*tasks.Task, scope string, hosts []export.HostInput) []*tasks.Task {
	if scope == export.ScopeAll {
		return all
	}
	in := map[string]bool{}
	for _, h := range hosts {
		in[h.Name] = true
	}
	var out []*tasks.Task
	for _, t := range all {
		for _, l := range t.Links {
			if in[l.Host] || (l.Finding != nil && in[l.Finding.Host]) {
				out = append(out, t)
				break
			}
		}
	}
	return out
}
