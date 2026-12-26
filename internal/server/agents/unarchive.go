package agents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Restoring an entry of the archive as a stack (D-189): the folder moves back, to the host it
// was on or another, under its name or another, in one commit. Its files go as they are, the
// .env still encrypted (one rule of .sops.yaml holds for every .env, so another host reads it
// too); what the archive kept for it goes into the file of the host under the new name. The
// files were in the repository before: gitleaks does not look again, and the archive refused a
// value of the .env written readable into a file. The host checks the stack on the draft.

// UnarchiveRequest brings the entry From/Entry of the archive back as the stack Host/Stack.
type UnarchiveRequest struct {
	From, Entry string
	Host, Stack string
	// Values are values for the variables its Compose files read that its .env does not set,
	// as for a new stack; they go into its .env, encrypted.
	Values map[string]string
	Actor  string
}

func (q UnarchiveRequest) check() error {
	if q.Actor == "" {
		return &InvalidError{Msg: "actor missing"}
	}
	if names.Agent(q.From) != nil || names.Stack(q.Entry) != nil {
		return &InvalidError{Msg: "entry: not a valid name"}
	}
	if names.Agent(q.Host) != nil || names.Stack(q.Stack) != nil {
		return &InvalidError{Msg: "host or stack: not a valid name"}
	}
	return checkValues(q.Values)
}

// Unarchive restores an entry of the archive as a stack. As for a new stack, a request that lacks
// values gets them named (Missing) and nothing moves, and the error of Compose comes back
// without a commit. Saved names the files of the stack.
func (r *Registry) Unarchive(ctx context.Context, q UnarchiveRequest) (CreateResult, error) {
	res := CreateResult{SaveResult: newSaveResult(), Missing: []string{}}
	if err := q.check(); err != nil {
		return res, err
	}
	ctx, cancel := detach(ctx)
	defer cancel()
	if _, err := r.editTarget(ctx, q.Host, q.Stack, ""); errors.Is(err, ErrStackNotFound) {
		return res, ErrArchiveNotFound // no commit: no archive either
	} else if err != nil {
		return res, err
	}
	head, src, err := r.archiveTargetOf(ctx, q.From, q.Entry)
	if err != nil {
		return res, err
	}
	switch taken, err := r.StackTaken(ctx, q.Host, q.Stack); {
	case err != nil:
		return res, err
	case taken != "":
		return res, &StackTakenError{Where: taken}
	}
	r.mu.Lock()
	busy := r.openJobOf(q.Host, q.Stack) != nil
	r.mu.Unlock()
	if busy {
		return res, ErrStackBusy
	}
	entries, err := head.Tree(ctx, src)
	if err != nil {
		return res, err
	}
	files := make([]string, 0, len(entries))
	var reads []write // the files a Compose file may be, for the variables they read
	for _, e := range entries {
		rel := strings.TrimPrefix(e.Path, src+"/")
		files = append(files, rel)
		if e.Type != "blob" || e.Mode == "120000" || e.Size > maxEditFile || !yamlName(rel) {
			continue
		}
		data, err := head.ReadEntry(ctx, e)
		if err != nil {
			return res, err
		}
		reads = append(reads, write{rel: rel, data: data})
	}
	// What the .env of the entry sets counts as given; a value of the request may not set it
	// again. Its names need its key, as deploying it does.
	envPath := src + "/" + envName
	have, err := r.envValuesAt(ctx, head, envPath)
	if err != nil {
		return res, refuse(CodeDeployDecrypt, envName, err)
	}
	known := make(map[string]string, len(have)+len(q.Values))
	for n := range have {
		known[n] = ""
	}
	for n, v := range q.Values {
		if _, ok := have[n]; ok {
			return res, &InvalidError{Msg: "values: the .env sets " + strconv.Quote(n) + " already"}
		}
		known[n] = v
	}
	missing, _ := missingValues(reads, known)
	if len(missing) > MaxNewValues {
		return res, &InvalidError{Msg: fmt.Sprintf("the Compose files read %d variables that the .env does not set; at most %d can be given", len(missing), MaxNewValues)}
	}
	if len(missing) > 0 {
		res.Missing = missing
		return res, nil
	}
	dir := StackDir(q.Host, q.Stack)
	edit := repo.Edit{Write: map[string]repo.File{}, Move: map[string]string{src: dir}}
	if len(q.Values) > 0 {
		cur, err := head.ReadFile(ctx, envPath)
		if err != nil && !errors.Is(err, repo.ErrNotFound) {
			return res, err
		}
		env, err := r.movedEnv(ctx, cur, q.Values, nil)
		if err != nil {
			return res, err
		}
		edit.Write[dir+"/"+envName] = repo.File{Data: env} // after the move, in its place
	}
	kept, err := r.takeKept(ctx, head, q, &edit)
	if err != nil {
		return res, err
	}
	draft, err := r.o.Repo.Draft(ctx, head.Commit, edit)
	if err != nil {
		return res, err
	}
	if res.Error, res.ErrorHidden, err = r.checkDraft(ctx, q.Host, q.Stack, draft, q.Actor); err != nil || res.Error != "" || res.ErrorHidden {
		return res, err
	}
	// What the check saw must still be what the commit builds on.
	watch := []string{src, ArchiveKeptPath(q.From), dir, rosdockyml.AgentPath(q.Host), rosdockyml.GlobalPath}
	seen := map[string]string{}
	for _, p := range watch {
		if seen[p], err = oidAt(ctx, head, p); err != nil {
			return res, err
		}
	}
	p := map[string]string{"folder": src, "agent": q.Host, "stack": q.Stack}
	commit, err := r.o.Repo.Commit(ctx, repo.Change{Action: ActionUnarchiveStack, Author: q.Actor, Trigger: q.Actor,
		Build: func(ctx context.Context, cur *repo.Snapshot) (repo.Edit, error) {
			if cur == nil {
				return repo.Edit{}, ErrEditorChanged
			}
			if cur.Commit != head.Commit {
				for _, p := range watch {
					oid, err := oidAt(ctx, cur, p)
					if err != nil {
						return repo.Edit{}, err
					}
					if oid != seen[p] {
						return repo.Edit{}, ErrEditorChanged
					}
				}
			}
			return repo.Edit{Write: maps.Clone(edit.Write), Delete: slices.Clone(edit.Delete), Move: maps.Clone(edit.Move),
				Subject: r.o.Msgs.Must("commit.stack.unarchived", p)}, nil
		}})
	if err != nil {
		return res, err
	}
	res.Commit, res.Saved = commit, files
	r.ReloadConfig(ctx)
	entry := audit.Entry{Level: audit.Info, Code: audit.StackUnarchived, Agent: q.Host, Stack: q.Stack, Actor: q.Actor, Result: audit.OK, Commit: commit,
		Params: map[string]string{"stack": q.Stack, "folder": src, "files": strconv.Itoa(len(files)), "values": strconv.Itoa(len(q.Values)),
			"kept": strconv.FormatBool(kept)}}
	if err := r.o.Audit.Record(context.WithoutCancel(ctx), entry); err != nil {
		r.log.Error("the audit entry of a restored stack could not be written; the stack is restored", logx.KeyArea, "audit",
			"agent", q.Host, "stack", q.Stack, "commit", commit, "err", err)
	}
	return res, nil
}

