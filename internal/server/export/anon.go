package export

import (
	"cmp"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/imageupd"
	"github.com/rosdock/rosdock/internal/server/netview"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Options say how an export is made.
type Options struct {
	Anonymize bool
	// StackNames keeps the real names of the stacks in an anonymised export (D-140).
	StackNames bool
}

// Make returns the data set, anonymised if o says so. rnd draws the numbers of the
// pseudonyms and the networks of the addresses; outside the tests it is Random, so that two
// exports cannot be foretold or joined (D-140).
func Make(in Input, o Options, rnd Rand) *Export {
	e := anonymize(in, o, rnd)
	if o.Anonymize {
		// The order of the real names would tell something about them.
		sortExport(e)
	}
	return e
}

// anonymize returns the data set in the order of the real names, which lets the tests compare
// it with the real one item by item.
func anonymize(in Input, o Options, rnd Rand) *Export {
	e := Build(in)
	if !o.Anonymize {
		return e
	}
	a := &anon{rnd: rnd, stacks: o.StackNames, ip: newIPMap(rnd), seen: map[string][]string{}, names: map[string]map[string]string{},
		collect: true}
	// The first pass only sees the values, the second replaces them: so the numbers can be
	// given out in random order.
	a.export(Build(in))
	a.assign()
	a.collect = false
	a.export(e)
	return e
}

// anon replaces the values of an export (6.17). It works by allow-list: what it does not know
// to be harmless (a fixed word, a number, a state) is replaced or left out.
type anon struct {
	rnd     Rand
	stacks  bool
	ip      *ipMap
	collect bool
	seen    map[string][]string          // kind → values in the order first seen
	names   map[string]map[string]string // kind → real → pseudonym
	// purposeLabels map the labels of the purposes, which findings name, to their names.
	purposeLabels map[string]string
}

var zeroTime time.Time

// Pseudonym forms by kind.
var forms = map[string]string{
	kHost:      "host-%d",
	kSite:      "site-%d",
	kStack:     "stack-%d",
	kService:   "service-%d",
	kContainer: "container-%d",
	kNetwork:   "network-%d",
	kVolume:    "volume-%d",
	kZone:      "zone-%d.example",
	kSub:       "svc-%d",
	kName:      "name-%d",
	kPath:      "/path-%d",
	kRegistry:  "registry-%d.example",
	kRepo:      "image-%d",
	kTag:       "tag-%d",
	kImageID:   "image-id-%d",
	kValue:     "value-%d",
	kDriver:    "driver-%d",
	kMachine:   "machine-%d",
	kDNSServer: "dns-server-%d",
}

const (
	kHost      = "host"
	kSite      = "site"
	kStack     = "stack"
	kService   = "service"
	kContainer = "container"
	kNetwork   = "network"
	kVolume    = "volume"
	kZone      = "zone"
	kSub       = "sub"
	kName      = "name" // aliases, routers, middlewares, entry points, parts of label names
	kPath      = "path"
	kRegistry  = "registry"
	kRepo      = "repo"
	kTag       = "tag"
	kImageID   = "image-id"
	kValue     = "value" // free values of labels
	kDriver    = "driver"
	kMachine   = "machine"
	kDNSServer = "dns-server" // the names of the DNS servers in the settings of the DNS check
)

// name returns the pseudonym of s.
func (a *anon) name(kind, s string) string {
	if s == "" {
		return ""
	}
	t := a.names[kind]
	if t == nil {
		t = map[string]string{}
		a.names[kind] = t
	}
	if a.collect {
		if _, ok := t[s]; !ok {
			t[s] = ""
			a.seen[kind] = append(a.seen[kind], s)
		}
		return s
	}
	if p := t[s]; p != "" {
		return p
	}
	// Not seen in the first pass (it cannot happen, the passes see the same data): after the
	// others.
	p := fmt.Sprintf(forms[kind], len(t)+1)
	t[s] = p
	return p
}

// assign numbers the values of each kind in random order.
func (a *anon) assign() {
	for kind, vals := range a.seen {
		perm := perm(a.rnd, len(vals))
		for i, v := range vals {
			a.names[kind][v] = fmt.Sprintf(forms[kind], perm[i]+1)
		}
	}
	a.ip.build()
}

func (a *anon) list(s []string, fn func(string) string) []string {
	out := make([]string, len(s))
	for i, v := range s {
		out[i] = fn(v)
	}
	return out
}

// --- addresses --------------------------------------------------------------------------

// text maps the addresses and ranges in s.
func (a *anon) text(s string) string {
	if a.collect {
		a.ip.note(s)
		return s
	}
	return a.ip.Text(s)
}

// ranges maps a list of ranges as a proxy has them written; what is not a range is replaced.
func (a *anon) ranges(s string) string {
	return rangeSep.ReplaceAllStringFunc(s, func(tok string) string {
		if isIP(tok) {
			return a.text(tok)
		}
		return a.name(kValue, tok)
	})
}

var rangeSep = regexp.MustCompile(`[^\s,;]+`)

// --- names ------------------------------------------------------------------------------

func (a *anon) host(s string) string      { return a.name(kHost, s) }
func (a *anon) container(s string) string { return a.name(kContainer, s) }
func (a *anon) service(s string) string   { return a.name(kService, s) }
func (a *anon) volume(s string) string    { return a.name(kVolume, s) }

func (a *anon) stack(s string) string {
	if a.stacks {
		return s
	}
	return a.name(kStack, s)
}

// systemNetworks are Docker's own networks.
var systemNetworks = []string{"bridge", "host", "none", "default"}

func (a *anon) network(s string) string {
	if slices.Contains(systemNetworks, s) {
		return s
	}
	return a.name(kNetwork, s)
}

// networkMode maps network_mode: a mode, container:<name> or the name of a network.
func (a *anon) networkMode(s string) string {
	if c, ok := strings.CutPrefix(s, "container:"); ok {
		return "container:" + a.container(c)
	}
	return a.network(s)
}

var drivers = []string{"", "local", "bridge", "host", "overlay", "macvlan", "ipvlan", "null", "none"}

func (a *anon) driver(s string) string {
	if slices.Contains(drivers, s) {
		return s
	}
	return a.name(kDriver, s)
}

// entryPoints are names of Traefik's entry points that say nothing about anyone.
var entryPoints = []string{"web", "websecure", "http", "https", "traefik", "metrics", "ping", "dashboard", "api", "tunnel"}

var portName = regexp.MustCompile(`^:?\d{1,5}$`)

func (a *anon) entryPoint(s string) string {
	if slices.Contains(entryPoints, strings.ToLower(s)) || portName.MatchString(s) {
		return s
	}
	return a.name(kName, s)
}

// providers are the login services and checks rosdock names itself (6.15).
var providers = []string{"authentik", "authelia", "oauth2-proxy", "tinyauth", "traefik-forward-auth", "vouch", "cloudflare-access",
	"ldap", "NETWORK_ACCESS", "swag_auth", "basicauth", "digestauth", "forwardauth", "ipallowlist", "ipwhitelist"}

func (a *anon) provider(s string) string {
	if s == "" || slices.Contains(providers, s) || numericPart.MatchString(s) {
		return s
	}
	// A middleware with its provider, as Traefik writes it: name@docker.
	if n, p, ok := strings.Cut(s, "@"); ok && slices.Contains(traefikProviders, p) {
		return a.name(kName, n) + "@" + p
	}
	return a.name(kName, s)
}

var traefikProviders = []string{"docker", "file", "internal", "swarm", "kubernetescrd", "kubernetes", "consulcatalog", "nomad", "ecs", "http", "redis", "etcd", "consul", "zookeeper"}

// domain maps a host name: the last two labels become a zone, the rest a name in it, so that
// names of one domain stay in one zone. Addresses keep their kind.
func (a *anon) domain(s string) string {
	if s == "" || s == "*" {
		return s
	}
	if isIP(s) {
		return a.text(s)
	}
	low := strings.ToLower(strings.TrimSuffix(s, "."))
	if low == "localhost" {
		return low
	}
	prefix := ""
	if rest, ok := strings.CutPrefix(low, "*."); ok {
		prefix, low = "*.", rest
	}
	labels := strings.Split(low, ".")
	if len(labels) == 1 {
		return prefix + a.name(kName, low)
	}
	zone := a.name(kZone, strings.Join(labels[len(labels)-2:], "."))
	if len(labels) == 2 {
		return prefix + zone
	}
	return prefix + a.name(kSub, low) + "." + zone
}

// alias maps a name in a network: a host name or a single name.
func (a *anon) alias(s string) string {
	if strings.Contains(s, ".") || isIP(s) {
		return a.domain(s)
	}
	return a.name(kName, s)
}

// socketPaths stay: findings name them (socket.mounted) and they name nobody.
var socketPaths = []string{"/var/run/docker.sock", "/run/docker.sock", "/var/run/podman/podman.sock", "/run/podman/podman.sock"}

func (a *anon) path(s string) string {
	if s == "" || s == "/" || slices.Contains(socketPaths, s) {
		return s
	}
	return a.name(kPath, s)
}

// target maps where a route leads when it is no container of the host: an address, a host
// name, with scheme and port, as written.
func (a *anon) target(s string) string {
	if s == "" {
		return s
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return a.name(kValue, s)
		}
		out := url.URL{Scheme: u.Scheme, Host: a.hostPort(u.Host)}
		if u.Path != "" && u.Path != "/" {
			out.Path = a.path(u.Path)
		}
		return strings.Replace(out.String(), "%2F", "/", 1)
	}
	return a.hostPort(s)
}

