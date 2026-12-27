package api

import (
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/netplan"
	"github.com/rosdock/rosdock/internal/server/netview"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
	"github.com/rosdock/rosdock/internal/server/secretmove"
)

// The networks of a new stack (B2.4, D-189, D-95): planned into its Compose files before they
// go into the editor. Nothing is saved.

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
	out := PlanAnswer{Files: []PlanFile{}, Changes: []netplan.Note{}, Warnings: []netplan.Note{}, Connect: []string{}}
	choice := netplan.Choice{Stack: stack, Service: in.Service, Purposes: in.Purposes, StackNet: in.StackNet}
	served := in.Service == ""
	unreadable := false
	for _, f := range composeFiles(in.Files) {
		c := choice
		if served {
			c.Service = ""
		}
		res, err := netplan.Apply([]byte(f.Content), c, h)
		if errors.Is(err, netplan.ErrNoService) {
			c.Service = ""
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
