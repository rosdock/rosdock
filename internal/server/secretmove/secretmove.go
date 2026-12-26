// Package secretmove finds a password that gitleaks named by its line in a Compose file and
// puts ${NAME} in its place (architecture D-163). It reads and changes text only: the value
// goes into the encrypted .env of the stack elsewhere.
package secretmove

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Spot is where a value stands in a file: bytes Start to End. Name is the name proposed for it.
type Spot struct {
	Start, End int
	Name       string
}

// MaxName is the longest name rosdock proposes or takes.
const MaxName = 64

var (
	validName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// address finds the password in scheme://user:password@host.
	address = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://[^:/@\s]*:([^@/\s]+)@`)
	notName = regexp.MustCompile(`[^A-Z0-9_]+`)
)

// ValidName reports whether name can stand in ${NAME} and in a .env file. Names that sops, Compose
// or Docker read themselves are refused, and those that the shell running Compose sets: there the
// environment wins over the .env.
func ValidName(name string) bool {
	l := strings.ToLower(name)
	for _, p := range []string{"sops_", "compose_", "docker_"} {
		if strings.HasPrefix(l, p) {
			return false
		}
	}
	return len(name) <= MaxName && validName.MatchString(name) && !strings.HasSuffix(l, "unencrypted") && !shellNames[strings.ToUpper(name)]
}