func (a *anon) hostPort(s string) string {
	if h, p, err := net.SplitHostPort(s); err == nil {
		if _, err := strconv.Atoi(p); err == nil {
			return net.JoinHostPort(a.alias(h), p)
		}
	}
	return a.alias(strings.Trim(s, "[]"))
}

// image keeps references to public registries (6.17: public images stay, with their tag);
// one to any other registry becomes registry-N.example/image-M:tag, the tag kept if it is a
// version (knownTag).
func (a *anon) image(s string) string {
	r, ok := imageupd.ParseRef(s)
	if !ok {
		return a.name(kImageID, s)
	}
	if slices.Contains(imageupd.DefaultRegistries(), r.Registry) {
		return s
	}
	out := a.name(kRegistry, r.Registry) + "/" + a.name(kRepo, r.Registry+"/"+r.Repo)
	if r.Tag != "" {
		out += ":" + a.tag(r.Tag)
	}
	return out
}

// A tag stays when it is a version or a channel, perhaps with known words after it
// (1.27-alpine, 2025.12.0-rc1, 3.13-slim-bookworm). Any other word after a version could be a
// name (1.4-customer), so the tag is replaced.
var (
	versionTag = regexp.MustCompile(`(?i)^v?\d+(\.\d+)*$`)
	tagSep     = regexp.MustCompile(`[-+_]`)
	tagWord    = regexp.MustCompile(`(?i)^(\d+|(rc|beta|alpha|pre|ls|r|p|b)\.?\d*)$`)
	tagWords   = map[string]bool{}
)

