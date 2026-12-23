// Package stackfiles reads the files of the stacks on a host for the takeover into the
// repository (prompt 6.4, architecture D-150, D-151): which folders of the stacks directory
// are stacks, which of their files rosdock can take over, and the contents of chosen files.
// The agent uses it for its host, the server for its own.
//
// It only reads, and only inside the stacks directory through package safefs: no "..", no
// symlinks (threat model M-FS-01, M-FS-05). Directories that a container mounts hold data and
// are never listed. Files that may hold secrets by their name are listed, but never read.
package stackfiles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
	"github.com/rosdock/rosdock/internal/yamlx"
)

// Bounds of the search in one stack.
const (
	maxDepth      = 4   // directories below the stack
	maxDirEntries = 500 // of one directory; what lies in larger ones is data
	maxDirs       = 100 // directories searched
	// Bytes read to tell text from binaries and for the checksums: of one stack, and of all
	// stacks together. Folders with many files are data, whatever their names say.
	maxIncludes  = 32   // Compose files read because others include or extend them
	maxEnvFiles  = 64   // entries of COMPOSE_FILE; more make the scan unclear
	maxAnyNames  = 4096 // names of secrets whose folder is a variable, of all stacks
	maxStackRead = 16 << 20
	maxScanRead  = 256 << 20
	// maxComposeRead bounds the Compose files that one scan reads in all folders before it
	// lists any; past it the host is unclear.
	maxComposeRead = 64 << 20
	minReadCost    = 4 << 10 // what each read costs at least, so that many small files end too
)

// Container is what Docker tells about a container that matters here.
type Container struct {
	Labels  map[string]string
	Binds   []string // the host paths it mounts
	Secrets []string // those of them that it sees below /run/secrets
}

// Labels of Compose.
const (
	labelDir   = "com.docker.compose.project.working_dir"
	labelFiles = "com.docker.compose.project.config_files"
	labelEnv   = "com.docker.compose.project.environment_file"
)

// composeNames are the names Compose looks for itself, with their overrides.
var composeNames = []string{
	"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml",
	"compose.override.yaml", "compose.override.yml", "docker-compose.override.yaml", "docker-compose.override.yml",
}

// Scan lists the stacks of the stacks directory dir with their files. When ctx ends, the list
// is cut.
func Scan(ctx context.Context, dir string, containers []Container) protocol.StackScan {
	out := protocol.StackScan{Dir: dir, ComposeMarks: true}
	root, err := safefs.Open(dir)
	if err != nil {
		out.Problem = protocol.ScanNoDir
		return out
	}
	defer root.Close()
	entries, more, err := root.ReadDir(".", protocol.MaxScanStacks*4)
	if err != nil {
		out.Problem = protocol.ScanNoDir
		return out
	}
	scans, complete := allScans(ctx, root, dir, entries, more, byStack(dir, containers))
	out.Truncated = !complete
	total, read := 0, 0
	for _, s := range scans {
		if ctx.Err() != nil || read >= maxScanRead {
			out.Truncated = true
			break
		}
		if len(s.compose) == 0 || s.stack == names.ReservedStack {
			continue // not a stack: no Compose file, or rosdock itself
		}
		if names.Stack(s.stack) != nil {
			if n := strings.ToValidUTF8(s.stack, "?"); len(n) <= protocol.MaxText && len(out.Skipped) < protocol.MaxScanSkipped && printable(n) {
				out.Skipped = append(out.Skipped, n)
			}
			continue
		}
		if len(out.Stacks) >= protocol.MaxScanStacks || total >= protocol.MaxScanFiles {
			out.Truncated = true
			break
		}
		f := protocol.StackFolder{Name: s.stack, Files: s.files(), Data: s.dataDirs(), Unclear: s.unclear}
		if s.unclear && names.Stack(s.cause) == nil {
			f.Cause = s.cause
		}
		f.Truncated = s.truncated
		read += s.read
		if rest := protocol.MaxScanFiles - total; len(f.Files) > rest {
			f.Files, f.Truncated = f.Files[:rest], true
		}
		f.Compose = s.started(f.Files)
		total += len(f.Files)
		out.Stacks = append(out.Stacks, f)
	}
	return out
}

