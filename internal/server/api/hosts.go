package api

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/dnscheck"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/imageupd"
	"github.com/rosdock/rosdock/internal/server/metricsdb"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
	"github.com/rosdock/rosdock/internal/server/updates"
)

// Error codes of the host endpoints, translated by the UI.
const (
	CodeHostNotFound     = "host.not_found"
	CodeHostSSH          = "host.ssh.invalid"
	CodeHostURL          = "host.url.invalid"
	CodeHostCommand      = "host.command.invalid"
	CodeRevealInvalid    = "reveal.invalid"
	CodeRevealLimited    = "reveal.rate_limited"
	CodeAgentUnreachable = "agent.unreachable"
	codeJobFailed        = "job.failed" // a result code the UI does not know
)

// RevealCodes are the codes a reveal can end with, for the test of the translations: the
// codes above and the result codes of a job.
var RevealCodes = []string{CodeHostNotFound, protocol.ResultNoContainer, CodeRevealInvalid, CodeRevealLimited,
	CodeAgentUnreachable, codeJobFailed, protocol.ResultExpired, protocol.ResultKindUnknown, protocol.ResultParamsInvalid,
	protocol.ResultInterrupted, protocol.ResultDocker, protocol.ResultNoValue, protocol.ResultTooLarge,
	agents.CodeServerRestarted, agents.CodeResultInvalid, agents.CodeAgentRevoked}

// Hosts are the browser endpoints of the hosts and their Docker data (architecture 7.2,
// prompt 6.18): agents and the server's own host alike.
type Hosts struct {
	Reg        *agents.Registry
	RouteCache *routes.Cache     // nil: no counts of routes
	Findings   *findings.Service // nil: no counts of findings
	Updates    *updates.Service  // nil: no update states (A4.4)
	DNS        *dnscheck.Service // nil: no results of the names entered by hand (D-162)
	MetricsDB  *metricsdb.Store  // nil: no metrics (D-174)
	Now        func() time.Time  // nil: time.Now; tests set it
	Log        *slog.Logger
	limit      *revealLimit
}

// NewHosts returns the endpoints.
func NewHosts(reg *agents.Registry, rc *routes.Cache, log *slog.Logger) *Hosts {
	return &Hosts{Reg: reg, RouteCache: rc, Log: log, limit: newRevealLimit(time.Now)}
}

// Counts are the numbers of a host.
type Counts struct {
	Containers      int `json:"containers"`
	Running         int `json:"running"`
	Unhealthy       int `json:"unhealthy"`
	Sockets         int `json:"sockets"`     // with access to the Docker socket (6.19)
	Sleeping        int `json:"sleeping"`    // stopped, Sablier starts them on demand (D-70, D-123)
	OpenRoutes      int `json:"open_routes"` // routes without protection, apart from own login and public (6.15)
	Volumes         int `json:"volumes"`
	OrphanedVolumes int `json:"orphaned_volumes"`
	Images          int `json:"images"`
	OrphanedImages  int `json:"orphaned_images"`
	Networks        int `json:"networks"`
	EmptyNetworks   int `json:"empty_networks"`
	Errors          int `json:"errors"`   // findings with level error, not hidden (D-122)
	Warnings        int `json:"warnings"` // findings with level warning, not hidden
	Updates         int `json:"updates"`  // new image under the tag (D-129)
	Upgrades        int `json:"upgrades"` // higher tag
	Pulled          int `json:"pulled"`   // newer image on the host, container not recreated
}

// HostRow is a host in the list.
type HostRow struct {
	agents.HostInfo
	DockerVersion   string `json:"docker_version,omitempty"`
	OperatingSystem string `json:"operating_system,omitempty"`
	SystemTime      string `json:"system_time,omitempty"` // the host's clock with its UTC offset (prompt 8.1)
	Counts          Counts `json:"counts"`
	// Usage is what its containers used, now and over the last 24 hours; nil without a value in
	// these 24 hours (D-174, step 5b).
	Usage *metricsdb.HostUsage `json:"usage,omitempty"`
}

// usageFilter reads the filter usage of the host list, such as memory-80: hosts whose
// containers now use more than 80 % of the memory. ok is false for anything else.
func usageFilter(v string) (memory bool, above float64, ok bool) {
	kind, n, found := strings.Cut(v, "-")
	p, err := strconv.Atoi(n)
	if !found || err != nil || strconv.Itoa(p) != n || p < 1 || p > 99 || (kind != "cpu" && kind != "memory") {
		return false, 0, false
	}
	return kind == "memory", float64(p), true
}

