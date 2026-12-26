// Package collect turns what Docker tells into the objects of a state delivery (prompt
// 6.18, architecture 5.10): every value that may hold a secret is hidden with package
// redact, every text is cut and made printable, every list is cut to the limits of the
// protocol. The agent uses it for its host, the server for its own (D-61). Reveal reads
// the hidden values of one container again (architecture 5.12).
//
// Only the Docker API is read: no /proc, no /sys, no files of the host (prompt 6.18).
package collect

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"

	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/redact"
)

// Docker is the part of the Docker client that collect reads.
type Docker interface {
	Host(ctx context.Context) (dockerapi.HostInfo, error)
	Containers(ctx context.Context) ([]container.Summary, error)
	Container(ctx context.Context, id string) (container.InspectResponse, error)
	Networks(ctx context.Context) ([]network.Summary, error)
	Volumes(ctx context.Context) ([]volume.Volume, error)
	Images(ctx context.Context) ([]image.Summary, error)
}

// Read reads host, containers, networks, volumes and images, with the values hidden by
// rules. sizes are the volume sizes from the last system/df (nil: unknown). A container
// that disappears between list and inspect is left out.
func Read(ctx context.Context, d Docker, rules *redact.Rules, sizes map[string]int64) (*protocol.StateObjects, error) {
	h, err := d.Host(ctx)
	if err != nil {
		return nil, fmt.Errorf("host: %w", err)
	}
	list, err := d.Containers(ctx)
	if err != nil {
		return nil, fmt.Errorf("containers: %w", err)
	}
	names := make(map[string]string, len(list))
	for _, c := range list {
		if len(c.Names) > 0 {
			names[c.ID] = strings.TrimPrefix(c.Names[0], "/")
		}
	}
	o := &protocol.StateObjects{Host: HostOf(h)}
	for _, c := range list {
		if len(o.Containers) >= protocol.MaxContainers {
			break
		}
		in, err := d.Container(ctx, c.ID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue // removed in between; the next read or event brings the truth
		}
		if x, ok := ContainerOf(in, rules, names); ok {
			o.Containers = append(o.Containers, x)
		}
	}
	nets, err := d.Networks(ctx)
	if err != nil {
		return nil, fmt.Errorf("networks: %w", err)
	}
	for _, n := range nets {
		if x, ok := networkOf(n, rules); ok && len(o.Networks) < protocol.MaxNetworks {
			o.Networks = append(o.Networks, x)
		}
	}
	vols, err := d.Volumes(ctx)
	if err != nil {
		return nil, fmt.Errorf("volumes: %w", err)
	}
	for _, v := range vols {
		if x, ok := volumeOf(v, rules, sizes); ok && len(o.Volumes) < protocol.MaxVolumes {
			o.Volumes = append(o.Volumes, x)
		}
	}
	imgs, err := d.Images(ctx)
	if err != nil {
		return nil, fmt.Errorf("images: %w", err)
	}
	for _, m := range imgs {
		if x, ok := imageOf(m, rules); ok && len(o.Images) < protocol.MaxImages {
			o.Images = append(o.Images, x)
		}
	}
	protocol.SortObjects(o)
	return o, nil
}

// DiskUsageOf turns the answer of system/df into the protocol's object.
func DiskUsageOf(d dockerapi.DiskUsage, at time.Time) *protocol.DiskUsage {
	t := func(u dockerapi.UsageTotal) protocol.UsageTotal {
		return protocol.UsageTotal{Count: max(u.Count, 0), Active: max(u.Active, 0), SizeBytes: max(u.SizeBytes, 0),
			ReclaimableBytes: max(u.ReclaimableBytes, 0)}
	}
	return &protocol.DiskUsage{Collected: protocol.FormatTime(at), Images: t(d.Images), Containers: t(d.Containers),
		Volumes: t(d.Volumes), BuildCache: t(d.BuildCache)}
}

