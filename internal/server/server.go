// Package server runs rosdock-server: the database, the audit log, the login, the web UI,
// the event streams, the HTTP server, and the collector of its own host.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/dockerapi"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/netx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
	"github.com/rosdock/rosdock/internal/server/admin"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/apiv1"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/buildbase"
	"github.com/rosdock/rosdock/internal/server/commitmsg"
	"github.com/rosdock/rosdock/internal/server/dnscheck"
	"github.com/rosdock/rosdock/internal/server/events"
	"github.com/rosdock/rosdock/internal/server/findings"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/keys"
	"github.com/rosdock/rosdock/internal/server/leaks"
	"github.com/rosdock/rosdock/internal/server/metricsdb"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/routes"
	"github.com/rosdock/rosdock/internal/server/secrets"
	"github.com/rosdock/rosdock/internal/server/stacks"
	"github.com/rosdock/rosdock/internal/server/store"
	"github.com/rosdock/rosdock/internal/server/tasks"
	"github.com/rosdock/rosdock/internal/server/thresholds"
	"github.com/rosdock/rosdock/internal/server/tokens"
	"github.com/rosdock/rosdock/internal/server/ui"
	"github.com/rosdock/rosdock/internal/server/updates"
	"github.com/rosdock/rosdock/internal/version"
)

// shutdownTimeout bounds how long open requests may take after SIGTERM.
const shutdownTimeout = 10 * time.Second

// GitPath is the git program in the server image.
const GitPath = "/usr/bin/git"

// SopsPath is the sops program in the server image.
const SopsPath = "/usr/local/bin/sops"

// GitleaksPath is the gitleaks program in the server image (D-132, D-161).
const GitleaksPath = "/usr/local/bin/gitleaks"

// Assets are the files the server needs from its build.
type Assets struct {
	UI      fs.FS  // the built web UI
	Locales fs.FS  // the translation files, also for commit messages (prompt 6.2)
	GitPath string // the git program; "" is GitPath
	// SopsPath is the sops program; "" is SopsPath.
	SopsPath string
	// GitleaksPath is the gitleaks program; "" is GitleaksPath.
	GitleaksPath string
	// Hide hides values in the log, such as a key that rosdock creates while it runs.
	Hide func(values ...string)
}

// parts are the pieces of the server, built by setup.
type parts struct {
	db           *store.DB
	data         *safefs.Dir       // ROSDOCK_CORE_DATA_DIR, for the logs of jobs and the deploys of the own host
	docker       *dockerapi.Client // of the server's own host (ROSDOCK_CORE_HOST_NAME)
	audit        *audit.Log
	auth         *auth.Auth
	hub          *events.Hub
	nav          *nav
	key          *protocol.PrivateKey
	repo         *repo.Repo
	secrets      *secrets.Service
	leaks        *leaks.Watch
	stackCache   *stacks.Cache // the files of the stacks in the repository, per commit and host
	bases        *buildbase.Watch
	scanner      *leaks.Scanner
	agents       *agents.Registry
	metrics      *metricsdb.Store
	tokens       *tokens.Service
	routeCache   *routes.Cache
	dns          *dnscheck.Service
	thresholds   *thresholds.Service
	findings     *findings.Service
	updates      *updates.Service
	tasks        *tasks.Service
	routes       []httpserver.Route
	handler      http.Handler
	agentHandler http.Handler // the agent port (D-28); nil if it is off
}

// close stops what setup started.
func (p *parts) close() {
	if p.agents != nil {
		p.agents.Close()
	}
	if p.docker != nil {
		_ = p.docker.Close()
	}
	if p.data != nil {
		_ = p.data.Close()
	}
	_ = p.db.Close()
}

