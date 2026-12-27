package agents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/leaks"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/secretmove"
	"github.com/rosdock/rosdock/internal/server/secrets"
	"github.com/rosdock/rosdock/internal/server/stacks"
	"github.com/rosdock/rosdock/internal/stackfiles"
)

// The editor (prompt 6.5, D-183, D-188): the files of a stack are read from the repository and
// saved in one commit, exactly as typed, after gitleaks and the check of the host (stack.check on
// a draft of the new state) found nothing against them. Saving names the state it was edited
// from; a file that changed in the repository since is never overwritten. Files with secrets
// (.env files, names for passwords and keys, encrypted content) are neither shown nor written
// here: they have a page of their own. The history and the changes of a commit are read only;
// a deleted file can be restored, an old state of a file that exists cannot.

// Why a file cannot be edited (EditRefusedError.Why, EditorFile.Why).
const (
	WhySecret    = "secret"    // an environment file, a name for passwords or keys, or encrypted content
	WhyReserved  = "reserved"  // a file with a meaning for sops or Git, or of rosdock in a subfolder (stacks.Reserved)
	WhyLink      = "link"      // a symbolic link in the repository
	WhySubmodule = "submodule" // a submodule
	WhyTooLarge  = "too_large" // above protocol.MaxPayloadFile
	WhyBinary    = "binary"    // not UTF-8 text, or with a NUL byte
	WhyName      = "name"      // a name rosdock does not take, or a path that a file or folder of the stack blocks
)

// Errors of the editor.
var (
	// ErrEditorChanged: the repository changed in the stack while the new state was checked.
	ErrEditorChanged = errors.New("agents: the files of the stack changed in the repository while they were checked")
	// ErrCommitUnknown: the repository does not have the commit, or did not take it over (6.3).
	ErrCommitUnknown = errors.New("agents: no such commit in the repository")
	// ErrNotDeleted: the file to restore exists, or was never deleted.
	ErrNotDeleted = errors.New("agents: the file is not a deleted file of the stack")
)

// EditRefusedError says why a file cannot be read or written in the editor.
type EditRefusedError struct{ Path, Why string }

func (e *EditRefusedError) Error() string {
	return "agents: " + strconv.Quote(clipPath(e.Path)) + " cannot be edited: " + e.Why
}

// Bounds of the editor: what one deploy carries (5.16).
const (
	maxEditFiles   = protocol.MaxPayloadFiles
	maxEditFile    = protocol.MaxPayloadFile
	maxEditBytes   = protocol.MaxPayloadBytes
	maxDeletedList = protocol.MaxStackFiles
)

// Bounds for a folder or a commit that the remote filled with more files than a stack can
// deploy: the list ends after maxListFiles (Truncated), a commit shows the text of the first
// maxDiffFiles files. Variables for the tests.
var (
	maxListFiles = 2000
	maxDiffFiles = maxEditFiles
)

// EditorFile is a file of a stack in the repository, without its content.
type EditorFile struct {
	Path string `json:"path"`
	// OID is the Git object of the content: the checksum that saving names as the state it was
	// edited from. Not for a file secret by its name: of a short password it is a hash to test
	// guesses against. A file under an ordinary name whose content sops encrypted has it, as the
	// list does not read contents and the hash of encrypted content tells nothing.
	OID        string `json:"oid,omitempty"`
	Size       int64  `json:"size"`
	Executable bool   `json:"executable,omitzero"`
	// Settings: a file of rosdock (_rosdock.yml, .rosdockignore), which never goes to the host.
	Settings bool `json:"settings,omitzero"`
	Editable bool `json:"editable"`
	// Why says why it is not editable, as far as its name, kind and size tell; that the
	// content is text and not encrypted shows only when it is read.
	Why string `json:"why,omitempty"`
}

// DeletedFile is a file the stack had and that a commit deleted: it can be restored.
type DeletedFile struct {
	Path   string    `json:"path"`
	Commit string    `json:"commit"` // the commit that deleted it
	At     time.Time `json:"at"`
}

// StackFiles is the answer of the list of files: the head they were read at, the files and the
// deleted files that can be restored.
type StackFiles struct {
	Commit    string        `json:"commit"`
	Files     []EditorFile  `json:"files"`
	Deleted   []DeletedFile `json:"deleted"`
	Truncated bool          `json:"truncated,omitzero"` // more than maxListFiles files
}

// FileContent is one file at a commit. At a commit before the head, Content has the values of
// the secret files the stack has now blacked out (Masked, D-188): it is for reading only.
type FileContent struct {
	Path       string `json:"path"`
	Commit     string `json:"commit"`
	OID        string `json:"oid"`
	Executable bool   `json:"executable,omitzero"`
	Content    string `json:"content"`
	Masked     bool   `json:"masked,omitzero"`
}

// settingsFile reports whether rel is a file of rosdock that the editor writes: the settings
// of the stack and its list of ignored files, right in the folder of the stack.
func settingsFile(rel string) bool {
	return rel == rosdockyml.FileName || rel == stacks.IgnoreFile
}

// nameWhy says why the editor does not take a file by its name, "" if it does.
func nameWhy(rel string) string {
	switch {
	case !protocol.ValidStackPath(rel) || !repo.ValidPath(rel) || strings.HasPrefix(path.Base(rel), ".rosdock-"):
		return WhyName
	case settingsFile(rel):
		return ""
	case stacks.Reserved(rel):
		return WhyReserved
	case protocol.EnvFile(rel) || stackfiles.Secret(rel):
		return WhySecret
	}
	return ""
}

// entryWhy says why the editor does not take an entry of the repository, "" if it does.
func entryWhy(rel string, e repo.Entry) string {
	switch {
	case e.Mode == "160000" || e.Type == "commit":
		return WhySubmodule
	case e.Mode == "120000":
		return WhyLink
	case e.Type == "tree":
		return WhyName // a folder where a file was, or the other way round
	case e.Type != "blob" || (e.Mode != "100644" && e.Mode != "100755"):
		return WhyLink
	}
	if why := nameWhy(rel); why != "" {
		return why
	}
	if e.Size > maxEditFile {
		return WhyTooLarge
	}
	return ""
}

