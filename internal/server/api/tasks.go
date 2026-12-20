package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/stacks"
	"github.com/rosdock/rosdock/internal/server/tasks"
)

// Error codes of the tasks (6.26), translated by the UI.
const (
	CodeTaskNotFound = "task.not_found"
	CodeTaskConflict = "task.conflict" // the task changed since the page read it
	CodeTaskTooMany  = "task.too_many" // params: max
	CodeTaskInvalid  = "task.invalid"  // params: message (English, names the field)
	CodeTaskNoRepeat = "task.no_repeat"
)

// maxTaskBody bounds a request: a text of 10 KB, written as JSON, and the fields.
const maxTaskBody = 64 << 10

// TasksAPI serves the tasks (6.26, D-105, D-160).
type TasksAPI struct {
	Svc      *tasks.Service
	Reg      *agents.Registry
	Findings *findings.Service // nil: links to findings are never "no longer found"
	Stacks   *stacks.Cache
	Log      *slog.Logger
}

// TaskRow is a task with the links whose object is gone (by index).
type TaskRow struct {
	*tasks.Task
	Gone []int `json:"gone"`
}

// TasksPage is the answer of GET /api/tasks: every task without its text.
type TasksPage struct {
	Tasks    []TaskRow       `json:"tasks"`
	Problems []tasks.Problem `json:"problems"`
	Today    string          `json:"today"`
	Max      int             `json:"max"`
}

// TaskInput is what the UI sends to create or change a task.
type TaskInput struct {
	tasks.Fields
	Body    string `json:"body"`
	Version string `json:"version"` // to change: the version the page read
	From    string `json:"from"`    // to create: "finding" for the button at a finding
}

// TaskAction is the body of done, next, check and delete.
type TaskAction struct {
	Version string `json:"version"`
	Done    bool   `json:"done"`
	Line    int    `json:"line"`
	Want    bool   `json:"want"` // the state of the check box the page showed
	Checked bool   `json:"checked"`
}

// List is GET /api/tasks.
func (x *TasksAPI) List(w http.ResponseWriter, r *http.Request) {
	l, err := x.Svc.List(r.Context())
	if err != nil {
		x.fail(w, err)
		return
	}
	g := x.gone(r.Context())
	page := TasksPage{Tasks: make([]TaskRow, 0, len(l.Tasks)), Problems: l.Problems, Today: l.Today, Max: tasks.MaxTasks}
	for _, t := range l.Tasks {
		page.Tasks = append(page.Tasks, TaskRow{Task: t, Gone: g.of(t)})
	}
	httpserver.WriteJSON(w, http.StatusOK, page)
}

// Get is GET /api/tasks/{id}: one task with its text.
func (x *TasksAPI) Get(w http.ResponseWriter, r *http.Request) {
	t, err := x.Svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		x.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, TaskRow{Task: t, Gone: x.gone(r.Context()).of(t)})
}

// Create is POST /api/tasks.
func (x *TasksAPI) Create(w http.ResponseWriter, r *http.Request) {
	var in TaskInput
	if !httpserver.ReadJSON(w, r, maxTaskBody, &in) {
		return
	}
	id, err := x.Svc.Create(r.Context(), in.Fields, in.Body, in.From, actorOf(r))
	if err != nil {
		x.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusCreated, map[string]string{"id": id})
}

// Update is PUT /api/tasks/{id}.
func (x *TasksAPI) Update(w http.ResponseWriter, r *http.Request) {
	var in TaskInput
	if !httpserver.ReadJSON(w, r, maxTaskBody, &in) {
		return
	}
	if err := x.Svc.Update(r.Context(), r.PathValue("id"), in.Version, in.Fields, in.Body, actorOf(r)); err != nil {
		x.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Done is POST /api/tasks/{id}/done: done or open again. A repeating task gets its next one.
func (x *TasksAPI) Done(w http.ResponseWriter, r *http.Request) {
	var a TaskAction
	if !httpserver.ReadJSON(w, r, maxBody, &a) {
		return
	}
	next, err := x.Svc.SetDone(r.Context(), r.PathValue("id"), a.Version, a.Done, actorOf(r))
	if err != nil {
		x.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]string{"next": next})
}

// Next is POST /api/tasks/{id}/next: the next task of a repeating task done outside the UI.
func (x *TasksAPI) Next(w http.ResponseWriter, r *http.Request) {
	var a TaskAction
	if !httpserver.ReadJSON(w, r, maxBody, &a) {
		return
	}
	next, err := x.Svc.Next(r.Context(), r.PathValue("id"), a.Version, actorOf(r))
	if err != nil {
		x.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]string{"next": next})
}

