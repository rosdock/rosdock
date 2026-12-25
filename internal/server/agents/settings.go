package agents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/imageupd"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// Changes of settings that the UI writes into the repository (D-92, D-97, D-98): each one
// a commit and an audit entry, without reconfirmation; the settings are read again after it.

// InvalidError is a change the settings files do not allow; Msg names the key, in English.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

func invalid(err error) error {
	if err == nil {
		return nil
	}
	return &InvalidError{Msg: err.Error()}
}

// ErrMachineInUse: a machine that agents point to is not deleted (D-98).
var ErrMachineInUse = rosdockyml.ErrMachineInUse

// ErrSiteNotFound: the global file does not name the site.
var ErrSiteNotFound = errors.New("site not found")

// errUnchanged: the files already say what was asked; nothing is committed or audited.
var errUnchanged = errors.New("unchanged")

// editFiles commits new contents of settings files. read gives the current content of a
// file, or def if it does not exist. It returns errUnchanged if there is nothing to commit.
func (r *Registry) editFiles(ctx context.Context, action, actor, subject string,
	build func(ctx context.Context, read func(path string, def []byte) ([]byte, error)) (map[string][]byte, error)) error {
	ctx, cancel := detach(ctx)
	defer cancel()
	_, err := r.o.Repo.Commit(ctx, repo.Change{Action: action, Author: actor, Trigger: actor,
		Build: func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
			read := func(path string, def []byte) ([]byte, error) {
				if head == nil {
					return def, nil
				}
				b, err := head.ReadFile(ctx, path)
				if errors.Is(err, repo.ErrNotFound) {
					return def, nil
				}
				return b, err
			}
			files, err := build(ctx, read)
			if err != nil {
				return repo.Edit{}, err
			}
			if len(files) == 0 {
				// Also in a repository without a first commit, where Commit compares no tree.
				return repo.Edit{}, repo.ErrNoChange
			}
			e := repo.Edit{Subject: subject, Write: map[string]repo.File{}}
			for p, d := range files {
				e.Write[p] = repo.File{Data: d}
			}
			return e, nil
		}})
	if errors.Is(err, repo.ErrNoChange) {
		return errUnchanged
	}
	if err != nil {
		return err
	}
	r.ReloadConfig(ctx)
	return nil
}

// done records the audit entry of a change that was committed.
func (r *Registry) done(ctx context.Context, err error, code, agent, actor string, params map[string]string) error {
	if errors.Is(err, errUnchanged) {
		return nil
	}
	if err != nil {
		return err
	}
	return r.o.Audit.Record(ctx, audit.Entry{Level: audit.Info, Code: code, Agent: agent, Actor: actor, Result: audit.OK, Params: params})
}

// editGlobal changes the global file with edit.
func (r *Registry) editGlobal(ctx context.Context, action, actor, subject string, edit func([]byte) ([]byte, error)) error {
	return r.editFiles(ctx, action, actor, subject, func(_ context.Context, read func(string, []byte) ([]byte, error)) (map[string][]byte, error) {
		cur, err := read(rosdockyml.GlobalPath, rosdockyml.NewGlobalFile())
		if err != nil {
			return nil, err
		}
		next, err := edit(cur)
		if err != nil {
			return nil, err
		}
		return map[string][]byte{rosdockyml.GlobalPath: next}, nil
	})
}

// editHost changes the file of a host, an agent or the server's own host.
func (r *Registry) editHost(ctx context.Context, name, action, actor, subject string, edit func([]byte) ([]byte, error)) error {
	r.mu.Lock()
	known := r.host(name) != nil
	r.mu.Unlock()
	if !known {
		return ErrNotFound
	}
	path := rosdockyml.AgentPath(name)
	return r.editFiles(ctx, action, actor, subject, func(_ context.Context, read func(string, []byte) ([]byte, error)) (map[string][]byte, error) {
		cur, err := read(path, rosdockyml.NewAgentFile(name))
		if err != nil {
			return nil, err
		}
		next, err := edit(cur)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(next, cur) {
			// Nothing asked for: no commit, and no new file of a host that had none.
			return nil, nil
		}
		return map[string][]byte{path: next}, nil
	})
}

