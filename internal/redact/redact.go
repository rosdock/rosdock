// Package redact hides values in what rosdock reads from Docker (prompt 6.18, D-71): every
// value of an environment variable except the fixed names of nginx-proxy, and values of
// labels, options and arguments whose name matches a pattern. Passwords in URLs are always
// hidden. The agent applies it before anything leaves the host; the server applies it to its
// own host. Only a reveal job returns a hidden value (architecture 5.12).
//
// Hiding too much is harmless, a click reveals the value; hiding too little is not. Where a
// form is unclear, the rules therefore hide.
package redact

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Mask replaces every hidden value.
const Mask = "***"

// Builtin are the patterns of prompt 6.18. They cannot be removed; redact_patterns in
// _rosdock.yml only adds to them.
var Builtin = []string{"*password*", "*secret*", "*token*", "*key*", "*auth*users*"}

// PlainEnv are the environment variables of nginx-proxy that stay visible (prompt 6.15).
// They hold host names and ports, never a secret.
var PlainEnv = []string{"VIRTUAL_HOST", "VIRTUAL_PORT", "VIRTUAL_PATH", "LETSENCRYPT_HOST"}

// Limits of redact_patterns.
const (
	MaxPatterns      = 64
	MaxPatternLength = 128
)

var patternForm = regexp.MustCompile(`^[A-Za-z0-9_.*-]+$`)

// ErrPattern is a pattern that cannot be used.
var ErrPattern = errors.New("redact: invalid pattern")

// CheckPattern checks one entry of redact_patterns: letters, digits, "_", ".", "-" and "*"
// as wildcard, at least one character that is not "*".
func CheckPattern(p string) error {
	if len(p) == 0 || len(p) > MaxPatternLength || !patternForm.MatchString(p) || strings.Trim(p, "*") == "" {
		return fmt.Errorf("%w: %q (allowed: letters, digits, _ . - and * as wildcard, at most %d characters)", ErrPattern, p, MaxPatternLength)
	}
	return nil
}

// Rules are the compiled patterns: the built-in ones and the additions.
type Rules struct {
	patterns [][]string // each pattern split at "*", lower case
	extra    []string
}

// New compiles the built-in patterns and extra, the additions from redact_patterns.
func New(extra []string) (*Rules, error) {
	if len(extra) > MaxPatterns {
		return nil, fmt.Errorf("%w: at most %d patterns", ErrPattern, MaxPatterns)
	}
	r := &Rules{}
	for _, p := range Builtin {
		r.add(p)
	}
	for _, p := range extra {
		if err := CheckPattern(p); err != nil {
			return nil, err
		}
		r.add(p)
		r.extra = append(r.extra, p)
	}
	return r, nil
}

// Default are the built-in patterns alone.
func Default() *Rules {
	r, _ := New(nil)
	return r
}

// Extra returns the additions the rules were made with.
func (r *Rules) Extra() []string {
	return append([]string(nil), r.extra...)
}

func (r *Rules) add(p string) {
	r.patterns = append(r.patterns, strings.Split(strings.ToLower(p), "*"))
}

// Name reports whether a value with this name is hidden: the name matches a pattern,
// regardless of case.
func (r *Rules) Name(name string) bool {
	n := strings.ToLower(name)
	for _, parts := range r.patterns {
		if glob(parts, n) {
			return true
		}
	}
	return false
}

