package buildbase

import (
	"path"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/rosdock/rosdock/internal/yamlx"
)

// service is what rosdock reads of a service in one Compose file.
type service struct {
	image   bool // it has image:
	extends bool
	build   *build // nil without build:
}

// build is the build: of a service. Empty fields are not set.
type build struct {
	context, dockerfile, inline, target string
	args                                map[string]value
	contexts                            []string // names of additional_contexts, which can replace an image
	// The Dockerfile of inline, read once; inlineOK is false if inline holds a variable.
	inlineDoc *Dockerfile
	inlineOK  bool
}

// maxServices bounds the services of a Compose file.
const maxServices = 1_000

type composeFile struct {
	Services map[string]struct {
		Image   yaml.Node `yaml:"image"`
		Extends yaml.Node `yaml:"extends"`
		Build   yaml.Node `yaml:"build"`
	} `yaml:"services"`
}

// inlines holds each inline Dockerfile of a commit once, by its text: a YAML alias lets many
// services name the same long text for the price of one.
type inlines map[string]*build

// parseCompose reads the services of a Compose file; nil if it cannot be read.
func parseCompose(b []byte, seen inlines) map[string]service {
	doc, err := yamlx.Parse(b, yamlx.Default)
	if err != nil {
		return nil
	}
	var c composeFile
	if doc.Decode(&c) != nil {
		return nil
	}
	if len(c.Services) > maxServices {
		return nil
	}
	out := map[string]service{}
	for name, s := range c.Services {
		x := service{image: !s.Image.IsZero(), extends: !s.Extends.IsZero()}
		if !s.Build.IsZero() {
			b, ok := parseBuild(&s.Build, seen)
			if !ok {
				return nil
			}
			x.build = b
		}
		out[name] = x
	}
	return out
}

func parseBuild(n *yaml.Node, seen inlines) (*build, bool) {
	for n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n.Kind == yaml.ScalarNode {
		return &build{context: n.Value}, true
	}
	var x struct {
		Context    string    `yaml:"context"`
		Dockerfile string    `yaml:"dockerfile"`
		Inline     string    `yaml:"dockerfile_inline"`
		Target     string    `yaml:"target"`
		Args       yaml.Node `yaml:"args"`
		Contexts   yaml.Node `yaml:"additional_contexts"`
	}
	if n.Decode(&x) != nil {
		return nil, false
	}
	out := &build{context: x.Context, dockerfile: x.Dockerfile, inline: x.Inline, target: x.Target, args: map[string]value{}}
	if x.Inline != "" {
		if read, ok := seen[x.Inline]; ok {
			out.inlineDoc, out.inlineOK = read.inlineDoc, read.inlineOK
		} else {
			var text string
			if text, out.inlineOK = literal(x.Inline); out.inlineOK {
				out.inlineDoc, _ = ParseDockerfile(text)
			}
			seen[x.Inline] = &build{inlineDoc: out.inlineDoc, inlineOK: out.inlineOK}
		}
	}
	args, ok := pairs(&x.Args)
	if !ok || len(args) > maxArgs {
		return nil, false
	}
	for k, v := range args {
		out.args[k] = value{}
		if v != nil { // without a value it comes from the environment of the host
			text, ok := literal(*v)
			out.args[k] = value{text, ok}
		}
	}
	ctx, ok := pairs(&x.Contexts)
	if !ok || len(ctx) > maxArgs {
		return nil, false
	}
	for k := range ctx {
		out.contexts = append(out.contexts, k)
	}
	return out, true
}

// pairs reads a mapping or a list of NAME=value; a nil value has none.
func pairs(n *yaml.Node) (map[string]*string, bool) {
	out := map[string]*string{}
	for n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	switch n.Kind {
	case 0:
		return out, true
	case yaml.ScalarNode:
		return out, n.Tag == "!!null"
	case yaml.SequenceNode:
		var list []string
		if n.Decode(&list) != nil {
			return nil, false
		}
		for _, s := range list {
			k, v, ok := strings.Cut(s, "=")
			out[k] = nil
			if ok {
				out[k] = &v
			}
		}
		return out, true
	case yaml.MappingNode:
		return out, n.Decode(&out) == nil
	}
	return nil, false
}

// literal returns a text of a Compose file without variables. What a variable stands for, only
// the host knows, also when a default is written with it.
func literal(s string) (string, bool) {
	s = strings.ReplaceAll(s, "$$", "\x00")
	if strings.Contains(s, "$") {
		return "", false
	}
	return strings.ReplaceAll(s, "\x00", "$"), true
}

// merge puts the build of a later Compose file over an earlier one, as Compose does.
func (b *build) merge(over *build) *build {
	if b == nil {
		return over
	}
	if over == nil {
		return b
	}
	out := *b
	for _, f := range []struct {
		to   *string
		from string
	}{{&out.context, over.context}, {&out.target, over.target}} {
		if f.from != "" {
			*f.to = f.from
		}
	}
	if over.dockerfile != "" || over.inline != "" {
		out.dockerfile, out.inline, out.inlineDoc, out.inlineOK = over.dockerfile, over.inline, over.inlineDoc, over.inlineOK
	}
	out.args = map[string]value{}
	for _, m := range []map[string]value{b.args, over.args} {
		for k, v := range m {
			out.args[k] = v
		}
	}
	out.contexts = append(append([]string(nil), b.contexts...), over.contexts...)
	return &out
}

// file is the path of the Dockerfile in the folder of the stack.
func (b *build) file() (p, reason string) {
	ctx, ok := literal(b.context)
	name, ok2 := literal(b.dockerfile)
	if !ok || !ok2 {
		return "", ReasonVariable
	}
	if name == "" {
		name = "Dockerfile"
	}
	p = path.Join(ctx, name)
	// A context can be an address, such as https://… or git@…; path.Join would make it a path.
	if path.IsAbs(ctx) || path.IsAbs(name) || strings.Contains(ctx, ":") || strings.Contains(name, `\`) || p == ".." || strings.HasPrefix(p, "../") {
		return "", ReasonOutside
	}
	return p, ""
}
