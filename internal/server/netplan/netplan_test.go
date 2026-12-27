package netplan

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

func prefixes(s ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, x := range s {
		out = append(out, netip.MustParsePrefix(x))
	}
	return out
}

// host has a stack range with two blocks in use and one reserved, two purposes (proxy with
// Traefik as its hub, db without a hub), the proxy network of the stack shop already, and an
// IPv6 network.
func host() *Host {
	return &Host{
		Plan: &rosdockyml.IPPlan{
			StackCIDR:          netip.MustParsePrefix("10.20.0.0/16"),
			StackReservedCIDRs: prefixes("10.20.2.0/24"),
			ForbiddenCIDRs:     prefixes("192.168.1.0/24"),
			Purposes: []rosdockyml.Purpose{
				{Name: "proxy", CIDR: netip.MustParsePrefix("10.30.0.0/16"), Pattern: "{service}_proxy", Hub: "traefik"},
				{Name: "db", CIDR: netip.MustParsePrefix("10.31.0.0/22"), Pattern: "{service}_db"},
			},
		},
		Number: 3,
		Networks: map[string][]netip.Prefix{
			"web_default": prefixes("10.20.0.0/24", "fd00:1:2:3::/64"),
			"git_default": prefixes("10.20.1.0/24"),
			"shop_proxy":  prefixes("10.30.2.0/24"),
			"bridge":      prefixes("172.17.0.0/16"),
		},
		Traefik: []string{"traefik"},
	}
}

func notes(list []Note) []string {
	var out []string
	for _, n := range list {
		var p []string
		for _, k := range []string{"service", "network", "networks", "subnet", "old", "new", "purpose"} {
			if v, ok := n.Params[k]; ok {
				p = append(p, k+"="+v)
			}
		}
		out = append(out, n.Code+" "+strings.Join(p, " "))
	}
	return out
}

// A new stack from the simple Compose file: the stack network with the next free /24 after
// those in use and the reserved one, the hub networks under the number of the stack, the label
// for Traefik and the command that connects it; the comments stay.
func TestApplyPlan(t *testing.T) {
	in := "services:\n  app:\n    image: nginx:1.29   # the image and its version\n    restart: unless-stopped\n"
	res, err := Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Purposes: []string{"proxy", "db"}, StackNet: true}, host())
	if err != nil {
		t.Fatal(err)
	}
	out := res.Content
	for _, want := range []string{
		"image: nginx:1.29 # the image and its version\n",
		"    networks:\n      - default\n      - cloud_proxy\n      - cloud_db\n",
		"    labels:\n      traefik.docker.network: cloud_proxy\n",
		"networks:\n  default:\n    enable_ipv6: true\n    ipam:\n      config:\n        - subnet: 10.20.3.0/24\n        - subnet: fd",
		"  cloud_proxy:\n    name: cloud_proxy\n    internal: true\n    ipam:\n      config:\n        - subnet: 10.30.3.0/24\n",
		"  cloud_db:\n    name: cloud_db\n    internal: true\n    ipam:\n      config:\n        - subnet: 10.31.3.0/24\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if !slices.Equal(res.Connect, []string{"docker network connect cloud_proxy traefik"}) {
		t.Errorf("connect: %v", res.Connect)
	}
	got := notes(res.Changes)
	if len(got) != 5 || !strings.HasPrefix(got[0], "net.stack_subnet subnet=10.20.3.0/24") || got[1] != "net.added network=cloud_proxy subnet=10.30.3.0/24" ||
		got[3] != "net.joined service=app networks=cloud_proxy, cloud_db" || got[4] != "net.label service=app network=cloud_proxy" {
		t.Errorf("changes: %q", got)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("warnings: %v", res.Warnings)
	}

	// A hub network the host has is used as external; a purpose too small for the number
	// is left out with a warning; the stack network of a stack the host has stays as it is.
	h := host()
	h.Number = 4
	res, err = Apply([]byte(in), Choice{Stack: "shop", Service: "app", Purposes: []string{"proxy", "db"}}, h)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "  shop_proxy:\n    name: shop_proxy\n    external: true\n") || strings.Contains(res.Content, "shop_db") ||
		strings.Contains(res.Content, "default:\n    enable") || len(res.Connect) != 0 {
		t.Errorf("external and too small:\n%s %v", res.Content, res.Connect)
	}
	if got := notes(res.Warnings); !slices.Equal(got, []string{"net.too_small purpose=db"}) {
		t.Errorf("warnings: %q", got)
	}
}

