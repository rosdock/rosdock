package routes

import (
	"cmp"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
)

// dnsweaver creates DNS records for containers from their labels (D-149). rosdock reads the
// same labels and shows which names should get a record. Whether the record exists it does not
// know: it asks neither dnsweaver nor a DNS server, and the settings of dnsweaver are in
// environment variables, whose values never reach the server.

// maxDNSRecords is the most records kept for one container.
const maxDNSRecords = 100

// DNS is what dnsweaver does on a host.
type DNS struct {
	// Container is the running dnsweaver of the host, "" if there is none.
	Container string `json:"container,omitempty"`
	// Records are those of the labels of dnsweaver itself, by container and name.
	Records []DNSRecord `json:"records,omitzero"`
}

// DNSRecord is a record a container asks for with labels of dnsweaver.
type DNSRecord struct {
	Container string `json:"container"`
	Name      string `json:"name"`             // the host name
	Type      string `json:"type,omitempty"`   // "" is the default of dnsweaver
	Target    string `json:"target,omitempty"` // "" is the target set in dnsweaver
	// Source is, for the DNS check, SourceDNSWeaver or the kind of a proxy (D-185).
	Source string `json:"source,omitempty"`
}

func isDNSWeaver(image string) bool {
	return imageIs(image, "maxamill/dnsweaver", "ghcr.io/maxfield-allison/dnsweaver")
}

// dnsOff reports a container left out of dnsweaver, with the records of every source.
func dnsOff(c *protocol.Container) bool { return isFalse(c.Labels["dnsweaver.enabled"]) }

func isFalse(v string) bool { return strings.EqualFold(strings.TrimSpace(v), "false") }

var dnsRecordLabel = regexp.MustCompile(`^dnsweaver\.records\.([a-zA-Z0-9_-]+)\.(hostname|type|target|enabled)$`)

// dnsRecords reads the labels of dnsweaver of one container.
func dnsRecords(c *protocol.Container) []DNSRecord {
	if dnsOff(c) {
		return nil
	}
	var out []DNSRecord
	add := func(r DNSRecord) {
		if r.Name = clip(strings.TrimSpace(r.Name), 253); r.Name == "" || len(out) >= maxDNSRecords {
			return
		}
		r.Container, r.Type, r.Target = c.Name, clip(strings.ToUpper(strings.TrimSpace(r.Type)), 16), clip(strings.TrimSpace(r.Target), 300)
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	add(DNSRecord{Name: c.Labels["dnsweaver.hostname"]})
	for _, n := range splitList(c.Labels["dnsweaver.hostnames"]) {
		add(DNSRecord{Name: n})
	}
	named := map[string]map[string]string{}
	for k, v := range c.Labels {
		if m := dnsRecordLabel.FindStringSubmatch(k); m != nil {
			if named[m[1]] == nil {
				named[m[1]] = map[string]string{}
			}
			named[m[1]][m[2]] = v
		}
	}
	keys := make([]string, 0, len(named))
	for k := range named {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if f := named[k]; !isFalse(f["enabled"]) {
			add(DNSRecord{Name: f["hostname"], Type: f["type"], Target: f["target"]})
		}
	}
	return out
}

// dns finds the dnsweaver of the host, marks the routes it makes records for and collects the
// records of its own labels.
func (h *host) dns() *DNS {
	if !h.in.Config.IntegrationsFor(h.in.Agent).DNSWeaver {
		return nil
	}
	names := make([]string, 0, len(h.byName))
	for n := range h.byName {
		names = append(names, n)
	}
	sort.Strings(names)
	var out DNS
	for _, n := range names {
		c := h.byName[n]
		if out.Container == "" && c.State == "running" && isDNSWeaver(c.Image) {
			out.Container = n
		}
		out.Records = append(out.Records, dnsRecords(c)...)
	}
	if out.Container != "" {
		// Without a setting it reads the rules of Traefik in labels, and of them Host(…).
		for i := range h.routes {
			r := &h.routes[i]
			if c := h.byName[r.definedBy]; c != nil && !dnsOff(c) && r.ProxyKind == KindTraefik && r.Proto == "http" && len(r.Hosts) > 0 {
				r.DNS = out.Container
			}
		}
	}
	if out.Container == "" && len(out.Records) == 0 {
		return nil
	}
	return &out
}

// Sources of a name to check besides the kinds of proxy (D-185).
const SourceDNSWeaver = "dnsweaver"

// DNSNames returns the names to check for the DNS check (D-162, D-185), by container: the
// records of the labels of dnsweaver, then the host names of the routes of every proxy. A route
// that dnsweaver makes records for has the source dnsweaver, the others the kind of their proxy.
// A route counts at the container whose labels define it, else at its target on the host, else
// at the proxy. A container that is not running counts only when Sablier starts it on demand:
// dnsweaver removes the records of a stopped one, but without its record nobody wakes a sleeping
// one. Host names that are IP addresses need no record and are left out.
func (h *Host) DNSNames(objs *protocol.StateObjects) []DNSRecord {
	if h == nil || objs == nil {
		return nil
	}
	state := make(map[string]string, len(objs.Containers))
	for i := range objs.Containers {
		state[objs.Containers[i].Name] = objs.Containers[i].State
	}
	sablier := make(map[string]bool, len(h.Sablier))
	for _, c := range h.Sablier {
		sablier[c] = true
	}
	counts := func(c string) bool { return state[c] == "running" || sablier[c] }
	var out []DNSRecord
	// The labels of dnsweaver may give a name several records (A and AAAA); a host name of a
	// route counts only when the container has no record of that name yet, as the labels say
	// more (type, target) than the route.
	seen := map[DNSRecord]bool{}
	named := map[[2]string]bool{}
	nameKey := func(r DNSRecord) [2]string {
		return [2]string{r.Container, strings.ToLower(strings.TrimSuffix(r.Name, "."))}
	}
	add := func(r DNSRecord) {
		if counts(r.Container) && !seen[r] {
			seen[r] = true
			named[nameKey(r)] = true
			out = append(out, r)
		}
	}
	if h.DNS != nil {
		for _, r := range h.DNS.Records {
			r.Source = SourceDNSWeaver
			add(r)
		}
	}
	for _, r := range h.Routes {
		c := cmp.Or(r.definedBy, r.Target.Container, r.Proxy)
		source := r.ProxyKind
		if r.DNS != "" {
			source = SourceDNSWeaver
		}
		for _, n := range r.Hosts {
			// A name too long for DNS is left out, not cut: cut, it could be another valid name.
			n = strings.TrimSpace(n)
			bare := strings.TrimSuffix(n, ".")
			if _, err := netip.ParseAddr(strings.Trim(bare, "[]")); err == nil || bare == "" || len(bare) > 253 {
				continue
			}
			if r := (DNSRecord{Container: c, Name: n, Source: source}); !named[nameKey(r)] {
				add(r)
			}
		}
	}
	// Those of dnsweaver first, so that over the limits of the check the other routes go first.
	slices.SortStableFunc(out, func(a, b DNSRecord) int { return cmp.Compare(dnsRank(a.Source), dnsRank(b.Source)) })
	return out
}

// dnsRank orders the names of a container for the limits of the DNS check (D-185): those of
// dnsweaver before the other routes. dnscheck orders its jobs the same way, with the names by
// hand, which do not come from here, first.
func dnsRank(source string) int {
	if source == SourceDNSWeaver {
		return 0
	}
	return 1
}