// SetIPPlan replaces ip_plan in the global file (D-92).
func (r *Registry) SetIPPlan(ctx context.Context, s rosdockyml.IPPlanSettings, actor string) error {
	if _, err := s.Compile(); err != nil {
		return invalid(err)
	}
	err := r.editGlobal(ctx, "set-ip-plan", actor, r.o.Msgs.Must("commit.settings.ipPlan", nil), func(cur []byte) ([]byte, error) {
		next, err := rosdockyml.SetIPPlan(cur, s)
		return next, invalid(err)
	})
	return r.done(ctx, err, audit.IPPlanChanged, "", actor, map[string]string{"purposes": fmt.Sprint(len(s.Purposes))})
}

// SetRegistries replaces registries in the global file (D-75): adding a registry needs no
// reconfirmation, because it allows only requests without credentials to public addresses.
func (r *Registry) SetRegistries(ctx context.Context, list []string, actor string) error {
	before := r.Config().Registries()
	var added, removed []string
	for _, x := range list {
		if !slices.Contains(before, x) && !slices.Contains(added, x) {
			added = append(added, x)
		}
	}
	for _, x := range before {
		if !slices.Contains(list, x) {
			removed = append(removed, x)
		}
	}
	err := r.editGlobal(ctx, "set-registries", actor, r.o.Msgs.Must("commit.settings.registries", nil), func(cur []byte) ([]byte, error) {
		next, err := rosdockyml.SetRegistries(cur, list)
		return next, invalid(err)
	})
	return r.done(ctx, err, audit.RegistriesChanged, "", actor, map[string]string{"added": listOrNone(added), "removed": listOrNone(removed)})
}

// SetUpdates replaces updates in the global file (D-129).
func (r *Registry) SetUpdates(ctx context.Context, u rosdockyml.UpdateSettings, actor string) error {
	if err := u.Check(); err != nil {
		return invalid(err)
	}
	err := r.editGlobal(ctx, "set-updates", actor, r.o.Msgs.Must("commit.settings.updates", nil), func(cur []byte) ([]byte, error) {
		next, err := rosdockyml.SetUpdates(cur, u)
		return next, invalid(err)
	})
	platform := u.Platform
	if platform == "" {
		platform = "host"
	}
	at := u.CheckAt
	if at == "" || u.CheckIntervalHours == 0 { // with the checks off the time says nothing
		at = "none"
	}
	return r.done(ctx, err, audit.UpdatesChanged, "", actor, map[string]string{"interval": fmt.Sprint(u.CheckIntervalHours), "at": at,
		"pause": fmt.Sprint(u.RequestPauseSeconds), "stale": fmt.Sprint(u.StaleAfterDays), "platform": platform})
}

// SetChangelogs replaces changelogs in the global file (D-139).
func (r *Registry) SetChangelogs(ctx context.Context, rules []imageupd.ChangelogRule, actor string) error {
	err := r.editGlobal(ctx, "set-changelogs", actor, r.o.Msgs.Must("commit.settings.changelogs", nil), func(cur []byte) ([]byte, error) {
		next, err := rosdockyml.SetChangelogs(cur, rules)
		return next, invalid(err)
	})
	return r.done(ctx, err, audit.ChangelogsChanged, "", actor, map[string]string{"rules": fmt.Sprint(len(rules))})
}

// SetUpdateCommands replaces update_commands in the global file (D-141).
func (r *Registry) SetUpdateCommands(ctx context.Context, rules []imageupd.CommandRule, actor string) error {
	err := r.editGlobal(ctx, "set-update-commands", actor, r.o.Msgs.Must("commit.settings.updateCommands", nil), func(cur []byte) ([]byte, error) {
		next, err := rosdockyml.SetUpdateCommands(cur, rules)
		return next, invalid(err)
	})
	return r.done(ctx, err, audit.UpdateCommandsChanged, "", actor, map[string]string{"rules": fmt.Sprint(len(rules))})
}

// listOrNone joins names for an audit entry; "none" for an empty list, which no registry
// can be called (it has no dot).
func listOrNone(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}

