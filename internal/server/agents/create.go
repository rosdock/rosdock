package agents

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/secretmove"
)

// A new stack (prompt 6.6, D-189, B2.4 PR 2b): its files go into the repository in one commit,
// with the checks of saving in the editor (gitleaks, the check of the host on a draft), once
// the name is free on the host. The files come from the page: empty, from a template or copied
// from another host. The values of the variables that the Compose files read without a
// default are asked for and go into the .env of the stack, encrypted. Deploying is the next
// step, never done by creating.

// Where a name is taken (StackTakenError.Where).
const (
	TakenRepo = "repo" // the repository has the stack on the host
	TakenHost = "host" // the host has a folder of the name with a Compose file
)

// StackTakenError: the name of the stack is taken on the host, in the repository or as a folder
// there (Where).
type StackTakenError struct{ Where string }

func (e *StackTakenError) Error() string {
	return "agents: the name of the stack is taken (" + e.Where + ")"
}

// Bounds of the values of a new stack: how many a page asks for, each as long as
// secretmove.Movable takes.
const (
	MaxNewValues = 100
	MaxNewValue  = 4096
)

// CreateRequest makes a new stack of the files, every one new.
type CreateRequest struct {
	Host, Stack string
	Files       []SaveFile
	// Values are the values of the variables the Compose files read, name → value: they go
	// into the .env of the stack, encrypted.
	Values map[string]string
	// Reasons as in SaveRequest.
	Reasons map[string]string
	// Source says where the files came from, for the audit log: empty, template or copy.
	Source string
	// From is the stack a copy was made of. The names rosdock moved out of its files into its
	// .env (D-163, D-165) go with the files that still read them, so that deploying fills them
	// in; their values are asked for like those of the Compose files.
	From  *CopyFrom
	Actor string
}

// CopyFrom names the stack a new one was copied from.
type CopyFrom struct {
	Host  string `json:"host"`
	Stack string `json:"stack"`
}

// Sources of a new stack.
const (
	SourceEmpty    = "empty"
	SourceTemplate = "template"
	SourceCopy     = "copy"
)

// CreateResult is the answer of creating: that of saving, and the variables the Compose files
// read without a default for which the request has no value. With them, nothing was saved.
type CreateResult struct {
	SaveResult
	Missing []string `json:"missing"`
}

func (q CreateRequest) check() error {
	if names.Agent(q.Host) != nil || names.Stack(q.Stack) != nil {
		return &InvalidError{Msg: "host or stack: not a valid name"}
	}
	switch q.Source {
	case SourceEmpty, SourceTemplate, SourceCopy:
	default:
		return &InvalidError{Msg: "source: empty, template or copy"}
	}
	if q.From != nil && (q.Source != SourceCopy || names.Agent(q.From.Host) != nil || names.Stack(q.From.Stack) != nil) {
		return &InvalidError{Msg: "from: the host and stack a copy was made of, only with source copy"}
	}
	for _, f := range q.Files {
		if f.OID != "" || f.Delete {
			return &InvalidError{Msg: "files: every file of a new stack is new, without oid and delete"}
		}
	}
	if err := checkFiles(q.Files, q.Reasons); err != nil {
		return err
	}
	return checkValues(q.Values)
}

// checkValues checks the values for the .env of a new or restored stack.
func checkValues(values map[string]string) error {
	if len(values) > MaxNewValues {
		return &InvalidError{Msg: fmt.Sprintf("values: at most %d", MaxNewValues)}
	}
	for n, v := range values {
		if !secretmove.ValidName(n) {
			return &InvalidError{Msg: "values: " + strconv.Quote(clipPath(n)) + " is no name a .env can set"}
		}
		// What the .env holds as it is, as for a value moved there (D-163): printable, without
		// quotes, spaces, $, \ and #, and not empty.
		if !secretmove.Movable(v) {
			return &MoveError{Path: envName, Name: n, Why: MoveNoSpot}
		}
	}
	return nil
}

// StackTaken says whether the host has a stack of the name: TakenRepo, TakenHost or "". An entry
// of the archive of the same name does not take it.
func (r *Registry) StackTaken(ctx context.Context, host, stack string) (string, error) {
	if names.Agent(host) != nil || names.Stack(stack) != nil {
		return "", &InvalidError{Msg: "host or stack: not a valid name"}
	}
	r.mu.Lock()
	a := r.host(host)
	r.mu.Unlock()
	if a == nil {
		return "", ErrNotFound
	}
	if !r.canDeploy() {
		return "", ErrNoRepository
	}
	if head := r.o.Repo.Head(); head != nil {
		files, err := head.Tree(ctx, StackDir(host, stack))
		if err != nil {
			return "", err
		}
		if taken, err := repoHas(ctx, head, StackDir(host, stack), files); err != nil || taken {
			return TakenRepo, err
		}
	}
	if r.folderOnHost(host, stack) {
		return TakenHost, nil
	}
	return "", nil
}

// folderOnHost reports whether the last scan of the host found a folder of the stack. Without
// a scan it is not known; the deploy then compares the files the host has (O-17).
func (r *Registry) folderOnHost(host, stack string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.host(host)
	if a == nil || a.stacks.last.Scan == nil {
		return false
	}
	return slices.ContainsFunc(a.stacks.last.Scan.Stacks, func(f protocol.StackFolder) bool { return f.Name == stack })
}

