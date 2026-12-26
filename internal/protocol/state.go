package protocol

import (
	"fmt"
	"regexp"
	"unicode"
	"unicode/utf8"
)

// The objects of a state delivery (prompt 6.18, architecture 5.10). Values that may hold
// secrets arrive already hidden ("***", package redact): every environment value except the
// fixed names of nginx-proxy, and values of labels, options and arguments with a hidden
// name. Only a reveal job returns them.

// StateObjects are the objects of a state. In a full state an absent list is an empty one;
// in a delta it is unchanged.
type StateObjects struct {
	Host       *Host       `json:"host,omitzero"`
	Containers []Container `json:"containers,omitzero"`
	Networks   []Network   `json:"networks,omitzero"`
	Volumes    []Volume    `json:"volumes,omitzero"`
	Images     []Image     `json:"images,omitzero"`
	DiskUsage  *DiskUsage  `json:"disk_usage,omitzero"`
}

// StateDelete names the objects a delta removes: containers, networks and images by ID,
// volumes by name.
type StateDelete struct {
	Containers []string `json:"containers,omitzero"`
	Networks   []string `json:"networks,omitzero"`
	Volumes    []string `json:"volumes,omitzero"`
	Images     []string `json:"images,omitzero"`
}

// Host is what Docker tells about the host (info and version).
type Host struct {
	Name            string `json:"name"`
	OperatingSystem string `json:"operating_system"`
	OSType          string `json:"os_type"`
	KernelVersion   string `json:"kernel_version"`
	Architecture    string `json:"architecture"`
	CPUs            int    `json:"cpus"`
	MemoryBytes     int64  `json:"memory_bytes"`
	DockerVersion   string `json:"docker_version"`
	APIVersion      string `json:"api_version"`
	SystemTime      string `json:"system_time"` // Docker's clock, RFC 3339 with offset (prompt 8.1)
	StorageDriver   string `json:"storage_driver,omitempty"`
}

// Container is one container as Docker inspects it.
type Container struct {
	ID            string            `json:"id"` // 64 hex digits
	Name          string            `json:"name"`
	Image         string            `json:"image"`    // as given at creation, usually with tag
	ImageID       string            `json:"image_id"` // sha256:…
	Created       string            `json:"created,omitempty"`
	State         string            `json:"state"`            // created, running, paused, restarting, removing, exited, dead
	Health        string            `json:"health,omitempty"` // starting, healthy, unhealthy
	StartedAt     string            `json:"started_at,omitempty"`
	FinishedAt    string            `json:"finished_at,omitempty"`
	ExitCode      int               `json:"exit_code,omitzero"`
	OOMKilled     bool              `json:"oom_killed,omitzero"`
	RestartCount  int               `json:"restart_count,omitzero"`
	RestartPolicy string            `json:"restart_policy,omitempty"`
	RestartMax    int               `json:"restart_max,omitzero"`
	Labels        map[string]string `json:"labels,omitzero"`
	Ports         []Port            `json:"ports,omitzero"`
	NetworkMode   string            `json:"network_mode,omitempty"` // container:<id> becomes container:<name>
	Networks      []Endpoint        `json:"networks,omitzero"`
	Mounts        []Mount           `json:"mounts,omitzero"`
	Resources     Resources         `json:"resources,omitzero"`
	User          string            `json:"user,omitempty"`
	Privileged    bool              `json:"privileged,omitzero"`
	ReadOnly      bool              `json:"read_only,omitzero"`
	CapAdd        []string          `json:"cap_add,omitzero"`
	CapDrop       []string          `json:"cap_drop,omitzero"`
	Devices       []string          `json:"devices,omitzero"` // host:container:permissions
	SecurityOpt   []string          `json:"security_opt,omitzero"`
	PidMode       string            `json:"pid_mode,omitempty"`
	IpcMode       string            `json:"ipc_mode,omitempty"`
	Healthcheck   *Healthcheck      `json:"healthcheck,omitzero"`
	Entrypoint    []string          `json:"entrypoint,omitzero"`
	Cmd           []string          `json:"cmd,omitzero"`
	Env           []string          `json:"env,omitzero"` // NAME=*** (prompt 6.18)
	WorkingDir    string            `json:"working_dir,omitempty"`
	Hostname      string            `json:"hostname,omitempty"`
	ExtraHosts    []string          `json:"extra_hosts,omitzero"` // as Docker keeps them, "name:address" or "name=address" (D-124)
	LogDriver     string            `json:"log_driver,omitempty"`
	LogOptions    map[string]string `json:"log_options,omitzero"`
	Truncated     bool              `json:"truncated,omitzero"` // a list was cut to the limits of this package
}