// setup opens the database, the key and the repository, and builds the login, the UI, the
// agents and the routes. Errors are logged here. The caller calls p.close.
func setup(ctx context.Context, cfg *config.Config, log *slog.Logger, as Assets) (*parts, error) {
	p := &parts{}
	var err error
	dataDir := cfg.String(config.CoreDataDir)
	p.db, err = store.Open(ctx, dataDir, log)
	if err != nil {
		log.Error("cannot open the database; check ROSDOCK_CORE_DATA_DIR and its owner and mode", logx.KeyArea, "db", "err", err)
		return nil, err
	}
	fail := func(err error) (*parts, error) {
		p.close()
		return nil, err
	}
	p.audit = audit.New(p.db, log)
	// The server collects its own host like an agent (architecture 3).
	p.docker, err = dockerapi.New(cfg.String(config.DockerHostURL))
	if err != nil {
		log.Error("cannot set up the Docker client; check ROSDOCK_DOCKER_HOST_URL", logx.KeyArea, "docker", "err", err)
		return fail(err)
	}
	var created bool
	p.key, created, err = keys.Load(dataDir)
	if err != nil {
		log.Error("cannot use the server key; check keys/server.key in the data directory", logx.KeyArea, "keys", "err", err)
		return fail(err)
	}
	if created {
		log.Info("server key created; until stage B3 the file in the data directory is its only copy: back up the data directory",
			logx.KeyArea, "keys", "fingerprint", p.key.Public().Fingerprint().String())
	}
	if as.GitPath == "" {
		as.GitPath = GitPath
	}
	msgs, err := commitmsg.Load(as.Locales, cfg.String(config.RepoCommitLanguage))
	if err != nil {
		log.Error("cannot load the commit messages; check ROSDOCK_REPO_COMMIT_LANGUAGE", logx.KeyArea, "repo", "err", err)
		return fail(err)
	}
	zone := serverZone(os.Getenv("TZ"), log)
	// zone is a checked IANA name or UTC (serverZone), so this only fails without tzdata.
	loc, lerr := time.LoadLocation(zone)
	if lerr != nil {
		log.Warn("the time zone cannot be loaded; tasks and the time of day of the update checks count in UTC", logx.KeyArea, "config", "err", lerr)
		loc = time.UTC
	}
	p.auth, err = auth.New(ctx, auth.Options{
		Config: cfg, DB: p.db, Audit: p.audit, Log: log,
		Version: version.Version, Commit: version.Commit,
		Debug: cfg.String(config.LogLevel) == "debug",
		Zones: auth.Zones{Mode: cfg.String(config.UIDefaultTimezoneMode), Server: zone},
	})
	if err != nil {
		log.Error("cannot load the login settings; check the data directory", logx.KeyArea, "auth", "err", err)
		return fail(err)
	}
	shell, err := ui.New(as.UI, cfg.String(config.UIDefaultLanguage))
	if err != nil {
		log.Error("cannot serve the web UI; check ROSDOCK_UI_DEFAULT_LANGUAGE or rebuild the image", logx.KeyArea, "ui", "err", err)
		return fail(err)
	}
	p.nav = newNav(p.audit, log)
	p.hub = events.New(events.Options{
		Log: log, Version: version.Version, Commit: version.Commit,
		Session: auth.SessionKey, Alive: p.auth.Alive,
		Snapshots: map[string]func(context.Context) (any, error){events.TopicNav: p.nav.snapshot},
	})
	p.nav.hub = p.hub
	// The findings are computed after every state and change of the settings (D-120); the
	// inputs are read only when they are computed, in Run, after setup.
	p.findings, err = findings.NewService(ctx, findings.ServiceOptions{DB: p.db, Log: log,
		Input: func(name string) (findings.Input, bool) {
			hs, err := p.agents.Host(name)
			if err != nil {
				return findings.Input{}, false
			}
			cfg := p.agents.Config()
			p.leaks.Update(cfg.Commit)
			in := findings.Input{Agent: name, ClockSkew: time.Duration(hs.Info.ClockSkew) * time.Second, Objects: hs.Objects,
				Config: cfg, Routes: p.routeCache.Get(name, hs.Objects, cfg), Stacks: hs.Stacks.Scan,
				Leaks: leaks.Of(p.leaks.Leaks(), name), DNS: p.dns.Of(name), Over: p.thresholds.Of(name)}
			if len(cfg.FileSettingStacks(name)) > 0 { // read only when a file names files
				if repo, err := p.stackCache.Get(context.Background(), cfg.Commit, name); err == nil {
					in.RepoFiles = repo.Files
				}
			}
			return in, true
		},
		Outside: func() []leaks.Leak {
			p.leaks.Update(p.agents.Config().Commit)
			hosts := map[string]bool{}
			for _, h := range p.agents.Hosts() {
				hosts[h.Info.Name] = true
			}
			var out []leaks.Leak
			for _, l := range p.leaks.Leaks() {
				if top, _, ok := strings.Cut(l.Path, "/"); !ok || !hosts[top] {
					out = append(out, l)
				}
			}
			return out
		},
		Hosts: func() []string {
			hosts := p.agents.Hosts()
			out := make([]string, 0, len(hosts))
			for _, h := range hosts {
				out = append(out, h.Info.Name)
			}
			return out
		},
		Config: func() *rosdockyml.Config { return p.agents.Config() },
		OnChange: func(name string) {
			p.hub.Publish(events.TopicFindings, "findings", map[string]string{"name": name})
			p.nav.changed()
		},
	})
	if err != nil {
		log.Error("cannot load the findings; check the data directory", logx.KeyArea, "findings", "err", err)
		return fail(err)
	}
	p.nav.findings = func() int {
		n := 0
		for _, c := range p.findings.Counts() {
			n += c.Errors
		}
		return n
	}
	// The base images of what the hosts build, from the repository (D-130).
	p.bases = buildbase.NewWatch(buildbase.Options{Log: log,
		Read: func(ctx context.Context, commit string, match func(string) bool, size int64) (map[string][]byte, error) {
			files, _, err := p.repo.At(commit).ReadFilesUpTo(ctx, match, size)
			return files, err
		},
		OnChange: func() {
			p.hub.Publish(events.TopicUpdates, "updates", map[string]string{})
			p.nav.changed()
		},
	})
	// The image updates (D-129): checked in Run, after setup; the hosts are read lazily.
	p.updates, err = updates.New(ctx, updates.Options{DB: p.db, Log: log, Zone: loc,
		Hosts: func() []updates.HostImages {
			hosts := p.agents.Hosts()
			out := make([]updates.HostImages, 0, len(hosts))
			for _, hs := range hosts {
				out = append(out, api.HostImages(hs))
			}
			return out
		},
		Config: func() *rosdockyml.Config { return p.agents.Config() },
		Bases: func(host, dir string, c protocol.Container) (buildbase.Base, bool) {
			p.bases.Update(p.agents.Config().Commit)
			return p.bases.Of(host, dir, c)
		},
		OnChange: func() {
			p.hub.Publish(events.TopicUpdates, "updates", map[string]string{})
			p.nav.changed()
		},
	})
	if err != nil {
		log.Error("cannot load the image update checks; check the data directory", logx.KeyArea, "update", "err", err)
		return fail(err)
	}
	p.nav.updates = func() int {
		cfg, n := p.agents.Config(), 0
		for _, hs := range p.agents.Hosts() {
			c := updates.Count(p.updates.Statuses(api.HostImages(hs), cfg))
			n += c.Update + c.Moved
		}
		return n
	}
	p.auth.OnLogout(p.hub.EndSession)
	p.audit.Subscribe(func(e audit.Entry) {
		p.hub.Publish(events.TopicAudit, "audit", e)
		if e.Level == audit.Error || strings.HasPrefix(e.Code, "agent.") || strings.HasPrefix(e.Code, "trust.") {
			p.nav.changed()
		}
	})

	// The server addresses for invites; without a list, the UI address (architecture 5.15).
	urls := cfg.URLs(config.AgentServerURLs)
	if len(urls) == 0 {
		urls = []string{httpserver.Origin(cfg.String(config.HTTPUIURL))}
	}
	if err := p.setupRepo(ctx, cfg, log, as, msgs, urls); err != nil {
		return fail(err)
	}
	p.tokens = tokens.New(p.db, p.audit, log, cfg.Prefixes(config.HTTPTrustedProxyCIDRs))
	secretsAPI := &api.Secrets{Svc: p.secrets, Log: log}
	agentsAPI := &api.Agents{Reg: p.agents, Repo: p.repo, Log: log, URLs: urls}
	tokensAPI := &api.Tokens{Svc: p.tokens, Log: log}
	// Proxy files and stacks are read from the commit the settings came from (D-116).
	readRepo := func(ctx context.Context, commit string, match func(string) bool) (map[string][]byte, error) {
		files, _, err := p.repo.At(commit).ReadFiles(ctx, match)
		return files, err
	}
	p.routeCache = routes.NewCache(readRepo, log)
	var dnsRoots []byte
	if cfg.IsSet(config.NetDNSCheckCAFile) {
		if dnsRoots, err = readCAFile(cfg.String(config.NetDNSCheckCAFile)); err != nil {
			log.Error("cannot read the CA file of the DNS check; check ROSDOCK_NET_DNS_CHECK_CA_FILE", logx.KeyArea, "dns", "err", err)
			return fail(err)
		}
	}
	p.dns = dnscheck.New(dnscheck.Options{Log: log, Query: dnscheck.Querier(dnsRoots),
		Settings: func() rosdockyml.DNSCheck { return p.agents.Config().DNSCheck() },
		Jobs:     p.dnsJobs,
		// The agents whose own system looks the names up too (D-171): never the own host, which
		// asks as the server does.
		Views: func() []string {
			cfg := p.agents.Config()
			return slices.DeleteFunc(p.agents.Remote(), func(a string) bool { return !cfg.DNSAgentFor(a) })
		},
		Lookup: p.agents.DNSLookup,
		// An agent looks up the names of the hosts of its site (D-186).
		Sites: func() map[string]string { return p.agents.Config().SiteOf },
		OnChange: func(agents []string) {
			for _, a := range agents {
				p.findings.Changed(a)
				// The page of a container shows the results with its routes.
				p.hub.Publish(events.TopicHosts, "host", map[string]string{"name": a})
			}
		}})
	hostsAPI := api.NewHosts(p.agents, p.routeCache, log)
	hostsAPI.Findings = p.findings
	hostsAPI.Updates = p.updates
	hostsAPI.DNS = p.dns
	hostsAPI.MetricsDB = p.metrics
	viewAPI := &api.View{Reg: p.agents, RouteCache: p.routeCache, Findings: p.findings, Updates: p.updates, DNS: p.dns, Log: log,
		DNSNames: func(host string) []dnscheck.Job { return p.hostDNSJobs(host, p.agents.Config()) }}
	stackCache := stacks.NewCache(readRepo)
	stackCache.Env = p.secrets.EnvValues
	p.stackCache = stackCache
	stacksAPI := &api.StacksAPI{View: viewAPI, Cache: stackCache, EnvMode: p.secrets.EnvMode}
	jobsAPI := &api.JobsAPI{View: viewAPI}
	p.tasks = tasks.New(tasks.Options{Repo: p.repo, Audit: p.audit, Msgs: msgs, Zone: loc, Log: log})
	viewAPI.Tasks = p.tasks
	tasksAPI := &api.TasksAPI{Svc: p.tasks, Reg: p.agents, Findings: p.findings, Stacks: stackCache, Log: log}
	updatesAPI := &api.Updates{Svc: p.updates, Reg: p.agents, View: viewAPI, Log: log}
	findingsAPI := &api.Findings{Svc: p.findings, Reg: p.agents, Log: log}
	exportAPI := &api.ExportAPI{Tasks: p.tasks, Reg: p.agents, RouteCache: p.routeCache, Findings: p.findings, Updates: p.updates, Audit: p.audit, Log: log}
	v1 := &apiv1.API{Reg: p.agents, Log: log}
	agentRoutes := []httpserver.Route{
		{Method: http.MethodGet, Path: "/agent/v1/server-key", Class: httpserver.Public, Handler: p.agents.ServeServerKey},
		{Method: http.MethodPost, Path: "/agent/v1/enroll", Class: httpserver.Agent, Handler: p.agents.ServeEnroll},
		{Method: http.MethodPost, Path: "/agent/v1/poll", Class: httpserver.Agent, Handler: p.agents.ServePoll},
		{Method: http.MethodPost, Path: "/agent/v1/state", Class: httpserver.Agent, Handler: p.agents.ServeState},
		{Method: http.MethodPost, Path: "/agent/v1/metrics", Class: httpserver.Agent, Handler: p.agents.ServeMetrics},
		{Method: http.MethodPost, Path: "/agent/v1/jobs/result", Class: httpserver.Agent, Handler: p.agents.ServeJobResult},
		{Method: http.MethodPost, Path: "/agent/v1/jobs/payload", Class: httpserver.Agent, Handler: p.agents.ServeJobPayload},
		{Method: http.MethodPost, Path: "/agent/v1/jobs/log", Class: httpserver.Agent, Handler: p.agents.ServeJobLog},
	}
	p.routes = append([]httpserver.Route{
		{Method: http.MethodGet, Path: "/healthz", Class: httpserver.Public, Handler: httpserver.Healthz},
		{Method: http.MethodGet, Path: "/api/events", Class: httpserver.Session, Handler: p.hub.ServeHTTP},
		{Method: http.MethodGet, Path: "/api/audit", Class: httpserver.Session, Handler: api.Audit(p.audit, log)},
		{Method: http.MethodGet, Path: "/api/settings", Class: httpserver.Session, Handler: api.Settings(cfg)},
		{Method: http.MethodGet, Path: "/api/agents", Class: httpserver.Session, Handler: agentsAPI.List},
		{Method: http.MethodPost, Path: "/api/agents", Class: httpserver.Session, Handler: agentsAPI.Create},
		{Method: http.MethodGet, Path: "/api/agents/{agent}", Class: httpserver.Session, Handler: agentsAPI.Get},
		{Method: http.MethodPost, Path: "/api/confirm/agents/{agent}/replace", Class: httpserver.Confirm, Handler: agentsAPI.Replace},
		{Method: http.MethodPost, Path: "/api/confirm/agents/{agent}/revoke", Class: httpserver.Confirm, Handler: agentsAPI.Revoke},
		{Method: http.MethodPut, Path: "/api/agents/{agent}/mute", Class: httpserver.Session, Handler: agentsAPI.Mute},
		{Method: http.MethodDelete, Path: "/api/agents/{agent}/mute", Class: httpserver.Session, Handler: agentsAPI.Unmute},
		{Method: http.MethodPost, Path: "/api/agents/{agent}/security-warning/acknowledge", Class: httpserver.Session, Handler: agentsAPI.AcknowledgeWarning},
		{Method: http.MethodGet, Path: "/api/trust/pending", Class: httpserver.Session, Handler: agentsAPI.Trust},
		{Method: http.MethodGet, Path: "/api/hosts", Class: httpserver.Session, Handler: hostsAPI.List},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}", Class: httpserver.Session, Handler: hostsAPI.Get},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/containers", Class: httpserver.Session, Handler: hostsAPI.Containers},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/containers/{container}", Class: httpserver.Session, Handler: hostsAPI.Container},
		{Method: http.MethodPost, Path: "/api/hosts/{agent}/containers/{container}/reveal", Class: httpserver.Session, Handler: hostsAPI.Reveal},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/containers/{container}/history", Class: httpserver.Session, Handler: hostsAPI.History},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/containers/{container}/metrics", Class: httpserver.Session, Handler: hostsAPI.ContainerMetrics},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/metrics", Class: httpserver.Session, Handler: hostsAPI.Metrics},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/volumes", Class: httpserver.Session, Handler: hostsAPI.Volumes},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/images", Class: httpserver.Session, Handler: hostsAPI.Images},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/networks", Class: httpserver.Session, Handler: hostsAPI.Networks},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/graph", Class: httpserver.Session, Handler: viewAPI.Graph},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/stacks", Class: httpserver.Session, Handler: stacksAPI.List},
		{Method: http.MethodPost, Path: "/api/hosts/{agent}/stacks/scan", Class: httpserver.Session, Handler: stacksAPI.Scan},
		{Method: http.MethodGet, Path: "/api/stacks/{agent}/{stack}", Class: httpserver.Session, Handler: stacksAPI.Get},
		{Method: http.MethodPost, Path: "/api/stacks/{agent}/{stack}/adopt", Class: httpserver.Session, Handler: stacksAPI.Adopt},
		{Method: http.MethodPost, Path: "/api/stacks/{agent}/{stack}/compose-files", Class: httpserver.Session, Handler: stacksAPI.ComposeFiles},
		{Method: http.MethodGet, Path: "/api/stacks/{agent}/{stack}/secret", Class: httpserver.Session, Handler: stacksAPI.MoveOffer},
		{Method: http.MethodPost, Path: "/api/stacks/{agent}/{stack}/secret", Class: httpserver.Session, Handler: stacksAPI.Move},
		{Method: http.MethodGet, Path: "/api/stacks/{agent}/{stack}/files", Class: httpserver.Session, Handler: stacksAPI.Files},
		{Method: http.MethodGet, Path: "/api/stacks/{agent}/{stack}/files/{path...}", Class: httpserver.Session, Handler: stacksAPI.File},
		{Method: http.MethodPut, Path: "/api/stacks/{agent}/{stack}/files", Class: httpserver.Session, Handler: stacksAPI.Save},
		{Method: http.MethodPost, Path: "/api/stacks/{agent}/{stack}/files/restore", Class: httpserver.Session, Handler: stacksAPI.Restore},
		{Method: http.MethodGet, Path: "/api/stacks/{agent}/{stack}/history", Class: httpserver.Session, Handler: stacksAPI.History},
		{Method: http.MethodGet, Path: "/api/stacks/{agent}/{stack}/taken", Class: httpserver.Session, Handler: stacksAPI.Taken},
		{Method: http.MethodPost, Path: "/api/stacks/{agent}/{stack}/create", Class: httpserver.Session, Handler: stacksAPI.Create},
		{Method: http.MethodPost, Path: "/api/stacks/{agent}/{stack}/plan", Class: httpserver.Session, Handler: stacksAPI.Plan},
		{Method: http.MethodGet, Path: "/api/templates", Class: httpserver.Session, Handler: stacksAPI.Templates},
		{Method: http.MethodGet, Path: "/api/templates/{name}/files", Class: httpserver.Session, Handler: stacksAPI.TemplateFiles},
		{Method: http.MethodGet, Path: "/api/templates/{name}/files/{path...}", Class: httpserver.Session, Handler: stacksAPI.TemplateFile},
		{Method: http.MethodGet, Path: "/api/stacks/{agent}/{stack}/commits/{sha}", Class: httpserver.Session, Handler: stacksAPI.Commit},
		{Method: http.MethodPost, Path: "/api/stacks/{agent}/{stack}/deploy/preview", Class: httpserver.Session, Handler: stacksAPI.Preview},
		{Method: http.MethodPost, Path: "/api/stacks/{agent}/{stack}/compare", Class: httpserver.Session, Handler: stacksAPI.Compare},
		{Method: http.MethodGet, Path: "/api/stacks/{agent}/{stack}/last-deploy", Class: httpserver.Session, Handler: stacksAPI.LastWatch},
		{Method: http.MethodPost, Path: "/api/stacks/{agent}/{stack}/deploy", Class: httpserver.Session, Handler: stacksAPI.Deploy},
		{Method: http.MethodPost, Path: "/api/confirm/stacks/{agent}/{stack}/deploy", Class: httpserver.Confirm, Handler: stacksAPI.DeployConfirmed},
		{Method: http.MethodGet, Path: "/api/stacks/{agent}/{stack}/remove/preview", Class: httpserver.Session, Handler: stacksAPI.RemovePreview},
		{Method: http.MethodPost, Path: "/api/confirm/stacks/{agent}/{stack}/remove", Class: httpserver.Confirm, Handler: stacksAPI.RemoveConfirmed},
		{Method: http.MethodGet, Path: "/api/archive", Class: httpserver.Session, Handler: stacksAPI.Archive},
		{Method: http.MethodGet, Path: "/api/archive/{agent}/{name}/files", Class: httpserver.Session, Handler: stacksAPI.ArchiveFiles},
		{Method: http.MethodPut, Path: "/api/archive/{agent}/{name}/files", Class: httpserver.Session, Handler: stacksAPI.ArchiveSave},
		{Method: http.MethodPost, Path: "/api/archive/{agent}/{name}/files/restore", Class: httpserver.Session, Handler: stacksAPI.ArchiveRestore},
		{Method: http.MethodPost, Path: "/api/archive/{agent}/{name}/unarchive", Class: httpserver.Session, Handler: stacksAPI.Unarchive},
		{Method: http.MethodGet, Path: "/api/archive/{agent}/{name}/files/{path...}", Class: httpserver.Session, Handler: stacksAPI.ArchiveFile},
		{Method: http.MethodPost, Path: "/api/confirm/archive/{agent}/{name}/delete", Class: httpserver.Confirm, Handler: stacksAPI.ArchiveDeleteConfirmed},
		{Method: http.MethodGet, Path: "/api/jobs/{id}", Class: httpserver.Session, Handler: jobsAPI.Get},
		{Method: http.MethodGet, Path: "/api/jobs/{id}/log", Class: httpserver.Session, Handler: jobsAPI.Log},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/ip-plan", Class: httpserver.Session, Handler: viewAPI.IPPlan},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/proxy-defaults", Class: httpserver.Session, Handler: stacksAPI.ProxyDefaults},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/routes", Class: httpserver.Session, Handler: viewAPI.Routes},
		{Method: http.MethodPut, Path: "/api/hosts/{agent}/machine", Class: httpserver.Session, Handler: viewAPI.PutHostMachine},
		{Method: http.MethodDelete, Path: "/api/hosts/{agent}/machine", Class: httpserver.Session, Handler: viewAPI.DeleteHostMachine},
		{Method: http.MethodPut, Path: "/api/hosts/{agent}/site", Class: httpserver.Session, Handler: viewAPI.PutHostSite},
		{Method: http.MethodDelete, Path: "/api/hosts/{agent}/site", Class: httpserver.Session, Handler: viewAPI.DeleteHostSite},
		{Method: http.MethodGet, Path: "/api/overview", Class: httpserver.Session, Handler: viewAPI.Overview},
		{Method: http.MethodGet, Path: "/api/search", Class: httpserver.Session, Handler: viewAPI.Search},
		{Method: http.MethodGet, Path: "/api/domains", Class: httpserver.Session, Handler: viewAPI.Domains},
		{Method: http.MethodPut, Path: "/api/domains/also-from", Class: httpserver.Session, Handler: viewAPI.PutDomainAlsoFrom},
		{Method: http.MethodGet, Path: "/api/sites", Class: httpserver.Session, Handler: viewAPI.Sites},
		{Method: http.MethodGet, Path: "/api/sites/{site}", Class: httpserver.Session, Handler: viewAPI.Site},
		{Method: http.MethodPut, Path: "/api/hosts/{agent}/access", Class: httpserver.Session, Handler: viewAPI.PutHostAccess},
		{Method: http.MethodPut, Path: "/api/hosts/{agent}/integrations", Class: httpserver.Session, Handler: viewAPI.PutHostIntegrations},
		{Method: http.MethodPut, Path: "/api/hosts/{agent}/dns-check", Class: httpserver.Session, Handler: viewAPI.PutHostDNSCheck},
		{Method: http.MethodPut, Path: "/api/hosts/{agent}/dns-check/skip", Class: httpserver.Session, Handler: viewAPI.PutHostDNSSkip},
		{Method: http.MethodPut, Path: "/api/hosts/{agent}/dns-check/agent", Class: httpserver.Session, Handler: viewAPI.PutHostDNSAgent},
		{Method: http.MethodPut, Path: "/api/hosts/{agent}/dns-check/names", Class: httpserver.Session, Handler: viewAPI.PutHostDNSNames},
		{Method: http.MethodGet, Path: "/api/machines", Class: httpserver.Session, Handler: viewAPI.Machines},
		{Method: http.MethodGet, Path: "/api/machines/{machine}", Class: httpserver.Session, Handler: viewAPI.Machine},
		{Method: http.MethodPut, Path: "/api/machines/{machine}", Class: httpserver.Session, Handler: viewAPI.PutMachine},
		{Method: http.MethodDelete, Path: "/api/machines/{machine}", Class: httpserver.Session, Handler: viewAPI.DeleteMachine},
		{Method: http.MethodPut, Path: "/api/networks/colors", Class: httpserver.Session, Handler: viewAPI.PutNetworkColor},
		{Method: http.MethodGet, Path: "/api/settings/ip-plan", Class: httpserver.Session, Handler: viewAPI.GetViewSettings},
		{Method: http.MethodPut, Path: "/api/settings/ip-plan", Class: httpserver.Session, Handler: viewAPI.PutIPPlan},
		{Method: http.MethodGet, Path: "/api/settings/graph", Class: httpserver.Session, Handler: viewAPI.GetViewSettings},
		{Method: http.MethodPut, Path: "/api/settings/graph", Class: httpserver.Session, Handler: viewAPI.PutGraph},
		{Method: http.MethodGet, Path: "/api/settings/integrations", Class: httpserver.Session, Handler: viewAPI.GetIntegrations},
		{Method: http.MethodPut, Path: "/api/settings/integrations", Class: httpserver.Session, Handler: viewAPI.PutIntegrations},
		{Method: http.MethodGet, Path: "/api/settings/dns-check", Class: httpserver.Session, Handler: viewAPI.GetDNSCheck},
		{Method: http.MethodPut, Path: "/api/settings/dns-check", Class: httpserver.Session, Handler: viewAPI.PutDNSCheck},
		{Method: http.MethodPost, Path: "/api/settings/dns-check/now", Class: httpserver.Session, Handler: viewAPI.PostDNSCheckNow},
		{Method: http.MethodPost, Path: "/api/settings/dns-check/test", Class: httpserver.Session, Handler: viewAPI.PostDNSCheckTest},
		{Method: http.MethodGet, Path: "/api/settings/routes", Class: httpserver.Session, Handler: viewAPI.GetRouteSettings},
		{Method: http.MethodPut, Path: "/api/settings/routes", Class: httpserver.Session, Handler: viewAPI.PutRouteSettings},
		{Method: http.MethodPut, Path: "/api/sites/{site}/route-settings", Class: httpserver.Session, Handler: viewAPI.PutSiteRouteSettings},
		{Method: http.MethodPut, Path: "/api/hosts/{agent}/route-settings", Class: httpserver.Session, Handler: viewAPI.PutHostRouteSettings},
		{Method: http.MethodGet, Path: "/api/settings/thresholds", Class: httpserver.Session, Handler: viewAPI.GetThresholdSettings},
		{Method: http.MethodPut, Path: "/api/settings/thresholds", Class: httpserver.Session, Handler: viewAPI.PutThresholdSettings},
		{Method: http.MethodGet, Path: "/api/settings/watch", Class: httpserver.Session, Handler: viewAPI.GetWatchSettings},
		{Method: http.MethodPut, Path: "/api/settings/watch", Class: httpserver.Session, Handler: viewAPI.PutWatchSettings},
		{Method: http.MethodPut, Path: "/api/sites/{site}/thresholds", Class: httpserver.Session, Handler: viewAPI.PutSiteThresholds},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/thresholds", Class: httpserver.Session, Handler: viewAPI.GetHostThresholds},
		{Method: http.MethodPut, Path: "/api/hosts/{agent}/thresholds", Class: httpserver.Session, Handler: viewAPI.PutHostThresholds},
		{Method: http.MethodGet, Path: "/api/updates", Class: httpserver.Session, Handler: updatesAPI.List},
		{Method: http.MethodPost, Path: "/api/updates/check", Class: httpserver.Session, Handler: updatesAPI.Check},
		{Method: http.MethodPost, Path: "/api/updates/check/refs", Class: httpserver.Session, Handler: updatesAPI.CheckRefs},
		{Method: http.MethodGet, Path: "/api/images", Class: httpserver.Session, Handler: updatesAPI.Images},
		{Method: http.MethodGet, Path: "/api/settings/updates", Class: httpserver.Session, Handler: updatesAPI.Settings},
		{Method: http.MethodPut, Path: "/api/settings/updates", Class: httpserver.Session, Handler: updatesAPI.PutSettings},
		{Method: http.MethodPut, Path: "/api/settings/registries", Class: httpserver.Session, Handler: updatesAPI.PutRegistries},
		{Method: http.MethodPut, Path: "/api/settings/changelogs", Class: httpserver.Session, Handler: updatesAPI.PutChangelogs},
		{Method: http.MethodPut, Path: "/api/settings/update-commands", Class: httpserver.Session, Handler: updatesAPI.PutUpdateCommands},
		{Method: http.MethodGet, Path: "/api/tasks", Class: httpserver.Session, Handler: tasksAPI.List},
		{Method: http.MethodPost, Path: "/api/tasks", Class: httpserver.Session, Handler: tasksAPI.Create},
		{Method: http.MethodGet, Path: "/api/tasks/{id}", Class: httpserver.Session, Handler: tasksAPI.Get},
		{Method: http.MethodPut, Path: "/api/tasks/{id}", Class: httpserver.Session, Handler: tasksAPI.Update},
		{Method: http.MethodPost, Path: "/api/tasks/{id}/done", Class: httpserver.Session, Handler: tasksAPI.Done},
		{Method: http.MethodPost, Path: "/api/tasks/{id}/next", Class: httpserver.Session, Handler: tasksAPI.Next},
		{Method: http.MethodPost, Path: "/api/tasks/{id}/check", Class: httpserver.Session, Handler: tasksAPI.Check},
		{Method: http.MethodPost, Path: "/api/tasks/{id}/delete", Class: httpserver.Session, Handler: tasksAPI.Delete},
		{Method: http.MethodGet, Path: "/api/findings", Class: httpserver.Session, Handler: findingsAPI.List},
		{Method: http.MethodGet, Path: "/api/hosts/{agent}/findings", Class: httpserver.Session, Handler: findingsAPI.Host},
		{Method: http.MethodPost, Path: "/api/hosts/{agent}/findings/hide", Class: httpserver.Session, Handler: findingsAPI.Hide},
		{Method: http.MethodPost, Path: "/api/hosts/{agent}/findings/show", Class: httpserver.Session, Handler: findingsAPI.Show},
		{Method: http.MethodPost, Path: "/api/export", Class: httpserver.Session, Handler: exportAPI.Export},
		{Method: http.MethodPost, Path: "/api/confirm/trust/{id}/accept", Class: httpserver.Confirm, Handler: agentsAPI.Accept},
		{Method: http.MethodPost, Path: "/api/confirm/trust/{id}/reject", Class: httpserver.Confirm, Handler: agentsAPI.Reject},
		{Method: http.MethodPost, Path: "/api/trust/imported/acknowledge", Class: httpserver.Session, Handler: agentsAPI.AcknowledgeImport},
		{Method: http.MethodGet, Path: "/api/secrets", Class: httpserver.Session, Handler: secretsAPI.Get},
		{Method: http.MethodPost, Path: "/api/confirm/secrets/key", Class: httpserver.Confirm, Handler: secretsAPI.CreateKey},
		{Method: http.MethodPost, Path: "/api/confirm/secrets/key-backed-up", Class: httpserver.Confirm, Handler: secretsAPI.KeyBackedUp},
		{Method: http.MethodPost, Path: "/api/confirm/secrets/recipients", Class: httpserver.Confirm, Handler: secretsAPI.AddRecipient},
		{Method: http.MethodDelete, Path: "/api/confirm/secrets/recipients/{id}", Class: httpserver.Confirm, Handler: secretsAPI.RemoveRecipient},
		{Method: http.MethodPost, Path: "/api/confirm/secrets/recipients/review", Class: httpserver.Confirm, Handler: secretsAPI.Review},
		{Method: http.MethodPost, Path: "/api/secrets/encrypt", Class: httpserver.Session, Handler: secretsAPI.Encrypt},
		{Method: http.MethodGet, Path: "/api/repo/status", Class: httpserver.Session, Handler: agentsAPI.RepoStatus},
		{Method: http.MethodPost, Path: "/api/repo/fetch", Class: httpserver.Session, Handler: agentsAPI.Fetch},
		{Method: http.MethodGet, Path: "/api/tokens", Class: httpserver.Session, Handler: tokensAPI.List},
		{Method: http.MethodPost, Path: "/api/confirm/tokens", Class: httpserver.Confirm, Handler: tokensAPI.Create},
		{Method: http.MethodDelete, Path: "/api/tokens/{id}", Class: httpserver.Session, Handler: tokensAPI.Revoke},
	}, p.auth.Routes()...)
	p.routes = append(p.routes, agentRoutes...)
	p.routes = append(p.routes, v1.Routes()...)
	p.handler, err = httpserver.NewHandler(p.routes, httpserver.Options{
		UIURL:  cfg.String(config.HTTPUIURL),
		Guard:  p.auth,
		Tokens: p.tokens,
		Gate:   p.auth.Gate,
		UI:     shell,
	})
	if err != nil {
		log.Error("routes are invalid; this is a bug in rosdock, please report it", logx.KeyArea, "http", "err", err)
		return fail(err)
	}
	if cfg.Int(config.HTTPAgentPort) != 0 {
		if p.agentHandler, err = httpserver.NewAgentHandler(agentRoutes); err != nil {
			return fail(err)
		}
	}
	return p, nil
}