// SetGraph replaces graph in the global file (D-92).
func (r *Registry) SetGraph(ctx context.Context, g rosdockyml.GraphSettings, actor string) error {
	if err := g.Check(); err != nil {
		return invalid(err)
	}
	err := r.editGlobal(ctx, "set-graph", actor, r.o.Msgs.Must("commit.settings.graph", nil), func(cur []byte) ([]byte, error) {
		next, err := rosdockyml.SetGraph(cur, g)
		return next, invalid(err)
	})
	return r.done(ctx, err, audit.GraphChanged, "", actor, map[string]string{
		"collapse": fmt.Sprint(g.CollapseNetworksAt), "lines": fmt.Sprint(g.LinesMaxMembers)})
}

// SetIntegrations replaces integrations in the global file (D-147).
func (r *Registry) SetIntegrations(ctx context.Context, i rosdockyml.Integrations, actor string) error {
	err := r.editGlobal(ctx, "set-integrations", actor, r.o.Msgs.Must("commit.settings.integrations", nil), func(cur []byte) ([]byte, error) {
		next, err := rosdockyml.SetIntegrations(cur, i)
		return next, invalid(err)
	})
	return r.done(ctx, err, audit.IntegrationsChanged, "", actor, map[string]string{
		"sablier": strconv.FormatBool(i.Sablier), "dnsweaver": strconv.FormatBool(i.DNSWeaver)})
}

// SetDNSCheck replaces dns_check of the global file (D-162).
func (r *Registry) SetDNSCheck(ctx context.Context, d rosdockyml.DNSCheck, actor string) error {
	err := r.editGlobal(ctx, "set-dns-check", actor, r.o.Msgs.Must("commit.settings.dnsCheck", nil), func(cur []byte) ([]byte, error) {
		next, err := rosdockyml.SetDNSCheck(cur, d)
		return next, invalid(err)
	})
	return r.done(ctx, err, audit.DNSCheckChanged, "", actor, map[string]string{
		"enabled": strconv.FormatBool(d.Enabled), "minutes": strconv.Itoa(int(d.Interval / time.Minute)), "servers": strconv.Itoa(len(d.Servers)),
		"agents": strconv.FormatBool(d.Agents), "agent_findings": strconv.FormatBool(d.AgentFindings)})
}

// SetDNSAlsoFrom sets the agents that look a name up too, besides those of its site; none
// removes the name (D-186). Each agent it adds must take jobs, never the server's own host, which
// asks as the server does; one the name has already may stay, so that a list with a removed
// agent can still be saved, without it or with it.
func (r *Registry) SetDNSAlsoFrom(ctx context.Context, name string, agentNames []string, actor string) error {
	key := rosdockyml.DNSKey(name)
	var had []string
	for _, a := range r.Config().DNSCheck().AlsoFrom {
		if a.Name == key {
			had = a.Agents
		}
	}
	remote := r.Remote()
	for _, a := range agentNames {
		if !slices.Contains(remote, a) && !slices.Contains(had, a) {
			return ErrNotFound
		}
	}
	err := r.editGlobal(ctx, "set-dns-also-from", actor, r.o.Msgs.Must("commit.settings.dnsAlsoFrom", map[string]string{"name": key}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetDNSAlsoFrom(cur, key, agentNames)
			return next, invalid(err)
		})
	return r.done(ctx, err, audit.DNSAlsoFromChanged, "", actor, map[string]string{"name": key, "agents": strconv.Itoa(len(agentNames))})
}

// SetHostDNSAgent sets the switch of the lookup by the agent of a host: true, false, or nil to
// follow the global one (D-171).
func (r *Registry) SetHostDNSAgent(ctx context.Context, host string, on *bool, actor string) error {
	err := r.editHost(ctx, host, "set-host-dns-agent", actor, r.o.Msgs.Must("commit.agent.dnsAgent", map[string]string{"agent": host}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetHostDNSAgent(cur, on)
			return next, invalid(err)
		})
	state := "inherit"
	if on != nil {
		state = strconv.FormatBool(*on)
	}
	return r.done(ctx, err, audit.HostDNSAgentChanged, host, actor, map[string]string{"dns_agent": state})
}

