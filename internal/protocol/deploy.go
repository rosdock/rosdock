package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/ids"
)

// Deploying (prompt 6.9, architecture 5.8, 5.9, 5.12, D-175 to D-184). stack.deploy is
// queued: the descriptor names the stack and the commit, the agent fetches the files with
// job.payload.request and sends its output with job.log while it runs. stack.check is direct:
// it runs `docker compose config` on the files of a state that is not saved yet, in a folder
// of the agent's own, and answers with the error and the access the services would get
// (D-183). Both are jobs and not part of the state, so that an older agent answers
// job.kind_unknown.
const (
	KindStackDeploy = "stack.deploy"
	KindStackCheck  = "stack.check"
)

// Message types of deploying (architecture 5.5).
const (
	TypeJobPayloadRequest = "job.payload.request"
	TypeJobPayload        = "job.payload"
	TypeJobLog            = "job.log"
	TypeJobLogOK          = "job.log.ok"
)

// Whether an agent can deploy, in Poll.Deploy (D-184). An agent before B2 sends nothing.
const (
	DeployReady    = "ready"     // the stacks directory is there and writable
	DeployReadOnly = "read_only" // mounted read-only: viewing and taking over work, deploying does not
	DeployNoDir    = "no_dir"    // not mounted
)

// ValidDeploy reports whether s is a value of Poll.Deploy.
func ValidDeploy(s string) bool {
	switch s {
	case "", DeployReady, DeployReadOnly, DeployNoDir:
		return true
	}
	return false
}

// Limits of deploying (architecture 5.16).
const (
	MaxPayloadResponse = 32 << 20 // job.payload on the wire
	MaxPayloadFile     = 1 << 20  // one file of a stack
	MaxPayloadBytes    = 16 << 20 // all files of a stack
	MaxPayloadFiles    = MaxStackFiles
	MaxJobLogRequest   = 128 << 10       // one job.log on the wire
	MaxJobLogText      = 64 << 10        // raw output in one job.log
	MaxJobLogTotal     = 16 << 20        // output of one job; then cut with a note
	MaxAccess          = 512             // entries of an access summary (D-176)
	MaxCheckError      = 4 << 10         // the error of a stack.check, redacted
	MaxOverwrite       = MaxPayloadFiles // files changed on the host that a person chose to overwrite (O-17): all a deploy may stop at
)

// Streams of a job log.
const (
	StreamStdout  = "stdout"
	StreamStderr  = "stderr"
	StreamRosdock = "rosdock" // lines of rosdock itself: the steps and what it did
)

// Codes of a failed stack.deploy or stack.check.
const (
	ResultPayload           = "deploy.payload_failed"     // the files could not be fetched or did not fit the job
	ResultStacksDir         = "deploy.stacks_dir"         // the stacks directory is missing or read-only (D-184); params: problem
	ResultChangedOnHost     = "deploy.changed_on_host"    // files changed on the host (O-17); data: Conflicts
	ResultWriteFailed       = "deploy.write_failed"       // params: path
	ResultComposeRefused    = "deploy.compose_refused"    // include or extends outside the stack, or an address (D-183); params: path
	ResultConfigInvalid     = "deploy.config_invalid"     // `compose config` refused the files; data: Error
	ResultAccessUnconfirmed = "deploy.access_unconfirmed" // more access than a person confirmed (D-176); data: Access
	ResultStepFailed        = "deploy.step_failed"        // pull, build, up or restart failed; params: step, exit_code
	ResultExternalMissing   = "deploy.external_missing"   // an external network or volume does not exist (D-180); params: kind, name
	ResultProjectForeign    = "deploy.project_foreign"    // the project name is that of containers in another folder (M-DOCKER-05); params: name
	ResultNoCompose         = "deploy.no_compose"         // the stack has no Compose file
	ResultCheckFailed       = "check.failed"              // compose could not run
)

// Steps of a deploy, in their order (prompt 6.9).
const (
	StepWrite   = "write"
	StepConfig  = "config"
	StepPull    = "pull"
	StepBuild   = "build"
	StepUp      = "up"
	StepRestart = "restart" // D-178
)

var commitPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// ValidCommit reports whether s is the full name of a git commit (SHA-1 or SHA-256).
func ValidCommit(s string) bool { return commitPattern.MatchString(s) }

// DeployParams are the params of stack.deploy. The stack is that of the descriptor.
type DeployParams struct {
	Commit string `json:"commit"`
	// StartStopped starts services whose containers are all stopped as well (D-179). Without
	// it they stay stopped.
	StartStopped bool `json:"start_stopped,omitzero"`
	// RemoveOrphans removes the containers of the project whose service the Compose files no
	// longer have (`up --remove-orphans`, D-189). Only on an explicit choice; an agent from
	// before it refuses the field, so the server sends it only when it is set.
	RemoveOrphans bool `json:"remove_orphans,omitzero"`
}

// Check checks the form of the params.
func (p *DeployParams) Check() error {
	if !ValidCommit(p.Commit) {
		return fmt.Errorf("%w: stack.deploy", ErrPayload)
	}
	return nil
}

// CheckParams are the params of stack.check: the files come with the payload.
type CheckParams struct{}

// PayloadRequest is the body of job.payload.request.
type PayloadRequest struct {
	Job string `json:"job"`
}

// Check checks the form of the request.
func (r *PayloadRequest) Check() error {
	if !ids.Valid(r.Job) {
		return fmt.Errorf("%w: job", ErrPayload)
	}
	return nil
}

// Payload is the body of job.payload (architecture 5.9): the files of the stack at the commit
// of the job, the composed .env and the secret files among them. It exists only in memory and
// in the encrypted message (D-20). For stack.check, Commit is empty and Allowed and Overwrite
// are nil.
type Payload struct {
	Job    string        `json:"job"`
	Commit string        `json:"commit,omitempty"`
	Files  []PayloadFile `json:"files"`
	// ComposeFiles is the list of D-169 and D-182, passed with --file in its order; nil: Compose
	// finds the files itself.
	ComposeFiles []string `json:"compose_files,omitzero"`
	// Allowed is the access to the host that a person confirmed, or that the state before had
	// (D-176). The agent refuses to start the stack if the files it wrote give more.
	Allowed []Access `json:"allowed,omitzero"`
	// Overwrite names files changed on the host that a person chose to overwrite with the
	// repository (O-17), each with the checksum of the content that person saw.
	Overwrite []Overwrite `json:"overwrite,omitzero"`
	// Watch is how the host watches the services after `up -d` (D-102, D-187); nil: it does not.
	Watch *Watch `json:"watch,omitzero"`
}

// PayloadFile is one file of a stack.
type PayloadFile struct {
	Path    string `json:"path"`
	Content []byte `json:"content"`
	SHA256  string `json:"sha256"`
	// Mode of a new file (0644, 0755; 0600 for secrets); an existing file keeps its own,
	// unless Attr says otherwise (D-177).
	Mode uint32 `json:"mode"`
	// Secret: the composed .env or a secret file. Its content is never logged, it is written
	// with 0600, and its values are blacked out in the log of the job.
	Secret bool `json:"secret,omitzero"`
	// Base is the checksum the server expects on the host if the file is not new there: its
	// content at the commit last deployed, or the first in the repository (O-17). A file on the
	// host with another content was changed there and is not overwritten. Empty: no such
	// content, the file must be missing on the host or equal to Content.
	Base string `json:"base,omitempty"`
	// Attr is what `files` in the _rosdock.yml of the stack sets (D-177).
	Attr *FileAttr `json:"attr,omitzero"`
}

// FileAttr is the mode and owner a stack asks for, both optional (D-177).
type FileAttr struct {
	Mode uint32 `json:"mode,omitzero"` // 0400 to 0777; 0: keep
	UID  *int   `json:"uid,omitzero"`
	GID  *int   `json:"gid,omitzero"`
}

// Overwrite names a file to overwrite although it changed on the host.
type Overwrite struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"` // of the content on the host
}

// ValidFileMode reports whether m is a mode the payload may carry for a new file.
func ValidFileMode(m uint32) bool { return m == 0o644 || m == 0o755 || m == 0o600 }