func init() {
	for _, w := range strings.Fields(`latest stable edge main master nightly dev develop next lts current mainline
		alpine slim debian ubuntu bookworm bullseye buster trixie jammy noble focal bionic ubi
		distroless scratch busybox musl glibc amd64 arm64 armv7 armhf arm i386 x86_64 aarch64 linux
		windows fpm apache cli nginx full lite minimal light rootless root nonroot static debug
		perl python node java jdk jre openjdk temurin go golang rust php ruby
		management cuda gpu cpu rocm`) {
		tagWords[w] = true
	}
}

func (a *anon) tag(s string) string {
	if len(s) <= 40 && knownTag(s) {
		return s
	}
	return a.name(kTag, s)
}

func knownTag(s string) bool {
	parts := tagSep.Split(s, -1)
	for i, p := range parts {
		low := strings.ToLower(p)
		switch {
		case tagWords[low], tagWord.MatchString(p):
		case versionTag.MatchString(p) && (i == 0 || p[0] >= '0' && p[0] <= '9'):
		default:
			return false
		}
	}
	return true
}

// --- labels -----------------------------------------------------------------------------

// labelWords are parts of label names that are words of Docker, Compose, the OCI image spec,
// Traefik, Caddy, Sablier, Watchtower or rosdock, not names someone chose.
var labelWords = map[string]bool{}

func init() {
	for w := range strings.FieldsSeq(`com docker compose project service working_dir config_files container-number oneoff version
		depends_on image network volume replace environment_file org opencontainers title description source url revision created
		licenses vendor authors documentation ref name base digest maintainer traefik enable http https tcp udp routers services
		middlewares rule entrypoints tls certresolver domains main sans options loadbalancer server port scheme passhostheader
		priority basicauth digestauth users usersfile realm removeheader forwardauth address trustforwardheader authresponseheaders
		authrequestheaders headers customrequestheaders customresponseheaders redirectscheme redirectregex regex replacement
		permanent stripprefix stripprefixregex prefixes addprefix prefix ipallowlist ipwhitelist sourcerange ipstrategy depth
		excludedips ratelimit average burst period chain compress retry attempts buffering errors status query circuitbreaker
		expression inflightreq amount passtlsclientcert healthcheck path interval timeout hostname sticky cookie secure httponly
		samesite weighted mirroring servers serverstransport insecureskipverify passthrough provider rosdock role hub color auth
		reason ignore update auto ports protection sablier group sessionduration strategy plugin sablierurl dynamic blocking
		displayname theme refreshfrequency showdetails names allownonrunning running-hours running-days
		dnsweaver hostnames records type target caddy reverse_proxy reverse_proxy_0
		handle handle_path import encode tls_internal com.centurylinklabs watchtower centurylinklabs diun watch_repo include_tags
		exclude_tags notify_on homepage autoheal monitor-only stop-signal no-pull lifecycle pre-update post-update schedule`) {
		labelWords[w] = true
	}
}

