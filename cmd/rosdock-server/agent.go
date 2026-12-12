package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/app"
	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/server/admin"
)

// agentCommand implements "rosdock-server agent invite <name>": it asks the running server
// through the admin socket, with the same checks and audit entry as the UI (architecture
// 7.6). The token goes to stdout; with --token-only nothing else does.
func agentCommand(args, environ []string, stdout, stderr io.Writer) int {
	usage := "usage: rosdock-server agent invite <name> [--site <site>] [--server-urls <a,b>] [--replace] [--token-only]"
	if len(args) < 2 || args[0] != "invite" || strings.HasPrefix(args[1], "-") {
		fmt.Fprintln(stderr, usage)
		return app.ExitUsage
	}
	name := args[1]
	fs := flag.NewFlagSet("agent invite", flag.ContinueOnError)
	fs.SetOutput(stderr)
	site := fs.String("site", "", "site of a new agent")
	urls := fs.String("server-urls", "", "server addresses for this agent, comma-separated; default ROSDOCK_AGENT_SERVER_URLS")
	replace := fs.Bool("replace", false, "revoke the current key and invite a replacement")
	tokenOnly := fs.Bool("token-only", false, "print only the invite token")
	if err := fs.Parse(args[2:]); err != nil || fs.NArg() != 0 {
		fmt.Fprintln(stderr, usage)
		return app.ExitUsage
	}
	cfg, err := config.Load(config.Server, environ, nil)
	if err != nil {
		fmt.Fprintln(stderr, "the configuration is invalid; run rosdock-server config:", err)
		return app.ExitFailed
	}
	req := admin.InviteRequest{Name: name, Site: *site, Replace: *replace}
	if *urls != "" {
		for _, u := range strings.Split(*urls, ",") {
			req.ServerURLs = append(req.ServerURLs, strings.TrimSpace(u))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	inv, err := admin.Invite(ctx, cfg.String(config.CoreDataDir), req)
	if err != nil {
		fmt.Fprintln(stderr, "no invite:", err)
		return app.ExitFailed
	}
	if *tokenOnly {
		fmt.Fprintln(stdout, inv.Token)
		return app.ExitOK
	}
	fmt.Fprintf(stdout, "Agent:              %s\n", inv.Agent)
	fmt.Fprintf(stdout, "Valid until:        %s (once)\n", inv.Expires.UTC().Format(time.RFC3339))
	fmt.Fprintf(stdout, "Server addresses:   %s\n", strings.Join(inv.ServerURLs, ", "))
	fmt.Fprintf(stdout, "Server fingerprint: %s\n", inv.Fingerprint)
	fmt.Fprintf(stdout, "\nInvite token (treat it like a password):\n%s\n", inv.Token)
	fmt.Fprintf(stdout, "\nPaste on the new host:\n\n%s", inv.Commands)
	return app.ExitOK
}