// HostOf turns Docker's info and version into the protocol's host object.
func HostOf(h dockerapi.HostInfo) *protocol.Host {
	return &protocol.Host{
		Name: Short(h.Name), OperatingSystem: Short(h.OperatingSystem), OSType: Short(h.OSType),
		KernelVersion: Short(h.KernelVersion), Architecture: Short(h.Architecture),
		CPUs: min(max(h.CPUs, 0), 1<<20), MemoryBytes: max(h.MemoryBytes, 0),
		DockerVersion: Short(h.DockerVersion), APIVersion: Short(h.APIVersion), SystemTime: Short(h.SystemTime),
		StorageDriver: Short(h.StorageDriver),
	}
}

// ContainerOf turns one inspected container into the protocol's object. names maps
// container IDs to names, for network_mode container:<id>. It reports false for an answer
// without a valid ID.
func ContainerOf(in container.InspectResponse, rules *redact.Rules, names map[string]string) (protocol.Container, bool) {
	if !protocol.ValidContainerID(in.ID) {
		return protocol.Container{}, false
	}
	x := protocol.Container{ID: in.ID, Name: Short(strings.TrimPrefix(in.Name, "/")), Created: dockerTime(in.Created)}
	cut := &cutter{}
	if strings.HasPrefix(in.Image, "sha256:") && len(in.Image) == 71 {
		x.ImageID = in.Image
	}
	if s := in.State; s != nil {
		x.State = Short(string(s.Status))
		// Docker keeps the health of a container that no longer runs, and marks a stopped one
		// unhealthy; only a running or paused one has a health that holds.
		if s.Health != nil && (s.Status == container.StateRunning || s.Status == container.StatePaused) {
			x.Health = Short(string(s.Health.Status))
		}
		x.StartedAt, x.FinishedAt = dockerTime(s.StartedAt), dockerTime(s.FinishedAt)
		x.ExitCode, x.OOMKilled = s.ExitCode, s.OOMKilled
	}
	x.RestartCount = max(in.RestartCount, 0)
	if c := in.Config; c != nil {
		x.Image = Long(c.Image)
		x.Labels = cut.labels(c.Labels, rules.Label)
		x.User, x.WorkingDir, x.Hostname = Short(c.User), Long(c.WorkingDir), Short(c.Hostname)
		x.Entrypoint = cut.args(rules.Args(c.Entrypoint))
		x.Cmd = cut.args(rules.Args(c.Cmd))
		env := make([]string, 0, len(c.Env))
		for _, e := range c.Env {
			env = append(env, rules.Env(e))
		}
		x.Env = cut.args(env)
		if h := c.Healthcheck; h != nil && len(h.Test) > 0 && h.Test[0] == "NONE" {
			// Docker writes a check switched off as the test NONE and keeps the times of the image.
			x.Healthcheck = &protocol.Healthcheck{Disabled: true, Test: []string{}}
		} else if h != nil && len(h.Test) > 0 {
			x.Healthcheck = &protocol.Healthcheck{Test: cut.args(rules.Args(h.Test)), IntervalMs: h.Interval.Milliseconds(),
				TimeoutMs: h.Timeout.Milliseconds(), StartPeriodMs: h.StartPeriod.Milliseconds(), Retries: max(h.Retries, 0)}
			x.Healthcheck.IntervalMs = max(x.Healthcheck.IntervalMs, 0)
			x.Healthcheck.TimeoutMs = max(x.Healthcheck.TimeoutMs, 0)
			x.Healthcheck.StartPeriodMs = max(x.Healthcheck.StartPeriodMs, 0)
		}
	}
	if hc := in.HostConfig; hc != nil {
		x.RestartPolicy, x.RestartMax = Short(string(hc.RestartPolicy.Name)), max(hc.RestartPolicy.MaximumRetryCount, 0)
		x.NetworkMode = Short(networkMode(hc.NetworkMode, names))
		x.Privileged, x.ReadOnly = hc.Privileged, hc.ReadonlyRootfs
		x.CapAdd, x.CapDrop = cut.small(hc.CapAdd), cut.small(hc.CapDrop)
		x.SecurityOpt = cut.list(hc.SecurityOpt, protocol.MaxSmallList, Long)
		x.PidMode, x.IpcMode = Short(string(hc.PidMode)), Short(string(hc.IpcMode))
		devices := make([]string, 0, len(hc.Devices))
		for _, d := range hc.Devices {
			devices = append(devices, d.PathOnHost+":"+d.PathInContainer+":"+d.CgroupPermissions)
		}
		x.Devices = cut.list(devices, protocol.MaxListItems, Long)
		x.ExtraHosts = cut.list(hc.ExtraHosts, protocol.MaxSmallList, Long)
		x.LogDriver = Short(hc.LogConfig.Type)
		x.LogOptions = cut.labels(hc.LogConfig.Config, rules.Option)
		r := hc.Resources
		x.Resources = protocol.Resources{
			NanoCPUs: max(r.NanoCPUs, 0), CPUShares: max(r.CPUShares, 0), CPUQuota: max(r.CPUQuota, -1),
			CPUPeriod: max(r.CPUPeriod, 0), CpusetCPUs: Short(r.CpusetCpus), MemoryBytes: max(r.Memory, 0),
			MemoryReservation: max(r.MemoryReservation, 0), MemorySwap: max(r.MemorySwap, -1), ShmSize: max(hc.ShmSize, 0),
		}
		if r.PidsLimit != nil {
			x.Resources.PidsLimit = max(*r.PidsLimit, -1)
		}
	}
	x.Ports = cut.ports(portsOf(in))
	if ns := in.NetworkSettings; ns != nil {
		for name, e := range ns.Networks {
			if e == nil {
				continue
			}
			x.Networks = append(x.Networks, endpointOf(name, e, cut))
		}
		slices.SortFunc(x.Networks, func(a, b protocol.Endpoint) int { return cmp.Compare(a.Network, b.Network) })
		if len(x.Networks) > protocol.MaxSmallList {
			x.Networks, cut.truncated = x.Networks[:protocol.MaxSmallList], true
		}
	}
	for _, m := range in.Mounts {
		x.Mounts = append(x.Mounts, protocol.Mount{Type: Short(string(m.Type)), Name: Short(m.Name), Source: Long(m.Source),
			Destination: Long(m.Destination), Driver: Short(m.Driver), RW: m.RW})
	}
	slices.SortFunc(x.Mounts, func(a, b protocol.Mount) int { return cmp.Compare(a.Destination, b.Destination) })
	if len(x.Mounts) > protocol.MaxListItems {
		x.Mounts, cut.truncated = x.Mounts[:protocol.MaxListItems], true
	}
	x.Truncated = cut.truncated
	return x, true
}

