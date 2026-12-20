package routes

import (
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
)

// Sablier stops containers nobody uses and starts them on demand (D-70, D-148). rosdock reads
// its labels and the options of its Traefik middleware, never its API: which containers it
// looks after, through which routes they wake, and what would keep them from waking.

// defaultSablierURL is where the Traefik plugin asks without the option sablierUrl.
const defaultSablierURL = "http://sablier:10000"

// Limits of what is kept of labels, which come from others.
const (
	maxSablierGroups = 32
	maxWakes         = 50
	// maxWakeLinks bounds the work for one host: many routes that each wake many containers
	// would multiply. Beyond it nothing more is noted and never-woken is not reported.
	maxWakeLinks = 20_000
	// maxWakeAddresses bounds the host names and the paths of one Wake: a rule can hold
	// thousands, and each would be repeated for every container the route wakes.
	maxWakeAddresses = 10
)

// Sleeper is a container Sablier looks after.
type Sleeper struct {
	Container string `json:"container"`
	// Groups are those of the label sablier.group; empty without sablier.enable=true.
	Groups []string `json:"groups,omitzero"`
	// RunningHours and RunningDays are when Sablier keeps the container running, as written;
	// Invalid names the labels Sablier cannot read and ignores.
	RunningHours string   `json:"running_hours,omitempty"`
	RunningDays  string   `json:"running_days,omitempty"`
	Invalid      []string `json:"invalid,omitzero"`
	// Wakes are the routes whose requests start the container.
	Wakes []Wake `json:"wakes,omitzero"`
}

// Wake is a route that starts a container.
type Wake struct {
	Proxy   string   `json:"proxy"`
	Hosts   []string `json:"hosts,omitzero"`
	Paths   []string `json:"paths,omitzero"`
	Session string   `json:"session,omitempty"` // how long it stays after the last request, as written
}

// What keeps a container from waking; the findings report it.
const (
	SablierGroupEmpty = "group-empty" // a route wakes a group no container is in
	SablierNeverWoken = "never-woken" // nothing on the host wakes the container
	SablierRouteLost  = "route-lost"  // Traefik forgets the route when the container stops
)

// SablierProblem is one of them.
type SablierProblem struct {
	Kind      string
	Container string // for never-woken and route-lost
	Group     string // for group-empty
	Route     *Route // for group-empty and route-lost
}

// sablierUse is the Sablier middleware of a Traefik router.
type sablierUse struct {
	group, session, url string
	names               []string
}

// set takes one option of the plugin.
func (u *sablierUse) set(option, v string) {
	switch strings.ToLower(option) {
	case "group":
		u.group = strings.TrimSpace(v)
	case "names":
		u.names = splitList(v)
	case "sessionduration":
		u.session = clip(strings.TrimSpace(v), 32)
	case "sablierurl":
		u.url = strings.TrimSpace(v)
	}
}

// sablierGroups reads sablier.group: names between commas, "default" without any.
func sablierGroups(label string) []string {
	var out []string
	for _, g := range splitList(label) {
		if !slices.Contains(out, g) && len(out) < maxSablierGroups {
			out = append(out, g)
		}
	}
	if len(out) == 0 {
		return []string{"default"}
	}
	return out
}

// validHours reports whether Sablier can read a window such as 22:00-06:00.
func validHours(s string) bool {
	from, to, ok := strings.Cut(s, "-")
	a, okA := minuteOfDay(from)
	b, okB := minuteOfDay(to)
	return ok && okA && okB && a != b
}

func minuteOfDay(s string) (int, bool) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	hour, errH := strconv.Atoi(h)
	minute, errM := strconv.Atoi(m)
	if !ok || errH != nil || errM != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, false
	}
	return hour*60 + minute, true
}

var weekdays = []string{"sun", "sunday", "mon", "monday", "tue", "tuesday", "wed", "wednesday", "thu", "thursday", "fri", "friday", "sat", "saturday"}

// validDays reports whether Sablier can read a list of weekdays such as Mon,Tue.
func validDays(s string) bool {
	days := splitList(s)
	for _, d := range days {
		if !slices.Contains(weekdays, strings.ToLower(d)) {
			return false
		}
	}
	return len(days) > 0
}

// isSablier reports whether an image is Sablier.
func isSablier(image string) bool {
	return imageIs(image, "sablierapp/sablier", "ghcr.io/sablierapp/sablier", "acouvreur/sablier", "ghcr.io/acouvreur/sablier")
}

// allowsNonRunning reports whether Traefik keeps the routes of the container while it is
// stopped: the label traefik.docker.allownonrunning, since Traefik 3.6.
func allowsNonRunning(c *protocol.Container) bool {
	for k, v := range c.Labels {
		if strings.EqualFold(k, "traefik.docker.allownonrunning") {
			on, err := strconv.ParseBool(strings.TrimSpace(v))
			return err == nil && on
		}
	}
	return false
}

