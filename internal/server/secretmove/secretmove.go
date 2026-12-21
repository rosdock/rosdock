// Package secretmove finds a password that gitleaks named by its line in a Compose file and
// puts ${NAME} in its place (architecture D-163). It reads and changes text only: the value
// goes into the encrypted .env of the stack elsewhere.
package secretmove

import (
	"bytes"
	"errors"
	"path"
	"regexp"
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
	return ok && same(a, b, values)
}

func one(data []byte) (*yaml.Node, bool) {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if dec.Decode(&doc) != nil {
		return nil, false
	}
	var more yaml.Node
	return &doc, dec.Decode(&more) != nil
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

// ReadsEnv reports whether a service of the Compose file reads the .env next to it with env_file:
// a value moved there would go into its container too. A file that cannot be read counts as yes.
func ReadsEnv(data []byte) bool {
	doc, ok := one(data)
	if !ok || len(doc.Content) != 1 {
		return true
	}
	services := lookup(doc.Content[0], "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return false
	}
	for i := 1; i < len(services.Content); i += 2 {
		ef := lookup(services.Content[i], "env_file")
		if ef == nil {
			continue
		}
		list := []*yaml.Node{ef}
		if ef.Kind == yaml.SequenceNode {
			list = ef.Content
		}
		for _, e := range list {
			if e.Kind == yaml.MappingNode {
				e = lookup(e, "path")
			}
			if e == nil || e.Kind != yaml.ScalarNode || path.Clean(strings.ReplaceAll(e.Value, "\\", "/")) == ".env" || strings.Contains(e.Value, "$") {
				return true
			}
		}
	}
	return false
}

func lookup(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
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
