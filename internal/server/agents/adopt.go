package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/logx"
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

// Taking over stacks into the repository (prompt 6.4, architecture D-161): the files a
// person chose go to <host>/<stack>/ in one commit, environment files only encrypted, and only
// after gitleaks checked every file that goes in readable. The host is not changed.

// AdoptOptions are what a takeover needs besides the registry.
type AdoptOptions struct {
	Leaks *leaks.Scanner
	// EnvMode says what happens with environment files (secrets.EnvMode).
	EnvMode func(ctx context.Context) string
	// Encrypt encrypts the content of an environment file (secrets.Service.EncryptNew).
	Encrypt func(ctx context.Context, plain []byte) ([]byte, error)
	// AddToEnv adds NAME=value to the encrypted .env of a stack (secrets.Service.AddToEnv, D-163).
	AddToEnv func(ctx context.Context, cur []byte, values map[string]string) ([]byte, error)
	// EnvValues reads the values of an encrypted .env (secrets.Service.EnvValues).
	EnvValues func(ctx context.Context, b []byte) (map[string]string, error)
}

// AdoptRequest is what a person chose for one stack.
type AdoptRequest struct {
	Host, Stack string
	// Paths are files of the last scan to write into the repository, relative to the stack.
	Paths []string
	// Ignore are files of the scan to name in .rosdockignore: left out on purpose.
	Ignore []string
	// Reasons take a file over although gitleaks found something in it: path → reason. The
	// finding is hidden in the file of the host (D-118).
	Reasons map[string]string
	// Secrets move values of Compose files into the .env of the stack: path → choices (D-163).
	Secrets map[string][]MoveChoice
	// ComposeFiles are files of the scan, named like YAML, that the person says are Compose
	// files, such as one used only with docker compose -f: they go into compose_files (D-169).
	ComposeFiles []string
	Actor        string
}

// AdoptResult says what the takeover did. With Leaks it did nothing: those files need a
// decision.
type AdoptResult struct {
	Commit  string      `json:"commit,omitempty"`
	Adopted []string    `json:"adopted"`
	LeftOut []LeftOut   `json:"left_out"`
	Leaks   []AdoptLeak `json:"leaks"`
	// Moved are the values that went into the .env (D-163).
	Moved []MovedSecret `json:"moved"`
	// MoveWhy says why no value can go into the .env: secrets.EnvNoKey, EnvOff, EnvPlain or
	// MoveIncomplete;
	// empty when it can.
	MoveWhy string `json:"move_why,omitempty"`
	// Plain are environment files taken over readable (ROSDOCK_SECRETS_REPO_MODE=plaintext).
	Plain   []string `json:"plain"`
	Ignored []string `json:"ignored"`
	Hidden  []string `json:"hidden"`
	// ComposeFiles is compose_files of the stack as the takeover wrote it (D-169); empty when it
	// did not write it.
	ComposeFiles []string `json:"compose_files"`
}

// LeftOut is a chosen file that the takeover did not write, and why.
type LeftOut struct {
	Path string `json:"path"`
	Why  string `json:"why"` // secrets.EnvNoKey or secrets.EnvOff
}

// Errors of a takeover.
var (
	// ErrNotScanned: the files of the host are not known yet, or not readable.
	ErrNotScanned = errors.New("agents: the files of the stacks of the host are not known")
	// ErrStackNotFound: the last scan has no such stack in the stacks directory.
	ErrStackNotFound = errors.New("agents: no such stack in the stacks directory")
	// ErrStackChanged: a file changed since the scan, or is gone; the stack is read again.
	ErrStackChanged = errors.New("agents: the files of the stack changed since they were read")
	// ErrAgentOld: the rosdock of the host cannot send environment files.
	ErrAgentOld = errors.New("agents: the agent is too old for this")
	// ErrCheckUnavailable: gitleaks could not check the files, so nothing is taken over.
	ErrCheckUnavailable = errors.New("agents: the check for plaintext secrets is not available")
)

// EnvLineError says which line of an environment file cannot be encrypted, and why
// (secrets.ReasonLine and the others). It never quotes the line.
type EnvLineError struct {
	Path   string
	Line   int
	Reason string
}

func (e *EnvLineError) Error() string {
	return fmt.Sprintf("agents: line %d of an environment file cannot be encrypted: %s", e.Line, e.Reason)
}

// Bounds of one takeover.
const (
	maxAdoptBytes = 16 << 20 // read from the host, like the scan of one stack
	maxAdoptFiles = protocol.MaxStackFiles
)

