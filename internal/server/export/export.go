// Package export builds the export of the UI (prompt 6.17, D-140): the data set
// rosdock-export/2 of one host, a choice of hosts or all hosts, from the data the graph, the
// routes and the findings show. The browser saves it as JSON or draws SVG and PNG from it with
// the layout of the screen. Anonymised, every name, address, domain and path is replaced
// before the data set leaves the server (anon.go, ipmap.go); docs/export.schema.json
// describes the format.
//
// No export holds a secret: no environment variables, no compose files, no commands. Labels
// are already hidden where their name says they hold one (prompt 6.18): the agent sends them
// so.
package export

import (
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/netview"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
	"github.com/rosdock/rosdock/internal/server/tasks"
)

// Format names the data set and its version. A change that a reader of version 2 cannot
// read gets a new version.
const Format = "rosdock-export/2"

// Scopes of an export.
const (
	ScopeHost      = "host"
	ScopeSelection = "selection"
	ScopeAll       = "all"
)

// AnonInstance is the name of the server in an anonymised export.
const AnonInstance = "rosdock"

// Export is the data set rosdock-export/2.
type Export struct {
	Format     string `json:"format"`
	Anonymized bool   `json:"anonymized"`
	// StackNames: the names of the stacks are the real ones; always true when not anonymised.
	StackNames bool      `json:"stack_names"`
	Instance   string    `json:"instance"` // the server's own host name; "rosdock" when anonymised
	Created    time.Time `json:"created"`
	Scope      string    `json:"scope"`
	// Graph are the settings of the graph, for the same layout as on the screen.
	Graph    rosdockyml.GraphSettings `json:"graph"`
	Purposes []Purpose                `json:"purposes"` // the purposes of the IP plan, in its order
	Hosts    []Host                   `json:"hosts"`
	// Findings are those of the settings, which belong to no host (D-94); only with scope all.
	Findings []Finding `json:"findings,omitzero"`
	// Tasks are the tasks (6.26): all of them with scope all, else those linked to a host of
	// the export. Never in an anonymised export: title and text are written freely.
	Tasks []Task `json:"tasks,omitzero"`
}

// Task is a task with its text (6.26).
type Task struct {
	ID       string       `json:"id"`
	Title    string       `json:"title"`
	Status   string       `json:"status"`
	Priority string       `json:"priority"`
	Tags     []string     `json:"tags"`
	Due      string       `json:"due,omitempty"`
	Repeat   string       `json:"repeat,omitempty"`
	Links    []tasks.Link `json:"links"`
	Created  tasks.Stamp  `json:"created"`
	Done     *tasks.Stamp `json:"done,omitempty"`
	Body     string       `json:"body"`
}

// Purpose is a purpose of the IP plan (D-67).
type Purpose struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	CIDR      string `json:"cidr"`
	Pattern   string `json:"pattern,omitempty"`
	Hub       string `json:"hub,omitempty"`
	Color     string `json:"color"`
	TextColor string `json:"text_color"`
}

// Host is one host with what its views show.
type Host struct {
	Name      string    `json:"name"`
	Site      string    `json:"site,omitempty"`
	Collected time.Time `json:"collected,omitzero"`
	// What the host list shows besides, for the table of the hosts.
	Reach      string           `json:"reach,omitempty"` // connected, delayed, unreachable, never, docker_missing, revoked
	Muted      bool             `json:"muted,omitzero"`  // its warnings are muted right now
	Own        bool             `json:"own,omitzero"`    // the host of the server itself
	Machine    *Machine         `json:"machine,omitempty"`
	Updates    *Updates         `json:"updates,omitempty"`
	Internet   netview.Internet `json:"internet"`
	Networks   []Network        `json:"networks"`
	Containers []Container      `json:"containers"`
	Volumes    []Volume         `json:"volumes"`
	Images     []Image          `json:"images"`
	Proxies    []Proxy          `json:"proxies"`
	Routes     []Route          `json:"routes"`
	Findings   []Finding        `json:"findings"`
}