// SetHostDNSCheck sets the switch of the DNS check of a host: true, false, or nil to follow the
// global one (D-162).
func (r *Registry) SetHostDNSCheck(ctx context.Context, host string, on *bool, actor string) error {
	err := r.editHost(ctx, host, "set-host-dns-check", actor, r.o.Msgs.Must("commit.agent.dnsCheck", map[string]string{"agent": host}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetHostDNSCheck(cur, on)
			return next, invalid(err)
		})
	state := "inherit"
	if on != nil {
		state = strconv.FormatBool(*on)
	}
	return r.done(ctx, err, audit.HostDNSCheckChanged, host, actor, map[string]string{"dns_check": state})
}

// SetHostDNSSkip sets the DNS servers of the global settings that a host leaves out (D-162).
func (r *Registry) SetHostDNSSkip(ctx context.Context, host string, skip []string, actor string) error {
	err := r.editHost(ctx, host, "set-host-dns-servers", actor, r.o.Msgs.Must("commit.agent.dnsServers", map[string]string{"agent": host}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetHostDNSSkip(cur, skip)
			return next, invalid(err)
		})
	names := "none"
	if len(skip) > 0 {
		names = strings.Join(skip, ", ")
	}
	return r.done(ctx, err, audit.HostDNSServersChanged, host, actor, map[string]string{"skip": names})
}

// SetHostDNSNames sets where the names of a host lead when a record names no target, and the
// names it names by hand (D-162).
func (r *Registry) SetHostDNSNames(ctx context.Context, host, target string, names []rosdockyml.DNSName, actor string) error {
	err := r.editHost(ctx, host, "set-host-dns-names", actor, r.o.Msgs.Must("commit.agent.dnsNames", map[string]string{"agent": host}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetHostDNSNames(cur, target, names)
			return next, invalid(err)
		})
	return r.done(ctx, err, audit.HostDNSNamesChanged, host, actor,
		map[string]string{"has_target": strconv.FormatBool(target != ""), "target": target, "names": strconv.Itoa(len(names))})
}

// SetNetworkColor sets the colour of a network for all hosts (host "") or for one host, or
// removes it with color "" (6.21, D-97).
func (r *Registry) SetNetworkColor(ctx context.Context, host, network, color, actor string) error {
	if !rosdockyml.NetworkName(network) {
		return invalid(errors.New("invalid network name"))
	}
	if color != "" {
		c, err := rosdockyml.CheckColor(color)
		if err != nil {
			return invalid(err)
		}
		color = c
	}
	params := map[string]string{"network": network, "color": color, "scope": "global"}
	key := "commit.network.color"
	if color == "" {
		key, params["color"] = "commit.network.colorReset", "auto"
	}
	msg := map[string]string{"network": network, "color": color}
	var err error
	if host == "" {
		err = r.editGlobal(ctx, "set-network-color", actor, r.o.Msgs.Must(key, msg), func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetGlobalNetworkColor(cur, network, color)
			return next, invalid(err)
		})
	} else {
		params["scope"] = "host"
		msg["network"] = host + ": " + network
		err = r.editHost(ctx, host, "set-network-color", actor, r.o.Msgs.Must(key, msg), func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetAgentNetworkColor(cur, network, color)
			return next, invalid(err)
		})
	}
	return r.done(ctx, err, audit.NetworkColorChanged, host, actor, params)
}

// SetMachine creates or changes a machine (D-98).
func (r *Registry) SetMachine(ctx context.Context, name string, m rosdockyml.MachineSettings, actor string) error {
	if err := rosdockyml.CheckMachineName(name); err != nil {
		return invalid(err)
	}
	if err := m.Check(); err != nil {
		return invalid(err)
	}
	err := r.editGlobal(ctx, "set-machine", actor, r.o.Msgs.Must("commit.machine.changed", map[string]string{"machine": name}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetMachine(cur, name, m)
			return next, invalid(err)
		})
	return r.done(ctx, err, audit.MachineChanged, "", actor, map[string]string{"machine": name, "site": m.Site})
}

