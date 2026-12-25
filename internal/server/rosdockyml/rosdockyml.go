// Package rosdockyml reads and edits the files _rosdock.yml of the repository (architecture
// 6.2). It knows the keys of the stages built so far: sites with their agents in the global
// file (6.10, 6.12), mute in the file of an agent (6.23, D-49), redact_patterns in both
// (6.18, A4.1), timezone of a site and of an agent (8.1, A4.1); from A4.2 ip_plan and graph
// in the global file (D-92), network_colors in both (6.21), machines in the global file and
// under a site, machine in the file of an agent (6.24, D-81); from A4.3.1 internet and
// vpn_cidrs at every level, auth_providers in the global file and in the file of an agent,
// proxies in the file of an agent (6.15, D-81, D-117); from A4.3.2 ignore with networks at
// both levels and containers in the file of an agent (6.19, D-118); from A4.4 registries and
// updates in the global file (D-75, D-129); from M1 metrics with the thresholds at every level
// (6.22, D-174). Every other key comes with the stage
// that builds it, like the variables (D-35); until then it is refused with its line.
//
// A file that cannot be read keeps its last valid content in effect; the problem is shown
// in the UI and written to the audit log (D-48).
package rosdockyml

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	_ "time/tzdata" // the names of the time zones, also in the image without /usr/share/zoneinfo
	"unicode/utf8"

	"go.yaml.in/yaml/v4"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/redact"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/version"
	"github.com/rosdock/rosdock/internal/yamlx"
)

// FileName is the name of every settings file.
const FileName = "_rosdock.yml"

// GlobalPath is the global settings file.
const GlobalPath = FileName

// AgentPath returns the settings file of an agent.
func AgentPath(agent string) string {
	return agent + "/" + FileName
}

// limits of a settings file: small files, little nesting.
var limits = yamlx.Limits{MaxBytes: 256 << 10, MaxDepth: 16, MaxNodes: 50_000}

// global is /_rosdock.yml as far as the stages built so far know it.
type global struct {
	Sites          map[string]site                 `yaml:"sites"`
	RedactPatterns []string                        `yaml:"redact_patterns"` // A4.1, prompt 6.18
	IPPlan         *IPPlanSettings                 `yaml:"ip_plan"`         // A4.2, D-92
	Graph          *graphYAML                      `yaml:"graph"`           // A4.2, D-92
	NetworkColors  map[string]string               `yaml:"network_colors"`  // A4.2, prompt 6.21
	Machines       map[string]MachineSettings      `yaml:"machines"`        // A4.2, prompt 6.24
	Internet       *InternetSettings               `yaml:"internet"`        // A4.3.1, D-66
	VPNCIDRs       []string                        `yaml:"vpn_cidrs"`       // A4.3.1, prompt 6.19
	AuthProviders  map[string]AuthProviderSettings `yaml:"auth_providers"`  // A4.3.1, prompt 6.15
	Ignore         *ignoreYAML                     `yaml:"ignore"`          // A4.3.2, D-81: networks only
	Registries     *[]string                       `yaml:"registries"`      // A4.4, D-75: nil = the default list
	Updates        *updatesYAML                    `yaml:"updates"`         // A4.4, D-129
	Changelogs     []changelogYAML                 `yaml:"changelogs"`      // D-139
	UpdateCommands []commandYAML                   `yaml:"update_commands"` // D-141
	Integrations   *integrationsYAML               `yaml:"integrations"`    // D-147
	DNSCheck       *dnsCheckYAML                   `yaml:"dns_check"`       // D-162
	Queue          *queueYAML                      `yaml:"queue"`           // B2.1, D-175
	Watch          *watchYAML                      `yaml:"watch"`           // B2.2, D-187
	Metrics        *metricsYAML                    `yaml:"metrics"`         // M1, D-174: thresholds
}

type site struct {
	Agents   []string                   `yaml:"agents"`
	Timezone string                     `yaml:"timezone"`  // A4.1, prompt 8.1: IANA name for the hosts of the site
	Machines map[string]MachineSettings `yaml:"machines"`  // A4.2, D-81
	Internet *InternetSettings          `yaml:"internet"`  // A4.3.1, D-66
	VPNCIDRs []string                   `yaml:"vpn_cidrs"` // A4.3.1, prompt 6.19
	Metrics  *metricsYAML               `yaml:"metrics"`   // M1, D-174: thresholds
}

