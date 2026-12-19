package imageupd

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/rosdock/rosdock/internal/names"
)

// LabelCommand is the label with an update command of one's own for a container (D-141).
const LabelCommand = "rosdock.update.command"

// Limits of an update command of one's own (D-141).
const (
	MaxCommandLen   = 1024
	MaxCommandRules = 128
)

// Where a command of one's own comes from (D-141); the fixed Compose command has none.
const (
	FromRule  = "rule"
	FromLabel = "label"
	FromHost  = "host" // for every stack of a host (D-145)
)

// CommandRule is an entry of the key update_commands of the global file (D-141): the
// command to update a stack, a container or every container of an image, on one host or
// on all. Exactly one of Stack, Container and Image is set.
type CommandRule struct {
	Host      string `json:"host,omitempty"`      // "": every host
	Stack     string `json:"stack,omitempty"`     // a Compose project
	Container string `json:"container,omitempty"` // the name of a container
	Image     string `json:"image,omitempty"`     // a pattern as in a changelog rule
	Command   string `json:"command"`
	// EveryStack: for each stack of Host without a rule; {stack} in the command becomes its
	// name. Such a rule comes from the file of the host, not from this key (D-145).
	EveryStack bool `json:"-"`
}

var (
	stackName     = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)
	containerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)
)

// hidden is what the agent writes for a value it hides (package redact).
const hidden = "***"

// ValidCommand accepts one line of at most 1024 characters without control characters. A
// command is shown and copied, never run; one with a part the agent hid ("***", a password
// in an address) would not work and is left out.
func ValidCommand(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= MaxCommandLen && !strings.Contains(s, hidden) &&
		!strings.ContainsFunc(s, unicode.IsControl)
}

// CheckCommandRules checks the key update_commands: at most 128 rules, each with a valid
// host or none, exactly one target and a valid command, no target twice on the same host.
func CheckCommandRules(list []CommandRule) error {
	if len(list) > MaxCommandRules {
		return fmt.Errorf("at most %d", MaxCommandRules)
	}
	seen := map[string]bool{}
	for _, r := range list {
		kind, name := r.target()
		if kind == "" {
			return errors.New("each rule needs exactly one of stack, container and image")
		}
		if r.Host != "" && names.Agent(r.Host) != nil {
			return fmt.Errorf("%q is not a host name", r.Host)
		}
		switch {
		case kind == "stack" && !stackName.MatchString(name):
			return fmt.Errorf("%q is not the name of a Compose stack (a-z, 0-9, _ and -)", name)
		case kind == "container" && !containerName.MatchString(name):
			return fmt.Errorf("%q is not the name of a container", name)
		case kind == "image" && !ValidPattern(name):
			return fmt.Errorf("%q is not a pattern of image names such as nginx or ghcr.io/immich-app/* (lowercase, at most %d characters)", name, MaxRulePatternLen)
		}
		if !ValidCommand(r.Command) {
			return fmt.Errorf("the command for %s %q is not one line of at most %d characters", kind, name, MaxCommandLen)
		}
		key := r.Host + "\x00" + kind + "\x00" + name
		if kind == "image" {
			key = r.Host + "\x00image\x00" + NormalizePattern(name)
		}
		if seen[key] {
			return fmt.Errorf("two rules for %s %q", kind, name)
		}
		seen[key] = true
	}
	return nil
}

// target is the kind and the name a rule applies to; "" unless exactly one is set.
func (r CommandRule) target() (kind, name string) {
	n := 0
	for _, t := range [][2]string{{"stack", r.Stack}, {"container", r.Container}, {"image", r.Image}} {
		if t[1] != "" {
			kind, name = t[0], t[1]
			n++
		}
	}
	if n != 1 {
		return "", ""
	}
	return kind, name
}

// find returns the command of the first rule that ok accepts, a rule for the host before
// one for every host.
func find(rules []CommandRule, host string, ok func(CommandRule) bool) (string, bool) {
	for _, forHost := range []bool{true, false} {
		for _, r := range rules {
			if (r.Host == host) == forHost && (forHost || r.Host == "") && ok(r) && ValidCommand(r.Command) {
				return r.Command, true
			}
		}
	}
	return "", false
}

// StackRule returns the command for a stack on a host and where it comes from: a rule for the
// stack (D-141), else the command of the host for each of its stacks (D-145); "" without one.
// The name of a stack comes from a label: only one that Compose accepts gets into a command.
func StackRule(rules []CommandRule, host, stack string) (cmd, from string) {
	if stack == "" {
		return "", ""
	}
	if c, ok := find(rules, host, func(r CommandRule) bool { return r.Stack == stack }); ok {
		return c, FromRule
	}
	if !stackName.MatchString(stack) {
		return "", ""
	}
	if c, ok := find(rules, host, func(r CommandRule) bool { return r.EveryStack && r.Host == host }); ok {
		return strings.ReplaceAll(c, "{stack}", stack), FromHost
	}
	return "", ""
}

// ContainerRule returns the command of a rule for a container on a host: one for its name
// before one for its image (D-141). image is the reference the container names.
func ContainerRule(rules []CommandRule, host, container, image string) (string, bool) {
	if c, ok := find(rules, host, func(r CommandRule) bool { return r.Container != "" && r.Container == container }); ok {
		return c, true
	}
	ref, ok := ParseRef(image)
	if !ok {
		return "", false
	}
	name := ref.Name()
	return find(rules, host, func(r CommandRule) bool {
		if r.Image == "" {
			return false
		}
		m, _ := path.Match(NormalizePattern(r.Image), name)
		return m
	})
}

// LabelCommandOf returns the label rosdock.update.command of a container when it is a
// valid command; "" otherwise.
func LabelCommandOf(labels map[string]string) string {
	if c := strings.TrimSpace(labels[LabelCommand]); ValidCommand(c) {
		return c
	}
	return ""
}
