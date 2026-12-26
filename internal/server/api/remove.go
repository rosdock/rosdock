package api

import (
	"cmp"
	"errors"
	"net/http"
	"slices"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/stacks"
)

// Removing a stack and its archive from the browser (B2.4, D-189): the preview names what goes
// (containers, and the volumes if the person chooses them); the remove is a queued job behind
// a reconfirmation and the typed name of the stack. The archive is read like the files of a
// stack, and an entry is deleted for good behind a reconfirmation too.

// Codes of removing that the API adds to those of package agents.
const (
	CodeRemoveInvalid = "remove.invalid"
	// CodeRemoveNameMismatch: the typed name is not that of the stack or the archive entry.
	CodeRemoveNameMismatch = "remove.name_mismatch"
	CodeArchiveNotFound    = "archive.not_found"
)

// RemoveInput is the body of POST /api/confirm/stacks/{agent}/{stack}/remove.
type RemoveInput struct {
	// Confirm is the name of the stack, typed by the person.
	Confirm string `json:"confirm"`
	Archive bool   `json:"archive"`
	Volumes bool   `json:"volumes"`
}

// RemovePreview is what removing the stack takes away, as the host last told it.
type RemovePreview struct {
	// Project is the name Compose uses for the stack.
	Project    string   `json:"project"`
	Containers []string `json:"containers"`
	// Volumes are the volumes that Compose made for the project: those that down --volumes
	// deletes. Volumes marked external and those of other projects are never among them.
	Volumes []protocol.Volume `json:"volumes"`
	// InRepo: the repository has the folder of the stack, so it can be archived.
	InRepo bool   `json:"in_repo"`
	Deploy string `json:"deploy"`
	// VolumesSure: a container in the folder of the stack or a deploy of rosdock there ties the
	// project to it, so the host takes --volumes; without, it refuses (remove.volumes_unsure).
	VolumesSure bool `json:"volumes_sure"`
}