// agentFile is <agent>/_rosdock.yml as far as the stages built so far know it.
type agentFile struct {
	Mute           *muteYAML                       `yaml:"mute"`
	RedactPatterns []string                        `yaml:"redact_patterns"` // A4.1, prompt 6.18
	Timezone       string                          `yaml:"timezone"`        // A4.1, prompt 8.1: IANA name of the host
	NetworkColors  map[string]string               `yaml:"network_colors"`  // A4.2, prompt 6.21
	Machine        *AgentMachine                   `yaml:"machine"`         // A4.2, prompt 6.24
	Internet       *InternetSettings               `yaml:"internet"`        // A4.3.1, D-66
	VPNCIDRs       []string                        `yaml:"vpn_cidrs"`       // A4.3.1, prompt 6.19
	Proxies        map[string]ProxySettings        `yaml:"proxies"`         // A4.3.1, D-81
	AuthProviders  map[string]AuthProviderSettings `yaml:"auth_providers"`  // A4.3.1, prompt 6.15
	Ignore         *ignoreYAML                     `yaml:"ignore"`          // A4.3.2, D-118
	Access         *Access                         `yaml:"access"`          // D-145
	Integrations   *IntegrationOverrides           `yaml:"integrations"`    // D-158
	MovedSecrets   map[string][]string             `yaml:"moved_secrets"`   // D-163: stack/file → names
	DNSCheck       *hostDNSCheckYAML               `yaml:"dns_check"`       // D-162
	Metrics        *metricsYAML                    `yaml:"metrics"`         // M1, D-174: thresholds
}

type muteYAML struct {
	Until  string `yaml:"until"`
	Reason string `yaml:"reason"`
}

// Mute silences the reachability warnings of an agent until a time (prompt 6.23).
type Mute struct {
	Until  time.Time `json:"until"`
	Reason string    `json:"reason,omitempty"`
}

// Active reports whether the mute is in effect at now.
func (m *Mute) Active(now time.Time) bool {
	return m != nil && now.Before(m.Until)
}

// Problem is a settings file that cannot be read.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"` // from the YAML parser or the checks, with the line; never a secret
}

// Config is the effective content of all settings files of one commit.
type Config struct {
	Commit string
	// SiteOf maps an agent to its site: the site of its machine, else the one in
	// sites.<site>.agents (6.24). For the scope of tokens use ScopeSite (D-98).
	SiteOf    map[string]string
	Sites     []string                // all sites, sorted: those in sites and those of machines
	Mutes     map[string]Mute         // agent → mute
	Access    map[string]Access       // host → how a person gets to it (D-145)
	Machines  map[string]Machine      // name → machine
	MachineOf map[string]AgentMachine // agent → its machine as written
	Problems  []Problem
	Notes     []Note // contradictions between the files (D-94)

	redactGlobal []string            // redact_patterns of the global file
	redactAgent  map[string][]string // agent → its own redact_patterns
	zoneSite     map[string]string   // site → timezone
	zoneAgent    map[string]string   // agent → its own timezone
	ipPlan       *IPPlan
	graph        GraphSettings
	colorsGlobal map[string]string            // network → colour
	colorsAgent  map[string]map[string]string // agent → network → colour
	machineAt    map[string]string            // machine → where it is written
	siteConflict map[string]bool              // agent → its sites entry contradicts its machine
	routes       routeSettings                // internet, vpn_cidrs, proxies, auth_providers (A4.3.1)
	metrics      metricsSettings              // thresholds of the metrics (D-174)

	files map[string]any // path → parsed content in effect (global, agentFile or stackFile)
}

// Empty is the configuration without any file.
func Empty() *Config {
	return &Config{SiteOf: map[string]string{}, Mutes: map[string]Mute{}, Access: map[string]Access{}, files: map[string]any{}, redactAgent: map[string][]string{},
		zoneSite: map[string]string{}, zoneAgent: map[string]string{}, graph: DefaultGraph, colorsAgent: map[string]map[string]string{},
		Machines: map[string]Machine{}, MachineOf: map[string]AgentMachine{}, machineAt: map[string]string{}, siteConflict: map[string]bool{}}
}

