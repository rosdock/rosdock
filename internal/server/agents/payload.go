package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/rosdock/rosdock/internal/compose"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/secretmove"
	"github.com/rosdock/rosdock/internal/server/secrets"
	"github.com/rosdock/rosdock/internal/server/stacks"
)

// The payload of a deploy or check (architecture 5.9): the files of a stack at a commit, read
// from Git objects, with the .env files decrypted and the values that rosdock moved out of a
// configuration file filled in again (D-165). The plain text lives only in memory and in the
// sealed message to the agent (D-20).

// Codes of a deploy or check that the server refuses before it sends anything.
const (
	CodeDeployCommit       = "deploy.commit_unknown"       // the repository does not have the commit
	CodeDeployNotInRepo    = "deploy.not_in_repo"          // the stack has no files at the commit
	CodeDeployFile         = "deploy.file_refused"         // a link, a submodule, too large or a name rosdock does not take; params: path
	CodeDeployTooLarge     = "deploy.too_large"            // more files or bytes than a payload may carry
	CodeDeploySettings     = "deploy.settings_invalid"     // the _rosdock.yml of the host or the stack cannot be read; params: path
	CodeDeployNotEncrypted = "deploy.not_encrypted"        // an environment file that must be encrypted is not (6.8); params: path
	CodeDeployDecrypt      = "deploy.decrypt_failed"       // params: path
	CodeDeployValueMissing = "deploy.value_missing"        // a name moved into the .env is not in it (6.8); params: path, name
	CodeDeployComposeFile  = "deploy.compose_file_missing" // compose_files names a file the stack does not have; params: path
	CodeDeployNoRepository = "deploy.no_repository"        // the server has no repository to deploy from
	CodeDeployEnv          = "deploy.env_refused"          // the .env sets a setting of Compose (D-183); params: path
	CodeDeployOverwrite    = "deploy.overwrite_unknown"    // a file to overwrite is not a file of the stack at the commit (O-17); params: path
)

// DeployError is a refusal with a code of the list above, or protocol.ResultComposeRefused.
type DeployError struct {
	Code   string
	Params map[string]string
	err    error
}

func (e *DeployError) Error() string {
	msg := "agents: deploy refused: " + e.Code
	if p := e.Params["path"]; p != "" {
		msg += " (" + clipPath(p) + ")"
	}
	if e.err != nil {
		msg += ": " + e.err.Error()
	}
	return msg
}

func (e *DeployError) Unwrap() error { return e.err }

func refuse(code, p string, err error) *DeployError {
	e := &DeployError{Code: code, err: err}
	if p != "" {
		e.Params = map[string]string{"path": clipPath(p)}
	}
	return e
}

// DeployOptions is what deploying needs from the rest of the server.
type DeployOptions struct {
	// Plain decrypts a file of the repository (secrets.Service.Plain).
	Plain func(ctx context.Context, b []byte) ([]byte, error)
	// EnvMode says how environment files are kept (secrets.Service.EnvMode).
	EnvMode func(ctx context.Context) string
}

// maxBaseCommits bounds the commits a first deploy renders to learn what the host should still
// have (O-17). A file beyond them gets no base: the agent then writes it only where it is
// missing or the same, and names it as changed on the host otherwise.
const maxBaseCommits = 16

// rendered is a stack at one commit as the agent gets it, without base, owner and mode.
type rendered struct {
	files   []protocol.PayloadFile // sorted by path
	compose []string               // compose_files, nil without
	attrs   map[string]rosdockyml.FileAttr
	filled  map[string]bool // files into which the server filled moved values (D-165)
	// secrets are the values of the .env and its variants, so that a comparison never shows
	// one (O-17).
	secrets []string
	// moved are the values rosdock moved out of files of the stack into the .env (D-163, D-165):
	// secrets for sure, so that a comparison hides them however short.
	moved []string
	// fills are the files into which rosdock fills moved values by its settings, also where a
	// value was missing; incomplete says that an env file could not be read or a moved value
	// was missing, so that secrets and filled may lack some.
	fills      map[string]bool
	incomplete bool
}

func (x *rendered) sums() map[string]string {
	out := make(map[string]string, len(x.files))
	for _, f := range x.files {
		out[f.Path] = f.SHA256
	}
	return out
}

// renderMode says how render treats a commit.
type renderMode int

