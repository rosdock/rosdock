// Package app holds what rosdock-server and rosdock-agent share at start: loading the
// configuration, setting up the logger and the common subcommands.
package app

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/logx"
)

// Exit codes of both programs.
const (
	ExitOK     = 0
	ExitFailed = 1
	ExitUsage  = 2
)

// Setup loads the configuration of program p from environ and builds the logger. On an
// invalid configuration it prints every problem as an error line to stderr and returns an
// error. Warnings about the configuration are logged before it returns.
func Setup(p config.Program, environ []string, stderr io.Writer) (*config.Config, *slog.Logger, *logx.Handler, error) {
	cfg, err := config.Load(p, environ, nil)
	if err != nil {
		l, _, lerr := logx.New(logx.Options{Level: "warn", Format: rawFormat(environ), Out: stderr})
		if lerr != nil {
			return nil, nil, nil, lerr
		}
		var cerr *config.Error
		if errors.As(err, &cerr) {
			for _, problem := range cerr.Problems {
				l.Error(problem, logx.KeyArea, "config")
			}
		} else {
			l.Error("cannot read the configuration: "+err.Error(), logx.KeyArea, "config")
		}
		return nil, nil, nil, err
	}
	l, h, err := logx.New(logx.Options{
		Level:  cfg.String(config.LogLevel),
		Format: cfg.String(config.LogFormat),
		Out:    stderr,
	})
	if err != nil {
		return nil, nil, nil, err
	}
	h.AddSecrets(cfg.Secrets()...)
	for _, w := range cfg.Warnings() {
		l.Warn(w, logx.KeyArea, "config")
	}
	return cfg, l, h, nil
}

// rawFormat picks the log format for configuration errors, before the configuration is
// valid: json if the variable says so, text otherwise.
func rawFormat(environ []string) string {
	for _, kv := range environ {
		if v, ok := strings.CutPrefix(kv, config.LogFormat+"="); ok && v == "json" {
			return "json"
		}
	}
	return "text"
}

// PrintConfig implements the config subcommand: the effective configuration with its
// source, secrets as ***.
func PrintConfig(p config.Program, environ []string, stdout, stderr io.Writer) int {
	cfg, _, _, err := Setup(p, environ, stderr)
	if err != nil {
		return ExitFailed
	}
	if err := cfg.Print(stdout); err != nil {
		return ExitFailed
	}
	return ExitOK
}

// Usage prints the subcommands of a program.
func Usage(w io.Writer, program string, commands [][2]string) {
	fmt.Fprintf(w, "usage: %s [command]\n\nWithout a command, %s runs.\n\ncommands:\n", program, program)
	for _, c := range commands {
		fmt.Fprintf(w, "  %-14s %s\n", c[0], c[1])
	}
}

// Main runs a program with subcommands and exits. run is called without a command.
// Commands in withArgs get the arguments after their name.
func Main(program string, commands map[string]func() int, withArgs map[string]func([]string) int, help [][2]string, run func() int) {
	args := os.Args[1:]
	if len(args) == 0 {
		os.Exit(run())
	}
	if cmd, ok := withArgs[args[0]]; ok {
		os.Exit(cmd(args[1:]))
	}
	if len(args) == 1 {
		if cmd, ok := commands[args[0]]; ok {
			os.Exit(cmd())
		}
		if args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
			Usage(os.Stdout, program, help)
			os.Exit(ExitOK)
		}
	}
	Usage(os.Stderr, program, help)
	os.Exit(ExitUsage)
}