// contentWhy says why the editor does not take a content, "" if it does: encrypted content (by
// sops, in any format) holds secrets, and only text survives the way through the browser.
func contentWhy(b []byte) string {
	switch {
	case secrets.Encrypted(b) || bytes.Contains(b, []byte("ENC[AES256_GCM,")):
		return WhySecret
	case !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0:
		return WhyBinary
	}
	return ""
}

// editTarget checks host and stack and returns the snapshot to read: commit, or the head for "".
func (r *Registry) editTarget(ctx context.Context, host, stack, commit string) (*repo.Snapshot, error) {
	if names.Agent(host) != nil || names.Stack(stack) != nil {
		return nil, &InvalidError{Msg: "host or stack: not a valid name"}
	}
	r.mu.Lock()
	a := r.host(host)
	r.mu.Unlock()
	if a == nil {
		return nil, ErrNotFound
	}
	if !r.canDeploy() {
		return nil, ErrNoRepository
	}
	head := r.o.Repo.Head()
	if head == nil {
		return nil, ErrStackNotFound
	}
	if commit == "" || commit == head.Commit {
		return head, nil
	}
	if !repo.ValidOID(commit) {
		return nil, &InvalidError{Msg: "commit: a full commit ID"}
	}
	if ok, err := r.o.Repo.Adopted(ctx, commit); err != nil || !ok {
		return nil, ErrCommitUnknown
	}
	return r.o.Repo.At(commit), nil
}

// EditorFiles lists the files of a stack at the head of the repository, and the deleted files that
// can be restored. ErrStackNotFound when the repository has none.
func (r *Registry) EditorFiles(ctx context.Context, host, stack string) (*StackFiles, error) {
	snap, err := r.editTarget(ctx, host, stack, "")
	if err != nil {
		return nil, err
	}
	dir := host + "/" + stack
	entries, err := snap.Tree(ctx, dir)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, ErrStackNotFound
	}
	out := &StackFiles{Commit: snap.Commit, Files: []EditorFile{}, Deleted: []DeletedFile{}}
	for _, e := range entries {
		rel := strings.TrimPrefix(e.Path, dir+"/")
		why := entryWhy(rel, e)
		f := EditorFile{Path: rel, Size: max(e.Size, 0), Executable: e.Mode == "100755", Settings: settingsFile(rel), Editable: why == "", Why: why}
		if why != WhySecret && e.Type == "blob" {
			f.OID = e.OID
		}
		out.Files = append(out.Files, f)
	}
	slices.SortFunc(out.Files, func(a, b EditorFile) int { return strings.Compare(a.Path, b.Path) })
	if len(out.Files) > maxListFiles {
		out.Files, out.Truncated = out.Files[:maxListFiles], true
	}
	if out.Deleted, err = deletedFiles(ctx, snap, dir, nil); err != nil {
		return nil, err
	}
	return out, nil
}

// deletedFiles lists the files below dir that a commit deleted and snap lacks, for restoring;
// with keep set, only those whose deleting commit it keeps.
func deletedFiles(ctx context.Context, snap *repo.Snapshot, dir string, keep func(repo.LogEntry) bool) ([]DeletedFile, error) {
	deleted, err := snap.Deleted(ctx, dir)
	if err != nil {
		return nil, err
	}
	var paths []string
	for p := range deleted {
		if rel, ok := strings.CutPrefix(p, dir+"/"); ok && nameWhy(rel) == "" {
			paths = append(paths, p) // only below the stack, as for the history
		}
	}
	slices.Sort(paths)
	paths = paths[:min(len(paths), maxDeletedList)]
	commits := make([]string, 0, len(paths))
	for _, p := range paths {
		if !slices.Contains(commits, deleted[p]) {
			commits = append(commits, deleted[p])
		}
	}
	info, err := snap.Describe(ctx, commits)
	if err != nil {
		return nil, err
	}
	by := map[string]repo.LogEntry{}
	for _, c := range info {
		by[c.Commit] = c
	}
	out := []DeletedFile{}
	for _, p := range paths {
		c := by[deleted[p]]
		if keep != nil && !keep(c) {
			continue
		}
		out = append(out, DeletedFile{Path: strings.TrimPrefix(p, dir+"/"), Commit: deleted[p], At: c.At})
	}
	return out, nil
}

// EditorFile reads one file of a stack at commit ("" for the head). A file with secrets, a link or
// a file that is not text is refused with an *EditRefusedError, ErrFileGone if the commit does not
// have it.
func (r *Registry) EditorFile(ctx context.Context, host, stack, rel, commit string) (*FileContent, error) {
	snap, err := r.editTarget(ctx, host, stack, commit)
	if err != nil {
		return nil, err
	}
	if why := nameWhy(rel); why != "" {
		return nil, &EditRefusedError{Path: rel, Why: why}
	}
	e, err := snap.Entry(ctx, host+"/"+stack+"/"+rel)
	if errors.Is(err, repo.ErrNotFound) || err == nil && e.Type == "tree" {
		return nil, ErrFileGone
	}
	if err != nil {
		return nil, err
	}
	if why := entryWhy(rel, e); why != "" {
		return nil, &EditRefusedError{Path: rel, Why: why}
	}
	b, err := snap.ReadEntry(ctx, e)
	if err != nil {
		return nil, err
	}
	if why := contentWhy(b); why != "" {
		return nil, &EditRefusedError{Path: rel, Why: why}
	}
	out := &FileContent{Path: rel, Commit: snap.Commit, OID: e.OID, Executable: e.Mode == "100755", Content: string(b)}
	if head := r.o.Repo.Head(); head == nil || snap.Commit != head.Commit {
		// An old text may hold a value from before it was moved into the .env (D-163, D-165).
		m, err := r.historyMasker(ctx, host, stack)
		if err != nil {
			return nil, err
		}
		if out.Content, out.Masked = m.apply(out.Content); out.Masked {
			// The object is a hash of the text before it was blacked out: of a short password, a
			// hash to test guesses against. An old text is for reading only and needs none.
			out.OID = ""
		}
	}
	return out, nil
}

// StackHistory is a page of the commits that changed a stack.
type StackHistory struct {
	Items []repo.LogEntry `json:"items"`
	Total int             `json:"total"`
}

