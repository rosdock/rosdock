package findings

import (
	"testing"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
)

// FuzzRules runs the rules of a host on values an agent controls (TB6): the labels
// rosdock.hostports and rosdock.ignore with their reasons, an extra_hosts entry, the ranges of
// two networks, a fixed address and a published port. The rules must not panic, every finding
// has a known code with its parameters, a parameter stays bounded, and only a reason hides.
func FuzzRules(f *testing.F) {
	f.Add("53/udp, 0.0.0.0:8080/tcp", "DNS", "port.bypass, socket.public", "wanted", "db:10.20.1.5", "10.20.1.0/24", "172.20.0.0/22", "10.20.1.5", "0.0.0.0", 8080)
	f.Add("[::]:443/tcp,,", "", "socket.mounted,,", " ", "gw:host-gateway", "fd00:dead::/64", "172.17.0.0/16", "", "::", 443)
	f.Add("x/y, 99999, :1/tcp, [::1]/udp", "\x00", ",", "", "=", "10.10.1.0/24", "10.10.0.0/16", "not an address", "203.0.113.5", 1)
	f.Add("1-2/tcp", "r", "route.open", "r", "name=[fd00::1]", "", "0.0.0.0/0", "fd00::1", "", 0)
	cfg, err := rosdockyml.FromFiles(map[string]string{
		rosdockyml.GlobalPath:     planYAML,
		rosdockyml.AgentPath("h"): "ignore:\n  containers:\n    db: {codes: [container.no-compose], reason: kept}\n",
	})
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, hostports, hostportsReason, ignore, ignoreReason, extraHost, subnetA, subnetB, fixed, hostIP string, port int) {
		// The server refuses a state with a value that is no valid UTF-8 or too long.
		for _, s := range []string{hostports, hostportsReason, ignore, ignoreReason, extraHost, subnetA, subnetB, fixed, hostIP} {
			if !utf8.ValidString(s) || len(s) > protocol.MaxLongText {
				return
			}
		}
		app := ctr("app", "app", map[string]string{
			LabelHostPorts: hostports, LabelHostPortsReason: hostportsReason,
			LabelIgnore: ignore, LabelIgnoreReason: ignoreReason,
			"traefik.enable": "true", "traefik.http.routers.app.rule": "Host(`app.example.org`)",
		}, "app_a", "app_b")
		app.ExtraHosts = []string{extraHost, extraHost + "x"}
		app.Networks[0].IPv4, app.Networks[0].FixedIPv4 = fixed+"/24", fixed
		app = socket(publish(app, hostIP, port, 80))
		db := ctr("db", "", nil, "app_a")
		db.Networks[0].IPv4 = fixed + "/24"
		hostnet := ctr("hostnet", "h", map[string]string{LabelHostPorts: hostports, LabelHostPortsReason: hostportsReason})
		hostnet.NetworkMode = "host"
		objs := &protocol.StateObjects{
			Networks:   []protocol.Network{network("app_a", "app", subnetA, true), network("app_b", "app", subnetB, false), network("traefik_proxy", "traefik", subnetB, false)},
			Containers: []protocol.Container{app, db, hostnet, ctr("traefik", "traefik", nil, "app_b", "traefik_proxy")},
		}
		objs.Containers[3].Image = "traefik:v3"
		rh := routes.Build(routes.Input{Agent: "h", Objects: objs, Config: cfg})
		for _, x := range checkCodes(t, Host(Input{Agent: "h", Objects: objs, Config: cfg, Routes: rh})) {
			for k, v := range x.Params {
				if len(v) > (maxListed+1)*(protocol.MaxLongText+2) {
					t.Errorf("%s: parameter %s has %d bytes", x.Code, k, len(v))
				}
				if !utf8.ValidString(v) {
					t.Errorf("%s: parameter %s is no longer valid UTF-8", x.Code, k)
				}
			}
			if x.Hidden != nil && (x.Hidden.Reason == "" || utf8.RuneCountInString(x.Hidden.Reason) > rosdockyml.MaxReasonRunes) {
				t.Errorf("%s hidden with reason %q", x.Code, x.Hidden.Reason)
			}
		}
	})
}