// usageValue is the share now for sorting and filtering; -1 for a host without one, so that it
// comes last when the highest come first.
func usageValue(r HostRow, memory bool) float64 {
	if r.Usage == nil {
		return -1
	}
	v := r.Usage.CPU
	if memory {
		v = r.Usage.Memory
	}
	if v == nil {
		return -1
	}
	return *v
}

// HostDetail is the answer of GET /api/hosts/{agent}.
type HostDetail struct {
	agents.HostInfo
	Access *HostAccess `json:"access,omitempty"`
	// Integrations are the switches of this host and the global ones they follow (D-158).
	Integrations HostIntegrations    `json:"integrations"`
	Host         *protocol.Host      `json:"host,omitempty"`
	DiskUsage    *protocol.DiskUsage `json:"disk_usage,omitempty"`
	Counts       Counts              `json:"counts"`
}

// HostIntegrations are the switches of one host: its own, where null follows the global one.
type HostIntegrations struct {
	Own    rosdockyml.IntegrationOverrides `json:"own"`
	Global rosdockyml.Integrations         `json:"global"`
	// DNSCheck is the switch of the DNS check of the host, null to follow GlobalDNSCheck (D-162).
	DNSCheck       *bool `json:"dns_check"`
	GlobalDNSCheck bool  `json:"global_dns_check"`
	// DNSAgent is the switch of the lookup by the agent of the host, null to follow
	// GlobalDNSAgent; Remote: the host has an agent of its own, not the server (D-171).
	DNSAgent       *bool `json:"dns_agent"`
	GlobalDNSAgent bool  `json:"global_dns_agent"`
	Remote         bool  `json:"remote"`
	// DNSServers are the names of the DNS servers of the global settings, DNSSkip those that
	// this host leaves out.
	DNSServers []string `json:"dns_servers"`
	DNSSkip    []string `json:"dns_skip"`
	// DNSTarget is where the names of the host lead when a record names no target; DNSNames
	// are the names it names by hand.
	DNSTarget string               `json:"dns_target"`
	DNSNames  []rosdockyml.DNSName `json:"dns_names"`
	// DNSResults are the results of the names entered by hand; null while the check is off for
	// the host.
	DNSResults []dnscheck.Result `json:"dns_results"`
}

func (h *Hosts) host(w http.ResponseWriter, r *http.Request) (agents.HostState, bool) {
	hs, err := h.Reg.Host(r.PathValue("agent"))
	if err != nil {
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
		return hs, false
	}
	return hs, true
}

// rank orders hosts with problems of the connection first (prompt 6.23): unreachable and not
// muted, Docker missing, delayed, the rest.
func rank(in agents.HostInfo, now time.Time) int {
	muted := in.Muted != nil && in.Muted.Active(now)
	switch {
	case in.Reach == agents.Unreachable && !muted:
		return 0
	case in.Reach == agents.DockerMissing:
		return 1
	case in.Reach == agents.Delayed && !muted:
		return 2
	}
	return 3
}

// byFindings orders hosts with the most errors first, then the most warnings; hidden
// findings do not count (D-122). Equal hosts keep the order of their names.
func byFindings(a, b HostRow) int {
	return cmp.Or(cmp.Compare(b.Counts.Errors, a.Counts.Errors), cmp.Compare(b.Counts.Warnings, a.Counts.Warnings), dnsCompare(a.Name, b.Name))
}