// EditorHistory returns the commits up to the head that changed the stack, the newest first:
// offset of them skipped, at most limit (1 to 100). Paths are relative to the stack.
func (r *Registry) EditorHistory(ctx context.Context, host, stack string, offset, limit int) (*StackHistory, error) {
	snap, err := r.editTarget(ctx, host, stack, "")
	if err != nil {
		return nil, err
	}
	if offset < 0 || limit < 1 || limit > 100 {
		return nil, &InvalidError{Msg: "offset and limit: offset from 0, limit from 1 to 100"}
	}
	dir := host + "/" + stack
	total, err := snap.Count(ctx, dir)
	if err != nil {
		return nil, err
	}
	items, err := snap.Log(ctx, dir, offset, limit)
	if err != nil {
		return nil, err
	}
	for i := range items {
		// git log names only paths below the folder (pathspec, no renames); the check keeps it so.
		changes := items[i].Changes[:0]
		for _, d := range items[i].Changes {
			if rel, ok := strings.CutPrefix(d.Path, dir+"/"); ok {
				d.Path = rel
				changes = append(changes, d)
			}
		}
		items[i].Changes = changes
	}
	return &StackHistory{Items: items, Total: total}, nil
}

// FileChange is one file of the stack that a commit changed, with the content before and after
// where the editor may show it.
type FileChange struct {
	Path   string `json:"path"`
	Status string `json:"status"` // repo.Added, Modified, Deleted, TypeChg
	OldOID string `json:"old_oid,omitempty"`
	NewOID string `json:"new_oid,omitempty"`
	// Old and New are the content before and after; nil where there is none or Why names why
	// it is not shown. The values of the secret files the stack has now are blacked out
	// in them (Masked, D-188).
	Old    *string `json:"old"`
	New    *string `json:"new"`
	Why    string  `json:"why,omitempty"`
	Masked bool    `json:"masked,omitzero"`
}

// CommitChanges is a commit with the changes it made to a stack.
type CommitChanges struct {
	Commit  string       `json:"commit"`
	Parent  string       `json:"parent,omitempty"`
	Author  string       `json:"author"`
	At      time.Time    `json:"at"`
	Subject string       `json:"subject"`
	Action  string       `json:"action,omitempty"`
	Trigger string       `json:"trigger,omitempty"`
	Files   []FileChange `json:"files"`
}

// maxDiffBytes bounds the content one answer of a commit carries; the files beyond have no
// content and WhyTooLarge.
const maxDiffBytes = 8 << 20

