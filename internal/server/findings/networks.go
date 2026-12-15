package findings

import (
	"net/netip"
	"slices"
	"sort"
	"strings"

	"github.com/rosdock/rosdock/internal/server/netview"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// networkRules runs the rules of the networks and of the IP plan (6.19, D-68): empty networks,
// names, forbidden ranges, the stack range, sizes, overlaps and the hub networks. A rule that
// needs a setting runs only when it is set.
func (r *run) networkRules() {
	plan := r.cfg.IPPlan()
	for _, n := range r.model.Networks {
		if n.Purpose == netview.KindHost || n.Purpose == netview.KindSystem {
			continue
		}
		if len(n.Members) == 0 {
			r.add(Info, CodeNetworkEmpty, KindNetwork, n.Name)
		}
		v4 := prefixes(n.Subnets, true)
		all := prefixes(n.Subnets, false)
		for _, s := range all {
			for _, f := range plan.ForbiddenCIDRs {
				if s.Overlaps(f) {
					r.add(Error, CodeNetworkForbidden, KindNetwork, n.Name, "subnet", s.String(), "forbidden", f.String(), "suggest", r.suggest(n))
				}
			}
		}
		isPurpose := n.Purpose != netview.KindStack
		legacy := n.Name == plan.LegacyNetwork
		for _, s := range v4 {
			inStack := plan.StackCIDR.IsValid() && s.Bits() >= plan.StackCIDR.Bits() && plan.StackCIDR.Contains(s.Addr())
			strict := strictPurposeOf(plan, s)
			switch {
			case isPurpose:
				if s.Bits() != 24 {
					r.add(Warning, CodeNetworkSize, KindNetwork, n.Name, "subnet", s.String())
				}
			case legacy:
			case strict != nil:
				r.add(Warning, CodeHubPattern, KindNetwork, n.Name, "purpose", strict.Name, "pattern", strict.Pattern)
			case inStack:
				if s.Bits() != 24 {
					r.add(Warning, CodeNetworkSize, KindNetwork, n.Name, "subnet", s.String())
				}
			case plan.StackCIDR.IsValid() && purposeOf(plan, s) == nil:
				r.add(Warning, CodeNetworkOutsideStack, KindNetwork, n.Name, "subnet", s.String(), "stack_cidr", plan.StackCIDR.String(),
					"suggest", r.suggest(n))
			}
		}
		if !isPurpose && !legacy && n.Project != "" && !nameFits(n.Name, n.Project) {
			r.add(Warning, CodeNetworkName, KindNetwork, n.Name, "project", n.Project)
		}
		if isPurpose {
			r.hubRules(n, plan)
		}
	}
	r.numbers()
	r.overlaps()
}

// suggest proposes the next free /24 of the stack range for a stack network, from the planner
// (D-95); "" without a stack range or for a hub network.
func (r *run) suggest(n netview.Network) string {
	if n.Purpose != netview.KindStack || r.plan.Stack == nil {
		return ""
	}
	return r.plan.Stack.NextFree
}

func prefixes(subnets []string, only4 bool) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range subnets {
		if p, err := netip.ParsePrefix(s); err == nil && (!only4 || p.Addr().Is4()) {
			out = append(out, p.Masked())
		}
	}
	return out
}

// purposeOf returns the purpose whose range holds s, or nil.
func purposeOf(plan *rosdockyml.IPPlan, s netip.Prefix) *rosdockyml.Purpose {
	for i := range plan.Purposes {
		p := &plan.Purposes[i]
		if s.Bits() >= p.CIDR.Bits() && p.CIDR.Contains(s.Addr()) {
			return p
		}
	}
	return nil
}

// strictPurposeOf returns a purpose with a pattern set whose range holds s, or nil. A network
// whose name does not fit that pattern counts as a stack network (D-67): its name is wrong.
func strictPurposeOf(plan *rosdockyml.IPPlan, s netip.Prefix) *rosdockyml.Purpose {
	if p := purposeOf(plan, s); p != nil && p.Strict {
		return p
	}
	return nil
}