// ValidAttrMode reports whether m is a mode `files` may set: read for the owner at least, no
// setuid, setgid or sticky bit.
func ValidAttrMode(m uint32) bool { return m >= 0o400 && m <= 0o777 }

// maxID bounds a uid or gid: those of Linux, without the -1 that means "unchanged". It is an
// int64, as int has 32 bits on arm/v6 and arm/v7.
const maxID int64 = 1<<32 - 2

// Check checks the form and the limits of a payload, and that every checksum fits its content.
func (p *Payload) Check() error {
	if !ids.Valid(p.Job) || (p.Commit != "" && !ValidCommit(p.Commit)) || len(p.Files) == 0 || len(p.Files) > MaxPayloadFiles ||
		len(p.ComposeFiles) > MaxStackFiles || len(p.Allowed) > MaxAccess || len(p.Overwrite) > MaxOverwrite {
		return fmt.Errorf("%w: payload", ErrPayload)
	}
	seen := map[string]bool{}
	total := 0
	for i := range p.Files {
		f := &p.Files[i]
		total += len(f.Content)
		if !ValidStackPath(f.Path) || seen[f.Path] || len(f.Content) > MaxPayloadFile || total > MaxPayloadBytes ||
			!ValidFileMode(f.Mode) || (f.Secret && f.Mode != 0o600) || (f.Base != "" && !sha256Hex.MatchString(f.Base)) ||
			strings.HasPrefix(path.Base(f.Path), ".rosdock-") {
			return fmt.Errorf("%w: payload.file", ErrPayload)
		}
		sum := sha256.Sum256(f.Content)
		if f.SHA256 != hex.EncodeToString(sum[:]) {
			return fmt.Errorf("%w: payload.file.sha256", ErrPayload)
		}
		if a := f.Attr; a != nil && ((a.Mode != 0 && !ValidAttrMode(a.Mode)) || (f.Secret && a.Mode&0o077 != 0) || (a.UID != nil && (*a.UID < 0 || int64(*a.UID) > maxID)) ||
			(a.GID != nil && (*a.GID < 0 || int64(*a.GID) > maxID)) || (a.Mode == 0 && a.UID == nil && a.GID == nil)) {
			return fmt.Errorf("%w: payload.file.attr", ErrPayload)
		}
		seen[f.Path] = true
	}
	listed := map[string]bool{}
	for _, c := range p.ComposeFiles {
		if !seen[c] || listed[c] {
			return fmt.Errorf("%w: payload.compose_files", ErrPayload)
		}
		listed[c] = true
	}
	for _, a := range p.Allowed {
		if err := a.Check(); err != nil {
			return err
		}
	}
	over := map[string]bool{}
	for _, o := range p.Overwrite {
		if !seen[o.Path] || over[o.Path] || !sha256Hex.MatchString(o.SHA256) {
			return fmt.Errorf("%w: payload.overwrite", ErrPayload)
		}
		over[o.Path] = true
	}
	if p.Watch != nil {
		return p.Watch.Check()
	}
	return nil
}

// Kinds of access to the host that a deploy can gain (D-176).
const (
	AccessPrivileged = "privileged"   // privileged: true
	AccessCapability = "capability"   // cap_add; Detail: the capability
	AccessDevice     = "device"       // devices, device_cgroup_rules; Detail: the device or the rule
	AccessNamespace  = "namespace"    // network_mode, pid, ipc, uts, userns_mode or cgroup of the host or of a container; Detail: key=value
	AccessSecurity   = "security_off" // security_opt that switches off seccomp, AppArmor or SELinux; Detail: the option
	AccessBind       = "bind"         // a bind mount from outside the folder of the stack, also by a volume, config or secret; Detail: the path on the host
	AccessFrom       = "volumes_from" // volumes_from a container outside the stack; Detail: the container
	AccessVolume     = "volume"       // a volume that is not the stack's own: external, of another project, of another driver, or a device; Detail: the volume
)

// Access is one access to the host that a service has.
type Access struct {
	Service string `json:"service"`
	Kind    string `json:"kind"`
	Detail  string `json:"detail,omitempty"`
}

var serviceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

