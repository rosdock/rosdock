// Package findings derives the findings of a host from its state, its routes and the settings
// (prompt 6.19; architecture D-68, D-84, D-94, D-118 to D-121, D-124): hints, warnings and
// errors, each with a code, a level, the object, parameters for the text and, in the UI, a
// suggestion how to fix it. The texts are in the UI (i18n), the codes in docs/findings.md.
//
// The rules only read. A rule checks only what is set: without a stack range no "outside the
// stack range", without forbidden ranges no "forbidden". One object has one finding per cause,
// with the highest level. A finding can be hidden on purpose, by the label rosdock.ignore at a
// container or by ignore in _rosdock.yml (D-118); hidden findings stay in a list of their own.
package findings

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/dnscheck"
	"github.com/rosdock/rosdock/internal/server/leaks"
	"github.com/rosdock/rosdock/internal/server/netview"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
)

// Levels of a finding.
const (
	Info    = "info"
	Warning = "warning"
	Error   = "error"
)

// Rank orders the levels: a higher number is worse.
func Rank(level string) int {
	switch level {
	case Error:
		return 3
	case Warning:
		return 2
	case Info:
		return 1
	}
	return 0
}

// Kinds of objects.
const (
	KindContainer = "container"
	KindNetwork   = "network"
	KindVolume    = "volume"
	KindRoute     = "route"
	KindHost      = "host"
	KindMachine   = "machine"
	KindFile      = "file" // a file of the repository: relative to the folder of the host, or its whole path
)

// Ways a finding is hidden (D-118).
const (
	HiddenByLabel  = "label"                   // rosdock.ignore at the container
	HiddenByAgent  = rosdockyml.HiddenByAgent  // ignore in the file of the agent
	HiddenByGlobal = rosdockyml.HiddenByGlobal // ignore.networks in the global file
)

// Labels the rules read.
const (
	LabelIgnore          = "rosdock.ignore"
	LabelIgnoreReason    = "rosdock.ignore.reason"
	LabelHostPorts       = "rosdock.hostports"
	LabelHostPortsReason = "rosdock.hostports.reason"
	labelProject         = "com.docker.compose.project"
	labelWorkingDir      = "com.docker.compose.project.working_dir"
	labelConfigFiles     = "com.docker.compose.project.config_files"
)

// Finding is one finding.
type Finding struct {
	// Agent is the host; "" for a finding of the settings of all hosts, such as a machine
	// written twice (D-94).
	Agent  string `json:"agent"`
	Code   string `json:"code"`
	Level  string `json:"level"`
	Kind   string `json:"kind"`
	Object string `json:"object"`
	// Params fill the text and the suggestion: names, addresses, ports, numbers. Never a
	// secret: values of labels and settings only where they are reasons written for people.
	Params    map[string]string `json:"params"`
	FirstSeen time.Time         `json:"first_seen"`
	LastSeen  time.Time         `json:"last_seen"`
	Hidden    *Hidden           `json:"hidden,omitempty"`
}

// Hidden says that a finding was hidden on purpose, where and why.
type Hidden struct {
	By     string `json:"by"`
	Reason string `json:"reason"`
}

// Key identifies a finding: one per object and code.
type Key struct {
	Agent, Code, Kind, Object string
}

// Key returns the key of f.
func (f *Finding) Key() Key {
	return Key{Agent: f.Agent, Code: f.Code, Kind: f.Kind, Object: f.Object}
}

// Container returns the container whose labels and ignore.containers entry can hide f: the
// object of a container finding, the target of a route (or its proxy, if the target is no
// container of the host); "" for others.
func (f *Finding) Container() string {
	switch f.Kind {
	case KindContainer:
		return f.Object
	case KindRoute:
		if c := f.Params["container"]; c != "" {
			return c
		}
		return f.Params["proxy"]
	}
	return ""
}

// causes groups codes that describe one cause of one object: of these only the finding with the
// highest level stays (6.19: not "outside" as a warning and "forbidden" as an error for the
// same network). Codes without a group are a cause of their own.
var causes = map[string]string{
	CodeNetworkForbidden:    "range",
	CodeNetworkOutsideStack: "range",
	CodeHubPattern:          "name",
	CodeNetworkName:         "name",
	CodeHubNumberTwice:      "number",
	CodeHubNumberShared:     "number",
	CodeHubServiceNumbers:   "number",
	CodeSocketPublic:        "socket",
	CodeSocketHostNetwork:   "socket",
	CodeSocketMounted:       "socket",
}

