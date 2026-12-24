package agents

// Comparing a file changed on the host with the repository (O-17, B2.1c): before a person chooses
// to overwrite the change, rosdock shows what the host has against what a deploy would write.
// The host reads the file like for a takeover (adopt.read: only small text files whose name
// does not look like a password); the server compares it with the file of the commit a deploy
// takes now. Nothing is stored, nothing is written; lines in which gitleaks finds something
// that looks like a password are left out.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/leaks"
	"github.com/rosdock/rosdock/internal/stackfiles"
	"github.com/rosdock/rosdock/internal/textdiff"
)

// Comparison is a file on a host against what a deploy would write over it.
type Comparison struct {
	Path string `json:"path"`
	// Commit is the commit compared with: the one a deploy takes now.
	Commit string `json:"commit"`
	// SHA256 is the checksum of the file on the host as read now: a deploy that overwrites it
	// names it, so that a change after the comparison is not overwritten unseen.
	SHA256 string `json:"sha256"`
	// Diff: old is the host, new the repository.
	Diff textdiff.Diff `json:"diff"`
}

// Codes of a comparison that shows nothing.
const (
	CodeCompareSecret     = "compare.secret"      // the repository fills in values of the .env: never shown
	CodeCompareNotInRepo  = "compare.not_in_repo" // a deploy does not write this file
	CodeCompareUnreadable = "compare.unreadable"  // not a small text file whose name looks harmless, on the host or in the repository
	CodeCompareUnchecked  = "compare.unchecked"   // gitleaks could not check it whole, or found too much
)

// CompareError says why a comparison shows nothing.
type CompareError struct{ Code string }

func (e *CompareError) Error() string { return "agents: no comparison: " + e.Code }

// Rules of gitleaks whose finding spans the lines up to an END line.
const ruleKey = "private-key"

// minSecret is the shortest value of the .env that hides the lines holding it: shorter ones,
// such as "true" or a port, are in too many lines to be a secret worth hiding.
const minSecret = 6

// minMoved is the shortest value rosdock moved into the .env that hides the lines holding it.
const minMoved = 3

// oneLine are the rules of rosdock whose finding never reaches past its line; any other of them
// may end on a line after the one it starts on.
var oneLine = map[string]bool{"rosdock-password-inside": true, "rosdock-authorization": true, "rosdock-url-password": true}

// multiLine reports whether a finding of rule may end on a line after its first.
func multiLine(rule string) bool { return strings.HasPrefix(rule, "rosdock-") && !oneLine[rule] }

// maxParts bounds the values a comparison looks for in each line.
const maxParts = 5000

