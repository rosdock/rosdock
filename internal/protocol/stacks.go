package protocol

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/names"
)

// Taking over stacks (prompt 6.4, architecture D-150): adopt.scan lists the files of the
// stacks in the stacks directory of a host with their checksums, adopt.read returns the
// contents of chosen ones. Both only read. They are jobs and not part of the state, so that
// an agent and a server of different versions understand each other: an older agent answers
// job.kind_unknown.
const (
	KindAdoptScan = "adopt.scan"
	KindAdoptRead = "adopt.read"
)

// Limits of a scan. A stack with more files, or a host with more stacks, is marked as cut.
const (
	MaxScanStacks  = 1_000
	MaxStackFiles  = 200
	MaxScanFiles   = 3_000     // of all stacks, so that the result fits into MaxJobResult
	MaxStackFile   = 256 << 10 // the largest file that can be taken over
	MaxReadBytes   = 640 << 10 // of one adopt.read; base64 and the envelope come on top
	MaxReadFiles   = 40        // of one adopt.read; their paths fit into MaxJobParams
	MaxStackPath   = 255       // bytes of a path inside a stack
	MaxStackData   = 50        // folders of one stack that containers mount
	MaxScanSkipped = MaxScanStacks
)

// Kinds of files of a stack, which decide what the takeover proposes.
const (
	FileCompose    = "compose"    // a Compose file
	FileDockerfile = "dockerfile" // a Dockerfile
	FileConfig     = "config"     // a single file that a container mounts
	FileOther      = "other"      // another small text file
	// FileSecret may hold secrets by its name (.env, private keys). It is listed without a
	// checksum and never read: it waits for the secrets (D-151).
	FileSecret = "secret"
)

// Problems of a scan as a whole.
const (
	ScanNoDir = "stacks.dir_missing" // the stacks directory is not mounted or not readable
)

// AdoptScanParams are the params of adopt.scan: nothing to choose.
type AdoptScanParams struct{}

// StackScan is the data of adopt.scan.
type StackScan struct {
	Dir     string        `json:"dir"` // ROSDOCK_DOCKER_STACKS_DIR
	Problem string        `json:"problem,omitempty"`
	Stacks  []StackFolder `json:"stacks,omitzero"`
	// Skipped are folders with a Compose file whose names rosdock cannot use for a stack.
	Skipped   []string `json:"skipped,omitzero"`
	Truncated bool     `json:"truncated,omitzero"` // there are more stacks
	// ComposeMarks: the agent marks secret files that are Compose files too (StackFile.Compose).
	// Without it, an older agent, the server goes by the name of the file.
	ComposeMarks bool `json:"compose_marks,omitzero"`
}

// StackFolder is one folder of the stacks directory that holds a Compose file.
type StackFolder struct {
	Name      string      `json:"name"`
	Files     []StackFile `json:"files"`
	Data      []string    `json:"data,omitzero"`      // folders that containers mount, not searched; "." is the stack itself
	Truncated bool        `json:"truncated,omitzero"` // there are more files
	// Unclear: the agent cannot tell which files Compose reads as secrets, so it names every
	// file but Compose files and Dockerfiles without reading it. Cause is the other stack whose
	// Compose files point where the agent cannot follow, if that is why.
	Unclear bool   `json:"unclear,omitzero"`
	Cause   string `json:"cause,omitzero"`
	// Compose are the Compose files that Compose itself starts the stack with, in their order:
	// those that the labels of its containers name, else those of COMPOSE_FILE in its .env, else
	// its own names (D-169). Not the files that these include or extend. Each is in Files. An
	// older agent sends none.
	Compose []string `json:"compose,omitzero"`
}

// StackFile is one file of a stack.
type StackFile struct {
	Path       string `json:"path"` // relative to the folder of the stack
	Kind       string `json:"kind"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256,omitempty"` // empty for secret files and those too large
	Executable bool   `json:"executable,omitzero"`
	// Compose: a secret file that is a Compose file too, for example one named like a password
	// that COMPOSE_FILE names. Only with the kind secret; the other kinds say it themselves.
	Compose bool `json:"compose,omitzero"`
}