// Machine is the machine a host runs on (6.24), as the host list shows it.
type Machine struct {
	Name string `json:"name"`
	Kind string `json:"kind,omitempty"` // vm, lxc or bare-metal
	VMID int    `json:"vmid,omitzero"`  // none when anonymised
}

// Updates counts the containers of a host with a newer image (D-139): a new image of the same
// tag or one pulled already, and a higher tag. A container counts once.
type Updates struct {
	Update int `json:"update"`
	Newer  int `json:"newer"`
}

// Network is a network with its place in the plan, also an empty one.
type Network struct {
	ID          string    `json:"id,omitempty"` // Docker's ID; none when anonymised
	Name        string    `json:"name"`
	Project     string    `json:"project,omitempty"`
	Driver      string    `json:"driver"`
	Internal    bool      `json:"internal,omitzero"`
	Subnets     []string  `json:"subnets"`
	Purpose     string    `json:"purpose"`
	Service     string    `json:"service,omitempty"`
	Hub         string    `json:"hub,omitempty"`
	Color       string    `json:"color"`
	ColorSource string    `json:"color_source"`
	TextColor   string    `json:"text_color"`
	Members     []string  `json:"members"`
	Names       []NetName `json:"names,omitzero"`
}

// NetName is an alias or an extra_hosts entry that leads to a member (D-124).
type NetName struct {
	Name       string `json:"name"`
	Container  string `json:"container,omitempty"`
	Source     string `json:"source"`
	From       string `json:"from,omitempty"`
	Address    string `json:"address,omitempty"`
	Fixed      bool   `json:"fixed,omitzero"`
	Protection string `json:"protection,omitempty"`
}

// Container is a container as the graph and the container view show it.
type Container struct {
	ID          string            `json:"id,omitempty"` // Docker's ID; none when anonymised
	Name        string            `json:"name"`
	Project     string            `json:"project,omitempty"`
	Service     string            `json:"service,omitempty"`
	Image       string            `json:"image"`
	State       string            `json:"state"`
	Health      string            `json:"health,omitempty"`
	Role        string            `json:"role,omitempty"`
	Shares      string            `json:"shares,omitempty"`
	NetworkMode string            `json:"network_mode,omitempty"`
	Networks    []Endpoint        `json:"networks"`
	Ports       []Port            `json:"ports"`
	Outbound    Outbound          `json:"outbound"`
	Reach       *netview.Reach    `json:"reach,omitempty"`
	Sleeping    bool              `json:"sleeping,omitzero"`
	Labels      map[string]string `json:"labels"`
	Mounts      []Mount           `json:"mounts"`
}

// Endpoint is the membership of a container in a network.
type Endpoint struct {
	Network string `json:"network"`
	IPv4    string `json:"ipv4,omitempty"`
	IPv6    string `json:"ipv6,omitempty"`
}

// Port is a port of a container with how far a published one reaches (6.19).
type Port struct {
	Port     int    `json:"port"`
	Proto    string `json:"proto"`
	HostIP   string `json:"host_ip,omitempty"`
	HostPort int    `json:"host_port,omitzero"`
	Exposure string `json:"exposure,omitempty"` // local, vpn, lan or internet; none when not published
}

// Outbound is how a container reaches the internet (D-66, D-74).
type Outbound struct {
	Mode      string      `json:"mode"`
	Via       []EgressVia `json:"via,omitzero"`
	Bypass    bool        `json:"bypass,omitzero"`
	ProxyVars []string    `json:"proxy_vars,omitzero"`
}

// EgressVia is an egress proxy a container reaches.
type EgressVia struct {
	Proxy   string `json:"proxy"`
	Network string `json:"network"`
	Online  bool   `json:"online"`
}

// Mount is a mount of a container.
type Mount struct {
	Type        string `json:"type"`
	Name        string `json:"name,omitempty"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination"`
	RW          bool   `json:"rw"`
}

// Volume is a volume with the containers that mount it.
type Volume struct {
	Name       string   `json:"name"`
	Driver     string   `json:"driver"`
	SizeBytes  int64    `json:"size_bytes"` // -1 while unknown
	Containers []string `json:"containers"`
}

