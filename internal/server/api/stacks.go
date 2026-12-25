package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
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
	// EnvMode says what a takeover does with environment files (secrets.EnvMode); nil: off.
	EnvMode func(ctx context.Context) string
	// saving lets one save or restore of the editor run at a time.
	saving editorSlot
}

// envMode is what a takeover does with environment files now (D-161).
func (x *StacksAPI) envMode(ctx context.Context) string {
	if x.EnvMode == nil {
		return "off"
	}
	return x.EnvMode(ctx)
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
	// EnvMode: what taking over does with .env files now: encrypt, no-key, plaintext or off.
	EnvMode string `json:"env_mode"`
	// Deploy tells whether the host takes a deploy (D-184): ready, read_only, no_dir, too_old or
	// unknown.
	Deploy string `json:"deploy"`
	stacks.Host
}

// StackPage is the answer of GET /api/stacks/{agent}/{stack}: one stack with its files.
type StackPage struct {
	Agent   string       `json:"agent"`
	Scan    ScanInfo     `json:"scan"`
	EnvMode string       `json:"env_mode"`
	Deploy  string       `json:"deploy"` // as in StacksPage
	Stack   stacks.Stack `json:"stack"`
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
	cfg := x.View.Reg.Config()
	repo, err := x.Cache.Get(r.Context(), cfg.Commit, hs.Info.Name)
	if err != nil {
		x.View.Log.Error("cannot read the stacks in the repository", logx.KeyArea, "repo", "agent", hs.Info.Name, "err", err)
		httpserver.WriteError(w, http.StatusInternalServerError, codeInternal, nil)
		return hs, stacks.Host{}, false
	}
	listed := func(stack string) []string { return cfg.ComposeFiles(hs.Info.Name, stack) }
	return hs, stacks.Build(stacks.Input{Objects: hs.Objects, Scan: hs.Stacks.Scan, Repo: repo, ComposeFiles: listed}), true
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
	httpserver.WriteJSON(w, http.StatusOK, StacksPage{Agent: hs.Info.Name, Scan: scanInfo(hs.Stacks), EnvMode: x.envMode(r.Context()),
		Deploy: x.View.Reg.DeployState(hs.Info.Name), Host: h})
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
			httpserver.WriteJSON(w, http.StatusOK, StackPage{Agent: hs.Info.Name, Scan: scanInfo(hs.Stacks), EnvMode: x.envMode(r.Context()),
				Deploy: x.View.Reg.DeployState(hs.Info.Name), Stack: s})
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

// AdoptInput is the body of POST /api/stacks/{agent}/{stack}/adopt (D-161).
type AdoptInput struct {
	Paths   []string          `json:"paths"`
	Ignore  []string          `json:"ignore"`
	Reasons map[string]string `json:"reasons"`
	// Secrets move values of Compose files into the .env of the stack (D-163).
	Secrets map[string][]agents.MoveChoice `json:"secrets"`
	// ComposeFiles are files named like YAML that the person says are Compose files (D-169).
	ComposeFiles []string `json:"compose_files"`
}

// Codes of a takeover.
const (
	CodeStacksNotScanned       = "stacks.not_scanned"
	CodeStacksChanged          = "stacks.changed"
	CodeStacksCheckUnavailable = "stacks.check_unavailable"
	CodeStacksReadFailed       = "stacks.read_failed"
	CodeStacksInvalid          = "stacks.invalid"
	// CodeStacksSecret begins the codes of a value that cannot go into the .env: then comes
	// agents.MoveNoSpot or one of the others.
	CodeStacksSecret = "stacks.secret."
)

// maxAdoptBody fits every file of a stack with a reason each.
const maxAdoptBody = 1 << 20

// Adopt is POST /api/stacks/{agent}/{stack}/adopt: the chosen files of a stack go into the
// repository. An answer with leaks took nothing over: those files need a decision.
func (x *StacksAPI) Adopt(w http.ResponseWriter, r *http.Request) {
	var in AdoptInput
	if !httpserver.ReadJSON(w, r, maxAdoptBody, &in) {
		return
	}
	res, err := x.View.Reg.AdoptStack(r.Context(), agents.AdoptRequest{Host: r.PathValue("agent"), Stack: r.PathValue("stack"),
		Paths: in.Paths, Ignore: in.Ignore, Reasons: in.Reasons, Secrets: in.Secrets, ComposeFiles: in.ComposeFiles, Actor: actorOf(r)})
	if err == nil {
		httpserver.WriteJSON(w, http.StatusOK, res)
		return
	}
	x.adoptFail(w, err)
}

// ComposeFilesInput is the body of POST /api/stacks/{agent}/{stack}/compose-files (D-169).
type ComposeFilesInput struct {
	// Add are files of the stack, named like YAML, that are Compose files too.
	Add []string `json:"add"`
}

// ComposeFiles is POST /api/stacks/{agent}/{stack}/compose-files: the files go into compose_files
// of the stack, in one commit; 204.
func (x *StacksAPI) ComposeFiles(w http.ResponseWriter, r *http.Request) {
	var in ComposeFilesInput
	if !httpserver.ReadJSON(w, r, 64<<10, &in) {
		return
	}
	if err := x.View.Reg.AddComposeFiles(r.Context(), r.PathValue("agent"), r.PathValue("stack"), in.Add, actorOf(r)); err != nil {
		x.adoptFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// MoveInput is the body of POST /api/stacks/{agent}/{stack}/secret (D-163): the value on Line
// of the Compose file Path of the stack goes into its .env as Name.
type MoveInput struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Name string `json:"name"`
}

// CodeStacksFileGone: the file is not in the repository.
const CodeStacksFileGone = "stacks.file_gone"

// MoveOffer is GET /api/stacks/{agent}/{stack}/secret?path=…&line=…: whether the value on the
// line of a Compose file in the repository can go into the .env, and a name for it.
func (x *StacksAPI) MoveOffer(w http.ResponseWriter, r *http.Request) {
	line, err := strconv.Atoi(r.URL.Query().Get("line"))
	if err != nil || line < 1 {
		httpserver.WriteError(w, http.StatusBadRequest, CodeStacksInvalid, map[string]string{"message": "line: a number from 1"})
		return
	}
	o, err := x.View.Reg.MoveOffer(r.Context(), r.PathValue("agent"), r.PathValue("stack"), r.URL.Query().Get("path"), line)
	if err == nil {
		httpserver.WriteJSON(w, http.StatusOK, o)
		return
	}
	x.adoptFail(w, err)
}

// Move is POST /api/stacks/{agent}/{stack}/secret: the value goes into the .env of the stack, in
// one commit; the answer names the commit.
func (x *StacksAPI) Move(w http.ResponseWriter, r *http.Request) {
	var in MoveInput
	if !httpserver.ReadJSON(w, r, 4096, &in) {
		return
	}
	commit, err := x.View.Reg.MoveSecret(r.Context(), agents.MoveRequest{Host: r.PathValue("agent"), Stack: r.PathValue("stack"),
		Path: in.Path, Line: in.Line, Name: in.Name, Actor: actorOf(r)})
	if err == nil {
		httpserver.WriteJSON(w, http.StatusOK, map[string]string{"commit": commit})
		return
	}
	x.adoptFail(w, err)
}

// adoptFail answers an error of a takeover or of moving a password.
func (x *StacksAPI) adoptFail(w http.ResponseWriter, err error) {
	var le *agents.EnvLineError
	var me *agents.MoveError
	var inv *agents.InvalidError
	var je *agents.JobError
	switch {
	case errors.As(err, &inv):
		httpserver.WriteError(w, http.StatusBadRequest, CodeStacksInvalid, map[string]string{"message": clip(inv.Msg, 300)})
	case errors.As(err, &me):
		httpserver.WriteError(w, http.StatusConflict, CodeStacksSecret+me.Why, moveDetails(me))
	case errors.As(err, &le):
		httpserver.WriteError(w, http.StatusConflict, lineCodes[le.Reason], map[string]string{"path": le.Path, "line": strconv.Itoa(le.Line)})
	case errors.Is(err, agents.ErrNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
	case errors.Is(err, agents.ErrStackNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeStackNotFound, nil)
	case errors.Is(err, agents.ErrFileGone):
		httpserver.WriteError(w, http.StatusNotFound, CodeStacksFileGone, nil)
	case errors.Is(err, agents.ErrNotScanned):
		httpserver.WriteError(w, http.StatusConflict, CodeStacksNotScanned, nil)
	case errors.Is(err, agents.ErrStackChanged):
		httpserver.WriteError(w, http.StatusConflict, CodeStacksChanged, nil)
	case errors.Is(err, agents.ErrAgentOld):
		httpserver.WriteError(w, http.StatusConflict, agents.CodeScanOld, nil)
	case errors.Is(err, agents.ErrUnreachable):
		httpserver.WriteError(w, http.StatusServiceUnavailable, CodeAgentUnreachable, nil)
	case errors.Is(err, agents.ErrCheckUnavailable):
		httpserver.WriteError(w, http.StatusServiceUnavailable, CodeStacksCheckUnavailable, nil)
	case errors.As(err, &je), errors.Is(err, agents.ErrJobExpired), errors.Is(err, agents.ErrResultInvalid):
		code := protocol.ResultExpired
		if je != nil {
			code = je.Code
		}
		httpserver.WriteError(w, http.StatusBadGateway, CodeStacksReadFailed, map[string]string{"code": code})
	default:
		x.View.fail(w, err)
	}
}

// moveDetails names what cannot go into the .env, never the value.
func moveDetails(e *agents.MoveError) map[string]string {
	d := map[string]string{}
	if e.Path != "" {
		d["path"] = clip(e.Path, 300)
	}
	if e.Line > 0 {
		d["line"] = strconv.Itoa(e.Line)
	}
	if e.Name != "" {
		d["name"] = e.Name
	}
	if e.Free != "" {
		d["free"] = e.Free
	}
	return d
}