// CompareFile compares the file path of stack on host with the commit a deploy takes now.
func (r *Registry) CompareFile(ctx context.Context, host, stack, path, actor string) (*Comparison, error) {
	if names.Agent(host) != nil || names.Stack(stack) != nil || !protocol.ValidStackPath(path) || actor == "" {
		return nil, ErrInvalid
	}
	r.mu.Lock()
	known := r.host(host) != nil
	r.mu.Unlock()
	if !known {
		return nil, ErrNotFound
	}
	commit := ""
	if r.canDeploy() {
		commit = r.Config().Commit
	}
	if commit == "" {
		return nil, ErrNoRepository
	}
	if r.o.Adopt.Leaks == nil {
		return nil, ErrCheckUnavailable
	}
	if protocol.EnvFile(path) {
		return nil, &CompareError{Code: CodeCompareSecret}
	}
	x, err := r.render(ctx, host, stack, commit, renderDeploy)
	if err != nil {
		return nil, err
	}
	var want *protocol.PayloadFile
	for i := range x.files {
		if x.files[i].Path == path {
			want = &x.files[i]
		}
	}
	switch {
	case want == nil:
		return nil, &CompareError{Code: CodeCompareNotInRepo}
	case want.Secret || x.filled[path] || x.fills[path]:
		return nil, &CompareError{Code: CodeCompareSecret}
	case len(want.Content) > protocol.MaxStackFile || !stackfiles.IsText(want.Content):
		return nil, &CompareError{Code: CodeCompareUnreadable}
	}
	values, moved, err := r.earlierSecrets(ctx, host, stack, commit, path)
	if err != nil {
		return nil, err
	}
	var movedForms []string
	for _, v := range append(moved, x.moved...) {
		movedForms = append(movedForms, valueForms(v)...)
	}
	parts := slices.Concat(secretParts(append(values, x.secrets...), minSecret), secretParts(movedForms, minMoved))
	if len(parts) > maxParts {
		return nil, &CompareError{Code: CodeCompareUnchecked}
	}
	j, err := r.newJob(ctx, host, protocol.KindAdoptRead, actor, protocol.AdoptReadParams{Stack: stack, Paths: []string{path}})
	if err != nil {
		return nil, err
	}
	got, err := r.wait(ctx, j)
	var je *JobError
	switch {
	case errors.As(err, &je) && je.Code == protocol.ResultKindUnknown:
		return nil, ErrAgentOld
	case errors.As(err, &je) && (je.Code == protocol.ResultFileGone || je.Code == protocol.ResultNoStack || je.Code == protocol.ResultReadLimit):
		return nil, &CompareError{Code: CodeCompareUnreadable}
	case err != nil:
		return nil, err
	}
	var c protocol.StackContents
	if err := got.DecodeData(&c); err != nil || len(c.Files) != 1 || c.Files[0].Path != path {
		return nil, fmt.Errorf("%w: adopt.read", ErrResultInvalid)
	}
	onHost := c.Files[0].Content
	found, err := r.o.Adopt.Leaks.Check(ctx, []leaks.File{{Path: "host/" + path, Data: []byte(onHost)}, {Path: "repo/" + path, Data: want.Content}})
	if err != nil {
		r.log.Error("gitleaks could not check a file to compare; nothing is shown", logx.KeyArea, "repo", "agent", host, "stack", stack, "err", err)
		return nil, ErrCheckUnavailable
	}
	hideHost, hideRepo, ok := hidden(found, onHost, string(want.Content))
	if !ok {
		return nil, &CompareError{Code: CodeCompareUnchecked}
	}
	d := textdiff.Compare(onHost, string(want.Content))
	for i := range d.Hunks {
		for k := range d.Hunks[i].Lines {
			l := &d.Hunks[i].Lines[k]
			if hideHost[l.Old] || hideRepo[l.New] || holdsAny(l.Text, parts) {
				l.Text, l.Hidden = "", true
			}
		}
	}
	sum := sha256.Sum256([]byte(onHost))
	return &Comparison{Path: path, Commit: commit, SHA256: hex.EncodeToString(sum[:]), Diff: d}, nil
}

// hidden returns the lines of the host and of the repository to leave out, by the findings of
// gitleaks: the lines of each, from the first to the last, and for a private key every line up
// to its END line. ok is false
// when a file could not be checked whole or had more findings than gitleaks reports.
func hidden(found []leaks.Leak, onHost, inRepo string) (hideHost, hideRepo map[int]bool, ok bool) {
	hideHost, hideRepo = map[int]bool{}, map[int]bool{}
	for _, l := range found {
		side, _, _ := strings.Cut(l.Path, "/")
		hide, text := hideHost, onHost
		if side == "repo" {
			hide, text = hideRepo, inRepo
		}
		if l.Line < 1 || l.Rule == leaks.RuleUnchecked || l.Rule == leaks.RuleMore {
			return nil, nil, false
		}
		end := max(l.Line, l.End)
		if l.End == 0 && multiLine(l.Rule) {
			// gitleaks names no last line: mostly a finding on one line, but it may also be one cut
			// at the end of a part of a large file. One line too many rather than one too few.
			end = l.Line + 1
		}
		for n := l.Line; n <= end; n++ {
			hide[n] = true
		}
		if strings.Contains(l.Rule, ruleKey) {
			lines := strings.Split(text, "\n")
			for n := l.Line; n <= len(lines); n++ {
				hide[n] = true
				if strings.Contains(lines[n-1], "-----END") {
					break
				}
			}
		}
	}
	return hideHost, hideRepo, true
}