// Image is an image on the host with the containers that use it.
type Image struct {
	ID         string    `json:"id,omitempty"` // none when anonymised
	Tags       []string  `json:"tags"`
	SizeBytes  int64     `json:"size_bytes"`
	Created    time.Time `json:"created,omitzero"` // none when anonymised
	Containers []string  `json:"containers"`
}

// Proxy is a reverse proxy of the host.
type Proxy struct {
	Container string     `json:"container"`
	Kind      string     `json:"kind"`
	Listeners []Listener `json:"listeners"`
	Exposure  string     `json:"exposure"`
}

// Listener is an entry point of a proxy and how far it reaches.
type Listener struct {
	Name     string `json:"name"`
	Port     int    `json:"port,omitzero"`
	Exposure string `json:"exposure"`
}

// Route is a route of a reverse proxy with its protection (6.15).
type Route struct {
	Proxy            string       `json:"proxy"`
	ProxyKind        string       `json:"proxy_kind"`
	Name             string       `json:"name,omitempty"`
	Proto            string       `json:"proto"`
	Hosts            []string     `json:"hosts"`
	Paths            []string     `json:"paths"`
	Rule             string       `json:"rule,omitempty"` // as written; none when anonymised
	Listeners        []string     `json:"listeners"`
	Target           Target       `json:"target"`
	Exposure         string       `json:"exposure"`
	ListenerExposure string       `json:"listener_exposure,omitempty"`
	Protection       []Protection `json:"protection"`
	State            string       `json:"state"`
	Kind             string       `json:"kind"`
	Source           string       `json:"source"`
	HealthOnly       bool         `json:"health_only,omitzero"`
	Sleeping         bool         `json:"sleeping,omitzero"`
	AppLoginKnown    bool         `json:"app_login_known,omitzero"`
}

// Target is where a route leads.
type Target struct {
	Container string `json:"container,omitempty"`
	Port      int    `json:"port,omitzero"`
	Address   string `json:"address,omitempty"`
	State     string `json:"state,omitempty"`
}

// Protection is one protection of a route.
type Protection struct {
	Kind     string `json:"kind"`
	Provider string `json:"provider,omitempty"`
	Reason   string `json:"reason,omitempty"` // none when anonymised
	Ranges   string `json:"ranges,omitempty"`
	Limit    string `json:"limit,omitempty"`
	Note     string `json:"note,omitempty"`
}

// Finding is a finding of the host, shown or hidden on purpose (docs/findings.md).
type Finding struct {
	Code      string            `json:"code"`
	Level     string            `json:"level"`
	Kind      string            `json:"kind"`
	Object    string            `json:"object"`
	Params    map[string]string `json:"params"`
	FirstSeen time.Time         `json:"first_seen,omitzero"` // none when anonymised
	LastSeen  time.Time         `json:"last_seen,omitzero"`  // none when anonymised
	Hidden    *Hidden           `json:"hidden,omitempty"`
}

// Hidden says that a finding was hidden on purpose.
type Hidden struct {
	By     string `json:"by"`
	Reason string `json:"reason,omitempty"` // none when anonymised
}

// HostInput is what the export of one host is built from.
type HostInput struct {
	Name      string
	Site      string
	Collected time.Time
	Reach     string
	Muted     bool
	Own       bool
	Machine   *Machine
	Updates   *Updates               // nil: not known
	Objects   *protocol.StateObjects // nil before the first delivery
	Routes    *routes.Host           // nil: no routes
	Findings  []findings.Finding
}

// Input is what an export is built from.
type Input struct {
	Instance string
	Scope    string
	Now      time.Time
	Config   *rosdockyml.Config
	Hosts    []HostInput
	Findings []findings.Finding // of the settings, for scope all
	Tasks    []*tasks.Task
}