var (
	// plainValue: a switch, a number, a colour or a duration (30m, 1h30m, 500ms). A version
	// with words after it stays only if they are known (knownTag), as for tags.
	plainValue  = regexp.MustCompile(`(?i)^(true|false|yes|no|on|off|\*\*\*|-?\d+(\.\d+)?|#[0-9a-f]{3,8}|(\d+(\.\d+)?(ns|us|µs|ms|s|m|h|d))+)$`)
	versionLike = regexp.MustCompile(`(?i)^v?\d+(\.\d+)+([-+_]|$)`)
	// resolverWords are usual names of certificate resolvers of Traefik.
	resolverWords = map[string]bool{"letsencrypt": true, "le": true, "acme": true, "default": true, "staging": true,
		"production": true, "prod": true, "http": true, "dns": true, "tls": true, "httpchallenge": true, "dnschallenge": true,
		"tlschallenge": true, "cloudflare": true}
	numericPart = regexp.MustCompile(`^\d+$`)
	// indexed is a part with a list index, as domains[0] in Traefik's tls.domains[0].main.
	indexed   = regexp.MustCompile(`^([a-z_-]+)\[\d+\]$`)
	caddyWord = regexp.MustCompile(`^(caddy|reverse_proxy|handle|handle_path|tls|import|encode)(_\d+)*$`)
	// ruleArg finds the arguments of matchers in a Traefik rule.
	ruleArg = regexp.MustCompile(`(?i)(\w+)\(([^)]*)\)`)
	quoted  = regexp.MustCompile("`[^`]*`|\"[^\"]*\"")
)

func (a *anon) labels(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[a.labelName(k)] = a.labelValue(k, v)
	}
	return out
}

// indexedWord reports whether p is a word of labelWords with a list index, as domains[0].
func indexedWord(p string) bool {
	m := indexed.FindStringSubmatch(p)
	return m != nil && labelWords[m[1]]
}

// labelName keeps the words of a label name and replaces every other part.
func (a *anon) labelName(k string) string {
	parts := strings.Split(k, ".")
	for i, p := range parts {
		low := strings.ToLower(p)
		if !labelWords[low] && !numericPart.MatchString(p) && !caddyWord.MatchString(low) && !indexedWord(low) {
			parts[i] = a.name(kName, p)
		}
	}
	return strings.Join(parts, ".")
}

// labelValue maps a value by what the name of its label says it is; a free value is replaced.
func (a *anon) labelValue(k, v string) string {
	low := strings.ToLower(k)
	last := low[strings.LastIndex(low, ".")+1:]
	switch {
	case last == "certresolver" && resolverWords[strings.ToLower(v)]:
		return v
	case low == netview.LabelProject:
		return a.stack(v)
	case low == netview.LabelService:
		return a.service(v)
	case low == "com.docker.compose.project.working_dir" || low == "com.docker.compose.project.config_files" ||
		low == "com.docker.compose.project.environment_file":
		return a.each(v, ",", a.path)
	case low == "com.docker.compose.network" || low == "traefik.docker.network":
		return a.network(v)
	case low == "com.docker.compose.volume":
		return a.volume(v)
	case low == "com.docker.compose.depends_on":
		return a.each(v, ",", func(d string) string {
			s, rest, _ := strings.Cut(d, ":")
			if rest != "" {
				return a.service(s) + ":" + rest
			}
			return a.service(s)
		})
	// After the names above: a project or a service called "off" or "2025" is still a name.
	case isIP(v):
		// Before the versions: 192.168.1.1 would pass as one.
		return a.text(v)
	case v == "" || plainValue.MatchString(v) || versionLike.MatchString(v) && knownTag(v):
		return v
	case rosdockWords[low] != nil:
		return a.word(v, rosdockWords[low])
	case strings.HasPrefix(low, "rosdock.auth.") && low != "rosdock.auth.reason":
		return a.word(v, rosdockWords["rosdock.auth"])
	case low == findings.LabelIgnore:
		return a.word(v, findingCodes)
	case strings.HasPrefix(low, "traefik.") && last == "rule":
		return a.rule(v)
	case strings.HasPrefix(low, "traefik.") && (last == "entrypoints"):
		return a.each(v, ",", a.entryPoint)
	case strings.HasPrefix(low, "traefik.") && (last == "middlewares" || last == "chain"):
		return a.each(v, ",", a.provider)
	case strings.HasPrefix(low, "traefik.") && last == "service":
		return a.provider(v)
	case strings.HasPrefix(low, "traefik.") && (last == "sourcerange" || last == "excludedips"):
		return a.ranges(v)
	case strings.HasPrefix(low, "traefik.") && (last == "url" || last == "address" || last == "sablierurl"):
		return a.target(v)
	case low == "sablier.group" || strings.HasSuffix(low, ".plugin.sablier.group"):
		return a.each(v, ",", a.sablierGroup)
	case last == "main" || last == "sans" || last == "virtual_host" || last == "letsencrypt_host":
		return a.each(v, ",", a.domain)
	}
	return a.name(kValue, v)
}

