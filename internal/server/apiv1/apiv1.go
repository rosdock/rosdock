// Package apiv1 is the machine API for Ansible and monitoring (prompt 5.8, 6.12, 6.23,
// architecture 7.3). Every route needs a machine token with its right; agents outside the
// token's scope are answered like missing ones (M-API-03). The API never returns a key or a
// secret, except the invite token that is needed to start an agent (D-14).
package apiv1

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/tokens"
)

// Error codes of this API.
const (
	CodeNotFound   = "agent.not_found"
	CodeExists     = "agent.exists"
	CodeRevoked    = "agent.revoked"
	CodeOutOfScope = "token.scope.denied"
	CodeBadName    = "agent.name.invalid"
	CodeBadSite    = "agent.site.invalid"
	CodeBadURLs    = "agent.urls.invalid"
	CodeBadStatus  = "agent.status.invalid"
	CodeInternal   = "http.internal"
)

// API holds the handlers.
type API struct {
	Reg *agents.Registry
	Log *slog.Logger
}

// Routes returns the routes of the machine API.
func (a *API) Routes() []httpserver.Route {
	return []httpserver.Route{
		{Method: http.MethodGet, Path: "/api/v1/agents", Class: httpserver.Token, Right: tokens.RightRead, Handler: a.list},
		{Method: http.MethodGet, Path: "/api/v1/agents/{agent}", Class: httpserver.Token, Right: tokens.RightRead, Handler: a.get},
		{Method: http.MethodPost, Path: "/api/v1/agents/{agent}/invite", Class: httpserver.Token, Right: tokens.RightInvite, Handler: a.invite},
		{Method: http.MethodPost, Path: "/api/v1/agents/{agent}/replace", Class: httpserver.Token, Right: tokens.RightReplace, Handler: a.replace},
		{Method: http.MethodGet, Path: "/api/v1/health/agents", Class: httpserver.Token, Right: tokens.RightRead, Handler: a.health},
	}
}

// Agent is an agent as the machine API shows it.
type Agent struct {
	Name        string    `json:"name"`
	Site        string    `json:"site,omitempty"`
	Status      string    `json:"status"`
	Muted       bool      `json:"muted"`
	MutedUntil  time.Time `json:"muted_until,omitzero"`
	LastContact time.Time `json:"last_contact,omitzero"`
	KeyID       string    `json:"key_id,omitempty"`
	Version     string    `json:"version,omitempty"`
	Platform    string    `json:"platform,omitempty"`
}

func view(in agents.Info, now time.Time) Agent {
	a := Agent{Name: in.Name, Site: in.Site, Status: string(in.Reach), LastContact: in.LastContact, KeyID: in.KeyID,
		Version: in.Version, Platform: in.Platform}
	if in.Muted != nil && in.Muted.Active(now) {
		a.Muted, a.MutedUntil = true, in.Muted.Until
	}
	return a
}

var statuses = map[string]bool{
	string(agents.Never): true, string(agents.Connected): true, string(agents.Delayed): true, string(agents.Unreachable): true,
	string(agents.DockerMissing): true, string(agents.Revoked): true, "muted": true,
}

func (a *API) scoped(r *http.Request) ([]agents.Info, error) {
	t := tokens.From(r.Context())
	all, err := a.Reg.List(r.Context())
	if err != nil {
		return nil, err
	}
	out := []agents.Info{}
	for _, in := range all {
		if t.InScope(in.Name, in.ScopeSite) {
			out = append(out, in)
		}
	}
	return out, nil
}

// list is GET /api/v1/agents?status=: agents in scope, for example status=unreachable
// (prompt 6.23). Unreachable agents come first.
func (a *API) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	for k, v := range q {
		if k != "status" || len(v) != 1 {
			httpserver.WriteError(w, http.StatusBadRequest, CodeBadStatus, nil)
			return
		}
	}
	if status != "" && !statuses[status] {
		httpserver.WriteError(w, http.StatusBadRequest, CodeBadStatus, nil)
		return
	}
	in, err := a.scoped(r)
	if err != nil {
		a.internal(w, err)
		return
	}
	now := time.Now()
	out := []Agent{}
	for _, i := range in {
		v := view(i, now)
		if status == "" || (status == "muted" && v.Muted) || (status != "muted" && v.Status == status && !v.Muted) {
			out = append(out, v)
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"agents": out})
}

// get is GET /api/v1/agents/{agent}: 200 or 404 (prompt 6.12).
func (a *API) get(w http.ResponseWriter, r *http.Request) {
	in, err := a.Reg.Get(r.Context(), r.PathValue("agent"))
	if errors.Is(err, agents.ErrNotFound) || (err == nil && !tokens.From(r.Context()).InScope(in.Name, in.ScopeSite)) {
		httpserver.WriteError(w, http.StatusNotFound, CodeNotFound, nil)
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, view(in, time.Now()))
}

type inviteRequest struct {
	Site       string   `json:"site"`
	ServerURLs []string `json:"server_urls"`
}

