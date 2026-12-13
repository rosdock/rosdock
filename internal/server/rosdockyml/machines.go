package rosdockyml

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"

	"go.yaml.in/yaml/v4"
)

// Machines and guests (prompt 6.24, D-81, D-98): machines live in the global file, under
// machines or under sites.<site>.machines; the machine of an agent in the agent's file. The
// site of an agent comes from its machine; it is kept only on the server (D-93).

// Kinds of a guest, and of the place an agent runs.
const (
	KindVM        = "vm"
	KindLXC       = "lxc"
	KindBareMetal = "bare-metal"
)

// Limits of machines.
const (
	MaxMachines = 500
	MaxGuests   = 200
	MaxVMID     = 999_999_999 // Proxmox: 100 to 999 999 999
	MinVMID     = 100
)

var guestName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)

// MachineSettings is a machine as written in the file and sent by the UI.
type MachineSettings struct {
	Site   string  `yaml:"site,omitempty" json:"site"`
	Guests []Guest `yaml:"guests,omitempty" json:"guests"`
}

// Guest is a VM or LXC container without rosdock, entered by hand (6.24).
type Guest struct {
	Name string `yaml:"name" json:"name"`
	Kind string `yaml:"kind,omitempty" json:"kind,omitempty"`
	VMID int    `yaml:"vmid,omitempty" json:"vmid,omitempty"`
}

// AgentMachine is the key machine in the file of an agent.
type AgentMachine struct {
	Name string `yaml:"name" json:"name"`
	Kind string `yaml:"kind,omitempty" json:"kind,omitempty"`
	VMID int    `yaml:"vmid,omitempty" json:"vmid,omitempty"`
}

// Machine is a machine in effect.
type Machine struct {
	Name   string  `json:"name"`
	Site   string  `json:"site,omitempty"`
	Guests []Guest `json:"guests"`
	// InSite: the machine is written under sites.<site>.machines, not under machines.
	InSite bool `json:"-"`
}

// Note is a contradiction between settings files that the files do not show on their own.
// It becomes a finding in A4.3 (D-94); until then the UI shows it as a note.
type Note struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params"`
}

// Codes of notes.
const (
	NoteMachineTwice   = "machine.duplicate"      // machine, first, second
	NoteMachineUnknown = "machine.unknown"        // agent, machine
	NoteSiteConflict   = "site.conflict"          // agent, site, machine, machine_site
	NoteVMIDTwice      = "machine.vmid_duplicate" // machine, vmid, first, second
)

// NoteCodes lists the parameters of every note, for the check of the UI texts (notes.<code>).
var NoteCodes = map[string][]string{
	NoteMachineTwice:   {"machine", "first", "second"},
	NoteMachineUnknown: {"agent", "machine"},
	NoteSiteConflict:   {"agent", "site", "machine", "machine_site"},
	NoteVMIDTwice:      {"machine", "vmid", "first", "second"},
}

// CheckMachineName accepts the name of a machine: the rule of site names (D-98).
func CheckMachineName(name string) error {
	if !SitePattern.MatchString(name) {
		return fmt.Errorf("%q is not a valid machine name (a-z, 0-9, _ and -, at most 63 characters)", name)
	}
	return nil
}

// Check checks a machine as written.
func (m MachineSettings) Check() error {
	if m.Site != "" && !SitePattern.MatchString(m.Site) {
		return fmt.Errorf("site: %q is not a valid site name", m.Site)
	}
	if len(m.Guests) > MaxGuests {
		return fmt.Errorf("guests: at most %d", MaxGuests)
	}
	byName, byID := map[string]bool{}, map[int]bool{}
	for _, g := range m.Guests {
		if !guestName.MatchString(g.Name) {
			return fmt.Errorf("guests: %q is not a valid guest name", g.Name)
		}
		if g.Kind != "" && g.Kind != KindVM && g.Kind != KindLXC {
			return fmt.Errorf("guests.%s.kind: vm or lxc", g.Name)
		}
		if err := checkVMID(g.VMID); err != nil {
			return fmt.Errorf("guests.%s.vmid: %v", g.Name, err)
		}
		if byName[g.Name] || (g.VMID != 0 && byID[g.VMID]) {
			return fmt.Errorf("guests: %s comes twice", g.Name)
		}
		byName[g.Name] = true
		if g.VMID != 0 {
			byID[g.VMID] = true
		}
	}
	return nil
}

func checkVMID(id int) error {
	if id != 0 && (id < MinVMID || id > MaxVMID) {
		return fmt.Errorf("from %d to %d", MinVMID, MaxVMID)
	}
	return nil
}

