package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/httpserver"
)

// The editor (B2.3, prompt 6.5, D-188): the files of a stack in the repository, saving several in
// one commit after the check of the host (D-183), restoring a deleted file, and the history and
// the changes of a commit, read only. The answers never hold the content of a file with secrets.

// Codes of the editor.
const (
	CodeEditorInvalid  = "editor.invalid"
	CodeEditorRefused  = "editor.refused"   // params: path, why (agents.Why…)
	CodeEditorNotFound = "editor.not_found" // the file is not at that commit, or is no deleted file of the stack
	CodeEditorCommit   = "editor.commit_unknown"
	CodeEditorChanged  = "editor.changed" // the stack changed in the repository while the host checked it
	CodeEditorBusy     = "editor.busy"    // another save or restore runs on the server
	// CodeEditorSecret begins the codes of a rule of D-165 that a file saved breaks: then comes
	// agents.MoveElsewhere, MoveEnvFile or MoveUsed.
	CodeEditorSecret = "editor.secret."
)

// SaveFileInput is one file of PUT /api/stacks/{agent}/{stack}/files.
type SaveFileInput struct {
	Path string `json:"path"`
	// OID is the object of the file as it was read (oid of the list or of the file), "" for a
	// new file.
	OID     string `json:"oid"`
	Content string `json:"content"`
	Delete  bool   `json:"delete"`
}

// SaveInput is the body of PUT /api/stacks/{agent}/{stack}/files.
type SaveInput struct {
	// Base is the commit the files were read at (commit of the list or of the file).
	Base    string      `json:"base"`
	Files   SaveFiles   `json:"files"`
	Reasons SaveReasons `json:"reasons"`
}

// RestoreInput is the body of POST /api/stacks/{agent}/{stack}/files/restore.
type RestoreInput struct {
	Path    string      `json:"path"`
	Reasons SaveReasons `json:"reasons"`
}

// maxSaveBody fits the files a deploy carries, with room for the escapes of JSON.
const maxSaveBody = 2*protocol.MaxPayloadBytes + 1<<20

// maxSaveEntries is how many files and reasons one body may name: what a deploy carries. Reading
// stops after that many, before the rest of the body becomes values (M-AVAIL-01).
const maxSaveEntries = protocol.MaxPayloadFiles

// SaveFiles is the list of files of a save, read one by one and at most maxSaveEntries.
type SaveFiles []SaveFileInput

// UnmarshalJSON reads the list one file at a time and stops after maxSaveEntries.
func (l *SaveFiles) UnmarshalJSON(b []byte) error {
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		*l = nil
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return errors.New("files: a list")
	}
	var out SaveFiles
	for dec.More() {
		if len(out) == maxSaveEntries {
			return fmt.Errorf("files: at most %d", maxSaveEntries)
		}
		var f SaveFileInput
		if err := dec.Decode(&f); err != nil {
			return err
		}
		out = append(out, f)
	}
	*l = out
	return nil
}

// SaveReasons are the reasons of a save, path → reason, read one by one and at most
// maxSaveEntries.
type SaveReasons map[string]string

// UnmarshalJSON reads the object one reason at a time and stops after maxSaveEntries.
func (m *SaveReasons) UnmarshalJSON(b []byte) error {
	out, err := boundedMap(b, maxSaveEntries, "reasons")
	*m = out
	return err
}

// boundedMap reads an object of texts one entry at a time and stops after most of them, before
// the rest of the body becomes values; nil for null.
func boundedMap(b []byte, most int, what string) (map[string]string, error) {
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New(what + ": an object")
	}
	out := map[string]string{}
	for n := 0; dec.More(); n++ {
		if n == most {
			return nil, fmt.Errorf("%s: at most %d", what, most)
		}
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := t.(string)
		if !ok {
			return nil, errors.New(what + ": a text as name")
		}
		var v string
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out[key] = v
	}
	return out, nil
}