// networkMode resolves container:<id> to container:<name> (prompt 6.18).
func networkMode(m container.NetworkMode, names map[string]string) string {
	if !m.IsContainer() {
		return string(m)
	}
	ref := m.ConnectedContainer()
	if n, ok := names[ref]; ok {
		return "container:" + n
	}
	for id, n := range names {
		if len(ref) >= 12 && strings.HasPrefix(id, ref) {
			return "container:" + n
		}
	}
	return string(m)
}

func endpointOf(name string, e *network.EndpointSettings, cut *cutter) protocol.Endpoint {
	out := protocol.Endpoint{Network: Short(name), Aliases: cut.small(e.Aliases), DNSNames: cut.small(e.DNSNames)}
	if protocol.ValidNetworkID(e.NetworkID) {
		out.NetworkID = e.NetworkID
	}
	out.IPv4 = withPrefix(e.IPAddress, e.IPPrefixLen)
	out.IPv6 = withPrefix(e.GlobalIPv6Address, e.GlobalIPv6PrefixLen)
	if e.Gateway.IsValid() {
		out.Gateway = e.Gateway.String()
	}
	if len(e.MacAddress) > 0 {
		out.MAC = Short(e.MacAddress.String())
	}
	if c := e.IPAMConfig; c != nil {
		if c.IPv4Address.IsValid() {
			out.FixedIPv4 = c.IPv4Address.String()
		}
		if c.IPv6Address.IsValid() {
			out.FixedIPv6 = c.IPv6Address.String()
		}
	}
	return out
}

