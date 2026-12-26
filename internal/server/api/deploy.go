package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/httpserver"
)

// Deploying from the browser (B2.1, architecture 7.2): the preview runs the check of the host
// (D-183) and says what the deploy would gain (D-176) and which services stay stopped (D-179);
// the deploy queues the job; a deploy that gains access goes through the route of the class
// confirm. The job and its log are read while it runs and after.

// Codes of deploying that the API adds to those of package agents.
const (
	CodeDeployInvalid     = "deploy.invalid"
	CodeDeployCheckFailed = "deploy.check_failed"
	CodeJobNotFound       = "job.not_found"
	CodeJobInvalid        = "job.invalid"
)

// PreviewInput is the body of POST /api/stacks/{agent}/{stack}/deploy/preview.
type PreviewInput struct {
	// Commit to check; "" for the commit rosdock took over last.
	Commit string `json:"commit"`
}

// DeployInput is the body of POST /api/stacks/{agent}/{stack}/deploy and of its route under
// /api/confirm/.
type DeployInput struct {
	Commit string `json:"commit"`
	// Allowed is the access the dialog showed (Preview.Access); the host refuses to start more.
	Allowed boundedList[protocol.Access] `json:"allowed"`
	// StartStopped starts the stopped services too (D-179).
	StartStopped bool `json:"start_stopped"`
	// RemoveOrphans removes the containers of services the files no longer have (D-189).
	RemoveOrphans bool `json:"remove_orphans,omitzero"`
	// Overwrite names files changed on the host that the person chose to overwrite (O-17).
	Overwrite boundedList[protocol.Overwrite] `json:"overwrite"`
}

// boundedList decodes a JSON array one entry at a time and refuses one longer than the host
// takes (protocol.MaxAccess, at least MaxOverwrite), so that a small body of empty objects
// cannot grow a large slice.
type boundedList[T any] []T

func (l *boundedList[T]) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if t, err := dec.Token(); err != nil {
		return err
	} else if t == nil {
		*l = nil
		return nil
	} else if d, ok := t.(json.Delim); !ok || d != '[' {
		return errors.New("api: a list is expected")
	}
	var out []T
	for dec.More() {
		if len(out) >= protocol.MaxAccess {
			return errors.New("api: the list is too long")
		}
		var v T
		if err := dec.Decode(&v); err != nil {
			return err
		}
		out = append(out, v)
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	*l = out
	return nil
}

// DeployAnswer is the answer of a deploy: the job, which the page follows.
type DeployAnswer struct {
	Job string `json:"job"`
}

// maxDeployBody fits the largest access summary the host takes (protocol.MaxAccess).
const maxDeployBody = 3 << 20