// adoptFile is a file read for the takeover.
type adoptFile struct {
	data []byte
	exec bool
	env  bool
}

// AdoptStack takes the chosen files of a stack over into the repository.
func (r *Registry) AdoptStack(ctx context.Context, req AdoptRequest) (AdoptResult, error) {
	res := AdoptResult{Adopted: []string{}, LeftOut: []LeftOut{}, Leaks: []AdoptLeak{}, Moved: []MovedSecret{}, Plain: []string{}, Ignored: []string{}, Hidden: []string{},
		ComposeFiles: []string{}}
	ctx, cancel := detach(ctx)
	defer cancel()
	r.mu.Lock()
	a := r.host(req.Host)
	var scan *protocol.StackScan
	if a != nil {
		scan = a.stacks.last.Scan
	}
	r.mu.Unlock()
	if a == nil {
		return res, ErrNotFound
	}
	if scan == nil || scan.Problem != "" {
		return res, ErrNotScanned
	}
	var folder *protocol.StackFolder
	for i := range scan.Stacks {
		if scan.Stacks[i].Name == req.Stack {
			folder = &scan.Stacks[i]
		}
	}
	if folder == nil {
		return res, ErrStackNotFound
	}
	listed := r.listedCompose(req.Host, req.Stack)
	if err := checkComposeAdd(req.ComposeFiles, offer(folder.Files, scan.ComposeMarks, listed)); err != nil {
		return res, err
	}
	// What the person names counts like what the settings name, for every check that follows.
	offered := offer(folder.Files, scan.ComposeMarks, slices.Concat(listed, req.ComposeFiles))
	mode := secrets.EnvOff
	if r.o.Adopt.EnvMode != nil {
		mode = r.o.Adopt.EnvMode(ctx)
	}
	if mode != secrets.EnvEncrypt {
		res.MoveWhy = mode
	} else if folder.Truncated {
		// The scan may miss a .env or a Compose file of the host.
		res.MoveWhy = MoveIncomplete
	}
	paths, envs, err := checkAdopt(req, offered)
	if err != nil {
		return res, err
	}
	if err := checkMoves(req, offered); err != nil {
		return res, err
	}
	if len(req.Secrets) > 0 && mode != secrets.EnvEncrypt {
		return res, &MoveError{Why: MoveNoKey}
	}
	if r.o.Adopt.Leaks == nil {
		return res, ErrCheckUnavailable
	}
	var read []string
	for _, p := range paths {
		if !envs[p] || mode == secrets.EnvEncrypt || mode == secrets.EnvPlain {
			read = append(read, p)
			continue
		}
		res.LeftOut = append(res.LeftOut, LeftOut{Path: p, Why: mode})
	}
	files, err := r.adoptRead(ctx, req, read, offered, envs)
	if err != nil {
		return res, err
	}
	// Before the check: gitleaks looks at the file as it goes into the repository.
	values, moved, err := applyMoves(req, files, offered)
	if err != nil {
		return res, err
	}
	if len(moved) > 0 && folder.Truncated {
		return res, &MoveError{Path: moved[0].Path, Name: moved[0].Name, Why: MoveIncomplete}
	}
	if err := checkElsewhere(read, files, values); err != nil {
		return res, err
	}
	// gitleaks checks what goes in readable.
	var check []leaks.File
	for _, p := range read {
		if !files[p].env || mode == secrets.EnvPlain {
			check = append(check, leaks.File{Path: p, Data: files[p].data})
		}
	}
	found, err := r.o.Adopt.Leaks.Check(ctx, check)
	if err != nil {
		r.log.Error("gitleaks could not check the files of a stack; nothing was taken over", logx.KeyArea, "repo", "agent", req.Host, "stack", req.Stack, "err", err)
		return res, ErrCheckUnavailable
	}
	var open []leaks.Leak
	for _, l := range found {
		if req.Reasons[l.Path] == "" {
			open = append(open, l)
		}
	}
	res.Leaks = append(res.Leaks, offerMoves(open, files, offered, func(p string) []string {
		if c := r.Config(); c != nil {
			return c.Moved(req.Host, req.Stack, p)
		}
		return nil
	})...)
	if len(res.Leaks) > 0 {
		return res, nil
	}
	hidden := map[string]string{} // path → the code of its finding
	for _, l := range found {
		hidden[l.Path] = findings.CodeRepoSecret
		if l.Rule == leaks.RuleUnchecked {
			hidden[l.Path] = findings.CodeRepoUnchecked
		}
	}
	for _, p := range read {
		if files[p].env && mode == secrets.EnvEncrypt {
			out, err := r.o.Adopt.Encrypt(ctx, files[p].data)
			var le *secrets.LineError
			if errors.As(err, &le) {
				return res, &EnvLineError{Path: p, Line: le.Line, Reason: le.Reason}
			}
			if err != nil {
				return res, fmt.Errorf("encrypt %s: %w", p, err)
			}
			files[p] = adoptFile{data: out, env: true}
		}
		if files[p].env && mode == secrets.EnvPlain {
			res.Plain = append(res.Plain, p)
		}
	}
	// Appended to the empty lists of res: the browser gets [] and never null.
	res.Adopted = append(res.Adopted, read...)
	res.Ignored = append(res.Ignored, req.Ignore...)
	res.Hidden = append(res.Hidden, slices.Sorted(maps.Keys(hidden))...)
	res.Moved = append(res.Moved, moved...)
	envIn := slices.Contains(read, envName) && files[envName].env
	_, envOnHost := offered[envName]
	// Compose files of the host that stay there: Compose reads them too, also one that the scan
	// names as secret by its name.
	mv := moveInfo{values: values, compose: map[string]bool{}}
	for p, f := range offered {
		isCompose := composeFile(f)
		if isCompose {
			mv.compose[p] = true // also a secret one: its uses of the name count too
		}
		if isCompose && !slices.Contains(read, p) {
			mv.hostOnly = append(mv.hostOnly, p)
		}
	}
	slices.Sort(mv.hostOnly)
	commit, err := r.adoptCommit(ctx, req, files, res, hidden, mv, composeWrite{suggest: suggestCompose(*folder), out: &res.ComposeFiles}, func(ctx context.Context, repoEnv []byte, inRepo bool, keep []string) ([]byte, error) {
		if !envIn {
			if envOnHost && !inRepo {
				// Without it, the .env in the repository would hold only the moved values.
				return nil, &MoveError{Path: moved[0].Path, Name: moved[0].Name, Why: MoveNeedsEnv}
			}
			return r.movedEnv(ctx, repoEnv, values, moved)
		}
		// The .env of the host replaces the one in the repository; values moved before that it
		// lacks come along, or ${NAME} would stand empty.
		all := maps.Clone(values)
		if len(keep) > 0 && inRepo {
			carry, err := r.carryMoved(ctx, repoEnv, files[envName].data, keep)
			if err != nil {
				return nil, err
			}
			for n, v := range carry {
				if _, ok := all[n]; !ok {
					all[n] = v
				}
			}
		}
		return r.movedEnv(ctx, files[envName].data, all, moved)
	})
	if err != nil {
		return res, err
	}
	res.Commit = commit
	if commit == "" {
		return res, nil
	}
	r.ReloadConfig(ctx)
	level := audit.Info
	if len(res.Plain) > 0 || len(res.Hidden) > 0 {
		level = audit.Warn
	}
	return res, r.o.Audit.Record(ctx, audit.Entry{Level: level, Code: audit.StackAdopted, Agent: req.Host, Actor: req.Actor, Result: audit.OK, Commit: commit,
		Params: map[string]string{"stack": req.Stack, "files": strconv.Itoa(len(res.Adopted)), "left_out": strconv.Itoa(len(res.LeftOut)),
			"ignored": strconv.Itoa(len(res.Ignored)), "hidden": strconv.Itoa(len(res.Hidden)), "plain": strconv.Itoa(len(res.Plain)),
			"moved": strconv.Itoa(len(res.Moved)), "compose_files": strconv.Itoa(len(req.ComposeFiles))}})
}

