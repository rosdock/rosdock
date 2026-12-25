package rosdockyml

import (
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
)

// schemaText is the description of each key in the schemas (D-168), in English like every
// file of the repository. A key is named by the end of its path: "internet.inbound" stands for
// internet.inbound in the global file, under a site and in the file of an agent; the longest
// match wins. "*" stands for a name of your own.
var schemaText = map[string]string{ // #nosec G101 -- descriptions of keys, not credentials
	"sites":                         "Sites of the homelab, each with the hosts (agents) that stand there.",
	"sites.*.agents":                "The agents (hosts) at this site, by their names.",
	"sites.*.timezone":              "Time zone of the hosts at this site, an IANA name such as Europe/Berlin.",
	"timezone":                      "Time zone of this host, an IANA name such as Europe/Berlin; else the one of its site.",
	"redact_patterns":               "Names of environment variables, labels or arguments whose values rosdock hides, with * and ?, case ignored; in addition to the built-in ones.",
	"ip_plan":                       "The IP plan: which address ranges are for what.",
	"ip_plan.forbidden_cidrs":       "Address ranges that no Docker network may use, such as those of your home network.",
	"ip_plan.legacy_network":        "The old network that the networks of the stacks replace.",
	"ip_plan.stack_cidr":            "The range from which the networks of the stacks take their addresses, in CIDR notation.",
	"ip_plan.stack_reserved_cidrs":  "Parts of stack_cidr that stay free.",
	"ip_plan.purposes":              "Ranges for a purpose, such as proxy or database networks.",
	"ip_plan.purposes.name":         "Name of the purpose.",
	"ip_plan.purposes.cidr":         "The range of the purpose, in CIDR notation.",
	"ip_plan.purposes.pattern":      "Names of the networks of this purpose, as a regular expression; set, a network must also match it.",
	"ip_plan.purposes.hub":          "The network that the others of this purpose meet at.",
	"ip_plan.purposes.label":        "Name of the purpose in the UI.",
	"ip_plan.purposes.color":        "Colour of the purpose in the UI, such as #3b82f6.",
	"graph":                         "Settings of the network map.",
	"graph.collapse_networks_at":    "From how many networks on a host the map folds them together.",
	"graph.lines_max_members":       "Networks with more members are drawn without a line to each of them.",
	"network_colors":                "Colours of networks in the map and the IP plan: network name → colour such as #3b82f6.",
	"machines":                      "Machines (hardware or hypervisors) and what runs on them, by their names.",
	"machines.*.site":               "The site where this machine stands.",
	"machines.*.guests":             "Virtual machines and containers on this machine.",
	"guests.name":                   "Name of the guest, as its agent is called.",
	"guests.kind":                   "vm or lxc; empty when not known.",
	"guests.vmid":                   "Number of the guest in the hypervisor, such as 101 in Proxmox.",
	"machine":                       "The machine that this host runs on.",
	"machine.name":                  "Name of the machine, as under machines in the global file.",
	"machine.kind":                  "vm, lxc or bare-metal; empty when not known.",
	"machine.vmid":                  "Number of this host in the hypervisor, such as 101 in Proxmox.",
	"internet":                      "How the hosts are reached from the internet and how they reach it.",
	"internet.inbound":              "public (reachable directly), forwarded (through a forwarded port) or none.",
	"internet.outbound":             "direct, proxy or none.",
	"vpn_cidrs":                     "Address ranges of VPNs such as WireGuard, in CIDR notation.",
	"auth_providers":                "Login services that protect routes, by a name of your own.",
	"auth_providers.*.kind":         "login, basic, ip-allowlist, mtls or custom.",
	"auth_providers.*.match":        "How rosdock recognises a route that this login service protects.",
	"match.traefik_middlewares":     "Names of Traefik middlewares.",
	"match.forward_auth_urls":       "Addresses of forward-auth services.",
	"match.images":                  "Images of the login service.",
	"ignore":                        "Findings that rosdock does not show, with the reason.",
	"ignore.networks":               "Networks by name.",
	"ignore.containers":             "Containers by name.",
	"ignore.volumes":                "Volumes by name.",
	"ignore.files":                  "Files of stacks by path.",
	"codes":                         "The codes of the findings, such as net.default-bridge.",
	"reason":                        "Why: for you and for the audit log.",
	"registries":                    "Registries that rosdock asks for image updates; without the key the default list counts.",
	"updates":                       "The check for image updates.",
	"updates.check_interval_hours":  "Hours between two checks, at least 1; with check_at only 1, 2, 3, 4, 6, 8, 12 or whole days (24, 48, ...), which the server checks.",
	"updates.request_pause_seconds": "Pause between two requests to a registry, in seconds.",
	"updates.stale_after_days":      "After how many days without an update an image counts as old.",
	"updates.platform":              "Platform of the images, such as linux/amd64.",
	"updates.check_at":              "Time of day HH:MM in the time zone of the server at which the checks start, such as 03:00; empty: an interval after the last one.",
	"changelogs":                    "Where the changes of an image are described.",
	"changelogs.image":              "The image, such as ghcr.io/owner/app.",
	"changelogs.url":                "Address of its changelog or release notes.",
	"update_commands":               "Commands of your own to update a stack or container that is not updated with docker compose.",
	"update_commands.host":          "For this host.",
	"update_commands.stack":         "For this stack.",
	"update_commands.container":     "For this container.",
	"update_commands.image":         "For the containers of this image.",
	"update_commands.command":       "The command.",
	"integrations":                  "Integrations with Sablier and dnsweaver, by the labels of your containers.",
	"integrations.sablier":          "false switches Sablier off; without the key it is on, for a host as the global file says.",
	"integrations.dnsweaver":        "false switches dnsweaver off; without the key it is on, for a host as the global file says.",
	"dns_check":                     "Ask DNS whether the names that dnsweaver should make records for exist.",
	"dns_check.enabled":             "true switches the check on; for a host, without the key the global switch counts.",
	"dns_check.interval":            "Time between two checks, from 5m to 24h; 1h by default.",
	"dns_check.servers":             "The DNS servers to ask, at most five.",
	"dns_check.servers.name":        "Name of the DNS server, different for each.",
	"dns_check.servers.address":     "system, an IP address with an optional port, tls://name or address[:port], or https://name[:port]/path.",
	"dns_check.servers.target":      "Where the names should lead at this DNS server, an IP address or a name; before the target of a record.",
	"dns_check.servers.findings":    "false: the answers of this DNS server only show; without the key only the first one makes findings.",
	"dns_check.agents":              "The agents look the names up too, at the DNS server of their own system.",
	"dns_check.agents.enabled":      "true: every agent looks up the names of the hosts of its site; for a host, its key agent comes first.",
	"dns_check.agents.findings":     "true: a name missing or leading elsewhere for an agent makes a finding; without the key its answers only show.",
	"dns_check.also_from":           "Names that the agents of other sites look up too, besides the agents of the site of their host; at most 500.",
	"dns_check.also_from.name":      "A DNS name such as app.example.org, each once.",
	"dns_check.also_from.agents":    "The agents that look the name up too, 1 to 20.",
	"dns_check.agent":               "true or false: the agent of this host looks the names up or not; without the key the global switch counts.",
	"dns_check.skip":                "The names of the DNS servers that this host leaves out.",
	"dns_check.target":              "Where the names of this host lead when a record names no target, an IP address or a name, such as the address of its reverse proxy.",
	"dns_check.names":               "Names to check that no label names, at most 100.",
	"dns_check.names.name":          "A DNS name such as app.example.org, without *.",
	"dns_check.names.target":        "Where the name should lead, an IP address or a name; without it the target of the host, or any answer.",
	"mute":                          "Silence the warnings that this host cannot be reached, until a time.",
	"mute.until":                    "Until when, as a time such as 2027-01-31T18:00:00Z.",
	"mute.reason":                   "Why.",
	"proxies":                       "Reverse proxies on this host, by the name of their container.",
	"proxies.*.kind":                "traefik, caddy, nginx-proxy, swag, cloudflared, npm or none.",
	"proxies.*.entrypoints":         "Entry points of the proxy: name → where it is reached from, internet, lan, vpn or local.",
	"access":                        "How a person reaches this host by hand.",
	"access.ssh":                    "SSH address, such as admin@host.example.org.",
	"access.url":                    "Address of a web page that reaches the host, such as MeshCentral.",
	"access.command":                "A command of your own that reaches the host.",
	"moved_secrets":                 "Written by rosdock: stack/file → the names of the passwords moved from it into the .env of the stack. Never values.",
	"compose_files":                 "The Compose files of this stack in the order of docker compose -f, relative to its folder. Set, only they count; without the key rosdock goes by the labels of the containers, COMPOSE_FILE in the .env and the names Compose looks for itself.",

	// The thresholds of the metrics (D-174, step 6a).
	"metrics":                           "Thresholds of the metrics: a value that stays above one makes a finding. Each threshold and threshold_minutes come from the most specific level that writes them.",
	"metrics.threshold_minutes":         "How many minutes a value must stay above a threshold before a finding comes; 5 without it.",
	"metrics.thresholds":                "The thresholds; without an entry there is none. An entry without warning and error turns the one of the levels above off.",
	"container_memory_percent_of_limit": "Memory of a container as a share of its own memory limit, in percent; containers without a limit are not checked.",
	"containers_memory_percent_of_host": "Memory that the containers of a host use together, as a share of the memory of the host, in percent.",
	"host_cpu_percent":                  "CPU that the containers of a host use together, as a share of all its CPUs, in percent (Docker does not tell the CPU of the whole host).",
	"docker_disk_bytes":                 "Space that Docker takes on the host: images, containers, volumes and build cache, such as 200GB.",
	"docker_disk_growth_per_day_bytes":  "How much the space that Docker takes grew within 24 hours, such as 20GB. Docker does not tell the free space of the disk; this is the warning closest to it.",

	"queue":              "The queue of deploys.",
	"queue.max_parallel": "How many deploys run at once, on all hosts together; 4 without it.",
	"watch":              "Watching the services after a deploy: restarts, exit codes, healthchecks and lines of their logs that look like a warning or an error. The deploy stays succeeded; watching only reports.",
	"watch.seconds":      "How many seconds the host watches after docker compose up; 120 without it, 0 turns watching off.",
	"watch.warn":         "Patterns of your own (RE2, such as \"(?i)disk almost full\") for log lines that are a warning, besides the usual ones.",
	"watch.error":        "Patterns of your own (RE2) for log lines that are an error, besides the usual ones such as ERROR, FATAL or panic:.",
	"files":              "Mode and owner that every deploy gives files of this stack, by their path in its folder; only for files that the repository holds. Without it a new file gets the owner of the Compose file, an existing one keeps its own.",
	"files.*.mode":       "Octal mode from 0400 to 0777, as a text such as \"0640\".",
	"files.*.owner":      "Owner as numbers uid:gid, such as \"1000:1000\".",
}

