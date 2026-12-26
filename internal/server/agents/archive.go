package agents

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/hostrun"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// The archive (D-189): stacks that were removed into _archive/<host>/<name>/, read like the
// files of a stack and deleted for good with a commit. A host folder of the archive may name a
// host that is gone; its entries stay until someone deletes them.

// ErrArchiveNotFound: the archive has no entry of that host and name.
var ErrArchiveNotFound = errors.New("agents: no such entry in the archive")

// maxArchiveList bounds the entries listed; each costs a read of the history.
const maxArchiveList = 500

// maxArchiveLog bounds the commits of an entry read to find the one that archived it.
const maxArchiveLog = 100

// ArchiveEntry is one archived stack.
type ArchiveEntry struct {
	Host string `json:"host"`
	Name string `json:"name"`
	// Archived is the commit that archived the entry; past maxArchiveLog changes in the archive
	// (or none rosdock wrote), the oldest one read.
	Archived time.Time `json:"archived"`
	Actor    string    `json:"actor"`
	Commit   string    `json:"commit"`
	// Changed is the last change of the entry in the archive, after it was archived.
	Changed *time.Time `json:"changed,omitempty"`
	// WithoutVolumes: the volumes of the stack were deleted with it.
	WithoutVolumes bool `json:"without_volumes,omitzero"`
	Files          int  `json:"files"`
}

// ArchiveList is the archive at the head of the repository.
type ArchiveList struct {
	Commit    string         `json:"commit,omitempty"`
	Items     []ArchiveEntry `json:"items"`
	Truncated bool           `json:"truncated,omitzero"`
}

// archiveKeptFile is the file in the archive folder of a host that keeps what the settings of
// the host held for the files of its entries, under the name of the entry: the names moved
// into their .env and the findings hidden in them (D-189), in the form of the file of a host.
// Its "_" keeps it apart from the entries.
const archiveKeptFile = "_kept.yml"

// keptHeader starts a new kept file.
const keptHeader = "# Kept by rosdock for the archived stacks of this host: the names moved into their .env and the\n" +
	"# findings hidden in their files, under the name of the entry. Names only, never a value.\n"

// ArchiveKeptPath is the kept file of the archive of host.
func ArchiveKeptPath(host string) string {
	return ArchiveDir + "/" + host + "/" + archiveKeptFile
}

// ArchiveFolder is the folder of the entry name of host.
func ArchiveFolder(host, name string) string {
	return ArchiveDir + "/" + host + "/" + name
}

// Archive lists the archived stacks, the newest first.
func (r *Registry) Archive(ctx context.Context) (*ArchiveList, error) {
	if !r.canDeploy() {
		return nil, ErrNoRepository
	}
	out := &ArchiveList{Items: []ArchiveEntry{}}
	head := r.o.Repo.Head()
	if head == nil {
		return out, nil
	}
	out.Commit = head.Commit
	hosts, err := head.List(ctx, ArchiveDir)
	if err != nil {
		return nil, err
	}
	// The cut comes in the order of the folders, before the sort by date: past maxArchiveList
	// entries the list is a part, which Truncated says.
	for _, h := range hosts {
		if out.Truncated {
			break
		}
		host := strings.TrimPrefix(h.Path, ArchiveDir+"/")
		if h.Type != "tree" || names.Agent(host) != nil {
			continue
		}
		entries, err := head.List(ctx, ArchiveDir+"/"+host)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			name := strings.TrimPrefix(e.Path, ArchiveDir+"/"+host+"/")
			if e.Type != "tree" || names.Stack(name) != nil {
				continue
			}
			if len(out.Items) == maxArchiveList {
				out.Truncated = true
				break
			}
			item, err := archiveEntry(ctx, head, host, name)
			if err != nil {
				return nil, err
			}
			out.Items = append(out.Items, item)
		}
	}
	slices.SortStableFunc(out.Items, func(a, b ArchiveEntry) int { return b.Archived.Compare(a.Archived) })
	return out, nil
}