// SitePattern is the form of a site or machine name: like a stack name, and with dots, so that
// a host name such as pve-01.lan fits as a machine name. Only lowercase: the UI
// turns capitals into lowercase while typing, the file and the API take lowercase only.
var SitePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)

// Load reads every settings file of snap. A file that cannot be read keeps the content it
// had in prev, if any.
func Load(ctx context.Context, snap *repo.Snapshot, prev *Config) (*Config, error) {
	c := Empty()
	if snap == nil {
		return c, nil
	}
	c.Commit = snap.Commit
	files, problems, err := snap.ReadFiles(ctx, func(p string) bool {
		if _, _, ok := stackOf(p); ok {
			return true
		}
		return p == GlobalPath || (strings.Count(p, "/") == 1 && strings.HasSuffix(p, "/"+FileName))
	})
	if err != nil {
		return nil, err
	}
	for p, perr := range problems {
		c.problem(p, perr.Error(), prev)
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if p == GlobalPath {
			g, err := parseGlobal(files[p])
			if err != nil {
				c.problem(p, err.Error(), prev)
				continue
			}
			c.files[p] = g
			continue
		}
		if _, _, ok := stackOf(p); ok {
			st, err := parseStack(files[p])
			if err != nil {
				c.problem(p, err.Error(), prev)
				continue
			}
			c.files[p] = st
			continue
		}
		agent := strings.TrimSuffix(p, "/"+FileName)
		if names.Agent(agent) != nil {
			continue // not a folder of an agent, for example _stacks
		}
		a, err := parseAgent(files[p])
		if err != nil {
			c.problem(p, err.Error(), prev)
			continue
		}
		c.files[p] = a
	}
	c.derive()
	return c, nil
}

// problem records a file that cannot be read and keeps its previous content.
func (c *Config) problem(p, msg string, prev *Config) {
	c.Problems = append(c.Problems, Problem{Path: p, Message: msg})
	if prev != nil {
		if old, ok := prev.files[p]; ok {
			c.files[p] = old
		}
	}
}

func (c *Config) derive() {
	sites := map[string]bool{}
	g, _ := c.files[GlobalPath].(*global)
	if g != nil {
		c.redactGlobal = g.RedactPatterns
		c.colorsGlobal = g.NetworkColors
		if g.IPPlan != nil {
			c.ipPlan, _ = g.IPPlan.Compile() // checked in parseGlobal
		}
		if g.Graph != nil {
			c.graph, _ = g.Graph.compile()
		}
		for name, s := range g.Sites {
			sites[name] = true
			if s.Timezone != "" {
				c.zoneSite[name] = s.Timezone
			}
			for _, a := range s.Agents {
				c.SiteOf[a] = name
			}
		}
	}
	for s := range sites {
		c.Sites = append(c.Sites, s)
	}
	sort.Strings(c.Sites)
	agentFiles := map[string]*agentFile{}
	for p, f := range c.files {
		a, ok := f.(*agentFile)
		if !ok {
			continue
		}
		agentFiles[strings.TrimSuffix(p, "/"+FileName)] = a
		if len(a.NetworkColors) > 0 {
			c.colorsAgent[strings.TrimSuffix(p, "/"+FileName)] = a.NetworkColors
		}
		if len(a.RedactPatterns) > 0 {
			c.redactAgent[strings.TrimSuffix(p, "/"+FileName)] = a.RedactPatterns
		}
		if a.Timezone != "" {
			c.zoneAgent[strings.TrimSuffix(p, "/"+FileName)] = a.Timezone
		}
		if a.Access != nil {
			c.Access[strings.TrimSuffix(p, "/"+FileName)] = *a.Access
		}
		if a.Mute == nil {
			continue
		}
		until, err := parseUntil(a.Mute.Until)
		if err != nil {
			continue // checked in parseAgent
		}
		c.Mutes[strings.TrimSuffix(p, "/"+FileName)] = Mute{Until: until, Reason: a.Mute.Reason}
	}
	c.deriveMachines(g, agentFiles)
	c.deriveRoutes(g, agentFiles)
	c.deriveMetrics(g, agentFiles)
	sort.Slice(c.Problems, func(i, j int) bool { return c.Problems[i].Path < c.Problems[j].Path })
}