// EditorCommit returns what commit changed in the stack: each file with its content before and
// after, never that of a file with secrets. ErrCommitUnknown for a commit rosdock did not take
// over.
func (r *Registry) EditorCommit(ctx context.Context, host, stack, commit string) (*CommitChanges, error) {
	if commit == "" {
		return nil, &InvalidError{Msg: "commit: a full commit ID"}
	}
	snap, err := r.editTarget(ctx, host, stack, commit)
	if err != nil {
		return nil, err
	}
	dir := host + "/" + stack
	c, err := snap.Changes(ctx, dir)
	if errors.Is(err, repo.ErrNotFound) {
		return nil, ErrCommitUnknown
	}
	if err != nil {
		return nil, err
	}
	m, err := r.historyMasker(ctx, host, stack)
	if err != nil {
		return nil, err
	}
	out := &CommitChanges{Commit: c.Commit, Parent: c.Parent, Author: c.Author, At: c.At, Subject: c.Subject, Action: c.Action,
		Trigger: c.Trigger, Files: []FileChange{}}
	budget := maxDiffBytes
	// side reads one side of a change: its object, and its content where the editor shows it.
	side := func(s *repo.Snapshot, full, rel string) (oid string, text *string, why string, err error) {
		if s == nil {
			return "", nil, "", nil
		}
		e, err := s.Entry(ctx, full)
		if errors.Is(err, repo.ErrNotFound) {
			return "", nil, "", nil
		}
		if err != nil {
			return "", nil, "", err
		}
		if e.Type == "blob" {
			oid = e.OID
		}
		if why := entryWhy(rel, e); why != "" {
			return oid, nil, why, nil
		}
		if int(e.Size) > budget {
			return oid, nil, WhyTooLarge, nil
		}
		b, err := s.ReadEntry(ctx, e)
		if err != nil {
			return "", nil, "", err
		}
		if why := contentWhy(b); why != "" {
			if why == WhySecret {
				oid = ""
			}
			return oid, nil, why, nil
		}
		budget -= len(b)
		t := string(b)
		return oid, &t, "", nil
	}
	var parent *repo.Snapshot
	if c.Parent != "" {
		parent = r.o.Repo.At(c.Parent)
	}
	for i, d := range c.Changes {
		// diff-tree names only paths below the folder (pathspec, no renames); the check keeps it so.
		rel, ok := strings.CutPrefix(d.Path, dir+"/")
		if !ok {
			continue
		}
		fc := FileChange{Path: rel, Status: d.Status}
		if why := nameWhy(rel); why != "" {
			fc.Why = why // a file with secrets: not even its checksum
			out.Files = append(out.Files, fc)
			continue
		}
		if i >= maxDiffFiles {
			fc.Why = WhyTooLarge
			out.Files = append(out.Files, fc)
			continue
		}
		var why1, why2 string
		if fc.OldOID, fc.Old, why1, err = side(parent, d.Path, rel); err != nil {
			return nil, err
		}
		if fc.NewOID, fc.New, why2, err = side(snap, d.Path, rel); err != nil {
			return nil, err
		}
		if fc.Why = cmpOr(why1, why2); fc.Why != "" {
			fc.Old, fc.New = nil, nil
			if fc.Why == WhySecret {
				// One side is encrypted: the other may be the same file in plaintext, before sops
				// encrypted it, and its object a hash of a password. Unlike the list, which
				// shows only the object of the content of now.
				fc.OldOID, fc.NewOID = "", ""
			}
		}
		for _, t := range []*string{fc.Old, fc.New} {
			if t != nil {
				var hit bool
				if *t, hit = m.apply(*t); hit {
					fc.Masked = true
				}
			}
		}
		if fc.Masked {
			fc.OldOID, fc.NewOID = "", "" // hashes of the texts before they were blacked out
		}
		out.Files = append(out.Files, fc)
	}
	return out, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// SaveFile is one file to save: its content, or Delete. OID is the Git object of the file in the
// state it was edited from (EditorFile.OID, FileContent.OID), "" for a new file.
type SaveFile struct {
	Path    string
	OID     string
	Content string
	Delete  bool
}

// SaveRequest saves files of a stack in one commit. Base is the commit the files were read at.
type SaveRequest struct {
	Host, Stack, Base string
	Files             []SaveFile
	// Reasons save a file although gitleaks found something in it: path → reason. The finding
	// is hidden in the file of the host, as at a takeover (D-118).
	Reasons map[string]string
	Actor   string
}

// Conflict is a file that changed in the repository since the state the person edited: OID is
// the object it has now, "" if it is gone.
type Conflict struct {
	Path string `json:"path"`
	OID  string `json:"oid,omitempty"`
}

// SaveResult says what saving did. Without a commit nothing was saved: Conflicts, Leaks or
// Error say why, or nothing changed (Unchanged).
type SaveResult struct {
	Commit    string       `json:"commit,omitempty"`
	Saved     []string     `json:"saved"`
	Deleted   []string     `json:"deleted"`
	Conflicts []Conflict   `json:"conflicts"`
	Leaks     []leaks.Leak `json:"leaks"`
	// Error is what Compose said of the new state on the host (D-183), blacked out.
	Error string `json:"error,omitempty"`
	// ErrorHidden: Compose found an error, and its text is withheld as it held a part of a
	// value of a secret file (D-188).
	ErrorHidden bool     `json:"error_hidden,omitzero"`
	Unchanged   bool     `json:"unchanged,omitzero"`
	Hidden      []string `json:"hidden"`
	// Objects are the Git objects of the files saved, as the commit holds them: the page edits on
	// from them, never from a list read later, which may already hold a change of someone else.
	Objects map[string]string `json:"objects"`
}

func newSaveResult() SaveResult {
	return SaveResult{Saved: []string{}, Deleted: []string{}, Conflicts: []Conflict{}, Leaks: []leaks.Leak{}, Hidden: []string{}, Objects: map[string]string{}}
}

// write is a file as saving writes it.
type write struct {
	rel  string
	data []byte
	exec bool
	del  bool
}

// saving is what one save or restore does.
type saving struct {
	host, stack, actor string
	files              []write
	oids               map[string]string // path → the object the person saw, "" for none
	reasons            map[string]string
	restored           string // the commit that deleted the restored file; "" for a save
	// archive saves into the entry stack of host in the archive (D-189): without the check of
	// the host, as the stack runs nowhere, and without findings saved on purpose.
	archive bool
	// create makes a new stack (6.6): the repository must not have it. What the file of the
	// host holds for the files of a stack of the name that was removed goes (D-189).
	create bool
	source string // where the files of a new stack came from, for the audit log
	// extra are files that the server writes besides those of the person, by the path in the
	// stack: the encrypted .env of a new stack, with values of values names.
	extra  map[string]repo.File
	values int
	// moved are the names a copy takes along from the stack it was made of: path → names, put
	// into moved_secrets of the file of the host under the new name (D-165).
	moved map[string][]string
	// from is the stack a copy was made of, host/stack, or "none", for the audit log.
	from string
}

func (q SaveRequest) check() error {
	if q.Actor == "" {
		return &InvalidError{Msg: "actor missing"}
	}
	if !repo.ValidOID(q.Base) {
		return &InvalidError{Msg: "base: the full ID of the commit the files were read at"}
	}
	return checkFiles(q.Files, q.Reasons)
}

// checkFiles checks the files and reasons of a save or of a new stack.
func checkFiles(files []SaveFile, reasons map[string]string) error {
	if len(files) == 0 || len(files) > maxEditFiles {
		return &InvalidError{Msg: fmt.Sprintf("files: from 1 to %d", maxEditFiles)}
	}
	seen, total := map[string]bool{}, 0
	for _, f := range files {
		switch {
		case seen[f.Path]:
			return &InvalidError{Msg: "files: " + strconv.Quote(clipPath(f.Path)) + " twice"}
		case f.OID != "" && !repo.ValidOID(f.OID):
			return &InvalidError{Msg: "files: oid of " + strconv.Quote(clipPath(f.Path)) + ": the object the file was read as"}
		case f.Delete && (f.OID == "" || f.Content != ""):
			return &InvalidError{Msg: "files: a file to delete names its oid and no content"}
		case len(f.Content) > maxEditFile:
			return &EditRefusedError{Path: f.Path, Why: WhyTooLarge}
		}
		seen[f.Path] = true
		total += len(f.Content)
		if total > maxEditBytes {
			return &EditRefusedError{Path: f.Path, Why: WhyTooLarge}
		}
	}
	// A file where another of the same save would be a folder: writing both would keep only one.
	for _, a := range files {
		for _, b := range files {
			if strings.HasPrefix(b.Path, a.Path+"/") {
				return &EditRefusedError{Path: b.Path, Why: WhyName}
			}
		}
	}
	if len(reasons) > len(files) {
		return &InvalidError{Msg: "reasons: at most one for each file"}
	}
	for p, reason := range reasons {
		if !seen[p] {
			return &InvalidError{Msg: "reasons: " + strconv.Quote(clipPath(p)) + " is not saved"}
		}
		if err := rosdockyml.CheckReason(reason); err != nil {
			return invalid(err)
		}
	}
	return nil
}

// SaveFiles saves files of a stack in one commit after the checks of D-188: no file changed in the
// repository since Base, gitleaks found nothing without a reason, and the host checked the new
// state with docker compose config (D-183). The answer without a commit says why nothing was saved.
func (r *Registry) SaveFiles(ctx context.Context, q SaveRequest) (SaveResult, error) {
	res := newSaveResult()
	if err := q.check(); err != nil {
		return res, err
	}
	ctx, cancel := detach(ctx)
	defer cancel()
	if _, err := r.editTarget(ctx, q.Host, q.Stack, q.Base); err != nil {
		return res, err
	}
	s := saving{host: q.Host, stack: q.Stack, actor: q.Actor, oids: map[string]string{}, reasons: q.Reasons}
	for _, f := range q.Files {
		s.files = append(s.files, write{rel: f.Path, data: []byte(f.Content), del: f.Delete})
		s.oids[f.Path] = f.OID
	}
	return r.save(ctx, s)
}

// RestoreRequest restores a deleted file of a stack as it was before the commit that deleted it.
type RestoreRequest struct {
	Host, Stack, Path string
	Reasons           map[string]string // as in SaveRequest, for this one file
	Actor             string
}

// RestoreFile writes a deleted file of a stack back, in one commit, with the checks of saving.
// ErrNotDeleted if the stack has the file, or never had it.
func (r *Registry) RestoreFile(ctx context.Context, q RestoreRequest) (SaveResult, error) {
	return r.restore(ctx, q, false)
}

// RestoreArchived writes a file back that an edit in the archive deleted from an entry, in one
// commit, with the checks of SaveArchived (D-189): so that deleting files there loses nothing
// for good without the confirmation of deleting the entry. ErrNotDeleted as for RestoreFile.
func (r *Registry) RestoreArchived(ctx context.Context, q RestoreRequest) (SaveResult, error) {
	if len(q.Reasons) > 0 {
		return newSaveResult(), &InvalidError{Msg: "reasons: a finding cannot be saved in the archive"}
	}
	return r.restore(ctx, q, true)
}

func (r *Registry) restore(ctx context.Context, q RestoreRequest, archive bool) (SaveResult, error) {
	res := newSaveResult()
	if q.Actor == "" {
		return res, &InvalidError{Msg: "actor missing"}
	}
	if len(q.Reasons) > 1 {
		return res, &InvalidError{Msg: "reasons: only for the file restored"}
	}
	for p, reason := range q.Reasons {
		if p != q.Path {
			return res, &InvalidError{Msg: "reasons: only for the file restored"}
		}
		if err := rosdockyml.CheckReason(reason); err != nil {
			return res, invalid(err)
		}
	}
	ctx, cancel := detach(ctx)
	defer cancel()
	var head *repo.Snapshot
	var err error
	dir := q.Host + "/" + q.Stack
	if archive {
		head, dir, err = r.archiveTargetOf(ctx, q.Host, q.Stack)
	} else {
		head, err = r.editTarget(ctx, q.Host, q.Stack, "")
	}
	if err != nil {
		return res, err
	}
	if why := nameWhy(q.Path); why != "" {
		return res, &EditRefusedError{Path: q.Path, Why: why}
	}
	deleted, err := head.Deleted(ctx, dir)
	if err != nil {
		return res, err
	}
	by := deleted[dir+"/"+q.Path]
	if by == "" {
		return res, ErrNotDeleted
	}
	// Only a commit rosdock took over, and with it the one before it (6.3).
	if ok, err := r.o.Repo.Adopted(ctx, by); err != nil || !ok {
		return res, fmt.Errorf("agents: the commit of the deletion: %w", cmpErr(err, ErrNotDeleted))
	}
	info, err := head.Describe(ctx, []string{by})
	if err != nil || len(info) != 1 || info[0].Parent == "" {
		return res, fmt.Errorf("agents: the commit before the deletion: %w", cmpErr(err, ErrNotDeleted))
	}
	if archive {
		mine, err := ofThisEntry(ctx, head, dir)
		if err != nil {
			return res, err
		}
		if !mine(info[0]) {
			return res, ErrNotDeleted // a file of an entry deleted for good before, not of this one
		}
	}
	before := r.o.Repo.At(info[0].Parent)
	e, err := before.Entry(ctx, dir+"/"+q.Path)
	if err != nil {
		return res, fmt.Errorf("agents: the file before the deletion: %w", err)
	}
	if why := entryWhy(q.Path, e); why != "" {
		return res, &EditRefusedError{Path: q.Path, Why: why}
	}
	b, err := before.ReadEntry(ctx, e)
	if err != nil {
		return res, err
	}
	if why := contentWhy(b); why != "" {
		return res, &EditRefusedError{Path: q.Path, Why: why}
	}
	return r.save(ctx, saving{host: q.Host, stack: q.Stack, actor: q.Actor, restored: by, reasons: q.Reasons, archive: archive,
		files: []write{{rel: q.Path, data: b, exec: e.Mode == "100755"}}, oids: map[string]string{q.Path: ""}})
}

func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// save is the part that saving and restoring share. An error comes with an empty result.
func (r *Registry) save(ctx context.Context, s saving) (SaveResult, error) {
	res, err := r.saveChecked(ctx, s)
	var me *MoveError
	if errors.As(err, &me) && me.Why == MoveElsewhere {
		r.recordValueRefused(ctx, s, me)
	}
	if err != nil {
		return newSaveResult(), err
	}
	return res, nil
}

// recordValueRefused writes a warning that saving was refused as a value of the .env would
// stand readable in a file: the answer names the value, so trying values one by one to find
// one leaves a trace (D-189). The value itself never goes into the log.
func (r *Registry) recordValueRefused(ctx context.Context, s saving, me *MoveError) {
	dir := s.host + "/" + s.stack
	if s.archive {
		dir = ArchiveFolder(s.host, s.stack)
	}
	err := r.o.Audit.Record(ctx, audit.Entry{Level: audit.Warn, Code: audit.StackValueRefused, Agent: s.host, Stack: s.stack, Actor: s.actor,
		Result: audit.Rejected, Params: map[string]string{"stack": s.stack, "file": dir + "/" + me.Path, "name": me.Name}})
	if err != nil {
		r.log.Error("the audit entry of a refused save could not be written", logx.KeyArea, "audit", "agent", s.host,
			"stack", s.stack, "err", err)
	}
}

func (r *Registry) saveChecked(ctx context.Context, s saving) (SaveResult, error) {
	res := newSaveResult()
	head := r.o.Repo.Head()
	if head == nil {
		return res, ErrStackNotFound
	}
	dir := s.host + "/" + s.stack
	if s.archive {
		dir = ArchiveFolder(s.host, s.stack)
	}
	entries, err := head.Tree(ctx, dir)
	if err != nil {
		return res, err
	}
	switch {
	case len(entries) == 0 && s.archive:
		return res, ErrArchiveNotFound
	case s.create:
		if taken, err := repoHas(ctx, head, dir, entries); err != nil || taken {
			return res, cmpErr(err, &StackTakenError{Where: TakenRepo})
		}
	case len(entries) == 0 && !s.create:
		return res, ErrStackNotFound // a new stack is made by CreateStack (6.6)
	}
	now := make(map[string]repo.Entry, len(entries))
	for _, e := range entries {
		now[strings.TrimPrefix(e.Path, dir+"/")] = e
	}
	edit := repo.Edit{Write: map[string]repo.File{}}
	var check []leaks.File
	for _, f := range s.files {
		if why := nameWhy(f.rel); why != "" {
			return res, &EditRefusedError{Path: f.rel, Why: why}
		}
		e, exists := now[f.rel]
		want := s.oids[f.rel]
		if exists && e.OID != want || !exists && want != "" {
			c := Conflict{Path: f.rel}
			if exists && entryWhy(f.rel, e) != WhySecret {
				c.OID = e.OID
			}
			res.Conflicts = append(res.Conflicts, c)
			continue
		}
		if !exists {
			if why := blocked(f.rel, now); why != "" {
				return res, &EditRefusedError{Path: f.rel, Why: why}
			}
		}
		var cur []byte
		if exists {
			if why := entryWhy(f.rel, e); why != "" {
				return res, &EditRefusedError{Path: f.rel, Why: why}
			}
			if cur, err = head.ReadEntry(ctx, e); err != nil {
				return res, err
			}
			// An encrypted file written as text would lose its encryption.
			if why := contentWhy(cur); why != "" {
				return res, &EditRefusedError{Path: f.rel, Why: why}
			}
			f.exec = e.Mode == "100755"
		}
		if f.del {
			edit.Delete = append(edit.Delete, dir+"/"+f.rel)
			res.Deleted = append(res.Deleted, f.rel)
			continue
		}
		if why := contentWhy(f.data); why != "" {
			return res, &EditRefusedError{Path: f.rel, Why: why}
		}
		if exists && bytes.Equal(cur, f.data) {
			continue // the same as in the repository: nothing to write
		}
		edit.Write[dir+"/"+f.rel] = repo.File{Data: f.data, Executable: f.exec}
		res.Saved = append(res.Saved, f.rel)
		check = append(check, leaks.File{Path: f.rel, Data: f.data})
	}
	if len(res.Conflicts) > 0 {
		res.Saved, res.Deleted = []string{}, []string{}
		return res, nil
	}
	if len(edit.Write) == 0 && len(edit.Delete) == 0 {
		res.Unchanged = true
		return res, nil
	}
	// Only the server fills extra, with fixed names in the folder (the .env of a new stack); a
	// file of the person cannot have such a name (checkFiles).
	for p, f := range s.extra {
		edit.Write[dir+"/"+p] = f
	}
	own := rosdockyml.AgentPath(s.host)
	left := false // the settings held something for the files of a removed stack of the name
	if s.create {
		// What the file of the host and the global file hold for the files of a removed stack
		// of the name would change the checks and the deploy of the new one, and hide its
		// findings. A file that cannot be read is in effect for nothing and stays as it is.
		for p, drop := range map[string]func([]byte) ([]byte, error){
			own:                   func(b []byte) ([]byte, error) { return rosdockyml.DropStack(b, s.stack) },
			rosdockyml.GlobalPath: func(b []byte) ([]byte, error) { return rosdockyml.DropGlobalFiles(b, s.host, s.stack) },
		} {
			file, err := head.ReadFile(ctx, p)
			if errors.Is(err, repo.ErrNotFound) {
				continue
			}
			if err != nil {
				return res, err
			}
			if clean, err := drop(file); err == nil && !bytes.Equal(clean, file) {
				edit.Write[p], left = repo.File{Data: clean}, true
			}
		}
		if len(s.moved) > 0 {
			file, ok := edit.Write[own]
			if !ok {
				b, err := head.ReadFile(ctx, own)
				switch {
				case errors.Is(err, repo.ErrNotFound):
					b = rosdockyml.NewAgentFile(s.host)
				case err != nil:
					return res, err
				}
				file = repo.File{Data: b}
			}
			put, err := rosdockyml.PutStack(file.Data, s.stack, rosdockyml.StackLeft{Moved: s.moved})
			if err != nil {
				return res, &InvalidError{Msg: own + ": " + err.Error()}
			}
			edit.Write[own] = repo.File{Data: put}
		}
	}
	// An entry of the archive without a file is gone: that is deleting it for good, which needs
	// the reconfirmation and its typed name (DeleteArchived). For a stack the check of the host
	// refuses a folder without files.
	if s.archive && len(edit.Delete) > 0 {
		left := len(entries) - len(edit.Delete)
		for p := range edit.Write {
			if _, ok := now[strings.TrimPrefix(p, dir+"/")]; !ok {
				left++
			}
		}
		if left <= 0 {
			return res, &InvalidError{Msg: "files: a save cannot delete every file of an entry; delete the entry for good instead"}
		}
	}
	// The draft of the new state: what the rules of D-165 read their settings from, and what the
	// host checks.
	draft, err := r.o.Repo.Draft(ctx, head.Commit, edit)
	if err != nil {
		return res, err
	}
	switch {
	case s.archive && s.restored != "":
		// The file was in the entry before, as it is: it shows no value it did not show then.
	case s.archive:
		err = r.checkArchivedValues(ctx, head, r.o.Repo.At(draft), edit, dir)
	default:
		err = r.checkEditedMoved(ctx, r.o.Repo.At(draft), s.host, s.stack, edit, dir)
	}
	if err != nil {
		return res, err
	}
	// gitleaks looks at the files as they go into the repository (M-REPO-06).
	found, err := r.findLeaks(ctx, check)
	if err != nil {
		r.log.Error("gitleaks could not check the files of a stack; nothing was saved", logx.KeyArea, "repo", "agent", s.host, "stack", s.stack, "err", err)
		return res, ErrCheckUnavailable
	}
	hidden := map[string]string{} // path → the code of its finding
	for _, l := range found {
		if strings.TrimSpace(s.reasons[l.Path]) == "" {
			res.Leaks = append(res.Leaks, l)
			continue
		}
		if hidden[l.Path] == "" || l.Rule == leaks.RuleUnchecked {
			hidden[l.Path] = findings.CodeRepoSecret
			if l.Rule == leaks.RuleUnchecked {
				hidden[l.Path] = findings.CodeRepoUnchecked
			}
		}
	}
	if len(res.Leaks) > 0 {
		res.Saved, res.Deleted = []string{}, []string{}
		return res, nil
	}
	// The host checks the new state as it would deploy it (D-183), on the draft. The secret files
	// it gets black out the error of Compose (draftError). An archived stack runs nowhere: the
	// check comes when it is restored and deployed.
	if !s.archive {
		if res.Error, res.ErrorHidden, err = r.checkDraft(ctx, s.host, s.stack, draft, s.actor); err != nil {
			return res, err
		}
		if res.Error != "" || res.ErrorHidden {
			res.Saved, res.Deleted = []string{}, []string{}
			return res, nil
		}
	}
	// What the check saw must still be what the commit builds on: the folder of the stack and the
	// settings that rendering read; for the archive the folder of the entry.
	watch := []string{dir, rosdockyml.AgentPath(s.host), rosdockyml.GlobalPath}
	if s.archive {
		watch = []string{dir}
	}
	seen := map[string]string{}
	for _, p := range watch {
		if seen[p], err = oidAt(ctx, head, p); err != nil {
			return res, err
		}
	}
	res.Hidden = slices.Sorted(maps.Keys(hidden))
	action, subject, body := "edit-stack", r.o.Msgs.Must("commit.stack.edited", map[string]string{"agent": s.host, "stack": s.stack}),
		r.o.Msgs.Must("commit.files", map[string]string{"files": joinMax(slices.Concat(res.Saved, res.Deleted), 10)})
	if s.restored != "" {
		action = "restore-file"
		subject = r.o.Msgs.Must("commit.stack.restored", map[string]string{"agent": s.host, "stack": s.stack, "file": s.files[0].rel})
		body = r.o.Msgs.Must("commit.stack.restoredFrom", map[string]string{"commit": s.restored[:12]})
	}
	if s.archive {
		action, subject = ActionEditArchivedStack, r.o.Msgs.Must("commit.stack.archiveEdited", map[string]string{"folder": dir})
	}
	if s.archive && s.restored != "" {
		subject = r.o.Msgs.Must("commit.stack.archiveRestored", map[string]string{"folder": dir, "file": s.files[0].rel})
	}
	if s.create {
		action, subject = ActionCreateStack, r.o.Msgs.Must("commit.stack.created", map[string]string{"agent": s.host, "stack": s.stack})
	}
	commit, err := r.o.Repo.Commit(ctx, repo.Change{Action: action, Author: s.actor, Trigger: s.actor,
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
			e := repo.Edit{Write: maps.Clone(edit.Write), Delete: slices.Clone(edit.Delete), Subject: subject, Body: body}
			if len(res.Hidden) > 0 {
				// The file as this commit writes it already, else as the repository has it: the
				// watch keeps it what the check saw.
				var file []byte
				var err error
				if f, ok := e.Write[own]; ok {
					file = f.Data
				} else {
					file, err = cur.ReadFile(ctx, own)
				}
				if errors.Is(err, repo.ErrNotFound) {
					file, err = rosdockyml.NewAgentFile(s.host), nil
				}
				if err != nil {
					return e, err
				}
				for _, p := range res.Hidden {
					if file, err = rosdockyml.Hide(file, rosdockyml.IgnoreFile, s.stack+"/"+p, hidden[p], strings.TrimSpace(s.reasons[p])); err != nil {
						return e, invalid(err)
					}
				}
				e.Write[own] = repo.File{Data: file}
			}
			return e, nil
		}})
	if errors.Is(err, repo.ErrNoChange) {
		res.Saved, res.Deleted, res.Hidden, res.Unchanged = []string{}, []string{}, []string{}, true
		return res, nil
	}
	if err != nil {
		return res, err
	}
	res.Commit = commit
	// A file whose object cannot be read stays without one: the page then meets a conflict with
	// its own commit, never a silent overwrite.
	at := r.o.Repo.At(commit)
	for _, p := range res.Saved {
		if oid, err := oidAt(ctx, at, dir+"/"+p); err == nil && oid != "" {
			res.Objects[p] = oid
		}
	}
	if !s.archive {
		r.ReloadConfig(ctx)
	}
	level := audit.Info
	if len(res.Hidden) > 0 {
		level = audit.Warn
	}
	entry := audit.Entry{Level: level, Code: audit.StackFilesSaved, Agent: s.host, Stack: s.stack, Actor: s.actor, Result: audit.OK, Commit: commit,
		Params: map[string]string{"stack": s.stack, "files": strconv.Itoa(len(res.Saved)), "deleted": strconv.Itoa(len(res.Deleted)),
			"hidden": strconv.Itoa(len(res.Hidden)), "paths": joinMax(slices.Concat(res.Saved, res.Deleted), 10)}}
	if s.restored != "" {
		entry.Code = audit.StackFileRestored
		entry.Params = map[string]string{"stack": s.stack, "file": s.files[0].rel, "hidden": strconv.Itoa(len(res.Hidden))}
	}
	if s.archive {
		entry.Code = audit.StackArchiveSaved
		entry.Params = map[string]string{"stack": s.stack, "folder": dir, "files": strconv.Itoa(len(res.Saved)), "deleted": strconv.Itoa(len(res.Deleted)),
			"paths": joinMax(slices.Concat(res.Saved, res.Deleted), 10)}
	}
	if s.archive && s.restored != "" {
		entry.Code = audit.StackArchiveRestored
		entry.Params = map[string]string{"stack": s.stack, "folder": dir, "file": s.files[0].rel}
	}
	if s.create {
		entry.Code = audit.StackCreated
		entry.Params = map[string]string{"stack": s.stack, "source": s.source, "files": strconv.Itoa(len(res.Saved)),
			"values": strconv.Itoa(s.values), "hidden": strconv.Itoa(len(res.Hidden)), "left": strconv.FormatBool(left),
			"paths": joinMax(res.Saved, 10), "from": s.from, "moved": strconv.Itoa(len(s.moved))}
	}
	// The commit is made: a retry would only conflict with it, so a failing audit log is logged
	// (and said by the audit log itself) but does not fail the save.
	if err := r.o.Audit.Record(ctx, entry); err != nil {
		r.log.Error("the audit entry of a save could not be written; the files are saved", logx.KeyArea, "audit", "agent", s.host,
			"stack", s.stack, "commit", commit, "err", err)
	}
	return res, nil
}