// Readable reports whether the file can be taken over.
func (f *StackFile) Readable() bool { return f.SHA256 != "" }

// EnvFile reports whether p is an environment file, which rosdock takes over only encrypted
// (D-155, D-161, D-165): its name ends with .env, such as db.env, or goes on after .env with a
// variant, such as .env.production and db.env.local. Templates such as .env.example hold no
// passwords; copies such as .env.bak stay where they are; and a file of another format, such as
// .env.json, cannot be encrypted line by line: none of them is one.
func EnvFile(p string) bool {
	base := strings.ToLower(path.Base(p))
	if strings.HasSuffix(base, ".env") {
		return true
	}
	_, variant, ok := strings.Cut(base, ".env.")
	if !ok || !envVariant.MatchString(variant) {
		return false
	}
	for part := range strings.SplitSeq(variant, ".") {
		if slices.Contains(notEnvVariant, part) {
			return false
		}
	}
	return true
}

// EnvVariant reports whether p is an environment file whose name does not end with .env, such
// as .env.production: one that agents before D-165 did not read.
func EnvVariant(p string) bool {
	return EnvFile(p) && !strings.HasSuffix(strings.ToLower(path.Base(p)), ".env")
}

var envVariant = regexp.MustCompile(`^[a-z0-9_-]+(\.[a-z0-9_-]+)*$`)