// Preview is POST /api/stacks/{agent}/{stack}/deploy/preview.
func (x *StacksAPI) Preview(w http.ResponseWriter, r *http.Request) {
	var in PreviewInput
	if !httpserver.ReadJSON(w, r, 4096, &in) {
		return
	}
	p, code, err := x.View.Reg.DeployPreview(r.Context(), r.PathValue("agent"), r.PathValue("stack"), in.Commit, actorOf(r))
	if err != nil {
		x.deployFail(w, code, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, p)
}

// Deploy is POST /api/stacks/{agent}/{stack}/deploy: a deploy that gains no access over the
// last one; 202 with the job.
func (x *StacksAPI) Deploy(w http.ResponseWriter, r *http.Request) { x.deploy(w, r, false) }

// DeployConfirmed is POST /api/confirm/stacks/{agent}/{stack}/deploy: the same after a
// reconfirmation, which may gain access (D-176).
func (x *StacksAPI) DeployConfirmed(w http.ResponseWriter, r *http.Request) { x.deploy(w, r, true) }

func (x *StacksAPI) deploy(w http.ResponseWriter, r *http.Request, confirmed bool) {
	var in DeployInput
	if !httpserver.ReadJSON(w, r, maxDeployBody, &in) {
		return
	}
	id, err := x.View.Reg.Deploy(r.Context(), agents.DeployRequest{Host: r.PathValue("agent"), Stack: r.PathValue("stack"),
		Commit: in.Commit, StartStopped: in.StartStopped, RemoveOrphans: in.RemoveOrphans, Allowed: in.Allowed, Overwrite: in.Overwrite, Confirmed: confirmed,
		Actor: actorOf(r)})
	if err != nil {
		x.deployFail(w, "", err)
		return
	}
	httpserver.WriteJSON(w, http.StatusAccepted, DeployAnswer{Job: id})
}

// CompareInput is the body of POST /api/stacks/{agent}/{stack}/compare.
type CompareInput struct {
	Path string `json:"path"`
}

// Compare is POST /api/stacks/{agent}/{stack}/compare: a file changed on the host against what
// a deploy would write over it (O-17). A POST, as it asks the host to read the file.
func (x *StacksAPI) Compare(w http.ResponseWriter, r *http.Request) {
	var in CompareInput
	w.Header().Set("Cache-Control", "no-store")
	if !httpserver.ReadJSON(w, r, 4096, &in) {
		return
	}
	c, err := x.View.Reg.CompareFile(r.Context(), r.PathValue("agent"), r.PathValue("stack"), in.Path, actorOf(r))
	var ce *agents.CompareError
	var de *agents.DeployError
	switch {
	case err == nil:
		httpserver.WriteJSON(w, http.StatusOK, c)
	case errors.As(err, &ce):
		httpserver.WriteError(w, http.StatusConflict, ce.Code, nil)
	case errors.Is(err, agents.ErrInvalid):
		httpserver.WriteError(w, http.StatusBadRequest, CodeStacksInvalid, map[string]string{"message": "path: a file of the stack"})
	case errors.As(err, &de), errors.Is(err, agents.ErrNoRepository):
		x.deployFail(w, "", err)
	default:
		x.adoptFail(w, err)
	}
}

// deployFail answers an error of a preview or a deploy; code is the one the check gave, if any.
func (x *StacksAPI) deployFail(w http.ResponseWriter, code string, err error) {
	var de *agents.DeployError
	var ce *agents.CannotDeployError
	var cf *agents.ConfirmError
	var je *agents.JobError
	switch {
	case errors.Is(err, context.Canceled):
		return // the browser is gone
	case errors.Is(err, agents.ErrInvalid):
		httpserver.WriteError(w, http.StatusBadRequest, CodeDeployInvalid, nil)
	case errors.As(err, &cf):
		httpserver.WriteError(w, http.StatusConflict, agents.CodeDeployConfirmNeeded, map[string]string{"count": strconv.Itoa(len(cf.Gained))})
	case errors.As(err, &de):
		httpserver.WriteError(w, http.StatusUnprocessableEntity, de.Code, deployParams(de.Params))
	case errors.As(err, &ce), errors.Is(err, agents.ErrNoRepository), errors.Is(err, agents.ErrStackBusy):
		httpserver.WriteError(w, http.StatusConflict, agents.CodeOf(err), nil)
	case errors.Is(err, agents.ErrNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
	case errors.Is(err, agents.ErrUnreachable):
		httpserver.WriteError(w, http.StatusServiceUnavailable, CodeAgentUnreachable, nil)
	case errors.As(err, &je), errors.Is(err, agents.ErrJobExpired):
		if code == "" {
			code = protocol.ResultExpired
		}
		httpserver.WriteError(w, http.StatusBadGateway, CodeDeployCheckFailed, map[string]string{"code": code})
	default:
		internalError(x.View, w, "a deploy could not be checked or queued; check the data directory", err)
	}
}

// internalError answers a fault of the server and logs it.
func internalError(v *View, w http.ResponseWriter, msg string, err error) {
	v.Log.Error(msg, logx.KeyArea, "jobs", "err", err)
	httpserver.WriteError(w, http.StatusInternalServerError, codeInternal, nil)
}

// deployParams passes on the parameters of a refusal, clipped: a path and what it names.
func deployParams(p map[string]string) map[string]string {
	if len(p) == 0 {
		return nil
	}
	out := make(map[string]string, len(p))
	for k, v := range p {
		out[k] = clip(v, 300)
	}
	return out
}

// JobsAPI serves the jobs (architecture 7.2).
type JobsAPI struct {
	View *View
}

// Get is GET /api/jobs/{id}.
func (x *JobsAPI) Get(w http.ResponseWriter, r *http.Request) {
	v, err := x.View.Reg.Job(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, agents.ErrJobNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeJobNotFound, nil)
	case err != nil:
		internalError(x.View, w, "a job could not be read; check the data directory", err)
	default:
		w.Header().Set("Cache-Control", "no-store")
		httpserver.WriteJSON(w, http.StatusOK, v)
	}
}

// LastWatch is GET /api/stacks/{agent}/{stack}/last-deploy: the newest deploy of the stack that
// watches now or succeeded, with what watching saw (D-187); null without one, as a stack never
// deployed is no fault.
func (x *StacksAPI) LastWatch(w http.ResponseWriter, r *http.Request) {
	v, err := x.View.Reg.LastWatch(r.Context(), r.PathValue("agent"), r.PathValue("stack"))
	switch {
	case errors.Is(err, agents.ErrJobNotFound):
		// A stack never deployed is no fault: the page of each of its containers asks.
		w.Header().Set("Cache-Control", "no-store")
		httpserver.WriteJSON(w, http.StatusOK, nil)
	case err != nil:
		internalError(x.View, w, "the last deploy of a stack could not be read; check the data directory", err)
	default:
		w.Header().Set("Cache-Control", "no-store")
		httpserver.WriteJSON(w, http.StatusOK, v)
	}
}

// Log is GET /api/jobs/{id}/log?after=N: the parts of its log after part N, about 1 MiB at
// most; More says to ask again at once.
func (x *JobsAPI) Log(w http.ResponseWriter, r *http.Request) {
	var after uint64
	if s := r.URL.Query().Get("after"); s != "" {
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			httpserver.WriteError(w, http.StatusBadRequest, CodeJobInvalid, map[string]string{"message": "after: a number from 0"})
			return
		}
		after = n
	}
	p, err := x.View.Reg.JobLog(r.Context(), r.PathValue("id"), after)
	switch {
	case errors.Is(err, agents.ErrJobNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeJobNotFound, nil)
	case err != nil:
		internalError(x.View, w, "a job could not be read; check the data directory", err)
	default:
		w.Header().Set("Cache-Control", "no-store")
		httpserver.WriteJSON(w, http.StatusOK, p)
	}
}
