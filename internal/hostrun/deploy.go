package hostrun

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/volume"
	"golang.org/x/sys/unix"

	"github.com/rosdock/rosdock/internal/compose"
	"github.com/rosdock/rosdock/internal/execx"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
	"github.com/rosdock/rosdock/internal/safefs"
	"github.com/rosdock/rosdock/internal/stackfiles"
)

// ResultStackBusy is the code of a job for a stack on which another job runs (architecture 5.8).
const ResultStackBusy = "stack.busy"

// RunDir is the folder of the working files of jobs in the data directory of a host
// (architecture 6.5, 6.6): run/<job>/docker is the DOCKER_CONFIG of Compose, of rosdock's own,
// so that it never reads the credentials of whoever runs Docker on the host; run/<job>/stack
// holds the files of a check (D-183). A job removes its folder at its end, and a host removes
// the whole folder at its start: what is in it holds secrets.
const RunDir = "run"

const (
	dockerConfigDir = "docker"
	checkStackDir   = "stack"
)

// labelProject is the label of a container that names its Compose project.
const (
	labelProject    = "com.docker.compose.project"
	labelService    = "com.docker.compose.service"
	labelWorkingDir = "com.docker.compose.project.working_dir"
)

// DeployState tells whether the stacks directory dir can take a deploy (D-184): there and a
// directory, and writable for this process.
func DeployState(dir string) string {
	if dir == "" {
		return protocol.DeployNoDir
	}
	var st unix.Stat_t
	if err := unix.Stat(dir, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return protocol.DeployNoDir
	}
	if err := unix.Access(dir, unix.W_OK); err != nil {
		return protocol.DeployReadOnly
	}
	return protocol.DeployReady
}

