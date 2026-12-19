// Command rosdock-server is the rosdock server: UI, API, repository and the hub for all
// agents.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rosdock/rosdock/internal/app"
	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/server"
	"github.com/rosdock/rosdock/web"
)

var help = [][2]string{
	{"config", "show the effective configuration and where each value comes from"},
	{"healthcheck", "check that the server answers on /healthz (for the container health check)"},
	{"password-hash", "read a password and print its hash for ROSDOCK_AUTH_PASSWORD_HASH_FILE"},
	{"totp-secret", "create a TOTP secret and print the otpauth:// address for an authenticator app"},
	{"age-key show", "print the age key of the running server, to back it up in a password manager"},
	{"age-key new", "print a new age key pair, for example as an emergency key; rosdock does not keep it"},
	{"agent invite", "create an agent if needed and print its invite: agent invite <name> [--site <site>] [--server-urls <a,b>] [--replace] [--token-only]"},
}

func main() {
	app.Main("rosdock-server", map[string]func() int{
		"config": func() int {
			return app.PrintConfig(config.Server, os.Environ(), os.Stdout, os.Stderr)
		},
		"healthcheck": healthcheck,
		"password-hash": func() int {
			return passwordHash(os.Stdin, os.Stdout, os.Stderr, stdinTerminal())
		},
		"totp-secret": func() int {
			return totpSecret(os.Environ(), os.Stdout, os.Stderr)
		},
	}, map[string]func([]string) int{
		"agent": func(args []string) int {
			return agentCommand(args, os.Environ(), os.Stdout, os.Stderr)
		},
		"age-key": func(args []string) int {
			return ageKey(args, os.Environ(), os.Stdout, os.Stderr)
		},
	}, help, run)
}

func run() int {
	cfg, log, h, err := app.Setup(config.Server, os.Environ(), os.Stderr)
	if err != nil {
		return app.ExitFailed
	}
	slog.SetDefault(log)
	defer h.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go h.FlushLoop(ctx)
	if err := server.Run(ctx, cfg, log, h, server.Assets{UI: web.UI(), Locales: web.Locales(), Hide: h.AddSecrets}); err != nil {
		return app.ExitFailed
	}
	return app.ExitOK
}

func healthcheck() int {
	cfg, err := config.Load(config.Server, os.Environ(), nil)
	if err != nil {
		fmt.Println("unhealthy: the configuration is invalid; run rosdock-server config")
		return app.ExitFailed
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := server.Healthcheck(ctx, cfg.Int(config.HTTPPort)); err != nil {
		fmt.Println("unhealthy:", err)
		return app.ExitFailed
	}
	fmt.Println("ok")
	return app.ExitOK
}
