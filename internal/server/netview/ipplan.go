package netview

import (
	"encoding/binary"
	"net/netip"
	"slices"
	"sort"

	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// IPPlan is the IP plan of one host (prompt 2.1, D-95, D-96). The checks of the plan come
// as findings in A4.3 (D-68, D-94).
type IPPlan struct {
	Purposes []PurposeInfo `json:"purposes"`
	// Rows are the hub networks by service number; numbers count in /24 steps from the start
	// of the purpose's range, from 1 (D-95).
	Rows []Row `json:"rows"`
	// MaxNumber is the highest number the smallest purpose range has; NextNumber the lowest
	// free one, 0 if none is left.
	MaxNumber  int `json:"max_number"`
	NextNumber int `json:"next_number"`
	// ServiceNumbers maps a service to the numbers it has, for the planner.
	ServiceNumbers map[string][]int `json:"service_numbers"`
	Stack          *StackGrid       `json:"stack,omitempty"`  // without stack_cidr: none (D-95)
	Legacy         *Legacy          `json:"legacy,omitempty"` // without legacy_network: none
	ForbiddenCIDRs []string         `json:"forbidden_cidrs"`
	Networks       []string         `json:"networks"` // names of all networks, for the planner
}

// Row is one service number.
type Row struct {
	Number  int    `json:"number"`
	Service string `json:"service"` // the most frequent service of its networks
	Cells   []Cell `json:"cells"`
}

// Cell is a hub network in a row.
type Cell struct {
	Purpose string `json:"purpose"`
	Network string `json:"network"`
	Subnet  string `json:"subnet"`
	Service string `json:"service,omitempty"` // "" if the name does not match the pattern
}

// StackGrid is the range of stack networks, one cell per /24.
type StackGrid struct {
	CIDR     string     `json:"cidr"`
	Cells    int        `json:"cells"` // /24 blocks in the range
	Used     []GridCell `json:"used"`
	Reserved []int      `json:"reserved"`
	NextFree string     `json:"next_free,omitempty"` // "" if the range is full
}

// GridCell is a /24 of the stack range with the networks in it: at most maxCellNetworks,
// the others only counted.
type GridCell struct {
	Index    int       `json:"index"`
	Networks []GridNet `json:"networks"`
	More     int       `json:"more,omitempty"`
}

// GridNet is a network in a cell of the grid.
type GridNet struct {
	Name    string `json:"name"`
	Subnet  string `json:"subnet"`
	Project string `json:"project,omitempty"`
}

// Legacy is the progress away from the old flat network (D-96).
type Legacy struct {
	Network string   `json:"network"`
	Done    []string `json:"done"`
	Open    []string `json:"open"`
	Percent int      `json:"percent"`
}

func v4(p netip.Prefix) uint32 {
	b := p.Addr().As4()
	return binary.BigEndian.Uint32(b[:])
}

func size(p netip.Prefix) uint32 {
	return uint32(1) << (32 - p.Bits())
}

func addr(n uint32) netip.Addr {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], n)
	return netip.AddrFrom4(b)
}

func subnets4(n Network) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range n.Subnets {
		if p, err := netip.ParsePrefix(s); err == nil && p.Addr().Is4() {
			out = append(out, p.Masked())
		}
	}
	return out
}

// BuildIPPlan computes the IP plan of a host from its model.
func BuildIPPlan(m *Model, cfg *rosdockyml.Config) *IPPlan {
	plan := cfg.IPPlan()
	out := &IPPlan{Purposes: m.Purposes, Rows: []Row{}, ServiceNumbers: map[string][]int{}, ForbiddenCIDRs: []string{}, Networks: []string{}}
	for _, f := range plan.ForbiddenCIDRs {
		out.ForbiddenCIDRs = append(out.ForbiddenCIDRs, f.String())
	}
	for _, n := range m.Networks {
		out.Networks = append(out.Networks, n.Name)
	}
	hubNumbers(out, m, plan)
	if plan.StackCIDR.IsValid() {
		out.Stack = stackGrid(m, plan)
	}
	if plan.LegacyNetwork != "" {
		out.Legacy = legacy(m, plan.LegacyNetwork)
	}
	return out
}

func hubNumbers(out *IPPlan, m *Model, plan *rosdockyml.IPPlan) {
	if len(plan.Purposes) == 0 {
		return
	}
	out.MaxNumber = 1 << 30
	for _, p := range plan.Purposes {
		out.MaxNumber = min(out.MaxNumber, int(size(p.CIDR)/256)-1)
	}
	rows := map[int]*Row{}
	counts := map[int]map[string]int{}
	for _, n := range m.Networks {
		for _, s := range subnets4(n) {
			p := purpose(plan, n.Purpose)
			if p == nil || !p.CIDR.Contains(s.Addr()) {
				p = nil
				for i := range plan.Purposes {
					if plan.Purposes[i].CIDR.Contains(s.Addr()) {
						p = &plan.Purposes[i]
						break
					}
				}
			}
			if p == nil {
				continue
			}
			nr := int((v4(s) - v4(p.CIDR)) / 256)
			r := rows[nr]
			if r == nil {
				r = &Row{Number: nr, Cells: []Cell{}}
				rows[nr], counts[nr] = r, map[string]int{}
			}
			svc := p.ServiceOf(n.Name)
			r.Cells = append(r.Cells, Cell{Purpose: p.Name, Network: n.Name, Subnet: s.String(), Service: svc})
			if svc != "" {
				counts[nr][svc]++
			}
		}
	}
	for nr, r := range rows {
		best := ""
		for svc, c := range counts[nr] {
			if best == "" || c > counts[nr][best] || (c == counts[nr][best] && svc < best) {
				best = svc
			}
		}
		if best == "" && len(r.Cells) > 0 {
			best = r.Cells[0].Network
		}
		r.Service = best
		for svc := range counts[nr] {
			out.ServiceNumbers[svc] = append(out.ServiceNumbers[svc], nr)
		}
		sort.Slice(r.Cells, func(i, j int) bool {
			return r.Cells[i].Purpose < r.Cells[j].Purpose || (r.Cells[i].Purpose == r.Cells[j].Purpose && r.Cells[i].Network < r.Cells[j].Network)
		})
		out.Rows = append(out.Rows, *r)
	}
	sort.Slice(out.Rows, func(i, j int) bool { return out.Rows[i].Number < out.Rows[j].Number })
	for _, nrs := range out.ServiceNumbers {
		sort.Ints(nrs)
	}
	for nr := 1; nr <= out.MaxNumber; nr++ {
		if rows[nr] == nil {
			out.NextNumber = nr
			break
		}
	}
}