// checkDraft has the host check the stack as the commit draft would deploy it (D-183). The
// error of Compose comes back as the text to show, with the secret files the host got blacked
// out of it (draftError): the check failed when the text is not "" or hidden is true, as a
// text that was all secret comes back empty.
func (r *Registry) checkDraft(ctx context.Context, host, stack, draft, actor string) (string, bool, error) {
	var secretFiles []secretFile
	d, code, err := r.checkStack(ctx, host, stack, draft, actor, renderDraft, func(pl *protocol.Payload) {
		for _, f := range pl.Files {
			if f.Secret {
				secretFiles = append(secretFiles, secretFile{path: f.Path, data: f.Content})
			}
		}
	})
	if err != nil {
		var je *JobError
		if code != "" && errors.As(err, &je) {
			return "", false, &CheckFailedError{Code: code, err: err}
		}
		return "", false, err
	}
	if d.Error == "" {
		return "", false, nil
	}
	text, hidden := draftError(d.Error, secretFiles)
	return text, hidden, nil
}

// repoHas reports whether the repository has something at the folder dir of a stack, whose
// files are entries: a file, a link or a submodule at its path counts too, as writing the stack
// would replace it without a word.
func repoHas(ctx context.Context, snap *repo.Snapshot, dir string, entries []repo.Entry) (bool, error) {
	if len(entries) > 0 {
		return true, nil
	}
	oid, err := oidAt(ctx, snap, dir)
	return oid != "", err
}

