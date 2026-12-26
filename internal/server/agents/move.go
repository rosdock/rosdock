package agents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/leaks"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/secretmove"
	"github.com/rosdock/rosdock/internal/server/secrets"
	"github.com/rosdock/rosdock/internal/server/stacks"
	"github.com/rosdock/rosdock/internal/stackfiles"
)

// Moving a password into the .env of its stack (architecture D-163, D-165): in a Compose file of
// the stack, or in a YAML file that a container reads, the value gives way to ${NAME}, and
// NAME=value goes encrypted into <host>/<stack>/.env. Compose reads it for ${NAME} in its own
// files; in the other YAML files rosdock fills the value in when it deploys (B2). The file
// <host>/_rosdock.yml names the names that rosdock moved, so that the file on the host, which
// still holds the value, counts as the same.

// envName is the file Compose reads for ${NAME} next to the Compose files of a stack.
const envName = ".env"

// MoveChoice moves the value on Line of a file into the .env as Name.
type MoveChoice struct {
	Line int    `json:"line"`
	Name string `json:"name"`
}

// AdoptLeak is a finding of gitleaks in a file to take over. Movable: the value on the line can
// go into the .env; Name is the name proposed for it. OnDeploy: rosdock, not Compose, fills it
// in again, when it deploys the stack.
type AdoptLeak struct {
	leaks.Leak
	Name     string `json:"name,omitempty"`
	Movable  bool   `json:"movable,omitzero"`
	OnDeploy bool   `json:"on_deploy,omitzero"`
}

// MovedSecret is a value that a takeover moved into the .env.
type MovedSecret struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// Why a value cannot be moved (MoveError.Why).
const (
	MoveNoSpot    = "no_spot"   // the line holds no single value that can be moved
	MoveNotBack   = "not_back"  // filling the value in again does not give the file back
	MoveNeedsEnv  = "needs_env" // the host has a .env that the repository lacks: take it over too
	MoveTaken     = "taken"     // the name stands in the .env with another value; Free is not taken
	MoveTwice     = "twice"     // one name for two values
	MoveUsed      = "used"      // a Compose file of the stack refers to the name already
	MoveEnvFile   = "env_file"  // a service reads the .env with env_file: the value would go into its container
	MoveElsewhere = "elsewhere" // the value stands readable at another place too (Path, Line)
	MoveCarry     = "carry"     // a value moved before cannot be carried over as it stands in the .env
	MoveNoKey     = "no_key"    // no confirmed key: a value never goes into the repository readable
	MoveUnread    = "unread"    // a file of the stack in the repository cannot be read to check it
	MoveHostOnly  = "host_only" // a Compose file that stays on the host only cannot be checked: take it over too
)

// MoveError says why a value cannot go into the .env. It never quotes the value.
type MoveError struct {
	Path string
	Line int
	Name string
	Why  string
	Free string // with MoveTaken: a name that is free
}

func (e *MoveError) Error() string {
	return fmt.Sprintf("agents: line %d of %s cannot go into the .env as %s: %s", e.Line, clipPath(e.Path), e.Name, e.Why)
}

// MoveTarget reports whether a value in the file p of a stack can go into the .env: a Compose
// file next to it, which Compose reads ${NAME} for from that .env, or a YAML file that a
// container reads, anywhere in the folder, which rosdock fills in when it deploys (D-165).
func MoveTarget(f protocol.StackFile) bool {
	if f.Kind == protocol.FileCompose || f.Kind == protocol.FileConfig && f.Compose {
		return !strings.Contains(f.Path, "/") && !protocol.EnvFile(f.Path)
	}
	return OnDeploy(f)
}

// OnDeploy reports whether rosdock, not Compose, fills ${NAME} of the file in again: a YAML file
// that a container reads (D-165). Other formats follow when a case needs them.
func OnDeploy(f protocol.StackFile) bool {
	return f.Kind == protocol.FileConfig && !f.Compose && yamlName(f.Path) && !protocol.EnvFile(f.Path) && !stackfiles.Secret(f.Path) && !stacks.Reserved(f.Path)
}

