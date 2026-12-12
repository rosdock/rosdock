package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/tokens"
)

// Tokens are the browser endpoints of the machine tokens (prompt 5.8, architecture 7.2).
type Tokens struct {
	Svc *tokens.Service
	Log *slog.Logger
}

func (t *Tokens) fail(w http.ResponseWriter, err error) {
	var re *tokens.RequestError
	if errors.As(err, &re) {
		status := http.StatusBadRequest
		switch re.Code {
		case tokens.CodeNameTaken, tokens.CodeTooMany:
			status = http.StatusConflict
		case tokens.CodeTokenUnknown:
			status = http.StatusNotFound
		}
		httpserver.WriteError(w, status, re.Code, nil)
		return
	}
	t.Log.Error("a token action failed inside rosdock; check the data directory", logx.KeyArea, "tokens", "err", err)
	httpserver.WriteError(w, http.StatusInternalServerError, codeInternal, nil)
}

// List is GET /api/tokens: every token without its secret.
func (t *Tokens) List(w http.ResponseWriter, r *http.Request) {
	list, err := t.Svc.List(r.Context())
	if err != nil {
		t.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"tokens": list, "rights": tokens.Rights,
		"max_days": tokens.MaxExpiryDays, "default_days": tokens.DefaultDays})
}

// Create is POST /api/confirm/tokens: the token is in this answer only (prompt 5.8).
func (t *Tokens) Create(w http.ResponseWriter, r *http.Request) {
	var req tokens.CreateRequest
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	secret, tok, err := t.Svc.Create(r.Context(), req, actorOf(r))
	if err != nil {
		t.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusCreated, map[string]any{"token": secret, "info": tok})
}

// Revoke is DELETE /api/tokens/{id}.
func (t *Tokens) Revoke(w http.ResponseWriter, r *http.Request) {
	if err := t.Svc.Revoke(r.Context(), r.PathValue("id"), actorOf(r)); err != nil {
		t.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
