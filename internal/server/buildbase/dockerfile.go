package buildbase

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Dockerfile is what rosdock reads of one: the arguments before the first stage and the stages.
// Nothing of it is ever built or run.
type Dockerfile struct {
	args   []arg
	stages []stage
}

// arg is an ARG before the first FROM, the only ones a FROM can use.
type arg struct {
	name, def string
	hasDef    bool
}

// stage is a FROM: the words as written and the name after AS, in lower case.
// stage is a FROM; label says that the stage sets LABEL rosdock.update.base itself.
type stage struct {
	from, name string
	label      bool
}

// labelBase is the label of a self-built image that names its base (package imageupd).
const labelBase = "rosdock.update.base"

// value is an argument of the build. known is false if only the host can tell it, such as a
// variable of the .env file.
type value struct {
	text  string
	known bool
}

// Bounds of what is read, so that no file costs much time or memory.
const (
	maxStages = 200 // stages of a Dockerfile
	maxArgs   = 200 // ARG before the first FROM, and arguments of a build in a Compose file
	// maxValue bounds the text of a variable once it is filled in: an image reference is at
	// most 512 characters (imageupd.MaxRefLen), and each ARG could double the text before it.
	maxValue = 512
	// maxWord bounds a word of FROM or ARG as it is written, and maxRefs the variables that
	// one answer fills in: a real Dockerfile needs few, and the answer is computed again for
	// each container on each look.
	maxWord = 2048
	maxRefs = 256
)

var errDockerfile = errors.New("buildbase: not a Dockerfile")

// heredoc is a word that starts a block of lines that are no instructions (RUN <<EOF), as
// BuildKit finds it: on the word with its quotes and escapes. heredocName reads the name.
var (
	heredoc     = regexp.MustCompile(`^\d*<<(-?)([^<]*)$`)
	heredocName = regexp.MustCompile(`^(?:([^\s"'\\$\x60]+)|"([^"\\$\x60]+)"|'([^']+)')$`)
	stageName   = regexp.MustCompile(`^[a-z][a-z0-9-_.]*$`) // as BuildKit allows it
)