// ValidService reports whether s can be the name of a Compose service.
func ValidService(s string) bool { return serviceName.MatchString(s) }

// Check checks the form of an access.
func (a *Access) Check() error {
	switch a.Kind {
	case AccessPrivileged:
		if a.Detail != "" {
			return fmt.Errorf("%w: access.detail", ErrPayload)
		}
	case AccessCapability, AccessDevice, AccessNamespace, AccessSecurity, AccessBind, AccessFrom, AccessVolume:
		if a.Detail == "" {
			return fmt.Errorf("%w: access.detail", ErrPayload)
		}
	default:
		return fmt.Errorf("%w: access.kind", ErrPayload)
	}
	if !ValidService(a.Service) || len(a.Detail) > MaxLongText || !printable(a.Detail) {
		return fmt.Errorf("%w: access", ErrPayload)
	}
	return nil
}

// CompareAccess orders accesses by service, kind and detail.
func CompareAccess(a, b Access) int {
	if c := strings.Compare(a.Service, b.Service); c != 0 {
		return c
	}
	if c := strings.Compare(a.Kind, b.Kind); c != 0 {
		return c
	}
	return strings.Compare(a.Detail, b.Detail)
}

// GainedAccess returns the accesses of now that before does not have, sorted.
func GainedAccess(before, now []Access) []Access {
	had := make(map[Access]bool, len(before))
	for _, a := range before {
		had[a] = true
	}
	var out []Access
	for _, a := range now {
		if !had[a] {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, CompareAccess)
	return slices.Compact(out)
}

// JobLog is the body of job.log (architecture 5.12).
type JobLog struct {
	Job    string `json:"job"`
	Seq    uint64 `json:"seq"` // from 1, without gaps
	Stream string `json:"stream"`
	Text   string `json:"text"`
	// Phase marks the message that starts a phase of the job: PhaseWatch, on the stream of
	// rosdock. Only an agent that watches sends it, only to a server that sent it a Watch.
	Phase string `json:"phase,omitzero"`
}

// Check checks the form of a log message: valid UTF-8 without control characters but line
// feed and tab, which the agent removes before it sends.
func (l *JobLog) Check() error {
	if !ids.Valid(l.Job) || l.Seq == 0 || len(l.Text) == 0 || len(l.Text) > MaxJobLogText || !LogText(l.Text) {
		return fmt.Errorf("%w: job.log", ErrPayload)
	}
	switch l.Stream {
	case StreamStdout, StreamStderr, StreamRosdock:
	default:
		return fmt.Errorf("%w: job.log.stream", ErrPayload)
	}
	if l.Phase != "" && (l.Phase != PhaseWatch || l.Stream != StreamRosdock) {
		return fmt.Errorf("%w: job.log.phase", ErrPayload)
	}
	return nil
}

// LogText reports whether s can be the text of a job log.
func LogText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r != '\n' && r != '\t' && !unicode.IsPrint(r) && !unicode.IsSpace(r) {
			return false
		}
		if r == '\r' || r == '\v' || r == '\f' || r == 0x85 || r == 0x2028 || r == 0x2029 {
			return false
		}
	}
	return true
}

// CleanLog turns raw output into text for a job log: invalid UTF-8 becomes U+FFFD, carriage
// returns become line feeds, escape sequences of terminals and other control characters go.
func CleanLog(b []byte) string {
	var sb strings.Builder
	sb.Grow(len(b))
	s := strings.ToValidUTF8(string(b), "\uFFFD")
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == 0x1b: // ESC: skip a CSI sequence (ESC [ … final byte), an OSC one (ESC ] … BEL or ESC \), or the next character
			i += n
			switch {
			case i < len(s) && s[i] == '[':
				i++
				for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
					i++
				}
			case i < len(s) && s[i] == ']':
				for i++; i < len(s) && s[i] != 0x07 && s[i] != 0x1b; i++ {
				}
				if i < len(s) && s[i] == 0x1b {
					i++ // the backslash of ESC \
				}
			}
			i++
			continue
		case r == '\r', r == '\v', r == '\f', r == 0x85, r == 0x2028, r == 0x2029:
			sb.WriteByte('\n')
		case r == '\n', r == '\t', unicode.IsPrint(r), unicode.IsSpace(r) && r != 0x85:
			sb.WriteRune(r)
		}
		i += n
	}
	return sb.String()
}