// setupRepo opens the repository and the agents, which need each other: the repository
// hands changes from the remote to the agents before it adopts them (architecture 6.3).
func (p *parts) setupRepo(ctx context.Context, cfg *config.Config, log *slog.Logger, as Assets, msgs *commitmsg.Messages, urls []string) error {
	o := repo.Options{
		GitPath: as.GitPath, DataDir: cfg.String(config.CoreDataDir), Branch: cfg.String(config.RepoBranch),
		PollInterval: time.Duration(cfg.Int(config.RepoPollInterval)) * time.Minute,
		ProxyEnv:     proxyEnv(os.Environ()), Log: log,
	}
	if cfg.IsSet(config.RepoRemoteURL) {
		o.Remote = &repo.Remote{URL: cfg.String(config.RepoRemoteURL), User: cfg.String(config.RepoRemoteUser),
			Token: cfg.String(config.RepoRemoteToken)}
		if cfg.IsSet(config.RepoRemoteCAFile) {
			o.Remote.CAFile = cfg.String(config.RepoRemoteCAFile)
		}
	}
	var last repo.Status
	o.OnRemote = func(ctx context.Context, u repo.Update) error {
		if err := p.agents.OnRemote(ctx, u); err != nil {
			return err
		}
		if err := p.secrets.OnRemote(ctx, u); err != nil {
			return err
		}
		return p.audit.Record(ctx, audit.Entry{Level: audit.Info, Code: audit.RepoAdopted, Actor: audit.ActorBot, Result: audit.OK, Commit: u.To.Commit,
			Params: map[string]string{"from": u.From, "to": u.To.Commit, "files": strconv.Itoa(len(u.Changes))}})
	}
	o.OnStatus = func(st repo.Status) {
		prev := last
		last = st
		p.hub.Publish(events.TopicRepo, "repo", st)
		if st.Head != prev.Head && p.agents != nil {
			p.agents.ConfigChanged()
		}
		if st.State != prev.State && st.State != repo.StateOK && st.State != repo.StateNoRemote {
			level := audit.Warn
			switch st.State {
			case repo.StateForcePushed, repo.StateUnrelated, repo.StateConflict:
				level = audit.Error
			}
			_ = p.audit.Record(context.Background(), audit.Entry{Level: level, Code: audit.RepoProblem, Actor: audit.ActorBot, Result: audit.Failed,
				Params: map[string]string{"state": st.State}})
		}
	}
	var err error
	if p.repo, err = repo.Open(ctx, o); err != nil {
		log.Error("cannot open the repository; check the data directory and the git program", logx.KeyArea, "repo", "err", err)
		return err
	}
	if err := p.setupSecrets(ctx, cfg, log, as, msgs); err != nil {
		return err
	}
	p.setupLeaks(cfg, log, as)
	p.metrics = metricsdb.New(metricsdb.Options{DB: p.db, RetentionDays: cfg.Int(config.CoreMetricsRetention), Log: log,
		IntervalSeconds: cfg.Int(config.CoreMetricsInterval),
		OnAdd:           func(agent string) { p.thresholds.Changed(agent) }})
	// The thresholds of the metrics (D-174, step 6a): checked after every delivery, the findings
	// computed again only when what a host stays above changed.
	p.thresholds = thresholds.New(thresholds.Options{Store: p.metrics, Log: log,
		IntervalSeconds: cfg.Int(config.CoreMetricsInterval),
		Config:          func() *rosdockyml.Config { return p.agents.Config() },
		Hosts: func() []string {
			hosts := p.agents.Hosts()
			out := make([]string, 0, len(hosts))
			for _, h := range hosts {
				out = append(out, h.Info.Name)
			}
			return out
		},
		OnChange: func(agent string) { p.findings.Changed(agent) }})
	// The database checked owner and mode of the data directory already (store.Open).
	if p.data, err = safefs.Open(cfg.String(config.CoreDataDir)); err != nil {
		log.Error("cannot open the data directory; check ROSDOCK_CORE_DATA_DIR", logx.KeyArea, "core", "err", err)
		return err
	}
	p.agents, err = agents.New(ctx, agents.Options{
		DB: p.db, Audit: p.audit, Repo: p.repo, Msgs: msgs, Key: p.key, Log: log,
		HostName: cfg.String(config.CoreHostName), Docker: p.docker, StacksDir: cfg.String(config.DockerStacksDir), ScanStacks: true, DefaultURLs: urls,
		PollTimeout:        time.Duration(cfg.Int(config.AgentPollTimeout)) * time.Second,
		StaleAfter:         time.Duration(cfg.Int(config.AgentStaleAfter)) * time.Second,
		DeadAfter:          time.Duration(cfg.Int(config.AgentDeadAfter)) * time.Second,
		CollectInterval:    time.Duration(cfg.Int(config.CoreCollectInterval)) * time.Second,
		DiskUsageInterval:  time.Duration(cfg.Int(config.CoreDiskUsageInterval)) * time.Second,
		Metrics:            p.metrics,
		MetricsInterval:    time.Duration(cfg.Int(config.CoreMetricsInterval)) * time.Second,
		MetricsBufferHours: cfg.Int(config.CoreMetricsBuffer),
		JobRetentionDays:   cfg.Int(config.AuditRetentionDays),
		// D-78: the history of starts and stops is kept like the metrics.
		HistoryRetentionDays: cfg.Int(config.CoreMetricsRetention),
		Trusted:              cfg.Prefixes(config.HTTPTrustedProxyCIDRs), Version: version.Version,
		OnChange: func(name string) {
			p.hub.Publish(events.TopicAgents, "agent", map[string]string{"name": name})
			p.hub.Publish(events.TopicHosts, "host", map[string]string{"name": name})
			p.findings.Changed(name)
			if name == "" { // the settings changed, and with them maybe the thresholds
				p.thresholds.Changed("")
			}
		},
		OnFresh: func(name string) {
			// Only the time of the data moved: its own event, so that only the pages that
			// show that time load again (D-172).
			p.hub.Publish(events.TopicHosts, "fresh", map[string]string{"name": name})
		},
		OnJob: func(e agents.JobEvent) { p.hub.Publish(events.TopicJobs, "job", e) },
		Adopt: agents.AdoptOptions{Leaks: p.scanner, EnvMode: p.secrets.EnvMode, Encrypt: p.secrets.EncryptNew, AddToEnv: p.secrets.AddToEnv,
			EnvValues: p.secrets.EnvValues},
		Deploy:     agents.DeployOptions{Plain: p.secrets.Plain, EnvMode: p.secrets.EnvMode},
		Data:       p.data,
		DataPath:   cfg.String(config.CoreDataDir),
		DockerHost: cfg.String(config.DockerHostURL),
	})
	if err != nil {
		log.Error("cannot load the agents; check the data directory", logx.KeyArea, "agents", "err", err)
		return err
	}
	p.nav.unreachable = func() int { return p.agents.Counts()[string(agents.Unreachable)] }
	p.nav.pending = func(ctx context.Context) int {
		st, err := p.agents.Trust(ctx)
		if err != nil {
			return 0
		}
		if p.secrets.Pending(ctx) {
			return len(st.Pending) + 1
		}
		return len(st.Pending)
	}
	return nil
}