func archiveEntry(ctx context.Context, head *repo.Snapshot, host, name string) (ArchiveEntry, error) {
	dir := ArchiveFolder(host, name)
	item := ArchiveEntry{Host: host, Name: name}
	files, err := head.Tree(ctx, dir)
	if err != nil {
		return item, err
	}
	item.Files = len(files)
	// The newest commit that archived the entry, not the newest change: an edit in the archive
	// keeps the date and the mark without data (D-189). Mostly the newest commit is that one, so
	// one is read first. An entry deleted for good or restored before ends the search: the
	// commit after it began the entry there is now, also when it came there by hand.
	log, err := head.Log(ctx, dir, 0, 1)
	if err != nil {
		return item, err
	}
	if len(log) == 0 {
		return item, nil
	}
	if !archiving(log[0].Action) {
		if log, err = head.Log(ctx, dir, 0, maxArchiveLog); err != nil {
			return item, err
		}
	}
	at := len(log) - 1
	for i, c := range log {
		if archiving(c.Action) {
			at = i
			break
		}
		if gone(c.Action) {
			at = max(i-1, 0)
			break
		}
	}
	a := log[at]
	item.Archived, item.Actor, item.Commit = a.At, a.Author, a.Commit
	item.WithoutVolumes = a.Action == ActionArchiveStackNoData
	if at > 0 {
		item.Changed = &log[0].At
	}
	return item, nil
}

// ofThisEntry says whether a commit that deleted a file below dir is an edit of the entry there
// now: an edit in the archive, newer than an entry of the same name deleted for good or
// restored before. The history is read as far as the list of the archive reads it
// (maxArchiveLog).
func ofThisEntry(ctx context.Context, head *repo.Snapshot, dir string) (func(repo.LogEntry) bool, error) {
	log, err := head.Log(ctx, dir, 0, maxArchiveLog)
	if err != nil {
		return nil, err
	}
	var newer map[string]bool
	for i, c := range log {
		if gone(c.Action) {
			newer = map[string]bool{}
			for _, n := range log[:i] {
				newer[n.Commit] = true
			}
			break
		}
	}
	return func(c repo.LogEntry) bool {
		return c.Action == ActionEditArchivedStack && (newer == nil || newer[c.Commit])
	}, nil
}

// gone says whether a commit of this action ended an entry of the archive: deleted for good or
// brought back as a stack. What came before belongs to another entry of the name.
func gone(action string) bool {
	return action == ActionDeleteArchivedStack || action == ActionUnarchiveStack
}

// archiving says whether a commit of this action archived a stack.
func archiving(action string) bool {
	return action == ActionArchiveStack || action == ActionArchiveStackNoData
}

// archiveTargetOf checks host and name of an entry and returns the head and its folder.
func (r *Registry) archiveTargetOf(ctx context.Context, host, name string) (*repo.Snapshot, string, error) {
	if names.Agent(host) != nil || names.Stack(name) != nil {
		return nil, "", &InvalidError{Msg: "host or name: not a valid name"}
	}
	if !r.canDeploy() {
		return nil, "", ErrNoRepository
	}
	head := r.o.Repo.Head()
	dir := ArchiveFolder(host, name)
	if head == nil {
		return nil, "", ErrArchiveNotFound
	}
	files, err := head.Tree(ctx, dir)
	if err != nil {
		return nil, "", err
	}
	if len(files) == 0 {
		return nil, "", ErrArchiveNotFound
	}
	return head, dir, nil
}

// ArchiveFiles lists the files of an archived stack, as EditorFiles does for a stack.
func (r *Registry) ArchiveFiles(ctx context.Context, host, name string) (*StackFiles, error) {
	head, dir, err := r.archiveTargetOf(ctx, host, name)
	if err != nil {
		return nil, err
	}
	out, err := filesAt(ctx, head, dir)
	if err != nil {
		return nil, err
	}
	// Only files deleted by an edit of this entry: those of an entry deleted for good before,
	// with the same name, belong to another entry.
	mine, err := ofThisEntry(ctx, head, dir)
	if err != nil {
		return nil, err
	}
	if out.Deleted, err = deletedFiles(ctx, head, dir, mine); err != nil {
		return nil, err
	}
	return out, nil
}

