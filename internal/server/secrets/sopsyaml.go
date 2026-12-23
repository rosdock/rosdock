package secrets

import (
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/rosdock/rosdock/internal/yamlx"
)

// Files of the repository that belong to the encryption (prompt 6.1).
const (
	ConfigPath     = ".sops.yaml"
	AttributesPath = ".gitattributes"
)

// StrayConfig reports whether a file is a settings file of sops other than ConfigPath. sops takes
// the nearest .sops.yaml at or above the folder it runs in, so such a file replaces the one
// rosdock checks for whoever runs sops below it: it could leave values readable or add a key
// nobody accepted. sops 3.13 only warns about a .sops.yml; it is named too, to be safe. The case
// is ignored, as on the file systems of Windows and macOS.
func StrayConfig(p string) bool {
	base := path.Base(p)
	return p != ConfigPath && (strings.EqualFold(base, ".sops.yaml") || strings.EqualFold(base, ".sops.yml"))
}

// attributesLine makes git show changes of encrypted files decrypted, for whoever set up
// "git config diff.sopsdiffer.textconv" once.
const attributesLine = "*.env diff=sopsdiffer"

// pathRegex is the rule rosdock writes; it holds for every file MustEncrypt names, such as
// .env and .env.production, and for some more such as .env.example, which sops then leaves
// alone unless somebody encrypts one.
// The case is ignored, as MustEncrypt does: .ENV.Production is one too.
const pathRegex = `(?i)\.env(\.[^/]+)?$`

// oldPathRegexes are the rules rosdock wrote before: without .env.production and the like
// (D-165), and without the case ignored. RenderConfig puts pathRegex in their place.
var oldPathRegexes = []string{`\.env$`, `\.env(\.[^/]+)?$`}

// ErrConfig: .sops.yaml cannot be read.
var ErrConfig = errors.New("secrets: .sops.yaml is not valid")

var configLimits = yamlx.Limits{MaxBytes: 256 << 10, MaxDepth: 16, MaxNodes: 10_000}

// ruleKeys are the keys of a creation rule that rosdock understands. Every other one names a
// key outside of age (D-18) or a rule about which values stay readable: sops would follow it on
// somebody's computer and leave values of a .env file readable, and whether a path pattern
// holds for one cannot be told for paths that do not exist yet (D-154). Partly encrypted YAML
// (O-15) will need such rules; they come with it.
var ruleKeys = []string{"path_regex", "age"}

// plainTags are the only types a node of .sops.yaml may have.
var plainTags = []string{"!!str", "!!seq", "!!map", "!!int", "!!bool", "!!null", "!!float"}

// plain refuses what could make rosdock read .sops.yaml otherwise than sops does: an anchor, an
// alias, a merge key (<<), a tag such as !!binary or one of its own, and a key that is not plain
// text. A key "*name" that refers to an anchor called "path_regex" passes as path_regex for a
// look at the node, while sops resolves it to the value of the anchor, such as age or
// unencrypted_regex. A key with a tag of its own is no duplicate for the check of keys but is
// one for sops. The whole document counts, stores too, as an anchor may stand anywhere.
func plain(n *yaml.Node) bool {
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return false
	}
	if n.Kind != yaml.DocumentNode && !slices.Contains(plainTags, n.ShortTag()) {
		return false
	}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 && (c.Kind != yaml.ScalarNode || c.ShortTag() != "!!str") {
			return false
		}
		if !plain(c) {
			return false
		}
	}
	return true
}

// rules returns the creation rules of .sops.yaml and its document.
func rules(b []byte) (doc, list *yaml.Node, err error) {
	doc, err = yamlx.Parse(b, configLimits)
	if err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || !plain(doc) {
		return nil, nil, ErrConfig
	}
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		switch k, v := root.Content[i].Value, root.Content[i+1]; k {
		case "creation_rules":
			if v.Kind != yaml.SequenceNode {
				return nil, nil, ErrConfig
			}
			list = v
		case "stores":
		default:
			return nil, nil, ErrForeign
		}
	}
	if list == nil {
		return nil, nil, ErrConfig
	}
	for _, r := range list.Content {
		if r.Kind != yaml.MappingNode {
			return nil, nil, ErrConfig
		}
		for i := 0; i+1 < len(r.Content); i += 2 {
			if !slices.Contains(ruleKeys, r.Content[i].Value) {
				return nil, nil, ErrForeign
			}
			if r.Content[i].Value == "path_regex" && r.Content[i+1].Kind != yaml.ScalarNode {
				return nil, nil, ErrConfig
			}
		}
	}
	return doc, list, nil
}