// List is GET /api/hosts?q=&site=&machine=&reach=&usage=&sort=problems|findings|name|site|machine|containers|cpu|memory&offset=&limit=.
// The site "-" and the machine "-" select hosts without one. Names sort like a DNS tree
// (D-99). usage is cpu-N or memory-N: hosts whose containers now use more than N % (D-174).
func (h *Hosts) List(w http.ResponseWriter, r *http.Request) {
	lq, ok := parseList(r.URL.Query(), []string{"problems", "findings", "name", "site", "machine", "containers", "cpu", "memory"}, "site", "machine", "reach", "usage")
	var byMemory bool
	var above float64
	if ok && lq.filter["usage"] != "" {
		byMemory, above, ok = usageFilter(lq.filter["usage"])
	}
	if !ok {
		httpserver.WriteError(w, http.StatusBadRequest, CodeListInvalid, nil)
		return
	}
	var usage map[string]metricsdb.HostUsage
	if h.MetricsDB != nil {
		var err error
		if usage, err = h.MetricsDB.Usage(r.Context()); err != nil {
			h.Log.Warn("cannot read the usage of the hosts for the list", logx.KeyArea, "metrics", "err", err)
			// Without a filter or a sorting by it the list stays useful: it shows the values as
			// missing. With one an empty list would claim no host is above the share.
			if lq.filter["usage"] != "" || lq.sort == "cpu" || lq.sort == "memory" {
				httpserver.WriteError(w, http.StatusInternalServerError, codeInternal, nil)
				return
			}
		}
	}
	var rows []HostRow
	cfg := h.Reg.Config()
	for _, hs := range h.Reg.Hosts() {
		in := hs.Info
		if !lq.matches(in.Name) || (lq.filter["site"] != "" && in.Site != siteFilter(lq.filter["site"])) ||
			(lq.filter["machine"] != "" && machineOf(in) != siteFilter(lq.filter["machine"])) ||
			(lq.filter["reach"] != "" && string(in.Reach) != lq.filter["reach"]) {
			continue
		}
		row := HostRow{HostInfo: in, Counts: h.counts(hs, cfg)}
		if o := hs.Objects; o != nil && o.Host != nil {
			row.DockerVersion, row.OperatingSystem, row.SystemTime = o.Host.DockerVersion, o.Host.OperatingSystem, o.Host.SystemTime
		}
		if u, ok := usage[in.Name]; ok {
			row.Usage = &u
		}
		if lq.filter["usage"] != "" && usageValue(row, byMemory) <= above {
			continue
		}
		rows = append(rows, row)
	}
	now := time.Now()
	byName := func(a, b HostRow) int { return dnsCompare(a.Name, b.Name) }
	writePage(w, sortPage(rows, lq, map[string]func(a, b HostRow) int{
		"problems": func(a, b HostRow) int {
			return cmp.Or(cmp.Compare(rank(a.HostInfo, now), rank(b.HostInfo, now)), byName(a, b))
		},
		"findings": byFindings,
		"name":     byName,
		"site":     func(a, b HostRow) int { return cmp.Or(cmp.Compare(a.Site, b.Site), byName(a, b)) },
		"machine": func(a, b HostRow) int {
			return cmp.Or(cmp.Compare(machineOf(a.HostInfo), machineOf(b.HostInfo)), byName(a, b))
		},
		"containers": func(a, b HostRow) int { return cmp.Compare(a.Counts.Containers, b.Counts.Containers) },
		"cpu":        func(a, b HostRow) int { return cmp.Compare(usageValue(a, false), usageValue(b, false)) },
		"memory":     func(a, b HostRow) int { return cmp.Compare(usageValue(a, true), usageValue(b, true)) },
	}, func(x HostRow) string { return x.Name }))
}

func machineOf(in agents.HostInfo) string {
	if in.Machine == nil {
		return ""
	}
	return in.Machine.Name
}

func writePage[T any](w http.ResponseWriter, p Page[T]) {
	httpserver.WriteJSON(w, http.StatusOK, p)
}

// HostAccess is how a person gets to a host (D-145), with the link for its ssh address.
type HostAccess struct {
	rosdockyml.Access
	SSHLink string `json:"ssh_link,omitempty"`
}

// accessOf returns nil for a host that nothing is set for.
func accessOf(cfg *rosdockyml.Config, host string) *HostAccess {
	a, ok := cfg.Access[host]
	if !ok {
		return nil
	}
	out := &HostAccess{Access: a}
	if s, err := rosdockyml.ParseSSH(a.SSH); err == nil {
		out.SSHLink = s.URL()
	}
	return out
}