// checkAdopt checks the choice against the scan. It returns the paths to take over, sorted,
// and which of them are environment files.
func checkAdopt(req AdoptRequest, offered map[string]protocol.StackFile) ([]string, map[string]bool, error) {
	if len(req.Paths)+len(req.Ignore) == 0 {
		return nil, nil, &InvalidError{Msg: "paths: choose at least one file"}
	}
	if len(req.Paths) > maxAdoptFiles || len(req.Ignore) > maxAdoptFiles || len(req.Reasons) > len(req.Paths) {
		return nil, nil, &InvalidError{Msg: fmt.Sprintf("paths: at most %d files", maxAdoptFiles)}
	}
	envs, seen := map[string]bool{}, map[string]bool{}
	for _, p := range req.Paths {
		f, ok := offered[p]
		// What holds secrets is decided by its name here too, whatever kind the agent says.
		env := ok && protocol.EnvFile(p)
		switch {
		case seen[p]:
			return nil, nil, &InvalidError{Msg: "paths: " + strconv.Quote(clipPath(p)) + " twice"}
		case !ok, !env && (!f.Readable() || stackfiles.Secret(p)), stacks.Reserved(p):
			return nil, nil, &InvalidError{Msg: "paths: " + strconv.Quote(clipPath(p)) + " cannot be taken over"}
		}
		seen[p], envs[p] = true, env
	}
	for _, p := range req.Ignore {
		if _, ok := offered[p]; !ok || seen[p] {
			return nil, nil, &InvalidError{Msg: "ignore: " + strconv.Quote(clipPath(p)) + " is no other file of the stack"}
		}
		seen[p] = true
	}
	for p, reason := range req.Reasons {
		if !slices.Contains(req.Paths, p) {
			return nil, nil, &InvalidError{Msg: "reasons: " + strconv.Quote(clipPath(p)) + " is not taken over"}
		}
		if err := rosdockyml.CheckReason(reason); err != nil {
			return nil, nil, invalid(err)
		}
	}
	return slices.Sorted(slices.Values(req.Paths)), envs, nil
}