// takeKept adds to e what moves the part of the kept file of the archive for the entry into the
// file of the host, under the name of the stack (D-189), and drops what the file of the host and
// the global file hold for the files of a removed stack of that name, as a new stack does. It
// says whether the kept file had a part. A file whose settings cannot be read stays as it is:
// one of the host then fails the check of the host, which names it.
func (r *Registry) takeKept(ctx context.Context, head *repo.Snapshot, q UnarchiveRequest, e *repo.Edit) (bool, error) {
	read := func(p string) ([]byte, error) {
		b, err := head.ReadFile(ctx, p)
		if errors.Is(err, repo.ErrNotFound) {
			return nil, nil
		}
		return b, err
	}
	kp := ArchiveKeptPath(q.From)
	kept, err := read(kp)
	if err != nil {
		return false, err
	}
	var left rosdockyml.StackLeft
	if kept != nil {
		if left, err = rosdockyml.LeftOf(kept, q.Entry); err != nil {
			left = rosdockyml.StackLeft{}
		}
	}
	own := rosdockyml.AgentPath(q.Host)
	file, err := read(own)
	if err != nil {
		return false, err
	}
	next := file
	if next != nil {
		if clean, err := rosdockyml.DropStack(next, q.Stack); err == nil {
			next = clean
		}
	}
	if !left.Empty() {
		if next == nil {
			next = rosdockyml.NewAgentFile(q.Host)
		}
		put, err := rosdockyml.PutStack(next, q.Stack, left)
		if err != nil {
			return false, nil // the file of the host cannot be read: the check of the host names it
		}
		next = put
		clean, err := rosdockyml.DropStack(kept, q.Entry)
		if err != nil {
			return false, err
		}
		if rosdockyml.Blank(clean) {
			e.Delete = append(e.Delete, kp)
		} else {
			e.Write[kp] = repo.File{Data: clean}
		}
	}
	if next != nil && !bytes.Equal(next, file) {
		e.Write[own] = repo.File{Data: next}
	}
	global, err := read(rosdockyml.GlobalPath)
	if err != nil {
		return false, err
	}
	if global != nil {
		if clean, err := rosdockyml.DropGlobalFiles(global, q.Host, q.Stack); err == nil && !bytes.Equal(clean, global) {
			e.Write[rosdockyml.GlobalPath] = repo.File{Data: clean}
		}
	}
	return !left.Empty(), nil
}