// Get is GET /api/hosts/{agent}: the host with its numbers.
func (h *Hosts) Get(w http.ResponseWriter, r *http.Request) {
	hs, ok := h.host(w, r)
	if !ok {
		return
	}
	cfg := h.Reg.Config()
	d := HostDetail{HostInfo: hs.Info, Access: accessOf(cfg, hs.Info.Name), Counts: h.counts(hs, cfg),
		Integrations: HostIntegrations{Own: cfg.HostIntegrations(hs.Info.Name), Global: cfg.Integrations(),
			DNSCheck: cfg.HostDNSCheck(hs.Info.Name), GlobalDNSCheck: cfg.DNSCheck().Enabled,
			DNSAgent: cfg.HostDNSAgent(hs.Info.Name), GlobalDNSAgent: cfg.DNSCheck().Agents, Remote: slices.Contains(h.Reg.Remote(), hs.Info.Name),
			DNSServers: []string{}, DNSSkip: []string{}, DNSTarget: cfg.HostDNSTarget(hs.Info.Name), DNSNames: []rosdockyml.DNSName{}}}
	d.Integrations.DNSNames = append(d.Integrations.DNSNames, cfg.HostDNSNames(hs.Info.Name)...)
	for _, s := range cfg.DNSCheck().Servers {
		d.Integrations.DNSServers = append(d.Integrations.DNSServers, s.Name)
	}
	d.Integrations.DNSSkip = append(d.Integrations.DNSSkip, cfg.HostDNSSkip(hs.Info.Name)...)
	if h.DNS != nil && cfg.DNSCheckFor(hs.Info.Name) {
		d.Integrations.DNSResults = []dnscheck.Result{}
		for _, res := range h.DNS.Of(hs.Info.Name) {
			if res.Container == "" {
				d.Integrations.DNSResults = append(d.Integrations.DNSResults, res)
			}
		}
	}
	if o := hs.Objects; o != nil {
		d.Host, d.DiskUsage = o.Host, o.DiskUsage
		u := usageOf(o)
		d.Counts.Volumes, d.Counts.Images, d.Counts.Networks = len(o.Volumes), len(o.Images), len(o.Networks)
		for _, v := range o.Volumes {
			if len(u.volumes[v.Name]) == 0 {
				d.Counts.OrphanedVolumes++
			}
		}
		for _, i := range o.Images {
			if len(u.images[i.ID]) == 0 {
				d.Counts.OrphanedImages++
			}
		}
		for _, n := range o.Networks {
			if len(u.networks[n.ID]) == 0 {
				d.Counts.EmptyNetworks++
			}
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, d)
}

// counts returns the numbers of the containers and the routes of a host.
func (h *Hosts) counts(hs agents.HostState, cfg *rosdockyml.Config) Counts {
	c := containerCounts(hs.Objects)
	if h.Findings != nil {
		f := findings.CountOf(h.Findings.Of(hs.Info.Name))
		c.Errors, c.Warnings = f.Errors, f.Warnings
	}
	if h.Updates != nil {
		n := updates.Count(h.Updates.Statuses(HostImages(hs), cfg))
		c.Updates, c.Upgrades, c.Pulled = n.Update, n.Newer, n.Moved
	}
	if h.RouteCache == nil || hs.Objects == nil {
		return c
	}
	rh := h.RouteCache.Get(hs.Info.Name, hs.Objects, cfg)
	c.OpenRoutes = rh.Counts.Open
	for _, x := range hs.Objects.Containers {
		if x.State != "running" && slices.Contains(rh.Sablier, x.Name) {
			c.Sleeping++
		}
	}
	return c
}

func containerCounts(o *protocol.StateObjects) Counts {
	var c Counts
	if o == nil {
		return c
	}
	c.Containers = len(o.Containers)
	for i := range o.Containers {
		x := &o.Containers[i]
		if x.State == "running" {
			c.Running++
		}
		if findings.HasSocket(x) {
			c.Sockets++
		}
		if x.State == "running" && x.Health == "unhealthy" { // as metricsdb counts it; an older agent sends a stale health
			c.Unhealthy++
		}
	}
	return c
}

// Member is a container in a network.
type Member struct {
	Container string   `json:"container"`
	IPv4      string   `json:"ipv4,omitempty"`
	IPv6      string   `json:"ipv6,omitempty"`
	Aliases   []string `json:"aliases,omitzero"`
}

// usage tells which containers use the volumes, images and networks of a state.
type usage struct {
	volumes  map[string][]string // volume name → container names
	images   map[string][]string // image ID → container names
	networks map[string][]Member // network ID → members
}

func usageOf(o *protocol.StateObjects) usage {
	u := usage{volumes: map[string][]string{}, images: map[string][]string{}, networks: map[string][]Member{}}
	for _, c := range o.Containers {
		for _, m := range c.Mounts {
			if m.Type == "volume" && m.Name != "" && !slices.Contains(u.volumes[m.Name], c.Name) {
				u.volumes[m.Name] = append(u.volumes[m.Name], c.Name)
			}
		}
		if c.ImageID != "" {
			u.images[c.ImageID] = append(u.images[c.ImageID], c.Name)
		}
		for _, e := range c.Networks {
			u.networks[e.NetworkID] = append(u.networks[e.NetworkID], Member{Container: c.Name, IPv4: e.IPv4, IPv6: e.IPv6, Aliases: e.Aliases})
		}
	}
	return u
}

// ContainerRow is a container in the list.
type ContainerRow struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Image        string          `json:"image"`
	State        string          `json:"state"`
	Health       string          `json:"health,omitempty"`
	StartedAt    string          `json:"started_at,omitempty"`
	FinishedAt   string          `json:"finished_at,omitempty"`
	ExitCode     int             `json:"exit_code,omitzero"`
	RestartCount int             `json:"restart_count,omitzero"`
	Project      string          `json:"project,omitempty"` // Compose project
	Service      string          `json:"service,omitempty"`
	Ports        []protocol.Port `json:"ports,omitzero"`
	Update       string          `json:"update,omitempty"` // update state of its image (D-129)
	Newer        string          `json:"newer,omitempty"`  // higher tag, if any
}