func clipPath(p string) string {
	if len(p) > 80 {
		return p[:80] + "…"
	}
	return p
}

// adoptRead reads the files from the host with jobs adopt.read, as many as fit into one, and
// compares each with the checksum of the scan.
func (r *Registry) adoptRead(ctx context.Context, req AdoptRequest, paths []string, offered map[string]protocol.StackFile, envs map[string]bool) (map[string]adoptFile, error) {
	out := map[string]adoptFile{}
	total := int64(0)
	for _, p := range paths {
		if total += offered[p].Size; total > maxAdoptBytes || offered[p].Size > protocol.MaxStackFile {
			return nil, &InvalidError{Msg: "paths: too much to read at once; take the stack over in parts"}
		}
	}
	for len(paths) > 0 {
		n, size, env, variants := 0, int64(0), false, false
		for n < len(paths) && n < protocol.MaxReadFiles && size+offered[paths[n]].Size <= protocol.MaxReadBytes {
			size += offered[paths[n]].Size
			env = env || envs[paths[n]]
			variants = variants || envs[paths[n]] && protocol.EnvVariant(paths[n])
			n++
		}
		n = max(n, 1)
		chunk := paths[:n]
		paths = paths[n:]
		j, err := r.newJob(ctx, req.Host, protocol.KindAdoptRead, req.Actor, protocol.AdoptReadParams{Stack: req.Stack, Paths: chunk, Env: env, EnvVariants: variants})
		if err != nil {
			return nil, err
		}
		got, err := r.wait(ctx, j)
		var je *JobError
		switch {
		case errors.As(err, &je) && (je.Code == protocol.ResultKindUnknown || env && je.Code == protocol.ResultParamsInvalid):
			return nil, ErrAgentOld
		case errors.As(err, &je) && (je.Code == protocol.ResultFileGone || je.Code == protocol.ResultNoStack):
			r.soonScan(req.Host)
			return nil, ErrStackChanged
		case err != nil:
			return nil, err
		}
		var c protocol.StackContents
		if err := got.DecodeData(&c); err != nil || len(c.Files) != len(chunk) {
			return nil, fmt.Errorf("%w: adopt.read", ErrResultInvalid)
		}
		for i, f := range c.Files {
			if f.Path != chunk[i] {
				return nil, fmt.Errorf("%w: adopt.read", ErrResultInvalid)
			}
			data := []byte(f.Content)
			if !envs[f.Path] {
				sum := sha256.Sum256(data)
				if hex.EncodeToString(sum[:]) != offered[f.Path].SHA256 {
					r.soonScan(req.Host)
					return nil, ErrStackChanged
				}
			}
			out[f.Path] = adoptFile{data: data, exec: f.Executable && !envs[f.Path], env: envs[f.Path]}
		}
	}
	return out, nil
}

// ErrResultInvalid: an agent answered with something else than it was asked for.
var ErrResultInvalid = errors.New("agents: the answer of the agent does not fit the question")

// soonScan reads the files of the stacks of a host again in a moment.
func (r *Registry) soonScan(host string) {
	r.mu.Lock()
	if a := r.host(host); a != nil {
		a.stacks.soon(r.o.Now())
	}
	r.mu.Unlock()
}

