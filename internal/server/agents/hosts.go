package agents

import (
	"slices"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// HostInfo is what the host pages show about a host, an agent or the server's own host,
// without its state.
type HostInfo struct {
	Name        string           `json:"name"`
	Own         bool             `json:"own,omitzero"` // the server's own host (ROSDOCK_CORE_HOST_NAME)
	Site        string           `json:"site,omitempty"`
	Reach       Reach            `json:"reach"`
	Since       time.Time        `json:"since,omitzero"`
	LastContact time.Time        `json:"last_contact,omitzero"`
	Muted       *rosdockyml.Mute `json:"muted,omitempty"`
	Version     string           `json:"version,omitempty"`
	Platform    string           `json:"platform,omitempty"`
	ClockSkew   int              `json:"clock_skew_seconds,omitempty"`
	Collected   time.Time        `json:"collected,omitzero"` // time of the state
	Timezone    string           `json:"timezone,omitempty"` // from _rosdock.yml (prompt 8.1); "" if none is set
	// Machine is the machine the host runs on, as its file names it (6.24); nil without.
	Machine *rosdockyml.AgentMachine `json:"machine,omitempty"`
}

// HostState is a host with its last state; Objects is nil before the first delivery and is
// shared: callers must not change it.
type HostState struct {
	Info    HostInfo
	Objects *protocol.StateObjects
	Stacks  Stacks
}

// hostInfo describes a. Callers hold r.mu.
func (r *Registry) hostInfo(a *agent, now time.Time) HostInfo {
	in := HostInfo{Name: a.name, Site: r.config.SiteOf[a.name], Version: a.version, Platform: a.platform,
		ClockSkew: int(a.clockSkew.Seconds()), Collected: a.collected, Timezone: r.config.Timezone(a.name)}
	if m, ok := r.config.MachineOf[a.name]; ok {
		in.Machine = &m
	}
	if a == r.local {
		// In-process: reachable while the server runs; only Docker can be missing.
		in.Own, in.Reach = true, Connected
		if a.dockerKnown && !a.dockerOK {
			in.Reach = DockerMissing
		}
		return in
	}
	in.Reach, in.Since, in.LastContact = r.reachOf(a, now), a.reachSince, a.lastContact
	if m, ok := r.config.Mutes[a.name]; ok {
		mm := m
		in.Muted = &mm
	}
	return in
}

// Host returns one host, an agent or the server's own host, with its last state.
func (r *Registry) Host(name string) (HostState, error) {
	now := r.o.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.host(name)
	if a == nil {
		return HostState{}, ErrNotFound
	}
	return HostState{Info: r.hostInfo(a, now), Objects: a.objects, Stacks: a.stacks.state()}, nil
}

// Remote returns the names of the agents that can take jobs, sorted: enrolled, with a key, not
// the server's own host.
func (r *Registry) Remote() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.byName))
	for name, a := range r.byName {
		if a.key != nil && a != r.local {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// Hosts returns every host: the server's own host and every agent, in no order.
func (r *Registry) Hosts() []HostState {
	now := r.o.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]HostState, 0, len(r.byName)+1)
	if r.local != nil {
		out = append(out, HostState{Info: r.hostInfo(r.local, now), Objects: r.local.objects, Stacks: r.local.stacks.state()})
	}
	for _, a := range r.byName {
		out = append(out, HostState{Info: r.hostInfo(a, now), Objects: a.objects, Stacks: a.stacks.state()})
	}
	return out
}