// The networks of a service as a list or a map get the new ones added; labels as a list get
// theirs; what is there already is not added twice.
func TestApplyForms(t *testing.T) {
	in := "services:\n  app:\n    image: x\n    networks: [front]\n    labels: [a=b]\n  db:\n    image: y\n    networks:\n      back: {}\n"
	res, err := Apply([]byte(in), Choice{Stack: "cloud", Service: "app", Purposes: []string{"proxy"}}, host())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "networks: [front, cloud_proxy]") || !strings.Contains(res.Content, "labels: [a=b, traefik.docker.network=cloud_proxy]") {
		t.Errorf("a list:\n%s", res.Content)
	}
	again, err := Apply([]byte(res.Content), Choice{Stack: "cloud", Service: "app", Purposes: []string{"proxy"}}, host())
	if err != nil || again.Content != "" || len(again.Changes) != 0 {
		t.Errorf("twice: %+v %v", again, err)
	}
	res, err = Apply([]byte(in), Choice{Stack: "cloud", Service: "db", Purposes: []string{"db"}}, host())
	if err != nil || !strings.Contains(res.Content, "    networks:\n      back: {}\n      cloud_db: {}\n") || strings.Contains(res.Content, "traefik.docker.network") {
		t.Errorf("a map:\n%s %v", res.Content, err)
	}
}

// A copy: a subnet the host has gets the next free /24, its gateway goes, a fixed address in
// it is named; a taken IPv6 subnet gets a new ULA; a free one stays; a network with a fixed name
// the host has becomes external; an external one the host lacks is named.
func TestApplyCopy(t *testing.T) {
	in := `# the shop
services:
  app:
    image: shop:1
    networks:
      default:
        ipv4_address: 10.20.0.5
  side:
    image: side:1
networks:
  default:
    enable_ipv6: true
    ipam:
      config:
        - subnet: 10.20.0.0/24 # as on the old host
          gateway: 10.20.0.1
        - subnet: fd00:1:2:3::/64
  free:
    ipam:
      config:
        - subnet: 10.20.9.0/24
  lan:
    ipam:
      config:
        - subnet: 192.168.1.0/25
  shop_proxy:
    name: shop_proxy
    internal: true
    ipam:
      config:
        - subnet: 10.30.2.0/24
  outside:
    external: true
`
	h := host()
	res, err := Apply([]byte(in), Choice{Stack: "shop2"}, h)
	if err != nil {
		t.Fatal(err)
	}
	out := res.Content
	// What the file took counts for the next file of the stack.
	if len(h.Used) != 4 || h.Used[0] != netip.MustParsePrefix("10.20.3.0/24") {
		t.Errorf("used: %v", h.Used)
	}
	next, err := Apply([]byte("services:\n  b:\n    image: x\nnetworks:\n  n:\n    ipam:\n      config:\n        - subnet: 10.20.9.0/24\n"), Choice{Stack: "shop2"}, h)
	if err != nil || !strings.Contains(next.Content, "subnet: 10.20.5.0/24") {
		t.Errorf("the next file:\n%s %v", next.Content, err)
	}
	for _, want := range []string{
		"# the shop\n",
		"        - subnet: 10.20.3.0/24 # as on the old host\n",
		"        - subnet: 10.20.9.0/24\n",
		"        - subnet: 10.20.4.0/24\n",
		"  shop_proxy:\n    name: shop_proxy\n    external: true\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "gateway") || strings.Contains(out, "fd00:1:2:3::/64") || strings.Contains(out, "10.30.2.0/24") {
		t.Errorf("old values left:\n%s", out)
	}
	got := notes(res.Changes)
	if len(got) != 4 || got[0] != "net.replaced network=default old=10.20.0.0/24 new=10.20.3.0/24" || !strings.HasPrefix(got[1], "net.replaced network=default old=fd00:1:2:3::/64 new=fd") ||
		got[2] != "net.replaced network=lan old=192.168.1.0/25 new=10.20.4.0/24" || got[3] != "net.external network=shop_proxy" {
		t.Errorf("changes: %q", got)
	}
	if got := notes(res.Warnings); !slices.Equal(got, []string{"net.fixed_address service=app network=default", "net.missing_external network=outside"}) {
		t.Errorf("warnings: %q", got)
	}
	// With the stack network chosen as well, the one the file has stays.
	res2, err := Apply([]byte(in), Choice{Stack: "shop2", Service: "side", StackNet: true}, host())
	if err != nil || strings.Count(res2.Content, "\n  default:\n") != 1 || slices.ContainsFunc(res2.Changes, func(n Note) bool { return n.Code == NoteStackSubnet }) {
		t.Errorf("the default of the file:\n%s %v", res2.Content, err)
	}
}

