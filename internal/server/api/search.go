package api

import (
	"cmp"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/netview"
	"github.com/rosdock/rosdock/internal/server/tasks"
)

// The search (Ctrl+K, D-85, D-100) runs on the server over the hosts, their containers,
// stacks, networks and IP addresses, the sites, the machines and their guests, and the tasks by
// title and tags (6.26).

// Kinds of hits.
const (
	HitHost      = "host"
	HitSite      = "site"
	HitMachine   = "machine"
	HitGuest     = "guest"
	HitStack     = "stack"
	HitContainer = "container"
	HitNetwork   = "network"
	HitAddress   = "address"
	HitTask      = "task" // Name is the title, Detail the id
)

// hitKinds is the order of the groups.
var hitKinds = []string{HitHost, HitSite, HitMachine, HitGuest, HitStack, HitContainer, HitNetwork, HitAddress, HitTask}

// Limits of the search.
const (
	searchMinRunes = 2
	searchMaxRunes = 100
	searchPerGroup = 8
)

// Hit is one result. Host names the host of a container, stack, network or address,
// Machine the machine of a guest; Detail is an address or subnet.
type Hit struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Host    string `json:"host,omitempty"`
	Machine string `json:"machine,omitempty"`
	Detail  string `json:"detail,omitempty"`
	score   int
}

// SearchGroup is the hits of one kind; Total counts all of them, not only those shown.
type SearchGroup struct {
	Kind  string `json:"kind"`
	Hits  []Hit  `json:"hits"`
	Total int    `json:"total"`
}

// SearchAnswer is the answer of GET /api/search?q=.
type SearchAnswer struct {
	Groups []SearchGroup `json:"groups"`
}

// score rates how name matches q (lower case): 0 equal, 1 prefix, 2 contained, -1 not.
func score(name, q string) int {
	n := strings.ToLower(name)
	switch {
	case n == q:
		return 0
	case strings.HasPrefix(n, q):
		return 1
	case strings.Contains(n, q):
		return 2
	}
	return -1
}

// Search is GET /api/search?q=.
func (v *View) Search(w http.ResponseWriter, r *http.Request) {
	vals := r.URL.Query()
	q := strings.TrimSpace(vals.Get("q"))
	if len(vals) != 1 || len(vals["q"]) != 1 || utf8.RuneCountInString(q) < searchMinRunes || utf8.RuneCountInString(q) > searchMaxRunes {
		httpserver.WriteError(w, http.StatusBadRequest, CodeListInvalid, nil)
		return
	}
	lq := strings.ToLower(q)
	addr, addrErr := netip.ParseAddr(q)
	isAddr := addrErr == nil
	looksAddr := strings.ContainsAny(q, ".:") && strings.Trim(lq, "0123456789abcdef.:/") == ""
	hits := map[string][]Hit{}
	add := func(h Hit, name string) {
		if s := score(name, lq); s >= 0 {
			h.score = s
			hits[h.Kind] = append(hits[h.Kind], h)
		}
	}
	cfg := v.Reg.Config()
	for _, s := range cfg.Sites {
		add(Hit{Kind: HitSite, Name: s}, s)
	}
	for _, m := range cfg.Machines {
		add(Hit{Kind: HitMachine, Name: m.Name}, m.Name)
		for _, g := range m.Guests {
			add(Hit{Kind: HitGuest, Name: g.Name, Machine: m.Name}, g.Name)
		}
	}
	for _, hs := range v.Reg.Hosts() {
		host := hs.Info.Name
		add(Hit{Kind: HitHost, Name: host}, host)
		o := hs.Objects
		if o == nil {
			continue
		}
		stacks := map[string]bool{}
		for _, c := range o.Containers {
			add(Hit{Kind: HitContainer, Name: c.Name, Host: host}, c.Name)
			if p := c.Labels[netview.LabelProject]; p != "" && !stacks[p] {
				stacks[p] = true
				add(Hit{Kind: HitStack, Name: p, Host: host}, p)
			}
			if !looksAddr {
				continue
			}
			for _, e := range c.Networks {
				for _, ip := range []string{e.IPv4, e.IPv6} {
					a, _, _ := strings.Cut(ip, "/")
					if a != "" && strings.Contains(strings.ToLower(a), lq) {
						h := Hit{Kind: HitAddress, Name: c.Name, Host: host, Detail: a, score: 2}
						if strings.EqualFold(a, q) {
							h.score = 0
						}
						hits[HitAddress] = append(hits[HitAddress], h)
					}
				}
			}
		}
		for _, n := range o.Networks {
			add(Hit{Kind: HitNetwork, Name: n.Name, Host: host}, n.Name)
			if !looksAddr {
				continue
			}
			for _, s := range n.Subnets {
				p, err := netip.ParsePrefix(s.Subnet)
				if err != nil {
					continue
				}
				if (isAddr && p.Contains(addr)) || strings.Contains(strings.ToLower(s.Subnet), lq) {
					hits[HitAddress] = append(hits[HitAddress], Hit{Kind: HitAddress, Name: n.Name, Host: host, Detail: s.Subnet, score: 1})
				}
			}
		}
	}
	if v.Tasks != nil {
		if l, err := v.Tasks.List(r.Context()); err == nil {
			for _, t := range l.Tasks {
				best := score(t.Title, lq)
				for _, tag := range t.Tags {
					if s := score(tag, lq); s >= 0 && (best < 0 || s < best) {
						best = s
					}
				}
				if best < 0 {
					continue
				}
				if t.Status == tasks.StatusDone {
					best += 3 // open tasks first
				}
				hits[HitTask] = append(hits[HitTask], Hit{Kind: HitTask, Name: t.Title, Detail: t.ID, score: best})
			}
		}
	}
	out := SearchAnswer{Groups: []SearchGroup{}}
	for _, k := range hitKinds {
		list := hits[k]
		if len(list) == 0 {
			continue
		}
		slices.SortFunc(list, func(a, b Hit) int {
			return cmp.Or(cmp.Compare(a.score, b.score), cmp.Compare(a.Name, b.Name), dnsCompare(a.Host, b.Host), cmp.Compare(a.Detail, b.Detail))
		})
		out.Groups = append(out.Groups, SearchGroup{Kind: k, Hits: list[:min(len(list), searchPerGroup)], Total: len(list)})
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}