// RedactPatterns returns the additions to the built-in patterns that hide values on agent
// (prompt 6.18): those of the global file, then those of the agent's file, without
// repetition. The built-in patterns cannot be removed.
func (c *Config) RedactPatterns(agent string) []string {
	var out []string
	for _, p := range append(slices.Clone(c.redactGlobal), c.redactAgent[agent]...) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// Timezone returns the time zone of a host (prompt 8.1): the one of its own file, else
// the one of its site; "" if neither names one.
func (c *Config) Timezone(agent string) string {
	if z, ok := c.zoneAgent[agent]; ok {
		return z
	}
	return c.zoneSite[c.SiteOf[agent]]
}

// SiteTimezone returns the time zone written for a site (prompt 8.1), or "".
func (c *Config) SiteTimezone(site string) string {
	return c.zoneSite[site]
}

// CheckTimezone accepts an IANA name of a time zone, such as Europe/Berlin (D-84). The
// names come with the program (time/tzdata), so the check does not depend on the image.
func CheckTimezone(name string) error {
	if name == "" || name == "Local" || len(name) > 64 || strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
		return errors.New("not an IANA time zone name such as Europe/Berlin")
	}
	if _, err := time.LoadLocation(name); err != nil {
		return errors.New("not an IANA time zone name such as Europe/Berlin")
	}
	return nil
}

// checkRedact checks redact_patterns of one file.
func checkRedact(patterns []string) error {
	if len(patterns) > redact.MaxPatterns {
		return fmt.Errorf("redact_patterns: at most %d patterns", redact.MaxPatterns)
	}
	for _, p := range patterns {
		if err := redact.CheckPattern(p); err != nil {
			return fmt.Errorf("redact_patterns: %v", err)
		}
	}
	return nil
}

// blank reports whether data holds no YAML document, only comments and empty lines.
func blank(data []byte) bool {
	for line := range strings.SplitSeq(string(data), "\n") {
		t := strings.TrimSpace(line)
		if t != "" && !strings.HasPrefix(t, "#") {
			return false
		}
	}
	return true
}

// plainKeys refuses keys that are not plain, non-empty texts, at every level: a null key or a
// sequence as key would slip past the check of known fields. Anchors and aliases are refused
// too: the settings files are small, and rosdock rewrites them (D-48).
func plainKeys(data []byte) error {
	doc, err := yamlx.Parse(data, limits)
	if err != nil {
		return err
	}
	var walk func(n *yaml.Node) error
	walk = func(n *yaml.Node) error {
		if n.Kind == yaml.AliasNode || n.Anchor != "" {
			return fmt.Errorf("line %d: anchors and aliases are not allowed in %s", n.Line, FileName)
		}
		if n.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(n.Content); i += 2 {
				k := n.Content[i]
				if k.Kind != yaml.ScalarNode || k.Tag != "!!str" || k.Value == "" {
					return fmt.Errorf("line %d: keys must be plain names", k.Line)
				}
			}
		}
		for _, c := range n.Content {
			if err := walk(c); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(doc)
}

// plainText refuses invalid UTF-8 and control characters other than tab and line breaks,
// which YAML does not allow, also in comments.
func plainText(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("not valid UTF-8")
	}
	for i, c := range string(data) {
		if (c < 0x20 && c != '\t' && c != '\n' && c != '\r') || c == 0x7f || (c >= 0x80 && c < 0xa0) || c == '\ufeff' && i > 0 {
			return errors.New("contains a control character")
		}
	}
	return nil
}