// DeleteMachine deletes a machine that no agent points to (D-98).
func (r *Registry) DeleteMachine(ctx context.Context, name, actor string) error {
	cfg := r.Config()
	if _, ok := cfg.Machines[name]; !ok {
		return ErrNotFound
	}
	if len(cfg.AgentsOfMachine(name)) > 0 {
		return ErrMachineInUse
	}
	err := r.editGlobal(ctx, "delete-machine", actor, r.o.Msgs.Must("commit.machine.deleted", map[string]string{"machine": name}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.DeleteMachine(cur, name, nil)
			return next, invalid(err)
		})
	return r.done(ctx, err, audit.MachineDeleted, "", actor, map[string]string{"machine": name})
}

// SetHostMachine sets the machine of a host (6.24, D-98). The machine must exist.
func (r *Registry) SetHostMachine(ctx context.Context, host string, m rosdockyml.AgentMachine, actor string) error {
	if err := m.Check(); err != nil {
		return invalid(err)
	}
	if _, ok := r.Config().Machines[m.Name]; !ok {
		return invalid(fmt.Errorf("machine.name: there is no machine %s", m.Name))
	}
	err := r.editHost(ctx, host, "set-host-machine", actor,
		r.o.Msgs.Must("commit.agent.machine", map[string]string{"agent": host, "machine": m.Name}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetAgentMachine(cur, m)
			return next, invalid(err)
		})
	return r.done(ctx, err, audit.HostMachineChanged, host, actor, map[string]string{"machine": m.Name})
}

// ClearHostMachine removes the machine of a host.
func (r *Registry) ClearHostMachine(ctx context.Context, host, actor string) error {
	err := r.editHost(ctx, host, "clear-host-machine", actor,
		r.o.Msgs.Must("commit.agent.machineCleared", map[string]string{"agent": host}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.ClearAgentMachine(cur)
			return next, invalid(err)
		})
	return r.done(ctx, err, audit.HostMachineCleared, host, actor, map[string]string{})
}

// SetHostSite puts a host into a site, or with site "" into none (D-93): only the server
// sets it, never the agent. The site of a machine still wins over it (D-98).
func (r *Registry) SetHostSite(ctx context.Context, host, site, actor string) error {
	r.mu.Lock()
	known := r.host(host) != nil
	r.mu.Unlock()
	if !known {
		return ErrNotFound
	}
	key, params, code := "commit.agent.site", map[string]string{"site": site}, audit.HostSiteChanged
	if site == "" {
		key, params, code = "commit.agent.siteCleared", map[string]string{}, audit.HostSiteCleared
	}
	err := r.editGlobal(ctx, "set-host-site", actor, r.o.Msgs.Must(key, map[string]string{"agent": host, "site": site}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetSite(cur, site, host)
			return next, invalid(err)
		})
	return r.done(ctx, err, code, host, actor, params)
}

// SetHostAccess sets how a person gets to a host to update it (D-145), or removes it. rosdock
// itself uses none of it. The audit entry leaves out the link and the command: they could hold
// something that is not for everybody.
func (r *Registry) SetHostAccess(ctx context.Context, host string, a rosdockyml.Access, actor string) error {
	if err := a.Check(); err != nil {
		return err
	}
	err := r.editHost(ctx, host, "set-host-access", actor, r.o.Msgs.Must("commit.agent.access", map[string]string{"agent": host}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetAccess(cur, a)
			return next, invalid(err)
		})
	set := func(v string) string {
		if v == "" {
			return "no"
		}
		return "yes"
	}
	ssh := a.SSH
	if ssh == "" {
		ssh = "none"
	}
	return r.done(ctx, err, audit.HostAccessChanged, host, actor, map[string]string{"ssh": ssh, "url": set(a.URL), "command": set(a.Command)})
}

// SetHostIntegrations sets the switches of the integrations for one host (D-158): nil follows
// the global switch.
func (r *Registry) SetHostIntegrations(ctx context.Context, host string, o rosdockyml.IntegrationOverrides, actor string) error {
	err := r.editHost(ctx, host, "set-host-integrations", actor, r.o.Msgs.Must("commit.agent.integrations", map[string]string{"agent": host}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetHostIntegrations(cur, o)
			return next, invalid(err)
		})
	state := func(v *bool) string {
		if v == nil {
			return "inherit"
		}
		return strconv.FormatBool(*v)
	}
	return r.done(ctx, err, audit.HostIntegrationsChanged, host, actor, map[string]string{"sablier": state(o.Sablier), "dnsweaver": state(o.DNSWeaver)})
}