// shellNames are set by the shell that runs Compose.
var shellNames = map[string]bool{"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "HOSTNAME": true, "SHELL": true, "PWD": true, "OLDPWD": true}

// ErrNoSpot: the line holds no single value that can be moved.
var ErrNoSpot = errors.New("secretmove: no single value on this line")

// candidate is a value on the line and the name it suggests.
type candidate struct {
	value, name string
	item        bool // a list item NAME=value: the value is the part after "="
}

// Find returns the value on line (counted from 1) of a Compose file: the value of a key, the part
// after "=" of a list item NAME=value, or the password of an address in either. It refuses when
// the line has not exactly one value, or when the value is not found exactly once in the text of
// the line as it is (quoted with escapes, over several lines, with a $ that Compose would read).
func Find(data []byte, line int) (Spot, error) {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil {
		return Spot{}, ErrNoSpot
	}
	var more yaml.Node
	if dec.Decode(&more) == nil { // more than one document
		return Spot{}, ErrNoSpot
	}
	var found []candidate
	values := 0
	walk(&doc, func(key string, n *yaml.Node) {
		if n.Line != line {
			return
		}
		values++
		// Only a text: a number, a bool or null would become a text in ${NAME}.
		if n.ShortTag() != "!!str" || n.Style&yaml.TaggedStyle != 0 {
			return
		}
		if key != "" {
			found = append(found, candidate{value: n.Value, name: key})
			return
		}
		if k, _, ok := strings.Cut(n.Value, "="); ok && validName.MatchString(k) {
			found = append(found, candidate{value: n.Value, name: k, item: true}) // the part after "=" counts
		}
	})
	if values != 1 || len(found) != 1 {
		return Spot{}, ErrNoSpot
	}
	c := found[0]
	start, ok := lineStart(data, line)
	if !ok {
		return Spot{}, ErrNoSpot
	}
	text := lineText(data, start)
	at := strings.Index(text, c.value)
	if at < 0 || strings.Count(text, c.value) != 1 {
		return Spot{}, ErrNoSpot
	}
	value := c.value
	if c.item {
		k, v, _ := strings.Cut(value, "=")
		at, value = at+len(k)+1, v
	}
	name := c.name
	if m := address.FindStringSubmatchIndex(value); m != nil {
		at, value, name = at+m[2], value[m[2]:m[3]], name+"_PASSWORD"
	}
	if !Movable(value) || strings.Count(text, value) != 1 || at > 0 && text[at-1] == '$' {
		return Spot{}, ErrNoSpot
	}
	s := Spot{Start: start + at, End: start + at + len(value), Name: Propose(name)}
	// The file with ${NAME} in its place must mean the same, such as in a flow mapping {PW: x}.
	if out, err := Replace(data, s, s.Name); err != nil || !SameMeaning(data, out, map[string]string{s.Name: value}) {
		return Spot{}, ErrNoSpot
	}
	return s, nil
}

// Movable reports whether a value can go into a .env file and back without change: printable
// ASCII without quotes, spaces, $, \ and #.
func Movable(v string) bool {
	if v == "" || len(v) > 4096 || strings.ContainsAny(v, "$\"'`\\#") {
		return false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < 0x21 || v[i] > 0x7e {
			return false
		}
	}
	return true
}

// SameMeaning reports whether replaced, with values filled in, reads as the same YAML as orig: the
// same nodes, tags, styles, anchors and keys, and every text the same once the values are in.
func SameMeaning(orig, replaced []byte, values map[string]string) bool {
	a, ok := one(orig)
	if !ok {
		return false
	}
	b, ok := one(replaced)
	if !ok || !same(a, b, values) {
		return false
	}
	// ${NAME} must stand in a value, not in a comment that held the same text: a value that
	// filling it in changes ($${NAME} is a literal text for Compose).
	for n, v := range values {
		one := map[string]string{n: v}
		in := false
		visit(b, func(s *yaml.Node) { in = in || string(Insert([]byte(s.Value), one)) != s.Value })
		if !in {
			return false
		}
	}
	return true
}

// visit calls fn for every scalar of n.
func visit(n *yaml.Node, fn func(*yaml.Node)) {
	if n.Kind == yaml.ScalarNode {
		fn(n)
	}
	for _, c := range n.Content {
		visit(c, fn)
	}
}

func one(data []byte) (*yaml.Node, bool) {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if dec.Decode(&doc) != nil {
		return nil, false
	}
	var more yaml.Node
	return &doc, errors.Is(dec.Decode(&more), io.EOF)
}

func same(a, b *yaml.Node, values map[string]string) bool {
	if a.Kind != b.Kind || a.Style != b.Style || a.Anchor != b.Anchor || a.ShortTag() != b.ShortTag() || len(a.Content) != len(b.Content) {
		return false
	}
	switch a.Kind {
	case yaml.ScalarNode:
		return string(Insert([]byte(b.Value), values)) == a.Value
	case yaml.AliasNode:
		return a.Value == b.Value
	}
	for i := range a.Content {
		if !same(a.Content[i], b.Content[i], values) {
			return false
		}
	}
	return true
}

// ReadsEnv reports whether a service of the Compose file may read the .env next to it, with
// env_file or as a file of secrets, configs or volumes: a value moved there would go into its
// container too. Merge keys and aliases count as written out. Any value that names a file .env,
// in any folder and any case, counts as yes, and so does a file that cannot be read.
func ReadsEnv(data []byte) bool {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return !errors.Is(err, io.EOF) // an empty file reads nothing
	}
	var more any
	if !errors.Is(dec.Decode(&more), io.EOF) {
		return true
	}
	if namesEnv(doc, 0) {
		return true
	}
	// Keys that are no text hide what Compose may read: count them as yes. A list or a single
	// value at the top is no Compose file.
	top, ok := doc.(map[string]any)
	if !ok {
		_, odd := doc.(map[any]any)
		return odd
	}
	for _, kind := range []string{"secrets", "configs"} {
		if m, _ := top[kind].(map[string]any); m != nil {
			for _, item := range m {
				if f, _ := item.(map[string]any); f != nil && strings.Contains(fmt.Sprint(f["file"]), "$") {
					return true
				}
			}
		} else if top[kind] != nil {
			return true
		}
	}
	services, ok := top["services"].(map[string]any)
	if !ok {
		return top["services"] != nil
	}
	for _, svc := range services {
		m, ok := svc.(map[string]any)
		if !ok {
			if svc != nil {
				return true
			}
			continue
		}
		if lf, ok := m["label_file"]; ok && strings.Contains(fmt.Sprint(lf), "$") {
			return true
		}
		ef, ok := m["env_file"]
		if !ok || ef == nil {
			continue
		}
		list, ok := ef.([]any)
		if !ok {
			list = []any{ef}
		}
		for _, e := range list {
			if pm, ok := e.(map[string]any); ok {
				e = pm["path"]
			}
			if s, ok := e.(string); !ok || strings.Contains(s, "$") {
				return true
			}
		}
	}
	return false
}