// ArchiveFile reads one file of an archived stack, with the refusals of EditorFile.
func (r *Registry) ArchiveFile(ctx context.Context, host, name, rel string) (*FileContent, error) {
	head, dir, err := r.archiveTargetOf(ctx, host, name)
	if err != nil {
		return nil, err
	}
	return fileAt(ctx, head, dir, rel)
}

// filesAt lists the files of the folder dir at head, as the archive and the templates show them:
// without the deleted files.
func filesAt(ctx context.Context, head *repo.Snapshot, dir string) (*StackFiles, error) {
	entries, err := head.Tree(ctx, dir)
	if err != nil {
		return nil, err
	}
	out := &StackFiles{Commit: head.Commit, Files: []EditorFile{}, Deleted: []DeletedFile{}}
	for _, e := range entries {
		rel := strings.TrimPrefix(e.Path, dir+"/")
		why := entryWhy(rel, e)
		f := EditorFile{Path: rel, Size: max(e.Size, 0), Executable: e.Mode == "100755", Settings: settingsFile(rel), Why: why}
		if why != WhySecret && e.Type == "blob" {
			f.OID = e.OID
		}
		out.Files = append(out.Files, f)
	}
	slices.SortFunc(out.Files, func(a, b EditorFile) int { return strings.Compare(a.Path, b.Path) })
	if len(out.Files) > maxListFiles {
		out.Files, out.Truncated = out.Files[:maxListFiles], true
	}
	return out, nil
}

// fileAt reads one file of the folder dir at head, with the refusals of EditorFile.
func fileAt(ctx context.Context, head *repo.Snapshot, dir, rel string) (*FileContent, error) {
	if why := nameWhy(rel); why != "" {
		return nil, &EditRefusedError{Path: rel, Why: why}
	}
	e, err := head.Entry(ctx, dir+"/"+rel)
	if errors.Is(err, repo.ErrNotFound) || err == nil && e.Type == "tree" {
		return nil, ErrFileGone
	}
	if err != nil {
		return nil, err
	}
	if why := entryWhy(rel, e); why != "" {
		return nil, &EditRefusedError{Path: rel, Why: why}
	}
	b, err := head.ReadEntry(ctx, e)
	if err != nil {
		return nil, err
	}
	if why := contentWhy(b); why != "" {
		return nil, &EditRefusedError{Path: rel, Why: why}
	}
	return &FileContent{Path: rel, Commit: head.Commit, OID: e.OID, Executable: e.Mode == "100755", Content: string(b)}, nil
}

// SaveArchived saves files of an archived stack in one commit (D-189, B2.4 PR 2a), with the
// checks of SaveFiles except the check of the host: no file changed since the person read it, and
// gitleaks found nothing. A finding cannot be saved on purpose here, as hiding it belongs to
// the settings of a host, and no value of the .env of the entry may stand readable in a file.
func (r *Registry) SaveArchived(ctx context.Context, q SaveRequest) (SaveResult, error) {
	res := newSaveResult()
	if err := q.check(); err != nil {
		return res, err
	}
	if len(q.Reasons) > 0 {
		return res, &InvalidError{Msg: "reasons: a finding cannot be saved in the archive"}
	}
	ctx, cancel := detach(ctx)
	defer cancel()
	head, _, err := r.archiveTargetOf(ctx, q.Host, q.Stack)
	if err != nil {
		return res, err
	}
	if q.Base != head.Commit {
		if ok, err := r.o.Repo.Adopted(ctx, q.Base); err != nil || !ok {
			return res, ErrCommitUnknown
		}
	}
	s := saving{host: q.Host, stack: q.Stack, actor: q.Actor, oids: map[string]string{}, archive: true}
	for _, f := range q.Files {
		s.files = append(s.files, write{rel: f.Path, data: []byte(f.Content), del: f.Delete})
		s.oids[f.Path] = f.OID
	}
	return r.save(ctx, s)
}