// withPrefix writes an address with its prefix length, as 172.18.0.5/16; without a
// known length the address alone.
func withPrefix(a netip.Addr, bits int) string {
	if !a.IsValid() {
		return ""
	}
	if bits <= 0 || bits > a.BitLen() {
		return a.String()
	}
	return netip.PrefixFrom(a, bits).String()
}

// portsOf lists the published ports of a running container, or the configured ones of a
// stopped container, and the exposed ports without a binding.
func portsOf(in container.InspectResponse) []protocol.Port {
	var bindings network.PortMap
	if in.NetworkSettings != nil && len(in.NetworkSettings.Ports) > 0 {
		bindings = in.NetworkSettings.Ports
	} else if in.HostConfig != nil {
		bindings = in.HostConfig.PortBindings
	}
	seen := map[network.Port]bool{}
	var out []protocol.Port
	for p, bs := range bindings {
		seen[p] = true
		if len(bs) == 0 {
			out = append(out, protocol.Port{Port: int(p.Num()), Proto: string(p.Proto())})
			continue
		}
		for _, b := range bs {
			x := protocol.Port{Port: int(p.Num()), Proto: string(p.Proto())}
			if b.HostIP.IsValid() {
				x.HostIP = b.HostIP.String()
			}
			hp, _, _ := strings.Cut(b.HostPort, "-")
			if n, err := strconv.Atoi(hp); err == nil && n > 0 && n <= 65535 {
				x.HostPort = n
			}
			out = append(out, x)
		}
	}
	if in.Config != nil {
		for p := range in.Config.ExposedPorts {
			if !seen[p] {
				out = append(out, protocol.Port{Port: int(p.Num()), Proto: string(p.Proto())})
			}
		}
	}
	slices.SortFunc(out, func(a, b protocol.Port) int {
		return cmp.Or(cmp.Compare(a.Port, b.Port), cmp.Compare(a.Proto, b.Proto), cmp.Compare(a.HostIP, b.HostIP),
			cmp.Compare(a.HostPort, b.HostPort))
	})
	return slices.Compact(out)
}

func networkOf(n network.Summary, rules *redact.Rules) (protocol.Network, bool) {
	if !protocol.ValidNetworkID(n.ID) {
		return protocol.Network{}, false
	}
	cut := &cutter{}
	out := protocol.Network{ID: n.ID, Name: Short(n.Name), Driver: Short(n.Driver), Scope: Short(n.Scope),
		Internal: n.Internal, Attachable: n.Attachable, IPv6: n.EnableIPv6, IPAMDriver: Short(n.IPAM.Driver),
		Options: cut.labels(n.Options, rules.Option), Labels: cut.labels(n.Labels, rules.Label)}
	if !n.Created.IsZero() && n.Created.Year() > 1 {
		out.Created = protocol.FormatTime(n.Created)
	}
	for _, c := range n.IPAM.Config {
		s := protocol.Subnet{}
		if c.Subnet.IsValid() {
			s.Subnet = c.Subnet.String()
		}
		if c.Gateway.IsValid() {
			s.Gateway = c.Gateway.String()
		}
		if c.IPRange.IsValid() {
			s.IPRange = c.IPRange.String()
		}
		if len(out.Subnets) < protocol.MaxSmallList {
			out.Subnets = append(out.Subnets, s)
		}
	}
	return out, true
}