// Check is POST /api/tasks/{id}/check: a check box in the text (D-160).
func (x *TasksAPI) Check(w http.ResponseWriter, r *http.Request) {
	var a TaskAction
	if !httpserver.ReadJSON(w, r, maxBody, &a) {
		return
	}
	if err := x.Svc.Check(r.Context(), r.PathValue("id"), a.Version, a.Line, a.Want, a.Checked, actorOf(r)); err != nil {
		x.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Delete is POST /api/tasks/{id}/delete. A POST, because it needs the version in the body.
func (x *TasksAPI) Delete(w http.ResponseWriter, r *http.Request) {
	var a TaskAction
	if !httpserver.ReadJSON(w, r, maxBody, &a) {
		return
	}
	if err := x.Svc.Delete(r.Context(), r.PathValue("id"), a.Version, actorOf(r)); err != nil {
		x.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (x *TasksAPI) fail(w http.ResponseWriter, err error) {
	var inv *tasks.InvalidError
	switch {
	case errors.As(err, &inv):
		httpserver.WriteError(w, http.StatusBadRequest, CodeTaskInvalid, map[string]string{"message": clip(inv.Msg, 300)})
	case errors.Is(err, tasks.ErrNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeTaskNotFound, nil)
	case errors.Is(err, tasks.ErrConflict):
		httpserver.WriteError(w, http.StatusConflict, CodeTaskConflict, nil)
	case errors.Is(err, tasks.ErrTooMany):
		httpserver.WriteError(w, http.StatusConflict, CodeTaskTooMany, map[string]string{"max": strconv.Itoa(tasks.MaxTasks)})
	case errors.Is(err, tasks.ErrNoRepeat):
		httpserver.WriteError(w, http.StatusConflict, CodeTaskNoRepeat, nil)
	default:
		x.Log.Error("a task could not be read or written; see the error and check the repository", logx.KeyArea, "tasks", "err", err)
		httpserver.WriteError(w, http.StatusInternalServerError, CodeRepoUnwritable, nil)
	}
}

// present knows which linked objects exist, for "no longer there" (6.26).
type present struct {
	x     *TasksAPI
	ctx   context.Context
	hosts map[string]*hostObjects
	sites map[string]bool
	mach  map[string]bool
}

type hostObjects struct {
	containers, networks, volumes, stacks map[string]bool
}

func (x *TasksAPI) gone(ctx context.Context) *present {
	cfg := x.Reg.Config()
	p := &present{x: x, ctx: ctx, hosts: map[string]*hostObjects{}, sites: map[string]bool{}, mach: map[string]bool{}}
	for _, s := range cfg.Sites {
		p.sites[s] = true
	}
	for name := range cfg.Machines {
		p.mach[name] = true
	}
	return p
}

// host returns the objects of a host; nil if there is no such host.
func (p *present) host(name string) *hostObjects {
	if h, ok := p.hosts[name]; ok {
		return h
	}
	hs, err := p.x.Reg.Host(name)
	if err != nil {
		p.hosts[name] = nil
		return nil
	}
	h := &hostObjects{containers: map[string]bool{}, networks: map[string]bool{}, volumes: map[string]bool{}, stacks: map[string]bool{}}
	if o := hs.Objects; o != nil {
		for _, c := range o.Containers {
			h.containers[c.Name] = true
		}
		for _, n := range o.Networks {
			h.networks[n.Name] = true
		}
		for _, v := range o.Volumes {
			h.volumes[v.Name] = true
		}
	}
	if p.x.Stacks != nil {
		if repoStacks, err := p.x.Stacks.Get(p.ctx, p.x.Reg.Config().Commit, name); err == nil {
			for _, s := range stacks.Build(stacks.Input{Objects: hs.Objects, Scan: hs.Stacks.Scan, Repo: repoStacks}).Stacks {
				h.stacks[s.Name] = true
			}
		}
	}
	p.hosts[name] = h
	return h
}

func (p *present) exists(l tasks.Link) bool {
	switch {
	case l.Site != "":
		return p.sites[l.Site]
	case l.Machine != "":
		return p.mach[l.Machine]
	case l.Finding != nil:
		if p.x.Findings == nil {
			return true
		}
		f := l.Finding
		_, ok := p.x.Findings.Get(findings.Key{Agent: f.Host, Code: f.Code, Kind: f.Kind, Object: f.Object})
		return ok
	}
	h := p.host(l.Host)
	switch {
	case h == nil:
		return false
	case l.Container != "":
		return h.containers[l.Container]
	case l.Network != "":
		return h.networks[l.Network]
	case l.Volume != "":
		return h.volumes[l.Volume]
	case l.Stack != "":
		return h.stacks[l.Stack]
	}
	return true
}

func (p *present) of(t *tasks.Task) []int {
	out := []int{}
	for i, l := range t.Links {
		if !p.exists(l) {
			out = append(out, i)
		}
	}
	return slices.Clip(out)
}