// Build returns the data set with the real values.
func Build(in Input) *Export {
	e := &Export{Format: Format, StackNames: true, Instance: in.Instance, Created: in.Now.UTC().Truncate(time.Second),
		Scope: in.Scope, Graph: in.Config.Graph(), Purposes: []Purpose{}, Hosts: []Host{}}
	m := netview.Build("", nil, in.Config, nil)
	for _, p := range m.Purposes {
		e.Purposes = append(e.Purposes, Purpose(p))
	}
	for _, h := range in.Hosts {
		e.Hosts = append(e.Hosts, buildHost(h, in.Config))
	}
	if len(in.Findings) > 0 {
		e.Findings = buildFindings(in.Findings)
	}
	for _, t := range in.Tasks {
		e.Tasks = append(e.Tasks, Task{ID: t.ID, Title: t.Title, Status: t.Status, Priority: t.Priority, Tags: orEmpty(t.Tags),
			Due: t.Due, Repeat: t.Repeat, Links: linksOf(t.Links), Created: t.Created, Done: t.Done, Body: t.Body})
	}
	return e
}

func buildHost(h HostInput, cfg *rosdockyml.Config) Host {
	m := netview.Build(h.Name, h.Objects, cfg, h.Routes)
	out := Host{Name: h.Name, Site: h.Site, Collected: utc(h.Collected), Reach: h.Reach, Muted: h.Muted, Own: h.Own,
		Machine: h.Machine, Updates: h.Updates, Internet: m.Internet, Networks: []Network{},
		Containers: []Container{}, Volumes: []Volume{}, Images: []Image{}, Proxies: []Proxy{}, Routes: []Route{}, Findings: []Finding{}}
	for _, n := range m.Networks {
		nn := Network{ID: n.ID, Name: n.Name, Project: n.Project, Driver: n.Driver, Internal: n.Internal, Subnets: n.Subnets,
			Purpose: n.Purpose, Service: n.Service, Hub: n.Hub, Color: n.Color, ColorSource: n.ColorSource, TextColor: n.TextColor,
			Members: n.Members}
		for _, x := range n.Names {
			nn.Names = append(nn.Names, NetName(x))
		}
		out.Networks = append(out.Networks, nn)
	}
	raw := map[string]*protocol.Container{}
	if h.Objects != nil {
		for i := range h.Objects.Containers {
			raw[h.Objects.Containers[i].Name] = &h.Objects.Containers[i]
		}
	}
	vpn := cfg.VPNCIDRs(h.Name)
	for _, c := range m.Containers {
		out.Containers = append(out.Containers, buildContainer(c, raw[c.Name], m.Internet.Internet, vpn))
	}
	if h.Objects != nil {
		out.Volumes = volumes(h.Objects)
		out.Images = images(h.Objects)
	}
	if h.Routes != nil {
		for _, p := range h.Routes.Proxies {
			px := Proxy{Container: p.Container, Kind: p.Kind, Exposure: p.Exposure, Listeners: []Listener{}}
			for _, l := range p.Listeners {
				px.Listeners = append(px.Listeners, Listener{Name: l.Name, Port: l.Port, Exposure: l.Exposure})
			}
			out.Proxies = append(out.Proxies, px)
		}
		for _, r := range h.Routes.Routes {
			out.Routes = append(out.Routes, buildRoute(r))
		}
	}
	out.Findings = buildFindings(h.Findings)
	return out
}

func buildFindings(list []findings.Finding) []Finding {
	out := []Finding{}
	for _, f := range list {
		ff := Finding{Code: f.Code, Level: f.Level, Kind: f.Kind, Object: f.Object, Params: map[string]string{},
			FirstSeen: utc(f.FirstSeen), LastSeen: utc(f.LastSeen)}
		for k, v := range f.Params {
			ff.Params[k] = v
		}
		if f.Hidden != nil {
			ff.Hidden = &Hidden{By: f.Hidden.By, Reason: f.Hidden.Reason}
		}
		out = append(out, ff)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		return a.Kind+"\x00"+a.Object+"\x00"+a.Code < b.Kind+"\x00"+b.Object+"\x00"+b.Code
	})
	return out
}