const (
	// renderDeploy: as a deploy writes it, every check applied.
	renderDeploy renderMode = iota
	// renderDeployed: as a deploy of an earlier commit wrote it, to learn what the host should
	// have; files with a problem are left out instead of refusing.
	renderDeployed
	// renderOriginal: as the host had it before rosdock ever deployed, for files that came into
	// the repository from the host (a takeover): every moved value filled in, also in Compose
	// files, which Compose fills in itself once rosdock deployed them (D-163).
	renderOriginal
	// renderDraft: as renderDeploy, for a state the editor made on top of the head and has not
	// committed yet (repo.Draft, D-188); only the server makes such a commit, never a request.
	renderDraft
)

// render reads the files of stack on host at commit.
func (r *Registry) render(ctx context.Context, host, stack, commit string, mode renderMode) (*rendered, error) {
	strict := mode == renderDeploy || mode == renderDraft
	snap := r.o.Repo.At(commit)
	if snap == nil {
		return nil, refuse(CodeDeployCommit, "", nil)
	}
	if mode == renderDeploy {
		// Only what rosdock took over: not a head of the remote it refused (6.3).
		if ok, err := r.o.Repo.Adopted(ctx, commit); err != nil || !ok {
			return nil, refuse(CodeDeployCommit, "", err)
		}
	}
	// A render reads up to 16 MiB and decrypts: a few at once, whoever asks.
	select {
	case r.renders <- struct{}{}:
		defer func() { <-r.renders }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	cfg, err := rosdockyml.Load(ctx, snap, nil)
	if err != nil {
		return nil, refuse(CodeDeployCommit, "", err)
	}
	stackCfg := rosdockyml.StackPath(host, stack)
	for _, p := range cfg.Problems {
		if strict && (p.Path == stackCfg || p.Path == rosdockyml.AgentPath(host)) {
			return nil, refuse(CodeDeploySettings, p.Path, errors.New(p.Message))
		}
	}
	dir := host + "/" + stack + "/"
	// The settings of rosdock in the folder (_rosdock.yml, .rosdockignore) are read as well and
	// do not go to the host: a little room for them.
	raw, exec, problems, err := snap.ReadExecutable(ctx, func(p string) bool { return strings.HasPrefix(p, dir) },
		repo.Limits{File: protocol.MaxPayloadFile, Files: protocol.MaxPayloadFiles + 8, Total: protocol.MaxPayloadBytes + 2<<20})
	if errors.Is(err, repo.ErrTooLarge) {
		return nil, refuse(CodeDeployTooLarge, "", err)
	}
	if err != nil {
		return nil, refuse(CodeDeployCommit, "", err)
	}
	if strict {
		for _, p := range slices.Sorted(maps.Keys(problems)) {
			if rel := strings.TrimPrefix(p, dir); !stacks.Reserved(rel) {
				return nil, refuse(CodeDeployFile, rel, problems[p])
			}
		}
	}
	files := map[string][]byte{}
	for p, b := range raw {
		rel := strings.TrimPrefix(p, dir)
		if !stacks.Reserved(rel) && protocol.ValidStackPath(rel) {
			files[rel] = b
		} else if strict && !stacks.Reserved(rel) {
			return nil, refuse(CodeDeployFile, rel, nil)
		}
	}
	if len(files) == 0 {
		return nil, refuse(CodeDeployNotInRepo, "", nil)
	}
	if strict && len(files) > protocol.MaxPayloadFiles {
		return nil, refuse(CodeDeployTooLarge, "", nil)
	}
	secret := map[string]bool{}
	var values map[string]string
	var found []string
	incomplete := false
	envMode := ""
	if r.o.Deploy.EnvMode != nil {
		envMode = r.o.Deploy.EnvMode(ctx)
	}
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		if !protocol.EnvFile(rel) {
			continue
		}
		b := files[rel]
		if strict && envMode == secrets.ModeEncrypted && !secrets.Encrypted(b) {
			return nil, refuse(CodeDeployNotEncrypted, rel, nil)
		}
		if secrets.Encrypted(b) {
			if r.o.Deploy.Plain == nil {
				return nil, refuse(CodeDeployDecrypt, rel, secrets.ErrNoKey)
			}
			plain, err := r.o.Deploy.Plain(ctx, b)
			if err != nil {
				if !strict {
					delete(files, rel)
					incomplete = true
					continue
				}
				return nil, refuse(CodeDeployDecrypt, rel, err)
			}
			b = plain
		}
		files[rel], secret[rel] = b, true
		found = append(found, envSecrets(b)...)
		if rel == ".env" {
			if strict {
				if err := compose.CheckEnv(b); err != nil {
					return nil, refuse(CodeDeployEnv, rel, err)
				}
			}
			if values, err = secrets.ParseEnv(b); err != nil && strict {
				return nil, refuse(CodeDeployEnv, rel, err)
			}
		}
	}
	list := cfg.ComposeFiles(host, stack)
	if strict {
		for _, c := range list {
			if _, ok := files[c]; !ok {
				return nil, refuse(CodeDeployComposeFile, c, nil)
			}
		}
	}
	// The references are checked on the files as Git has them, before any value is filled in, so
	// that an error never quotes a secret.
	if strict {
		if _, err := compose.CheckRefs(files, list); err != nil {
			e := refuse(protocol.ResultComposeRefused, "", err)
			var re *compose.RefError
			if errors.As(err, &re) {
				e.Params = map[string]string{"path": clipPath(re.File), "ref": clipPath(re.Ref)}
			}
			return nil, e
		}
	}
	// D-165: rosdock fills in the values it moved out of a configuration file; Compose fills in
	// those of a Compose file itself, from the .env (D-163).
	filled, fills := map[string]bool{}, map[string]bool{}
	moved := cfg.MovedOfStack(host, stack)
	var movedValues []string
	for _, rel := range slices.Sorted(maps.Keys(moved)) {
		for _, name := range moved[rel] {
			if v, ok := values[name]; ok {
				movedValues = append(movedValues, v)
			}
		}
	}
	for _, rel := range slices.Sorted(maps.Keys(moved)) {
		b, ok := files[rel]
		if !ok || secret[rel] || (mode != renderOriginal && composeFills(rel, b, list)) {
			continue
		}
		fills[rel] = true
		fill := map[string]string{}
		for _, name := range moved[rel] {
			v, ok := values[name]
			if !ok {
				if strict {
					e := refuse(CodeDeployValueMissing, rel, nil)
					e.Params["name"] = name
					return nil, e
				}
				incomplete = true
				continue
			}
			fill[name] = v
		}
		if len(fill) > 0 {
			files[rel], filled[rel] = secretmove.Insert(b, fill), true
		}
	}
	out := &rendered{compose: list, attrs: cfg.FileSettings(host, stack), filled: filled, secrets: found, moved: movedValues, fills: fills, incomplete: incomplete}
	total := 0
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		b := files[rel]
		total += len(b)
		if strict && (len(b) > protocol.MaxPayloadFile || total > protocol.MaxPayloadBytes) {
			return nil, refuse(CodeDeployTooLarge, rel, nil)
		}
		sum := sha256.Sum256(b)
		f := protocol.PayloadFile{Path: rel, Content: b, SHA256: hex.EncodeToString(sum[:]), Mode: 0o644, Secret: secret[rel]}
		switch {
		case f.Secret:
			f.Mode = 0o600
		case filled[rel]: // it holds values of the .env now; files can give it other rights
			f.Mode = 0o600
		case exec[dir+rel]:
			f.Mode = 0o755
		}
		out.files = append(out.files, f)
	}
	return out, nil
}

