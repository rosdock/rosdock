// Command rosdock-agent runs on every Docker host managed by rosdock. In stage A1 it checks
// that Docker answers and reports its health.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rosdock/rosdock/internal/agent"
	"github.com/rosdock/rosdock/internal/app"
	"github.com/rosdock/rosdock/internal/config"
)

var help = [][2]string{
	{"config", "show the effective configuration and where each value comes from"},
	{"healthcheck", "check that the main loop runs and Docker answers (for the container health check)"},
}

func main() {
	app.Main("rosdock-agent", map[string]func() int{
		"config": func() int {
			return app.PrintConfig(config.Agent, os.Environ(), os.Stdout, os.Stderr)
		},
		"healthcheck": healthcheck,
	}, nil, help, run)
}

func run() int {
	cfg, log, h, err := app.Setup(config.Agent, os.Environ(), os.Stderr)
	if err != nil {
		return app.ExitFailed
	}
	slog.SetDefault(log)
	defer h.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go h.FlushLoop(ctx)
	if err := agent.Run(ctx, cfg, log); err != nil {
		return app.ExitFailed
	}
	return app.ExitOK
}

func healthcheck() int {
	if err := agent.Healthcheck(time.Now()); err != nil {
		fmt.Println("unhealthy:", err)
		return app.ExitFailed
	}
	fmt.Println("ok")
	return app.ExitOK
}