// nameFits reports whether a network is named after its stack (6.19): <project>,
// <project>_<suffix> or <project>-<suffix>. The project is compared as Compose writes it: in
// lower case and with a-z, 0-9, _ and - only; separators count exactly.
func nameFits(name, project string) bool {
	p := composeName(project)
	n := strings.ToLower(name)
	return p != "" && (n == p || strings.HasPrefix(n, p+"_") || strings.HasPrefix(n, p+"-"))
}

// composeName normalises a project name as Compose does.
func composeName(s string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(s) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// hubRules checks a hub network: internal, its hub a member, at most one other stack.
func (r *run) hubRules(n netview.Network, plan *rosdockyml.IPPlan) {
	var p *rosdockyml.Purpose
	for i := range plan.Purposes {
		if plan.Purposes[i].Name == n.Purpose {
			p = &plan.Purposes[i]
		}
	}
	if p == nil {
		return
	}
	if !n.Internal {
		r.add(Warning, CodeHubNotInternal, KindNetwork, n.Name, "purpose", p.Label)
	}
	want := ""
	if p.Hub != "" && (n.Service != "" || !strings.Contains(p.Hub, "{service}")) {
		want = p.HubOf(n.Service)
		if !slices.Contains(n.Members, want) {
			r.add(Warning, CodeHubMissing, KindNetwork, n.Name, "purpose", p.Label, "hub", want)
		}
	}
	// Other stacks: not the hub, not an entry or egress proxy, not a helper from the hub's own
	// stack. A purpose without a hub joins two stacks on purpose: a warning only from three.
	hub := n.Hub
	if hub == "" && slices.Contains(n.Members, want) {
		hub = want
	}
	hubProject := ""
	if c := r.mc[hub]; c != nil {
		hubProject = c.Project
	}
	stacks := map[string]bool{}
	for _, name := range n.Members {
		c := r.mc[name]
		if c == nil || name == hub || c.Role == netview.RoleEntry || c.Role == netview.RoleEgress || (hubProject != "" && c.Project == hubProject) {
			continue
		}
		s := c.Project
		if s == "" {
			s = c.Name
		}
		stacks[s] = true
	}
	limit := 2
	if hub != "" || want != "" {
		limit = 1
	}
	if len(stacks) > limit {
		list := make([]string, 0, len(stacks))
		for s := range stacks {
			list = append(list, s)
		}
		sort.Strings(list)
		r.add(Warning, CodeHubStacks, KindNetwork, n.Name, "purpose", p.Label, "stacks", joinMax(list, maxListed))
	}
}

// numbers checks the service numbers of the hub networks (D-68, D-95): a number used twice in
// one purpose, a number of several services, a service with several numbers.
func (r *run) numbers() {
	for _, row := range r.plan.Rows {
		nr := itoa(row.Number)
		byPurpose := map[string][]string{}
		services := map[string]bool{}
		for _, c := range row.Cells {
			byPurpose[c.Purpose] = append(byPurpose[c.Purpose], c.Network)
			if c.Service != "" {
				services[c.Service] = true
			}
		}
		for purpose, nets := range byPurpose {
			if len(nets) > 1 {
				for _, n := range nets {
					r.add(Error, CodeHubNumberTwice, KindNetwork, n, "number", nr, "purpose", purpose, "networks", joinMax(nets, maxListed))
				}
			}
		}
		if len(services) > 1 {
			list := make([]string, 0, len(services))
			for s := range services {
				list = append(list, s)
			}
			sort.Strings(list)
			for _, c := range row.Cells {
				r.add(Error, CodeHubNumberShared, KindNetwork, c.Network, "number", nr, "services", joinMax(list, maxListed))
			}
		}
	}
	for svc, nrs := range r.plan.ServiceNumbers {
		if len(nrs) < 2 {
			continue
		}
		list := make([]string, 0, len(nrs))
		for _, n := range nrs {
			list = append(list, itoa(n))
		}
		for _, row := range r.plan.Rows {
			for _, c := range row.Cells {
				if c.Service == svc {
					r.add(Warning, CodeHubServiceNumbers, KindNetwork, c.Network, "service", svc, "numbers", joinMax(list, maxListed))
				}
			}
		}
	}
}

// maxOverlapChecks bounds the comparisons of overlaps.
const maxOverlapChecks = 1_000_000

// overlaps reports networks whose ranges overlap, IPv4 and IPv6 (D-68). Ranges are prefixes:
// two overlap only if one holds the other. Equal ranges form one group; sorted by address, each
// group is compared only with the groups that hold it, at most 129 deep. A list stops at
// maxListed names, so each side of a comparison takes at most maxListed+2 names of the other
// (one may be the network itself, one more marks "more"). The budget counts every comparison
// and is checked before each name, so it is passed by at most the comparisons of one name
// (129 groups of maxListed+2); 2 000 networks with 64 ranges each, as a tampered agent may
// send, stay cheap (TB6); real hosts need a few hundred.
func (r *run) overlaps() {
	groups := map[netip.Prefix][]string{}
	for _, n := range r.model.Networks {
		if n.Purpose == netview.KindHost || n.Purpose == netview.KindSystem {
			continue
		}
		own := map[netip.Prefix]bool{} // a range listed twice by one network counts once
		for _, p := range prefixes(n.Subnets, false) {
			if !own[p] {
				own[p] = true
				groups[p] = append(groups[p], n.Name)
			}
		}
	}
	keys := make([]netip.Prefix, 0, len(groups))
	for p := range groups {
		keys = append(keys, p)
	}
	sort.Slice(keys, func(i, j int) bool {
		if c := keys[i].Addr().Compare(keys[j].Addr()); c != 0 {
			return c < 0
		}
		return keys[i].Bits() < keys[j].Bits()
	})
	// One finding per network names every range of it that overlaps (IPv4 and IPv6 may
	// overlap different networks) and every network it overlaps.
	type list struct {
		subnets  []string
		names    []string
		more     bool
		moreNets bool
	}
	with := map[string]*list{}
	budget := maxOverlapChecks
	note := func(net string, subnet netip.Prefix, other string) {
		budget--
		if net == other {
			return
		}
		l := with[net]
		if l == nil {
			l = &list{}
			with[net] = l
		}
		switch s := subnet.String(); {
		case slices.Contains(l.subnets, s):
		case len(l.subnets) < maxListed:
			l.subnets = append(l.subnets, s)
		default:
			l.moreNets = true
		}
		switch {
		case slices.Contains(l.names, other):
		case len(l.names) < maxListed:
			l.names = append(l.names, other)
		default:
			l.more = true
		}
	}
	first := func(names []string) []string { return names[:min(len(names), maxListed+2)] }
	var stack []netip.Prefix
keys:
	for _, p := range keys {
		for len(stack) > 0 {
			top := stack[len(stack)-1]
			if top.Addr().BitLen() == p.Addr().BitLen() && top.Contains(p.Addr()) {
				break
			}
			stack = stack[:len(stack)-1]
		}
		nets := groups[p]
		for i, a := range nets {
			if budget <= 0 {
				break keys
			}
			// Within the group: the next maxListed names are enough for every list.
			for k := 1; k <= maxListed && k < len(nets); k++ {
				note(a, p, nets[(i+k)%len(nets)])
			}
			// with[a] is missing only when every name noted was a itself: networks of one name.
			if l := with[a]; l != nil && len(nets)-1 > maxListed {
				l.more = true
			}
			for _, o := range stack {
				for _, b := range first(groups[o]) {
					note(a, p, b)
				}
			}
		}
		for _, o := range stack {
			for _, b := range groups[o] {
				if budget <= 0 {
					break keys
				}
				for _, a := range first(nets) {
					note(b, o, a)
				}
			}
		}
		stack = append(stack, p)
	}
	for name, l := range with {
		sort.Strings(l.names)
		others := strings.Join(l.names, ", ")
		if l.more {
			others += ", …"
		}
		subnets := strings.Join(l.subnets, ", ")
		if l.moreNets {
			subnets += ", …"
		}
		r.add(Error, CodeNetworkOverlap, KindNetwork, name, "subnet", subnets, "networks", others)
	}
}
