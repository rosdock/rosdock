package main

import (
	"fmt"
	"io"

	"github.com/rosdock/rosdock/internal/app"
	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/server/secrets"
)

// ageKey implements "rosdock-server age-key show" and "rosdock-server age-key new" (prompt 6.8,
// D-152). The private key only ever goes to the standard output of this command, never to the
// browser or a log (M-API-05); the explanation goes to stderr. "show" writes the key alone to
// stdout, "new" the private key in its first line and the public one in its second.
func ageKey(args, environ []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) == 1 && args[0] == "show":
		return showAgeKey(environ, stdout, stderr)
	case len(args) == 1 && args[0] == "new":
		return newAgeKey(stdout, stderr)
	}
	fmt.Fprintln(stderr, "usage: rosdock-server age-key show | new")
	return app.ExitUsage
}

func showAgeKey(environ []string, stdout, stderr io.Writer) int {
	cfg, err := config.Load(config.Server, environ, nil)
	if err != nil {
		fmt.Fprintln(stderr, "the configuration is invalid; run rosdock-server config")
		return app.ExitFailed
	}
	value := ""
	if cfg.IsSet(config.SecretsAgeKey) {
		value = cfg.String(config.SecretsAgeKey)
	}
	k, err := secrets.LoadKey(cfg.String(config.CoreDataDir), value)
	if err != nil {
		fmt.Fprintln(stderr, "cannot read the age key:", err)
		return app.ExitFailed
	}
	if k == nil {
		fmt.Fprintln(stderr, "There is no age key yet. Create it in rosdock under Settings, Encryption.")
		return app.ExitFailed
	}
	fmt.Fprintln(stderr, "This is the private age key of rosdock. Keep it in a password manager and show it to nobody:")
	fmt.Fprint(stdout, k.Text())
	return app.ExitOK
}

func newAgeKey(stdout, stderr io.Writer) int {
	identity, recipient, err := secrets.NewIdentity()
	if err != nil {
		fmt.Fprintln(stderr, "cannot create an age key:", err)
		return app.ExitFailed
	}
	fmt.Fprintln(stderr, "Private key, for your password manager. rosdock does not keep it and cannot show it again:")
	fmt.Fprintln(stdout, identity)
	fmt.Fprintln(stderr)
	fmt.Fprintln(stderr, "Public key, to enter in rosdock under Settings, Encryption:")
	fmt.Fprintln(stdout, recipient)
	return app.ExitOK
}