// schemaRules are more rules of a key in the schemas, named like in schemaText; "path[]"
// are the rules of each item of the list at path.
var schemaRules = map[string]map[string]any{
	"internet.inbound":              {"enum": []string{InboundPublic, InboundForwarded, InboundNone}},
	"internet.outbound":             {"enum": []string{OutboundDirect, OutboundProxy, OutboundNone}},
	"proxies.*.kind":                {"enum": ProxyKinds},
	"auth_providers.*.kind":         {"enum": AuthKinds},
	"proxies.*.entrypoints.*":       {"enum": []string{ExposureInternet, ExposureLAN, ExposureVPN, ExposureLocal}},
	"guests.kind":                   {"enum": []string{"", KindVM, KindLXC}},
	"machine.kind":                  {"enum": []string{"", KindVM, KindLXC, KindBareMetal}},
	"updates.check_at":              {"pattern": `^(|([01][0-9]|2[0-3]):[0-5][0-9])$`},
	"updates.check_interval_hours":  {"minimum": 1},
	"updates.request_pause_seconds": {"minimum": 0},
	"updates.stale_after_days":      {"minimum": 1},
	"dns_check.servers":             {"maxItems": MaxDNSServers},
	"dns_check.skip":                {"maxItems": MaxDNSServers, "uniqueItems": true},
	"dns_check.skip[]":              {"minLength": 1, "maxLength": maxDNSNameRune},
	"dns_check.names":               {"maxItems": MaxDNSNames},
	"dns_check.also_from":           {"maxItems": MaxDNSAlsoFrom},
	"dns_check.also_from[]":         {"required": []string{"name", "agents"}},
	"dns_check.also_from.name":      {"minLength": 3, "maxLength": 254, "pattern": `^[A-Za-z0-9_]([A-Za-z0-9_-]*[A-Za-z0-9_])?(\.[A-Za-z0-9_]([A-Za-z0-9_-]*[A-Za-z0-9_])?)+\.?$`},
	"dns_check.also_from.agents":    {"minItems": 1, "maxItems": MaxDNSAlsoAgents, "uniqueItems": true},
	"dns_check.target":              {"maxLength": 253},
	"dns_check.names.name":          {"minLength": 3, "maxLength": 254, "pattern": `^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)+\.?$`},
	"dns_check.names.target":        {"maxLength": 253},
	"codes":                         {"minItems": 1, "maxItems": MaxIgnoreCodes},
	"compose_files":                 {"minItems": 1, "maxItems": MaxComposeFiles, "uniqueItems": true},
	"compose_files[]":               {"minLength": 1, "maxLength": protocol.MaxStackPath, "pattern": `^[^/$\\][^$\\]*\.[yY][aA]?[mM][lL]$`},
	"files":                         {"maxProperties": MaxFileSettings, "minProperties": 1},
	"ignore.files":                  {}, // not the files of a stack above
	"queue.max_parallel":            {"minimum": 1, "maximum": MaxMaxParallel},
	"watch.seconds":                 {"minimum": 0, "maximum": protocol.MaxWatchSeconds},
	"watch.warn":                    {"maxItems": protocol.MaxWatchPatterns},
	"watch.warn[]":                  {"minLength": 1, "maxLength": protocol.MaxWatchPattern},
	"watch.error":                   {"maxItems": protocol.MaxWatchPatterns},
	"watch.error[]":                 {"minLength": 1, "maxLength": protocol.MaxWatchPattern},

	"metrics.threshold_minutes": {"minimum": 1, "maximum": MaxThresholdMinutes},

	"files.*.mode":  {"pattern": `^0?[4-7][0-7]{2}$`},
	"files.*.owner": {"pattern": `^[0-9]{1,10}:[0-9]{1,10}$`},
}