// notEnvVariant are the parts of a name after .env. that make it no environment file: templates,
// copies and other formats. isEnv in web/src/stacks.ts keeps the same list.
var notEnvVariant = []string{
	"example", "sample", "template", "dist", "pub", "crt", "cer",
	"old", "bak", "backup", "orig", "save", "swp", "tmp",
	"yaml", "yml", "json", "toml", "ini", "conf", "cfg", "xml", "sh", "bash", "ps1", "bat", "cmd",
	"js", "mjs", "cjs", "ts", "py", "php", "rb", "go", "lua", "md", "gpg", "asc", "age", "enc", "sops",
	"properties", "txt", "log", "lock", "pid",
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidSHA256 reports whether s is a SHA-256 checksum in lower-case hex.
func ValidSHA256(s string) bool { return sha256Hex.MatchString(s) }

// ValidStackPath reports whether p can be the path of a file or folder inside a stack: relative,
// clean and without "..". Whoever opens it uses safefs, which also refuses symlinks.
func ValidStackPath(p string) bool {
	return p != "" && len(p) <= MaxStackPath && utf8.ValidString(p) && printable(p) && fs.ValidPath(p)
}

func validFileKind(k string) bool {
	switch k {
	case FileCompose, FileDockerfile, FileConfig, FileOther, FileSecret:
		return true
	}
	return false
}

// Check checks the form and the limits of a scan.
func (s *StackScan) Check() error {
	if len(s.Dir) > MaxLongText || !printable(s.Dir) || !path.IsAbs(s.Dir) || path.Clean(s.Dir) != s.Dir || (s.Problem != "" && s.Problem != ScanNoDir) ||
		len(s.Stacks) > MaxScanStacks || len(s.Skipped) > MaxScanSkipped {
		return fmt.Errorf("%w: scan", ErrPayload)
	}
	for _, n := range s.Skipped {
		if n == "" || len(n) > MaxText || !printable(n) {
			return fmt.Errorf("%w: scan.skipped", ErrPayload)
		}
	}
	seen, total := map[string]bool{}, 0
	for _, st := range s.Stacks {
		if names.Stack(st.Name) != nil || seen[st.Name] || len(st.Files) > MaxStackFiles || len(st.Data) > MaxStackData {
			return fmt.Errorf("%w: scan.stack", ErrPayload)
		}
		seen[st.Name] = true
		if st.Cause != "" && (!st.Unclear || st.Cause == st.Name || names.Stack(st.Cause) != nil) {
			return fmt.Errorf("%w: scan.cause", ErrPayload)
		}
		for _, f := range st.Files {
			if st.Unclear && f.Kind != FileCompose && f.Kind != FileDockerfile && f.Kind != FileSecret {
				return fmt.Errorf("%w: scan.unclear", ErrPayload) // an unclear scan reads none of them
			}
		}
		if total += len(st.Files); total > MaxScanFiles {
			return fmt.Errorf("%w: scan.files", ErrPayload)
		}
		for _, d := range st.Data {
			if !ValidStackPath(d) {
				return fmt.Errorf("%w: scan.data", ErrPayload)
			}
		}
		paths := map[string]bool{}
		compose := map[string]bool{}
		for _, f := range st.Files {
			if !ValidStackPath(f.Path) || paths[f.Path] || !validFileKind(f.Kind) || f.Size < 0 ||
				(f.SHA256 != "" && !sha256Hex.MatchString(f.SHA256)) || (f.Kind == FileSecret && f.SHA256 != "") || (f.Compose && f.Kind != FileSecret) {
				return fmt.Errorf("%w: scan.file", ErrPayload)
			}
			paths[f.Path] = true
			compose[f.Path] = f.Kind == FileCompose || f.Compose
		}
		if len(st.Compose) > MaxStackFiles {
			return fmt.Errorf("%w: scan.compose", ErrPayload)
		}
		listed := map[string]bool{}
		for _, p := range st.Compose {
			if !compose[p] || listed[p] {
				return fmt.Errorf("%w: scan.compose", ErrPayload)
			}
			listed[p] = true
		}
	}
	return nil
}

// AdoptReadParams are the params of adopt.read: files of one stack, as the scan named them.
type AdoptReadParams struct {
	Stack string   `json:"stack"`
	Paths []string `json:"paths"`
	// Env lets Paths name environment files (.env, *.env), which a scan lists without a
	// checksum (D-151): only for a takeover that encrypts them (D-161). An agent older than
	// the field refuses the params, so that it never reads them unasked.
	Env bool `json:"env,omitzero"`
	// EnvVariants lets Paths name variants such as .env.production too (D-165). An agent older
	// than the field refuses the params, so that the server can say it is too old instead of
	// hearing that the file is gone.
	EnvVariants bool `json:"env_variants,omitzero"`
}

// Check checks the form of the params.
func (p *AdoptReadParams) Check() error {
	if names.Stack(p.Stack) != nil || len(p.Paths) == 0 || len(p.Paths) > MaxReadFiles || p.EnvVariants && !p.Env {
		return fmt.Errorf("%w: adopt.read", ErrPayload)
	}
	seen := map[string]bool{}
	for _, f := range p.Paths {
		if !ValidStackPath(f) || seen[f] {
			return fmt.Errorf("%w: adopt.read path", ErrPayload)
		}
		seen[f] = true
	}
	return nil
}

// StackContents is the data of adopt.read, in the order of the params.
type StackContents struct {
	Files []FileContent `json:"files"`
}

// FileContent is one file with its content. Contents are text: a scan offers no other files.
type FileContent struct {
	Path       string `json:"path"`
	Content    string `json:"content"`
	Executable bool   `json:"executable,omitzero"`
}

// Check checks the form and the limits of the contents.
func (c *StackContents) Check() error {
	if len(c.Files) > MaxReadFiles {
		return fmt.Errorf("%w: files", ErrPayload)
	}
	total := 0
	for _, f := range c.Files {
		if total += len(f.Content); !ValidStackPath(f.Path) || len(f.Content) > MaxStackFile || total > MaxReadBytes ||
			!utf8.ValidString(f.Content) {
			return fmt.Errorf("%w: file", ErrPayload)
		}
	}
	return nil
}

// Codes of a failed adopt.read.
const (
	ResultNoStack   = "stacks.not_found" // the folder is gone, or no file of it may be read
	ResultFileGone  = "stacks.file_gone" // a file is gone, changed its kind or may not be read
	ResultReadLimit = "stacks.too_large"
)