// StackCount are the containers of one Compose stack on a host; an empty project stands for
// the containers outside a stack.
type StackCount struct {
	Project    string `json:"project,omitempty"`
	Containers int    `json:"containers"`
	Running    int    `json:"running"`
}

// ContainerPage is the answer of the container list. Stacks, only with group=stack, counts
// every container of the host by stack, also those that the filter or the page leaves out.
type ContainerPage struct {
	Page[ContainerRow]
	Stacks []StackCount `json:"stacks,omitempty"`
}

// stackCounts counts the containers by stack, the stacks by name, those outside one last.
func stackCounts(list []protocol.Container) []StackCount {
	at := map[string]*StackCount{}
	for _, c := range list {
		p := c.Labels["com.docker.compose.project"]
		if at[p] == nil {
			at[p] = &StackCount{Project: p}
		}
		at[p].Containers++
		if c.State == "running" {
			at[p].Running++
		}
	}
	var out []StackCount
	for _, s := range at {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b StackCount) int {
		return cmp.Or(cmp.Compare(boolInt(a.Project == ""), boolInt(b.Project == "")), cmp.Compare(a.Project, b.Project))
	})
	return out
}

// Containers is GET /api/hosts/{agent}/containers?q=&state=&project=&socket=true|false&group=stack&sort=name|state|image|started|project&offset=&limit=.
// With group=stack the containers of one Compose stack stay together, the stacks by name and
// those outside a stack last, each sorted as asked.
func (h *Hosts) Containers(w http.ResponseWriter, r *http.Request) {
	lq, ok := parseList(r.URL.Query(), []string{"name", "state", "image", "started", "project"}, "state", "project", "socket", "group")
	socket, bySocket, okFlag := lq.flag("socket")
	if !ok || !okFlag || lq.filter["group"] != "" && lq.filter["group"] != "stack" {
		httpserver.WriteError(w, http.StatusBadRequest, CodeListInvalid, nil)
		return
	}
	hs, ok := h.host(w, r)
	if !ok {
		return
	}
	var rows []ContainerRow
	if o := hs.Objects; o != nil {
		var st map[string]imageupd.Status
		if h.Updates != nil {
			st = h.Updates.Statuses(HostImages(hs), h.Reg.Config())
		}
		for i := range o.Containers {
			c := &o.Containers[i]
			if bySocket && findings.HasSocket(c) != socket {
				continue
			}
			row := ContainerRow{ID: c.ID, Name: c.Name, Image: c.Image, State: c.State, Health: c.Health, StartedAt: c.StartedAt,
				FinishedAt: c.FinishedAt, ExitCode: c.ExitCode, RestartCount: c.RestartCount, Ports: c.Ports,
				Project: c.Labels["com.docker.compose.project"], Service: c.Labels["com.docker.compose.service"],
				Update: st[c.ID].State, Newer: st[c.ID].Newer}
			if !lq.matches(c.Name, c.Image, row.Project) || (lq.filter["state"] != "" && c.State != lq.filter["state"]) ||
				(lq.filter["project"] != "" && row.Project != lq.filter["project"]) {
				continue
			}
			rows = append(rows, row)
		}
	}
	var out ContainerPage
	var groups []func(a, b ContainerRow) int
	if lq.filter["group"] == "stack" {
		groups = append(groups, byProject)
		if hs.Objects != nil {
			out.Stacks = stackCounts(hs.Objects.Containers)
		}
	}
	out.Page = sortPage(rows, lq, map[string]func(a, b ContainerRow) int{
		"state":   func(a, b ContainerRow) int { return cmp.Compare(a.State, b.State) },
		"image":   func(a, b ContainerRow) int { return cmp.Compare(a.Image, b.Image) },
		"started": func(a, b ContainerRow) int { return cmp.Compare(a.StartedAt, b.StartedAt) },
		"project": byProject,
	}, func(x ContainerRow) string { return x.Name }, groups...)
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// byProject orders containers by their Compose stack, those outside a stack last.
func byProject(a, b ContainerRow) int {
	return cmp.Or(cmp.Compare(boolInt(a.Project == ""), boolInt(b.Project == "")), cmp.Compare(a.Project, b.Project))
}

// ContainerDetail is the answer of GET /api/hosts/{agent}/containers/{container}: everything
// Docker tells about the container, with the hidden values as *** (prompt 6.18).
type ContainerDetail struct {
	Container protocol.Container `json:"container"`
	Collected time.Time          `json:"collected"`
	// The zone of the host, for times in its zone (prompt 8.1).
	Timezone   string `json:"timezone,omitempty"`
	SystemTime string `json:"system_time,omitempty"`
	// Update is the update state of its image (D-129); nil without the update service.
	Update *imageupd.Status `json:"update,omitempty"`
}

var containerID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// findContainer looks a container up by its full ID or its name.
func findContainer(o *protocol.StateObjects, key string) *protocol.Container {
	if o == nil {
		return nil
	}
	byID := containerID.MatchString(key)
	for i := range o.Containers {
		if (byID && o.Containers[i].ID == key) || (!byID && o.Containers[i].Name == key) {
			return &o.Containers[i]
		}
	}
	return nil
}

// Container is GET /api/hosts/{agent}/containers/{container}, by ID or name.
func (h *Hosts) Container(w http.ResponseWriter, r *http.Request) {
	hs, ok := h.host(w, r)
	if !ok {
		return
	}
	c := findContainer(hs.Objects, r.PathValue("container"))
	if c == nil {
		httpserver.WriteError(w, http.StatusNotFound, protocol.ResultNoContainer, nil)
		return
	}
	d := ContainerDetail{Container: *c, Collected: hs.Info.Collected, Timezone: hs.Info.Timezone}
	if hs.Objects.Host != nil {
		d.SystemTime = hs.Objects.Host.SystemTime
	}
	if h.Updates != nil {
		s := h.Updates.Statuses(HostImages(hs), h.Reg.Config())[c.ID]
		d.Update = &s
	}
	httpserver.WriteJSON(w, http.StatusOK, d)
}

// History is GET /api/hosts/{agent}/containers/{container}/history: the starts and stops
// of the container's name over the kept window, and the times the host was not reachable
// (D-78).
func (h *Hosts) History(w http.ResponseWriter, r *http.Request) {
	hs, ok := h.host(w, r)
	if !ok {
		return
	}
	c := findContainer(hs.Objects, r.PathValue("container"))
	if c == nil {
		httpserver.WriteError(w, http.StatusNotFound, protocol.ResultNoContainer, nil)
		return
	}
	hist, err := h.Reg.History(r.Context(), hs.Info.Name, c.Name)
	if err != nil {
		h.Log.Error("cannot read the history of a container; check the data directory", logx.KeyArea, "agents", "err", err)
		httpserver.WriteError(w, http.StatusInternalServerError, codeInternal, nil)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, hist)
}

// VolumeRow is a volume with the containers that use it.
type VolumeRow struct {
	protocol.Volume
	Project  string   `json:"project,omitempty"`
	UsedBy   []string `json:"used_by"`
	Orphaned bool     `json:"orphaned"`
}

// Volumes is GET /api/hosts/{agent}/volumes?q=&orphaned=true|false&sort=name|size|created&offset=&limit=.
func (h *Hosts) Volumes(w http.ResponseWriter, r *http.Request) {
	lq, ok := parseList(r.URL.Query(), []string{"name", "size", "created"}, "orphaned")
	orphaned, filtered, okFlag := lq.flag("orphaned")
	if !ok || !okFlag {
		httpserver.WriteError(w, http.StatusBadRequest, CodeListInvalid, nil)
		return
	}
	hs, ok := h.host(w, r)
	if !ok {
		return
	}
	var rows []VolumeRow
	if o := hs.Objects; o != nil {
		u := usageOf(o)
		for _, v := range o.Volumes {
			row := VolumeRow{Volume: v, Project: v.Labels["com.docker.compose.project"], UsedBy: u.volumes[v.Name]}
			if row.UsedBy == nil {
				row.UsedBy = []string{}
			}
			row.Orphaned = len(row.UsedBy) == 0
			if !lq.matches(v.Name, row.Project) || (filtered && row.Orphaned != orphaned) {
				continue
			}
			rows = append(rows, row)
		}
	}
	writePage(w, sortPage(rows, lq, map[string]func(a, b VolumeRow) int{
		"size":    func(a, b VolumeRow) int { return cmp.Compare(a.SizeBytes, b.SizeBytes) },
		"created": func(a, b VolumeRow) int { return cmp.Compare(a.Created, b.Created) },
	}, func(x VolumeRow) string { return x.Name }))
}

// ImageRow is an image with the containers that use it, and the update state of those
// containers: the one that needs most action, with its higher tag (D-129).
type ImageRow struct {
	protocol.Image
	UsedBy   []string `json:"used_by"`
	Orphaned bool     `json:"orphaned"`
	Update   string   `json:"update,omitempty"`
	Newer    string   `json:"newer,omitempty"`
}

// imageStates gives, by image ID, the update state of the containers on it that needs most
// action, and the higher tag of that container; a container without a state counts for nothing.
func imageStates(containers []protocol.Container, st map[string]imageupd.Status) (state, newer map[string]string) {
	state, newer = map[string]string{}, map[string]string{}
	for _, c := range containers {
		s, ok := st[c.ID]
		if !ok {
			continue
		}
		if cur, seen := state[c.ImageID]; !seen || stateRank(s.State) < stateRank(cur) {
			state[c.ImageID], newer[c.ImageID] = s.State, s.Newer
		}
	}
	return state, newer
}

func imageName(i protocol.Image) string {
	if len(i.Tags) > 0 {
		return i.Tags[0]
	}
	return i.ID
}

// Images is GET /api/hosts/{agent}/images?q=&orphaned=true|false&sort=name|size|created&offset=&limit=.
func (h *Hosts) Images(w http.ResponseWriter, r *http.Request) {
	lq, ok := parseList(r.URL.Query(), []string{"name", "size", "created"}, "orphaned")
	orphaned, filtered, okFlag := lq.flag("orphaned")
	if !ok || !okFlag {
		httpserver.WriteError(w, http.StatusBadRequest, CodeListInvalid, nil)
		return
	}
	hs, ok := h.host(w, r)
	if !ok {
		return
	}
	var rows []ImageRow
	if o := hs.Objects; o != nil {
		u := usageOf(o)
		var state, newer map[string]string
		if h.Updates != nil {
			state, newer = imageStates(o.Containers, h.Updates.Statuses(HostImages(hs), h.Reg.Config()))
		}
		for _, i := range o.Images {
			row := ImageRow{Image: i, UsedBy: u.images[i.ID], Update: state[i.ID], Newer: newer[i.ID]}
			if row.UsedBy == nil {
				row.UsedBy = []string{}
			}
			row.Orphaned = len(row.UsedBy) == 0
			if !lq.matches(append([]string{i.ID}, i.Tags...)...) || (filtered && row.Orphaned != orphaned) {
				continue
			}
			rows = append(rows, row)
		}
	}
	writePage(w, sortPage(rows, lq, map[string]func(a, b ImageRow) int{
		"size":    func(a, b ImageRow) int { return cmp.Compare(a.SizeBytes, b.SizeBytes) },
		"created": func(a, b ImageRow) int { return cmp.Compare(a.Created, b.Created) },
	}, func(x ImageRow) string { return imageName(x.Image) }))
}

// NetworkRow is a network with its members; empty networks are listed too (prompt 6.18).
type NetworkRow struct {
	protocol.Network
	Members []Member `json:"members"`
	Empty   bool     `json:"empty"`
}

// Networks is GET /api/hosts/{agent}/networks?q=&empty=true|false&sort=name|driver|members&offset=&limit=.
func (h *Hosts) Networks(w http.ResponseWriter, r *http.Request) {
	lq, ok := parseList(r.URL.Query(), []string{"name", "driver", "members"}, "empty")
	empty, filtered, okFlag := lq.flag("empty")
	if !ok || !okFlag {
		httpserver.WriteError(w, http.StatusBadRequest, CodeListInvalid, nil)
		return
	}
	hs, ok := h.host(w, r)
	if !ok {
		return
	}
	var rows []NetworkRow
	if o := hs.Objects; o != nil {
		u := usageOf(o)
		for _, n := range o.Networks {
			row := NetworkRow{Network: n, Members: u.networks[n.ID]}
			if row.Members == nil {
				row.Members = []Member{}
			}
			slices.SortFunc(row.Members, func(a, b Member) int { return cmp.Compare(a.Container, b.Container) })
			row.Empty = len(row.Members) == 0
			if !lq.matches(n.Name, n.Driver) || (filtered && row.Empty != empty) {
				continue
			}
			rows = append(rows, row)
		}
	}
	writePage(w, sortPage(rows, lq, map[string]func(a, b NetworkRow) int{
		"driver":  func(a, b NetworkRow) int { return cmp.Compare(a.Driver, b.Driver) },
		"members": func(a, b NetworkRow) int { return cmp.Compare(len(a.Members), len(b.Members)) },
	}, func(x NetworkRow) string { return x.Name }))
}

type revealRequest struct {
	All   bool               `json:"all"`
	Value *protocol.ValueRef `json:"value"`
}

// Reveal is POST /api/hosts/{agent}/containers/{container}/reveal with {"all": true} or
// {"value": {"kind": "env", "name": "DB_PASSWORD"}} (prompt 6.18, D-82): one job on the
// host, at most 30 a minute per session. The values are in this answer only, never
// stored; the audit log gets an entry without them (D-31).
func (h *Hosts) Reveal(w http.ResponseWriter, r *http.Request) {
	session, ok := auth.SessionKey(r)
	if !ok {
		httpserver.WriteError(w, http.StatusUnauthorized, "auth.session.missing", nil)
		return
	}
	var req revealRequest
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	name := r.PathValue("agent")
	hs, ok := h.host(w, r)
	if !ok {
		return
	}
	c := findContainer(hs.Objects, r.PathValue("container"))
	if c == nil {
		httpserver.WriteError(w, http.StatusNotFound, protocol.ResultNoContainer, nil)
		return
	}
	p := protocol.RevealParams{Container: c.ID, All: req.All, Value: req.Value}
	if p.Check() != nil {
		httpserver.WriteError(w, http.StatusBadRequest, CodeRevealInvalid, nil)
		return
	}
	if wait, ok := h.limit.take(session); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		httpserver.WriteError(w, http.StatusTooManyRequests, CodeRevealLimited, nil)
		return
	}
	data, err := h.Reg.Reveal(r.Context(), name, p, actorOf(r))
	if err != nil {
		h.revealFailed(w, err)
		return
	}
	if data.Values == nil {
		data.Values = []protocol.RevealedValue{}
	}
	w.Header().Set("Cache-Control", "no-store")
	httpserver.WriteJSON(w, http.StatusOK, data)
}