// allScans reads the Compose files of every folder in entries. A Compose file may name a
// secret in the folder of another stack (env_file: ../db/db.conf); that counts there too. A
// scan that cannot tell where its Compose files point (wide) makes every scan unclear, as a
// file it could not read may name secrets anywhere; cause then names that stack. complete is
// false when entries were cut (more), ctx ended first or a running project lies in a folder
// that is no directory of entries (a link): then every scan is unclear as well.
func allScans(ctx context.Context, root *safefs.Dir, dir string, entries []safefs.Entry, more bool, known map[string]*running) (scans []*scan, complete bool) {
	complete = !more
	budget := maxComposeRead
	byName := map[string]*scan{}
	notDir := map[string]bool{}  // entries that are no directory, such as a link to one
	topFile := map[string]bool{} // regular files at the top: never listed, so never read
	for _, e := range entries {
		if !e.Dir {
			notDir[e.Name] = true
			topFile[e.Name] = e.Regular
		}
	}
	// A Compose file at the top of the stacks directory, or a project started there, may include
	// the files of stacks below it and name their secrets; it is read like a stack of its own
	// (topStack), and what it names counts in the folders it points to.
	var top *scan
	if known[topStack] != nil || notDir[".env"] || slices.ContainsFunc(composeNames, func(n string) bool { return notDir[n] }) {
		top = newScan(root, dir, topStack, known[topStack], &budget)
	}
	for _, e := range entries {
		if !e.Dir {
			continue
		}
		if ctx.Err() != nil {
			complete = false
			break
		}
		s := newScan(root, dir, e.Name, known[e.Name], &budget)
		scans = append(scans, s)
		byName[s.stack] = s
	}
	for stack, r := range known {
		if stack != topStack && byName[stack] == nil && (len(r.compose) > 0 || r.unclear) {
			complete = false
		}
	}
	names := map[string]bool{} // shared by all scans
	cause := ""
	// topWide: the files at the top point where the scan cannot follow; every scan is unclear,
	// with no stack as the cause.
	topWide := false
	if top != nil {
		topWide = top.wide
		into := func(f string, mark func(to *scan, rel string)) {
			stack, rel, _ := strings.Cut(f, "/")
			if to := byName[stack]; to != nil && rel != "" {
				mark(to, rel)
			} else if notDir[stack] && rel != "" {
				topWide = true // a folder by a link: the file may be listed elsewhere
			}
		}
		secret := func(to *scan, rel string) {
			if to.linked(rel) {
				topWide = true
			}
			to.secret[rel] = true
		}
		for f := range top.secret {
			into(f, secret)
		}
		// A path that leaves the stacks directory and comes back into it (../docker/shop/db.conf).
		for stack, files := range top.foreign {
			for _, f := range files {
				into(path.Join(stack, f), secret)
			}
		}
		for f := range top.data {
			into(f, func(to *scan, rel string) { to.data[rel] = true })
		}
		for f := range top.mounted {
			into(f, func(to *scan, rel string) { to.mounted[rel] = true })
		}
		for n := range top.anyName {
			names[n] = true
		}
	}
	for _, from := range scans {
		for stack, files := range from.foreign {
			to := byName[stack]
			if to == nil {
				if notDir[stack] && !topFile[stack] {
					from.wide = true // a folder by a link: the file may be listed elsewhere
				}
				continue // gone, or a file at the top: Compose cannot read it either, or it stays unread
			}
			for _, f := range files {
				if to.linked(f) {
					from.wide = true
				}
				to.secret[f] = true
			}
		}
		for n := range from.anyName {
			names[n] = true
		}
		if from.wide && (cause == "" || from.stack < cause) {
			cause = from.stack
		}
	}
	if len(names) > maxAnyNames {
		complete = false // so many names may hide one; better read nothing
	}
	for _, s := range scans {
		s.anyNames = names
		switch {
		case !complete || topWide:
			s.unclear, s.cause = true, ""
		case cause != "":
			s.unclearBy(cause)
		}
	}
	return scans, complete
}

// Read returns the contents of files of one stack. It scans the stack again and reads only
// what that scan offers, so that neither a path nor a label leads to anything else. With
// p.Env it also reads the environment files the scan names (D-161); never other secret files.
func Read(ctx context.Context, dir string, p protocol.AdoptReadParams, containers []Container) (protocol.StackContents, string) {
	var out protocol.StackContents
	if p.Check() != nil {
		return out, protocol.ResultParamsInvalid
	}
	root, err := safefs.Open(dir)
	if err != nil {
		return out, protocol.ScanNoDir
	}
	defer root.Close()
	entries, more, err := root.ReadDir(".", protocol.MaxScanStacks*4)
	if err != nil {
		return out, protocol.ScanNoDir
	}
	known := byStack(dir, containers)
	scans, complete := allScans(ctx, root, dir, entries, more, known)
	var s *scan
	for _, x := range scans {
		if x.stack == p.Stack {
			s = x
		}
	}
	if s == nil {
		budget := maxComposeRead
		s = newScan(root, dir, p.Stack, known[p.Stack], &budget)
		complete = false
	}
	if !complete {
		s.unclear = true // a stack that was not looked at may name files of this one as secrets
	}
	if ctx.Err() != nil {
		return out, protocol.ResultReadLimit
	}
	if len(s.compose) == 0 {
		return out, protocol.ResultNoStack
	}
	offered := map[string]protocol.StackFile{}
	for _, f := range s.files() {
		offered[f.Path] = f
	}
	total := 0
	for _, name := range p.Paths {
		f, ok := offered[name]
		env := p.Env && f.Kind == protocol.FileSecret && protocol.EnvFile(name) && (p.EnvVariants || !protocol.EnvVariant(name))
		if !ok || !f.Readable() && !env {
			return protocol.StackContents{}, protocol.ResultFileGone
		}
		b, err := root.ReadFile(p.Stack+"/"+name, protocol.MaxStackFile)
		if err != nil || !IsText(b) {
			return protocol.StackContents{}, protocol.ResultFileGone
		}
		if total += len(b); total > protocol.MaxReadBytes {
			return protocol.StackContents{}, protocol.ResultReadLimit
		}
		out.Files = append(out.Files, protocol.FileContent{Path: name, Content: string(b), Executable: f.Executable})
	}
	return out, ""
}

// running is what the containers of a stack tell about its folder.
type running struct {
	compose []composeRef
	binds   []string // mounted paths, relative to the folder; "." is the folder itself
	secrets []string // mounted as secrets, relative to the folder
	// unclear: the project of the folder started a Compose file that the scan cannot read,
	// outside the stacks directory or not named like YAML; it may name secrets anywhere.
	unclear bool
}

// composeRef is a Compose file and the folder its paths start from, both relative to the
// folder of the stack.
type composeRef struct{ file, base string }