// IsCompose reports whether data reads like a Compose file: a mapping with services, include,
// secrets, configs, volumes or networks at the top. A file that cannot be read counts as one. Of
// a file of several documents, which Compose merges, one such document is enough.
func IsCompose(data []byte) bool {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for n := 0; ; n++ {
		var doc any
		if err := dec.Decode(&doc); err != nil {
			return !errors.Is(err, io.EOF)
		}
		if n >= maxDocs || composeDoc(doc) {
			return true
		}
	}
}

// maxDocs bounds the documents of one file that IsCompose reads; more count as a Compose file.
const maxDocs = 100

// composeDoc reports whether one document reads like a Compose file.
func composeDoc(doc any) bool {
	switch top := doc.(type) {
	case map[string]any:
		for _, k := range []string{"services", "include", "secrets", "configs", "volumes", "networks"} {
			if _, ok := top[k]; ok {
				return true
			}
		}
		return false
	case map[any]any:
		return true
	}
	return false
}

// envRef matches a value that names a file .env: alone, after a folder, before a colon of a
// volume such as ./.env:/app/.env, as the default of a variable such as ${F:-./.env}, or right
// after a variable such as ${DIR}.env or $DIR.env, or right before one such as .env${X}: unset,
// the variable leaves .env.
var envRef = regexp.MustCompile(`(?i)(^|[/\\:{=+}-]|\$[A-Za-z_][A-Za-z0-9_]*)\.env($|[:/\\}$])`)

// namesEnv reports whether a text of v, other than a key, names a file .env.
func namesEnv(v any, depth int) bool {
	if depth > 100 {
		return true
	}
	switch x := v.(type) {
	case string:
		return envRef.MatchString(strings.TrimSpace(x))
	case map[string]any:
		for _, c := range x {
			if namesEnv(c, depth+1) {
				return true
			}
		}
	case map[any]any:
		for _, c := range x {
			if namesEnv(c, depth+1) {
				return true
			}
		}
	case []any:
		for _, c := range x {
			if namesEnv(c, depth+1) {
				return true
			}
		}
	}
	return false
}

// walk calls fn for every scalar that is a value: of a key (with the key), or a list item ("").
func walk(n *yaml.Node, fn func(key string, n *yaml.Node)) {
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			walk(c, fn)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if v.Kind == yaml.ScalarNode {
				fn(k.Value, v)
				continue
			}
			walk(v, fn)
		}
	case yaml.SequenceNode:
		for _, c := range n.Content {
			if c.Kind == yaml.ScalarNode {
				fn("", c)
				continue
			}
			walk(c, fn)
		}
	}
}

// lineStart returns the byte where line (from 1) begins.
func lineStart(data []byte, line int) (int, bool) {
	if line < 1 {
		return 0, false
	}
	at := 0
	for range line - 1 {
		i := bytes.IndexByte(data[at:], '\n')
		if i < 0 {
			return 0, false
		}
		at += i + 1
	}
	return at, true
}

// lineText returns the line that begins at start, without its line end.
func lineText(data []byte, start int) string {
	end := bytes.IndexByte(data[start:], '\n')
	if end < 0 {
		end = len(data) - start
	}
	return strings.TrimSuffix(string(data[start:start+end]), "\r")
}

// Propose turns a key into a name for ${NAME}: upper case, other characters as "_".
func Propose(key string) string {
	n := strings.Trim(notName.ReplaceAllString(strings.ToUpper(key), "_"), "_")
	if n == "" {
		n = "SECRET"
	}
	if n[0] >= '0' && n[0] <= '9' {
		n = "_" + n
	}
	if len(n) > MaxName {
		n = strings.TrimRight(n[:MaxName], "_")
	}
	if !ValidName(n) {
		return "SECRET"
	}
	return n
}

