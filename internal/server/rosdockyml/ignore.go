package rosdockyml

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// Findings hidden on purpose (6.19, D-81, D-118): ignore.networks in the global file and in
// the file of an agent, ignore.containers only in the file of an agent. Each entry names the
// codes it hides and a reason, which is required. A hidden finding stays visible in a list
// of its own; hiding needs no deployment.

// IgnoreEntry is one entry of ignore.networks or ignore.containers.
type IgnoreEntry struct {
	Codes  []string `yaml:"codes" json:"codes"`
	Reason string   `yaml:"reason" json:"reason"`
}

type ignoreYAML struct {
	Networks   map[string]IgnoreEntry `yaml:"networks,omitempty"`
	Containers map[string]IgnoreEntry `yaml:"containers,omitempty"`
}

// Kinds of objects that can be hidden.
const (
	IgnoreNetwork   = "network"
	IgnoreContainer = "container"
)

// Where a finding was hidden.
const (
	HiddenByAgent  = "agent"  // ignore.* in the file of the agent
	HiddenByGlobal = "global" // ignore.networks in the global file
)

// Limits of ignore.
const (
	MaxIgnoreEntries = 1000
	MaxIgnoreCodes   = 64
	MaxReasonRunes   = 500
)

// findingCode is the form of a code of a finding, such as port.bypass. Unknown codes are
// accepted: a code that a later version drops must not make the file unreadable.
var findingCode = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)

// FindingCode reports whether s has the form of a code of a finding.
func FindingCode(s string) bool { return findingCode.MatchString(s) }

// CheckReason checks the reason of a hidden finding or a similar text: required, at most
// MaxReasonRunes characters on one line.
func CheckReason(s string) error {
	if strings.TrimSpace(s) == "" {
		return errors.New("reason: required")
	}
	if !OneLine(s) {
		return fmt.Errorf("reason: at most %d characters on one line", MaxReasonRunes)
	}
	return nil
}

// OneLine reports whether s is a reason or a similar text that fits: valid UTF-8, at most
// MaxReasonRunes characters, as the input in the UI counts them, and no line break or NUL.
func OneLine(s string) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= MaxReasonRunes && !strings.ContainsAny(s, "\x00\r\n")
}

// CheckIgnoreEntry checks one entry; the message starts with the key inside it.
func CheckIgnoreEntry(e IgnoreEntry) error {
	if len(e.Codes) == 0 || len(e.Codes) > MaxIgnoreCodes {
		return fmt.Errorf("codes: between 1 and %d codes", MaxIgnoreCodes)
	}
	for _, c := range e.Codes {
		if !FindingCode(c) {
			return fmt.Errorf("codes: %q is not the code of a finding, such as port.bypass", c)
		}
	}
	return CheckReason(e.Reason)
}

func checkIgnore(i *ignoreYAML, agent bool) error {
	if i == nil {
		return nil
	}
	if !agent && len(i.Containers) > 0 {
		return errors.New("ignore.containers: only in the file of an agent")
	}
	for _, l := range []struct {
		key     string
		entries map[string]IgnoreEntry
		valid   func(string) bool
	}{{"networks", i.Networks, NetworkName}, {"containers", i.Containers, ContainerName}} {
		if len(l.entries) > MaxIgnoreEntries {
			return fmt.Errorf("ignore.%s: at most %d entries", l.key, MaxIgnoreEntries)
		}
		for name, e := range l.entries {
			if !l.valid(name) {
				return fmt.Errorf("ignore.%s: %q is not a valid name", l.key, name)
			}
			if err := CheckIgnoreEntry(e); err != nil {
				return fmt.Errorf("ignore.%s.%s.%v", l.key, name, err)
			}
		}
	}
	return nil
}