// composeFills reports whether Compose, not rosdock, fills in ${NAME} of the file rel: a Compose
// file at the top of the folder of the stack, as only those read the .env beside them (D-163).
// With compose_files only the files it names are Compose files; without it, those that read
// like one.
func composeFills(rel string, b []byte, list []string) bool {
	if strings.Contains(rel, "/") {
		return false
	}
	if list != nil {
		return slices.Contains(list, rel)
	}
	return secretmove.IsCompose(b)
}

// bases returns the checksum each file of the stack should have on the host (O-17): the content
// of the last deploy, or, for a stack that rosdock never deployed here, the content with which
// the file came into the repository. A file without one is written only where it is missing or
// already the same.
func (r *Registry) bases(ctx context.Context, host, stack, commit, last string) map[string]string {
	if last != "" {
		x, err := r.render(ctx, host, stack, last, renderDeployed)
		if err != nil {
			r.log.Warn("the files of the last deploy cannot be read; files changed on the host since are named as changed", "agent", host, "stack", stack, "err", err)
			return nil
		}
		return x.sums()
	}
	added, err := r.o.Repo.At(commit).Added(ctx, host+"/"+stack)
	if err != nil {
		r.log.Warn("cannot learn where the files of a stack came from; files that differ on the host are named as changed", "agent", host, "stack", stack, "err", err)
		return nil
	}
	byCommit := map[string][]string{}
	for p, c := range added {
		byCommit[c] = append(byCommit[c], strings.TrimPrefix(p, host+"/"+stack+"/"))
	}
	out := map[string]string{}
	for i, c := range slices.Sorted(maps.Keys(byCommit)) {
		if i == maxBaseCommits {
			break
		}
		x, err := r.render(ctx, host, stack, c, renderOriginal)
		if err != nil {
			continue
		}
		sums := x.sums()
		for _, p := range byCommit[c] {
			if s := sums[p]; s != "" {
				out[p] = s
			}
		}
	}
	return out
}