func parseGlobal(data []byte) (*global, error) {
	g := &global{}
	if err := plainText(data); err != nil {
		return nil, err
	}
	if blank(data) {
		return g, nil
	}
	if err := plainKeys(data); err != nil {
		return nil, err
	}
	if err := yamlx.Decode(data, g, limits); err != nil {
		return nil, err
	}
	if err := checkRedact(g.RedactPatterns); err != nil {
		return nil, err
	}
	if g.IPPlan != nil {
		if _, err := g.IPPlan.Compile(); err != nil {
			return nil, err
		}
	}
	if g.Graph != nil {
		if _, err := g.Graph.compile(); err != nil {
			return nil, err
		}
	}
	if err := checkColors(g.NetworkColors); err != nil {
		return nil, err
	}
	if err := checkMachines(g); err != nil {
		return nil, err
	}
	if err := checkRouteKeys(g.Internet, g.VPNCIDRs, g.AuthProviders); err != nil {
		return nil, err
	}
	if err := checkIgnore(g.Ignore, false); err != nil {
		return nil, err
	}
	if err := checkRegistries(g.Registries); err != nil {
		return nil, err
	}
	if g.Updates != nil {
		if _, err := g.Updates.compile(); err != nil {
			return nil, err
		}
	}
	if err := checkChangelogs(g.Changelogs); err != nil {
		return nil, err
	}
	if err := checkCommands(g.UpdateCommands); err != nil {
		return nil, err
	}
	if g.DNSCheck != nil {
		// Written by hand the list may be in any order and case; it is checked here, once per
		// file, not each time the settings are read (D-186).
		g.DNSCheck.AlsoFrom = orderDNSAlsoFrom(g.DNSCheck.AlsoFrom)
		if err := CheckDNSAlsoFrom(g.DNSCheck.AlsoFrom); err != nil {
			return nil, err
		}
	}
	if _, err := g.DNSCheck.compile(); err != nil {
		return nil, err
	}
	if err := g.Queue.check(); err != nil {
		return nil, err
	}
	if err := g.Watch.check(); err != nil {
		return nil, err
	}
	if _, err := g.Metrics.compile(); err != nil {
		return nil, err
	}
	seen := map[string]string{}
	for name, s := range g.Sites {
		if !SitePattern.MatchString(name) {
			return nil, fmt.Errorf("sites: %q is not a valid site name (a-z, 0-9, _ and -, at most 63 characters)", name)
		}
		if s.Timezone != "" {
			if err := CheckTimezone(s.Timezone); err != nil {
				return nil, fmt.Errorf("sites.%s.timezone: %v", name, err)
			}
		}
		if err := checkRouteKeys(s.Internet, s.VPNCIDRs, nil); err != nil {
			return nil, fmt.Errorf("sites.%s.%v", name, err)
		}
		if _, err := s.Metrics.compile(); err != nil {
			return nil, fmt.Errorf("sites.%s.%v", name, err)
		}
		for _, a := range s.Agents {
			if err := names.Agent(a); err != nil {
				return nil, fmt.Errorf("sites.%s.agents: %q is not a valid agent name", name, a)
			}
			if other, ok := seen[a]; ok && other != name {
				return nil, fmt.Errorf("sites: agent %q is in two sites, %s and %s", a, other, name)
			}
			seen[a] = name
		}
	}
	return g, nil
}

func parseAgent(data []byte) (*agentFile, error) {
	a := &agentFile{}
	if err := plainText(data); err != nil {
		return nil, err
	}
	if blank(data) {
		return a, nil
	}
	if err := plainKeys(data); err != nil {
		return nil, err
	}
	if err := yamlx.Decode(data, a, limits); err != nil {
		return nil, err
	}
	if err := checkRedact(a.RedactPatterns); err != nil {
		return nil, err
	}
	if a.Timezone != "" {
		if err := CheckTimezone(a.Timezone); err != nil {
			return nil, fmt.Errorf("timezone: %v", err)
		}
	}
	if err := checkColors(a.NetworkColors); err != nil {
		return nil, err
	}
	if a.DNSCheck != nil {
		if err := CheckDNSSkip(a.DNSCheck.Skip); err != nil {
			return nil, err
		}
		if err := CheckDNSNames(a.DNSCheck.Target, a.DNSCheck.Names); err != nil {
			return nil, err
		}
	}
	if a.Machine != nil {
		if err := a.Machine.Check(); err != nil {
			return nil, err
		}
	}
	if err := checkRouteKeys(a.Internet, a.VPNCIDRs, a.AuthProviders); err != nil {
		return nil, err
	}
	if err := checkProxies(a.Proxies); err != nil {
		return nil, err
	}
	if err := checkIgnore(a.Ignore, true); err != nil {
		return nil, err
	}
	if err := checkMoved(a.MovedSecrets); err != nil {
		return nil, err
	}
	if _, err := a.Metrics.compile(); err != nil {
		return nil, err
	}
	if a.Access != nil {
		if err := a.Access.Check(); err != nil {
			return nil, fmt.Errorf("access: %w", err)
		}
	}
	if a.Mute != nil {
		if _, err := parseUntil(a.Mute.Until); err != nil {
			return nil, fmt.Errorf("mute.until: %v", err)
		}
		if !OneLine(a.Mute.Reason) {
			return nil, fmt.Errorf("mute.reason: at most %d characters on one line", MaxReasonRunes)
		}
	}
	return a, nil
}