// Input is what the rules of one host read.
type Input struct {
	Agent string
	// ClockSkew is how far the clock of the agent is off, 0 within 5 minutes (D-84).
	ClockSkew time.Duration
	Objects   *protocol.StateObjects // nil before the first state
	Config    *rosdockyml.Config
	Routes    *routes.Host // nil without routes
	// Stacks is the last answer of the host about the files of its stacks (D-150); nil before
	// the first.
	Stacks *protocol.StackScan
	// Leaks are the plaintext secrets in the folder of the host in the repository, with paths
	// relative to it (D-161).
	Leaks []leaks.Leak
	// DNS are the results of the DNS check of the host (D-162); nil when it is off.
	DNS []dnscheck.Result
	// RepoFiles are the files of the stacks of the host in the repository at the commit of
	// Config: stack → path → anything; nil when they could not be read.
	RepoFiles map[string]map[string]string
	// Over are the thresholds of the metrics that the host or its containers stay above
	// (D-174).
	Over []Over
}

// run holds what the rules of one host share.
type run struct {
	in       Input
	cfg      *rosdockyml.Config
	objs     *protocol.StateObjects
	rh       *routes.Host
	model    *netview.Model
	plan     *netview.IPPlan
	byName   map[string]*protocol.Container
	mc       map[string]*netview.Container
	networks map[string]*protocol.Network
	out      []Finding
}

// add records a finding. Every parameter of the code is set, "" where it does not apply, so
// that a text never misses one.
func (r *run) add(level, code, kind, object string, kv ...string) {
	r.out = append(r.out, Finding{Agent: r.in.Agent, Code: code, Level: level, Kind: kind, Object: object, Params: params(code, kv...)})
}

// params builds the parameters of a finding with code from key-value pairs.
func params(code string, kv ...string) map[string]string {
	p := make(map[string]string, len(Codes[code]))
	for _, k := range Codes[code] {
		p[k] = ""
	}
	for i := 0; i+1 < len(kv); i += 2 {
		p[kv[i]] = kv[i+1]
	}
	return p
}

// Host returns the findings of one host, sorted, without times. The model of the graph and the
// IP plan are built here from the same state, settings and routes as the pages use.
func Host(in Input) []Finding {
	if in.Config == nil {
		in.Config = rosdockyml.Empty()
	}
	r := &run{in: in, cfg: in.Config, objs: in.Objects, rh: in.Routes, byName: map[string]*protocol.Container{},
		mc: map[string]*netview.Container{}, networks: map[string]*protocol.Network{}}
	if in.ClockSkew != 0 {
		r.add(Error, CodeHostClockSkew, KindHost, in.Agent, "seconds", itoa(int(in.ClockSkew.Seconds())))
	}
	r.stackRules()
	r.out = append(r.out, leakFindings(in.Agent, in.Leaks)...)
	r.thresholdRules()
	if in.Objects == nil {
		return finish(r.out, r.hide)
	}
	if r.rh == nil {
		r.rh = &routes.Host{}
	}
	r.model = netview.Build(in.Agent, in.Objects, in.Config, r.rh)
	r.plan = netview.BuildIPPlan(r.model, in.Config)
	for i := range in.Objects.Containers {
		c := &in.Objects.Containers[i]
		r.byName[c.Name] = c
	}
	for i := range r.model.Containers {
		r.mc[r.model.Containers[i].Name] = &r.model.Containers[i]
	}
	for i := range in.Objects.Networks {
		r.networks[in.Objects.Networks[i].Name] = &in.Objects.Networks[i]
	}
	r.containers()
	r.extraHosts()
	r.networkRules()
	r.routeRules()
	r.entrypointRules()
	r.sablierRules()
	r.volumeRules()
	r.integrationRules()
	r.dnsRules()
	return finish(r.out, r.hide)
}

// finish keeps one finding per object and cause with the highest level, hides what is hidden
// on purpose and sorts: errors first, then by kind, object and code.
func finish(all []Finding, hide func(*Finding)) []Finding {
	type cause struct{ agent, kind, object, group string }
	best := map[cause]int{}
	seen := map[Key]int{}
	var out []Finding
	for _, f := range all {
		if i, ok := seen[f.Key()]; ok {
			// The same code twice for one object: a rule met the object twice, such as a
			// route with two proxies. The worse one stays.
			if Rank(f.Level) > Rank(out[i].Level) {
				out[i] = f
			}
			continue
		}
		g := causes[f.Code]
		if g == "" {
			g = "code:" + f.Code
		}
		k := cause{f.Agent, f.Kind, f.Object, g}
		if i, ok := best[k]; ok {
			if Rank(f.Level) > Rank(out[i].Level) {
				delete(seen, out[i].Key())
				out[i] = f
				seen[f.Key()] = i
			}
			continue
		}
		best[k] = len(out)
		seen[f.Key()] = len(out)
		out = append(out, f)
	}
	if hide != nil {
		for i := range out {
			hide(&out[i])
		}
	}
	Sort(out)
	return out
}

// Sort orders findings: errors first, then warnings and hints; within a level by agent, kind,
// object and code.
func Sort(fs []Finding) {
	sort.SliceStable(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if Rank(a.Level) != Rank(b.Level) {
			return Rank(a.Level) > Rank(b.Level)
		}
		if a.Agent != b.Agent {
			return a.Agent < b.Agent
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Object != b.Object {
			return a.Object < b.Object
		}
		return a.Code < b.Code
	})
}