// routeParams are the audit parameters of a change of the route settings; an empty
// direction is inherited from the level above.
func routeParams(scope, site string, l rosdockyml.RouteLevel) map[string]string {
	or := func(s string) string {
		if s == "" {
			return "inherit"
		}
		return s
	}
	return map[string]string{"scope": scope, "site": site, "inbound": or(l.Internet.Inbound), "outbound": or(l.Internet.Outbound),
		"ranges": fmt.Sprint(len(l.VPNCIDRs)), "proxies": fmt.Sprint(len(l.Proxies)), "providers": fmt.Sprint(len(l.AuthProviders))}
}

// SetGlobalRoutes replaces internet, vpn_cidrs and auth_providers of the global file (D-117).
func (r *Registry) SetGlobalRoutes(ctx context.Context, l rosdockyml.RouteLevel, actor string) error {
	l, err := l.Check(rosdockyml.LevelGlobal)
	if err != nil {
		return invalid(err)
	}
	err = r.editGlobal(ctx, "set-routes", actor, r.o.Msgs.Must("commit.settings.routes", nil), func(cur []byte) ([]byte, error) {
		next, err := rosdockyml.SetGlobalRoutes(cur, l)
		return next, invalid(err)
	})
	return r.done(ctx, err, audit.RoutesChanged, "", actor, routeParams(rosdockyml.LevelGlobal, "", l))
}

// SetSiteRoutes replaces internet and vpn_cidrs of a site (D-117). A site that the global
// file does not name gives ErrSiteNotFound.
func (r *Registry) SetSiteRoutes(ctx context.Context, site string, l rosdockyml.RouteLevel, actor string) error {
	l, err := l.Check(rosdockyml.LevelSite)
	if err != nil {
		return invalid(err)
	}
	err = r.editGlobal(ctx, "set-site-routes", actor, r.o.Msgs.Must("commit.settings.routesSite", map[string]string{"site": site}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetSiteRoutes(cur, site, l)
			if errors.Is(err, rosdockyml.ErrUnknownSite) {
				return nil, ErrSiteNotFound
			}
			return next, invalid(err)
		})
	return r.done(ctx, err, audit.RoutesChanged, "", actor, routeParams(rosdockyml.LevelSite, site, l))
}

// SetHostRoutes replaces the four keys of A4.3.1 in the file of a host (D-117).
func (r *Registry) SetHostRoutes(ctx context.Context, host string, l rosdockyml.RouteLevel, actor string) error {
	l, err := l.Check(rosdockyml.LevelAgent)
	if err != nil {
		return invalid(err)
	}
	err = r.editHost(ctx, host, "set-host-routes", actor, r.o.Msgs.Must("commit.agent.routes", map[string]string{"agent": host}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetAgentRoutes(cur, l)
			return next, invalid(err)
		})
	return r.done(ctx, err, audit.RoutesChanged, host, actor, routeParams(rosdockyml.LevelAgent, "", l))
}

// thresholdParams are the audit parameters of a change of the thresholds (D-174, step 6b);
// minutes 0 is inherited from the level above.
func thresholdParams(scope, site string, m rosdockyml.MetricsSettings) map[string]string {
	set, off := m.Counts()
	minutes := "inherit"
	if m.ThresholdMinutes > 0 {
		minutes = strconv.Itoa(m.ThresholdMinutes)
	}
	return map[string]string{"scope": scope, "site": site, "minutes": minutes, "set": strconv.Itoa(set), "off": strconv.Itoa(off)}
}

// SetGlobalThresholds replaces the key metrics of the global file (D-174, step 6b).
func (r *Registry) SetGlobalThresholds(ctx context.Context, m rosdockyml.MetricsSettings, actor string) error {
	m, err := m.Check()
	if err != nil {
		return invalid(err)
	}
	err = r.editGlobal(ctx, "set-thresholds", actor, r.o.Msgs.Must("commit.settings.thresholds", nil), func(cur []byte) ([]byte, error) {
		next, err := rosdockyml.SetGlobalMetrics(cur, m)
		return next, invalid(err)
	})
	return r.done(ctx, err, audit.ThresholdsChanged, "", actor, thresholdParams(rosdockyml.LevelGlobal, "", m))
}