// byStack sorts what containers tell by the folder of the stack it concerns. A path outside
// the stacks directory concerns none.
func byStack(dir string, containers []Container) map[string]*running {
	out := map[string]*running{}
	at := func(stack string) *running {
		if out[stack] == nil {
			out[stack] = &running{}
		}
		return out[stack]
	}
	for _, c := range containers {
		if wd := c.Labels[labelDir]; wd != "" {
			for _, f := range strings.Split(c.Labels[labelFiles], ",") {
				if f = strings.TrimSpace(f); f != "" && !path.IsAbs(f) {
					f = path.Join(wd, f)
				}
				// An image can carry these labels too, so they only count for the folder of the
				// project itself and for files of the kind Compose reads.
				// A file in the folder of another stack is read from there; its paths start in
				// the folder of the project all the same.
				project, base, own := inside(dir, wd)
				stack, rel, ok := inside(dir, f)
				if !own && path.Clean(wd) == path.Clean(dir) {
					// A project started at the top of the stacks directory: its paths start there.
					project, base, own = topStack, ".", true
					if ok {
						stack, rel = topStack, path.Join(stack, rel)
					}
				}
				switch {
				case f == "":
				case !own:
					// A project elsewhere that starts a Compose file of the stacks directory: its paths
					// start elsewhere, so nobody knows which files of the folder it names.
					if ok && rel == "." {
						at(topStack).unclear = true // a file at the top
					} else if ok {
						at(stack).unclear = true
					}
				case ok && (strings.HasSuffix(rel, ".yaml") || strings.HasSuffix(rel, ".yml")):
					if stack != project {
						rel = path.Join("..", stack, rel)
					}
					r := at(project)
					r.compose = append(r.compose, composeRef{rel, base})
				default:
					at(project).unclear = true
				}
			}
		}
		// docker compose --env-file names a file with the variables of the project, often
		// passwords; wherever it lies in the stacks directory, it is a secret there.
		if wd := c.Labels[labelDir]; wd != "" {
			for _, f := range strings.Split(c.Labels[labelEnv], ",") {
				if f = strings.TrimSpace(f); f != "" && !path.IsAbs(f) {
					f = path.Join(wd, f)
				}
				if stack, rel, ok := inside(dir, f); ok {
					r := at(stack)
					r.secrets = append(r.secrets, rel)
				}
			}
		}
		for _, b := range c.Binds {
			if stack, rel, ok := inside(dir, b); ok {
				r := at(stack)
				r.binds = append(r.binds, rel)
			}
		}
		for _, b := range c.Secrets {
			if stack, rel, ok := inside(dir, b); ok {
				r := at(stack)
				r.secrets = append(r.secrets, rel)
			}
		}
	}
	return out
}

// inside splits an absolute path below dir into the stack and the path inside it.
func inside(dir, p string) (stack, rel string, ok bool) {
	if !path.IsAbs(p) {
		return "", "", false
	}
	rest, ok := strings.CutPrefix(path.Clean(p), strings.TrimSuffix(path.Clean(dir), "/")+"/")
	if !ok || rest == "" {
		return "", "", false
	}
	stack, rel, _ = strings.Cut(rest, "/")
	if rel == "" {
		rel = "."
	}
	return stack, rel, true
}

// scan is the search in one stack.
type scan struct {
	root     *safefs.Dir
	stack    string
	compose  []string        // existing Compose files, the first ones Compose's own
	top      []string        // the Compose files Compose starts the stack with, in their order
	included []string        // Compose files that others include or extend
	docker   []string        // Dockerfiles that Compose files name
	mounted  map[string]bool // regular files that containers mount
	secret   map[string]bool // files that are an env_file or a secret
	// secretName holds the names of such files whose folder is a variable.
	secretName map[string]bool
	// foreign holds the secrets this stack names in the folders of other stacks, by stack;
	// anyName the names of secrets whose folder is a variable, which may be another stack.
	// anyNames holds those of all stacks, after allScans.
	foreign  map[string][]string
	anyName  map[string]bool
	anyNames map[string]bool
	// wide: the scan cannot tell where its Compose files point, so every scan is unclear;
	// cause is the stack that made this one unclear, if another or known.
	wide   bool
	cause  string
	dir    string // the stacks directory, clean
	budget *int   // bytes of Compose files left to read for the host
	// unclear: a Compose file cannot be read, or the path of a secret is a variable, so nobody
	// knows which files hold secrets.
	unclear   bool
	data      map[string]bool // mounted directories: never listed
	read      int             // bytes read
	truncated bool
}