// glob matches s against a pattern split at "*". It runs in linear time: every part after
// the first is taken at its first occurrence, which is enough for a pattern with "*" only.
func glob(parts []string, s string) bool {
	if len(parts) == 1 {
		return parts[0] == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return len(s) >= len(last) && strings.HasSuffix(s, last)
}

// Env hides the value of one entry of a container's Env, "NAME=value". Names stay
// visible, as the keys of labels do: a reveal finds the entry by its name. An entry without
// "=" has no value.
func (r *Rules) Env(entry string) string {
	name, _, ok := strings.Cut(entry, "=")
	if !ok || plainEnv(name) {
		return entry
	}
	return name + "=" + Mask
}

func plainEnv(name string) bool {
	for _, p := range PlainEnv {
		if name == p {
			return true
		}
	}
	return false
}

// Label hides the value of a label whose key matches a pattern, and passwords in URLs in
// any label.
func (r *Rules) Label(key, value string) string {
	if r.Name(key) {
		return Mask
	}
	return URLs(value)
}

// Option hides the value of a driver or log option whose key matches a pattern. Inside
// the value it hides, from the first "name=value" pair whose name matches, everything up to
// the end (as in the "o" option of a CIFS volume: a comma in the password must not show
// its rest), and passwords in URLs.
func (r *Rules) Option(key, value string) string {
	if r.Name(key) {
		return Mask
	}
	off := 0
	for _, p := range strings.SplitAfter(value, ",") {
		if name, _, ok := strings.Cut(p, "="); ok && r.Name(strings.TrimSpace(name)) {
			return pairName(value[:off]+name, value[off+len(name)+1:]) + "=" + Mask
		}
		off += len(p)
	}
	return URLs(value)
}

// userinfo finds the user part of URLs, up to the last "@" before the path, so that an
// unencoded "@" in a password does not end it early.
var userinfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s]*)@`)

// URLs hides the password of every URL in s (D-71: always, whatever the name): user:pw@
// becomes user:***@. A user part without ":" is hidden whole, because it is often a token
// (https://<token>@host).
func URLs(s string) string {
	if !strings.Contains(s, "://") {
		return s
	}
	return userinfo.ReplaceAllStringFunc(s, func(m string) string {
		sub := userinfo.FindStringSubmatch(m)
		user, _, hasPassword := strings.Cut(sub[2], ":")
		if hasPassword {
			return sub[1] + user + ":" + Mask + "@"
		}
		return sub[1] + Mask + "@"
	})
}

// pairName is what stays visible of a hidden pair "name=value". Its name may cut a URL: in
// https://token:abc=def@host the "=" lies in the password, and the "@" that ends it is in
// the hidden value, so URLs no longer finds it. Then everything after the last "://" of the
// name is hidden as well (issue #54). It is the user part only if, as for userinfo, neither
// "/" nor a blank lies between "://" and that "@"; otherwise the host stays visible
// (redis://db:6379?password=x).
func pairName(name, value string) string {
	if i := strings.LastIndex(name, "://"); i >= 0 && !strings.ContainsAny(name[i+3:], "/"+urlBlanks) {
		if at := strings.IndexAny(value, "/@"+urlBlanks); at >= 0 && value[at] == '@' {
			return URLs(name[:i+3]) + Mask
		}
	}
	return URLs(name)
}

// urlBlanks end a URL, as \s in userinfo does.
const urlBlanks = " \t\n\f\r"

// Args hides values in a container's Cmd, Entrypoint or Healthcheck test (D-71). Every
// element is checked as a whole (--name=value, -name=value, name=value; the value may hold
// blanks, because an element is one argument) and inside, as for a shell command such as
// sh -c "…", in the same forms and as --name value, -name value and "Name: value". A flag
// whose value is the next element hides that whole element. The result has as many
// elements as args, so that a reveal can name an element by its index.
func (r *Rules) Args(args []string) []string {
	if args == nil {
		return nil
	}
	out := make([]string, len(args))
	hideNext := false
	for i, a := range args {
		if hideNext {
			// A hidden flag after a hidden flag: its own value follows.
			out[i], hideNext = Mask, r.flag(a)
			continue
		}
		if name, value, ok := strings.Cut(a, "="); ok && !strings.ContainsAny(name, " \t\n\r") {
			if bare := strings.TrimLeft(unquote(name), "-"); bare != "" && r.Name(bare) {
				out[i] = pairName(name, value) + "=" + Mask
				continue
			}
		}
		out[i], hideNext = r.Text(a)
	}
	return out
}

var (
	bearer        = regexp.MustCompile(`(?i)\b(bearer\s+)[^\s'"]+`)
	authorization = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*)[^'"\r\n]+`)
)

// Text hides values inside one string of shell words. It reports whether the string ends
// with a flag whose value follows outside it.
func (r *Rules) Text(s string) (string, bool) {
	return r.text(s, 0)
}

// maxDepth bounds quotes inside quotes; deeper content is hidden whole.
const maxDepth = 8

const blanks = " \t\n\r"

func (r *Rules) text(s string, depth int) (string, bool) {
	// Passwords in URLs are hidden per word after its pairs, never before: hiding them first
	// could take the "=" of a pair with it (KEY://=value would become KEY://***@…, issue #54).
	// The URL rule never crosses a blank, so every URL it finds lies inside one word.
	//
	// The regular expressions run only where their keyword occurs, which keeps the common
	// case fast; each keyword is checked on its own.
	if lower := strings.ToLower(s); strings.Contains(lower, "authorization") || strings.Contains(lower, "bearer") {
		s = authorization.ReplaceAllString(s, "${1}"+Mask)
		s = bearer.ReplaceAllString(s, "${1}"+Mask)
	}
	words := split(s)
	if len(words) == 0 {
		return s, false
	}
	var b strings.Builder
	pos := 0
	hideNext := false
	for _, w := range words {
		b.WriteString(s[pos:w.start])
		word := s[w.start:w.end]
		pos = w.end
		if hideNext {
			b.WriteString(Mask)
			hideNext = r.flag(word)
			continue
		}
		masked, flag := r.word(word, depth)
		b.WriteString(URLs(masked))
		hideNext = flag
	}
	b.WriteString(s[pos:])
	return b.String(), hideNext
}