// sablierGroup replaces a group, with the same pseudonym in labels and findings.
func (a *anon) sablierGroup(s string) string { return a.name(kValue, s) }

// rosdockWords are the values the labels of rosdock know; anything else in them is free.
var rosdockWords = map[string]map[string]bool{
	netview.LabelRole:     {netview.RoleEntry: true, netview.RoleHub: true, netview.RoleEgress: true},
	"rosdock.auth":        {"app": true, "public": true},
	"rosdock.update":      {"off": true, "digest": true},
	"rosdock.update.auto": {"on": true, "off": true, "true": true, "false": true},
}

// findingCodes are the codes rosdock.ignore may name.
var findingCodes = func() map[string]bool {
	m := map[string]bool{}
	for c := range findings.Codes {
		m[c] = true
	}
	return m
}()

// word keeps each item of a comma list that is one of the known words (case and spaces
// ignored); every other item is replaced.
func (a *anon) word(v string, known map[string]bool) string {
	return a.each(v, ",", func(w string) string {
		if known[strings.ToLower(w)] {
			return w
		}
		return a.name(kValue, w)
	})
}

func (a *anon) each(v, sep string, fn func(string) string) string {
	parts := strings.Split(v, sep)
	for i, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			parts[i] = strings.Replace(p, t, fn(t), 1)
		}
	}
	return strings.Join(parts, sep)
}

// rule maps the arguments of a Traefik rule by their matcher: host names, paths, ranges.
func (a *anon) rule(v string) string {
	return ruleArg.ReplaceAllStringFunc(v, func(m string) string {
		sub := ruleArg.FindStringSubmatch(m)
		fn := strings.ToLower(sub[1])
		args := quoted.ReplaceAllStringFunc(sub[2], func(q string) string {
			inner := q[1 : len(q)-1]
			var out string
			switch {
			case strings.HasPrefix(fn, "host"):
				out = a.domain(inner)
			case strings.HasPrefix(fn, "path"):
				out = a.path(inner)
			case fn == "clientip":
				out = a.ranges(inner)
			case fn == "method":
				out = inner
			default:
				out = a.name(kValue, inner)
			}
			return q[:1] + out + q[len(q)-1:]
		})
		return sub[1] + "(" + args + ")"
	})
}

// --- the export -------------------------------------------------------------------------

// natural orders pseudonyms by their number: container-2 before container-10.
func natural(a, b string) int {
	ia, ib := strings.LastIndexByte(a, '-'), strings.LastIndexByte(b, '-')
	if ia >= 0 && ib >= 0 && a[:ia] == b[:ib] {
		na, ea := strconv.Atoi(strings.TrimSuffix(a[ia+1:], ".example"))
		nb, eb := strconv.Atoi(strings.TrimSuffix(b[ib+1:], ".example"))
		if ea == nil && eb == nil && na != nb {
			return na - nb
		}
	}
	return strings.Compare(a, b)
}

func sortNames(s []string) { slices.SortFunc(s, natural) }

// sortExport orders an anonymised export by the pseudonyms.
func sortExport(e *Export) {
	slices.SortFunc(e.Hosts, func(a, b Host) int { return natural(a.Name, b.Name) })
	for i := range e.Hosts {
		h := &e.Hosts[i]
		slices.SortFunc(h.Networks, func(a, b Network) int { return natural(a.Name, b.Name) })
		for j := range h.Networks {
			sortNames(h.Networks[j].Members)
			slices.SortFunc(h.Networks[j].Names, func(a, b NetName) int { return natural(a.Name, b.Name) })
		}
		slices.SortFunc(h.Containers, func(a, b Container) int { return natural(a.Name, b.Name) })
		for j := range h.Containers {
			c := &h.Containers[j]
			slices.SortFunc(c.Networks, func(a, b Endpoint) int { return natural(a.Network, b.Network) })
			slices.SortFunc(c.Outbound.Via, func(a, b EgressVia) int { return natural(a.Proxy+" "+a.Network, b.Proxy+" "+b.Network) })
		}
		slices.SortFunc(h.Volumes, func(a, b Volume) int { return natural(a.Name, b.Name) })
		for j := range h.Volumes {
			sortNames(h.Volumes[j].Containers)
		}
		for j := range h.Images {
			sortNames(h.Images[j].Containers)
		}
		slices.SortFunc(h.Images, func(a, b Image) int { return strings.Compare(strings.Join(a.Tags, ","), strings.Join(b.Tags, ",")) })
		slices.SortFunc(h.Proxies, func(a, b Proxy) int { return natural(a.Container, b.Container) })
		slices.SortStableFunc(h.Routes, func(a, b Route) int {
			return natural(a.Proxy+" "+strings.Join(a.Hosts, ",")+" "+a.Name, b.Proxy+" "+strings.Join(b.Hosts, ",")+" "+b.Name)
		})
		sortFindings(h.Findings)
	}
	sortFindings(e.Findings)
}