// checkMoves checks the choices of a takeover against the files chosen and the scan.
func checkMoves(req AdoptRequest, offered map[string]protocol.StackFile) error {
	if len(req.Secrets) > len(req.Paths) {
		return &InvalidError{Msg: "secrets: more files than taken over"}
	}
	for p, list := range req.Secrets {
		if !slices.Contains(req.Paths, p) || !MoveTarget(offered[p]) {
			return &InvalidError{Msg: "secrets: " + strconv.Quote(clipPath(p)) + " is neither a Compose file nor a YAML file that a service reads, taken over"}
		}
		if len(list) == 0 || len(list) > rosdockyml.MaxMovedPerFile {
			return &InvalidError{Msg: fmt.Sprintf("secrets: 1 to %d values of a file", rosdockyml.MaxMovedPerFile)}
		}
		lines := map[int]bool{}
		for _, c := range list {
			if c.Line < 1 || lines[c.Line] || !secretmove.ValidName(c.Name) {
				return &InvalidError{Msg: "secrets: " + strconv.Quote(clipPath(p)) + ": a line twice, or no name such as DB_PASSWORD"}
			}
			lines[c.Line] = true
		}
	}
	return nil
}

// applyMoves puts ${NAME} in place of each chosen value and returns the values by name. Filling
// them in again must give back the file as it is on the host, so that nothing else changed.
func applyMoves(req AdoptRequest, files map[string]adoptFile, offered map[string]protocol.StackFile) (map[string]string, []MovedSecret, error) {
	values := map[string]string{}
	var moved []MovedSecret
	var compose [][]byte // as on the host
	for p, f := range files {
		if composeFile(offered[p]) && f.data != nil {
			compose = append(compose, f.data)
		}
	}
	if len(req.Secrets) > 0 && slices.ContainsFunc(compose, secretmove.ReadsEnv) {
		p := slices.Sorted(maps.Keys(req.Secrets))[0]
		return nil, nil, &MoveError{Path: p, Line: req.Secrets[p][0].Line, Name: req.Secrets[p][0].Name, Why: MoveEnvFile}
	}
	for _, p := range slices.Sorted(maps.Keys(req.Secrets)) {
		orig := files[p].data
		data := orig
		mine := map[string]string{}
		for _, c := range req.Secrets[p] {
			s, err := secretmove.Find(data, c.Line)
			if err != nil {
				return nil, nil, &MoveError{Path: p, Line: c.Line, Name: c.Name, Why: MoveNoSpot}
			}
			// A file that refers to the name itself would get the value there too: a Compose file
			// from Compose, the file itself from rosdock when it deploys.
			if slices.ContainsFunc(compose, func(b []byte) bool { return secretmove.Uses(b, c.Name) }) || secretmove.Uses(orig, c.Name) {
				return nil, nil, &MoveError{Path: p, Line: c.Line, Name: c.Name, Why: MoveUsed}
			}
			v := string(data[s.Start:s.End])
			if old, ok := values[c.Name]; ok && old != v {
				return nil, nil, &MoveError{Path: p, Line: c.Line, Name: c.Name, Why: MoveTwice}
			}
			values[c.Name], mine[c.Name] = v, v
			if data, err = secretmove.Replace(data, s, c.Name); err != nil {
				return nil, nil, &MoveError{Path: p, Line: c.Line, Name: c.Name, Why: MoveNoSpot}
			}
			moved = append(moved, MovedSecret{Path: p, Name: c.Name})
		}
		if !bytes.Equal(secretmove.Insert(data, mine), orig) || !secretmove.SameMeaning(orig, data, mine) {
			return nil, nil, &MoveError{Path: p, Line: req.Secrets[p][0].Line, Name: req.Secrets[p][0].Name, Why: MoveNotBack}
		}
		files[p] = adoptFile{data: data, exec: files[p].exec}
	}
	return values, moved, nil
}