// Check checks the machine of an agent.
func (a AgentMachine) Check() error {
	if err := CheckMachineName(a.Name); err != nil {
		return fmt.Errorf("machine.name: %v", err)
	}
	switch a.Kind {
	case "", KindVM, KindLXC:
	case KindBareMetal:
		if a.VMID != 0 {
			return errors.New("machine.vmid: only for vm and lxc")
		}
	default:
		return errors.New("machine.kind: vm, lxc or bare-metal")
	}
	if err := checkVMID(a.VMID); err != nil {
		return fmt.Errorf("machine.vmid: %v", err)
	}
	return nil
}

// checkMachines checks the machines of the global file.
func checkMachines(g *global) error {
	n := len(g.Machines)
	for name, s := range g.Machines {
		if err := CheckMachineName(name); err != nil {
			return fmt.Errorf("machines: %v", err)
		}
		if err := s.Check(); err != nil {
			return fmt.Errorf("machines.%s.%v", name, err)
		}
	}
	for site, st := range g.Sites {
		n += len(st.Machines)
		for name, s := range st.Machines {
			if err := CheckMachineName(name); err != nil {
				return fmt.Errorf("sites.%s.machines: %v", site, err)
			}
			if s.Site != "" && s.Site != site {
				return fmt.Errorf("sites.%s.machines.%s.site: the machine is written under site %s", site, name, site)
			}
			if err := s.Check(); err != nil {
				return fmt.Errorf("sites.%s.machines.%s.%v", site, name, err)
			}
		}
	}
	if n > MaxMachines {
		return fmt.Errorf("machines: at most %d", MaxMachines)
	}
	return nil
}

// deriveMachines fills machines, the machine and the site of every agent, and the notes.
// Callers have filled SiteOf from sites.<site>.agents.
func (c *Config) deriveMachines(g *global, agentFiles map[string]*agentFile) {
	add := func(name string, s MachineSettings, site string, inSite bool, where string) {
		if first, ok := c.machineAt[name]; ok {
			c.note(NoteMachineTwice, "machine", name, "first", first, "second", where)
			return
		}
		c.machineAt[name] = where
		c.Machines[name] = Machine{Name: name, Site: site, Guests: slices.Clone(s.Guests), InSite: inSite}
	}
	if g != nil {
		for _, name := range sortedKeys(g.Machines) {
			add(name, g.Machines[name], g.Machines[name].Site, false, "machines")
		}
		for _, site := range sortedKeys(g.Sites) {
			ms := g.Sites[site].Machines
			for _, name := range sortedKeys(ms) {
				add(name, ms[name], site, true, "sites."+site+".machines")
			}
		}
	}
	listed := c.SiteOf
	c.SiteOf = make(map[string]string, len(listed))
	for a, s := range listed {
		c.SiteOf[a] = s
	}
	vmids := map[string]map[int]string{} // machine → vmid → guest or agent
	for _, name := range sortedKeys(c.Machines) {
		vmids[name] = map[int]string{}
		for _, gu := range c.Machines[name].Guests {
			if gu.VMID != 0 {
				vmids[name][gu.VMID] = gu.Name
			}
		}
	}
	for _, agent := range sortedKeys(agentFiles) {
		am := agentFiles[agent].Machine
		if am == nil {
			continue
		}
		c.MachineOf[agent] = *am
		m, ok := c.Machines[am.Name]
		if !ok {
			c.note(NoteMachineUnknown, "agent", agent, "machine", am.Name)
			continue
		}
		if am.VMID != 0 {
			if other, ok := vmids[am.Name][am.VMID]; ok {
				c.note(NoteVMIDTwice, "machine", am.Name, "vmid", strconv.Itoa(am.VMID), "first", other, "second", agent)
			} else {
				vmids[am.Name][am.VMID] = agent
			}
		}
		if m.Site == "" {
			continue
		}
		if s := listed[agent]; s != "" && s != m.Site {
			c.note(NoteSiteConflict, "agent", agent, "site", s, "machine", m.Name, "machine_site", m.Site)
			c.siteConflict[agent] = true
		}
		c.SiteOf[agent] = m.Site
	}
	sites := map[string]bool{}
	for _, s := range c.Sites {
		sites[s] = true
	}
	for _, m := range c.Machines {
		if m.Site != "" && !sites[m.Site] {
			sites[m.Site] = true
			c.Sites = append(c.Sites, m.Site)
		}
	}
	sort.Strings(c.Sites)
}