func sortFindings(list []Finding) {
	slices.SortStableFunc(list, func(a, b Finding) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), natural(a.Object, b.Object), strings.Compare(a.Code, b.Code))
	})
}

func (a *anon) export(e *Export) {
	e.Anonymized, e.StackNames, e.Instance = true, a.stacks, AnonInstance
	e.Tasks = nil // written freely: no rule could tell what is safe in them (6.26)
	a.purposeLabels = map[string]string{}
	for i := range e.Purposes {
		p := &e.Purposes[i]
		a.purposeLabels[p.Label] = p.Name
		p.Label, p.Pattern, p.CIDR = p.Name, "", a.text(p.CIDR)
		if strings.Contains(p.Hub, "{service}") {
			p.Hub = ""
		} else {
			p.Hub = a.container(p.Hub)
		}
	}
	for i := range e.Hosts {
		a.hostData(&e.Hosts[i])
	}
	for i := range e.Findings {
		a.finding(&e.Findings[i])
	}
}

func (a *anon) hostData(h *Host) {
	h.Name, h.Site = a.host(h.Name), a.name(kSite, h.Site)
	if h.Machine != nil {
		// A copy: the input is shared with the plain export.
		h.Machine = &Machine{Name: a.name(kMachine, h.Machine.Name), Kind: h.Machine.Kind}
	}
	for i := range h.Networks {
		n := &h.Networks[i]
		n.ID, n.Name, n.Project, n.Driver = "", a.network(n.Name), a.stack(n.Project), a.driver(n.Driver)
		if n.ColorSource == netview.ColorFromAuto && !a.collect {
			// The palette colour comes from the names: the real one would be the same in every
			// export and could join them. A colour someone chose stays.
			n.Color = netview.AutoColor(n.Project, n.Name)
			n.TextColor = netview.TextOn(n.Color)
		}
		n.Subnets = a.list(n.Subnets, a.text)
		n.Service, n.Hub, n.Members = a.service(n.Service), a.container(n.Hub), a.list(n.Members, a.container)
		for j := range n.Names {
			x := &n.Names[j]
			x.Name, x.Container, x.From = a.alias(x.Name), a.container(x.Container), a.container(x.From)
			if x.Address != netview.HostGateway {
				x.Address = a.text(x.Address)
			}
		}
	}
	for i := range h.Containers {
		a.containerData(&h.Containers[i])
	}
	for i := range h.Volumes {
		v := &h.Volumes[i]
		v.Name, v.Driver, v.Containers = a.volume(v.Name), a.driver(v.Driver), a.list(v.Containers, a.container)
	}
	for i := range h.Images {
		im := &h.Images[i]
		im.ID, im.Created = "", zeroTime
		im.Tags, im.Containers = a.list(im.Tags, a.image), a.list(im.Containers, a.container)
	}
	for i := range h.Proxies {
		p := &h.Proxies[i]
		p.Container = a.container(p.Container)
		for j := range p.Listeners {
			p.Listeners[j].Name = a.entryPoint(p.Listeners[j].Name)
		}
	}
	for i := range h.Routes {
		a.route(&h.Routes[i])
	}
	for i := range h.Findings {
		a.finding(&h.Findings[i])
	}
}

