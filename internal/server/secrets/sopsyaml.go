package secrets

import (
	"errors"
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

// attributesLine makes git show changes of encrypted files decrypted, for whoever set up
// "git config diff.sopsdiffer.textconv" once.
const attributesLine = "*.env diff=sopsdiffer"

// pathRegex is the rule rosdock writes; it fits MustEncrypt.
const pathRegex = `\.env$`

// ErrConfig: .sops.yaml cannot be read.
var ErrConfig = errors.New("secrets: .sops.yaml is not valid")

var configLimits = yamlx.Limits{MaxBytes: 256 << 10, MaxDepth: 16, MaxNodes: 10_000}

// ruleKeys are the keys of a creation rule that rosdock understands. Every other one names a
// key outside of age (D-18).
var ruleKeys = append([]string{"path_regex", "age"}, partKeys...)

// partKeys say which values of a file stay readable. A rule with one must not hold for a .env
// file: sops would encrypt it on somebody's computer with values readable, and rosdock refuses
// such a file (D-154). For other files, such as YAML, they are allowed (O-15).
var partKeys = []string{"encrypted_regex", "unencrypted_regex", "encrypted_suffix", "unencrypted_suffix",
	"encrypted_comment_regex", "unencrypted_comment_regex", "mac_only_encrypted"}

// rules returns the creation rules of .sops.yaml and its document.
func rules(b []byte) (doc, list *yaml.Node, err error) {
	doc, err = yamlx.Parse(b, configLimits)
	if err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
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
			k := r.Content[i].Value
			if !slices.Contains(ruleKeys, k) || (slices.Contains(partKeys, k) && touchesEnv(field(r, "path_regex"))) {
				return nil, nil, ErrForeign
			}
		}
	}
	return doc, list, nil
}

// envExamples are paths of files that have to be encrypted.
var envExamples = []string{".env", "_secrets.env", "nas.example.org/_secrets.env", "nas.example.org/shop/.env", "nas.example.org/shop/conf/db.env"}

// touchesEnv reports whether a rule may hold for a file that has to be encrypted; a pattern
// that does not compile does as well.
func touchesEnv(p *yaml.Node) bool {
	if p == nil || p.Value == "" {
		return true
	}
	re, err := regexp.Compile(p.Value)
	return err != nil || slices.ContainsFunc(envExamples, re.MatchString)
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
// same recipients; a file rosdock does not understand is an error.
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

// coversEnv reports whether a rule holds for every file that must be encrypted.
func coversEnv(p *yaml.Node) bool {
	if p == nil || p.Value == "" {
		return true // sops then uses the rule for every file
	}
	re, err := regexp.Compile(p.Value)
	if err != nil {
		return false
	}
	for _, f := range envExamples[1:] {
		if !re.MatchString(f) {
			return false
		}
	}
	return true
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