func (h *Hosts) revealFailed(w http.ResponseWriter, err error) {
	var je *agents.JobError
	switch {
	case errors.Is(err, agents.ErrNotFound):
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
	case errors.Is(err, agents.ErrUnreachable):
		httpserver.WriteError(w, http.StatusServiceUnavailable, CodeAgentUnreachable, nil)
	case errors.Is(err, agents.ErrJobExpired):
		httpserver.WriteError(w, http.StatusGatewayTimeout, protocol.ResultExpired, nil)
	case errors.As(err, &je):
		code := je.Code
		if !slices.Contains(RevealCodes, code) {
			code = codeJobFailed // a code of the agent the UI does not know
		}
		status := http.StatusBadGateway
		if code == protocol.ResultNoContainer || code == protocol.ResultNoValue {
			status = http.StatusNotFound
		}
		httpserver.WriteError(w, status, code, nil)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		httpserver.WriteError(w, http.StatusServiceUnavailable, codeInternal, nil)
	default:
		h.Log.Error("a reveal failed inside rosdock; see the error and check the data directory", logx.KeyArea, "jobs", "err", err)
		httpserver.WriteError(w, http.StatusInternalServerError, codeInternal, nil)
	}
}

// revealsPerMinute bounds the reveals of one session (D-82).
const revealsPerMinute = 30