// Port is a port of a container: exposed only (HostPort 0) or published.
type Port struct {
	Port     int    `json:"port"`
	Proto    string `json:"proto"` // tcp, udp, sctp
	HostIP   string `json:"host_ip,omitempty"`
	HostPort int    `json:"host_port,omitzero"`
}

// Endpoint is the membership of a container in a network.
type Endpoint struct {
	Network   string   `json:"network"`
	NetworkID string   `json:"network_id"`
	IPv4      string   `json:"ipv4,omitempty"` // with prefix length, as 172.18.0.5/16
	IPv6      string   `json:"ipv6,omitempty"`
	Gateway   string   `json:"gateway,omitempty"`
	MAC       string   `json:"mac,omitempty"`
	Aliases   []string `json:"aliases,omitzero"`
	DNSNames  []string `json:"dns_names,omitzero"`
	// FixedIPv4 and FixedIPv6 are the addresses set in the compose file (ipv4_address,
	// ipv6_address), without prefix; also known while the container is stopped (D-124).
	FixedIPv4 string `json:"fixed_ipv4,omitempty"`
	FixedIPv6 string `json:"fixed_ipv6,omitempty"`
}

// Mount is a mount of a container.
type Mount struct {
	Type        string `json:"type"`           // bind, volume, tmpfs, npipe, cluster, image
	Name        string `json:"name,omitempty"` // the volume
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination"`
	Driver      string `json:"driver,omitempty"`
	RW          bool   `json:"rw"`
}

// Resources are the limits of a container (D-65: limits only; measured values come with
// the metrics).
type Resources struct {
	NanoCPUs          int64  `json:"nano_cpus,omitzero"`
	CPUShares         int64  `json:"cpu_shares,omitzero"`
	CPUQuota          int64  `json:"cpu_quota,omitzero"`
	CPUPeriod         int64  `json:"cpu_period,omitzero"`
	CpusetCPUs        string `json:"cpuset_cpus,omitempty"`
	MemoryBytes       int64  `json:"memory_bytes,omitzero"`
	MemoryReservation int64  `json:"memory_reservation_bytes,omitzero"`
	MemorySwap        int64  `json:"memory_swap_bytes,omitzero"`
	PidsLimit         int64  `json:"pids_limit,omitzero"`
	ShmSize           int64  `json:"shm_size_bytes,omitzero"`
}

// Healthcheck is the health check definition of a container. Disabled: it is switched off for
// the container (Compose healthcheck.disable, docker run --no-healthcheck), also when its image
// brings one; Test is then empty and no time is given, as none applies.
type Healthcheck struct {
	Disabled      bool     `json:"disabled,omitzero"`
	Test          []string `json:"test"`
	IntervalMs    int64    `json:"interval_ms,omitzero"`
	TimeoutMs     int64    `json:"timeout_ms,omitzero"`
	StartPeriodMs int64    `json:"start_period_ms,omitzero"`
	Retries       int      `json:"retries,omitzero"`
}

// Network is one Docker network, also an empty one.
type Network struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Scope      string            `json:"scope,omitempty"`
	Created    string            `json:"created,omitempty"`
	Internal   bool              `json:"internal,omitzero"`
	Attachable bool              `json:"attachable,omitzero"`
	IPv6       bool              `json:"ipv6,omitzero"`
	IPAMDriver string            `json:"ipam_driver,omitempty"`
	Subnets    []Subnet          `json:"subnets,omitzero"`
	Options    map[string]string `json:"options,omitzero"`
	Labels     map[string]string `json:"labels,omitzero"`
}