// schemaDrop are keys that a kind of file does not allow although its type has them.
var schemaDrop = map[string][]string{
	SchemaGlobal: {"ignore.containers", "ignore.volumes"},
}

// The levels of each threshold, a share in percent or a size, with their texts and rules.
func init() {
	for _, n := range []string{ThresholdContainerMemory, ThresholdHostMemory, ThresholdHostCPU} {
		schemaText[n+".warning"] = "From this share on a warning, in percent: above 0 and below 100."
		schemaText[n+".error"] = "From this share on an error, in percent: above the warning and below 100."
		schemaRules[n+".warning"] = map[string]any{"exclusiveMinimum": 0, "exclusiveMaximum": 100}
		schemaRules[n+".error"] = map[string]any{"exclusiveMinimum": 0, "exclusiveMaximum": 100}
	}
	for _, n := range []string{ThresholdDockerDisk, ThresholdDockerGrowth} {
		schemaText[n+".warning"] = "From this size on a warning, with its unit, such as 200GB (GB = 1000³ bytes, GiB = 1024³)."
		schemaText[n+".error"] = "From this size on an error, with its unit, such as 250GB; above the warning."
		schemaRules[n+".warning"] = map[string]any{"pattern": BytesPattern}
		schemaRules[n+".error"] = map[string]any{"pattern": BytesPattern}
	}
}

// byPath returns what m holds for path: the entry with the longest name that path ends with.
func byPath[V any](m map[string]V, path string) (V, bool) {
	var best string
	var out V
	found := false
	for k, v := range m {
		if (path == k || strings.HasSuffix(path, "."+k)) && len(k) > len(best) {
			best, out, found = k, v, true
		}
	}
	return out, found
}
