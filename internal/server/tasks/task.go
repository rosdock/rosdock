// Package tasks keeps the task list of rosdock (prompt 6.26, architecture D-105, D-160): one
// file _tasks/<id>.md per task in the repository, a YAML head between two lines "---" and the
// text in Markdown below it. Nothing of it is in the database; every change in the UI is a
// commit with the name of the signed-in person.
package tasks

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Dir is the folder of the tasks in the repository.
const Dir = "_tasks"

// Limits (6.26).
const (
	MaxTasks      = 2000
	MaxFileBytes  = 16 << 10
	MaxBodyBytes  = 10 << 10
	MaxTitleRunes = 200
	MaxTags       = 8
	MaxTagRunes   = 32
	MaxLinks      = 20
	maxIDLen      = 64
)

// Status, priorities and repeats.
const (
	StatusOpen = "open"
	StatusDone = "done"

	PriorityLow    = "low"
	PriorityNormal = "normal"
	PriorityHigh   = "high"

	RepeatWeekly  = "weekly"
	RepeatMonthly = "monthly"
	RepeatYearly  = "yearly"
)

var (
	idPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	tagPattern = regexp.MustCompile(`^[\p{L}\p{N}-]+$`)
	datePatt   = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	codePatt   = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
)

// ValidID reports whether id can name a task: lower-case letters, digits and "-", at most 64.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// PathOf returns the path of the file of a task.
func PathOf(id string) string { return Dir + "/" + id + ".md" }

// IDOf returns the id of the file at p, or false if p is no file of a task: a file directly
// in _tasks/ whose name ends in .md.
func IDOf(p string) (string, bool) {
	dir, file := path.Split(p)
	if dir != Dir+"/" || !strings.HasSuffix(file, ".md") {
		return "", false
	}
	return strings.TrimSuffix(file, ".md"), true
}

// Stamp is a point in time and the person behind it.
type Stamp struct {
	At time.Time `yaml:"at" json:"at"`
	By string    `yaml:"by" json:"by"`
}

// FindingRef names a finding: the host ("" for a finding of the settings), the code and the
// object, as findings.Finding has them.
type FindingRef struct {
	Host   string `yaml:"host,omitempty" json:"host,omitempty"`
	Code   string `yaml:"code" json:"code"`
	Kind   string `yaml:"kind" json:"kind"`
	Object string `yaml:"object" json:"object"`
}

// Link ties a task to an object. Exactly one target: a site, a machine, a finding, or a
// host alone or with one of stack, container, network or volume. Objects are named, never
// identified by an id that changes when they are made anew.
type Link struct {
	Site      string      `yaml:"site,omitempty" json:"site,omitempty"`
	Machine   string      `yaml:"machine,omitempty" json:"machine,omitempty"`
	Host      string      `yaml:"host,omitempty" json:"host,omitempty"`
	Stack     string      `yaml:"stack,omitempty" json:"stack,omitempty"`
	Container string      `yaml:"container,omitempty" json:"container,omitempty"`
	Network   string      `yaml:"network,omitempty" json:"network,omitempty"`
	Volume    string      `yaml:"volume,omitempty" json:"volume,omitempty"`
	Finding   *FindingRef `yaml:"finding,omitempty" json:"finding,omitempty"`
}

// Fields are what a person sets: everything but the id, the stamps and the status.
type Fields struct {
	Title    string   `yaml:"title" json:"title"`
	Priority string   `yaml:"priority" json:"priority"`
	Tags     []string `yaml:"tags,omitempty" json:"tags"`
	Due      string   `yaml:"due,omitempty" json:"due,omitempty"` // YYYY-MM-DD
	Repeat   string   `yaml:"repeat,omitempty" json:"repeat,omitempty"`
	Links    []Link   `yaml:"links,omitempty" json:"links"`
}

// head is the YAML head of a file, in the order it is written.
type head struct {
	Title    string   `yaml:"title"`
	Status   string   `yaml:"status"`
	Priority string   `yaml:"priority"`
	Tags     []string `yaml:"tags,omitempty,flow"`
	Due      Date     `yaml:"due,omitempty"`
	Repeat   string   `yaml:"repeat,omitempty"`
	Links    []Link   `yaml:"links,omitempty"`
	Created  Stamp    `yaml:"created"`
	Done     *Stamp   `yaml:"done,omitempty"`
}

