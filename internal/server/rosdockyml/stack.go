package rosdockyml

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/version"
	"github.com/rosdock/rosdock/internal/yamlx"
)

// The settings file of a stack, <agent>/<stack>/_rosdock.yml (6.2, D-169, D-177). It knows two
// keys: compose_files, the Compose files of the stack in the order of -f, and files, the mode and
// owner a deploy gives some of its files. Without compose_files rosdock goes by what it finds on
// the host: the labels of the containers, COMPOSE_FILE in the .env and the names Compose looks
// for itself.

// MaxComposeFiles is the most files compose_files may name, as many as COMPOSE_FILE.
const MaxComposeFiles = 64

// stackFile is <agent>/<stack>/_rosdock.yml.
type stackFile struct {
	ComposeFiles []string               `yaml:"compose_files"` // D-169
	Files        map[string]FileSetting `yaml:"files"`         // D-177
}

// FileSetting is the mode and owner that a deploy gives one file of the stack (D-177); both
// are optional. Mode is octal, as a text such as "0600"; Owner is "uid:gid" in numbers.
type FileSetting struct {
	Mode  string `yaml:"mode"`
	Owner string `yaml:"owner"`
}

// MaxFileSettings is the most files that files may name, as many as a stack may have.
const MaxFileSettings = protocol.MaxStackFiles

var (
	modePattern  = regexp.MustCompile(`^0?[4-7][0-7]{2}$`)
	ownerPattern = regexp.MustCompile(`^([0-9]{1,10}):([0-9]{1,10})$`)
)

// maxOwnerID is the highest uid or gid: those of Linux, without the -1 that means "unchanged".
const maxOwnerID = 1<<32 - 2

// FileAttr is a checked FileSetting: Mode 0 keeps the mode, UID and GID -1 keep the owner.
type FileAttr struct {
	Mode     uint32
	UID, GID int64
}

// Attr checks the setting and returns it in numbers.
func (f FileSetting) Attr() (FileAttr, error) {
	a := FileAttr{UID: -1, GID: -1}
	if f.Mode == "" && f.Owner == "" {
		return a, errors.New("names neither mode nor owner")
	}
	if f.Mode != "" {
		m, err := strconv.ParseUint(f.Mode, 8, 32)
		if !modePattern.MatchString(f.Mode) || err != nil || m < 0o400 {
			return a, fmt.Errorf("mode %q: an octal mode from 0400 to 0777, as a text such as \"0640\"", clip(f.Mode))
		}
		a.Mode = uint32(m)
	}
	if f.Owner != "" {
		m := ownerPattern.FindStringSubmatch(f.Owner)
		if m == nil {
			return a, fmt.Errorf("owner %q: numbers as uid:gid, such as \"1000:1000\"", clip(f.Owner))
		}
		uid, err1 := strconv.ParseInt(m[1], 10, 64)
		gid, err2 := strconv.ParseInt(m[2], 10, 64)
		if err1 != nil || err2 != nil || uid > maxOwnerID || gid > maxOwnerID {
			return a, fmt.Errorf("owner %q: a uid or gid above %d", clip(f.Owner), int64(maxOwnerID))
		}
		a.UID, a.GID = uid, gid
	}
	return a, nil
}

// CheckFileSettings checks files of the file of a stack: paths inside the folder of the stack,
// not a settings file of rosdock or sops, each with a valid mode or owner. A path the stack does
// not have, such as one in .git, which the repository never holds, applies to nothing.
func CheckFileSettings(m map[string]FileSetting) error {
	if len(m) > MaxFileSettings {
		return fmt.Errorf("files: at most %d files", MaxFileSettings)
	}
	for p, f := range m {
		low := strings.ToLower(p)
		base := path.Base(low)
		if !validMovedPath(p) || base == FileName || base == ".sops.yaml" || base == ".sops.yml" || base == ".rosdockignore" {
			return fmt.Errorf("files: %q is no file of the stack that rosdock writes", clip(p))
		}
		if _, err := f.Attr(); err != nil {
			return fmt.Errorf("files.%s: %v", clip(p), err)
		}
	}
	return nil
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
	if err := CheckFileSettings(s.Files); err != nil {
		return nil, err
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

// FileSettings returns files of a stack (D-177), checked; nil if its file does not name any.
func (c *Config) FileSettings(agent, stack string) map[string]FileAttr {
	f, ok := c.files[StackPath(agent, stack)].(*stackFile)
	if !ok || len(f.Files) == 0 {
		return nil
	}
	out := make(map[string]FileAttr, len(f.Files))
	for p, s := range f.Files {
		out[p], _ = s.Attr() // checked in parseStack
	}
	return out
}

// FileSettingStacks returns the stacks of agent whose file names files (D-177), sorted.
func (c *Config) FileSettingStacks(agent string) []string {
	var out []string
	for p, f := range c.files {
		if sf, ok := f.(*stackFile); ok && len(sf.Files) > 0 {
			if a, stack, ok := stackOf(p); ok && a == agent {
				out = append(out, stack)
			}
		}
	}
	slices.Sort(out)
	return out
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