// adoptCommit writes the files, .rosdockignore and the reasons in one commit; "" if nothing
// changed.
//
// With moved values, env gives the .env to write from the one in the repository at the head
// of the commit (nil, false if there is none); keep are the names moved before that files of
// the stack still use. mv holds the moved values and what the scan says about the files.
func (r *Registry) adoptCommit(ctx context.Context, req AdoptRequest, files map[string]adoptFile, res AdoptResult, codes map[string]string,
	mv moveInfo, cw composeWrite, env func(ctx context.Context, repoEnv []byte, inRepo bool, keep []string) ([]byte, error)) (string, error) {
	base := req.Host + "/" + req.Stack + "/"
	what := slices.Concat(res.Adopted, res.Ignored)
	if len(res.Moved) > 0 && !slices.Contains(what, envName) {
		what = append(what, envName)
	}
	commit, err := r.o.Repo.Commit(ctx, repo.Change{Action: "adopt-stack", Author: req.Actor, Trigger: req.Actor,
		Build: func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
			read := func(p string, def []byte) ([]byte, error) {
				if head == nil {
					return def, nil
				}
				b, err := head.ReadFile(ctx, p)
				if errors.Is(err, repo.ErrNotFound) {
					return def, nil
				}
				return b, err
			}
			e := repo.Edit{Write: map[string]repo.File{},
				Subject: r.o.Msgs.Must("commit.stack.adopted", map[string]string{"agent": req.Host, "stack": req.Stack}),
				Body:    r.o.Msgs.Must("commit.files", map[string]string{"files": joinMax(what, 10)})}
			for _, p := range res.Adopted {
				e.Write[base+p] = repo.File{Data: files[p].data, Executable: files[p].exec}
			}
			if len(res.Ignored) > 0 {
				cur, err := read(base+stacks.IgnoreFile, nil)
				if err != nil {
					return e, err
				}
				e.Write[base+stacks.IgnoreFile] = repo.File{Data: stacks.AppendIgnore(cur, res.Ignored)}
			}
			if len(req.ComposeFiles) > 0 {
				cur, err := read(base+rosdockyml.FileName, nil)
				if err != nil {
					return e, err
				}
				out, list, err := withCompose(cur, cw.suggest, req.ComposeFiles)
				if err != nil {
					return e, err
				}
				e.Write[base+rosdockyml.FileName] = repo.File{Data: out}
				*cw.out = list
			}
			own := rosdockyml.AgentPath(req.Host)
			agentFile, err := read(own, nil)
			if err != nil {
				return e, err
			}
			before := movedBefore(own, agentFile, req.Host, req.Stack)
			// The names moved before that a file of the stack, which this takeover leaves as it
			// is, still refers to: their values stay in the .env.
			var keep []string
			for _, p := range slices.Sorted(maps.Keys(before)) {
				if slices.Contains(res.Adopted, p) {
					continue
				}
				data, err := read(base+p, nil)
				if err != nil {
					return e, err
				}
				for _, n := range before[p] {
					if data != nil && secretmove.Uses(data, n) && !slices.Contains(keep, n) {
						keep = append(keep, n)
					}
				}
			}
			// A name moved before that a file left as it is still uses keeps its value.
			for p, list := range before {
				if slices.Contains(res.Adopted, p) {
					continue
				}
				for _, m := range res.Moved {
					if slices.Contains(list, m.Name) {
						return e, &MoveError{Path: p, Name: m.Name, Why: MoveUsed}
					}
				}
			}
			// While the .env of the stack holds moved values, no Compose file taken over may read
			// it: moved_secrets names them as long as the .env holds them.
			var remaining []string
			for _, list := range before {
				remaining = append(remaining, list...)
			}
			for _, m := range res.Moved {
				remaining = append(remaining, m.Name)
			}
			slices.Sort(remaining)
			if len(remaining) > 0 {
				for _, p := range res.Adopted {
					if !files[p].env && (mv.compose[p] || yamlName(p) && secretmove.IsCompose(files[p].data)) && secretmove.ReadsEnv(files[p].data) {
						return e, &MoveError{Path: p, Name: remaining[0], Why: MoveEnvFile}
					}
				}
			}
			// Nor may a Compose file taken over refer to a name moved before from another file:
			// Compose would fill the moved value in there, into another container (D-165).
			for _, p := range res.Adopted {
				if files[p].env || !(mv.compose[p] || yamlName(p) && secretmove.IsCompose(files[p].data)) {
					continue
				}
				for _, q := range slices.Sorted(maps.Keys(before)) {
					for _, n := range before[q] {
						if q != p && secretmove.Uses(files[p].data, n) {
							return e, &MoveError{Path: p, Name: n, Why: MoveUsed}
						}
					}
				}
			}
			if len(res.Moved) > 0 {
				// The files of the stack in the repository that this takeover leaves as they are.
				rest, problems, err := head.ReadFiles(ctx, func(p string) bool {
					rel, ok := strings.CutPrefix(p, base)
					return ok && !slices.Contains(res.Adopted, rel)
				})
				if err != nil {
					return e, err
				}
				if len(problems) > 0 {
					p := slices.Sorted(maps.Keys(problems))[0]
					return e, &MoveError{Path: strings.TrimPrefix(p, base), Name: res.Moved[0].Name, Why: MoveUnread}
				}
				if err := checkRepoFiles(base, rest, res.Moved, mv.values, mv.compose); err != nil {
					return e, err
				}
				// A Compose file only on the host cannot be checked: it must come along.
				for _, p := range mv.hostOnly {
					if _, ok := rest[base+p]; !ok {
						return e, &MoveError{Path: p, Name: res.Moved[0].Name, Why: MoveHostOnly}
					}
				}
			}
			if len(res.Moved) > 0 || len(keep) > 0 && slices.Contains(res.Adopted, envName) {
				cur, err := read(base+envName, nil)
				if err != nil {
					return e, err
				}
				out, err := env(ctx, cur, cur != nil, keep)
				if err != nil {
					return e, err
				}
				e.Write[base+envName] = repo.File{Data: out}
			}
			next, err := r.movedRecords(ctx, before, res, e.Write[base+envName].Data, func() ([]byte, error) { return read(base+envName, nil) })
			if err != nil {
				return e, err
			}
			if len(res.Hidden) > 0 || !sameRecords(before, next) {
				cur := agentFile
				if cur == nil {
					cur = rosdockyml.NewAgentFile(req.Host)
				}
				for _, h := range res.Hidden {
					if cur, err = rosdockyml.Hide(cur, rosdockyml.IgnoreFile, req.Stack+"/"+h, codes[h], strings.TrimSpace(req.Reasons[h])); err != nil {
						return e, invalid(err)
					}
				}
				for _, p := range slices.Sorted(maps.Keys(next)) {
					if slices.Equal(next[p], before[p]) {
						continue
					}
					if cur, err = rosdockyml.SetMoved(cur, req.Stack, p, next[p]); err != nil {
						return e, invalid(err)
					}
				}
				e.Write[own] = repo.File{Data: cur}
			}
			return e, nil
		}})
	if errors.Is(err, repo.ErrNoChange) {
		return "", nil
	}
	return commit, err
}