// setupLeaks prepares gitleaks (D-132, D-161): for taking over stacks, and for the repository
// at the commit of the settings in effect, whose plaintext secrets stand among the findings.
func (p *parts) setupLeaks(cfg *config.Config, log *slog.Logger, as Assets) {
	if as.GitleaksPath == "" {
		as.GitleaksPath = GitleaksPath
	}
	log = log.With(logx.KeyArea, "repo")
	p.scanner = &leaks.Scanner{Path: as.GitleaksPath, Tmp: filepath.Join(cfg.String(config.CoreDataDir), "tmp"), Log: log}
	p.leaks = leaks.NewWatch(leaks.WatchOptions{Scanner: p.scanner, Log: log,
		// Every file but the encrypted ones; a .env with a readable value is checked like any
		// other file, also when the rest of it is encrypted.
		Read: func(ctx context.Context, commit string) (map[string][]byte, []string, error) {
			files, problems, err := p.repo.At(commit).ReadFiles(ctx, func(string) bool { return true })
			return files, checkable(files, problems), err
		},
		OnChange: func() { p.findings.Changed("") },
	})
}

// checkable takes the files out that are encrypted as a whole, and returns those that are too
// large to be read or have a name that rosdock does not take.
func checkable(files map[string][]byte, problems map[string]error) (unread []string) {
	for f, b := range files {
		if secrets.MustEncrypt(f) && secrets.Encrypted(b) && !secrets.Readable(b) {
			delete(files, f)
		}
	}
	for f, err := range problems {
		if errors.Is(err, repo.ErrTooLarge) || errors.Is(err, repo.ErrPath) {
			// The name may hold anything that git allows; it goes to the findings and their export.
			unread = append(unread, strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return unicode.ReplacementChar
				}
				return r
			}, f))
		}
	}
	return unread
}