// Date is a day as YYYY-MM-DD. It reads the text of the node, so that a date written
// without quotes, which YAML takes for a time, stays the same text.
type Date string

// UnmarshalYAML implements yaml.Unmarshaler.
func (d *Date) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return errors.New("due: not a date")
	}
	*d = Date(n.Value)
	return nil
}

// Task is one task with its id and the state of its file.
type Task struct {
	ID string `json:"id"`
	Fields
	Status  string `json:"status"`
	Created Stamp  `json:"created"`
	Done    *Stamp `json:"done,omitempty"`
	Body    string `json:"body"`
	// Steps counts the check boxes of the text, in the list where the text is left out (D-167).
	Steps *Steps `json:"steps,omitempty"`
	// Version is the state of the file: a change must name it, so that it never overwrites
	// a change it did not see.
	Version string `json:"version"`
}

// Steps are the check boxes of a text: how many, and how many are checked.
type Steps struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// VersionOf returns the state of the content of a file.
func VersionOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:10])
}

var errNoHead = errors.New(`the file does not start with a head between two lines "---"`)

// Parse reads the file of task id. Line ends CR LF count as LF.
func Parse(id string, b []byte) (*Task, error) {
	if len(b) > MaxFileBytes {
		return nil, fmt.Errorf("the file is larger than %d KB", MaxFileBytes>>10)
	}
	if !utf8.Valid(b) {
		return nil, errors.New("the file is not UTF-8")
	}
	// A lone CR ends a line too, as for marked in the UI: both must count the same lines,
	// or a click on a check box would change another line.
	text := strings.ReplaceAll(strings.ReplaceAll(string(b), "\r\n", "\n"), "\r", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return nil, errNoHead
	}
	var raw, body string
	if strings.HasPrefix(rest, "---\n") || rest == "---" {
		raw, body = "", strings.TrimPrefix(strings.TrimPrefix(rest, "---"), "\n")
	} else if i := strings.Index(rest, "\n---\n"); i >= 0 {
		raw, body = rest[:i+1], rest[i+5:]
	} else if strings.HasSuffix(rest, "\n---") {
		raw, body = strings.TrimSuffix(rest, "---"), ""
	} else {
		return nil, errNoHead
	}
	var h head
	dec := yaml.NewDecoder(strings.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&h); err != nil {
		return nil, fmt.Errorf("head: %s", firstLine(err.Error()))
	}
	t := &Task{ID: id, Fields: Fields{Title: h.Title, Priority: h.Priority, Tags: h.Tags, Due: string(h.Due), Repeat: h.Repeat,
		Links: h.Links}, Status: h.Status, Created: h.Created, Done: h.Done, Body: strings.Trim(body, "\n"), Version: VersionOf(b)}
	if t.Priority == "" {
		t.Priority = PriorityNormal
	}
	if t.Status == "" {
		t.Status = StatusOpen
	}
	if err := t.check(); err != nil {
		return nil, err
	}
	if t.Tags == nil {
		t.Tags = []string{}
	}
	if t.Links == nil {
		t.Links = []Link{}
	}
	return t, nil
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

// Format writes the file of t. The body ends with one line end.
func Format(t *Task) ([]byte, error) {
	h := head{Title: t.Title, Status: t.Status, Priority: t.Priority, Tags: t.Tags, Due: Date(t.Due), Repeat: t.Repeat,
		Links: t.Links, Created: t.Created, Done: t.Done}
	var buf bytes.Buffer
	buf.WriteString("---\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(h); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	buf.WriteString("---\n")
	if body := strings.TrimRight(t.Body, "\n"); body != "" {
		buf.WriteString("\n")
		buf.WriteString(body)
		buf.WriteString("\n")
	}
	if buf.Len() > MaxFileBytes {
		return nil, fmt.Errorf("the task is larger than %d KB", MaxFileBytes>>10)
	}
	return buf.Bytes(), nil
}

// Check checks what a person sets.
func (f *Fields) Check() error {
	f.Title = strings.TrimSpace(f.Title)
	switch {
	case f.Title == "":
		return errors.New("title: required")
	case utf8.RuneCountInString(f.Title) > MaxTitleRunes:
		return fmt.Errorf("title: at most %d characters", MaxTitleRunes)
	case strings.ContainsFunc(f.Title, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return errors.New("title: one line of text")
	}
	switch f.Priority {
	case PriorityLow, PriorityNormal, PriorityHigh:
	default:
		return errors.New("priority: low, normal or high")
	}
	if len(f.Tags) > MaxTags {
		return fmt.Errorf("tags: at most %d", MaxTags)
	}
	seen := map[string]bool{}
	for _, t := range f.Tags {
		if !tagPattern.MatchString(t) || utf8.RuneCountInString(t) > MaxTagRunes {
			return fmt.Errorf("tags: %q is not a tag (letters, digits and -, at most %d characters)", clip(t), MaxTagRunes)
		}
		if seen[strings.ToLower(t)] {
			return fmt.Errorf("tags: %q twice", t)
		}
		seen[strings.ToLower(t)] = true
	}
	if f.Due != "" {
		if _, err := ParseDate(f.Due); err != nil {
			return err
		}
	}
	switch f.Repeat {
	case "":
	case RepeatWeekly, RepeatMonthly, RepeatYearly:
		if f.Due == "" {
			return errors.New("repeat: needs a due date")
		}
	default:
		return errors.New("repeat: weekly, monthly or yearly")
	}
	if len(f.Links) > MaxLinks {
		return fmt.Errorf("links: at most %d", MaxLinks)
	}
	for i := range f.Links {
		if err := f.Links[i].Check(); err != nil {
			return fmt.Errorf("links[%d]: %w", i, err)
		}
	}
	return nil
}

func (t *Task) check() error {
	if err := t.Fields.Check(); err != nil {
		return err
	}
	if len(t.Body) > MaxBodyBytes {
		return fmt.Errorf("text: at most %d KB", MaxBodyBytes>>10)
	}
	switch t.Status {
	case StatusOpen:
		if t.Done != nil {
			return errors.New("done: only for status done")
		}
	case StatusDone:
		if t.Done == nil {
			return errors.New("done: required for status done")
		}
	default:
		return errors.New("status: open or done")
	}
	return nil
}

// ParseDate reads a day as YYYY-MM-DD.
func ParseDate(s string) (time.Time, error) {
	if !datePatt.MatchString(s) {
		return time.Time{}, errors.New("due: a day as YYYY-MM-DD")
	}
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return time.Time{}, errors.New("due: a day as YYYY-MM-DD")
	}
	return d, nil
}

// Check checks a link.
func (l *Link) Check() error {
	n := 0
	for _, s := range []string{l.Site, l.Machine, l.Host} {
		if s != "" {
			n++
		}
	}
	if l.Finding != nil {
		n++
	}
	if n != 1 {
		return errors.New("one of site, machine, host or finding")
	}
	under := 0
	for _, s := range []string{l.Stack, l.Container, l.Network, l.Volume} {
		if s != "" {
			under++
		}
	}
	if under > 0 && l.Host == "" {
		return errors.New("stack, container, network and volume need a host")
	}
	if under > 1 {
		return errors.New("one of stack, container, network or volume")
	}
	switch {
	case l.Site != "" && !rosdockyml.SitePattern.MatchString(l.Site):
		return errors.New("site: not a site name")
	case l.Machine != "" && rosdockyml.CheckMachineName(l.Machine) != nil:
		return errors.New("machine: not a machine name")
	case l.Host != "" && names.Agent(l.Host) != nil:
		return errors.New("host: not a host name")
	case l.Stack != "" && names.Stack(l.Stack) != nil:
		return errors.New("stack: not a stack name")
	case l.Container != "" && !rosdockyml.ContainerName(l.Container):
		return errors.New("container: not a container name")
	case l.Network != "" && !rosdockyml.NetworkName(l.Network):
		return errors.New("network: not a network name")
	case l.Volume != "" && !protocol.ValidVolumeName(l.Volume):
		return errors.New("volume: not a volume name")
	}
	if f := l.Finding; f != nil {
		switch {
		case f.Host != "" && names.Agent(f.Host) != nil:
			return errors.New("finding.host: not a host name")
		case !codePatt.MatchString(f.Code):
			return errors.New("finding.code: not a code")
		case !codePatt.MatchString(f.Kind):
			return errors.New("finding.kind: not a kind")
		case f.Object == "" || len(f.Object) > 255 || strings.ContainsFunc(f.Object, func(r rune) bool { return r < 0x20 || r == 0x7f }):
			return errors.New("finding.object: a name of one line, at most 255 bytes")
		}
	}
	return nil
}

func clip(s string) string {
	if utf8.RuneCountInString(s) <= 40 {
		return s
	}
	return string([]rune(s)[:40]) + "…"
}