func (c *Config) note(code string, kv ...string) {
	p := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		p[kv[i]] = kv[i+1]
	}
	c.Notes = append(c.Notes, Note{Code: code, Params: p})
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ScopeSite returns the site of an agent for the scope of machine tokens: its site, or ""
// if the site in sites contradicts the site of its machine (D-98, the safe direction).
func (c *Config) ScopeSite(agent string) string {
	if c.siteConflict[agent] {
		return ""
	}
	return c.SiteOf[agent]
}

// AgentsOfMachine returns the agents whose file names the machine, sorted.
func (c *Config) AgentsOfMachine(machine string) []string {
	var out []string
	for a, m := range c.MachineOf {
		if m.Name == machine {
			out = append(out, a)
		}
	}
	sort.Strings(out)
	return out
}

// ErrMachineInUse is returned when a machine that agents point to is deleted.
var ErrMachineInUse = errors.New("agents point to the machine")

// SetMachine returns the global file with the machine set. A machine written under
// sites.<site>.machines stays there while its site stays; with another site, or without
// one, it moves to machines (D-98).
func SetMachine(data []byte, name string, m MachineSettings) ([]byte, error) {
	if err := CheckMachineName(name); err != nil {
		return nil, err
	}
	if err := m.Check(); err != nil {
		return nil, err
	}
	g, err := parseGlobal(data)
	if err != nil {
		return nil, err
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	n, err := encode(m)
	if err != nil {
		return nil, err
	}
	// A machine written in several places (note machine.duplicate) keeps one: the block
	// of its site if it has one, otherwise machines. Sorted, so the result never depends
	// on the order of a map.
	inPlace := false
	for _, site := range sortedKeys(g.Sites) {
		if _, ok := g.Sites[site].Machines[name]; !ok {
			continue
		}
		ms := lookup(lookup(lookup(root, "sites"), site), "machines")
		if m.Site == site {
			b, err := encode(MachineSettings{Guests: m.Guests}) // the block names the site
			if err != nil {
				return nil, err
			}
			*lookup(ms, name) = *b
			inPlace = true
			continue
		}
		remove(ms, name)
		if len(ms.Content) == 0 {
			remove(lookup(lookup(root, "sites"), site), "machines")
		}
	}
	if inPlace {
		if ms := lookup(root, "machines"); ms != nil && ms.Kind == yaml.MappingNode {
			remove(ms, name)
			if len(ms.Content) == 0 {
				remove(root, "machines")
			}
		}
	} else {
		if len(g.Machines) >= MaxMachines {
			if _, ok := g.Machines[name]; !ok {
				return nil, fmt.Errorf("machines: at most %d", MaxMachines)
			}
		}
		ms := child(root, "machines", yaml.MappingNode)
		if old := lookup(ms, name); old != nil {
			*old = *n
		} else {
			ms.Content = append(ms.Content, scalar(name), n)
		}
	}
	out, err := dump(doc)
	if err != nil {
		return nil, err
	}
	if _, err := parseGlobal(out); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteMachine returns the global file without the machine, wherever it is written.
// agents are the agents that point to it; with any, the machine stays (D-98).
func DeleteMachine(data []byte, name string, agents []string) ([]byte, error) {
	if len(agents) > 0 {
		return nil, ErrMachineInUse
	}
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	doc, root, err := mapping(data)
	if err != nil {
		return nil, err
	}
	if ms := lookup(root, "machines"); ms != nil && ms.Kind == yaml.MappingNode {
		remove(ms, name)
		if len(ms.Content) == 0 {
			remove(root, "machines")
		}
	}
	if sites := lookup(root, "sites"); sites != nil && sites.Kind == yaml.MappingNode {
		for i := 1; i < len(sites.Content); i += 2 {
			s := sites.Content[i]
			if s.Kind != yaml.MappingNode {
				continue
			}
			if ms := lookup(s, "machines"); ms != nil && ms.Kind == yaml.MappingNode {
				remove(ms, name)
				if len(ms.Content) == 0 {
					remove(s, "machines")
				}
			}
		}
	}
	return finish(data, doc, root)
}

// SetAgentMachine returns the file of an agent with its machine set.
func SetAgentMachine(data []byte, m AgentMachine) ([]byte, error) {
	if err := m.Check(); err != nil {
		return nil, err
	}
	if _, err := parseAgent(data); err != nil {
		return nil, err
	}
	return setKey(data, "machine", m, false)
}

// ClearAgentMachine returns the file of an agent without a machine.
func ClearAgentMachine(data []byte) ([]byte, error) {
	if _, err := parseAgent(data); err != nil {
		return nil, err
	}
	if blank(data) {
		return data, nil
	}
	return setKey(data, "machine", nil, true)
}

func encode(v any) (*yaml.Node, error) {
	var n yaml.Node
	if err := n.Encode(v); err != nil {
		return nil, err
	}
	return &n, nil
}