// composeWrite is what a takeover needs to write compose_files (D-169): the list to start with
// and where the list written goes.
type composeWrite struct {
	suggest []string
	out     *[]string
}

// joinMax joins at most n items and says how many more there are.
func joinMax(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:n], ", ") + " (+" + strconv.Itoa(len(items)-n) + ")"
}

// offer returns the files of a stack in a scan by their path. An agent without marks of secret
// Compose files (an older one) sends none: then a secret file named like YAML counts as one,
// so that no check drops with the mark.
//
// listed are the files that compose_files names (D-169), or a person names at a takeover: each
// counts as a Compose file, a secret one or a mounted configuration file marked as such.
func offer(files []protocol.StackFile, marks bool, listed []string) map[string]protocol.StackFile {
	out := make(map[string]protocol.StackFile, len(files))
	for _, f := range files {
		if !marks && f.Kind == protocol.FileSecret {
			f.Compose = yamlName(f.Path)
		}
		if slices.Contains(listed, f.Path) {
			switch f.Kind {
			case protocol.FileSecret, protocol.FileConfig:
				f.Compose = true
			case protocol.FileOther:
				f.Kind = protocol.FileCompose
			}
		}
		out[f.Path] = f
	}
	return out
}

// composeFile reports whether a file offered is one that Compose reads: of the kind compose,
// or a secret or configuration file marked as Compose.
func composeFile(f protocol.StackFile) bool {
	return f.Kind == protocol.FileCompose || (f.Kind == protocol.FileSecret || f.Kind == protocol.FileConfig) && f.Compose
}
