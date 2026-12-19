package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/secrets"
)

// Error codes of the encryption, translated by the UI.
const (
	CodeSecretsOff        = "secrets.off"
	CodeSecretsExists     = "secrets.key.exists"
	CodeSecretsKeyMissing = "secrets.key.missing"
	CodeSecretsRemote     = "secrets.remote"
	CodeSecretsNotReady   = "secrets.not_ready"
	CodeSecretsChanged    = "secrets.changed"
	CodeSecretsUndecided  = "secrets.undecided"
	CodeSecretsConfig     = "secrets.config"
	CodeSecretsName       = "secrets.recipient.name"
	CodeSecretsRecipient  = "secrets.recipient.invalid"
	CodeSecretsClassic    = "secrets.recipient.classic"
	CodeSecretsDuplicate  = "secrets.recipient.duplicate"
	CodeSecretsTooMany    = "secrets.recipient.too_many"
	CodeSecretsUnknown    = "secrets.recipient.unknown"
	CodeSecretsOwn        = "secrets.recipient.own"
	CodeSecretsFile       = "secrets.file.unknown" // #nosec G101 -- an error code
	CodeSecretsLine       = "secrets.file.line"
	CodeSecretsQuote      = "secrets.file.multiline" // #nosec G101 -- an error code
	CodeSecretsReserved   = "secrets.file.name"
	CodeSecretsBinary     = "secrets.file.binary"
	CodeSecretsDiffers    = "secrets.file.changed"
	CodeSecretsForeign    = "secrets.file.foreign"
	CodeSecretsUnreadable = "secrets.file.unreadable" // #nosec G101 -- an error code
	CodeSecretsProgram    = "secrets.program"
)

// maxSecretsBody fits the paths of many files.
const maxSecretsBody = 1 << 20

// Secrets are the endpoints of the encryption of the repository (prompt 6.8, D-152). None of
// them answers with a private key or a value (M-API-05).
type Secrets struct {
	Svc *secrets.Service
	Log *slog.Logger
}

var secretsErrors = []struct {
	err    error
	status int
	code   string
}{
	{secrets.ErrOff, http.StatusConflict, CodeSecretsOff},
	{secrets.ErrExists, http.StatusConflict, CodeSecretsExists},
	{secrets.ErrKeyMissing, http.StatusConflict, CodeSecretsKeyMissing},
	{secrets.ErrRemote, http.StatusServiceUnavailable, CodeSecretsRemote},
	{secrets.ErrNotReady, http.StatusConflict, CodeSecretsNotReady},
	{secrets.ErrChanged, http.StatusConflict, CodeSecretsChanged},
	{secrets.ErrUndecided, http.StatusConflict, CodeSecretsUndecided},
	{secrets.ErrConfig, http.StatusConflict, CodeSecretsConfig},
	{secrets.ErrName, http.StatusBadRequest, CodeSecretsName},
	{secrets.ErrRecipient, http.StatusBadRequest, CodeSecretsRecipient},
	{secrets.ErrClassic, http.StatusBadRequest, CodeSecretsClassic},
	{secrets.ErrDuplicate, http.StatusConflict, CodeSecretsDuplicate},
	{secrets.ErrTooMany, http.StatusConflict, CodeSecretsTooMany},
	{secrets.ErrUnknown, http.StatusNotFound, CodeSecretsUnknown},
	{secrets.ErrOwn, http.StatusConflict, CodeSecretsOwn},
	{secrets.ErrFile, http.StatusBadRequest, CodeSecretsFile},
	{secrets.ErrForeign, http.StatusConflict, CodeSecretsForeign},
	{secrets.ErrNoKey, http.StatusConflict, CodeSecretsUnreadable},
}

var lineCodes = map[string]string{
	secrets.ReasonLine: CodeSecretsLine, secrets.ReasonQuote: CodeSecretsQuote, secrets.ReasonName: CodeSecretsReserved,
	secrets.ReasonBinary: CodeSecretsBinary, secrets.ReasonEscape: CodeSecretsDiffers,
}