// CleanRuns removes what jobs left behind, at the start of a host.
func CleanRuns(data *safefs.Dir) error {
	err := data.RemoveAll(RunDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// canDeploy reports whether h has what deploying and checking need.
func (h Host) canDeploy() bool {
	return h.Link != nil && h.Data != nil && h.DataPath != "" && h.Busy != nil
}

// runFolder creates the folder of the working files of job j, with its DOCKER_CONFIG, and
// returns its name in the data directory and a function that removes it.
func (h Host) runFolder(j protocol.Job) (string, func(), error) {
	name := RunDir + "/" + j.ID
	for _, d := range []string{RunDir, name, name + "/" + dockerConfigDir} {
		if err := h.Data.Mkdir(d, 0o700); err != nil {
			return "", nil, err
		}
	}
	return name, func() {
		if err := h.Data.RemoveAll(name); err != nil {
			h.Log.Warn("the working files of a job could not be removed; they go at the next start", logx.KeyArea, "jobs", "job", j.ID, "err", err)
		}
	}, nil
}

// runner is Compose for the job whose folder is run.
func (h Host) runner(run string) compose.Runner {
	return compose.Runner{CLI: h.ComposeCLI, Host: h.DockerHost, Config: path.Join(h.DataPath, run, dockerConfigDir), Log: h.Log}
}

func failed(res protocol.JobResult, code string, params map[string]string, data any) protocol.JobResult {
	res.Status, res.Code, res.Params = protocol.JobFailed, code, params
	if data != nil {
		if b, err := json.Marshal(data, json.Deterministic(true)); err == nil && len(b) < maxRevealData {
			res.Data = b
		}
	}
	return res
}

// fetchPayload fetches and checks the payload of job j.
func fetchPayload(ctx context.Context, h Host, j protocol.Job, commit string) (protocol.Payload, bool) {
	pl, err := h.Link.Payload(ctx, j.ID)
	if err != nil {
		h.Log.Warn("the files of a job could not be fetched", logx.KeyArea, "jobs", "job", j.ID, "err", err)
		return pl, false
	}
	if err := pl.Check(); err != nil || pl.Job != j.ID || pl.Commit != commit {
		h.Log.Warn("the files of a job do not fit it", logx.KeyArea, "jobs", "job", j.ID, "err", err)
		return pl, false
	}
	if commit == "" && (pl.Allowed != nil || pl.Overwrite != nil) {
		return pl, false
	}
	return pl, true
}

// secretsOf returns the contents of the secret files of a payload.
func secretsOf(pl protocol.Payload) [][]byte {
	var out [][]byte
	for _, f := range pl.Files {
		if f.Secret {
			out = append(out, f.Content)
		}
	}
	return out
}

// filesOf returns the contents of a payload by path.
func filesOf(pl protocol.Payload) map[string][]byte {
	m := make(map[string][]byte, len(pl.Files))
	for _, f := range pl.Files {
		m[f.Path] = f.Content
	}
	return m
}

// composeList returns the Compose files of a payload: the list, or Compose's own names.
func composeList(pl protocol.Payload) []string {
	if len(pl.ComposeFiles) > 0 {
		return pl.ComposeFiles
	}
	var paths []string
	for _, f := range pl.Files {
		paths = append(paths, f.Path)
	}
	return stackfiles.DefaultCompose(paths)
}

// configError turns the output of a failed `compose config` into the error a person sees: the
// secrets of the payload and values that look like secrets are blacked out (A4.1), at most
// MaxCheckError.
func configError(res execx.Result, err error, mask *strings.Replacer, rules *redact.Rules) string {
	text := strings.TrimSpace(protocol.CleanLog(res.Stderr))
	if text == "" {
		text = err.Error()
	}
	text = mask.Replace(text)
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		hidden, _ := rules.Text(line)
		lines = append(lines, hidden)
	}
	return redact.Cut(strings.Join(lines, "\n"), protocol.MaxCheckError)
}

// linkCheck returns the Lstat of compose.Parse for the folder prefix in root ("" for root
// itself); a path that cannot be checked counts as one through a link.
func linkCheck(root *safefs.Dir, prefix string) compose.Lstat {
	return func(rel string) bool {
		if root == nil {
			return false
		}
		if prefix != "" {
			rel = prefix + "/" + rel
		}
		link, err := root.ThroughLink(rel)
		return link || err != nil
	}
}

// writableMounts returns the folders of the host that the containers on the host may write,
// through a bind mount or a local volume bound to a folder: below them a link can appear at
// any time (D-183). Docker names such a volume by its folder in /var/lib/docker, so its device
// comes from the volume; a relative device is a path from the root of the host, as Docker
// takes it.
func writableMounts(all []container.Summary, vols []volume.Volume) []string {
	bound := map[string]string{}
	for _, v := range vols {
		if (v.Driver == "" || v.Driver == "local") && v.Options["device"] != "" &&
			slices.ContainsFunc(strings.Split(v.Options["o"], ","), func(o string) bool { o = strings.TrimSpace(o); return o == "bind" || o == "rbind" }) {
			bound[v.Name] = path.Join("/", v.Options["device"])
		}
	}
	var out []string
	for _, c := range all {
		for _, m := range c.Mounts {
			switch {
			case !m.RW:
			case m.Type == "bind" && path.IsAbs(m.Source):
				out = append(out, path.Clean(m.Source))
			case m.Type == "volume" && bound[m.Name] != "":
				out = append(out, bound[m.Name])
			}
		}
	}
	return out
}

// hostState is what the checks after config need from Docker: the containers and the folders
// they may write.
func hostState(ctx context.Context, h Host) ([]container.Summary, []string, error) {
	all, err := h.Docker.Containers(ctx)
	if err != nil {
		return nil, nil, err
	}
	vols, err := h.Docker.Volumes(ctx)
	if err != nil {
		return nil, nil, err
	}
	return all, writableMounts(all, vols), nil
}

// existsIn tells whether a path below prefix of root exists; one that cannot be checked counts
// as there.
func existsIn(root *safefs.Dir, prefix string) func(string) bool {
	return func(rel string) bool {
		if root == nil {
			return false
		}
		if prefix != "" {
			rel = prefix + "/" + rel
		}
		_, err := root.Stat(rel)
		return !errors.Is(err, fs.ErrNotExist)
	}
}

// envFileOf returns the project env file of a payload for --env-file: its .env, or "".
func envFileOf(pl protocol.Payload, dir string) string {
	for _, f := range pl.Files {
		if f.Path == ".env" {
			return path.Join(dir, ".env")
		}
	}
	return ""
}

// readChecks checks what Compose reads besides the Compose files, after `config` (D-183): the
// env and label files must be files of the payload, an env file that Compose reads if it exists
// and the .env of the stack must not exist on the host unless the payload has them, and nothing Compose reads may lie where
// a container may write, as a link could be swapped in there before the next step. refs come
// from CheckRefs; exists tells whether a path of the stack exists on the host. It returns the
// path refused and why.
func readChecks(pl protocol.Payload, m compose.Model, refs compose.Refs, dir string, exists func(string) bool) (string, string) {
	files := filesOf(pl)
	for _, f := range refs.Absent {
		if exists(f) {
			return f, "is an env file that Compose reads beside an included file, and only the host has it; add it to the repository or remove it"
		}
	}
	// Compose gets only the .env of the payload (--env-file); with one only on the host, as in the
	// secrets mode off, the variables of the stack would be empty without a word (owner,
	// 2026-12-23).
	if _, ok := files[".env"]; !ok && exists(".env") {
		return ".env", "is only on the host, not in the repository: Compose would get none of its variables, so rosdock does not deploy the stack. Keep the .env in the repository (secrets mode encrypted) or remove it from the host"
	}
	read := slices.Clone(refs.Read)
	for _, f := range m.EnvFiles {
		if _, ok := files[f]; !ok {
			return f, "is an env or label file that the repository does not hold; Compose would read the one on the host"
		}
	}
	if _, ok := files[".env"]; ok {
		read = append(read, ".env")
	}
	for _, f := range slices.Concat(read, m.EnvFiles) {
		if compose.Under(path.Join(dir, f), m.Writable, true) {
			return f, "lies in a folder that a container may write; rosdock does not read it from there"
		}
	}
	return "", ""
}

// holdsSecret reports whether an access or one of texts holds the value of a secret file.
func holdsSecret(values []string, access []protocol.Access, texts ...string) bool {
	holds := func(text string) bool {
		return slices.ContainsFunc(values, func(v string) bool { return strings.Contains(text, v) })
	}
	for _, a := range access {
		if holds(a.Detail) {
			return true
		}
	}
	return slices.ContainsFunc(texts, holds)
}

// valueInPaths is the error of a deploy or check whose paths or names hold a secret.
const valueInPaths = "a path or a name in the Compose files holds the value of a secret; rosdock does not take it"

// deploy runs stack.deploy (prompt 6.9): it writes the files of the payload, runs `compose
// config` and refuses more access than was confirmed (D-176), then pull, build and up, and
// restarts services whose mounted files changed (D-178).
func deploy(ctx context.Context, h Host, j protocol.Job) protocol.JobResult {
	res := protocol.JobResult{Job: j.ID}
	var p protocol.DeployParams
	if names.Stack(j.Stack) != nil || j.DecodeParams(&p) != nil || p.Check() != nil {
		res.Status, res.Code = protocol.JobRejected, protocol.ResultParamsInvalid
		return res
	}
	// A deploy of the stack that only watches its services ends for this one (D-187).
	if !h.Busy.endWatch(ctx, j.Stack, watchEndWait) {
		return failed(res, ResultStackBusy, nil, nil)
	}
	defer h.Busy.release(j.Stack)
	if st := DeployState(h.StacksDir); st != protocol.DeployReady {
		return failed(res, protocol.ResultStacksDir, map[string]string{"problem": st}, nil)
	}
	pl, ok := fetchPayload(ctx, h, j, p.Commit)
	if !ok {
		return failed(res, protocol.ResultPayload, nil, nil)
	}
	run, done, err := h.runFolder(j)
	if err != nil {
		h.Log.Error("the working folder of a job cannot be created; check the data directory", logx.KeyArea, "jobs", "job", j.ID, "err", err)
		return failed(res, protocol.ResultWriteFailed, map[string]string{"path": RunDir}, nil)
	}
	done = sync.OnceFunc(done)
	defer done()
	log := newJobLog(ctx, h.Link, j.ID, h.Log, secretsOf(pl))
	defer log.Close()
	d := &deployer{h: h, job: j, params: p, pl: pl, log: log, stack: j.Stack, dir: path.Join(h.StacksDir, j.Stack), files: composeList(pl),
		compose: h.runner(run), cleanup: done}
	d.envFile = envFileOf(pl, d.dir)
	if len(d.files) == 0 {
		log.Line("Not deployed: the stack has no Compose file")
		return failed(res, protocol.ResultNoCompose, nil, nil)
	}
	out := d.run(ctx)
	out.Job = j.ID
	if out.Status == protocol.JobSucceeded {
		h.Log.Info("stack deployed", logx.KeyArea, "jobs", "job", j.ID, "stack", j.Stack, "commit", p.Commit[:12])
	}
	return out
}

type deployer struct {
	h       Host
	job     protocol.Job
	params  protocol.DeployParams
	pl      protocol.Payload
	log     *jobLog
	stack   string
	dir     string      // the folder of the stack on the host
	root    *safefs.Dir // the stacks directory
	sroot   *safefs.Dir // the folder of the stack: no file operation reaches beyond it
	envFile string      // the project env file (--env-file)
	data    protocol.DeployData
	files   []string // the Compose files, always given (D-182, M-DOCKER-05)
	project string   // the project name, checked, given to every step after config
	compose compose.Runner
	cleanup func() // removes the working folder of the job; once
}

// write is a file of the payload to write.
type write struct {
	file   protocol.PayloadFile
	exists bool // replaces a file
}

func (d *deployer) run(ctx context.Context) protocol.JobResult {
	var res protocol.JobResult
	root, err := safefs.Open(d.h.StacksDir)
	if err != nil {
		return failed(res, protocol.ResultStacksDir, map[string]string{"problem": protocol.DeployNoDir}, nil)
	}
	defer root.Close()
	d.root = root
	d.log.Line("Deploying %s at commit %s", d.stack, d.params.Commit[:12])

	// Write the files, unless one changed on the host (O-17).
	d.log.Line("Step 1 of 5: write the files")
	refs, err := compose.CheckRefs(filesOf(d.pl), d.pl.ComposeFiles)
	if err == nil {
		if env, ok := filesOf(d.pl)[".env"]; ok {
			err = compose.CheckEnv(env)
		}
	}
	if err != nil {
		var re *compose.RefError
		params := map[string]string{}
		if errors.As(err, &re) {
			params["path"], params["ref"] = re.File, redact.Cut(d.log.mask.Replace(re.Ref), protocol.MaxText)
		}
		d.log.Line("Not deployed: %s", d.log.mask.Replace(err.Error()))
		return failed(res, protocol.ResultComposeRefused, params, nil)
	}
	// Every file operation below goes through the folder of the stack, opened as its own root,
	// so that a link a container swaps in never leads into another stack (M-FS-01).
	uid, gid := d.newOwner()
	if err := d.root.MkdirAs(d.stack, 0o755, uid, gid); err != nil {
		d.log.Line("Not deployed: the folder of the stack cannot be created, or is not a folder")
		return failed(res, protocol.ResultWriteFailed, map[string]string{"path": "."}, nil)
	}
	sroot, err := d.root.Sub(d.stack)
	if err != nil {
		d.log.Line("Not deployed: the folder of the stack is not a folder, or leads through a link")
		return failed(res, protocol.ResultWriteFailed, map[string]string{"path": "."}, nil)
	}
	defer sroot.Close()
	d.sroot = sroot
	man, err := loadManifest(d.h.Data, d.stack)
	if err != nil {
		d.h.Log.Warn("the manifest of a stack cannot be read; rosdock deletes no file of it this time", logx.KeyArea, "jobs",
			"stack", d.stack, "err", err)
		man = Manifest{Files: map[string]ManifestFile{}}
	}
	writes, conflicts, failPath := d.plan(man)
	if failPath != "" {
		d.log.Line("Not deployed: %s is not a regular file on the host, or cannot be read", failPath)
		return failed(res, protocol.ResultWriteFailed, map[string]string{"path": failPath}, nil)
	}
	if len(conflicts) > 0 {
		for _, c := range conflicts {
			d.log.Line("Changed on the host: %s", c.Path)
		}
		d.log.Line("Not deployed: %d files were changed on the host. Take them over into the repository, or choose to overwrite them.", len(conflicts))
		return failed(res, protocol.ResultChangedOnHost, nil, protocol.DeployData{Conflicts: conflicts})
	}
	changed, failPath := d.writeAll(man, writes, uid, gid)
	if failPath != "" {
		d.log.Line("Not deployed: %s could not be written", failPath)
		return failed(res, protocol.ResultWriteFailed, map[string]string{"path": failPath}, d.data)
	}
	d.log.Line("%d written, %d removed, %d left as they changed on the host", d.data.Written, d.data.Removed, len(d.data.Kept))

	// What Compose makes of them, and the access to the host it gives (D-176).
	d.log.Line("Step 2 of 5: check the Compose files")
	cr, err := d.compose.Run(ctx, compose.Call{Dir: d.dir, Files: d.files, EnvFile: d.envFile,
		Args: []string{"config", "--no-env-resolution", "--format", "json"}, Timeout: compose.ConfigTimeout, MaxOutput: 8 << 20})
	if err != nil {
		d.data.Error = configError(cr, err, d.log.mask, d.rules())
		d.log.Line("Compose does not take the files:\n%s", d.data.Error)
		return failed(res, protocol.ResultConfigInvalid, nil, d.data)
	}
	all, writable, err := hostState(ctx, d.h)
	if err != nil {
		return failed(res, protocol.ResultDocker, nil, d.data)
	}
	model, access, err := compose.Parse(cr.Stdout, d.dir, d.dir, linkCheck(sroot, ""), writable)
	if err != nil {
		d.data.Error = configError(execx.Result{}, err, d.log.mask, d.rules())
		d.log.Line("Not deployed: %s", d.data.Error)
		return failed(res, protocol.ResultConfigInvalid, nil, d.data)
	}
	// The resolved paths and names must not carry a secret to the server (D-183, M-DOCKER-07).
	if holdsSecret(d.log.values, access, slices.Concat([]string{model.Name}, model.ExternalNetworks, model.ExternalVolumes, model.EnvFiles, model.Writable)...) {
		d.data.Error = valueInPaths
		d.log.Line("Not deployed: %s", d.data.Error)
		return failed(res, protocol.ResultConfigInvalid, nil, d.data)
	}
	if f, why := readChecks(d.pl, model, refs, d.dir, existsIn(sroot, "")); f != "" {
		d.log.Line("Not deployed: %s %s", f, why)
		return failed(res, protocol.ResultComposeRefused, map[string]string{"path": f, "ref": f}, nil)
	}
	if gained := protocol.GainedAccess(d.pl.Allowed, access); len(gained) > 0 {
		for _, a := range gained {
			d.log.Line("Not confirmed: %s gets %s %s", a.Service, a.Kind, a.Detail)
		}
		d.log.Line("Not started: the services would get access to the host that nobody confirmed")
		d.data.Access = gained
		return failed(res, protocol.ResultAccessUnconfirmed, nil, d.data)
	}
	d.data.Access = access
	if !d.ownProject(model.Name, all) {
		d.log.Line("Not deployed: the project name %s belongs to containers of another folder", model.Name)
		return failed(res, protocol.ResultProjectForeign, map[string]string{"name": redact.Cut(model.Name, protocol.MaxText)}, d.data)
	}
	d.project = model.Name
	d.noteProject()
	if code, params := d.externals(ctx, model); code != "" {
		d.log.Line("Not started: the %s %s does not exist on this host. Deploy the stack that creates it first.", params["kind"], params["name"])
		return failed(res, code, params, d.data)
	}

	before := byService(all, d.project)
	stopped := d.stoppedServices(ctx, before, model)

	d.log.Line("Step 3 of 5: pull the images")
	if r := d.step(ctx, protocol.StepPull, compose.PullTimeout, "pull", "--ignore-buildable"); r != nil {
		return *r
	}
	d.log.Line("Step 4 of 5: build the images")
	if slices.ContainsFunc(sortedKeys(model.Services), func(s string) bool { return model.Services[s].Build }) {
		if r := d.step(ctx, protocol.StepBuild, compose.BuildTimeout, "build", "--pull"); r != nil {
			return *r
		}
	} else {
		d.log.Line("No service is built here")
	}

	d.log.Line("Step 5 of 5: start the services")
	start := sortedKeys(model.Services)
	if !d.params.StartStopped && len(stopped) > 0 {
		start = slices.DeleteFunc(start, func(s string) bool { return slices.Contains(stopped, s) })
		d.data.Stopped = stopped
		d.log.Line("Stay stopped, as someone stopped them: %s", strings.Join(stopped, ", "))
	}
	up := []string{"up", "--detach"}
	if d.params.RemoveOrphans {
		// Only on an explicit choice (D-189): a container of the project whose service the
		// files no longer have is removed, its named volumes stay. Without up nothing goes.
		up = append(up, "--remove-orphans")
	}
	if len(start) < len(model.Services) {
		up = slices.Concat(up, []string{"--"}, start)
	}
	upAt := time.Now()
	if len(start) == 0 {
		d.log.Line("Nothing is started: every service of the stack is stopped")
		if d.params.RemoveOrphans {
			d.log.Line("Leftover containers stay as well, as nothing is started")
		}
	} else {
		if d.params.RemoveOrphans {
			d.log.Line("Containers of services the Compose files no longer have are removed")
		}
		if r := d.step(ctx, protocol.StepUp, compose.UpTimeout, up...); r != nil {
			return *r
		}
	}

	// A running service whose mounted file changed sees it only after a restart (D-178).
	if len(start) > 0 && len(changed) > 0 {
		now, err := d.h.Docker.Containers(ctx)
		if err != nil {
			return failed(res, protocol.ResultDocker, nil, d.data)
		}
		after := byService(now, d.project)
		abs := make([]string, 0, len(changed))
		for _, c := range changed {
			abs = append(abs, path.Join(d.dir, c))
		}
		restart := toRestart(model, before, after, start, abs)
		if len(restart) > 0 {
			d.log.Line("Restart, as files they mount changed: %s", strings.Join(restart, ", "))
			if r := d.step(ctx, protocol.StepRestart, compose.RestartTimeout, append([]string{"restart", "--"}, restart...)...); r != nil {
				return *r
			}
			d.data.Restarted = restart
		}
	}
	d.log.Line("Deployed")
	// Watching needs neither the working folder (with the registry login) nor the files of
	// the payload: they go now, not after the watching.
	d.cleanup()
	d.pl.Files = nil
	d.data.Watch = d.watch(ctx, start, upAt)
	res.Status = protocol.JobSucceeded
	res.Data, _ = json.Marshal(d.data, json.Deterministic(true))
	return res
}

func (d *deployer) rules() *redact.Rules {
	if d.h.Rules != nil {
		return d.h.Rules
	}
	return redact.Default()
}

// plan compares the files of the payload with the host. A file whose content on the host is
// neither the new one, nor the one the server expects (Base), nor the one rosdock wrote last
// (the manifest), nor one a person chose to overwrite, changed on the host (O-17).
func (d *deployer) plan(man Manifest) (writes []write, conflicts []protocol.Conflict, failPath string) {
	over := map[string]string{}
	for _, o := range d.pl.Overwrite {
		over[o.Path] = o.SHA256
	}
	for _, f := range d.pl.Files {
		name := f.Path
		sum, _, err := d.sroot.Sum(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if link, lerr := d.sroot.ThroughLink(name); link || lerr != nil {
				return nil, nil, f.Path
			}
			writes = append(writes, write{file: f})
		case err != nil:
			return nil, nil, f.Path // a link, a folder or a device: rosdock never writes through it
		case sum == f.SHA256:
			writes = append(writes, write{file: f, exists: true}) // only the mode and owner of D-177 may change
		case sum == f.Base || (man.Files[f.Path].SHA256 == sum) || over[f.Path] == sum:
			writes = append(writes, write{file: f, exists: true})
		default:
			conflicts = append(conflicts, protocol.Conflict{Path: f.Path, SHA256: sum})
		}
	}
	return writes, conflicts, ""
}

// newOwner is the owner of new files and folders of the stack: that of its Compose file, else
// that of its folder, else that of the stacks directory; never root by default (prompt 5.6).
func (d *deployer) newOwner() (uid, gid int) {
	for _, f := range composeList(d.pl) {
		if o, err := d.root.OwnerOf(d.stack + "/" + f); err == nil {
			return o.UID, o.GID
		}
	}
	if o, err := d.root.DirOwner(d.stack); err == nil {
		return o.UID, o.GID
	}
	if o, err := d.root.DirOwner("."); err == nil {
		return o.UID, o.GID
	}
	return -1, -1
}

// writeAll writes the planned files, deletes those that rosdock wrote before and the
// repository no longer has (only while unchanged, prompt 5.6), sets the mode and owner of
// D-177 and saves the manifest. It returns the changed paths, relative to the stack.
func (d *deployer) writeAll(man Manifest, writes []write, uid, gid int) (changed []string, failPath string) {
	next := Manifest{Commit: d.params.Commit, Files: map[string]ManifestFile{}, Project: man.Project}
	// keep saves what is true now and returns. After a failure the files rosdock wrote before
	// stay in it with those written so far, as all of them are rosdock's.
	keep := func(failPath string) ([]string, string) {
		if failPath != "" {
			next.Commit = man.Commit
			for k, v := range man.Files {
				if _, ok := next.Files[k]; !ok {
					next.Files[k] = v
				}
			}
		}
		if err := saveManifest(d.h.Data, d.stack, next); err != nil {
			d.h.Log.Error("cannot write the manifest of a stack; check the data directory", logx.KeyArea, "jobs", "stack", d.stack, "err", err)
		}
		return changed, failPath
	}
	inPayload := map[string]bool{}
	for _, w := range writes {
		f := w.file
		inPayload[f.Path] = true
		name := f.Path
		if dir := path.Dir(f.Path); dir != "." {
			parts := strings.Split(dir, "/")
			for i := range parts {
				if err := d.sroot.MkdirAs(strings.Join(parts[:i+1], "/"), 0o755, uid, gid); err != nil {
					return keep(f.Path)
				}
			}
		}
		mode, fuid, fgid := fs.FileMode(f.Mode), uid, gid
		if w.exists {
			o, err := d.sroot.OwnerOf(name)
			if err != nil {
				return keep(f.Path)
			}
			mode, fuid, fgid = o.Mode, o.UID, o.GID // overwriting keeps them (D-177)
		}
		if f.Secret {
			mode = 0o600
		}
		sum, _, _ := d.sroot.Sum(name)
		if !w.exists || sum != f.SHA256 {
			if err := d.sroot.WriteFileAs(name, f.Content, mode, fuid, fgid); err != nil {
				d.h.Log.Warn("a file of a stack could not be written", logx.KeyArea, "jobs", "stack", d.stack, "path", f.Path, "err", err)
				return keep(f.Path)
			}
			changed = append(changed, f.Path)
			d.data.Written++
		} else if o, err := d.sroot.OwnerOf(name); err == nil && f.Secret && o.Mode != 0o600 {
			if err := d.sroot.SetOwner(name, 0o600, -1, -1); err != nil { // secret files are 0600 (prompt 5.6)
				return keep(f.Path)
			}
		}
		if a := f.Attr; a != nil {
			u, g := -1, -1
			if a.UID != nil {
				u = *a.UID
			}
			if a.GID != nil {
				g = *a.GID
			}
			if err := d.sroot.SetOwner(name, fs.FileMode(a.Mode), u, g); err != nil {
				d.h.Log.Warn("the mode or owner of a file could not be set", logx.KeyArea, "jobs", "stack", d.stack, "path", f.Path, "err", err)
				return keep(f.Path)
			}
		}
		o, err := d.sroot.OwnerOf(name)
		if err != nil {
			return keep(f.Path)
		}
		next.Files[f.Path] = ManifestFile{SHA256: f.SHA256, Mode: uint32(o.Mode), UID: o.UID, GID: o.GID}
	}
	for _, p := range sortedKeys(man.Files) {
		if inPayload[p] {
			continue
		}
		name := p
		sum, _, err := d.sroot.Sum(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil || sum != man.Files[p].SHA256:
			d.data.Kept = append(d.data.Kept, p) // changed on the host: it is no longer rosdock's
		default:
			if err := d.sroot.Remove(name); err != nil {
				d.data.Kept = append(d.data.Kept, p)
				continue
			}
			changed = append(changed, p)
			d.data.Removed++
		}
	}
	return keep("")
}

// noteProject keeps the project name in the manifest of the stack, so that a remove takes down
// the right project even when no container of it is left (D-189).
func (d *deployer) noteProject() {
	man, err := loadManifest(d.h.Data, d.stack)
	if err != nil || man.Project == d.project {
		return
	}
	man.Project = d.project
	if err := saveManifest(d.h.Data, d.stack, man); err != nil {
		d.h.Log.Error("cannot write the manifest of a stack; check the data directory", logx.KeyArea, "jobs", "stack", d.stack, "err", err)
	}
}

// step runs one step of Compose with its output in the log; nil if it succeeded.
func (d *deployer) step(ctx context.Context, step string, timeout time.Duration, args ...string) *protocol.JobResult {
	r, err := d.compose.Run(ctx, compose.Call{Dir: d.dir, Files: d.files, EnvFile: d.envFile, Project: d.project, Args: args, Timeout: timeout, Live: d.log.Live,
		MaxOutput: 64 << 10})
	if err == nil {
		return nil
	}
	d.log.Line("The step %s failed (exit code %d)", step, r.ExitCode)
	res := failed(protocol.JobResult{}, protocol.ResultStepFailed, map[string]string{"step": step, "exit_code": strconv.Itoa(r.ExitCode)}, d.data)
	return &res
}

// externals checks that the external networks and volumes exist (D-180).
func (d *deployer) externals(ctx context.Context, m compose.Model) (string, map[string]string) {
	if len(m.ExternalNetworks) > 0 {
		list, err := d.h.Docker.Networks(ctx)
		if err != nil {
			return protocol.ResultDocker, nil
		}
		have := map[string]bool{}
		for _, n := range list {
			have[n.Name] = true
		}
		for _, n := range m.ExternalNetworks {
			if !have[n] {
				return protocol.ResultExternalMissing, map[string]string{"kind": "network", "name": redact.Cut(n, protocol.MaxText)}
			}
		}
	}
	if len(m.ExternalVolumes) > 0 {
		list, err := d.h.Docker.Volumes(ctx)
		if err != nil {
			return protocol.ResultDocker, nil
		}
		have := map[string]bool{}
		for _, v := range list {
			have[v.Name] = true
		}
		for _, v := range m.ExternalVolumes {
			if !have[v] {
				return protocol.ResultExternalMissing, map[string]string{"kind": "volume", "name": redact.Cut(v, protocol.MaxText)}
			}
		}
	}
	return "", nil
}

// byService returns the containers of project, by service.
func byService(all []container.Summary, project string) map[string][]container.Summary {
	out := map[string][]container.Summary{}
	for _, c := range all {
		if c.Labels[labelProject] == project && c.Labels[labelService] != "" {
			out[c.Labels[labelService]] = append(out[c.Labels[labelService]], c)
		}
	}
	return out
}

// ownProject reports whether the project name Compose picked belongs to this stack (threat
// model M-DOCKER-05): no container of that name lies in another folder, and it is the name of
// the stack, or one its containers have here, as for a stack taken over that someone started
// under another name (D-182), or a new name that is not the folder of another stack. Never the
// name of the agent itself: a name in a .env or in a Compose file must not let a deploy change
// the containers of another project.
func (d *deployer) ownProject(name string, all []container.Summary) bool {
	if name == "" || (name == "rosdock" && d.stack != "rosdock") {
		return false
	}
	found := false
	for _, c := range all {
		if c.Labels[labelProject] != name {
			continue
		}
		found = true
		if wd := c.Labels[labelWorkingDir]; wd == "" || path.Clean(wd) != d.dir {
			return false
		}
	}
	if name == d.stack || found {
		return true
	}
	_, err := d.root.DirOwner(name)
	return names.Stack(name) != nil || errors.Is(err, fs.ErrNotExist)
}

// stoppedServices returns the services of the model that have containers and all of them
// stopped by someone: by hand, by Sablier or by a backup (D-179). A container counts as
// stopped when it exited as a stop ends it: with 0, or with 143 or 137 for SIGTERM and SIGKILL.
// One that crashed with another code, or one that was only created, as by a deploy that
// failed, is no stop of anybody: the deploy starts it.
func (d *deployer) stoppedServices(ctx context.Context, by map[string][]container.Summary, m compose.Model) []string {
	var out []string
	for _, s := range sortedKeys(m.Services) {
		cs := by[s]
		if len(cs) == 0 {
			continue
		}
		if !slices.ContainsFunc(cs, func(c container.Summary) bool { return !d.stoppedByStop(ctx, c) }) {
			out = append(out, s)
		}
	}
	return out
}

func (d *deployer) stoppedByStop(ctx context.Context, c container.Summary) bool {
	if c.State != container.StateExited {
		return false
	}
	in, err := d.h.Docker.Container(ctx, c.ID)
	if err != nil || in.State == nil {
		return false // unknown: it is started like the others
	}
	switch in.State.ExitCode {
	case 0, 137, 143:
		return true
	}
	return false
}

// toRestart returns the services that ran before, that `up` did not create again and that
// mount a file or folder in which a file changed (D-178); changed are paths of the host. A
// service that did not run sees the new files when `up` starts it, as Docker mounts them then.
func toRestart(m compose.Model, before, after map[string][]container.Summary, started, changed []string) []string {
	ids := func(cs []container.Summary) []string {
		out := make([]string, 0, len(cs))
		for _, c := range cs {
			out = append(out, c.ID)
		}
		slices.Sort(out)
		return out
	}
	var out []string
	for _, s := range started {
		svc := m.Services[s]
		running := slices.ContainsFunc(before[s], func(c container.Summary) bool { return c.State == container.StateRunning })
		if len(svc.Mounts) == 0 || !running || !slices.Equal(ids(before[s]), ids(after[s])) {
			continue // new, started now or created again: it sees the new files already
		}
		if slices.ContainsFunc(svc.Mounts, func(mount string) bool {
			return slices.ContainsFunc(changed, func(c string) bool { return c == mount || strings.HasPrefix(c, mount+"/") })
		}) {
			out = append(out, s)
		}
	}
	return out
}
