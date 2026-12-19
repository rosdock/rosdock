package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/stacks"
)

// CodeStackNotFound is the error for a stack that neither the host nor the repository has.
const CodeStackNotFound = "stack.not_found"

// StacksAPI serves the stacks of the hosts (architecture D-150).
type StacksAPI struct {
	View  *View
	Cache *stacks.Cache
}

// ScanInfo tells how fresh the files of the host are.
type ScanInfo struct {
	// StacksDir is the stacks directory of the host, as it named it.
	StacksDir string    `json:"stacks_dir,omitempty"`
	At        time.Time `json:"at,omitzero"`
	Running   bool      `json:"running,omitzero"`
	// Code says why the files are not known or not fresh, "" if they are.
	Code string `json:"code,omitempty"`
	// Skipped are folders whose names rosdock cannot use for a stack.
	Skipped   []string `json:"skipped,omitzero"`
	Truncated bool     `json:"truncated,omitzero"`
}

// StacksPage is the answer of GET /api/hosts/{agent}/stacks: every stack without its files.
type StacksPage struct {
	Agent string   `json:"agent"`
	Scan  ScanInfo `json:"scan"`
	stacks.Host
}

// StackPage is the answer of GET /api/stacks/{agent}/{stack}: one stack with its files.
type StackPage struct {
	Agent string       `json:"agent"`
	Scan  ScanInfo     `json:"scan"`
	Stack stacks.Stack `json:"stack"`
}

func scanInfo(s agents.Stacks) ScanInfo {
	out := ScanInfo{At: s.At, Running: s.Scanning, Code: s.Code}
	if s.Scan != nil {
		out.StacksDir, out.Skipped, out.Truncated = s.Scan.Dir, s.Scan.Skipped, s.Scan.Truncated
		if out.Code == "" {
			out.Code = s.Scan.Problem
		}
	}
	return out
}

// host joins the stacks of a host. It answers the request itself if it cannot.
func (x *StacksAPI) host(w http.ResponseWriter, r *http.Request) (agents.HostState, stacks.Host, bool) {
	hs, err := x.View.Reg.Host(r.PathValue("agent"))
	if err != nil {
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
		return hs, stacks.Host{}, false
	}
	repo, err := x.Cache.Get(r.Context(), x.View.Reg.Config().Commit, hs.Info.Name)
	if err != nil {
		x.View.Log.Error("cannot read the stacks in the repository", logx.KeyArea, "repo", "agent", hs.Info.Name, "err", err)
		httpserver.WriteError(w, http.StatusInternalServerError, codeInternal, nil)
		return hs, stacks.Host{}, false
	}
	return hs, stacks.Build(stacks.Input{Objects: hs.Objects, Scan: hs.Stacks.Scan, Repo: repo}), true
}

// List is GET /api/hosts/{agent}/stacks.
func (x *StacksAPI) List(w http.ResponseWriter, r *http.Request) {
	hs, h, ok := x.host(w, r)
	if !ok {
		return
	}
	for i := range h.Stacks {
		h.Stacks[i].Files = nil // only on the page of the stack
	}
	httpserver.WriteJSON(w, http.StatusOK, StacksPage{Agent: hs.Info.Name, Scan: scanInfo(hs.Stacks), Host: h})
}

// Get is GET /api/stacks/{agent}/{stack}.
func (x *StacksAPI) Get(w http.ResponseWriter, r *http.Request) {
	hs, h, ok := x.host(w, r)
	if !ok {
		return
	}
	for _, s := range h.Stacks {
		// The name is not unique: a stack outside the stacks directory may have the same one.
		if s.Name == r.PathValue("stack") && !s.Outside {
			httpserver.WriteJSON(w, http.StatusOK, StackPage{Agent: hs.Info.Name, Scan: scanInfo(hs.Stacks), Stack: s})
			return
		}
	}
	httpserver.WriteError(w, http.StatusNotFound, CodeStackNotFound, nil)
}

// Scan is POST /api/hosts/{agent}/stacks/scan: the host lists its files again. It answers when
// the host did; whether that worked is in the page.
func (x *StacksAPI) Scan(w http.ResponseWriter, r *http.Request) {
	err := x.View.Reg.ScanStacks(r.Context(), r.PathValue("agent"))
	var je *agents.JobError
	switch {
	case errors.Is(err, agents.ErrNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
	case errors.Is(err, agents.ErrUnreachable):
		httpserver.WriteError(w, http.StatusServiceUnavailable, CodeAgentUnreachable, nil)
	case err == nil, errors.As(err, &je), errors.Is(err, agents.ErrJobExpired), errors.Is(err, context.Canceled):
		w.WriteHeader(http.StatusNoContent)
	default:
		x.View.fail(w, err)
	}
}
