package agents

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/leaks"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/secretmove"
	"github.com/rosdock/rosdock/internal/server/secrets"
)

// Moving a password of a Compose file that is in the repository already (architecture D-163, at
// the finding repo.secret): the same checks as in a takeover, on the files of the stack in the
// repository and on what the last scan of the host says. The old value stays in the history of
// the repository; the UI says so.

// MoveRequest moves the value on Line of the file Path of a stack, relative to the stack, into
// the .env of the stack as Name.
type MoveRequest struct {
	Host, Stack, Path string
	Line              int
	Name              string
	Actor             string
}

// MoveOffer says whether the value on a line can move, and the name proposed for it. Why says
// why it cannot: one of the Move… reasons, or secrets.EnvNoKey, EnvOff or EnvPlain.
type MoveOffer struct {
	Movable  bool   `json:"movable"`
	Name     string `json:"name,omitempty"`
	Why      string `json:"why,omitempty"`
	OnDeploy bool   `json:"on_deploy,omitzero"` // rosdock, not Compose, fills it in (D-165)
}

// More reasons why a value cannot move (MoveError.Why).
const (
	MoveNotCompose = "not_compose" // neither a Compose file next to the .env nor a YAML file a container reads
	MoveStillFound = "still_found" // gitleaks still finds something on the line
	// MoveIncomplete: the last scan did not list all files of the stack, so a .env or a Compose
	// file on the host may be missing from it.
	MoveIncomplete = "incomplete"
)

// moveTarget returns what the scan of the host says about the file of a stack, and whether a
// value of it can go into the .env.
func (r *Registry) moveTarget(host, stack, path string) (map[string]protocol.StackFile, error) {
	r.mu.Lock()
	a := r.host(host)
	var scan *protocol.StackScan
	if a != nil {
		scan = a.stacks.last.Scan
	}
	r.mu.Unlock()
	if a == nil {
		return nil, ErrNotFound
	}
	if scan == nil || scan.Problem != "" {
		return nil, ErrNotScanned
	}
	i := slices.IndexFunc(scan.Stacks, func(f protocol.StackFolder) bool { return f.Name == stack })
	if i < 0 {
		return nil, ErrStackNotFound
	}
	if scan.Stacks[i].Truncated {
		return nil, &MoveError{Path: path, Why: MoveIncomplete}
	}
	offered := offer(scan.Stacks[i].Files, scan.ComposeMarks, r.listedCompose(host, stack))
	if !MoveTarget(offered[path]) {
		return nil, &MoveError{Path: path, Why: MoveNotCompose}
	}
	return offered, nil
}

// envMode is how environment files go into the repository; "" when values can move.
func (r *Registry) envWhy(ctx context.Context) string {
	mode := secrets.EnvOff
	if r.o.Adopt.EnvMode != nil {
		mode = r.o.Adopt.EnvMode(ctx)
	}
	if mode == secrets.EnvEncrypt {
		return ""
	}
	return mode
}

// MoveOffer says whether the value on line of a Compose file of a stack in the repository can go
// into the .env, with a name for it. It reads no host and changes nothing.
func (r *Registry) MoveOffer(ctx context.Context, host, stack, path string, line int) (MoveOffer, error) {
	offered, err := r.moveTarget(host, stack, path)
	if err != nil {
		var me *MoveError
		if errors.As(err, &me) {
			return MoveOffer{Why: me.Why}, nil
		}
		return MoveOffer{}, err
	}
	data, err := r.repoFile(ctx, host+"/"+stack+"/"+path)
	if err != nil {
		return MoveOffer{}, err
	}
	s, err := secretmove.Find(data, line)
	if err != nil {
		return MoveOffer{Why: MoveNoSpot}, nil
	}
	o := MoveOffer{Movable: true, Name: s.Name, OnDeploy: OnDeploy(offered[path])}
	if c := r.Config(); c != nil {
		if old := c.Moved(host, stack, path); len(old) == 1 {
			o.Name = old[0]
		}
	}
	if why := r.envWhy(ctx); why != "" {
		o.Movable, o.Why = false, why
	}
	return o, nil
}