// Subnet is one IPAM range of a network.
type Subnet struct {
	Subnet  string `json:"subnet"`
	Gateway string `json:"gateway,omitempty"`
	IPRange string `json:"ip_range,omitempty"`
}

// Volume is one Docker volume. Its size comes from system/df and is -1 while unknown.
type Volume struct {
	Name      string            `json:"name"`
	Driver    string            `json:"driver"`
	Scope     string            `json:"scope,omitempty"`
	Created   string            `json:"created,omitempty"`
	Options   map[string]string `json:"options,omitzero"`
	Labels    map[string]string `json:"labels,omitzero"`
	SizeBytes int64             `json:"size_bytes"`
}

// Image is one image on the host.
type Image struct {
	ID        string            `json:"id"` // sha256:…
	Tags      []string          `json:"tags,omitzero"`
	Digests   []string          `json:"digests,omitzero"`
	Created   string            `json:"created,omitempty"`
	SizeBytes int64             `json:"size_bytes"`
	Labels    map[string]string `json:"labels,omitzero"`
}

// DiskUsage is what system/df tells, read at most every
// ROSDOCK_CORE_DISK_USAGE_INTERVAL_SECONDS (prompt 6.18).
type DiskUsage struct {
	Collected  string     `json:"collected"`
	Images     UsageTotal `json:"images"`
	Containers UsageTotal `json:"containers"`
	Volumes    UsageTotal `json:"volumes"`
	BuildCache UsageTotal `json:"build_cache"`
}

// UsageTotal is the disk usage of one kind of object.
type UsageTotal struct {
	Count            int64 `json:"count"`
	Active           int64 `json:"active"`
	SizeBytes        int64 `json:"size_bytes"`
	ReclaimableBytes int64 `json:"reclaimable_bytes"`
}

// Limits of state objects. The agent cuts lists and texts before it sends (Container.Truncated);
// the server refuses a delivery beyond them, so a tampered agent cannot fill its memory
// (prompt 5.4, 7).
const (
	MaxContainers = 10_000
	MaxNetworks   = 2_000
	MaxVolumes    = 20_000
	MaxImages     = 20_000

	MaxLabels    = 512   // per object
	MaxListItems = 1_024 // env, cmd, entrypoint, health test, ports, mounts, devices
	MaxSmallList = 64    // networks of a container, aliases, capabilities, security options, tags, subnets
	MaxText      = 256   // names, IDs, modes, versions
	MaxLongText  = 4_096 // label and option values, arguments, env entries, paths, image references
)

var (
	containerID = regexp.MustCompile(`^[0-9a-f]{64}$`)
	imageID     = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	volumeName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)
)

// ValidContainerID reports whether s is a full container ID: 64 lower-case hex digits.
func ValidContainerID(s string) bool { return containerID.MatchString(s) }

// ValidNetworkID reports whether s is a full network ID.
func ValidNetworkID(s string) bool { return containerID.MatchString(s) }

// ValidImageID reports whether s is an image ID: sha256: and 64 hex digits.
func ValidImageID(s string) bool { return imageID.MatchString(s) }

// ValidVolumeName reports whether s can be the name of a Docker volume.
func ValidVolumeName(s string) bool { return volumeName.MatchString(s) }

// checker remembers the first field that broke a rule.
type checker struct {
	err error
}

func (c *checker) fail(what string) {
	if c.err == nil {
		c.err = fmt.Errorf("%w: %s", ErrPayload, what)
	}
}

func (c *checker) text(what, s string) {
	if len(s) > MaxText || !printable(s) {
		c.fail(what)
	}
}

func (c *checker) long(what, s string) {
	if len(s) > MaxLongText || !printableLong(s) {
		c.fail(what)
	}
}

func (c *checker) list(what string, l []string, max int, long bool) {
	if len(l) > max {
		c.fail(what)
		return
	}
	for _, s := range l {
		if long {
			c.long(what, s)
		} else {
			c.text(what, s)
		}
	}
}

func (c *checker) labels(what string, m map[string]string) {
	if len(m) > MaxLabels {
		c.fail(what)
		return
	}
	for k, v := range m {
		c.long(what, k)
		c.long(what, v)
	}
}