// JobLogOK is the body of job.log.ok.
type JobLogOK struct{}

// Conflict is a file that changed on the host and that a deploy did not overwrite (O-17).
type Conflict struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"` // of the content on the host
}

// DeployData is the data of a stack.deploy, succeeded or failed.
type DeployData struct {
	// Conflicts: files changed on the host; the deploy wrote nothing (ResultChangedOnHost).
	Conflicts []Conflict `json:"conflicts,omitzero"`
	// Access is what the services got from the files written: stored by the server to compare
	// the next deploy with (D-176); with ResultAccessUnconfirmed, what was not confirmed.
	Access []Access `json:"access,omitzero"`
	// Error is the redacted error of `compose config` (ResultConfigInvalid).
	Error string `json:"error,omitempty"`
	// Written, Removed and Kept count files: written, deleted because the repository no longer
	// has them, and left because they changed on the host since rosdock wrote them (5.6).
	Written int      `json:"written,omitzero"`
	Removed int      `json:"removed,omitzero"`
	Kept    []string `json:"kept,omitzero"`
	// Restarted are services restarted for a changed file (D-178); Stopped those that stayed
	// stopped (D-179).
	Restarted []string `json:"restarted,omitzero"`
	Stopped   []string `json:"stopped,omitzero"`
	// Watch is what the host saw while it watched the services after `up -d` (D-102, D-187).
	Watch *WatchResult `json:"watch,omitzero"`
}

// Check checks the form and the limits of the data.
func (d *DeployData) Check() error {
	if len(d.Conflicts) > MaxPayloadFiles || len(d.Access) > MaxAccess || len(d.Error) > MaxCheckError || !LogText(d.Error) ||
		d.Written < 0 || d.Written > MaxPayloadFiles || d.Removed < 0 || d.Removed > MaxPayloadFiles || len(d.Kept) > MaxPayloadFiles ||
		len(d.Restarted) > MaxStackFiles || len(d.Stopped) > MaxStackFiles {
		return fmt.Errorf("%w: deploy", ErrPayload)
	}
	for _, c := range d.Conflicts {
		if !ValidStackPath(c.Path) || !sha256Hex.MatchString(c.SHA256) {
			return fmt.Errorf("%w: deploy.conflicts", ErrPayload)
		}
	}
	for _, a := range d.Access {
		if err := a.Check(); err != nil {
			return err
		}
	}
	for _, p := range d.Kept {
		if !ValidStackPath(p) {
			return fmt.Errorf("%w: deploy.kept", ErrPayload)
		}
	}
	for _, s := range slices.Concat(d.Restarted, d.Stopped) {
		if !ValidService(s) {
			return fmt.Errorf("%w: deploy.services", ErrPayload)
		}
	}
	if d.Watch != nil {
		return d.Watch.Check()
	}
	return nil
}

// CheckData is the data of a stack.check that ran: Error is empty when Compose took the files;
// Access is what the services would get (D-176, D-183); Services are the services of the
// Compose files and Project the name Compose takes for them, from which the server tells
// containers left over (D-189). An agent from before it sends neither.
type CheckData struct {
	Error    string   `json:"error,omitempty"`
	Access   []Access `json:"access,omitzero"`
	Services []string `json:"services,omitzero"`
	Project  string   `json:"project,omitempty"`
}

// Check checks the form and the limits of the data.
func (d *CheckData) Check() error {
	if len(d.Error) > MaxCheckError || !LogText(d.Error) || len(d.Access) > MaxAccess || len(d.Services) > MaxStackFiles ||
		(d.Project != "" && !ValidProject(d.Project)) {
		return fmt.Errorf("%w: check", ErrPayload)
	}
	for _, a := range d.Access {
		if err := a.Check(); err != nil {
			return err
		}
	}
	for _, s := range d.Services {
		if !ValidService(s) {
			return fmt.Errorf("%w: check.services", ErrPayload)
		}
	}
	return nil
}
