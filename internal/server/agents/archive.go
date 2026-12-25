package agents

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/repo"
)

// The archive (D-189): stacks that were removed into _archive/<host>/<name>/, read like the
// files of a stack and deleted for good with a commit. A host folder of the archive may name a
// host that is gone; its entries stay until someone deletes them.

// ErrArchiveNotFound: the archive has no entry of that host and name.
var ErrArchiveNotFound = errors.New("agents: no such entry in the archive")

// maxArchiveList bounds the entries listed; each costs a read of the history.
const maxArchiveList = 500

// ArchiveEntry is one archived stack.
type ArchiveEntry struct {
	Host string `json:"host"`
	Name string `json:"name"`
	// Archived is the commit that last changed the entry, normally the one that archived it.
	Archived time.Time `json:"archived"`
	Actor    string    `json:"actor"`
	Commit   string    `json:"commit"`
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
	log, err := head.Log(ctx, dir, 0, 1)
	if err != nil {
		return item, err
	}
	if len(log) > 0 {
		item.Archived, item.Actor, item.Commit = log[0].At, log[0].Author, log[0].Commit
		item.WithoutVolumes = log[0].Action == ActionArchiveStackNoData
	}
	return item, nil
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

// ArchiveFile reads one file of an archived stack, with the refusals of EditorFile.
func (r *Registry) ArchiveFile(ctx context.Context, host, name, rel string) (*FileContent, error) {
	head, dir, err := r.archiveTargetOf(ctx, host, name)
	if err != nil {
		return nil, err
	}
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
			e := repo.Edit{Subject: r.o.Msgs.Must("commit.stack.archiveDeleted", map[string]string{"folder": dir})}
			for _, f := range files {
				e.Delete = append(e.Delete, f.Path)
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