// secretParts returns the lines of the values long enough to hide, as a value of the .env may
// span lines.
func secretParts(values []string, least int) []string {
	var out []string
	for _, v := range values {
		for part := range strings.Lines(v) {
			if part = strings.TrimSpace(part); len(part) >= least {
				out = append(out, part)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// holdsAny reports whether text holds one of parts.
func holdsAny(text string, parts []string) bool {
	for _, p := range parts {
		if strings.Contains(text, p) {
			return true
		}
	}
	return false
}

// earlierSecrets returns the values of the .env that the host may still hold in path: those of
// the last deploy, or, for a stack rosdock never deployed there, those with which its files came
// into the repository, as bases does. A file the last deploy filled is never compared, also when
// the repository no longer fills it; when those files cannot be read whole, nothing is.
func (r *Registry) earlierSecrets(ctx context.Context, host, stack, commit, path string) (values, moved []string, err error) {
	last, _, err := r.LastDeploy(ctx, host, stack)
	if err != nil {
		return nil, nil, err
	}
	unchecked := &CompareError{Code: CodeCompareUnchecked}
	var commits []string
	switch {
	case last == commit:
		return nil, nil, nil
	case last != "":
		commits = []string{last}
	default:
		added, err := r.o.Repo.At(commit).Added(ctx, host+"/"+stack)
		if err != nil {
			r.log.Warn("cannot learn where the files of a stack came from; nothing is compared", "agent", host, "stack", stack, "err", err)
			return nil, nil, unchecked
		}
		commits = slices.Sorted(maps.Values(added))
		if commits = slices.Compact(commits); len(commits) > maxBaseCommits {
			return nil, nil, unchecked
		}
	}
	for _, c := range commits {
		mode := renderOriginal
		if c == last {
			mode = renderDeployed
		}
		x, err := r.render(ctx, host, stack, c, mode)
		if err != nil || x.incomplete {
			r.log.Warn("the files of an earlier commit cannot be read whole; nothing is compared", "agent", host, "stack", stack, "commit", c, "err", err)
			return nil, nil, unchecked
		}
		if c == last && x.fills[path] {
			return nil, nil, &CompareError{Code: CodeCompareSecret}
		}
		values, moved = append(values, x.secrets...), append(moved, x.moved...)
	}
	return values, moved, nil
}

// envSecrets returns what an env file may hold secret: each line that is no comment, as it may
// be part of a value over more lines, and the value of a NAME=value line, each also as Compose
// reads it (without quotes, without a comment after it, with escapes and $$ resolved). It reads
// line by line, so that one line it does not understand hides nothing of the others.
func envSecrets(b []byte) []string {
	var out []string
	for line := range strings.Lines(strings.ReplaceAll(string(b), "\r\n", "\n")) {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		out = append(out, valueForms(t)...)
		// Compose ends the name at the first = or :; the value may hold the other.
		for _, sep := range []string{"=", ":"} {
			if _, v, ok := strings.Cut(t, sep); ok {
				out = append(out, valueForms(strings.TrimSpace(v))...)
			}
		}
	}
	return out
}

// envUnescape resolves the escapes of a value in double quotes.
var envUnescape = strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\n`, "\n", `\t`, "\t", `\$`, `$`)

// valueForms returns v as written and the forms Compose may read it in.
func valueForms(v string) []string {
	forms := []string{v, strings.Trim(v, `'"`)}
	if c, _, ok := strings.Cut(v, " #"); ok {
		forms = append(forms, strings.TrimSpace(c), strings.Trim(strings.TrimSpace(c), `'"`))
	}
	if len(v) >= 2 && (v[0] == '\'' || v[0] == '"') {
		// Up to the first quote that is not escaped, as a comment after it may hold one.
		for i := 1; i < len(v); i++ {
			if v[i] == '\\' && v[0] == '"' {
				i++
				continue
			}
			if v[i] == v[0] {
				forms = append(forms, v[1:i])
				break
			}
		}
	}
	for _, f := range slices.Clone(forms) {
		forms = append(forms, envUnescape.Replace(f), strings.ReplaceAll(f, "$$", "$"))
	}
	return forms
}