// setupSecrets loads the age key for the .env files of the repository (prompt 6.8, D-152).
func (p *parts) setupSecrets(ctx context.Context, cfg *config.Config, log *slog.Logger, as Assets, msgs *commitmsg.Messages) error {
	if as.SopsPath == "" {
		as.SopsPath = SopsPath
	}
	dataDir := cfg.String(config.CoreDataDir)
	log = log.With(logx.KeyArea, "secrets")
	o := secrets.Options{
		Mode: cfg.String(config.SecretsRepoMode), DataDir: dataDir, Repo: p.repo, DB: p.db, Audit: p.audit, Msgs: msgs, Log: log, Hide: as.Hide,
		// The same empty home and private temporary directory as git (architecture 6.5).
		Sops: &secrets.Sops{Path: as.SopsPath, Home: filepath.Join(dataDir, "home"), Tmp: filepath.Join(dataDir, "tmp"), Log: log},
		OnChange: func() {
			p.hub.Publish(events.TopicRepo, "secrets", map[string]string{})
			p.nav.changed()
		},
	}
	if cfg.IsSet(config.SecretsAgeKey) {
		o.KeyValue = cfg.String(config.SecretsAgeKey)
	}
	var err error
	if p.secrets, err = secrets.New(ctx, o); err != nil {
		log.Error(secrets.Hint(err), "err", err)
		return err
	}
	return nil
}