// Hidden reports whether a finding with code at the network or container name of agent is
// hidden in the settings, and why. The file of the agent comes first.
func (c *Config) Hidden(agent, kind, name, code string) (reason, by string, ok bool) {
	pick := func(i *ignoreYAML) (IgnoreEntry, bool) {
		if i == nil {
			return IgnoreEntry{}, false
		}
		m := i.Networks
		if kind == IgnoreContainer {
			m = i.Containers
		}
		e, ok := m[name]
		return e, ok && slices.Contains(e.Codes, code)
	}
	if a, _ := c.files[AgentPath(agent)].(*agentFile); a != nil {
		if e, ok := pick(a.Ignore); ok {
			return e.Reason, HiddenByAgent, true
		}
	}
	if g, _ := c.files[GlobalPath].(*global); g != nil && kind == IgnoreNetwork {
		if e, ok := pick(g.Ignore); ok {
			return e.Reason, HiddenByGlobal, true
		}
	}
	return "", "", false
}

// IgnoreEntryOf returns the entry of the agent's file for a network or container, if any.
func (c *Config) IgnoreEntryOf(agent, kind, name string) (IgnoreEntry, bool) {
	a, _ := c.files[AgentPath(agent)].(*agentFile)
	if a == nil || a.Ignore == nil {
		return IgnoreEntry{}, false
	}
	m := a.Ignore.Networks
	if kind == IgnoreContainer {
		m = a.Ignore.Containers
	}
	e, ok := m[name]
	return e, ok
}

func ignoreKey(kind string) (string, error) {
	switch kind {
	case IgnoreNetwork:
		return "networks", nil
	case IgnoreContainer:
		return "containers", nil
	}
	return "", errors.New("invalid kind")
}

// Hide returns the agent's file with code hidden for a network or container. The reason
// applies to every code of the entry, so a new one replaces the old.
func Hide(data []byte, kind, name, code, reason string) ([]byte, error) {
	key, err := ignoreKey(kind)
	if err != nil {
		return nil, err
	}
	if (kind == IgnoreNetwork && !NetworkName(name)) || (kind == IgnoreContainer && !ContainerName(name)) {
		return nil, errors.New("invalid name")
	}
	a, err := parseAgent(data)
	if err != nil {
		return nil, err
	}
	var old IgnoreEntry
	if a.Ignore != nil {
		if kind == IgnoreNetwork {
			old = a.Ignore.Networks[name]
		} else {
			old = a.Ignore.Containers[name]
		}
	}
	e := IgnoreEntry{Codes: slices.Clone(old.Codes), Reason: strings.TrimSpace(reason)}
	if !slices.Contains(e.Codes, code) {
		e.Codes = append(e.Codes, code)
	}
	if err := CheckIgnoreEntry(e); err != nil {
		return nil, err
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	m := child(child(root, "ignore", yaml.MappingNode), key, yaml.MappingNode)
	if err := putKey(m, name, e, false); err != nil {
		return nil, err
	}
	return checkedAgent(dump(doc))
}

// Unhide returns the agent's file without code for a network or container. An entry without
// codes goes, and so does ignore when nothing is left in it. ErrNotHidden if the file does
// not hide the code.
func Unhide(data []byte, kind, name, code string) ([]byte, error) {
	key, err := ignoreKey(kind)
	if err != nil {
		return nil, err
	}
	a, err := parseAgent(data)
	if err != nil {
		return nil, err
	}
	var old IgnoreEntry
	if a.Ignore != nil {
		if kind == IgnoreNetwork {
			old = a.Ignore.Networks[name]
		} else {
			old = a.Ignore.Containers[name]
		}
	}
	if !slices.Contains(old.Codes, code) {
		return nil, ErrNotHidden
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	ign := lookup(root, "ignore")
	m := lookup(ign, key)
	if codes := slices.DeleteFunc(slices.Clone(old.Codes), func(c string) bool { return c == code }); len(codes) > 0 {
		if err := putKey(m, name, IgnoreEntry{Codes: codes, Reason: old.Reason}, false); err != nil {
			return nil, err
		}
	} else {
		remove(m, name)
		if len(m.Content) == 0 {
			remove(ign, key)
		}
		if len(ign.Content) == 0 {
			remove(root, "ignore")
		}
	}
	return checkedAgent(finish(data, doc, root))
}

// ErrNotHidden: the file does not hide the finding; it may be hidden by a label or in the
// global file.
var ErrNotHidden = errors.New("the finding is not hidden in the file of the agent")