// budget is what is left to read of Compose files, shared by the scans of one host.
func newScan(root *safefs.Dir, dir, stack string, r *running, budget *int) *scan {
	s := &scan{root: root, stack: stack, mounted: map[string]bool{}, secret: map[string]bool{}, secretName: map[string]bool{}, data: map[string]bool{},
		foreign: map[string][]string{}, anyName: map[string]bool{}, dir: path.Clean(dir), budget: budget}
	if r == nil {
		r = &running{}
	}
	for _, b := range r.binds {
		s.bind(b)
	}
	for _, f := range r.secrets {
		if s.linked(f) {
			s.unknown() // Docker reads the file a link leads to, which may be listed elsewhere
		}
		s.secret[f] = true
	}
	var queue []composeRef
	var own, env, labels []string
	for _, n := range composeNames {
		// Compose's own files belong to the project of the folder itself; a label may say that
		// the project starts elsewhere, then both count.
		if s.regular(n) {
			s.compose = append(s.compose, n)
			queue = append(queue, composeRef{n, "."})
			own = append(own, n)
		} else if s.linked(n) {
			s.unknown() // a link or a folder by that name: Compose may read what it points to
		}
	}
	// COMPOSE_FILE in the .env of the stack names the files Compose reads in place of its own
	// names; both count, since the .env can change. Their paths start in the folder of the first
	// entry, as Compose's do.
	envFiles := s.composeFileEnv(dir)
	for _, f := range envFiles {
		if !s.regular(f) {
			s.unknown() // Compose would read a file here that this scan does not see
			continue
		}
		queue = append(queue, composeRef{f, path.Dir(envFiles[0])})
		if foreign(f) {
			continue // read, not listed: another folder's file
		}
		env = append(env, f)
		if !slices.Contains(s.compose, f) {
			s.compose = append(s.compose, f)
		}
	}
	if r.unclear {
		s.unknown()
	}
	for _, c := range r.compose {
		if !s.regular(c.file) {
			s.unknown() // the stack runs from a file that is gone: it may have named secrets
			continue
		}
		if !foreign(c.file) && !slices.Contains(s.compose, c.file) {
			s.compose = append(s.compose, c.file)
		}
		if c.base == "." && !slices.Contains(labels, c.file) {
			labels = append(labels, c.file)
		}
		queue = append(queue, c)
	}
	// What Compose starts the stack with: what it was started with, else what it would start it
	// with now.
	switch {
	case len(labels) > 0:
		s.top = labels
	case len(env) > 0:
		s.top = env
	default:
		s.top = DefaultCompose(own)
	}
	seen := map[composeRef]bool{}
	for n := 0; n < len(queue); n++ {
		c := queue[n]
		if seen[c] {
			continue
		}
		if len(seen) >= maxIncludes+len(composeNames) {
			s.unknown() // the rest may name more secrets
			break
		}
		seen[c] = true
		for _, more := range s.readCompose(path.Join(path.Clean(dir), stack), c) {
			if !foreign(more.file) && !slices.Contains(s.compose, more.file) && !slices.Contains(s.included, more.file) {
				s.included = append(s.included, more.file)
			}
			queue = append(queue, more)
		}
	}
	// Known only now: a label may name a file where a container writes.
	s.compose = slices.DeleteFunc(s.compose, s.inData)
	s.included = slices.DeleteFunc(s.included, s.inData)
	return s
}

// isSecret is the one place that decides whether a file of the stack is named, but not read:
// by its name, because a Compose file or a container uses it as a secret, or because a Compose
// file that could tell cannot be read. What else the file is, for example mounted, changes
// nothing: Compose mounts every secret of a running container as a single file.
func (s *scan) isSecret(rel, kind string) bool {
	if kind == protocol.FileSecret || s.secret[rel] || s.secretName[path.Base(rel)] || s.anyNames[path.Base(rel)] || Secret(rel) {
		return true
	}
	return s.unclear && kind != protocol.FileCompose && kind != protocol.FileDockerfile
}

// DefaultCompose returns the files that Compose takes by itself of those of its names that
// exist: the first of its names, then the first of its overrides.
func DefaultCompose(exist []string) []string {
	var out []string
	for _, group := range [][]string{composeNames[:4], composeNames[4:]} {
		for _, n := range group {
			if slices.Contains(exist, n) {
				out = append(out, n)
				break
			}
		}
	}
	return out
}