// oidAt returns the object at p in snap, "" if there is none.
func oidAt(ctx context.Context, snap *repo.Snapshot, p string) (string, error) {
	e, err := snap.Entry(ctx, p)
	if errors.Is(err, repo.ErrNotFound) {
		return "", nil
	}
	return e.OID, err
}

// blocked says why a new file cannot be at rel: a file, link or submodule of the stack where one
// of its folders would be, or a folder of the stack where the file would be.
func blocked(rel string, now map[string]repo.Entry) string {
	for d := path.Dir(rel); d != "."; d = path.Dir(d) {
		if _, ok := now[d]; ok {
			return WhyName
		}
	}
	for p := range now {
		if strings.HasPrefix(p, rel+"/") {
			return WhyName
		}
	}
	return ""
}

// CheckFailedError: the host could not check the new state; Code is the code of the job.
type CheckFailedError struct {
	Code string
	err  error
}

func (e *CheckFailedError) Error() string { return "agents: the check of the host failed: " + e.Code }
func (e *CheckFailedError) Unwrap() error { return e.err }

// findLeaks runs gitleaks on the files, or the function of a test.
func (r *Registry) findLeaks(ctx context.Context, files []leaks.File) ([]leaks.Leak, error) {
	if len(files) == 0 {
		return nil, nil
	}
	if r.leakCheck != nil {
		return r.leakCheck(ctx, files)
	}
	if r.o.Adopt.Leaks == nil {
		return nil, ErrCheckUnavailable
	}
	return r.o.Adopt.Leaks.Check(ctx, files)
}