// checkElsewhere refuses a move when a moved value still stands readable in a file that goes into
// the repository: gitleaks names only one place of a password, a healthcheck may hold it again.
func checkElsewhere(read []string, files map[string]adoptFile, values map[string]string) error {
	for _, n := range slices.Sorted(maps.Keys(values)) {
		for _, p := range read {
			if files[p].env {
				continue
			}
			if line := readable(files[p].data, values[n]); line > 0 {
				return &MoveError{Path: p, Line: line, Name: n, Why: MoveElsewhere}
			}
		}
	}
	return nil
}

// readable returns the line of data where v stands, also written as in an address (%40 for @,
// in any case and for any character); 0 if it does not.
func readable(data []byte, v string) int {
	if at := bytes.Index(data, []byte(v)); at >= 0 {
		return 1 + bytes.Count(data[:at], []byte("\n"))
	}
	d, from := unescape(data)
	if at := bytes.Index(d, []byte(v)); at >= 0 {
		return 1 + bytes.Count(data[:from[at]], []byte("\n"))
	}
	return 0
}

// text is the content of a file as it is and as readable decodes it, once for all values.
type text struct {
	raw, dec []byte
	from     []int // where each byte of dec began in raw
}

func textOf(b []byte) text {
	dec, from := unescape(b)
	return text{raw: b, dec: dec, from: from}
}

// newlyReadable returns the line of t where v stands more often than in before, as it is or
// written as in an address (see readable); 0 if t has it no more often.
func (t text) newlyReadable(before text, v string) int {
	if n := bytes.Count(before.raw, []byte(v)); bytes.Count(t.raw, []byte(v)) > n {
		return 1 + bytes.Count(t.raw[:nthIndex(t.raw, v, n)], []byte("\n"))
	}
	if n := bytes.Count(before.dec, []byte(v)); bytes.Count(t.dec, []byte(v)) > n {
		return 1 + bytes.Count(t.raw[:t.from[nthIndex(t.dec, v, n)]], []byte("\n"))
	}
	return 0
}

// nthIndex returns where the occurrence n of v (from 0, as bytes.Count counts them) begins in
// data; data has at least n+1 of them.
func nthIndex(data []byte, v string, n int) int {
	at := 0
	for range n {
		at += bytes.Index(data[at:], []byte(v)) + len(v)
	}
	return at + bytes.Index(data[at:], []byte(v))
}