// word hides the value of one shell word: --name=value, -name=value, name=value or
// "Name: value". It reports whether the word is a flag (--name, -name, "Name:") whose
// value is the next word. Quoted parts of a word may hold a shell command of their own
// (sh -c "su -c '…'"); they are checked as well.
func (r *Rules) word(w string, depth int) (string, bool) {
	if name, _, ok := strings.Cut(w, "="); ok && !strings.ContainsAny(name, blanks) {
		return r.pair(w, 0, depth), false
	}
	if r.flag(w) {
		return w, true
	}
	// A header or a YAML-like pair: "X-Token: value". Not a URL (scheme://).
	if name, value, ok := strings.Cut(w, ":"); ok && !strings.HasPrefix(value, "//") && !strings.ContainsAny(name, blanks) {
		if bare := strings.TrimLeft(unquote(name), "-"); bare != "" && r.Name(bare) {
			if strings.Trim(value, "\"' ") == "" {
				return w, true
			}
			return name + ": " + Mask + w[len(strings.TrimRight(w, "\"'")):], false
		}
	}
	return r.quoted(w, depth), false
}

// pair hides the value of the pair that starts at w[start:] (name=value, the name without
// blanks). The value may be a pair of its own: --env=DB_PASSWORD=x. What stays visible is w up
// to the hidden "=", through pairName, so that an "=" in the password of a URL anywhere
// before it hides the user part as well (A://=:token=x@h, issue #54).
func (r *Rules) pair(w string, start, depth int) string {
	name, value, _ := strings.Cut(w[start:], "=")
	if bare := strings.TrimLeft(unquote(name), "-"); bare != "" && r.Name(bare) {
		return pairName(w[:start+len(name)], value) + "=" + Mask
	}
	// Not if a quote opens in the name: the value alone would lose it.
	if inner, _, ok := strings.Cut(value, "="); ok && depth < maxDepth && !strings.ContainsAny(inner, blanks) &&
		!strings.ContainsAny(name, `"'`) {
		return r.pair(w, start+len(name)+1, depth+1)
	}
	return w[:start] + r.quoted(w[start:], depth)
}

// quoted checks the quoted parts of a word as shell text of their own. A quote without its
// end runs to the end of the word.
func (r *Rules) quoted(w string, depth int) string {
	if !strings.ContainsAny(w, "\"'") {
		return w
	}
	if depth >= maxDepth {
		return Mask
	}
	var b strings.Builder
	for len(w) > 0 {
		i := strings.IndexAny(w, "\"'")
		if i < 0 {
			b.WriteString(w)
			break
		}
		b.WriteString(w[:i+1])
		q := w[i]
		rest := w[i+1:]
		j := strings.IndexByte(rest, q)
		inner, closing := rest, ""
		if j >= 0 {
			inner, closing = rest[:j], rest[j:j+1]
			w = rest[j+1:]
		} else {
			w = ""
		}
		masked, _ := r.text(inner, depth+1)
		b.WriteString(masked + closing)
	}
	return b.String()
}

// flag reports whether w is a flag --name or -name without "=" whose name is hidden. A
// word that is no flag (a name such as "api_key" alone, or a path) has nothing to hide.
func (r *Rules) flag(w string) bool {
	u := unquote(w)
	if !strings.HasPrefix(u, "-") || strings.ContainsAny(u, "="+blanks) {
		return false
	}
	bare := strings.TrimLeft(u, "-")
	return bare != "" && r.Name(bare)
}

func unquote(s string) string {
	return strings.Trim(s, `"'`)
}

type span struct{ start, end int }

// split cuts s into shell words at blanks outside quotes. It does not need to be exact: a
// word too long hides more, never less, because the whole value after "=" is hidden. It
// does not cut at ; & or |, so that such a character in a value hides the rest as well.
func split(s string) []span {
	var out []span
	start := -1
	var quote rune
	for i, c := range s {
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
			if start < 0 {
				start = i
			}
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if start >= 0 {
				out = append(out, span{start, i})
				start = -1
			}
		default:
			if start < 0 {
				start = i
			}
		}
	}
	if start >= 0 {
		out = append(out, span{start, len(s)})
	}
	return out
}

// Cut shortens s to at most n bytes at a rune boundary.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