func field(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// ParseConfig returns the recipients that .sops.yaml names, in any rule. Empty content names
// none.
func ParseConfig(b []byte) ([]string, error) {
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil, nil
	}
	_, list, err := rules(b)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range list.Content {
		a := field(r, "age")
		if a == nil {
			continue
		}
		values := []*yaml.Node{a}
		if a.Kind == yaml.SequenceNode {
			values = a.Content
		}
		for _, v := range values {
			if v.Kind != yaml.ScalarNode {
				return nil, ErrConfig
			}
			for _, s := range strings.Split(v.Value, ",") {
				if s = strings.TrimSpace(s); s != "" {
					out = append(out, s)
				}
			}
		}
	}
	return sortedSet(out), nil
}

const configHead = `Who can decrypt the .env files of this repository (age public keys, they are not secret).
rosdock writes this file. A change made elsewhere takes effect only after it is accepted in rosdock.
To edit a file on your own computer: sops edit <file>`

// RenderConfig writes the recipients into .sops.yaml. Rules that somebody added stay, with the
// same recipients; the old rule of rosdock gets the new pattern. A file rosdock does not
// understand is an error.
func RenderConfig(old []byte, recipients []string) ([]byte, error) {
	value := func() *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.FoldedStyle, Value: strings.Join(sortedSet(recipients), ",\n")}
	}
	str := func(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }
	own := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{str("path_regex"), str(pathRegex), str("age"), value()}}
	var doc, list *yaml.Node
	if len(strings.TrimSpace(string(old))) == 0 {
		list = &yaml.Node{Kind: yaml.SequenceNode}
		key := str("creation_rules")
		key.HeadComment = configHead
		doc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Content: []*yaml.Node{key, list}}}}
	} else {
		var err error
		if doc, list, err = rules(old); err != nil {
			return nil, err
		}
	}
	covered := false
	for _, r := range list.Content {
		if p := field(r, "path_regex"); p != nil && slices.Contains(oldPathRegexes, p.Value) {
			p.Value = pathRegex
		}
		if a := field(r, "age"); a != nil {
			*a = *value()
		} else {
			r.Content = append(r.Content, str("age"), value())
		}
		covered = covered || coversEnv(field(r, "path_regex"))
	}
	if !covered {
		list.Content = slices.Insert(list.Content, 0, own)
		list.Style = 0
	}
	return yaml.Dump(doc, yaml.WithIndent(2))
}

// OutdatedConfig reports whether .sops.yaml needs the rule of rosdock again although the
// recipients are the same: it still has the old one, or no rule holds for every file that must
// be encrypted.
func OutdatedConfig(b []byte) bool {
	if len(strings.TrimSpace(string(b))) == 0 {
		return true
	}
	_, list, err := rules(b)
	if err != nil {
		return false // ParseConfig says so
	}
	covered := false
	for _, r := range list.Content {
		p := field(r, "path_regex")
		if p != nil && slices.Contains(oldPathRegexes, p.Value) {
			return true
		}
		covered = covered || coversEnv(p)
	}
	return !covered
}

// coversEnv reports whether a rule holds for every file that must be encrypted.
func coversEnv(p *yaml.Node) bool {
	if p == nil || p.Value == "" {
		return true // sops then uses the rule for every file
	}
	re, err := regexp.Compile(p.Value)
	if err != nil {
		return false
	}
	for _, f := range coverSamples {
		if !re.MatchString(f) {
			return false
		}
	}
	return true
}

// coverSamples are paths that MustEncrypt names; a rule that holds for all of them counts as one
// for every such file.
var coverSamples = []string{
	".env", "_secrets.env", "nas.example.org/_secrets.env", "nas.example.org/shop/.env", "nas.example.org/shop/conf/db.env",
	".env.production", "nas.example.org/shop/.env.local", "nas.example.org/shop/conf/db.env.prod.local",
	"nas.example.org/shop/conf/DB.ENV", "nas.example.org/shop/.ENV.Production",
}

// RenderAttributes adds the line for readable differences to .gitattributes, if it is missing.
func RenderAttributes(old []byte) []byte {
	for line := range strings.Lines(string(old)) {
		if strings.TrimSpace(line) == attributesLine {
			return old
		}
	}
	s := string(old)
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return []byte(s + attributesLine + "\n")
}