// ErrFileGone: the file is not in the repository (any more).
var ErrFileGone = errors.New("agents: the file is not in the repository")

// repoFile reads a file at the head of the repository.
func (r *Registry) repoFile(ctx context.Context, p string) ([]byte, error) {
	head := r.o.Repo.Head()
	if head == nil {
		return nil, ErrFileGone
	}
	b, err := head.ReadFile(ctx, p)
	if errors.Is(err, repo.ErrNotFound) {
		return nil, ErrFileGone
	}
	return b, err
}

// MoveSecret moves the value on a line of a Compose file of a stack in the repository into the
// .env of the stack, in one commit with moved_secrets. It returns the commit.
func (r *Registry) MoveSecret(ctx context.Context, req MoveRequest) (string, error) {
	ctx, cancel := detach(ctx)
	defer cancel()
	offered, err := r.moveTarget(req.Host, req.Stack, req.Path)
	if err != nil {
		return "", err
	}
	if !secretmove.ValidName(req.Name) {
		return "", &InvalidError{Msg: "name: a name such as DB_PASSWORD"}
	}
	if r.envWhy(ctx) != "" {
		return "", &MoveError{Path: req.Path, Line: req.Line, Name: req.Name, Why: MoveNoKey}
	}
	if r.o.Adopt.Leaks == nil {
		return "", ErrCheckUnavailable
	}
	base := req.Host + "/" + req.Stack + "/"
	orig, err := r.repoFile(ctx, base+req.Path)
	if err != nil {
		return "", err
	}
	out, value, err := moveInFile(orig, req, !OnDeploy(offered[req.Path]))
	if err != nil {
		return "", err
	}
	// gitleaks looks at the file as it goes into the repository, before the commit: it may take a
	// while. The commit checks that the file is still the one checked.
	found, err := r.o.Adopt.Leaks.Check(ctx, []leaks.File{{Path: req.Path, Data: out}})
	if err != nil {
		r.log.Error("gitleaks could not check a file; no password was moved", logx.KeyArea, "repo", "agent", req.Host, "stack", req.Stack, "err", err)
		return "", ErrCheckUnavailable
	}
	for _, l := range found {
		if l.Line == req.Line || l.Rule == leaks.RuleUnchecked {
			return "", &MoveError{Path: req.Path, Line: req.Line, Name: req.Name, Why: MoveStillFound}
		}
	}
	values := map[string]string{req.Name: value}
	moved := []MovedSecret{{Path: req.Path, Name: req.Name}}
	compose := map[string]bool{}
	for p, f := range offered {
		compose[p] = composeFile(f) // also a secret one: its uses of the name count too
	}
	commit, err := r.o.Repo.Commit(ctx, repo.Change{Action: "move-secret", Author: req.Actor, Trigger: req.Actor,
		Build: func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
			e := repo.Edit{Write: map[string]repo.File{},
				Subject: r.o.Msgs.Must("commit.stack.secretMoved", map[string]string{"agent": req.Host, "stack": req.Stack, "file": req.Path, "name": req.Name})}
			if head == nil {
				return e, ErrFileGone
			}
			files, problems, err := head.ReadFiles(ctx, func(p string) bool { return strings.HasPrefix(p, base) })
			if err != nil {
				return e, err
			}
			if cur, ok := files[base+req.Path]; !ok || !bytes.Equal(cur, orig) {
				return e, ErrStackChanged
			}
			// Every file of the stack is checked, the .env too: one that cannot be read would be
			// written anew without its values.
			for _, p := range slices.Sorted(maps.Keys(problems)) {
				return e, &MoveError{Path: strings.TrimPrefix(p, base), Name: req.Name, Why: MoveUnread}
			}
			env, envIn := files[base+envName]
			if _, onHost := offered[envName]; onHost && !envIn {
				// Without it, the .env in the repository would hold only the moved value.
				return e, &MoveError{Path: req.Path, Line: req.Line, Name: req.Name, Why: MoveNeedsEnv}
			}
			// A Compose file only on the host cannot be checked: it must be in the repository.
			for p, f := range offered {
				isCompose := composeFile(f)
				if _, in := files[base+p]; isCompose && !in {
					return e, &MoveError{Path: p, Name: req.Name, Why: MoveHostOnly}
				}
			}
			rest := map[string][]byte{}
			for p, b := range files {
				if p != base+envName && p != base+req.Path {
					rest[p] = b
				}
			}
			if err := checkRepoFiles(base, rest, moved, values, compose); err != nil {
				return e, err
			}
			own := rosdockyml.AgentPath(req.Host)
			agentFile, err := head.ReadFile(ctx, own)
			if err != nil && !errors.Is(err, repo.ErrNotFound) {
				return e, err
			}
			// While the .env holds moved values, no Compose file may read it; the names moved
			// before count too.
			before := movedBefore(own, agentFile, req.Host, req.Stack)
			for p := range files {
				rel := strings.TrimPrefix(p, base)
				if (compose[rel] || yamlName(rel) && secretmove.IsCompose(files[p])) && secretmove.ReadsEnv(files[p]) {
					return e, &MoveError{Path: rel, Name: req.Name, Why: MoveEnvFile}
				}
			}
			for p, list := range before {
				if p != req.Path && slices.Contains(list, req.Name) {
					return e, &MoveError{Path: p, Name: req.Name, Why: MoveUsed}
				}
			}
			var cur []byte
			if envIn {
				cur = env
			}
			next, err := r.movedEnv(ctx, cur, values, moved)
			if err != nil {
				return e, err
			}
			// The file keeps its mode.
			list, err := head.List(ctx, strings.TrimSuffix(base, "/"))
			if err != nil {
				return e, err
			}
			exec := slices.ContainsFunc(list, func(x repo.Entry) bool {
				return (x.Path == base+req.Path || x.Path == req.Path) && x.Mode == "100755"
			})
			e.Write[base+req.Path] = repo.File{Data: out, Executable: exec}
			e.Write[base+envName] = repo.File{Data: next}
			names := slices.Clone(before[req.Path])
			if !slices.Contains(names, req.Name) {
				names = append(names, req.Name)
			}
			slices.Sort(names)
			if agentFile == nil {
				agentFile = rosdockyml.NewAgentFile(req.Host)
			}
			if agentFile, err = rosdockyml.SetMoved(agentFile, req.Stack, req.Path, names); err != nil {
				return e, invalid(err)
			}
			e.Write[own] = repo.File{Data: agentFile}
			return e, nil
		}})
	if err != nil {
		return "", err
	}
	r.ReloadConfig(ctx)
	return commit, r.o.Audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.StackSecretMoved, Agent: req.Host, Actor: req.Actor, Result: audit.OK, Commit: commit,
		Params: map[string]string{"stack": req.Stack, "file": req.Path, "name": req.Name}})
}

