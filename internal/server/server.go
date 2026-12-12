// Package server runs rosdock-server: the database, the audit log, the login and the HTTP
// server.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/netx"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/store"
	"github.com/rosdock/rosdock/internal/version"
)

// shutdownTimeout bounds how long open requests may take after SIGTERM.
const shutdownTimeout = 10 * time.Second

// Run serves until ctx ends. Errors are logged here; the caller only exits.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger, h *logx.Handler) error {
	port := cfg.Int(config.HTTPPort)
	db, err := store.Open(ctx, cfg.String(config.CoreDataDir), log)
	if err != nil {
		log.Error("cannot open the database; check ROSDOCK_CORE_DATA_DIR and its owner and mode", logx.KeyArea, "db", "err", err)
		return err
	}
	defer db.Close()
	al := audit.New(db, log)
	a, err := auth.New(ctx, auth.Options{
		Config: cfg, DB: db, Audit: al, Log: log,
		Version: version.Version, Commit: version.Commit,
		Debug: cfg.String(config.LogLevel) == "debug",
	})
	if err != nil {
		log.Error("cannot load the login settings; check the data directory", logx.KeyArea, "auth", "err", err)
		return err
	}
	routes := []httpserver.Route{{Method: http.MethodGet, Path: "/healthz", Class: httpserver.Public, Handler: httpserver.Healthz}}
	routes = append(routes, a.Routes()...)
	handler, err := httpserver.NewHandler(routes, httpserver.Options{
		UIURL: cfg.String(config.HTTPUIURL),
		Guard: a,
		Gate:  a.Gate,
	})
	if err != nil {
		log.Error("routes are invalid; this is a bug in rosdock, please report it", logx.KeyArea, "http", "err", err)
		return err
	}
	srv := httpserver.New(fmt.Sprintf(":%d", port), handler, logx.ErrorLog(h, "http"))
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
	wg.Go(func() { al.RunCleanup(bg, cfg.Int(config.AuditRetentionDays)) })
	wg.Go(func() { a.RunCleanup(bg) })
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