// SetGlobalWatch replaces the key watch of the global file (B2.2, D-187): how long the hosts
// watch the services after a deploy, and patterns of their own. A deploy takes it from then on.
func (r *Registry) SetGlobalWatch(ctx context.Context, w rosdockyml.WatchSettings, actor string) error {
	w, err := w.Check()
	if err != nil {
		return invalid(err)
	}
	err = r.editGlobal(ctx, "set-watch", actor, r.o.Msgs.Must("commit.settings.watch", nil), func(cur []byte) ([]byte, error) {
		next, err := rosdockyml.SetGlobalWatch(cur, w)
		return next, invalid(err)
	})
	seconds := "usual"
	if w.Seconds != nil {
		seconds = strconv.Itoa(*w.Seconds)
	}
	return r.done(ctx, err, audit.WatchChanged, "", actor, map[string]string{"seconds": seconds, "warn": strconv.Itoa(len(w.Warn)), "error": strconv.Itoa(len(w.Error))})
}

// SetSiteThresholds replaces the key metrics of a site (D-174, step 6b). A site that the
// global file does not name gives ErrSiteNotFound.
func (r *Registry) SetSiteThresholds(ctx context.Context, site string, m rosdockyml.MetricsSettings, actor string) error {
	m, err := m.Check()
	if err != nil {
		return invalid(err)
	}
	err = r.editGlobal(ctx, "set-site-thresholds", actor, r.o.Msgs.Must("commit.settings.thresholdsSite", map[string]string{"site": site}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetSiteMetrics(cur, site, m)
			if errors.Is(err, rosdockyml.ErrUnknownSite) {
				return nil, ErrSiteNotFound
			}
			return next, invalid(err)
		})
	return r.done(ctx, err, audit.ThresholdsChanged, "", actor, thresholdParams(rosdockyml.LevelSite, site, m))
}

// SetHostThresholds replaces the key metrics in the file of a host (D-174, step 6b).
func (r *Registry) SetHostThresholds(ctx context.Context, host string, m rosdockyml.MetricsSettings, actor string) error {
	m, err := m.Check()
	if err != nil {
		return invalid(err)
	}
	err = r.editHost(ctx, host, "set-host-thresholds", actor, r.o.Msgs.Must("commit.agent.thresholds", map[string]string{"agent": host}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.SetAgentMetrics(cur, m)
			return next, invalid(err)
		})
	return r.done(ctx, err, audit.ThresholdsChanged, host, actor, thresholdParams(rosdockyml.LevelAgent, "", m))
}

// HideFinding hides a finding in the file of a host (D-118): code at a network or container
// (kind rosdockyml.IgnoreNetwork or IgnoreContainer), with a reason. It works without a
// deployment; the findings are computed again after the settings are read.
func (r *Registry) HideFinding(ctx context.Context, host, kind, name, code, reason, actor string) error {
	if err := rosdockyml.CheckReason(reason); err != nil {
		return invalid(err)
	}
	err := r.editHost(ctx, host, "hide-finding", actor,
		r.o.Msgs.Must("commit.agent.findingHidden", map[string]string{"agent": host, "code": code, "object": name}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.Hide(cur, kind, name, code, reason)
			return next, invalid(err)
		})
	return r.done(ctx, err, audit.FindingHidden, host, actor, map[string]string{"code": code, "kind": kind, "object": name, "reason": reason})
}

// ShowFinding removes code for a network or container from the file of a host.
// rosdockyml.ErrNotHidden if the file does not hide it (a label or the global file does).
func (r *Registry) ShowFinding(ctx context.Context, host, kind, name, code, actor string) error {
	err := r.editHost(ctx, host, "show-finding", actor,
		r.o.Msgs.Must("commit.agent.findingShown", map[string]string{"agent": host, "code": code, "object": name}),
		func(cur []byte) ([]byte, error) {
			next, err := rosdockyml.Unhide(cur, kind, name, code)
			if errors.Is(err, rosdockyml.ErrNotHidden) {
				return nil, err
			}
			return next, invalid(err)
		})
	return r.done(ctx, err, audit.FindingShown, host, actor, map[string]string{"code": code, "kind": kind, "object": name})
}