// RemovePreview is GET /api/stacks/{agent}/{stack}/remove/preview.
func (x *StacksAPI) RemovePreview(w http.ResponseWriter, r *http.Request) {
	hs, h, ok := x.host(w, r)
	if !ok {
		return
	}
	name := r.PathValue("stack")
	i := slices.IndexFunc(h.Stacks, func(s stacks.Stack) bool { return s.Name == name && !s.Outside })
	if i < 0 {
		httpserver.WriteError(w, http.StatusNotFound, CodeStackNotFound, nil)
		return
	}
	s := h.Stacks[i]
	out := RemovePreview{Project: cmp.Or(s.Project, s.Name), Containers: []string{}, Volumes: []protocol.Volume{},
		InRepo: s.State != stacks.NotInRepo, Deploy: x.View.Reg.DeployState(hs.Info.Name)}
	if o := hs.Objects; o != nil {
		for _, c := range o.Containers {
			if c.Labels[labelProject] == out.Project {
				out.Containers = append(out.Containers, c.Name)
			}
		}
		for _, v := range o.Volumes {
			if v.Labels[labelProject] == out.Project {
				out.Volumes = append(out.Volumes, v)
			}
		}
	}
	if s.Containers > 0 {
		out.VolumesSure = true
	} else if last, _, err := x.View.Reg.LastDeploy(r.Context(), hs.Info.Name, name); err == nil && last != "" {
		out.VolumesSure = true
	}
	slices.Sort(out.Containers)
	slices.SortFunc(out.Volumes, func(a, b protocol.Volume) int { return cmp.Compare(a.Name, b.Name) })
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// labelProject is the label of Compose that names the project of a container or volume.
const labelProject = "com.docker.compose.project"

// RemoveConfirmed is POST /api/confirm/stacks/{agent}/{stack}/remove: 202 with the job.
func (x *StacksAPI) RemoveConfirmed(w http.ResponseWriter, r *http.Request) {
	var in RemoveInput
	if !httpserver.ReadJSON(w, r, 4096, &in) {
		return
	}
	if in.Confirm != r.PathValue("stack") {
		httpserver.WriteError(w, http.StatusBadRequest, CodeRemoveNameMismatch, nil)
		return
	}
	id, err := x.View.Reg.Remove(r.Context(), agents.RemoveRequest{Host: r.PathValue("agent"), Stack: r.PathValue("stack"),
		Archive: in.Archive, Volumes: in.Volumes, Actor: actorOf(r)})
	switch {
	case err == nil:
		httpserver.WriteJSON(w, http.StatusAccepted, DeployAnswer{Job: id})
	case errors.Is(err, agents.ErrInvalid):
		httpserver.WriteError(w, http.StatusBadRequest, CodeRemoveInvalid, nil)
	case errors.Is(err, agents.ErrRemoveNotInRepo):
		httpserver.WriteError(w, http.StatusConflict, agents.CodeRemoveNotInRepo, nil)
	default:
		x.deployFail(w, "", err)
	}
}

// Archive is GET /api/archive.
func (x *StacksAPI) Archive(w http.ResponseWriter, r *http.Request) {
	out, err := x.View.Reg.Archive(r.Context())
	if err != nil {
		x.archiveFail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// ArchiveFiles is GET /api/archive/{agent}/{name}/files.
func (x *StacksAPI) ArchiveFiles(w http.ResponseWriter, r *http.Request) {
	out, err := x.View.Reg.ArchiveFiles(r.Context(), r.PathValue("agent"), r.PathValue("name"))
	if err != nil {
		x.archiveFail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// ArchiveFile is GET /api/archive/{agent}/{name}/files/{path...}.
func (x *StacksAPI) ArchiveFile(w http.ResponseWriter, r *http.Request) {
	out, err := x.View.Reg.ArchiveFile(r.Context(), r.PathValue("agent"), r.PathValue("name"), r.PathValue("path"))
	if err != nil {
		x.archiveFail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// ArchiveSave is PUT /api/archive/{agent}/{name}/files: files of an archived stack in one
// commit, with the checks of saving but the check of the host (D-189); the body is that of
// Save, without reasons.
func (x *StacksAPI) ArchiveSave(w http.ResponseWriter, r *http.Request) {
	if !x.saving.take() {
		httpserver.WriteError(w, http.StatusConflict, CodeEditorBusy, nil)
		return
	}
	defer x.saving.free()
	var in SaveInput
	if !httpserver.ReadJSON(w, r, maxSaveBody, &in) {
		return
	}
	q := agents.SaveRequest{Host: r.PathValue("agent"), Stack: r.PathValue("name"), Base: in.Base, Reasons: in.Reasons, Actor: actorOf(r)}
	if len(in.Files) > protocol.MaxPayloadFiles {
		httpserver.WriteError(w, http.StatusBadRequest, CodeEditorInvalid, map[string]string{"message": "files: too many"})
		return
	}
	for _, f := range in.Files {
		q.Files = append(q.Files, agents.SaveFile{Path: f.Path, OID: f.OID, Content: f.Content, Delete: f.Delete})
	}
	res, err := x.View.Reg.SaveArchived(r.Context(), q)
	if err != nil {
		x.archiveFail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

// ArchiveRestore is POST /api/archive/{agent}/{name}/files/restore: a file that an edit in the
// archive deleted, back as it was, in one commit; the body is that of Restore, without reasons.
func (x *StacksAPI) ArchiveRestore(w http.ResponseWriter, r *http.Request) {
	if !x.saving.take() {
		httpserver.WriteError(w, http.StatusConflict, CodeEditorBusy, nil)
		return
	}
	defer x.saving.free()
	var in RestoreInput
	if !httpserver.ReadJSON(w, r, 64<<10, &in) {
		return
	}
	res, err := x.View.Reg.RestoreArchived(r.Context(), agents.RestoreRequest{Host: r.PathValue("agent"), Stack: r.PathValue("name"),
		Path: in.Path, Reasons: in.Reasons, Actor: actorOf(r)})
	if err != nil {
		x.archiveFail(w, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

// ArchiveDeleteInput is the body of POST /api/confirm/archive/{agent}/{name}/delete.
type ArchiveDeleteInput struct {
	Confirm string `json:"confirm"`
}

// ArchiveDeleteConfirmed is POST /api/confirm/archive/{agent}/{name}/delete: 204.
func (x *StacksAPI) ArchiveDeleteConfirmed(w http.ResponseWriter, r *http.Request) {
	var in ArchiveDeleteInput
	if !httpserver.ReadJSON(w, r, 4096, &in) {
		return
	}
	if in.Confirm != r.PathValue("name") {
		httpserver.WriteError(w, http.StatusBadRequest, CodeRemoveNameMismatch, nil)
		return
	}
	if err := x.View.Reg.DeleteArchived(r.Context(), r.PathValue("agent"), r.PathValue("name"), actorOf(r)); err != nil {
		x.archiveFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (x *StacksAPI) archiveFail(w http.ResponseWriter, err error) {
	if errors.Is(err, agents.ErrArchiveNotFound) {
		httpserver.WriteError(w, http.StatusNotFound, CodeArchiveNotFound, nil)
		return
	}
	x.editorFail(w, err)
}
