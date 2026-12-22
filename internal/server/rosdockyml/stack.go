package rosdockyml

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/version"
	"github.com/rosdock/rosdock/internal/yamlx"
)

// The settings file of a stack, <agent>/<stack>/_rosdock.yml (6.2, D-169). So far it knows one
// key: compose_files, the Compose files of the stack in the order of -f. Without the key rosdock
// goes by what it finds on the host: the labels of the containers, COMPOSE_FILE in the .env and
// the names Compose looks for itself.

// MaxComposeFiles is the most files compose_files may name, as many as COMPOSE_FILE.
const MaxComposeFiles = 64

// stackFile is <agent>/<stack>/_rosdock.yml.
type stackFile struct {
	ComposeFiles []string `yaml:"compose_files"` // D-169
}

// StackPath returns the settings file of a stack.
func StackPath(agent, stack string) string {
	return agent + "/" + stack + "/" + FileName
}

// stackOf takes the path of a settings file of a stack apart.
func stackOf(p string) (agent, stack string, ok bool) {
	rest, ok := strings.CutSuffix(p, "/"+FileName)
	if !ok {
		return "", "", false
	}
	agent, stack, ok = strings.Cut(rest, "/")
	return agent, stack, ok && names.Agent(agent) == nil && names.Stack(stack) == nil
}

func parseStack(data []byte) (*stackFile, error) {
	s := &stackFile{}
	if err := plainText(data); err != nil {
		return nil, err
	}
	if blank(data) {
		return s, nil
	}
	if err := plainKeys(data); err != nil {
		return nil, err
	}
	if err := yamlx.Decode(data, s, limits); err != nil {
		return nil, err
	}
	if s.ComposeFiles != nil {
		if err := CheckComposeFiles(s.ComposeFiles); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// CheckComposeFiles checks a list of compose_files: 1 to MaxComposeFiles paths inside the folder
// of the stack, each once, named like YAML, without a variable, not below .git and not a file of
// rosdock or sops.
func CheckComposeFiles(list []string) error {
	if len(list) == 0 || len(list) > MaxComposeFiles {
		return fmt.Errorf("compose_files: 1 to %d files", MaxComposeFiles)
	}
	seen := map[string]bool{}
	for _, p := range list {
		if err := checkComposeFile(p); err != nil {
			return fmt.Errorf("compose_files: %q %v", clip(p), err)
		}
		if seen[p] {
			return fmt.Errorf("compose_files: %q comes twice", clip(p))
		}
		seen[p] = true
	}
	return nil
}

func checkComposeFile(p string) error {
	low := strings.ToLower(p)
	base := path.Base(low)
	switch {
	case !validMovedPath(p):
		return errors.New("is no path inside the folder of the stack")
	case strings.Contains(p, "$"):
		return errors.New("holds a variable")
	case !strings.HasSuffix(low, ".yaml") && !strings.HasSuffix(low, ".yml"):
		return errors.New("is not named like YAML (.yaml or .yml)")
	case base == FileName || base == ".sops.yaml" || base == ".sops.yml":
		return errors.New("is a file of git, rosdock or sops")
	}
	// Windows drops dots and spaces at the end of a name.
	for el := range strings.SplitSeq(low, "/") {
		if strings.TrimRight(el, ". ") == ".git" {
			return errors.New("is a file of git, rosdock or sops")
		}
	}
	return nil
}

// ComposeFiles returns compose_files of a stack, nil if its file does not name them.
func (c *Config) ComposeFiles(agent, stack string) []string {
	if f, ok := c.files[StackPath(agent, stack)].(*stackFile); ok {
		return slices.Clone(f.ComposeFiles)
	}
	return nil
}

// ReadComposeFiles returns compose_files of the content of the settings file of a stack, nil
// without the key.
func ReadComposeFiles(data []byte) ([]string, error) {
	f, err := parseStack(data)
	if err != nil {
		return nil, err
	}
	return f.ComposeFiles, nil
}

// checkedStack passes on the result of an edit of the file of a stack only if it can be read
// again.
func checkedStack(out []byte, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	if _, err := parseStack(out); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadableEdit, err)
	}
	return out, nil
}

// NewStackFile is the start of the settings file of a new stack, with the line of its schema.
func NewStackFile() []byte {
	return []byte("# rosdock: settings of a stack\n" + SchemaLine(SchemaStack, SchemaRef(version.Version)) + "\n")
}

// SetComposeFiles returns the file of a stack with compose_files set to list. Comments and the
// other keys stay.
func SetComposeFiles(data []byte, list []string) ([]byte, error) {
	if _, err := parseStack(data); err != nil {
		return nil, err
	}
	if err := CheckComposeFiles(list); err != nil {
		return nil, err
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	seq := child(root, "compose_files", yaml.SequenceNode)
	seq.Content, seq.Style = nil, 0
	for _, p := range list {
		seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: p})
	}
	return checkedStack(dump(doc))
}