// hide marks a finding hidden by the label rosdock.ignore with a reason at its container, or
// by ignore in the settings (6.19, D-118). A label without a reason hides nothing; the finding
// says so.
func (r *run) hide(f *Finding) {
	if name := f.Container(); name != "" {
		if c := r.byName[name]; c != nil && slices.Contains(splitList(c.Labels[LabelIgnore]), f.Code) {
			if reason := strings.TrimSpace(c.Labels[LabelIgnoreReason]); reason != "" {
				f.Hidden = &Hidden{By: HiddenByLabel, Reason: clip(reason, rosdockyml.MaxReasonRunes)}
				return
			}
			f.Params["ignore_reason_missing"] = "true"
		}
		if reason, by, ok := r.cfg.Hidden(r.in.Agent, rosdockyml.IgnoreContainer, name, f.Code); ok {
			f.Hidden = &Hidden{By: by, Reason: reason}
		}
		return
	}
	if kind, ok := ignoreKinds[f.Kind]; ok {
		if reason, by, ok := r.cfg.Hidden(r.in.Agent, kind, f.Object, f.Code); ok {
			f.Hidden = &Hidden{By: by, Reason: reason}
		}
	}
}

// ignoreKinds are the kinds of objects, besides containers, that ignore in the settings names
// by their own name (D-118, D-159).
var ignoreKinds = map[string]string{KindNetwork: rosdockyml.IgnoreNetwork, KindVolume: rosdockyml.IgnoreVolume, KindFile: rosdockyml.IgnoreFile}

// IgnoreKind returns the kind of ignore entry that hides a finding of kind by its object's
// name: a network, a volume or a file; false for others.
func IgnoreKind(kind string) (string, bool) {
	k, ok := ignoreKinds[kind]
	return k, ok
}

// splitList splits a comma-separated label value into its trimmed, non-empty parts.
func splitList(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// clip shortens s to at most n characters, as rosdockyml.CheckReason counts them.
func clip(s string, n int) string {
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}

// joinMax joins at most max items and says how many more there are, so that a parameter
// stays short however many objects a tampered agent sends.
func joinMax(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:max], ", ") + " (+" + itoa(len(items)-max) + ")"
}

// Settings returns the findings of the settings of all hosts (D-94): contradictions between the
// files, which are no finding of one host, and plaintext secrets in files outside the folders
// of the hosts (D-161), which only the global file can hide.
func Settings(cfg *rosdockyml.Config, outside []leaks.Leak) []Finding {
	if cfg == nil {
		return nil
	}
	out := leakFindings("", outside)
	for _, n := range cfg.Notes {
		f := Finding{Code: n.Code, Params: params(n.Code)}
		for k, v := range n.Params {
			f.Params[k] = v
		}
		switch n.Code {
		case rosdockyml.NoteMachineTwice:
			f.Level, f.Kind, f.Object = Error, KindMachine, n.Params["machine"]
		case rosdockyml.NoteVMIDTwice:
			f.Level, f.Kind, f.Object = Warning, KindMachine, n.Params["machine"]
		case rosdockyml.NoteSiteConflict:
			f.Level, f.Kind, f.Object = Error, KindHost, n.Params["agent"]
		case rosdockyml.NoteMachineUnknown:
			f.Level, f.Kind, f.Object = Warning, KindHost, n.Params["agent"]
		default:
			continue
		}
		out = append(out, f)
	}
	return finish(out, func(f *Finding) {
		if f.Kind == KindFile {
			if reason, by, ok := cfg.Hidden("", rosdockyml.IgnoreFile, f.Object, f.Code); ok {
				f.Hidden = &Hidden{By: by, Reason: reason}
			}
		}
	})
}

// leakFindings turns plaintext secrets into findings, one per file (D-132, D-161): the first
// one with its line and rule, and how many more the file holds. Never the value. A file that
// gitleaks could not check has a finding of its own. agent is the host whose folder the paths
// are relative to, "" for whole paths.
func leakFindings(agent string, list []leaks.Leak) []Finding {
	var out []Finding
	for i := 0; i < len(list); {
		j := i + 1
		for j < len(list) && list[j].Path == list[i].Path {
			j++
		}
		l, file := list[i], list[i].Path
		if agent != "" {
			file = agent + "/" + file
		}
		if l.Rule == leaks.RuleUnchecked {
			out = append(out, Finding{Agent: agent, Code: CodeRepoUnchecked, Level: Warning, Kind: KindFile, Object: l.Path,
				Params: params(CodeRepoUnchecked, "file", file)})
			i = j
			continue
		}
		out = append(out, Finding{Agent: agent, Code: CodeRepoSecret, Level: Error, Kind: KindFile, Object: l.Path,
			Params: params(CodeRepoSecret, "file", file, "line", itoa(l.Line), "rule", l.Rule, "more", itoa(j-i-1))})
		i = j
	}
	return out
}