// unescape decodes every %XX of data and + as a space; other text stays as it is. from gives
// for each byte of the result where it began in data, for the line of a match.
func unescape(data []byte) (out []byte, from []int) {
	out, from = make([]byte, 0, len(data)), make([]int, 0, len(data))
	for i := 0; i < len(data); i++ {
		from = append(from, i)
		if data[i] == '%' && i+2 < len(data) && isHex(data[i+1]) && isHex(data[i+2]) {
			out = append(out, unhex(data[i+1])<<4|unhex(data[i+2]))
			i += 2
			continue
		}
		if data[i] == '+' {
			out = append(out, ' ')
			continue
		}
		out = append(out, data[i])
	}
	return out, from
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func unhex(c byte) byte {
	switch {
	case c >= 'a':
		return c - 'a' + 10
	case c >= 'A':
		return c - 'A' + 10
	}
	return c - '0'
}

// moveInfo is what a takeover moves, and what the scan of the host says about its files.
type moveInfo struct {
	values   map[string]string // the moved values by name
	compose  map[string]bool   // the files the scan names as Compose files, also by include
	hostOnly []string          // Compose files of the host that this takeover leaves there
}

// movedRecords returns moved_secrets of the stack after the takeover: a file taken over again
// keeps the names moved before and gets the new ones; every name stays as long as the .env of
// the repository holds it, so that a file read later cannot pass it into a container. written
// is the .env this commit writes, nil if it writes none; head reads the one there is.
func (r *Registry) movedRecords(ctx context.Context, before map[string][]string, res AdoptResult, written []byte, head func() ([]byte, error)) (map[string][]string, error) {
	next := map[string][]string{}
	for p, list := range before {
		next[p] = slices.Clone(list)
	}
	for _, m := range res.Moved {
		if !slices.Contains(next[m.Path], m.Name) {
			next[m.Path] = append(next[m.Path], m.Name)
		}
	}
	if len(next) == 0 {
		return next, nil
	}
	env := written
	if env == nil {
		var err error
		if env, err = head(); err != nil {
			return nil, err
		}
	}
	var held map[string]string
	if env != nil {
		if r.o.Adopt.EnvValues == nil {
			return next, nil // cannot read it: keep every name
		}
		var err error
		if held, err = r.o.Adopt.EnvValues(ctx, env); err != nil {
			return next, nil // cannot read it: keep every name
		}
	}
	for p, list := range next {
		list = slices.DeleteFunc(list, func(n string) bool { _, ok := held[n]; return !ok })
		slices.Sort(list)
		next[p] = list
	}
	return next, nil
}

// sameRecords reports whether two records of moved_secrets name the same, an empty list as none.
func sameRecords(a, b map[string][]string) bool {
	for _, m := range []map[string][]string{a, b} {
		for p := range m {
			x, y := slices.Sorted(slices.Values(a[p])), slices.Sorted(slices.Values(b[p]))
			if !slices.Equal(x, y) {
				return false
			}
		}
	}
	return true
}

// checkRepoFiles looks at the files of the stack in the repository that this takeover leaves as
// they are, by their path in the repository under base: none may hold a moved value readable;
// none that is a Compose file, by its name, its content or the scan (compose, by the path in
// the stack), may refer to a moved name already or read the .env.
func checkRepoFiles(base string, files map[string][]byte, moved []MovedSecret, values map[string]string, compose map[string]bool) error {
	for _, full := range slices.Sorted(maps.Keys(files)) {
		p, b := strings.TrimPrefix(full, base), files[full]
		for _, n := range slices.Sorted(maps.Keys(values)) {
			if line := readable(b, values[n]); line > 0 {
				return &MoveError{Path: p, Line: line, Name: n, Why: MoveElsewhere}
			}
		}
		if !compose[p] && !(yamlName(p) && secretmove.IsCompose(b)) {
			continue
		}
		if secretmove.ReadsEnv(b) {
			return &MoveError{Path: p, Name: moved[0].Name, Why: MoveEnvFile}
		}
		for _, m := range moved {
			if secretmove.Uses(b, m.Name) {
				return &MoveError{Path: p, Name: m.Name, Why: MoveUsed}
			}
		}
	}
	return nil
}

// yamlName reports whether p is named like a YAML file: Compose reads others with include and
// extends too.
func yamlName(p string) bool {
	b := strings.ToLower(p)
	return strings.HasSuffix(b, ".yaml") || strings.HasSuffix(b, ".yml")
}

// movedEnv returns the .env of the stack with the moved values; cur is the .env as it goes into
// the repository, encrypted, or nil if there is none.
func (r *Registry) movedEnv(ctx context.Context, cur []byte, values map[string]string, moved []MovedSecret) ([]byte, error) {
	pathOf := func(name string) string {
		if i := slices.IndexFunc(moved, func(m MovedSecret) bool { return m.Name == name }); i >= 0 {
			return moved[i].Path
		}
		return envName // a value moved before, carried over
	}
	if r.o.Adopt.AddToEnv == nil {
		return nil, &MoveError{Path: envName, Why: MoveNoKey}
	}
	out, err := r.o.Adopt.AddToEnv(ctx, cur, values)
	var taken *secrets.NameTakenError
	var le *secrets.LineError
	switch {
	case errors.As(err, &le):
		return nil, &EnvLineError{Path: envName, Line: le.Line, Reason: le.Reason}
	case errors.As(err, &taken):
		return nil, &MoveError{Path: pathOf(taken.Name), Name: taken.Name, Why: MoveTaken, Free: taken.Free}
	case errors.Is(err, secrets.ErrNotReady), errors.Is(err, secrets.ErrOff), errors.Is(err, secrets.ErrNoKey):
		return nil, &MoveError{Path: envName, Why: MoveNoKey}
	case errors.Is(err, secrets.ErrValue):
		return nil, &MoveError{Path: envName, Why: MoveNoSpot}
	case err != nil:
		return nil, err
	}
	return out, nil
}

// offerMoves turns the findings into answers: which value can go into the .env, and its name.
// A name that rosdock moved from the file before is proposed again.
func offerMoves(found []leaks.Leak, files map[string]adoptFile, offered map[string]protocol.StackFile, before func(path string) []string) []AdoptLeak {
	out := make([]AdoptLeak, 0, len(found))
	readsEnv := false
	for p, f := range files {
		readsEnv = readsEnv || offered[p].Kind == protocol.FileCompose && secretmove.ReadsEnv(f.data)
	}
	for _, l := range found {
		a := AdoptLeak{Leak: l}
		if f, ok := files[l.Path]; ok && !readsEnv && l.Rule != leaks.RuleUnchecked && MoveTarget(offered[l.Path]) {
			if s, err := secretmove.Find(f.data, l.Line); err == nil {
				a.Movable, a.Name, a.OnDeploy = true, s.Name, OnDeploy(offered[l.Path])
				if old := before(l.Path); len(old) == 1 {
					a.Name = old[0]
				}
			}
		}
		out = append(out, a)
	}
	return out
}

// movedBefore returns what the file of the host names as moved out of the files of a stack:
// path → names. A file that cannot be read names nothing; writing it fails later.
func movedBefore(own string, agentFile []byte, host, stack string) map[string][]string {
	if agentFile == nil {
		return nil
	}
	c, err := rosdockyml.FromFiles(map[string]string{own: string(agentFile)})
	if err != nil {
		return nil
	}
	return c.MovedOfStack(host, stack)
}

// carryMoved returns the values of keep in the .env of the repository that the .env of the
// host lacks.
func (r *Registry) carryMoved(ctx context.Context, repoEnv, hostEnv []byte, keep []string) (map[string]string, error) {
	if r.o.Adopt.EnvValues == nil {
		return nil, &MoveError{Path: envName, Why: MoveNoKey}
	}
	// A line that cannot be read, such as in a .env encrypted by hand, is named with its number.
	var le *secrets.LineError
	old, err := r.o.Adopt.EnvValues(ctx, repoEnv)
	if errors.As(err, &le) {
		return nil, &EnvLineError{Path: envName, Line: le.Line, Reason: le.Reason}
	}
	if err != nil {
		return nil, fmt.Errorf("read the .env of the repository: %w", err)
	}
	cur, err := r.o.Adopt.EnvValues(ctx, hostEnv)
	if errors.As(err, &le) {
		return nil, &EnvLineError{Path: envName, Line: le.Line, Reason: le.Reason}
	}
	if err != nil {
		return nil, fmt.Errorf("read the .env of the host: %w", err)
	}
	out := map[string]string{}
	for _, n := range keep {
		_, there := cur[n]
		v, ok := old[n]
		switch {
		case !ok || there:
		case !secretmove.Movable(v):
			// Changed by hand, perhaps with quotes: written back plain it would read otherwise.
			return nil, &MoveError{Path: envName, Name: n, Why: MoveCarry}
		default:
			out[n] = v
		}
	}
	return out, nil
}
