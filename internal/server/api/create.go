package api

import (
	"net/http"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/httpserver"
)

// A new stack (6.6, D-189) and the templates it can start from, read only.

// Codes of a new stack.
const (
	CodeStackTaken       = "stack.taken" // params: where (agents.TakenRepo, TakenHost)
	CodeTemplateNotFound = "template.not_found"
)

// CreateInput is the body of POST /api/stacks/{agent}/{stack}/create.
type CreateInput struct {
	Files   SaveFiles   `json:"files"`
	Values  NewValues   `json:"values"`
	Reasons SaveReasons `json:"reasons"`
	Source  string      `json:"source"`
	// From is the stack a copy was made of (source copy).
	From *agents.CopyFrom `json:"from"`
}

// NewValues are the values of the .env of a new stack, name → value, read one by one.
type NewValues map[string]string

// UnmarshalJSON reads the object one value at a time and stops after the most a stack takes.
func (m *NewValues) UnmarshalJSON(b []byte) error {
	out, err := boundedMap(b, agents.MaxNewValues, "values")
	*m = out
	return err
}

// maxNewBody bounds the body of creating: the files of a save and the values, with room for the
// escapes of JSON.
const maxNewBody = maxSaveBody + 2*agents.MaxNewValues*agents.MaxNewValue

// TakenAnswer says whether the host has a stack of the name: "repo", "host" or "".
type TakenAnswer struct {
	Taken string `json:"taken"`
}

// Taken is GET /api/stacks/{agent}/{stack}/taken: whether a new stack can have the name.
func (x *StacksAPI) Taken(w http.ResponseWriter, r *http.Request) {
	taken, err := x.View.Reg.StackTaken(r.Context(), r.PathValue("agent"), r.PathValue("stack"))
	if err != nil {
		x.editorFail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, TakenAnswer{Taken: taken})
}

// Create is POST /api/stacks/{agent}/{stack}/create: a new stack in one commit, after the checks
// of saving. An answer without commit saved nothing: missing values, conflicts, leaks or the
// error of Compose say why.
func (x *StacksAPI) Create(w http.ResponseWriter, r *http.Request) {
	if !x.saving.take() {
		httpserver.WriteError(w, http.StatusConflict, CodeEditorBusy, nil)
		return
	}
	defer x.saving.free()
	var in CreateInput
	if !httpserver.ReadJSON(w, r, maxNewBody, &in) {
		return
	}
	q := agents.CreateRequest{Host: r.PathValue("agent"), Stack: r.PathValue("stack"), Values: in.Values, Reasons: in.Reasons,
		Source: in.Source, From: in.From, Actor: actorOf(r)}
	if len(in.Files) > protocol.MaxPayloadFiles {
		httpserver.WriteError(w, http.StatusBadRequest, CodeEditorInvalid, map[string]string{"message": "files: too many"})
		return
	}
	for _, f := range in.Files {
		q.Files = append(q.Files, agents.SaveFile{Path: f.Path, OID: f.OID, Content: f.Content, Delete: f.Delete})
	}
	res, err := x.View.Reg.CreateStack(r.Context(), q)
	if err != nil {
		x.editorFail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

// Templates is GET /api/templates: the folders of _templates/.
func (x *StacksAPI) Templates(w http.ResponseWriter, r *http.Request) {
	out, err := x.View.Reg.Templates(r.Context())
	if err != nil {
		x.editorFail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// TemplateFiles is GET /api/templates/{name}/files.
func (x *StacksAPI) TemplateFiles(w http.ResponseWriter, r *http.Request) {
	out, err := x.View.Reg.TemplateFiles(r.Context(), r.PathValue("name"))
	if err != nil {
		x.editorFail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// TemplateFile is GET /api/templates/{name}/files/{path...}.
func (x *StacksAPI) TemplateFile(w http.ResponseWriter, r *http.Request) {
	out, err := x.View.Reg.TemplateFile(r.Context(), r.PathValue("name"), r.PathValue("path"))
	if err != nil {
		x.editorFail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// UnarchiveInput is the body of POST /api/archive/{agent}/{name}/unarchive: where the entry goes
// and the values its Compose files need that its .env does not set.
type UnarchiveInput struct {
	Host   string    `json:"host"`
	Stack  string    `json:"stack"`
	Values NewValues `json:"values"`
}

// maxUnarchiveBody bounds the body of restoring: the names and the values, with room for the
// escapes of JSON.
const maxUnarchiveBody = 4<<10 + 2*agents.MaxNewValues*agents.MaxNewValue

// Unarchive is POST /api/archive/{agent}/{name}/unarchive: the entry back as a stack, in one
// commit, after the check of the host. An answer without commit moved nothing: missing values
// or the error of Compose say why.
func (x *StacksAPI) Unarchive(w http.ResponseWriter, r *http.Request) {
	if !x.saving.take() {
		httpserver.WriteError(w, http.StatusConflict, CodeEditorBusy, nil)
		return
	}
	defer x.saving.free()
	var in UnarchiveInput
	if !httpserver.ReadJSON(w, r, maxUnarchiveBody, &in) {
		return
	}
	res, err := x.View.Reg.Unarchive(r.Context(), agents.UnarchiveRequest{From: r.PathValue("agent"), Entry: r.PathValue("name"),
		Host: in.Host, Stack: in.Stack, Values: in.Values, Actor: actorOf(r)})
	if err != nil {
		x.archiveFail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}
