package buildbase

import (
	"errors"
	"regexp"
	"strings"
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
type stage struct{ from, name string }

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

// heredoc is a word that starts a block of lines that are no instructions (RUN <<EOF).
var heredoc = regexp.MustCompile(`^\d*<<(-?)["']?([^<"'\s]+)["']?$`)

// ParseDockerfile reads the stages of a Dockerfile.
func ParseDockerfile(text string) (*Dockerfile, error) {
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n"), "\n")
	out, escape := &Dockerfile{}, escapeOf(lines)
	for i := 0; i < len(lines); {
		var b strings.Builder
		for more := true; more && i < len(lines); i++ {
			l := strings.TrimSpace(lines[i])
			if l == "" || strings.HasPrefix(l, "#") { // also between continued lines
				continue
			}
			l, more = strings.CutSuffix(l, escape)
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
			}
			out.stages = append(out.stages, st)
		case "RUN", "COPY", "ADD":
			// Words as Docker reads them for a heredoc, with their quotes: "a <<EOF b" and
			// "<<EOF" start nothing, <<"EOF" does.
			for _, w := range rawWords(cmd) {
				m := heredoc.FindStringSubmatch(w)
				if m == nil {
					continue
				}
				for {
					if i >= len(lines) {
						return nil, errDockerfile // Docker refuses it as well
					}
					l := lines[i]
					if i++; m[1] == "-" {
						l = strings.TrimLeft(l, "\t")
					}
					if l == m[2] {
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

// rawWords splits s at blanks outside quotes and keeps the quotes in the words. With a quote
// that does not end, the words are those of strings.Fields.
func rawWords(s string) []string {
	var out []string
	start, quote := -1, rune(0)
	for i, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == ' ' || r == '\t':
			if start >= 0 {
				out, start = append(out, s[start:i]), -1
			}
			continue
		case r == '"' || r == '\'':
			quote = r
		}
		if start < 0 {
			start = i
		}
	}
	if quote != 0 {
		return strings.Fields(s)
	}
	if start >= 0 {
		out = append(out, s[start:])
	}
	return out
}

// Base returns the image that the stage target ("" for the last one) builds on, following the
// names of earlier stages. given are the arguments of the Compose file.
func (d *Dockerfile) Base(given map[string]value, target string) (image, reason string) {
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
			return "", ReasonDockerfile
		}
	}
	for {
		from, ok := expand(d.stages[at].from, vars, &budget)
		if !ok || from == "" {
			return "", ReasonVariable
		}
		if next := d.find(strings.ToLower(from), at); next >= 0 {
			at = next // always an earlier one, so this ends
			continue
		}
		if strings.EqualFold(from, "scratch") {
			return "", ReasonScratch
		}
		return from, ""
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