// ParseDockerfile reads the stages of a Dockerfile.
func ParseDockerfile(text string) (*Dockerfile, error) {
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n"), "\n")
	out, escape := &Dockerfile{}, escapeOf(lines)
	for i := 0; i < len(lines); {
		var b strings.Builder
		for more, first := true, true; more && i < len(lines); i++ {
			l := lines[i]
			if t := strings.TrimSpace(l); t == "" || strings.HasPrefix(t, "#") { // also between continued lines
				continue
			}
			// As BuildKit: only the first line loses its leading space, and a line goes on only
			// when the escape is followed by nothing but spaces and tabs.
			if first {
				l, first = strings.TrimLeftFunc(l, unicode.IsSpace), false
			}
			if l, more = strings.CutSuffix(strings.TrimRight(l, " \t"), escape); !more {
				l = strings.TrimRightFunc(l, unicode.IsSpace)
			}
			b.WriteString(l)
		}
		cmd := b.String()
		words, err := split(cmd)
		if err != nil || len(words) == 0 {
			if instruction(cmd) == "FROM" || instruction(cmd) == "ARG" {
				return nil, errDockerfile
			}
			words = strings.Fields(cmd) // a quote within a shell command
		}
		switch instruction(cmd) {
		case "ARG":
			if len(out.stages) > 0 {
				continue
			}
			for _, w := range words[1:] {
				if len(out.args) >= maxArgs {
					return nil, errDockerfile
				}
				if len(w) > maxWord {
					return nil, errDockerfile
				}
				name, def, ok := strings.Cut(w, "=")
				out.args = append(out.args, arg{name, def, ok})
			}
		case "FROM":
			words = words[1:]
			for len(words) > 0 && strings.HasPrefix(words[0], "--") {
				words = words[1:]
			}
			if len(words) != 1 && (len(words) != 3 || !strings.EqualFold(words[1], "AS")) || len(out.stages) >= maxStages || len(words[0]) > maxWord {
				return nil, errDockerfile
			}
			st := stage{from: words[0]}
			if len(words) == 3 {
				st.name = strings.ToLower(words[2])
				if !stageName.MatchString(st.name) { // Docker refuses the file
					return nil, errDockerfile
				}
			}
			out.stages = append(out.stages, st)
		case "LABEL":
			// LABEL key=value ..., or LABEL key value when the first word has no "="; a quoted key is
			// the same key. An escaped key or one from a variable is not read: then the FROM of
			// the Dockerfile counts, which is the safe side.
			for j, w := range words[1:] {
				k, _, ok := strings.Cut(w, "=")
				if k == labelBase && (ok || j == 0) && len(out.stages) > 0 {
					out.stages[len(out.stages)-1].label = true
				}
				if !ok && j == 0 {
					break
				}
			}
		case "RUN", "COPY", "ADD", "ONBUILD":
			// Words as BuildKit reads them for a heredoc, with their quotes and escapes:
			// "a <<EOF b", "<<EOF" and a\ <<EOF start nothing, <<"EOF" does.
			raw, ok := rawWords(cmd)
			if instruction(cmd) == "ONBUILD" && (len(raw) < 2 || !slices.Contains([]string{"RUN", "COPY", "ADD"}, strings.ToUpper(raw[1]))) {
				continue
			}
			if !ok { // a quote that does not end: Docker reads no heredoc, rosdock does not guess
				if strings.Contains(cmd, "<<") {
					return nil, errDockerfile
				}
				continue
			}
			for _, w := range raw {
				m := heredoc.FindStringSubmatch(w)
				if m == nil || m[2] == "" {
					continue
				}
				n := heredocName.FindStringSubmatch(m[2])
				if n == nil { // a name such as E"F" or $X, which rosdock does not read
					return nil, errDockerfile
				}
				name := n[1] + n[2] + n[3]
				for {
					if i >= len(lines) {
						return nil, errDockerfile // Docker refuses it as well
					}
					l := lines[i]
					if i++; m[1] == "-" {
						l = strings.TrimLeft(l, "\t")
					}
					if l == name {
						break
					}
				}
			}
		}
	}
	if len(out.stages) == 0 {
		return nil, errDockerfile
	}
	return out, nil
}

