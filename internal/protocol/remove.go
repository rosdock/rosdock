package protocol

import "fmt"

// Removing a stack (prompt 6.9, B2.4, D-189). stack.remove is queued like stack.deploy, one job
// per stack: the host stops and removes the services of the stack with `docker compose down`,
// the volumes of the stack only when a person chose so, then deletes the files that rosdock
// wrote and that are unchanged since. Data folders and every other file stay. The server
// archives or deletes the folder of the stack in the repository once the host is done. An agent
// before B2.4 answers job.kind_unknown.
const KindStackRemove = "stack.remove"

// StepDown is the step of a remove that runs `docker compose down`.
const StepDown = "down"

// RemoveParams are the params of stack.remove. The stack is that of the descriptor.
type RemoveParams struct {
	// Volumes removes the volumes the stack created as well (`down --volumes`): never external
	// volumes or those of another project. Without it every volume stays.
	Volumes bool `json:"volumes,omitzero"`
}

// RemoveData is the data of the result of stack.remove.
type RemoveData struct {
	// Project is the name of the Compose project that was taken down.
	Project string `json:"project,omitempty"`
	// Removed counts the files rosdock deleted; Kept are those it left because they changed on
	// the host since it wrote them (5.6).
	Removed int      `json:"removed,omitzero"`
	Kept    []string `json:"kept,omitzero"`
	// Folder reports that the folder of the stack is gone: nothing else was in it.
	Folder bool `json:"folder,omitzero"`
}

// Check checks the form and the limits of the data.
func (d *RemoveData) Check() error {
	if (d.Project != "" && !ValidProject(d.Project)) || d.Removed < 0 || d.Removed > MaxPayloadFiles || len(d.Kept) > MaxPayloadFiles {
		return fmt.Errorf("%w: remove", ErrPayload)
	}
	for _, p := range d.Kept {
		if !ValidStackPath(p) {
			return fmt.Errorf("%w: remove.kept", ErrPayload)
		}
	}
	return nil
}

// ValidProject reports whether s is a name of a Compose project: lower-case letters, digits,
// "-" and "_", starting with a letter or a digit, as Compose itself takes it.
func ValidProject(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case (c == '-' || c == '_') && i > 0:
		default:
			return false
		}
	}
	return true
}