// checkArchivedValues refuses a file written into the entry at dir in which a value of its .env
// (at least hostrun.MinSecret bytes) stands readable more often than in the file before, as D-165
// does for a stack: the archive keeps no list of moved names, so every value counts, but a value
// such as the name of a database may stand in an image too, and was there before. A .env that
// cannot be decrypted refuses saving.
func (r *Registry) checkArchivedValues(ctx context.Context, head, draft *repo.Snapshot, edit repo.Edit, dir string) error {
	if len(edit.Write) == 0 {
		return nil
	}
	values, err := r.envValuesAt(ctx, draft, dir+"/"+envName)
	if err != nil {
		return refuse(CodeDeployDecrypt, envName, err)
	}
	var keys []string
	for _, n := range slices.Sorted(maps.Keys(values)) {
		if len(values[n]) >= hostrun.MinSecret {
			keys = append(keys, n)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	for _, full := range slices.Sorted(maps.Keys(edit.Write)) {
		rel, ok := strings.CutPrefix(full, dir+"/")
		if !ok || rel == envName {
			continue
		}
		cur, err := head.ReadFile(ctx, full)
		if err != nil && !errors.Is(err, repo.ErrNotFound) {
			return err
		}
		now, before := textOf(edit.Write[full].Data), textOf(cur)
		for _, n := range keys {
			if line := now.newlyReadable(before, values[n]); line > 0 {
				return &MoveError{Path: rel, Line: line, Name: n, Why: MoveElsewhere}
			}
		}
	}
	return nil
}

// DeleteArchived deletes an entry of the archive for good, with one commit; the person
// reconfirmed (5.2). The history of the repository still has it.
func (r *Registry) DeleteArchived(ctx context.Context, host, name, actor string) error {
	if _, _, err := r.archiveTargetOf(ctx, host, name); err != nil {
		return err
	}
	dir := ArchiveFolder(host, name)
	_, err := r.o.Repo.Commit(ctx, repo.Change{Action: ActionDeleteArchivedStack, Author: actor, Trigger: actor,
		Build: func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
			files, err := head.Tree(ctx, dir)
			if err != nil {
				return repo.Edit{}, err
			}
			if len(files) == 0 {
				return repo.Edit{}, ErrArchiveNotFound // deleted meanwhile
			}
			e := repo.Edit{Write: map[string]repo.File{}, Subject: r.o.Msgs.Must("commit.stack.archiveDeleted", map[string]string{"folder": dir})}
			for _, f := range files {
				e.Delete = append(e.Delete, f.Path)
			}
			// What the archive kept for the entry goes with it. A kept file whose settings cannot
			// be read stays as it is; one that Git cannot read stops the commit, as any file does.
			kp := ArchiveKeptPath(host)
			kept, err := head.ReadFile(ctx, kp)
			switch {
			case errors.Is(err, repo.ErrNotFound):
			case err != nil:
				return repo.Edit{}, err
			default:
				if clean, err := rosdockyml.DropStack(kept, name); err == nil && !bytes.Equal(clean, kept) {
					if rosdockyml.Blank(clean) {
						e.Delete = append(e.Delete, kp)
					} else {
						e.Write[kp] = repo.File{Data: clean}
					}
				}
			}
			return e, nil
		}})
	if err != nil {
		return err
	}
	_ = r.o.Audit.Record(context.WithoutCancel(ctx), audit.Entry{Level: audit.Warn, Code: audit.StackArchiveDeleted, Agent: host, Stack: name,
		Actor: actor, Result: audit.OK, Params: map[string]string{"stack": name, "folder": dir}})
	return nil
}