// escapeOf returns the character that continues a line: \ or what "# escape=" at the top says.
func escapeOf(lines []string) string {
	for _, l := range lines {
		rest, ok := strings.CutPrefix(strings.TrimSpace(l), "#")
		name, val, eq := strings.Cut(rest, "=")
		if !ok || !eq {
			break
		}
		if strings.EqualFold(strings.TrimSpace(name), "escape") && strings.TrimSpace(val) == "`" {
			return "`"
		}
	}
	return `\`
}

func instruction(cmd string) string {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return ""
	}
	return strings.ToUpper(f[0])
}

// split takes words apart and the quotes off. A $ within single quotes stands for itself; such
// a word is rare enough to be refused.
func split(s string) ([]string, error) {
	var out []string
	var b strings.Builder
	quote, in := rune(0), false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == '\'' && r == '$':
			return nil, errDockerfile
		case quote != 0:
			b.WriteRune(r)
		case r == '"' || r == '\'':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				out = append(out, b.String())
				b.Reset()
				in = false
			}
		default:
			b.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, errDockerfile
	}
	if in {
		out = append(out, b.String())
	}
	return out, nil
}

// rawWords splits s into words as BuildKit does when it looks for a heredoc: at any space
// outside quotes, with the quotes and escapes kept in the words. A backslash escapes the next
// character outside single quotes, whatever "# escape=" says. ok is false when a quote or an
// escape does not end.
func rawWords(s string) (words []string, ok bool) {
	var b strings.Builder
	in, quote, esc := false, rune(0), false
	for _, r := range s {
		switch {
		case esc:
			esc = false
		case quote == '\'':
			if r == '\'' {
				quote = 0
			}
		case quote == '"':
			if r == '\\' {
				esc = true
			} else if r == '"' {
				quote = 0
			}
		case r == '\\':
			esc = true
		case r == '"' || r == '\'':
			quote = r
		case unicode.IsSpace(r):
			if in {
				words, in = append(words, b.String()), false
				b.Reset()
			}
			continue
		}
		b.WriteRune(r)
		in = true
	}
	if quote != 0 || esc {
		return words, false
	}
	if in {
		words = append(words, b.String())
	}
	return words, true
}

// Base returns the image that the stage target ("" for the last one) builds on, following the
// names of earlier stages. given are the arguments of the Compose file.
func (d *Dockerfile) Base(given map[string]value, target string) (image, reason string) {
	image, reason, _ = d.base(given, target)
	return image, reason
}

// base is Base, and whether a stage on the way sets LABEL rosdock.update.base: then the image
// carries that label as its own, not one inherited from the image it is built on.
func (d *Dockerfile) base(given map[string]value, target string) (image, reason string, label bool) {
	vars, budget := map[string]value{}, maxRefs
	for _, a := range d.args {
		if v, ok := given[a.name]; ok {
			vars[a.name] = v
			continue
		}
		if !a.hasDef {
			continue
		}
		text, ok := expand(a.def, vars, &budget)
		vars[a.name] = value{text, ok}
	}
	at := len(d.stages) - 1
	if target != "" {
		if at = d.find(strings.ToLower(target), len(d.stages)); at < 0 {
			return "", ReasonDockerfile, false
		}
	}
	for {
		label = label || d.stages[at].label
		from, ok := expand(d.stages[at].from, vars, &budget)
		if !ok || from == "" {
			return "", ReasonVariable, label
		}
		if next := d.find(strings.ToLower(from), at); next >= 0 {
			at = next // always an earlier one, so this ends
			continue
		}
		if strings.EqualFold(from, "scratch") {
			return "", ReasonScratch, label
		}
		return from, "", label
	}
}

// find returns the last stage before the stage end that has the name, or -1.
func (d *Dockerfile) find(name string, end int) int {
	for i := end - 1; i >= 0; i-- {
		if d.stages[i].name == name {
			return i
		}
	}
	return -1
}

var variable = regexp.MustCompile(`^(?:([A-Za-z_]\w*)|\{([A-Za-z_]\w*)(?:(:?[-+])([^{}]*))?\})`)

// expand fills in the variables of a word as Docker does. ok is false when one is not known,
// is written in a way rosdock does not read, makes the text longer than maxValue, or needs more
// variables than budget has left: then nobody guesses.
func expand(s string, vars map[string]value, budget *int) (out string, ok bool) {
	var b strings.Builder
	for {
		before, rest, found := strings.Cut(s, "$")
		if b.Len()+len(before) > maxValue {
			return "", false
		}
		b.WriteString(before)
		if !found {
			return b.String(), true
		}
		if *budget--; *budget < 0 {
			return "", false
		}
		m := variable.FindStringSubmatch(rest)
		if m == nil {
			return "", false
		}
		s = rest[len(m[0]):]
		v, set := vars[m[1]+m[2]]
		if set && !v.known {
			return "", false
		}
		has := set && (v.text != "" || !strings.HasPrefix(m[3], ":"))
		switch {
		case strings.HasSuffix(m[3], "-") && !has, strings.HasSuffix(m[3], "+") && has:
			word, ok := expand(m[4], vars, budget)
			if !ok || b.Len()+len(word) > maxValue {
				return "", false
			}
			b.WriteString(word)
		case strings.HasSuffix(m[3], "+"):
		case !set:
			return "", false
		default:
			if b.Len()+len(v.text) > maxValue {
				return "", false
			}
			b.WriteString(v.text)
		}
	}
}