// payloadOf builds the payload of a deploy.
func (r *Registry) payloadOf(ctx context.Context, j *job) (protocol.Payload, error) {
	d := j.deploy
	x, err := r.render(ctx, j.agent, j.desc.Stack, d.commit, renderDeploy)
	if err != nil {
		return protocol.Payload{}, err
	}
	pl := protocol.Payload{Job: j.desc.ID, Commit: d.commit, ComposeFiles: x.compose, Allowed: d.allowed, Overwrite: d.overwrite}
	// Only to a host that says it watches: an older agent refuses an unknown member (D-187).
	r.mu.Lock()
	a := r.host(j.agent)
	watches := a != nil && (a == r.local || a.watch)
	r.mu.Unlock()
	if watches {
		pl.Watch = r.Config().Watch()
	}
	// The last recorded deploy. One that still watches is not recorded yet; the host also takes
	// the sums it wrote itself (D-187).
	last, _, err := r.LastDeploy(ctx, j.agent, j.desc.Stack)
	if err != nil {
		return protocol.Payload{}, err
	}
	base := r.bases(ctx, j.agent, j.desc.Stack, d.commit, last)
	if err := x.withAttrs(); err != nil {
		return protocol.Payload{}, err
	}
	for i := range x.files {
		if b := base[x.files[i].Path]; b != "" && b != x.files[i].SHA256 {
			x.files[i].Base = b
		}
	}
	pl.Files = x.files
	if err := pl.Check(); err != nil {
		return protocol.Payload{}, refuse(CodeDeployTooLarge, "", err)
	}
	return pl, nil
}

// withAttrs gives the files the mode and owner of files in the _rosdock.yml of the stack (D-177).
// A path the stack does not have is passed over.
func (x *rendered) withAttrs() error {
	for i := range x.files {
		f := &x.files[i]
		a, ok := x.attrs[f.Path]
		if !ok {
			continue
		}
		if (f.Secret || x.filled[f.Path]) && a.Mode&0o077 != 0 { // a filled file holds values of the .env
			return refuse(CodeDeploySettings, f.Path, errors.New("files: a file with secrets stays readable for its owner only"))
		}
		at := &protocol.FileAttr{Mode: a.Mode}
		if a.UID >= 0 {
			if a.UID > math.MaxInt || a.GID > math.MaxInt {
				return refuse(CodeDeploySettings, f.Path, errors.New("files: owner too large for this server"))
			}
			uid, gid := int(a.UID), int(a.GID)
			at.UID, at.GID = &uid, &gid
		}
		f.Attr = at
	}
	return nil
}

// checkPayloadOf builds the payload of a check of stack at commit: the files as a deploy writes
// them, without what a deploy needs of the host (D-183).
func (r *Registry) checkPayloadOf(ctx context.Context, id, host, stack, commit string, mode renderMode) (*protocol.Payload, error) {
	x, err := r.render(ctx, host, stack, commit, mode)
	if err != nil {
		return nil, err
	}
	pl := &protocol.Payload{Job: id, ComposeFiles: x.compose, Files: x.files}
	if err := pl.Check(); err != nil {
		return nil, refuse(CodeDeployTooLarge, "", err)
	}
	return pl, nil
}

// maxRenders is how many payloads the server renders at once: each reads up to 16 MiB from Git.
const maxRenders = 4
