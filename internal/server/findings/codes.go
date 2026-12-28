package findings

import (
	"strconv"

	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// The codes of the findings, documented in docs/findings.md. A code never changes its meaning;
// a label or an ignore entry names it.
const (
	// Containers (6.19, D-74, D-124).
	CodePortBypass        = "port.bypass"
	CodeSocketPublic      = "socket.public"
	CodeSocketHostNetwork = "socket.host-network"
	CodeSocketMounted     = "socket.mounted"
	CodePrivileged        = "container.privileged"
	CodePidHost           = "container.pid-host"
	CodeSysAdmin          = "container.sys-admin"
	CodeStopped           = "container.stopped"
	CodeNoCompose         = "container.no-compose"
	CodeEgressBypass      = "egress.bypass"
	CodeEgressOffline     = "egress.offline"
	CodeExtraHostNowhere  = "extra-host.nowhere"
	CodeExtraHostNotFixed = "extra-host.not-fixed"

	// Thresholds of the metrics (6.22, D-174).
	CodeMetricsHostCPU         = "metrics.host-cpu"
	CodeMetricsHostMemory      = "metrics.host-memory"
	CodeMetricsContainerMemory = "metrics.container-memory"
	CodeMetricsDockerDisk      = "metrics.docker-disk"
	CodeMetricsDockerGrowth    = "metrics.docker-growth"

	// Routes (D-119, D-121) and the host (D-84).
	CodeRouteOpen = "route.open"
	// A Traefik router names an entry point the proxy does not have (D-190).
	CodeRouteEntrypointMissing = "route.entrypoint-missing"
	CodeHostClockSkew          = "host.clock-skew"

	// Sablier (D-148).
	CodeSablierGroupEmpty = "sablier.group-empty"
	CodeSablierNeverWoken = "sablier.never-woken"
	CodeSablierRouteLost  = "sablier.route-lost"

	// Volumes, the stacks folder and labels that do nothing (D-159).
	CodeVolumeUnnamed       = "volume.unnamed"
	CodeVolumeOrphaned      = "volume.orphaned"
	CodeVolumeProjectGone   = "volume.project-gone"
	CodeStacksNoDir         = "stacks.no-dir"
	CodeStackComposeMissing = "stack.compose-file-missing"
	CodeStackComposeDiffers = "stack.compose-files-differ"
	CodeStackFilesMissing   = "stack.files-entry-missing"
	CodeSablierLabelInvalid = "sablier.label-invalid"
	CodeDNSWeaverNoReader   = "dnsweaver.no-reader"
	CodeDNSMissing          = "dns.missing"
	CodeDNSOtherTarget      = "dns.other-target"
	CodeDNSMissingAtAgent   = "dns.missing-at-agent"      // D-171
	CodeDNSOtherAtAgent     = "dns.other-target-at-agent" // D-171

	// Files of the repository (D-132, D-161).
	CodeRepoSecret    = "repo.secret"
	CodeRepoUnchecked = "repo.unchecked"

	// Networks and the IP plan (6.19, D-68).
	CodeNetworkEmpty        = "network.empty"
	CodeNetworkName         = "network.name"
	CodeNetworkForbidden    = "network.forbidden"
	CodeNetworkOutsideStack = "network.outside-stack"
	CodeNetworkSize         = "network.size"
	CodeNetworkOverlap      = "network.overlap"
	CodeHubPattern          = "hub.pattern"
	CodeHubNotInternal      = "hub.not-internal"
	CodeHubMissing          = "hub.missing"
	CodeHubStacks           = "hub.stacks"
	CodeHubNumberTwice      = "hub.number-twice"
	CodeHubNumberShared     = "hub.number-shared"
	CodeHubServiceNumbers   = "hub.service-numbers"
)

// Codes maps every code to the parameters its text may use, besides object and host, which
// every finding has. The findings of the settings (D-94) have the codes of rosdockyml.Note.
var Codes = map[string][]string{
	CodePortBypass:        {"ports", "expected", "routed", "reason"},
	CodeSocketPublic:      {"ports"},
	CodeSocketHostNetwork: {},
	CodeSocketMounted:     {"source"},
	CodePrivileged:        {},
	CodePidHost:           {},
	CodeSysAdmin:          {"capability"},
	CodeStopped:           {"state", "restart", "exit_code"},
	CodeNoCompose:         {},
	CodeEgressBypass:      {"proxies"},
	CodeEgressOffline:     {},
	CodeExtraHostNowhere:  {"entries"},
	CodeExtraHostNotFixed: {"entries", "targets"},

	CodeMetricsHostCPU:         {"limit", "minutes"},
	CodeMetricsHostMemory:      {"limit", "minutes"},
	CodeMetricsContainerMemory: {"limit", "minutes"},
	CodeMetricsDockerDisk:      {"limit", "minutes"},
	CodeMetricsDockerGrowth:    {"limit"},

	CodeRouteOpen:              {"proxy", "container", "target", "port", "hosts", "paths", "app_login"},
	CodeRouteEntrypointMissing: {"proxy", "container", "router", "entrypoints", "like", "active", "off", "spelling"},
	CodeHostClockSkew:          {"seconds"},

	CodeSablierGroupEmpty: {"proxy", "container", "group"},
	CodeSablierNeverWoken: {},
	CodeSablierRouteLost:  {"proxy", "route"},

	CodeVolumeUnnamed:       {"count", "destinations"},
	CodeVolumeOrphaned:      {},
	CodeVolumeProjectGone:   {"project"},
	CodeStacksNoDir:         {"dir"},
	CodeStackComposeMissing: {"stack", "files"},
	CodeStackComposeDiffers: {"stack", "files", "listed"},
	CodeStackFilesMissing:   {"stack", "files"},
	CodeSablierLabelInvalid: {"labels"},
	CodeDNSWeaverNoReader:   {"names"},
	CodeDNSMissing:          {"names", "servers"},
	CodeDNSOtherTarget:      {"names", "servers", "answers"},
	CodeDNSMissingAtAgent:   {"names", "agents"},
	CodeDNSOtherAtAgent:     {"names", "agents", "answers"},
	CodeRepoSecret:          {"file", "line", "rule", "more"},
	CodeRepoUnchecked:       {"file"},

	CodeNetworkEmpty:        {},
	CodeNetworkName:         {"project"},
	CodeNetworkForbidden:    {"subnet", "forbidden", "suggest"},
	CodeNetworkOutsideStack: {"subnet", "stack_cidr", "suggest"},
	CodeNetworkSize:         {"subnet"},
	CodeNetworkOverlap:      {"subnet", "networks"},
	CodeHubPattern:          {"purpose", "pattern"},
	CodeHubNotInternal:      {"purpose"},
	CodeHubMissing:          {"purpose", "hub"},
	CodeHubStacks:           {"purpose", "stacks"},
	CodeHubNumberTwice:      {"number", "purpose", "networks"},
	CodeHubNumberShared:     {"number", "services"},
	CodeHubServiceNumbers:   {"service", "numbers"},

	rosdockyml.NoteMachineTwice:   rosdockyml.NoteCodes[rosdockyml.NoteMachineTwice],
	rosdockyml.NoteVMIDTwice:      rosdockyml.NoteCodes[rosdockyml.NoteVMIDTwice],
	rosdockyml.NoteSiteConflict:   rosdockyml.NoteCodes[rosdockyml.NoteSiteConflict],
	rosdockyml.NoteMachineUnknown: rosdockyml.NoteCodes[rosdockyml.NoteMachineUnknown],
}

func itoa(n int) string { return strconv.Itoa(n) }
