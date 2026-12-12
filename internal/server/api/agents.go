package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Error codes of the agent endpoints, translated by the UI.
const (
	CodeAgentNotFound  = "agent.not_found"
	CodeAgentName      = "agent.name.invalid"
	CodeAgentSite      = "agent.site.invalid"
	CodeAgentExists    = "agent.exists"
	CodeAgentRevoked   = "agent.revoked"
	CodeAgentURLs      = "agent.urls.invalid"
	CodeAgentMute      = "agent.mute.invalid"
	CodeTrustDecided   = "trust.decided"
	CodeTrustKeyInUse  = "trust.key_in_use"
	CodeRepoUnwritable = "repo.commit.failed"
	codeInternal       = "http.internal"
)

// AgentCodes lists the codes, for the test of the translations.
var AgentCodes = []string{CodeAgentNotFound, CodeAgentName, CodeAgentSite, CodeAgentExists, CodeAgentRevoked,
	CodeAgentURLs, CodeAgentMute, CodeTrustDecided, CodeTrustKeyInUse, CodeRepoUnwritable}

// Agents are the browser endpoints of the agents, the trust changes and the repository
// (architecture 7.2).
type Agents struct {
	Reg  *agents.Registry
	Repo *repo.Repo
	Log  *slog.Logger
	// URLs are the default server addresses for invites.
	URLs []string
}

// maxBody of the requests of these endpoints.
const maxBody = 8 << 10

func actorOf(r *http.Request) string {
	if s := auth.SessionFrom(r.Context()); s != nil {
		return s.Actor
	}
	return audit.ActorUser
}

// fail maps the errors of the registry to codes; anything else is internal and logged.
func (a *Agents) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, agents.ErrNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeAgentNotFound, nil)
	case errors.Is(err, agents.ErrName):
		httpserver.WriteError(w, http.StatusBadRequest, CodeAgentName, nil)
	case errors.Is(err, agents.ErrSite):
		httpserver.WriteError(w, http.StatusBadRequest, CodeAgentSite, nil)
	case errors.Is(err, agents.ErrExists):
		httpserver.WriteError(w, http.StatusConflict, CodeAgentExists, nil)
	case errors.Is(err, agents.ErrNeedsReplace):
		httpserver.WriteError(w, http.StatusConflict, CodeAgentRevoked, nil)
	case errors.Is(err, agents.ErrURLs):
		httpserver.WriteError(w, http.StatusBadRequest, CodeAgentURLs, nil)
	case errors.Is(err, agents.ErrMute):
		httpserver.WriteError(w, http.StatusBadRequest, CodeAgentMute, nil)
	case errors.Is(err, agents.ErrDecided):
		httpserver.WriteError(w, http.StatusConflict, CodeTrustDecided, nil)
	case errors.Is(err, agents.ErrKeyInUse):
		httpserver.WriteError(w, http.StatusConflict, CodeTrustKeyInUse, nil)
	case errors.Is(err, context.Canceled):
		httpserver.WriteError(w, http.StatusServiceUnavailable, codeInternal, nil)
	default:
		a.Log.Error("an agent action failed inside rosdock; see the error and check the data directory", logx.KeyArea, "agents", "err", err)
		httpserver.WriteError(w, http.StatusInternalServerError, CodeRepoUnwritable, nil)
	}
}

// AgentList is the answer of GET /api/agents.
type AgentList struct {
	Agents      []agents.Info        `json:"agents"`
	Counts      map[string]int       `json:"counts"`
	Sites       []string             `json:"sites"`
	ServerKeyID string               `json:"server_key_id"`
	Fingerprint string               `json:"server_fingerprint"`
	DefaultURLs []string             `json:"default_urls"`
	Problems    []rosdockyml.Problem `json:"settings_problems"`
}

// List is GET /api/agents.
func (a *Agents) List(w http.ResponseWriter, r *http.Request) {
	list, err := a.Reg.List(r.Context())
	if err != nil {
		a.fail(w, err)
		return
	}
	cfg := a.Reg.Config()
	sites := cfg.Sites
	if sites == nil {
		sites = []string{}
	}
	problems := cfg.Problems
	if problems == nil {
		problems = []rosdockyml.Problem{}
	}
	key := a.Reg.ServerKey()
	httpserver.WriteJSON(w, http.StatusOK, AgentList{Agents: list, Counts: a.Reg.Counts(), Sites: sites,
		ServerKeyID: key.ID().String(), Fingerprint: key.Fingerprint().String(), DefaultURLs: a.URLs, Problems: problems})
}