func (s *Secrets) fail(w http.ResponseWriter, err error) {
	params := map[string]string{}
	var fe *secrets.FileError
	if errors.As(err, &fe) {
		params["path"] = fe.Path
	}
	var le *secrets.LineError
	if errors.As(err, &le) {
		params["line"] = strconv.Itoa(le.Line)
		httpserver.WriteError(w, http.StatusConflict, lineCodes[le.Reason], params)
		return
	}
	if params["path"] == secrets.ConfigPath {
		httpserver.WriteError(w, http.StatusConflict, CodeSecretsConfig, params)
		return
	}
	for _, e := range secretsErrors {
		if errors.Is(err, e.err) {
			httpserver.WriteError(w, e.status, e.code, params)
			return
		}
	}
	if errors.Is(err, context.Canceled) {
		httpserver.WriteError(w, http.StatusServiceUnavailable, codeInternal, nil)
		return
	}
	code := CodeRepoUnwritable
	if errors.Is(err, secrets.ErrSops) || errors.Is(err, secrets.ErrMissing) {
		code = CodeSecretsProgram
	}
	if !errors.Is(err, repo.ErrClosed) {
		s.Log.Error("an action of the encryption failed inside rosdock; see the error and check the data directory", logx.KeyArea, "secrets", "err", err)
	}
	httpserver.WriteError(w, http.StatusInternalServerError, code, params)
}

func (s *Secrets) done(w http.ResponseWriter, err error) {
	if err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// result answers an action on the recipients with the files that could not be encrypted again.
func (s *Secrets) result(w http.ResponseWriter, res secrets.Result, err error) {
	if err != nil {
		s.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

// Get is GET /api/secrets.
func (s *Secrets) Get(w http.ResponseWriter, r *http.Request) {
	st, err := s.Svc.Status(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, st)
}

// CreateKey is POST /api/confirm/secrets/key.
func (s *Secrets) CreateKey(w http.ResponseWriter, r *http.Request) {
	s.done(w, s.Svc.CreateKey(r.Context(), actorOf(r)))
}

// shownRequest names the keys that the page showed, so that nobody confirms others.
type shownRequest struct {
	Shown []string `json:"shown"`
}

// KeyBackedUp is POST /api/confirm/secrets/key-backed-up.
func (s *Secrets) KeyBackedUp(w http.ResponseWriter, r *http.Request) {
	var req shownRequest
	if httpserver.ReadJSON(w, r, maxBody, &req) {
		res, err := s.Svc.ConfirmKey(r.Context(), req.Shown, actorOf(r))
		s.result(w, res, err)
	}
}

type recipientRequest struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

// AddRecipient is POST /api/confirm/secrets/recipients.
func (s *Secrets) AddRecipient(w http.ResponseWriter, r *http.Request) {
	var req recipientRequest
	if httpserver.ReadJSON(w, r, maxBody, &req) {
		res, err := s.Svc.AddRecipient(r.Context(), req.Name, req.Key, actorOf(r))
		s.result(w, res, err)
	}
}

// RemoveRecipient is DELETE /api/confirm/secrets/recipients/{id}.
func (s *Secrets) RemoveRecipient(w http.ResponseWriter, r *http.Request) {
	res, err := s.Svc.RemoveRecipient(r.Context(), r.PathValue("id"), actorOf(r))
	s.result(w, res, err)
}

type reviewRequest struct {
	Accept bool     `json:"accept"`
	Shown  []string `json:"shown"`
}

// Review is POST /api/confirm/secrets/recipients/review: the decision about keys that came with
// a change of .sops.yaml.
func (s *Secrets) Review(w http.ResponseWriter, r *http.Request) {
	var req reviewRequest
	if httpserver.ReadJSON(w, r, maxBody, &req) {
		res, err := s.Svc.Decide(r.Context(), req.Accept, req.Shown, actorOf(r))
		s.result(w, res, err)
	}
}

type encryptRequest struct {
	Paths []string `json:"paths"`
}

// Encrypt is POST /api/secrets/encrypt.
func (s *Secrets) Encrypt(w http.ResponseWriter, r *http.Request) {
	var req encryptRequest
	if httpserver.ReadJSON(w, r, maxSecretsBody, &req) {
		s.done(w, s.Svc.EncryptFiles(r.Context(), req.Paths, actorOf(r)))
	}
}