// checkEditedMoved keeps the rules of D-165 for the files saved while values of the stack were
// moved into its .env: no moved value stands readable in a file written, and no Compose file
// written reads the .env or uses a name moved out of another file, as Compose would fill the value
// in there.
//
// The settings are those of the draft (the new state), not those rosdock read last: a list of
// Compose files changed in the same save counts.
func (r *Registry) checkEditedMoved(ctx context.Context, draft *repo.Snapshot, host, stack string, edit repo.Edit, dir string) error {
	if len(edit.Write) == 0 {
		return nil
	}
	cfg, err := rosdockyml.Load(ctx, draft, nil)
	if err != nil {
		return err
	}
	moved := cfg.MovedOfStack(host, stack)
	if len(moved) == 0 {
		return nil
	}
	var all []string
	for _, list := range moved {
		all = append(all, list...)
	}
	slices.Sort(all)
	all = slices.Compact(all)
	values := map[string]string{}
	got, err := r.envValuesAt(ctx, draft, dir+"/"+envName)
	if err != nil {
		return refuse(CodeDeployDecrypt, envName, err)
	}
	for _, n := range all {
		if v, ok := got[n]; ok && v != "" {
			values[n] = v
		}
	}
	list := cfg.ComposeFiles(host, stack)
	for _, full := range slices.Sorted(maps.Keys(edit.Write)) {
		rel, ok := strings.CutPrefix(full, dir+"/")
		if !ok {
			continue
		}
		b := edit.Write[full].Data
		for _, n := range all {
			if v := values[n]; v != "" {
				if line := readable(b, v); line > 0 {
					return &MoveError{Path: rel, Line: line, Name: n, Why: MoveElsewhere}
				}
			}
		}
		if !slices.Contains(list, rel) && !(yamlName(rel) && secretmove.IsCompose(b)) {
			continue
		}
		if secretmove.ReadsEnv(b) && len(all) > 0 { // checkMoved refuses an empty list; all is not empty
			return &MoveError{Path: rel, Name: all[0], Why: MoveEnvFile}
		}
		for _, q := range slices.Sorted(maps.Keys(moved)) {
			if q == rel {
				continue
			}
			for _, n := range moved[q] {
				if secretmove.Uses(b, n) {
					return &MoveError{Path: rel, Name: n, Why: MoveUsed}
				}
			}
		}
	}
	return nil
}