func (a *anon) containerData(c *Container) {
	c.ID, c.Name, c.Project, c.Service = "", a.container(c.Name), a.stack(c.Project), a.service(c.Service)
	c.Image, c.Shares = a.image(c.Image), a.container(c.Shares)
	if c.NetworkMode != "" {
		c.NetworkMode = a.networkMode(c.NetworkMode)
	}
	for j := range c.Networks {
		e := &c.Networks[j]
		e.Network, e.IPv4, e.IPv6 = a.network(e.Network), a.text(e.IPv4), a.text(e.IPv6)
	}
	for j := range c.Ports {
		c.Ports[j].HostIP = a.text(c.Ports[j].HostIP)
	}
	for j := range c.Outbound.Via {
		v := &c.Outbound.Via[j]
		v.Proxy, v.Network = a.container(v.Proxy), a.network(v.Network)
	}
	c.Labels = a.labels(c.Labels)
	for j := range c.Mounts {
		m := &c.Mounts[j]
		m.Source, m.Destination = a.path(m.Source), a.path(m.Destination)
		if m.Type == "volume" {
			m.Name = a.volume(m.Name)
		} else {
			m.Name = a.name(kValue, m.Name)
		}
	}
}

func (a *anon) route(r *Route) {
	r.Proxy, r.Name, r.Rule = a.container(r.Proxy), a.provider(r.Name), ""
	r.Hosts, r.Paths, r.Listeners = a.list(r.Hosts, a.domain), a.list(r.Paths, a.path), a.list(r.Listeners, a.entryPoint)
	r.Target.Container, r.Target.Address = a.container(r.Target.Container), a.target(r.Target.Address)
	for j := range r.Protection {
		p := &r.Protection[j]
		p.Provider, p.Reason, p.Ranges = a.provider(p.Provider), "", a.ranges(p.Ranges)
	}
}

// listed matches the end that joinMax of the findings puts on a cut list: " (+3)".
var listed = regexp.MustCompile(`\s\(\+\d+\)$`)

// items maps a list as the findings write it, "a, b, c (+3)".
func (a *anon) items(v string, fn func(string) string) string {
	more := listed.FindString(v)
	v = strings.TrimSuffix(v, more)
	if v == "" {
		return more
	}
	return a.each(v, ",", fn) + more
}

// routeAddress maps how a finding names a route: a host name, perhaps with a path.
func (a *anon) routeAddress(s string) string {
	host, path, _ := strings.Cut(s, "/")
	if path == "" {
		return a.domain(host)
	}
	return a.domain(host) + a.path("/"+path)
}

// finding maps a finding: its object by its kind, its parameters by their name (the names of
// findings.Codes); a parameter this does not know is left out.
func (a *anon) finding(f *Finding) {
	switch f.Kind {
	case "container":
		f.Object = a.container(f.Object)
	case "network":
		f.Object = a.network(f.Object)
	case "volume":
		f.Object = a.volume(f.Object)
	case "host":
		f.Object = a.host(f.Object)
	case "machine":
		f.Object = a.name(kMachine, f.Object)
	case "route":
		f.Object = a.routeAddress(f.Object)
	case "file":
		f.Object = a.path(f.Object)
	default:
		f.Object = a.name(kValue, f.Object)
	}
	f.FirstSeen, f.LastSeen = zeroTime, zeroTime
	if f.Hidden != nil {
		f.Hidden.Reason = ""
	}
	out := map[string]string{}
	for k, v := range f.Params {
		if fn := findingParams[k]; fn != nil {
			out[k] = fn(a, f, v)
		}
	}
	f.Params = out
}