// maxGridCells bounds the grid: a /14 has 1024 blocks of /24 (ip_plan.stack_cidr is /14 to
// /24). maxCellNetworks bounds the networks named in one cell.
const (
	maxGridCells    = 1024
	maxCellNetworks = 8
)

// stackGrid marks the /24 blocks of the stack range. The subnets come from Docker of the host
// (TB6): an agent may send 2 000 networks with 64 subnets each, as large as 0.0.0.0/1. So only
// the blocks inside the range are visited, every subnet once however many networks have it,
// and a cell names at most maxCellNetworks networks.
func stackGrid(m *Model, plan *rosdockyml.IPPlan) *StackGrid {
	r := plan.StackCIDR
	cells := min(int(size(r)/256), maxGridCells)
	lo := uint64(v4(r))
	hi := min(lo+uint64(size(r)), lo+maxGridCells*256)
	g := &StackGrid{CIDR: r.String(), Cells: cells, Used: []GridCell{}, Reserved: []int{}}
	taken := make([]bool, cells)
	// mark calls f for every cell of the range that p covers, at most cells times.
	mark := func(p netip.Prefix, f func(i int)) {
		from := max(uint64(v4(p))&^0xff, lo)
		to := min(uint64(v4(p))+uint64(1)<<(32-p.Bits()), hi)
		for b := from; b < to; b += 256 {
			f(int((b - lo) / 256)) // #nosec G115 -- below maxGridCells: b < hi
		}
	}
	// The networks of every subnet, in the order of the model (by name).
	bySubnet := map[netip.Prefix][]GridNet{}
	var subnets []netip.Prefix
	for _, n := range m.Networks {
		for _, s := range subnets4(n) {
			if bySubnet[s] == nil {
				subnets = append(subnets, s)
			}
			bySubnet[s] = append(bySubnet[s], GridNet{Name: n.Name, Subnet: s.String(), Project: n.Project})
		}
	}
	used := map[int]*GridCell{}
	for _, s := range subnets {
		nets := bySubnet[s]
		mark(s, func(i int) {
			taken[i] = true
			c := used[i]
			if c == nil {
				c = &GridCell{Index: i, Networks: []GridNet{}}
				used[i] = c
			}
			k := min(len(nets), maxCellNetworks-len(c.Networks))
			c.Networks = append(c.Networks, nets[:k]...)
			c.More += len(nets) - k
		})
	}
	reserved := map[int]bool{}
	for _, s := range plan.StackReservedCIDRs {
		mark(s.Masked(), func(i int) {
			taken[i] = true
			reserved[i] = true
		})
	}
	for i := range reserved {
		g.Reserved = append(g.Reserved, i)
	}
	sort.Ints(g.Reserved)
	for _, c := range used {
		g.Used = append(g.Used, *c)
	}
	sort.Slice(g.Used, func(i, j int) bool { return g.Used[i].Index < g.Used[j].Index })
	// The next free /24 counts on from the lowest one in use in the range, then wraps (D-95).
	first := slices.Index(taken, true)
	if first < 0 {
		first = 0
	}
	for k := range cells {
		if i := (first + k) % cells; !taken[i] {
			g.NextFree = netip.PrefixFrom(addr(v4(r)+uint32(i)*256), 24).String() // #nosec G115 -- i < cells ≤ maxGridCells
			break
		}
	}
	return g
}

// legacy counts the containers in the old network and those that left it for a hub network
// (D-96); entries and hubs do not count.
func legacy(m *Model, network string) *Legacy {
	hubs := map[string]bool{}
	kind := map[string]string{}
	for _, n := range m.Networks {
		kind[n.Name] = n.Purpose
		if n.Hub != "" {
			hubs[n.Hub] = true
		}
	}
	l := &Legacy{Network: network, Done: []string{}, Open: []string{}}
	for _, c := range m.Containers {
		if c.Role != "" || hubs[c.Name] {
			continue
		}
		in, hub := false, false
		for _, e := range c.Networks {
			switch k := kind[e.Network]; {
			case e.Network == network:
				in = true
			case k != KindStack && k != KindHost && k != KindSystem && k != "":
				hub = true
			}
		}
		switch {
		case in:
			l.Open = append(l.Open, c.Name)
		case hub:
			l.Done = append(l.Done, c.Name)
		}
	}
	l.Percent = 100
	if total := len(l.Done) + len(l.Open); total > 0 {
		l.Percent = 100 * len(l.Done) / total
	}
	return l
}