// parseUntil reads a time in RFC 3339, for example 2026-12-20T06:00:00Z.
func parseUntil(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, errors.New("must be a time such as 2026-12-20T06:00:00Z")
	}
	return t.UTC(), nil
}

// ErrUnreadableEdit: an edit would give a file that rosdock cannot read again. go-yaml writes a few
// hand-written forms back differently from how it read them, such as an empty value with a tag or a
// comment (found by FuzzEdit); rather than commit such a file, the edit fails and the file stays.
var ErrUnreadableEdit = errors.New("the changed file could not be read again, so it was not written; check the file by hand")

// checkedGlobal passes on the result of an edit of the global file only if it can be read again.
func checkedGlobal(out []byte, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	if _, err := parseGlobal(out); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadableEdit, err)
	}
	return out, nil
}

// checkedAgent is checkedGlobal for the file of an agent.
func checkedAgent(out []byte, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	if _, err := parseAgent(out); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadableEdit, err)
	}
	return out, nil
}

// NewAgentFile is the settings file of a new agent.
func NewAgentFile(agent string) []byte {
	line := SchemaLine(SchemaAgent, SchemaRef(version.Version)) + "\n"
	if names.Agent(agent) != nil {
		return []byte("# rosdock: settings of an agent\n" + line) // a name never becomes a line of YAML
	}
	return []byte("# rosdock: settings of the agent " + agent + "\n" + line)
}

// NewGlobalFile is the start of a new global settings file, with the line of its schema
// (D-168) like a new file of an agent.
func NewGlobalFile() []byte {
	return []byte("# rosdock: global settings\n" + SchemaLine(SchemaGlobal, SchemaRef(version.Version)) + "\n")
}

// AddToSite returns the global file with agent added to the agents of site. Comments and
// order stay; the indentation becomes 2 spaces (D-48). The agent must not be in another site.
func AddToSite(data []byte, siteName, agent string) ([]byte, error) {
	if !SitePattern.MatchString(siteName) {
		return nil, errors.New("invalid site name")
	}
	if names.Agent(agent) != nil {
		return nil, errors.New("invalid agent name") // the reader would refuse the whole file
	}
	g, err := parseGlobal(data)
	if err != nil {
		return nil, err
	}
	for name, s := range g.Sites {
		if slices.Contains(s.Agents, agent) {
			if name == siteName {
				return data, nil
			}
			return nil, fmt.Errorf("agent %q is already in site %s", agent, name)
		}
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	sites := child(root, "sites", yaml.MappingNode)
	s := child(sites, siteName, yaml.MappingNode)
	agents := child(s, "agents", yaml.SequenceNode)
	agents.Content = append(agents.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: agent})
	return checkedGlobal(dump(doc))
}

// SetSite returns the global file with agent in the agents of site and of no other site;
// site "" takes it out of every site (D-93). A site left without any key is removed;
// comments and order of the rest stay.
func SetSite(data []byte, siteName, agent string) ([]byte, error) {
	if siteName != "" && !SitePattern.MatchString(siteName) {
		return nil, errors.New("invalid site name")
	}
	if names.Agent(agent) != nil {
		return nil, errors.New("invalid agent name")
	}
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	if sites := lookup(root, "sites"); sites != nil && sites.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(sites.Content); {
			s := sites.Content[i+1]
			if ag := lookup(s, "agents"); s.Kind == yaml.MappingNode && ag != nil && ag.Kind == yaml.SequenceNode {
				ag.Content = slices.DeleteFunc(ag.Content, func(n *yaml.Node) bool { return n.Value == agent })
				if len(ag.Content) == 0 && sites.Content[i].Value != siteName {
					remove(s, "agents")
				}
				if len(s.Content) == 0 && sites.Content[i].Value != siteName {
					remove(sites, sites.Content[i].Value)
					continue
				}
			}
			i += 2
		}
		if len(sites.Content) == 0 && siteName == "" {
			remove(root, "sites")
		}
	}
	if siteName != "" {
		ag := child(child(child(root, "sites", yaml.MappingNode), siteName, yaml.MappingNode), "agents", yaml.SequenceNode)
		ag.Content = append(ag.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: agent})
	}
	return checkedGlobal(finish(data, doc, root))
}