func buildContainer(c netview.Container, raw *protocol.Container, in rosdockyml.Internet, vpn []netip.Prefix) Container {
	out := Container{ID: c.ID, Name: c.Name, Project: c.Project, Service: c.Service, Image: c.Image, State: c.State,
		Health: c.Health, Role: c.Role, Shares: c.Shares, NetworkMode: c.NetworkMode, Networks: []Endpoint{}, Ports: []Port{},
		Outbound: Outbound{Mode: c.Outbound.Mode, Bypass: c.Outbound.Bypass, ProxyVars: c.Outbound.ProxyVars},
		Reach:    c.Reach, Sleeping: c.Sleeping, Labels: map[string]string{}, Mounts: []Mount{}}
	for _, e := range c.Networks {
		out.Networks = append(out.Networks, Endpoint(e))
	}
	for _, p := range c.Ports {
		pp := Port{Port: p.Port, Proto: p.Proto, HostIP: p.HostIP, HostPort: p.HostPort}
		if p.HostPort != 0 {
			pp.Exposure = routes.ExposureOf(routes.Classify(p.HostIP, vpn), in)
		}
		out.Ports = append(out.Ports, pp)
	}
	for _, v := range c.Outbound.Via {
		out.Outbound.Via = append(out.Outbound.Via, EgressVia(v))
	}
	if raw != nil {
		for k, v := range raw.Labels {
			out.Labels[k] = v
		}
		for _, mt := range raw.Mounts {
			out.Mounts = append(out.Mounts, Mount{Type: mt.Type, Name: mt.Name, Source: mt.Source, Destination: mt.Destination, RW: mt.RW})
		}
	}
	return out
}

func buildRoute(r routes.Route) Route {
	out := Route{Proxy: r.Proxy, ProxyKind: r.ProxyKind, Name: r.Name, Proto: r.Proto, Hosts: orEmpty(r.Hosts), Paths: orEmpty(r.Paths),
		Rule: r.Rule, Listeners: orEmpty(r.Listeners), Target: Target(r.Target), Exposure: r.Exposure, ListenerExposure: r.ListenerExposure,
		Protection: []Protection{}, State: r.State, Kind: r.Kind, Source: r.Source, HealthOnly: r.HealthOnly, Sleeping: r.Sleeping,
		AppLoginKnown: r.AppLoginKnown}
	for _, p := range r.Protection {
		out.Protection = append(out.Protection, Protection{Kind: p.Kind, Provider: p.Provider, Reason: p.Reason, Ranges: p.Ranges,
			Limit: p.Limit, Note: p.Note})
	}
	return out
}

func volumes(objs *protocol.StateObjects) []Volume {
	users := map[string][]string{}
	for _, c := range objs.Containers {
		for _, mt := range c.Mounts {
			if mt.Type == "volume" && mt.Name != "" {
				users[mt.Name] = append(users[mt.Name], c.Name)
			}
		}
	}
	out := []Volume{}
	for _, v := range objs.Volumes {
		out = append(out, Volume{Name: v.Name, Driver: v.Driver, SizeBytes: v.SizeBytes, Containers: sortedSet(users[v.Name])})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func images(objs *protocol.StateObjects) []Image {
	users := map[string][]string{}
	for _, c := range objs.Containers {
		users[c.ImageID] = append(users[c.ImageID], c.Name)
	}
	out := []Image{}
	for _, im := range objs.Images {
		created, _ := time.Parse(time.RFC3339Nano, im.Created)
		out = append(out, Image{ID: im.ID, Tags: orEmpty(slices.Clone(im.Tags)), SizeBytes: im.SizeBytes, Created: utc(created),
			Containers: sortedSet(users[im.ID])})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.Join(out[i].Tags, ",")+out[i].ID < strings.Join(out[j].Tags, ",")+out[j].ID
	})
	return out
}

func sortedSet(s []string) []string {
	out := slices.Compact(slices.Sorted(slices.Values(s)))
	if out == nil {
		return []string{}
	}
	return out
}

// linksOf gives an empty list for none: the schema wants an array, never null.
func linksOf(l []tasks.Link) []tasks.Link {
	if l == nil {
		return []tasks.Link{}
	}
	return l
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func utc(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.UTC()
}
