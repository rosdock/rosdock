package findings

import "strconv"

// The codes of the findings, documented in docs/findings.md. A code never changes its meaning;
// a label or an ignore entry names it.
const (
	// Containers (6.19).
	CodePortBypass          = "port.bypass"           // ports, expected, routed, reason
	CodeSocketPublic        = "socket.public"         // ports
	CodeSocketHostNetwork   = "socket.host-network"   //
	CodeSocketMounted       = "socket.mounted"        // source
	CodePrivileged          = "container.privileged"  //
	CodePidHost             = "container.pid-host"    //
	CodeSysAdmin            = "container.sys-admin"   // capability
	CodeStopped             = "container.stopped"     // state, restart, exit_code
	CodeNoCompose           = "container.no-compose"  //
	CodeEgressBypass        = "egress.bypass"         // proxies (D-74)
	CodeEgressOffline       = "egress.offline"        // (D-74)
	CodeExtraHostNowhere    = "extra-host.nowhere"    // entries (D-124)
	CodeExtraHostNotFixed   = "extra-host.not-fixed"  // entries, targets (D-124)
	CodeRouteOpen           = "route.open"            // proxy, container, address, port, hosts, paths, app_login (D-119, D-121)
	CodeHostClockSkew       = "host.clock-skew"       // seconds (D-84)
	CodeNetworkEmpty        = "network.empty"         //
	CodeNetworkName         = "network.name"          // project
	CodeNetworkForbidden    = "network.forbidden"     // subnet, forbidden, suggest (D-68)
	CodeNetworkOutsideStack = "network.outside-stack" // subnet, stack_cidr, suggest
	CodeNetworkSize         = "network.size"          // subnet
	CodeNetworkOverlap      = "network.overlap"       // subnet, networks
	CodeHubPattern          = "hub.pattern"           // purpose, pattern
	CodeHubNotInternal      = "hub.not-internal"      // purpose
	CodeHubMissing          = "hub.missing"           // purpose, hub
	CodeHubStacks           = "hub.stacks"            // purpose, stacks
	CodeHubNumberTwice      = "hub.number-twice"      // number, purpose, networks
	CodeHubNumberShared     = "hub.number-shared"     // number, services
	CodeHubServiceNumbers   = "hub.service-numbers"   // service, numbers
)

// Codes lists every code of a host and of the settings, for the filter of the findings page
// and the check of the documentation.
var Codes = []string{
	CodePortBypass, CodeSocketPublic, CodeSocketHostNetwork, CodeSocketMounted, CodePrivileged, CodePidHost,
	CodeSysAdmin, CodeStopped, CodeNoCompose, CodeEgressBypass, CodeEgressOffline, CodeExtraHostNowhere,
	CodeExtraHostNotFixed, CodeRouteOpen, CodeHostClockSkew, CodeNetworkEmpty, CodeNetworkName,
	CodeNetworkForbidden, CodeNetworkOutsideStack, CodeNetworkSize, CodeNetworkOverlap, CodeHubPattern,
	CodeHubNotInternal, CodeHubMissing, CodeHubStacks, CodeHubNumberTwice, CodeHubNumberShared,
	CodeHubServiceNumbers,
	// The settings of all hosts (D-94), with the codes of rosdockyml.Note.
	"machine.duplicate", "machine.vmid_duplicate", "site.conflict", "machine.unknown",
}

func itoa(n int) string { return strconv.Itoa(n) }