func volumeOf(v volume.Volume, rules *redact.Rules, sizes map[string]int64) (protocol.Volume, bool) {
	if !protocol.ValidVolumeName(v.Name) {
		return protocol.Volume{}, false
	}
	cut := &cutter{}
	size := int64(-1)
	if s, ok := sizes[v.Name]; ok && s >= 0 {
		size = s
	}
	return protocol.Volume{Name: v.Name, Driver: Short(v.Driver), Scope: Short(v.Scope), Created: dockerTime(v.CreatedAt),
		Options: cut.labels(v.Options, rules.Option), Labels: cut.labels(v.Labels, rules.Label), SizeBytes: size}, true
}

func imageOf(m image.Summary, rules *redact.Rules) (protocol.Image, bool) {
	if !protocol.ValidImageID(m.ID) {
		return protocol.Image{}, false
	}
	cut := &cutter{}
	out := protocol.Image{ID: m.ID, SizeBytes: max(m.Size, -1), Labels: cut.labels(m.Labels, rules.Label)}
	if m.Created > 0 {
		out.Created = protocol.FormatTime(time.Unix(m.Created, 0))
	}
	for _, t := range m.RepoTags {
		if t != "<none>:<none>" {
			out.Tags = append(out.Tags, t)
		}
	}
	for _, d := range m.RepoDigests {
		if d != "<none>@<none>" {
			out.Digests = append(out.Digests, d)
		}
	}
	slices.Sort(out.Tags)
	slices.Sort(out.Digests)
	out.Tags = cut.list(out.Tags, protocol.MaxSmallList, Long)
	out.Digests = cut.list(out.Digests, protocol.MaxSmallList, Long)
	return out, true
}

// dockerTime turns a time of the Docker API into the protocol's form; Docker's zero time
// ("0001-01-01T00:00:00Z") and anything unreadable become "".
func dockerTime(s string) string {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() < 1971 {
		return ""
	}
	return protocol.FormatTime(t)
}

// cutter cuts lists and maps to the limits of the protocol and remembers whether it did.
type cutter struct {
	truncated bool
}

func (c *cutter) list(l []string, n int, clean func(string) string) []string {
	if len(l) == 0 {
		return nil
	}
	if len(l) > n {
		l, c.truncated = l[:n], true
	}
	out := make([]string, len(l))
	for i, s := range l {
		out[i] = clean(s)
	}
	return out
}

func (c *cutter) small(l []string) []string { return c.list(l, protocol.MaxSmallList, Short) }

func (c *cutter) args(l []string) []string { return c.list(l, protocol.MaxListItems, Long) }

// labels hides values with hide and cuts keys and values. Beyond the limit the keys in
// sorted order are kept, so that the same labels give the same result.
func (c *cutter) labels(m map[string]string, hide func(k, v string) string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if len(keys) > protocol.MaxLabels {
		keys, c.truncated = keys[:protocol.MaxLabels], true
	}
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		out[Long(k)] = Long(hide(k, m[k]))
	}
	return out
}

func (c *cutter) ports(p []protocol.Port) []protocol.Port {
	if len(p) > protocol.MaxListItems {
		p, c.truncated = p[:protocol.MaxListItems], true
	}
	return p
}

// Short makes s printable and cuts it to the protocol's limit for names.
func Short(s string) string { return clean(s, protocol.MaxText, false) }

// Long makes s printable, keeping tab and line feed, and cuts it to the limit for values.
// A cut value that was hidden stays hidden: "***" is short.
func Long(s string) string { return clean(s, protocol.MaxLongText, true) }

// clean replaces control and invisible characters with "?", so that a strange daemon
// cannot make the server refuse the delivery, and cuts at a rune boundary.
func clean(s string, n int, long bool) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "?")
	}
	allowed := func(r rune) bool { return unicode.IsPrint(r) || (long && (r == '\n' || r == '\t')) }
	if strings.IndexFunc(s, func(r rune) bool { return !allowed(r) }) >= 0 {
		s = strings.Map(func(r rune) rune {
			if allowed(r) {
				return r
			}
			return '?'
		}, s)
	}
	return redact.Cut(s, n)
}