// editorSlot lets one save or restore run at a time on the server, from reading its body to the
// answer: each holds its files several times in memory and runs gitleaks and the check of a
// host (M-AVAIL-01). Another one meanwhile is answered at once with editor.busy rather than
// waiting: its body would run into the ReadTimeout of the server while it waits. A body that
// comes slowly holds the slot at most that long.
type editorSlot struct {
	once sync.Once
	ch   chan struct{}
}

// take takes the slot, false if another has it.
func (s *editorSlot) take() bool {
	s.once.Do(func() { s.ch = make(chan struct{}, 1) })
	select {
	case s.ch <- struct{}{}:
		return true
	default:
		return false
	}
}

func (s *editorSlot) free() { <-s.ch }

// Files is GET /api/stacks/{agent}/{stack}/files: the files of the stack at the head of the
// repository, without content, and the deleted files that can be restored.
func (x *StacksAPI) Files(w http.ResponseWriter, r *http.Request) {
	out, err := x.View.Reg.EditorFiles(r.Context(), r.PathValue("agent"), r.PathValue("stack"))
	if err != nil {
		x.editorFail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// File is GET /api/stacks/{agent}/{stack}/files/{path...}?commit=: one file with its content, at
// the head or at a commit rosdock took over.
func (x *StacksAPI) File(w http.ResponseWriter, r *http.Request) {
	out, err := x.View.Reg.EditorFile(r.Context(), r.PathValue("agent"), r.PathValue("stack"), r.PathValue("path"), r.URL.Query().Get("commit"))
	if err != nil {
		x.editorFail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// History is GET /api/stacks/{agent}/{stack}/history?offset=&limit=: the commits that changed the
// stack, the newest first, at most 100 a page (50 without limit).
func (x *StacksAPI) History(w http.ResponseWriter, r *http.Request) {
	offset, limit := 0, 50
	for name, p := range map[string]*int{"offset": &offset, "limit": &limit} {
		if s := r.URL.Query().Get(name); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil {
				httpserver.WriteError(w, http.StatusBadRequest, CodeEditorInvalid, map[string]string{"message": name + ": a number"})
				return
			}
			*p = n
		}
	}
	out, err := x.View.Reg.EditorHistory(r.Context(), r.PathValue("agent"), r.PathValue("stack"), offset, limit)
	if err != nil {
		x.editorFail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// Commit is GET /api/stacks/{agent}/{stack}/commits/{sha}: what the commit changed in the stack,
// each file with its content before and after.
func (x *StacksAPI) Commit(w http.ResponseWriter, r *http.Request) {
	out, err := x.View.Reg.EditorCommit(r.Context(), r.PathValue("agent"), r.PathValue("stack"), r.PathValue("sha"))
	if err != nil {
		x.editorFail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// Save is PUT /api/stacks/{agent}/{stack}/files: the files in one commit, after the check of the
// host. An answer without commit saved nothing: conflicts, leaks or the error of Compose say why.
func (x *StacksAPI) Save(w http.ResponseWriter, r *http.Request) {
	if !x.saving.take() {
		httpserver.WriteError(w, http.StatusConflict, CodeEditorBusy, nil)
		return
	}
	defer x.saving.free()
	var in SaveInput
	if !httpserver.ReadJSON(w, r, maxSaveBody, &in) {
		return
	}
	q := agents.SaveRequest{Host: r.PathValue("agent"), Stack: r.PathValue("stack"), Base: in.Base, Reasons: in.Reasons, Actor: actorOf(r)}
	if len(in.Files) > protocol.MaxPayloadFiles {
		httpserver.WriteError(w, http.StatusBadRequest, CodeEditorInvalid, map[string]string{"message": "files: too many"})
		return
	}
	for _, f := range in.Files {
		q.Files = append(q.Files, agents.SaveFile{Path: f.Path, OID: f.OID, Content: f.Content, Delete: f.Delete})
	}
	res, err := x.View.Reg.SaveFiles(r.Context(), q)
	if err != nil {
		x.editorFail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

// Restore is POST /api/stacks/{agent}/{stack}/files/restore: a deleted file back as it was before
// it was deleted, in one commit, with the checks of saving.
func (x *StacksAPI) Restore(w http.ResponseWriter, r *http.Request) {
	if !x.saving.take() {
		httpserver.WriteError(w, http.StatusConflict, CodeEditorBusy, nil)
		return
	}
	defer x.saving.free()
	var in RestoreInput
	if !httpserver.ReadJSON(w, r, 64<<10, &in) {
		return
	}
	res, err := x.View.Reg.RestoreFile(r.Context(), agents.RestoreRequest{Host: r.PathValue("agent"), Stack: r.PathValue("stack"),
		Path: in.Path, Reasons: in.Reasons, Actor: actorOf(r)})
	if err != nil {
		x.editorFail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

// editorFail answers an error of the editor.
func (x *StacksAPI) editorFail(w http.ResponseWriter, err error) {
	var inv *agents.InvalidError
	var ref *agents.EditRefusedError
	var me *agents.MoveError
	var de *agents.DeployError
	var cf *agents.CheckFailedError
	var ce *agents.CannotDeployError
	var taken *agents.StackTakenError
	var le *agents.EnvLineError
	switch {
	case errors.Is(err, context.Canceled):
		return // the browser is gone
	case errors.As(err, &inv):
		httpserver.WriteError(w, http.StatusBadRequest, CodeEditorInvalid, map[string]string{"message": clip(inv.Msg, 300)})
	case errors.As(err, &ref):
		httpserver.WriteError(w, http.StatusUnprocessableEntity, CodeEditorRefused, map[string]string{"path": clip(ref.Path, 300), "why": ref.Why})
	case errors.As(err, &me):
		httpserver.WriteError(w, http.StatusConflict, CodeEditorSecret+me.Why, moveDetails(me))
	case errors.As(err, &de):
		httpserver.WriteError(w, http.StatusUnprocessableEntity, de.Code, deployParams(de.Params))
	case errors.As(err, &cf):
		httpserver.WriteError(w, http.StatusBadGateway, CodeDeployCheckFailed, map[string]string{"code": cf.Code})
	case errors.As(err, &taken):
		httpserver.WriteError(w, http.StatusConflict, CodeStackTaken, map[string]string{"where": taken.Where})
	case errors.As(err, &le): // a line of the .env that cannot take the values; never the line itself
		httpserver.WriteError(w, http.StatusConflict, lineCodes[le.Reason], map[string]string{"path": le.Path, "line": strconv.Itoa(le.Line)})
	case errors.Is(err, agents.ErrTemplateNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeTemplateNotFound, nil)
	case errors.Is(err, agents.ErrJobExpired):
		httpserver.WriteError(w, http.StatusBadGateway, CodeDeployCheckFailed, map[string]string{"code": protocol.ResultExpired})
	case errors.Is(err, agents.ErrNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
	case errors.Is(err, agents.ErrStackNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeStackNotFound, nil)
	case errors.Is(err, agents.ErrFileGone), errors.Is(err, agents.ErrNotDeleted):
		httpserver.WriteError(w, http.StatusNotFound, CodeEditorNotFound, nil)
	case errors.Is(err, agents.ErrCommitUnknown):
		httpserver.WriteError(w, http.StatusNotFound, CodeEditorCommit, nil)
	case errors.Is(err, agents.ErrEditorChanged):
		httpserver.WriteError(w, http.StatusConflict, CodeEditorChanged, nil)
	case errors.As(err, &ce), errors.Is(err, agents.ErrNoRepository), errors.Is(err, agents.ErrStackBusy):
		httpserver.WriteError(w, http.StatusConflict, agents.CodeOf(err), nil)
	case errors.Is(err, agents.ErrUnreachable):
		httpserver.WriteError(w, http.StatusServiceUnavailable, CodeAgentUnreachable, nil)
	case errors.Is(err, agents.ErrCheckUnavailable):
		httpserver.WriteError(w, http.StatusServiceUnavailable, CodeStacksCheckUnavailable, nil)
	default:
		internalError(x.View, w, "the files of a stack could not be read or saved; check the data directory", err)
	}
}