func (c *checker) time(what, s string) {
	if s == "" {
		return
	}
	if _, err := ParseTime(s); err != nil {
		c.fail(what)
	}
}

func (c *checker) nonNegative(what string, n ...int64) {
	for _, x := range n {
		if x < 0 {
			c.fail(what)
		}
	}
}

// printableLong is printable that also allows tab and line feed, as in labels and shell
// commands. Other control and invisible characters (direction overrides) are refused.
func printableLong(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r != '\n' && r != '\t' && !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func (o *StateObjects) check() error {
	var c checker
	if o.Host != nil {
		h := o.Host
		if h.CPUs < 0 || h.CPUs > 1<<20 || h.MemoryBytes < 0 {
			c.fail("host numbers")
		}
		for name, v := range map[string]string{
			"name": h.Name, "operating_system": h.OperatingSystem, "os_type": h.OSType,
			"kernel_version": h.KernelVersion, "architecture": h.Architecture,
			"docker_version": h.DockerVersion, "api_version": h.APIVersion, "system_time": h.SystemTime,
			"storage_driver": h.StorageDriver,
		} {
			c.text("host."+name, v)
		}
	}
	if len(o.Containers) > MaxContainers || len(o.Networks) > MaxNetworks || len(o.Volumes) > MaxVolumes || len(o.Images) > MaxImages {
		c.fail("too many objects")
		return c.err
	}
	seen := map[string]bool{}
	for i := range o.Containers {
		x := &o.Containers[i]
		if !ValidContainerID(x.ID) || seen[x.ID] {
			c.fail("container id")
		}
		seen[x.ID] = true
		x.check(&c)
	}
	clear(seen)
	for i := range o.Networks {
		n := &o.Networks[i]
		if !ValidNetworkID(n.ID) || seen[n.ID] {
			c.fail("network id")
		}
		seen[n.ID] = true
		c.text("network", n.Name)
		c.text("network", n.Driver)
		c.text("network", n.Scope)
		c.text("network", n.IPAMDriver)
		c.time("network.created", n.Created)
		if len(n.Subnets) > MaxSmallList {
			c.fail("network.subnets")
		}
		for _, s := range n.Subnets {
			c.text("network.subnet", s.Subnet)
			c.text("network.subnet", s.Gateway)
			c.text("network.subnet", s.IPRange)
		}
		c.labels("network.options", n.Options)
		c.labels("network.labels", n.Labels)
	}
	clear(seen)
	for i := range o.Volumes {
		v := &o.Volumes[i]
		if !ValidVolumeName(v.Name) || seen[v.Name] {
			c.fail("volume name")
		}
		seen[v.Name] = true
		c.text("volume", v.Driver)
		c.text("volume", v.Scope)
		c.time("volume.created", v.Created)
		c.labels("volume.options", v.Options)
		c.labels("volume.labels", v.Labels)
		if v.SizeBytes < -1 {
			c.fail("volume.size_bytes")
		}
	}
	clear(seen)
	for i := range o.Images {
		m := &o.Images[i]
		if !ValidImageID(m.ID) || seen[m.ID] {
			c.fail("image id")
		}
		seen[m.ID] = true
		c.list("image.tags", m.Tags, MaxSmallList, true)
		c.list("image.digests", m.Digests, MaxSmallList, true)
		c.time("image.created", m.Created)
		c.labels("image.labels", m.Labels)
		if m.SizeBytes < -1 {
			c.fail("image.size_bytes")
		}
	}
	if d := o.DiskUsage; d != nil {
		if _, err := ParseTime(d.Collected); err != nil {
			c.fail("disk_usage.collected")
		}
		for _, t := range []UsageTotal{d.Images, d.Containers, d.Volumes, d.BuildCache} {
			c.nonNegative("disk_usage", t.Count, t.Active, t.SizeBytes, t.ReclaimableBytes)
		}
	}
	return c.err
}

func (x *Container) check(c *checker) {
	c.text("container.name", x.Name)
	c.long("container.image", x.Image)
	if x.ImageID != "" && !ValidImageID(x.ImageID) {
		c.fail("container.image_id")
	}
	c.time("container.created", x.Created)
	c.time("container.started_at", x.StartedAt)
	c.time("container.finished_at", x.FinishedAt)
	for _, s := range []string{x.State, x.Health, x.RestartPolicy, x.NetworkMode, x.User, x.PidMode, x.IpcMode,
		x.Hostname, x.LogDriver} {
		c.text("container", s)
	}
	c.long("container.working_dir", x.WorkingDir)
	c.list("container.extra_hosts", x.ExtraHosts, MaxSmallList, true)
	c.nonNegative("container numbers", int64(x.RestartCount), int64(x.RestartMax))
	c.labels("container.labels", x.Labels)
	c.labels("container.log_options", x.LogOptions)
	if len(x.Ports) > MaxListItems {
		c.fail("container.ports")
	}
	for _, p := range x.Ports {
		if p.Port < 0 || p.Port > 65535 || p.HostPort < 0 || p.HostPort > 65535 {
			c.fail("container.ports")
		}
		c.text("container.ports", p.Proto)
		c.text("container.ports", p.HostIP)
	}
	if len(x.Networks) > MaxSmallList {
		c.fail("container.networks")
	}
	for _, n := range x.Networks {
		c.text("container.networks", n.Network)
		if n.NetworkID != "" && !ValidNetworkID(n.NetworkID) {
			c.fail("container.networks.network_id")
		}
		for _, s := range []string{n.IPv4, n.IPv6, n.Gateway, n.MAC, n.FixedIPv4, n.FixedIPv6} {
			c.text("container.networks", s)
		}
		c.list("container.networks.aliases", n.Aliases, MaxSmallList, false)
		c.list("container.networks.dns_names", n.DNSNames, MaxSmallList, false)
	}
	if len(x.Mounts) > MaxListItems {
		c.fail("container.mounts")
	}
	for _, m := range x.Mounts {
		c.text("container.mounts", m.Type)
		c.text("container.mounts", m.Name)
		c.text("container.mounts", m.Driver)
		c.long("container.mounts", m.Source)
		c.long("container.mounts", m.Destination)
	}
	r := x.Resources
	c.text("container.resources", r.CpusetCPUs)
	c.nonNegative("container.resources", r.NanoCPUs, r.CPUShares, r.CPUPeriod, r.MemoryBytes, r.MemoryReservation, r.ShmSize)
	if r.CPUQuota < -1 || r.MemorySwap < -1 || r.PidsLimit < -1 {
		c.fail("container.resources")
	}
	c.list("container.cap_add", x.CapAdd, MaxSmallList, false)
	c.list("container.cap_drop", x.CapDrop, MaxSmallList, false)
	c.list("container.devices", x.Devices, MaxListItems, true)
	c.list("container.security_opt", x.SecurityOpt, MaxSmallList, true)
	if h := x.Healthcheck; h != nil {
		c.list("container.healthcheck", h.Test, MaxListItems, true)
		c.nonNegative("container.healthcheck", h.IntervalMs, h.TimeoutMs, h.StartPeriodMs, int64(h.Retries))
	}
	c.list("container.entrypoint", x.Entrypoint, MaxListItems, true)
	c.list("container.cmd", x.Cmd, MaxListItems, true)
	c.list("container.env", x.Env, MaxListItems, true)
}

func (d *StateDelete) check() error {
	var c checker
	if len(d.Containers) > MaxContainers || len(d.Networks) > MaxNetworks || len(d.Volumes) > MaxVolumes || len(d.Images) > MaxImages {
		c.fail("delete")
	}
	for _, id := range d.Containers {
		if !ValidContainerID(id) {
			c.fail("delete.containers")
		}
	}
	for _, id := range d.Networks {
		if !ValidNetworkID(id) {
			c.fail("delete.networks")
		}
	}
	for _, n := range d.Volumes {
		if !ValidVolumeName(n) {
			c.fail("delete.volumes")
		}
	}
	for _, id := range d.Images {
		if !ValidImageID(id) {
			c.fail("delete.images")
		}
	}
	return c.err
}