// CreateStack makes a new stack in one commit, after the checks of saving. A request that
// lacks values for variables the Compose files read gets them named (Missing) and saves
// nothing, as does one with conflicts, findings or an error of Compose.
func (r *Registry) CreateStack(ctx context.Context, q CreateRequest) (CreateResult, error) {
	res := CreateResult{SaveResult: newSaveResult(), Missing: []string{}}
	if q.Actor == "" {
		return res, &InvalidError{Msg: "actor missing"}
	}
	if err := q.check(); err != nil {
		return res, err
	}
	ctx, cancel := detach(ctx)
	defer cancel()
	// A repository without a commit has no host either; saving needs a commit to build on.
	if _, err := r.editTarget(ctx, q.Host, q.Stack, ""); errors.Is(err, ErrStackNotFound) {
		return res, ErrNoRepository
	} else if err != nil {
		return res, err
	}
	switch taken, err := r.StackTaken(ctx, q.Host, q.Stack); {
	case err != nil:
		return res, err
	case taken != "":
		return res, &StackTakenError{Where: taken}
	}
	// A job of the name still open, such as a remove that has yet to commit, would act on the
	// new stack.
	r.mu.Lock()
	busy := r.openJobOf(q.Host, q.Stack) != nil
	r.mu.Unlock()
	if busy {
		return res, ErrStackBusy
	}
	s := saving{host: q.Host, stack: q.Stack, actor: q.Actor, oids: map[string]string{}, reasons: q.Reasons, create: true, source: q.Source}
	for _, f := range q.Files {
		s.files = append(s.files, write{rel: f.Path, data: []byte(f.Content)})
		s.oids[f.Path] = ""
	}
	moved, err := r.copiedMoved(ctx, q)
	if err != nil {
		return res, err
	}
	// The names a copy takes along are asked for and counted like the variables of the Compose
	// files, as their values go into the same .env.
	var also []string
	for _, list := range moved {
		also = append(also, list...)
	}
	missing, need := missingValues(s.files, q.Values, also...)
	if need > MaxNewValues {
		return res, &InvalidError{Msg: fmt.Sprintf("the files read %d values of the .env without a default; a new stack takes at most %d", need, MaxNewValues)}
	}
	s.moved, s.from = moved, "none"
	if q.From != nil {
		s.from = q.From.Host + "/" + q.From.Stack
	}
	if len(missing) > 0 {
		res.Missing = missing
		return res, nil
	}
	if len(q.Values) > 0 {
		// The only file the server adds, at a fixed path; the person cannot send a .env.
		env, err := r.movedEnv(ctx, nil, q.Values, nil)
		if err != nil {
			return res, err
		}
		s.extra = map[string]repo.File{envName: {Data: env}}
		s.values = len(q.Values)
	}
	saved, err := r.save(ctx, s)
	res.SaveResult = saved
	return res, err
}

// copiedMoved returns the names rosdock moved out of the files of the stack a copy was made of
// (moved_secrets of the file of its host), for each file of the copy at the same path that
// still reads them as ${NAME}: path → names. Without From, or without a file of its host,
// nothing goes with the copy; a file renamed in the editor reads its names under no name the
// file of the host knows, so they stay behind.
func (r *Registry) copiedMoved(ctx context.Context, q CreateRequest) (map[string][]string, error) {
	if q.From == nil {
		return nil, nil
	}
	head := r.o.Repo.Head()
	if head == nil {
		return nil, nil
	}
	file, err := head.ReadFile(ctx, rosdockyml.AgentPath(q.From.Host))
	if errors.Is(err, repo.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// A file that cannot be read is refused, as restoring does: the copy would else write the
	// literal ${NAME} on deploy, without a word.
	left, err := rosdockyml.LeftOf(file, q.From.Stack)
	if err != nil {
		return nil, &InvalidError{Msg: "from: " + rosdockyml.AgentPath(q.From.Host) + ": " + err.Error()}
	}
	content := map[string]string{}
	for _, f := range q.Files {
		content[f.Path] = f.Content
	}
	out := map[string][]string{}
	for path, list := range left.Moved {
		c, ok := content[path]
		if !ok {
			continue
		}
		for _, n := range list {
			if secretmove.ValidName(n) && strings.Contains(c, "${"+n+"}") {
				out[path] = append(out[path], n)
			}
		}
	}
	return out, nil
}

// missingValues returns the variables that the Compose files among files read without a
// default and that values does not set, sorted, and how many they read without a default. A
// Compose file is one that compose_files of the settings of the stack names, or a YAML file
// that reads like one. The names in also are read as well, such as those a copy takes along;
// each name counts once.
func missingValues(files []write, values map[string]string, also ...string) ([]string, int) {
	var list []string
	for _, f := range files {
		if f.rel == rosdockyml.FileName {
			var err error
			// Settings that cannot be read ask for nothing: the stack goes on to the check of
			// the host, which names the file, before any value is asked for in vain.
			if list, err = rosdockyml.ReadComposeFiles(f.data); err != nil {
				return nil, 0
			}
		}
	}
	need, all := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		if !slices.Contains(list, f.rel) && !(yamlName(f.rel) && f.rel != rosdockyml.FileName && secretmove.IsCompose(f.data)) {
			continue
		}
		for _, n := range secretmove.Required(f.data) {
			all[n] = true
		}
	}
	for _, n := range also {
		all[n] = true
	}
	for n := range all {
		if _, ok := values[n]; !ok {
			need[n] = true
		}
	}
	return slices.Sorted(maps.Keys(need)), len(all)
}