// moveInFile puts ${NAME} in place of the value on the line and returns the file and the value.
// Filling the value in again must give back the file, read as the same YAML; the value must not
// stand readable at another place of the file, and the file must not refer to the name already.
// Only a Compose file must not read the .env: a configuration file is no Compose file (D-165).
func moveInFile(orig []byte, req MoveRequest, compose bool) ([]byte, string, error) {
	fail := func(why string) ([]byte, string, error) {
		return nil, "", &MoveError{Path: req.Path, Line: req.Line, Name: req.Name, Why: why}
	}
	if secretmove.Uses(orig, req.Name) {
		return fail(MoveUsed)
	}
	if compose && secretmove.ReadsEnv(orig) {
		return fail(MoveEnvFile)
	}
	s, err := secretmove.Find(orig, req.Line)
	if err != nil {
		return fail(MoveNoSpot)
	}
	value := string(orig[s.Start:s.End])
	out, err := secretmove.Replace(orig, s, req.Name)
	if err != nil {
		return fail(MoveNoSpot)
	}
	values := map[string]string{req.Name: value}
	if !bytes.Equal(secretmove.Insert(out, values), orig) || !secretmove.SameMeaning(orig, out, values) {
		return fail(MoveNotBack)
	}
	if line := readable(out, value); line > 0 {
		return nil, "", &MoveError{Path: req.Path, Line: line, Name: req.Name, Why: MoveElsewhere}
	}
	return out, value, nil
}