// Refusals and the cases that leave the file as it is.
func TestApplyEdges(t *testing.T) {
	if _, err := Apply([]byte("services:\n  app:\n    image: x\n"), Choice{Stack: "a", Service: "db"}, host()); !errors.Is(err, ErrNoService) {
		t.Errorf("no such service: %v", err)
	}
	if res, err := Apply([]byte("x: 1\n"), Choice{Stack: "a"}, host()); err != nil || res.Content != "" {
		t.Errorf("no services: %+v %v", res, err)
	}
	if _, err := Apply([]byte("- a\n"), Choice{Stack: "a"}, host()); err == nil {
		t.Error("a list")
	}
	res, err := Apply([]byte("services:\n  app:\n    image: x\n    network_mode: host\n"), Choice{Stack: "a", Service: "app", Purposes: []string{"proxy"}, StackNet: true}, host())
	if err != nil || res.Content != "" || !slices.Equal(notes(res.Warnings), []string{"net.network_mode service=app"}) {
		t.Errorf("network_mode: %+v %v", res, err)
	}
	// A full stack range and no number for hub networks.
	h := host()
	h.Plan.StackCIDR = netip.MustParsePrefix("10.20.0.0/23")
	h.Number = 0
	res, err = Apply([]byte("services:\n  app:\n    image: x\n"), Choice{Stack: "a", Service: "app", Purposes: []string{"proxy"}, StackNet: true}, h)
	if err != nil || !slices.Equal(notes(res.Warnings), []string{"net.range_full ", "net.no_number "}) {
		t.Errorf("full: %+v %v", notes(res.Warnings), err)
	}
	// Without a stack range nothing is planned for the stack network.
	h = host()
	h.Plan.StackCIDR = netip.Prefix{}
	if res, err := Apply([]byte("services:\n  app:\n    image: x\n"), Choice{Stack: "a", Service: "app", StackNet: true}, h); err != nil || strings.Contains(res.Content, "subnet") {
		t.Errorf("no range: %+v %v", res, err)
	}
}