// Invite is the answer of invite and replace: what Ansible needs to start the agent.
type Invite struct {
	Agent       string    `json:"agent"`
	Token       string    `json:"invite_token"`
	Purpose     string    `json:"purpose"`
	Expires     time.Time `json:"expires"`
	ServerURLs  []string  `json:"server_urls"`
	Fingerprint string    `json:"server_fingerprint"`
}

func readOptional(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.ContentLength == 0 && r.Header.Get("Content-Type") == "" {
		return true
	}
	return httpserver.ReadJSON(w, r, 8<<10, v)
}

// invite is POST /api/v1/agents/{agent}/invite: 201 with the invite, 409 if the agent is
// enrolled (prompt 6.12, D-50). A name or site outside the scope is 403.
func (a *API) invite(w http.ResponseWriter, r *http.Request) {
	var req inviteRequest
	if !readOptional(w, r, &req) {
		return
	}
	name := r.PathValue("agent")
	t := tokens.From(r.Context())
	// The scope is checked against the site the agent has, if it exists, never only against
	// the site the caller names; a site that contradicts the agent's machine counts for no
	// token (D-98) (the registry also refuses another site, D-48). A site that
	// the agent does not have yet must be named by the token's scope: a token for name
	// patterns cannot put an agent into a site (separate review of A3).
	site, current := req.Site, ""
	if cur, err := a.Reg.Get(r.Context(), name); err == nil {
		site, current = cur.ScopeSite, cur.ScopeSite
	}
	if !t.InScope(name, site) || (req.Site != "" && !t.InScope(name, req.Site)) ||
		(req.Site != "" && req.Site != current && !t.SiteInScope(req.Site)) {
		httpserver.WriteError(w, http.StatusForbidden, CodeOutOfScope, nil)
		return
	}
	inv, err := a.Reg.Invite(r.Context(), agents.InviteRequest{Name: name, Site: req.Site, URLs: req.ServerURLs, Actor: t.Actor(), Trigger: t.Actor()})
	a.answer(w, inv, err)
}

// replace is POST /api/v1/agents/{agent}/replace: the old key is invalid at once (prompt
// 6.12).
func (a *API) replace(w http.ResponseWriter, r *http.Request) {
	var req inviteRequest
	if !readOptional(w, r, &req) {
		return
	}
	name := r.PathValue("agent")
	t := tokens.From(r.Context())
	cur, err := a.Reg.Get(r.Context(), name)
	if errors.Is(err, agents.ErrNotFound) || (err == nil && !t.InScope(name, cur.ScopeSite)) {
		httpserver.WriteError(w, http.StatusNotFound, CodeNotFound, nil)
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	inv, err := a.Reg.Invite(r.Context(), agents.InviteRequest{Name: name, URLs: req.ServerURLs, Actor: t.Actor(), Trigger: t.Actor(), Replace: true})
	a.answer(w, inv, err)
}

func (a *API) answer(w http.ResponseWriter, inv *agents.Invite, err error) {
	switch {
	case err == nil:
		httpserver.WriteJSON(w, http.StatusCreated, Invite{Agent: inv.Agent, Token: inv.Token, Purpose: inv.Purpose, Expires: inv.Expires,
			ServerURLs: inv.ServerURLs, Fingerprint: inv.Fingerprint})
	case errors.Is(err, agents.ErrExists):
		httpserver.WriteError(w, http.StatusConflict, CodeExists, nil)
	case errors.Is(err, agents.ErrNeedsReplace):
		httpserver.WriteError(w, http.StatusConflict, CodeRevoked, nil)
	case errors.Is(err, agents.ErrName):
		httpserver.WriteError(w, http.StatusBadRequest, CodeBadName, nil)
	case errors.Is(err, agents.ErrSite):
		httpserver.WriteError(w, http.StatusBadRequest, CodeBadSite, nil)
	case errors.Is(err, agents.ErrURLs):
		httpserver.WriteError(w, http.StatusBadRequest, CodeBadURLs, nil)
	case errors.Is(err, agents.ErrNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeNotFound, nil)
	default:
		a.internal(w, err)
	}
}

// health is GET /api/v1/health/agents: the number of agents in scope per state.
func (a *API) health(w http.ResponseWriter, r *http.Request) {
	in, err := a.scoped(r)
	if err != nil {
		a.internal(w, err)
		return
	}
	now := time.Now()
	counts := map[string]int{}
	for s := range statuses {
		counts[s] = 0
	}
	for _, i := range in {
		v := view(i, now)
		if v.Muted {
			counts["muted"]++
		} else {
			counts[v.Status]++
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"agents": counts, "total": len(in)})
}

func (a *API) internal(w http.ResponseWriter, err error) {
	a.Log.Error("a request of the machine API failed inside rosdock; check the data directory", logx.KeyArea, "api", "err", err)
	httpserver.WriteError(w, http.StatusInternalServerError, CodeInternal, nil)
}