// sleepers finds what Sablier looks after, after every proxy has given its routes.
func (h *host) sleepers() {
	if !h.in.Config.IntegrationsFor(h.in.Agent).Sablier {
		return
	}
	names := make([]string, 0, len(h.byName))
	here := false // Sablier itself runs on this host
	for n, c := range h.byName {
		names = append(names, n)
		here = here || isSablier(c.Image)
	}
	sort.Strings(names)
	h.groups = map[string][]string{}
	for _, n := range names {
		c := h.byName[n]
		if strings.EqualFold(c.Labels["sablier.enable"], "true") {
			s := h.sleeper(n)
			s.Groups = sablierGroups(c.Labels["sablier.group"])
			for _, g := range s.Groups {
				h.groups[g] = append(h.groups[g], n)
			}
			s.RunningHours = s.window("sablier.running-hours", c.Labels, validHours)
			s.RunningDays = s.window("sablier.running-days", c.Labels, validDays)
		}
	}
	for i := range h.routes {
		r := &h.routes[i]
		for _, u := range r.sablier {
			h.wake(r, u)
		}
	}
	if here && h.allWakesKnown() {
		for _, n := range names {
			if s := h.sablier[n]; s != nil && len(s.Wakes) == 0 && s.RunningHours == "" {
				h.problems = append(h.problems, SablierProblem{Kind: SablierNeverWoken, Container: n})
			}
		}
	}
}

func (h *host) sleeper(name string) *Sleeper {
	s := h.sablier[name]
	if s == nil {
		s = &Sleeper{Container: name}
		h.sablier[name] = s
	}
	return s
}

// window returns a label if Sablier can read it, and notes it otherwise.
func (s *Sleeper) window(label string, labels map[string]string, valid func(string) bool) string {
	v := strings.TrimSpace(labels[label])
	if v == "" {
		return ""
	}
	if !valid(v) {
		s.Invalid = append(s.Invalid, label)
		return ""
	}
	return clip(v, 128)
}

// wake notes which containers a request to the route starts: those the middleware names, or
// those of its group.
func (h *host) wake(r *Route, u *sablierUse) {
	if h.wakeLinks++; h.wakeLinks > maxWakeLinks {
		return
	}
	var members []string
	switch {
	case u.group != "":
		if members = h.groups[u.group]; len(members) == 0 {
			if h.isSablierURL(u.url) {
				route := *r
				h.problems = append(h.problems, SablierProblem{Kind: SablierGroupEmpty, Group: clip(u.group, 128), Route: &route})
				return
			}
			members = []string{r.Target.Container} // its Sablier is elsewhere: what the group holds is not known
		}
	case len(u.names) > 0:
		members = u.names
	default:
		members = []string{r.Target.Container}
	}
	for _, n := range members {
		if h.wakeLinks++; h.wakeLinks > maxWakeLinks {
			return
		}
		if h.byName[n] == nil {
			continue
		}
		s := h.sleeper(n)
		if w := (Wake{Proxy: r.Proxy, Hosts: firstAddresses(r.Hosts), Paths: firstAddresses(r.Paths), Session: u.session}); len(s.Wakes) < maxWakes {
			s.Wakes = append(s.Wakes, w)
		}
		if n == r.definedBy && !allowsNonRunning(h.byName[n]) {
			route := *r
			h.problems = append(h.problems, SablierProblem{Kind: SablierRouteLost, Container: n, Route: &route})
		}
	}
}

// firstAddresses is what a Wake keeps of the host names or paths of a route.
func firstAddresses(list []string) []string {
	var out []string
	for _, s := range list[:min(len(list), maxWakeAddresses)] {
		out = append(out, clip(s, 253))
	}
	return out
}

// isSablierURL reports whether the address leads to a container of this host, so that its
// groups are the labels rosdock sees.
func (h *host) isSablierURL(raw string) bool {
	if raw == "" {
		raw = defaultSablierURL
	}
	u, err := url.Parse(raw)
	return err == nil && h.byDNS[u.Hostname()] != nil
}

// allWakesKnown reports whether rosdock has seen every way a request could wake a container:
// only Traefik (and tunnels to it), with every file and every middleware read.
func (h *host) allWakesKnown() bool {
	traefik := false
	for _, p := range h.proxies {
		switch p.Kind {
		case KindTraefik:
			traefik = true
			for _, f := range p.Files {
				if !f.Read {
					return false
				}
			}
		case KindCloudflared:
		default:
			return false
		}
	}
	return traefik && !h.middlewareUnknown && h.wakeLinks <= maxWakeLinks
}