// What the separate review found: the bounds of the search for a ULA, a hub block that is taken,
// anchors and merges, a default without a value, a file without services, the bound of the
// subnets looked at, and the old form of external.
func TestApplyReview(t *testing.T) {
	scaffold := []byte("services:\n  app:\n    image: x\n")

	// A forbidden fd00::/8 leaves no ULA: the stack network gets IPv4 only, at once.
	h := host()
	h.Plan.ForbiddenCIDRs = append(h.Plan.ForbiddenCIDRs, netip.MustParsePrefix("fd00::/8"))
	res, err := Apply(scaffold, Choice{Stack: "a", Service: "app", StackNet: true}, h)
	if err != nil || strings.Contains(res.Content, "enable_ipv6") || !strings.Contains(res.Content, "subnet: 10.20.3.0/24") ||
		!slices.Equal(notes(res.Warnings), []string{"net.no_ula "}) || res.Changes[0].Code != NoteStackSubnet4 {
		t.Errorf("no ULA:\n%s %q %v", res.Content, notes(res.Warnings), err)
	}
	// Nor does a file whose own network takes all of fd00::/8.
	own := "services:\n  app:\n    image: x\nnetworks:\n  a:\n    ipam:\n      config:\n        - subnet: fd00::/8\n  b:\n    ipam:\n      config:\n        - subnet: fd00::/64\n"
	h = host()
	h.Networks["web_default"] = prefixes("10.20.0.0/24")
	if res, err := Apply([]byte(own), Choice{Stack: "a"}, h); err != nil || !slices.Equal(notes(res.Warnings), []string{"net.no_free network=b subnet=fd00::/64"}) {
		t.Errorf("a file over fd00::/8: %q %v", notes(res.Warnings), err)
	}

	// The block of the number is taken by a network the copy brings: the hub network is left
	// out, never given the same subnet.
	cp := "services:\n  app:\n    image: x\nnetworks:\n  old_proxy:\n    name: old_proxy\n    ipam:\n      config:\n        - subnet: 10.30.3.0/24\n"
	res, err = Apply([]byte(cp), Choice{Stack: "cloud", Service: "app", Purposes: []string{"proxy"}}, host())
	if err != nil || strings.Contains(res.Content, "cloud_proxy") || len(res.Connect) != 0 ||
		!slices.Equal(notes(res.Warnings), []string{"net.hub_taken network=cloud_proxy subnet=10.30.3.0/24"}) {
		t.Errorf("hub taken:\n%s %q %v", res.Content, notes(res.Warnings), err)
	}
	// So is a block that a network of the host covers.
	h = host()
	h.Networks["wide"] = prefixes("10.30.0.0/16")
	if res, err := Apply(scaffold, Choice{Stack: "cloud", Service: "app", Purposes: []string{"proxy"}}, h); err != nil ||
		!slices.Equal(notes(res.Warnings), []string{"net.hub_taken network=cloud_proxy subnet=10.30.3.0/24"}) {
		t.Errorf("covered by the host: %q %v", notes(res.Warnings), err)
	}

	// A service that merges or is shared stays as it is, and so does a network shared by an
	// anchor; the file is unchanged.
	merged := "x-app: &app\n  networks: [front]\n  labels: {a: b}\nservices:\n  app:\n    <<: *app\n    image: x\n  side: *app\n"
	for _, svc := range []string{"app", "side"} {
		res, err := Apply([]byte(merged), Choice{Stack: "cloud", Service: svc, Purposes: []string{"proxy"}, StackNet: true}, host())
		if err != nil || res.Content != "" || !slices.Equal(notes(res.Warnings), []string{"net.anchor_service service=" + svc}) {
			t.Errorf("merged %s:\n%s %q %v", svc, res.Content, notes(res.Warnings), err)
		}
	}
	anchored := "services:\n  app:\n    image: x\nnetworks:\n  a: &n\n    ipam:\n      config:\n        - subnet: 10.20.0.0/24\n  b: *n\n"
	if res, err := Apply([]byte(anchored), Choice{Stack: "cloud"}, host()); err != nil || res.Content != "" ||
		!slices.Equal(notes(res.Warnings), []string{"net.anchor network=a", "net.anchor network=b"}) {
		t.Errorf("anchored:\n%s %q %v", res.Content, notes(res.Warnings), err)
	}

	// A default network without a value gets one, once.
	res, err = Apply([]byte("services:\n  app:\n    image: x\nnetworks:\n  default:\n  front: {}\n"), Choice{Stack: "cloud", Service: "app", StackNet: true}, host())
	if err != nil || strings.Count(res.Content, "default:") != 1 || !strings.Contains(res.Content, "subnet: 10.20.3.0/24") {
		t.Errorf("a default without a value:\n%s %v", res.Content, err)
	}

	// A file without services is checked for its subnets too.
	res, err = Apply([]byte("networks:\n  n:\n    ipam:\n      config:\n        - subnet: 10.20.0.0/24\n"), Choice{Stack: "cloud"}, host())
	if err != nil || !strings.Contains(res.Content, "subnet: 10.20.3.0/24") {
		t.Errorf("without services:\n%s %v", res.Content, err)
	}

	// More subnets than are looked at: the rest stays, with a warning, over all files.
	var b strings.Builder
	b.WriteString("services:\n  app:\n    image: x\nnetworks:\n")
	for i := range maxSubnets + 2 {
		fmt.Fprintf(&b, "  n%d:\n    ipam:\n      config:\n        - subnet: 10.40.%d.%d/30\n", i, i/64, (i%64)*4)
	}
	h = host()
	res, err = Apply([]byte(b.String()), Choice{Stack: "cloud"}, h)
	if err != nil || !slices.Equal(notes(res.Warnings), []string{"net.too_many "}) || res.Warnings[0].Params["count"] != fmt.Sprint(maxSubnets) {
		t.Errorf("too many: %q %v", notes(res.Warnings), err)
	}
	if res, _ := Apply([]byte(own), Choice{Stack: "cloud"}, h); len(res.Warnings) != 0 || res.Content != "" {
		t.Errorf("the next file after the bound: %+v", res)
	}

	// The old form external.name names the network the host has; True is external too.
	old := "services:\n  app:\n    image: x\nnetworks:\n  front:\n    external:\n      name: shop_proxy\n  back:\n    external: True\n"
	if res, err := Apply([]byte(old), Choice{Stack: "cloud"}, host()); err != nil || !slices.Equal(notes(res.Warnings), []string{"net.missing_external network=back"}) {
		t.Errorf("old external: %q %v", notes(res.Warnings), err)
	}
}