// Replace puts ${name} where the spot is.
func Replace(data []byte, s Spot, name string) ([]byte, error) {
	if !ValidName(name) || s.Start < 0 || s.End > len(data) || s.Start >= s.End {
		return nil, ErrNoSpot
	}
	out := make([]byte, 0, len(data)+len(name)+3)
	out = append(out, data[:s.Start]...)
	out = append(out, "${"+name+"}"...)
	return append(out, data[s.End:]...), nil
}

// Insert puts the values in place of ${NAME} as Compose would, for the names given: $$ stays
// as it is, other variables too. It is the way back of Replace.
func Insert(data []byte, values map[string]string) []byte {
	var out bytes.Buffer
	s := string(data)
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			out.WriteByte(s[i])
			continue
		}
		if strings.HasPrefix(s[i:], "$$") {
			out.WriteString("$$")
			i++
			continue
		}
		if rest, ok := strings.CutPrefix(s[i:], "${"); ok {
			if end := strings.IndexByte(rest, '}'); end >= 0 {
				if v, ok := values[rest[:end]]; ok {
					out.WriteString(v)
					i += 2 + end
					continue
				}
			}
		}
		out.WriteByte('$')
	}
	return out.Bytes()
}

// Uses reports whether data refers to the variable name as Compose reads it: $NAME, ${NAME} and
// ${NAME:-default} and the like; $$ is no reference. Moving a value under a name that is used
// already would change what that place gets.
func Uses(data []byte, name string) bool {
	s := string(data)
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			continue
		}
		if strings.HasPrefix(s[i:], "$$") {
			i++
			continue
		}
		rest := s[i+1:]
		braced := strings.HasPrefix(rest, "{")
		if braced {
			rest = rest[1:]
		}
		if !strings.HasPrefix(rest, name) {
			continue
		}
		after := rest[len(name):]
		if after == "" {
			return !braced
		}
		c := after[0]
		if braced && strings.IndexByte("}:-?+", c) >= 0 || !braced && !nameByte(c) {
			return true
		}
	}
	return false
}

func nameByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

// MaxRequired bounds the names Required returns: past it a stack has far more than one asks for.
const MaxRequired = 1000

// Required returns the variables that a Compose file reads without a default, sorted: $NAME,
// ${NAME}, ${NAME?error} and ${NAME:?error} in a value, in every document of the file. A name
// with a default or a replacement (${NAME:-x}, ${NAME-x}, ${NAME:+x}, ${NAME+x}) is not needed,
// nor any name inside them; $$ is no reference, and keys are not read, as Compose fills in only
// values. Names that a .env cannot set (ValidName) are left out: Compose or the shell sets them.
// A file that cannot be read gives what its readable documents name.
func Required(data []byte) []string {
	seen := map[string]bool{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for range maxDocs {
		var doc yaml.Node
		if dec.Decode(&doc) != nil {
			break
		}
		walk(&doc, func(_ string, n *yaml.Node) {
			for _, name := range requiredIn(n.Value) {
				if len(seen) < MaxRequired {
					seen[name] = true
				}
			}
		})
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// requiredIn returns the names one value reads without a default.
func requiredIn(s string) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] != '$' || i+1 == len(s) {
			continue
		}
		if s[i+1] == '$' {
			i++
			continue
		}
		if s[i+1] != '{' {
			j := i + 1
			for j < len(s) && nameByte(s[j]) && !(j == i+1 && s[j] >= '0' && s[j] <= '9') {
				j++
			}
			if name := s[i+1 : j]; name != "" && ValidName(name) {
				out = append(out, name)
			}
			i = j - 1
			continue
		}
		body := s[i+2:]
		j := 0
		for j < len(body) && nameByte(body[j]) {
			j++
		}
		name, after := body[:j], body[j:]
		need := strings.HasPrefix(after, "}") || strings.HasPrefix(after, "?") || strings.HasPrefix(after, ":?")
		if need && ValidName(name) {
			out = append(out, name)
		}
		// Past the closing brace, with the braces of variables inside it.
		depth, k := 1, 0
		for k = 0; k < len(after) && depth > 0; k++ {
			switch {
			case after[k] == '}':
				depth--
			case after[k] == '$' && k+1 < len(after) && after[k+1] == '{':
				depth++
				k++
			}
		}
		i += 2 + j + k - 1
	}
	return out
}
