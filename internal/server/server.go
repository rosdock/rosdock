// Package server runs rosdock-server: the database, the audit log, the login, the web UI,
// the event streams and the HTTP server.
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
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/netx"
	"github.com/rosdock/rosdock/internal/server/api"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/events"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/store"
	"github.com/rosdock/rosdock/internal/server/ui"
	"github.com/rosdock/rosdock/internal/version"
)

// shutdownTimeout bounds how long open requests may take after SIGTERM.
const shutdownTimeout = 10 * time.Second

// parts are the pieces of the server, built by setup.
type parts struct {
	db      *store.DB
	audit   *audit.Log
	auth    *auth.Auth
	hub     *events.Hub
	nav     *nav
	routes  []httpserver.Route
	handler http.Handler
}

// setup opens the database and builds the login, the UI and the routes. Errors are logged
// here. The caller closes p.db.
func setup(ctx context.Context, cfg *config.Config, log *slog.Logger, uiFS fs.FS) (*parts, error) {
	p := &parts{}
	var err error
	p.db, err = store.Open(ctx, cfg.String(config.CoreDataDir), log)
	if err != nil {
		log.Error("cannot open the database; check ROSDOCK_CORE_DATA_DIR and its owner and mode", logx.KeyArea, "db", "err", err)
		return nil, err
	}
	fail := func(err error) (*parts, error) {
		_ = p.db.Close()
		return nil, err
	}
	p.audit = audit.New(p.db, log)
	p.auth, err = auth.New(ctx, auth.Options{
		Config: cfg, DB: p.db, Audit: p.audit, Log: log,
		Version: version.Version, Commit: version.Commit,
		Debug: cfg.String(config.LogLevel) == "debug",
	})
	if err != nil {
		log.Error("cannot load the login settings; check the data directory", logx.KeyArea, "auth", "err", err)
		return fail(err)
	}
	shell, err := ui.New(uiFS, cfg.String(config.UIDefaultLanguage))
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
	p.auth.OnLogout(p.hub.EndSession)
	p.audit.Subscribe(func(e audit.Entry) {
		p.hub.Publish(events.TopicAudit, "audit", e)
		if e.Level == audit.Error {
			p.nav.changed()
		}
	})
	p.routes = append([]httpserver.Route{
		{Method: http.MethodGet, Path: "/healthz", Class: httpserver.Public, Handler: httpserver.Healthz},
		{Method: http.MethodGet, Path: "/api/events", Class: httpserver.Session, Handler: p.hub.ServeHTTP},
		{Method: http.MethodGet, Path: "/api/audit", Class: httpserver.Session, Handler: api.Audit(p.audit, log)},
		{Method: http.MethodGet, Path: "/api/settings", Class: httpserver.Session, Handler: api.Settings(cfg)},
	}, p.auth.Routes()...)
	p.handler, err = httpserver.NewHandler(p.routes, httpserver.Options{
		UIURL: cfg.String(config.HTTPUIURL),
		Guard: p.auth,
		Gate:  p.auth.Gate,
		UI:    shell,
	})
	if err != nil {
		log.Error("routes are invalid; this is a bug in rosdock, please report it", logx.KeyArea, "http", "err", err)
		return fail(err)
	}
	return p, nil
}

// Run serves until ctx ends. uiFS holds the built web UI. Errors are logged here; the
// caller only exits.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger, h *logx.Handler, uiFS fs.FS) error {
	port := cfg.Int(config.HTTPPort)
	p, err := setup(ctx, cfg, log, uiFS)
	if err != nil {
		return err
	}
	defer p.db.Close()
	srv := httpserver.New(fmt.Sprintf(":%d", port), p.handler, logx.ErrorLog(h, "http"))
	// Open event streams would hold the shutdown until its timeout.
	srv.RegisterOnShutdown(p.hub.Close)
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		log.Error("cannot listen on the port; free it or set ROSDOCK_HTTP_PORT", logx.KeyArea, "http", "port", port, "err", err)
		return err
	}
	logx.Start(log, "rosdock-server started",
		logx.KeyArea, "core",
		"version", version.Version,
		"commit", version.Commit,
		"port", port,
		"auth_mode", cfg.String(config.AuthMode),
		"log_level", cfg.String(config.LogLevel),
	)

	bg, stopBackground := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { p.audit.RunCleanup(bg, cfg.Int(config.AuditRetentionDays)) })
	wg.Go(func() { p.auth.RunCleanup(bg) })
	wg.Go(func() { p.nav.run(bg) })
	defer func() {
		stopBackground()
		wg.Wait()
	}()

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		log.Error("the HTTP server stopped unexpectedly; restart the container", logx.KeyArea, "http", "err", err)
		return err
	case <-ctx.Done():
	}
	log.Info("rosdock-server stopping", logx.KeyArea, "core")
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		log.Warn("open requests were cut off at shutdown", logx.KeyArea, "http", "err", err)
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