// serverZone is the server's time zone for the UI (prompt 8.1): TZ, a foreign standard
// variable (prompt 4.4, rule 10), as an IANA name; UTC without it. A value the browser
// could not use, such as a POSIX rule, gives UTC and a warning.
func serverZone(tz string, log *slog.Logger) string {
	tz = strings.TrimPrefix(tz, ":")
	if tz == "" {
		return "UTC"
	}
	if rosdockyml.CheckTimezone(tz) != nil {
		log.Warn("TZ is not an IANA time zone name such as Europe/Berlin; the UI shows the server's times in UTC", logx.KeyArea, "config")
		return "UTC"
	}
	return tz
}

// proxyEnv returns HTTPS_PROXY and NO_PROXY of rosdock's environment, which git gets for its
// remote calls (prompt 4.4, rule 10).
func proxyEnv(environ []string) []string {
	var out []string
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy":
			out = append(out, kv)
		}
	}
	return out
}

// Run serves until ctx ends. uiFS holds the built web UI. Errors are logged here; the
// caller only exits.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger, h *logx.Handler, as Assets) error {
	port := cfg.Int(config.HTTPPort)
	p, err := setup(ctx, cfg, log, as)
	if err != nil {
		return err
	}
	defer p.close()
	servers := []*http.Server{httpserver.New(fmt.Sprintf(":%d", port), p.handler, logx.ErrorLog(h, "http"))}
	if p.agentHandler != nil {
		servers = append(servers, httpserver.New(fmt.Sprintf(":%d", cfg.Int(config.HTTPAgentPort)), p.agentHandler, logx.ErrorLog(h, "http")))
	}
	// Open event streams would hold the shutdown until its timeout.
	servers[0].RegisterOnShutdown(p.hub.Close)
	var lns []net.Listener
	for _, srv := range servers {
		ln, err := net.Listen("tcp", srv.Addr)
		if err != nil {
			for _, l := range lns {
				_ = l.Close()
			}
			log.Error("cannot listen on the port; free it or set ROSDOCK_HTTP_PORT and ROSDOCK_HTTP_AGENT_PORT", logx.KeyArea, "http", "addr", srv.Addr, "err", err)
			return err
		}
		lns = append(lns, ln)
	}
	logx.Start(log, "rosdock-server started",
		logx.KeyArea, "core",
		"version", version.Version,
		"commit", version.Commit,
		"port", port,
		"agent_port", cfg.Int(config.HTTPAgentPort),
		"host", cfg.String(config.CoreHostName),
		"docker", cfg.String(config.DockerHostURL),
		"stacks_dir", cfg.String(config.DockerStacksDir),
		"server_fingerprint", p.key.Public().Fingerprint().String(),
		"auth_mode", cfg.String(config.AuthMode),
		"log_level", cfg.String(config.LogLevel),
	)

	adminLn, err := admin.Listen(cfg.String(config.CoreDataDir))
	if err != nil {
		for _, l := range lns {
			_ = l.Close()
		}
		log.Error("cannot open the admin socket in the data directory", logx.KeyArea, "admin", "err", err)
		return err
	}
	// The settings of the repository before anything uses them: the first state of the own
	// host and the first settings an agent gets are hidden by its redact_patterns (D-80).
	p.agents.ReloadConfig(ctx)
	bg, stopBackground := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { admin.Serve(bg, adminLn, p.agents, log) })
	wg.Go(func() { p.audit.RunCleanup(bg, cfg.Int(config.AuditRetentionDays)) })
	wg.Go(func() { p.auth.RunCleanup(bg) })
	wg.Go(func() { p.nav.run(bg) })
	// The findings wait for the first check of the thresholds: until then they keep what was
	// stored, instead of dropping what a host stays above and making it again as new.
	wg.Go(func() {
		select {
		case <-p.thresholds.Ready():
			p.findings.Run(bg)
		case <-bg.Done():
		}
	})
	wg.Go(func() { p.thresholds.Run(bg) })
	wg.Go(func() { p.leaks.Run(bg) })
	wg.Go(func() { p.dns.Run(bg) })
	wg.Go(func() { p.bases.Run(bg) })
	wg.Go(func() { p.updates.Run(bg) })
	wg.Go(func() { p.repo.Run(bg) })
	wg.Go(func() { p.agents.Run(bg) })
	wg.Go(func() { p.agents.RunConfig(bg) })
	wg.Go(func() { p.agents.RunLocal(bg) })
	wg.Go(func() { p.metrics.Run(bg) })
	wg.Go(func() { runStates(bg, p.agents, p.routeCache, p.metrics, log) })
	defer func() {
		stopBackground()
		wg.Wait()
	}()

	errc := make(chan error, len(servers))
	for i, srv := range servers {
		go func() { errc <- srv.Serve(lns[i]) }()
	}
	select {
	case err := <-errc:
		log.Error("the HTTP server stopped unexpectedly; restart the container", logx.KeyArea, "http", "err", err)
		return err
	case <-ctx.Done():
	}
	log.Info("rosdock-server stopping", logx.KeyArea, "core")
	// Open long polls are answered, so that the shutdown does not wait for them.
	p.agents.Close()
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	for _, srv := range servers {
		if err := srv.Shutdown(sctx); err != nil {
			log.Warn("open requests were cut off at shutdown", logx.KeyArea, "http", "err", err)
		}
	}
	return nil
}