// SetMute returns the agent's file with the mute set.
func SetMute(data []byte, m Mute) ([]byte, error) {
	if _, err := parseAgent(data); err != nil {
		return nil, err
	}
	if !OneLine(m.Reason) {
		return nil, fmt.Errorf("reason: at most %d characters on one line", MaxReasonRunes)
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	remove(root, "mute")
	mute := child(root, "mute", yaml.MappingNode)
	mute.Content = append(mute.Content, scalar("until"), &yaml.Node{Kind: yaml.ScalarNode, Value: m.Until.UTC().Format(time.RFC3339)})
	if m.Reason != "" {
		mute.Content = append(mute.Content, scalar("reason"), &yaml.Node{Kind: yaml.ScalarNode, Value: m.Reason, Style: yaml.DoubleQuotedStyle})
	}
	return checkedAgent(dump(doc))
}

// ClearMute returns the agent's file without a mute.
func ClearMute(data []byte) ([]byte, error) {
	if _, err := parseAgent(data); err != nil {
		return nil, err
	}
	if blank(data) {
		return data, nil
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	remove(root, "mute")
	return checkedAgent(finish(data, doc, root))
}

// mapping parses data into a document whose root is a mapping; a blank file gives an empty
// mapping that keeps the comments of the file at its head.
func mapping(data []byte) (*yaml.Node, *yaml.Node, error) {
	if blank(data) {
		root := &yaml.Node{Kind: yaml.MappingNode, HeadComment: strings.TrimRight(string(data), "\n")}
		return &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{root}}, root, nil
	}
	doc, err := yamlx.Parse(data, limits)
	if err != nil {
		return nil, nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, errors.New("the file is not a mapping")
	}
	return doc, doc.Content[0], nil
}

// scalar is a string node, used for keys. The tag makes yaml quote a name such as 2024, true or
// 1e3, which would read back as a number or a bool.
func scalar(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
}

// child returns the value of key in the mapping m, creating it with kind if missing. A null
// value is replaced.
func child(m *yaml.Node, key string, kind yaml.Kind) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			v := m.Content[i+1]
			if v.Kind != kind {
				v.Kind, v.Tag, v.Value, v.Content, v.Style = kind, "", "", nil, 0
			}
			return v
		}
	}
	v := &yaml.Node{Kind: kind}
	m.Content = append(m.Content, scalar(key), v)
	return v
}

// remove drops key from the mapping m. A comment above the key moves to the next key, or
// to the mapping, so that the header of a file stays.
func remove(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value != key {
			continue
		}
		head := m.Content[i].HeadComment
		m.Content = append(m.Content[:i], m.Content[i+2:]...)
		if head != "" {
			if i < len(m.Content) {
				m.Content[i].HeadComment = strings.TrimSpace(head + "\n" + m.Content[i].HeadComment)
			} else {
				m.HeadComment = strings.TrimSpace(m.HeadComment + "\n" + head)
			}
		}
		return
	}
}

func dump(doc *yaml.Node) ([]byte, error) {
	out, err := yaml.Dump(doc, yaml.WithIndent(2))
	if err != nil {
		return nil, err
	}
	if len(out) > limits.MaxBytes {
		return nil, errors.New("the file would become too large")
	}
	return out, nil
}

// FromFiles builds the configuration from the contents of settings files, keyed by their
// path in the repository, without a repository: for tests of other packages. A file that
// cannot be read is an error.
func FromFiles(files map[string]string) (*Config, error) {
	c := Empty()
	for p, src := range files {
		if p == GlobalPath {
			g, err := parseGlobal([]byte(src))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			c.files[p] = g
			continue
		}
		if _, _, ok := stackOf(p); ok {
			st, err := parseStack([]byte(src))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			c.files[p] = st
			continue
		}
		a, err := parseAgent([]byte(src))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		c.files[p] = a
	}
	c.derive()
	return c, nil
}