// Get is GET /api/agents/{agent}.
func (a *Agents) Get(w http.ResponseWriter, r *http.Request) {
	in, err := a.Reg.Get(r.Context(), r.PathValue("agent"))
	if err != nil {
		a.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, in)
}

type createRequest struct {
	Name       string   `json:"name"`
	Site       string   `json:"site"`
	ServerURLs []string `json:"server_urls"`
}

// Create is POST /api/agents: a new agent and its invite, or a new invite for an agent that
// never enrolled (prompt 6.12, D-50). The token is in this answer only.
func (a *Agents) Create(w http.ResponseWriter, r *http.Request) {
	var req createRequest
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	actor := actorOf(r)
	inv, err := a.Reg.Invite(r.Context(), agents.InviteRequest{Name: req.Name, Site: req.Site, URLs: req.ServerURLs, Actor: actor, Trigger: actor})
	if err != nil {
		a.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusCreated, inv)
}

// Replace is POST /api/confirm/agents/{agent}/replace: the key is invalid at once, and a new
// invite follows (prompt 5.2: needs reconfirmation).
func (a *Agents) Replace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ServerURLs []string `json:"server_urls"`
	}
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	actor := actorOf(r)
	inv, err := a.Reg.Invite(r.Context(), agents.InviteRequest{Name: r.PathValue("agent"), URLs: req.ServerURLs, Actor: actor, Trigger: actor, Replace: true})
	if err != nil {
		a.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusCreated, inv)
}

// Revoke is POST /api/confirm/agents/{agent}/revoke (prompt 5.2, 5.3).
func (a *Agents) Revoke(w http.ResponseWriter, r *http.Request) {
	actor := actorOf(r)
	if err := a.Reg.Revoke(r.Context(), r.PathValue("agent"), actor, actor, audit.ReasonUI); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Mute is PUT /api/agents/{agent}/mute with the end of the mute (prompt 6.23, D-49).
func (a *Agents) Mute(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Until  time.Time `json:"until"`
		Reason string    `json:"reason"`
	}
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	actor := actorOf(r)
	if err := a.Reg.Mute(r.Context(), r.PathValue("agent"), rosdockyml.Mute{Until: req.Until, Reason: req.Reason}, actor, actor); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Unmute is DELETE /api/agents/{agent}/mute.
func (a *Agents) Unmute(w http.ResponseWriter, r *http.Request) {
	actor := actorOf(r)
	if err := a.Reg.Unmute(r.Context(), r.PathValue("agent"), actor, actor); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// AcknowledgeWarning is POST /api/agents/{agent}/security-warning/acknowledge.
func (a *Agents) AcknowledgeWarning(w http.ResponseWriter, r *http.Request) {
	if err := a.Reg.AcknowledgeWarning(r.Context(), r.PathValue("agent"), actorOf(r)); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Trust is GET /api/trust/pending.
func (a *Agents) Trust(w http.ResponseWriter, r *http.Request) {
	st, err := a.Reg.Trust(r.Context())
	if err != nil {
		a.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, st)
}

// Accept is POST /api/confirm/trust/{id}/accept.
func (a *Agents) Accept(w http.ResponseWriter, r *http.Request) {
	if err := a.Reg.Accept(r.Context(), r.PathValue("id"), actorOf(r)); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Reject is POST /api/confirm/trust/{id}/reject: a commit restores the accepted state (O-9).
func (a *Agents) Reject(w http.ResponseWriter, r *http.Request) {
	actor := actorOf(r)
	if err := a.Reg.Reject(r.Context(), r.PathValue("id"), actor, actor); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// AcknowledgeImport is POST /api/trust/imported/acknowledge.
func (a *Agents) AcknowledgeImport(w http.ResponseWriter, r *http.Request) {
	if err := a.Reg.AcknowledgeImport(r.Context(), actorOf(r)); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RepoStatus is GET /api/repo/status.
func (a *Agents) RepoStatus(w http.ResponseWriter, _ *http.Request) {
	httpserver.WriteJSON(w, http.StatusOK, a.Repo.Status())
}

// Fetch is POST /api/repo/fetch: fetch from the remote now instead of at the next poll
// (D-45). It changes nothing by itself; what it adopts goes through the usual checks.
func (a *Agents) Fetch(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	st, err := a.Repo.FetchNow(ctx)
	if err != nil {
		a.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, st)
}