// Healthcheck asks the local server for /healthz. It is the container's health check
// (architecture D-33) and only looks at this process.
func Healthcheck(ctx context.Context, port int) error {
	host := fmt.Sprintf("127.0.0.1:%d", port)
	c, err := netx.NewClient(netx.Policy{
		Name:    "healthcheck",
		Schemes: []string{"http"},
		Hosts:   []string{host},
		Timeout: 3 * time.Second,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("no answer on port %d: %w", port, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		return errors.New("unexpected answer from /healthz")
	}
	return nil
}

// readCAFile reads the certificates of a private CA, which the configuration checked at start.
func readCAFile(path string) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- the operator's own ROSDOCK_NET_DNS_CHECK_CA_FILE
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, config.MaxFileBytes))
}

// dnsJobs are the names the DNS check asks about (D-162): those of every host with the check on.
func (p *parts) dnsJobs() []dnscheck.Job {
	cfg := p.agents.Config()
	var out []dnscheck.Job
	for _, h := range p.agents.Hosts() {
		if name := h.Info.Name; cfg.DNSCheckFor(name) {
			out = append(out, p.hostDNSJobs(name, cfg)...)
		}
	}
	return out
}

// hostDNSJobs are the names of one host, whether the check is on for it or not (the page of the
// domains shows them too, D-186): those it names by hand (with no container, first, so that the
// limit of the check leaves them in), then those of the labels of dnsweaver and the host names
// of its routes (D-185). A record without a target of its own leads to the target of the host, if
// it has one; but not a name of cloudflared, which leads to Cloudflare, not to the host.
func (p *parts) hostDNSJobs(name string, cfg *rosdockyml.Config) []dnscheck.Job {
	target, skip := cfg.HostDNSTarget(name), cfg.HostDNSSkip(name)
	or := func(t string) string {
		if t == "" {
			return target
		}
		return t
	}
	var out []dnscheck.Job
	for _, n := range cfg.HostDNSNames(name) {
		out = append(out, dnscheck.Job{Agent: name, Record: dnscheck.Record{Name: n.Name, Target: or(n.Target)}, Skip: skip})
	}
	hs, err := p.agents.Host(name)
	if err != nil || hs.Objects == nil {
		return out
	}
	names := p.routeCache.Get(name, hs.Objects, cfg).DNSNames(hs.Objects)
	// More than the check keeps would only cost time: past this bound names are left out
	// unseen, of the rest those over the limit are shown so (at most dnscheck.MaxJobs).
	for _, r := range names[:min(len(names), 2*dnscheck.MaxJobs)] {
		out = append(out, dnscheck.Job{Agent: name, Container: r.Container,
			Record: dnscheck.Record{Name: r.Name, Source: r.Source, Type: r.Type, Target: dnsTarget(r, target)}, Skip: skip})
	}
	return out
}

// dnsTarget is where a name of a container should lead: its own target, else the target of the
// host; a name of cloudflared leads to Cloudflare, so for it any answer counts (D-185).
func dnsTarget(r routes.DNSRecord, host string) string {
	if r.Target != "" || r.Source == routes.KindCloudflared {
		return r.Target
	}
	return host
}