// revealLimit is a token bucket per session: 30 a minute, at most 30 at once.
type revealLimit struct {
	mu      sync.Mutex
	now     func() time.Time
	buckets map[[32]byte]*bucket
}

type bucket struct {
	tokens  float64
	updated time.Time
}

func newRevealLimit(now func() time.Time) *revealLimit {
	return &revealLimit{now: now, buckets: map[[32]byte]*bucket{}}
}

// take takes one reveal of session, or returns how long to wait.
func (l *revealLimit) take(session [32]byte) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.buckets[session]
	if b == nil {
		l.sweep(now)
		b = &bucket{tokens: revealsPerMinute, updated: now}
		l.buckets[session] = b
	}
	b.tokens = min(revealsPerMinute, b.tokens+now.Sub(b.updated).Minutes()*revealsPerMinute)
	b.updated = now
	if b.tokens < 1 {
		return max(time.Duration((1-b.tokens)/revealsPerMinute*float64(time.Minute)), time.Second), false
	}
	b.tokens--
	return 0, true
}

// sweep forgets the sessions that are full again: they start full anyway.
func (l *revealLimit) sweep(now time.Time) {
	for k, b := range l.buckets {
		if now.Sub(b.updated) >= time.Minute {
			delete(l.buckets, k)
		}
	}
}