// findingParams map the parameters of the findings (findings.Codes) by their name. The
// parameters in dropParams are free texts and left out; a test checks that every parameter of
// findings.Codes is in one of the two.
var findingParams = map[string]func(a *anon, f *Finding, v string) string{
	"routed": keep, "state": keep, "restart": keep, "exit_code": keep, "seconds": keep, "capability": keep, "number": keep,
	"numbers": keep, "app_login": keep, "port": keep, "count": keep, "labels": keep, "line": keep, "rule": keep, "more": keep,
	// A threshold: a number or a size that the settings checked (D-174), never a name.
	"limit": keep, "minutes": keep,
	// Whether a router is off and whether a name is spelled like one of the proxy (D-190).
	"off": keep, "spelling": keep,
	"ports": addrs, "expected": addrs, "subnet": addrs, "forbidden": addrs, "suggest": addrs, "stack_cidr": addrs,
	"proxy":     func(a *anon, _ *Finding, v string) string { return a.container(v) },
	"container": func(a *anon, _ *Finding, v string) string { return a.container(v) },
	"hub":       func(a *anon, _ *Finding, v string) string { return a.container(v) },
	"proxies":   func(a *anon, _ *Finding, v string) string { return a.items(v, a.container) },
	"targets":   func(a *anon, _ *Finding, v string) string { return a.items(v, a.container) },
	"target": func(a *anon, f *Finding, v string) string {
		// The container of the route, or its address when it leads to none.
		if f.Params["container"] != "" {
			return a.container(v)
		}
		return a.target(v)
	},
	"networks": func(a *anon, _ *Finding, v string) string { return a.items(v, a.network) },
	"project":  func(a *anon, _ *Finding, v string) string { return a.stack(v) },
	"stacks":   func(a *anon, _ *Finding, v string) string { return a.items(v, a.stack) },
	"service":  func(a *anon, _ *Finding, v string) string { return a.service(v) },
	"services": func(a *anon, _ *Finding, v string) string { return a.items(v, a.service) },
	"purpose": func(a *anon, _ *Finding, v string) string {
		if n, ok := a.purposeLabels[v]; ok {
			return n
		}
		return a.name(kValue, v)
	},
	"hosts":        func(a *anon, _ *Finding, v string) string { return a.items(v, a.domain) },
	"paths":        func(a *anon, _ *Finding, v string) string { return a.items(v, a.path) },
	"source":       func(a *anon, _ *Finding, v string) string { return a.path(v) },
	"dir":          func(a *anon, _ *Finding, v string) string { return a.path(v) },
	"file":         func(a *anon, _ *Finding, v string) string { return a.path(v) },
	"destinations": func(a *anon, _ *Finding, v string) string { return a.items(v, a.path) },
	"files":        func(a *anon, _ *Finding, v string) string { return a.items(v, a.path) },
	"listed":       func(a *anon, _ *Finding, v string) string { return a.items(v, a.path) },
	"stack":        func(a *anon, _ *Finding, v string) string { return a.stack(v) },
	"names":        func(a *anon, _ *Finding, v string) string { return a.items(v, a.domain) },
	"entries":      func(a *anon, _ *Finding, v string) string { return a.items(v, a.extraHost) },
	"servers": func(a *anon, _ *Finding, v string) string {
		return a.items(v, func(s string) string { return a.name(kDNSServer, s) })
	},
	"answers": func(a *anon, _ *Finding, v string) string { return a.items(v, a.answer) },
	// The hosts whose agents looked a name up (D-171): pseudonyms as every host name.
	"agents": func(a *anon, _ *Finding, v string) string { return a.items(v, a.host) },
	"group":  func(a *anon, _ *Finding, v string) string { return a.sablierGroup(v) },
	"route":  func(a *anon, _ *Finding, v string) string { return a.routeAddress(v) },
	// Traefik routers and entry points (D-190), as in the routes of the export.
	"router":      func(a *anon, _ *Finding, v string) string { return a.items(v, a.provider) },
	"entrypoints": func(a *anon, _ *Finding, v string) string { return a.items(v, a.entryPoint) },
	"like":        func(a *anon, _ *Finding, v string) string { return a.items(v, a.entryPoint) },
	"active":      func(a *anon, _ *Finding, v string) string { return a.items(v, a.entryPoint) },
	// Those of the findings of the settings (rosdockyml.NoteCodes).
	"agent":        func(a *anon, _ *Finding, v string) string { return a.host(v) },
	"machine":      func(a *anon, _ *Finding, v string) string { return a.name(kMachine, v) },
	"site":         func(a *anon, _ *Finding, v string) string { return a.name(kSite, v) },
	"machine_site": func(a *anon, _ *Finding, v string) string { return a.name(kSite, v) },
	"vmid":         keep,
	"first":        twice,
	"second":       twice,
}

// dropParams are free texts: reasons written by people and patterns of the IP plan.
var dropParams = []string{"reason", "pattern", "ignore_reason_missing"}

// answer maps an answer of the DNS check (D-162): an address like one, a name like a host name.
func (a *anon) answer(s string) string {
	if isIP(s) {
		return a.text(s)
	}
	return a.domain(s)
}

// twice maps one of the two places of something written twice: the host with a VMID, or the
// key of a machine, "machines" or "sites.<site>.machines".
func twice(a *anon, f *Finding, v string) string {
	if f.Code == rosdockyml.NoteVMIDTwice {
		return a.host(v)
	}
	if v == "machines" {
		return v
	}
	if site, ok := strings.CutPrefix(v, "sites."); ok {
		if site, ok = strings.CutSuffix(site, ".machines"); ok {
			return "sites." + a.name(kSite, site) + ".machines"
		}
	}
	return a.name(kValue, v)
}

func keep(_ *anon, _ *Finding, v string) string  { return v }
func addrs(a *anon, _ *Finding, v string) string { return a.text(v) }

// extraHost maps an extra_hosts entry, "name:address" or "name=address".
func (a *anon) extraHost(s string) string {
	e, ok := netview.ParseExtraHost(s)
	if !ok {
		return a.name(kValue, s)
	}
	addr := e.Address
	if addr != netview.HostGateway {
		addr = a.text(addr)
	}
	return a.alias(e.Name) + ":" + addr
}