// started returns the files Compose starts the stack with that the list of its files holds as
// Compose files, in their order (D-169).
func (s *scan) started(files []protocol.StackFile) []string {
	compose := map[string]bool{}
	for _, f := range files {
		compose[f.Path] = f.Kind == protocol.FileCompose || f.Compose
	}
	var out []string
	for _, f := range s.top {
		if compose[f] && !s.inData(f) && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// yamlFile reports whether rel is named like a YAML file.
func yamlFile(rel string) bool {
	b := strings.ToLower(rel)
	return strings.HasSuffix(b, ".yaml") || strings.HasSuffix(b, ".yml")
}

// name is the name of a file of the stack below the stacks directory.
// A path that starts with ../ is in the folder of another stack.
func (s *scan) name(rel string) string { return path.Clean(s.stack + "/" + rel) }

// topStack is the scan of the files at the top of the stacks directory: no stack of its own,
// but its Compose files may name the files of the stacks below.
const topStack = "."

// home reports whether a path starts at the home folder (~ or ~user), which Compose fills in and
// this scan does not know.
func home(p string) bool { return strings.HasPrefix(p, "~") }

// foreign reports whether a path relative to the folder is in the folder of another stack.
func foreign(rel string) bool { return rel == ".." || strings.HasPrefix(rel, "../") }

// local is an absolute path relative to the folder of the stack: inside it, or ../<stack>/…
// for the folder of another stack in the stacks directory; false outside the directory.
func (s *scan) local(abs string) (string, bool) {
	stack, rel, ok := inside(s.dir, abs)
	if !ok {
		return "", false
	}
	if s.stack == topStack {
		return path.Join(stack, rel), true // the top holds the folders of all stacks
	}
	if stack != s.stack {
		rel = path.Join("..", stack, rel)
	}
	return rel, true
}

// unknown marks the scan unclear, and every scan with it: a Compose file that it cannot read
// or find may name secrets in any folder.
func (s *scan) unknown() { s.unclear, s.wide = true, true }

// unclearBy marks the scan unclear because of what the stack by tells.
func (s *scan) unclearBy(by string) {
	s.unclear = true
	if s.cause == "" && by != s.stack {
		s.cause = by
	}
}

// linked reports whether rel exists, but is no regular file (a link or a folder).
func (s *scan) linked(rel string) bool {
	_, err := s.root.Stat(s.name(rel))
	return errors.Is(err, safefs.ErrNotRegular)
}

// composeFileEnv returns the files of the stack that COMPOSE_FILE in its .env names. Only these
// names come out of the .env, and only to find the files; nothing of it leaves the agent. What
// leaves open which files Compose reads makes the scan unclear: a .env that cannot be read (a
// link, too large), one not in the plain form that dotenv reads, a separator or an entry with a
// variable, an entry not named like YAML or below .git, or more than maxEnvFiles entries.
func (s *scan) composeFileEnv(dir string) []string {
	if *s.budget <= 0 {
		s.unknown() // the files of the host are too many to read them all
		return nil
	}
	b, err := s.root.ReadFile(s.name(".env"), protocol.MaxStackFile)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.unknown()
		}
		return nil
	}
	*s.budget -= max(len(b), minReadCost)
	v, odd := dotenv(b, "COMPOSE_FILE", "COMPOSE_PATH_SEPARATOR")
	if odd["COMPOSE_FILE"] || odd["COMPOSE_PATH_SEPARATOR"] {
		s.unknown()
		return nil
	}
	sep := v["COMPOSE_PATH_SEPARATOR"]
	if strings.Contains(sep, "$") {
		s.unknown() // Compose fills in the variable, this reader does not
		return nil
	}
	if sep == "" {
		sep = ":"
	}
	var out []string
	seen := map[string]bool{}
	n := 0
	for _, f := range strings.Split(v["COMPOSE_FILE"], sep) {
		if f == "" {
			continue
		}
		if strings.TrimSpace(f) != f {
			s.unknown() // Compose keeps the space in the name, this scan would not find it
			continue
		}
		if n++; n > maxEnvFiles {
			s.unknown()
			break
		}
		if strings.Contains(f, "$") || home(f) {
			s.unknown() // a variable or the home folder, which Compose fills in
			continue
		}
		// A file in the folder of another stack is read from there (../shared/extra.yaml); its
		// paths start in the folder of this stack all the same.
		if !path.IsAbs(f) {
			f = path.Join(dir, s.stack, f)
		}
		f, ok := s.local(f)
		if !ok || gitPath(f) || !yamlFile(f) || !foreign(f) && !protocol.ValidStackPath(f) {
			s.unknown() // outside the stacks directory, below .git or not like YAML
			continue
		}
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// gitPath reports whether a path has .git as one of its parts.
func gitPath(rel string) bool {
	return slices.Contains(strings.Split(rel, "/"), ".git")
}

// dotenv returns the values of keys in a .env, the last one of each, without quotes around it
// and without a comment after it. It reads only the plain form, in which this reader and Compose
// cannot differ: blank lines, comments and NAME=value, with export before it, a value in quotes
// that closes on its line, holds no backslash and has at most a comment after it, or a value
// without quotes, backslash and leading #. Once a line has another form, odd names each of keys
// that the .env holds anywhere: Compose may read it otherwise, also from a line that seems to
// set another name (D-150). A space other than blank and tab counts as another form too: Compose
// trims more kinds of space, and at other places.
func dotenv(b []byte, keys ...string) (out map[string]string, odd map[string]bool) {
	out, odd = map[string]string{}, map[string]bool{}
	text := strings.TrimPrefix(string(b), "\ufeff")
	plain := true
	for line := range strings.Lines(text) {
		k, v, ok := envLine(line)
		if !ok {
			plain = false
			continue
		}
		if k != "" && slices.Contains(keys, k) {
			out[k] = v
		}
	}
	if !plain {
		for _, k := range keys {
			if strings.Contains(text, k) {
				odd[k] = true
			}
		}
	}
	return out, odd
}

// envName is the form of a name in the plain form of a .env.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// envLine reads one line of a .env in its plain form (dotenv): k is "" for a blank line or a
// comment; ok is false for a line of another form.
func envLine(line string) (k, v string, ok bool) {
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if strings.ContainsFunc(line, func(r rune) bool { return r != ' ' && r != '\t' && unicode.IsSpace(r) }) {
		return "", "", false // Compose trims more kinds of space than this reader, at other places
	}
	t := strings.Trim(line, " \t")
	if t == "" || t[0] == '#' {
		return "", "", true
	}
	if r, found := strings.CutPrefix(t, "export"); found && r != "" && (r[0] == ' ' || r[0] == '\t') {
		t = strings.TrimLeft(r, " \t")
	}
	k, v, found := strings.Cut(t, "=")
	k, v = strings.TrimRight(k, " \t"), strings.TrimLeft(v, " \t")
	if !found || !envName.MatchString(k) {
		return "", "", false
	}
	if v == "" {
		return k, "", true
	}
	if q := v[0]; q == '"' || q == '\'' {
		end := strings.IndexByte(v[1:], q)
		if end < 0 {
			return "", "", false // a value over several lines
		}
		val, rest := v[1:end+1], strings.TrimLeft(v[end+2:], " \t")
		if strings.Contains(val, "\\") || rest != "" && rest[0] != '#' {
			return "", "", false // an escape, or something after the quote
		}
		return k, val, true
	}
	if v[0] == '#' || strings.ContainsAny(v, "\"'\\") {
		return "", "", false
	}
	if strings.Contains(v, "\t#") {
		return "", "", false // Compose starts a comment only after a space
	}
	if i := strings.Index(v, " #"); i >= 0 {
		v = v[:i]
	}
	return k, strings.TrimRight(v, " \t"), true
}

func (s *scan) regular(rel string) bool {
	_, err := s.root.Stat(s.name(rel))
	return err == nil
}

// bind notes a mounted path: a regular file is configuration, anything else data. What does
// not exist is taken for a directory, which Docker would create.
func (s *scan) bind(rel string) {
	if s.regular(rel) {
		s.mounted[rel] = true
	} else {
		s.data[rel] = true
	}
}

// inData reports whether a file lies in a mounted directory below the folder of the stack.
func (s *scan) inData(rel string) bool {
	for d := path.Dir(rel); d != "."; d = path.Dir(d) {
		if s.data[d] {
			return true
		}
	}
	return false
}

// composeFile is the part of a Compose file that names other files. Its values have several
// forms, so they stay nodes.
type composeFile struct {
	Include  yaml.Node `yaml:"include"`
	Services map[string]struct {
		Extends yaml.Node `yaml:"extends"`
		Build   yaml.Node `yaml:"build"`
		EnvFile yaml.Node `yaml:"env_file"`
		Volumes yaml.Node `yaml:"volumes"`
	} `yaml:"services"`
	Secrets map[string]struct {
		File string `yaml:"file"`
	} `yaml:"secrets"`
	Configs map[string]struct {
		File string `yaml:"file"`
	} `yaml:"configs"`
}

// readCompose finds the files a Compose file names, and returns the Compose files of the stack
// that it includes or extends. stackDir is the absolute path of the stack.
func (s *scan) readCompose(stackDir string, ref composeRef) (more []composeRef) {
	if *s.budget <= 0 {
		s.unknown() // the files of the host are too many to read them all
		return nil
	}
	b, err := s.root.ReadFile(s.name(ref.file), protocol.MaxStackFile)
	if err != nil {
		s.unknown()
		return nil
	}
	*s.budget -= max(len(b), minReadCost)
	doc, err := yamlx.Parse(b, yamlx.Default)
	if err != nil {
		s.unknown()
		return nil
	}
	var c composeFile
	if doc.Decode(&c) != nil {
		s.unknown()
		return nil
	}
	// Compose resolves every path against the folder of the project.
	rel := func(p string) (string, bool) {
		if p == "" || strings.Contains(p, "$") || home(p) { // a variable or the home folder: unknown
			return "", false
		}
		if path.IsAbs(p) {
			p, ok := strings.CutPrefix(path.Clean(p)+"/", stackDir+"/")
			if !ok {
				return "", false
			}
			p = strings.TrimSuffix(p, "/")
			if p == "" {
				p = "."
			}
			return p, true
		}
		p = path.Join(ref.base, p)
		return p, p != ".." && !strings.HasPrefix(p, "../")
	}
	// abs is a path of the Compose file as an absolute path.
	abs := func(p string) string {
		if path.IsAbs(p) {
			return path.Clean(p)
		}
		return path.Join(stackDir, ref.base, p)
	}
	secret := func(p string) {
		switch f, ok := rel(p); {
		case ok && s.linked(f):
			s.unknown() // through a link: the file it leads to may be listed under another name
		case ok:
			s.secret[f] = true
		case strings.Contains(p, "$") || home(p):
			// A variable may hold a slash, and ~ is the home folder of whoever starts Compose, so
			// only a name without one is known.
			if base := path.Base(p); !strings.ContainsAny(base, "${}~") {
				s.secretName[base] = true
				s.anyName[base] = true // the folder may be another stack's
			} else {
				s.unknown() // the file may be anywhere
			}
		case p != "":
			if stack, f, ok := inside(s.dir, abs(p)); ok && stack == s.stack {
				if s.linked(f) {
					s.unknown()
				}
				s.secret[f] = true // ../<this stack>/…
			} else if ok {
				s.foreign[stack] = append(s.foreign[stack], f)
			}
		}
	}
	// Paths of an included or extended file start from its own folder, or from the folder
	// include names. A file in the folder of another stack is read from there.
	follow := func(file, projectDir string) {
		if strings.Contains(file, "$") || strings.Contains(projectDir, "$") || home(file) || home(projectDir) {
			s.unknown() // a file that is not read may name secrets anywhere
			return
		}
		f, ok := rel(file)
		if !ok {
			f, ok = s.local(abs(file))
		}
		if !ok || !s.regular(f) {
			s.unknown() // outside the stacks directory, a link or gone
			return
		}
		base := path.Dir(f)
		if projectDir != "" {
			if base, ok = rel(projectDir); !ok {
				base, ok = s.local(abs(projectDir))
			}
			if !ok {
				s.unknown()
				return
			}
		}
		more = append(more, composeRef{f, base})
	}
	for _, n := range items(&c.Include) {
		if n.Kind == yaml.ScalarNode {
			follow(n.Value, "")
			continue
		}
		for _, f := range scalars(value(n, "path"), "") {
			follow(f, scalar(n, "project_directory"))
		}
		for _, f := range scalars(value(n, "env_file"), "") {
			secret(f)
		}
	}
	for _, sv := range c.Services {
		if f := scalar(&sv.Extends, "file"); f != "" {
			follow(f, "")
		}
		context, dockerfile := ".", "Dockerfile"
		switch build := deref(&sv.Build); build.Kind {
		case yaml.ScalarNode:
			context = build.Value
		case yaml.MappingNode:
			if v := scalar(build, "context"); v != "" {
				context = v
			}
			if v := scalar(build, "dockerfile"); v != "" {
				dockerfile = v
			}
		default:
			context = ""
		}
		if context != "" && !path.IsAbs(dockerfile) {
			dockerfile = path.Join(context, dockerfile)
		}
		if f, ok := rel(dockerfile); ok && context != "" && s.regular(f) {
			s.docker = append(s.docker, f)
		}
		// build.ssh names keys for the build: "default=./id_ed25519" or {default: ./key}; an id
		// alone is the SSH agent.
		if build := deref(&sv.Build); build.Kind == yaml.MappingNode {
			ssh := value(build, "ssh")
			if ssh.Kind == yaml.MappingNode {
				for i := 1; i < len(ssh.Content); i += 2 {
					if v := deref(ssh.Content[i]); v.Kind == yaml.ScalarNode {
						secret(v.Value)
					}
				}
			}
			for _, e := range items(ssh) {
				if e.Kind != yaml.ScalarNode {
					continue
				}
				if _, key, found := strings.Cut(e.Value, "="); found {
					secret(key)
				}
			}
		}
		for _, f := range scalars(&sv.EnvFile, "path") {
			secret(f)
		}
		for _, v := range items(&sv.Volumes) {
			src := ""
			if v.Kind == yaml.ScalarNode {
				src, _, _ = strings.Cut(v.Value, ":")
				if !strings.HasPrefix(src, ".") && !path.IsAbs(src) {
					src = "" // a named or anonymous volume
				}
			} else if t := scalar(v, "type"); t == "bind" {
				src = scalar(v, "source")
			}
			if f, ok := rel(src); ok {
				s.bind(f)
			}
		}
	}
	for _, x := range c.Secrets {
		secret(x.File)
	}
	for _, x := range c.Configs {
		if f, ok := rel(x.File); ok {
			s.bind(f)
		}
	}
	return more
}

// deref is the node an alias (*name) stands for.
func deref(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

// value is the value of a key of a mapping, also of one merged into it with "<<"; an empty
// node if it is none.
func value(n *yaml.Node, key string) *yaml.Node {
	return valueIn(n, key, 0)
}

func valueIn(n *yaml.Node, key string, depth int) *yaml.Node {
	if n = deref(n); n.Kind != yaml.MappingNode || depth > maxDepth {
		return &yaml.Node{}
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return deref(n.Content[i+1])
		}
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == "<<" {
			for _, m := range items(n.Content[i+1]) {
				if v := valueIn(m, key, depth+1); v.Kind != 0 {
					return v
				}
			}
		}
	}
	return &yaml.Node{}
}

// scalar is the text under a key of a mapping, "" if it is none.
func scalar(n *yaml.Node, key string) string {
	if v := value(n, key); v.Kind == yaml.ScalarNode {
		return v.Value
	}
	return ""
}

// items are the elements of a list, or the one value that stands in place of a list.
func items(n *yaml.Node) []*yaml.Node {
	switch n = deref(n); n.Kind {
	case 0:
		return nil
	case yaml.SequenceNode:
		out := make([]*yaml.Node, 0, len(n.Content))
		for _, e := range n.Content {
			out = append(out, deref(e))
		}
		return out
	}
	return []*yaml.Node{n}
}

// scalars are the values of a scalar or a list, whose mappings hold the value under key.
func scalars(n *yaml.Node, key string) []string {
	var out []string
	for _, e := range items(n) {
		if e.Kind == yaml.ScalarNode {
			out = append(out, e.Value)
		} else if v := scalar(e, key); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// files lists the files of the stack: Compose files, Dockerfiles and mounted files first, then
// the other small text files outside mounted directories.
func (s *scan) files() []protocol.StackFile {
	var out []protocol.StackFile
	seen := map[string]bool{}
	add := func(rel, kind string) {
		if seen[rel] || !protocol.ValidStackPath(rel) {
			return
		}
		seen[rel] = true
		f, ok := s.file(rel, kind)
		if !ok {
			return
		}
		if len(out) >= protocol.MaxStackFiles {
			s.truncated = true
			return
		}
		out = append(out, f)
	}
	for _, f := range slices.Concat(s.compose, s.included) {
		add(f, protocol.FileCompose)
	}
	for _, f := range s.docker {
		add(f, protocol.FileDockerfile)
	}
	for _, f := range sorted(s.mounted) {
		add(f, protocol.FileConfig)
	}
	for _, f := range sorted(s.secret) {
		if !s.inData(f) && !gitPath(f) { // also when another stack names it: data stays unlisted
			add(f, protocol.FileSecret)
		}
	}
	for _, f := range s.walk() {
		kind := protocol.FileOther
		if base := strings.ToLower(path.Base(f)); base == "dockerfile" || strings.HasPrefix(base, "dockerfile.") || strings.HasSuffix(base, ".dockerfile") {
			kind = protocol.FileDockerfile
		}
		add(f, kind)
	}
	return out
}

func sorted(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// dataDirs lists the mounted directories.
func (s *scan) dataDirs() []string {
	var out []string
	for _, d := range sorted(s.data) {
		if !protocol.ValidStackPath(d) || len(out) >= protocol.MaxStackData {
			s.truncated = true
			continue
		}
		out = append(out, d)
	}
	return out
}

// Offered reports whether a scan would list the text file p of a stack with the mounted
// directories data. Without it nothing is known about the file on the host.
func Offered(p string, data []string) bool {
	if Secret(p) || dataName(p) || strings.Count(p, "/") > maxDepth {
		return false
	}
	for d := path.Dir(p); ; d = path.Dir(d) {
		if slices.Contains(data, d) {
			return false
		}
		if d == "." || d == "/" {
			return true
		}
	}
}

// walk returns the regular files of the stack outside mounted directories, nearest first.
func (s *scan) walk() []string {
	var out []string
	dirs := []string{"."}
	for n := 0; len(dirs) > 0; n++ {
		d := dirs[0]
		dirs = dirs[1:]
		if s.data[d] || n >= maxDirs {
			s.truncated = s.truncated || !s.data[d]
			continue
		}
		at := s.stack
		if d != "." {
			at = s.name(d)
		}
		entries, more, err := s.root.ReadDir(at, maxDirEntries)
		if err != nil {
			continue
		}
		if more {
			s.truncated = true
			if d != "." {
				continue // so many files are data
			}
		}
		for _, e := range entries {
			rel := path.Join(d, e.Name)
			switch {
			case e.Regular:
				out = append(out, rel)
			case e.Dir && e.Name != ".git" && strings.Count(rel, "/") < maxDepth:
				dirs = append(dirs, rel)
			}
		}
	}
	return out
}

// file describes one file; false for one that is not offered.
func (s *scan) file(rel, kind string) (protocol.StackFile, bool) {
	st, err := s.root.Stat(s.name(rel))
	if err != nil {
		return protocol.StackFile{}, false
	}
	f := protocol.StackFile{Path: rel, Kind: kind, Size: st.Size(), Executable: st.Mode()&0o111 != 0}
	if s.isSecret(rel, kind) {
		// Marked as Compose: one that is known as such, and in an unclear scan any named like
		// YAML, as it may be one that nobody knows (COMPOSE_FILE with a variable, for example).
		f.Kind, f.Executable = protocol.FileSecret, false
		f.Compose = kind == protocol.FileCompose || s.unclear && kind != protocol.FileDockerfile && yamlFile(rel)
		return f, true
	}
	if kind == protocol.FileOther && (f.Size > protocol.MaxStackFile || dataName(rel)) {
		return f, false
	}
	if f.Size > protocol.MaxStackFile {
		return f, true // shown, with the reason that it is too large
	}
	if s.read >= maxStackRead {
		s.truncated = true
		return f, false
	}
	b, err := s.root.ReadFile(s.name(rel), protocol.MaxStackFile)
	s.read += len(b)
	if err != nil || !IsText(b) {
		return f, false
	}
	sum := sha256.Sum256(b)
	f.Size, f.SHA256 = int64(len(b)), hex.EncodeToString(sum[:])
	return f, true
}

// secretWord finds names such as db_password.txt, api-key or token.
var secretWord = regexp.MustCompile(`(^|[._-])(pass|passwd|passwords?|passphrase|secrets?|credentials?|tokens?|api[_-]?keys?|private[_-]?key)([._-]|$)`)

// wireguard finds the usual names of WireGuard settings, which hold the private key.
var wireguard = regexp.MustCompile(`^wg[0-9]+\.conf$`)

// Secret reports whether a file holds secrets by its name: environment files, private keys,
// password files, also their old copies. Templates such as .env.example hold none, nor does a
// file of another format such as compose.env.yaml.
func Secret(p string) bool {
	base := strings.ToLower(path.Base(p))
	for again := true; again; {
		again = false
		for _, suffix := range []string{".old", ".bak", ".backup", ".orig", ".save", "~"} {
			if t, ok := strings.CutSuffix(base, suffix); ok && t != "" {
				base, again = t, true
			}
		}
	}
	for _, suffix := range []string{".example", ".sample", ".template", ".dist", ".pub", ".crt", ".cer"} {
		if strings.HasSuffix(base, suffix) {
			return false
		}
	}
	if strings.HasPrefix(base, ".env") || protocol.EnvFile(base) || wireguard.MatchString(base) {
		return true
	}
	// compose.secrets.yaml is a Compose file that names secrets.
	if !strings.HasPrefix(base, "compose.") && !strings.HasPrefix(base, "docker-compose.") && secretWord.MatchString(base) {
		return true
	}
	for _, suffix := range []string{".key", ".pem", ".p12", ".pfx", ".jks", ".kdbx", ".keytab", ".htpasswd", ".secret"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	switch base {
	case "acme.json", "htpasswd", ".netrc", ".npmrc", ".pgpass", ".git-credentials", ".dockerconfigjson":
		return true
	}
	if strings.HasPrefix(base, "id_") && !strings.Contains(base, ".") { // id_rsa, id_ed25519
		return true
	}
	for dir := path.Dir(p); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if d := strings.ToLower(path.Base(dir)); d == "secrets" || d == ".secrets" || d == ".ssh" {
			return true
		}
	}
	return false
}

// dataName reports names that are data, not configuration.
func dataName(p string) bool {
	base := strings.ToLower(path.Base(p))
	for _, s := range []string{".db", ".sqlite", ".sqlite3", ".db-wal", ".db-shm", ".log", ".pid", ".lock", ".bak", ".swp", ".sql", ".csv"} {
		if strings.HasSuffix(base, s) {
			return true
		}
	}
	return strings.Contains(base, ".log.")
}

// IsText reports whether b is text: valid UTF-8 without NUL.
func IsText(b []byte) bool { return bytes.IndexByte(b, 0) < 0 && utf8.Valid(b) }

func printable(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}
