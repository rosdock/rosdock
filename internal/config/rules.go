package config

import (
	"fmt"
	"path"
	"strconv"
	"strings"
)

// checkRules checks rules that span several variables (prompt 5.2, architecture D-41). It
// returns problems that abort the start and notices. A rule is skipped when one of its
// variables is invalid; Load reports that variable already.
func checkRules(c *Config) (problems []string, notices []Notice) {
	has := func(name string) bool {
		v, ok := c.values[name]
		return ok && v.Source != Unset && v.Source != FileMissing
	}
	valid := func(names ...string) bool {
		for _, n := range names {
			if _, ok := c.values[n]; !ok {
				return false
			}
		}
		return true
	}
	if valid(CoreDataDir, DockerStacksDir) {
		// What lies in the stacks directory can be taken over into the repository; the keys in
		// the data directory must never be there (D-19, M-FS-05).
		data, stacks := c.values[CoreDataDir].Raw, c.values[DockerStacksDir].Raw
		if within(data, stacks) || within(stacks, data) {
			problems = append(problems, fmt.Sprintf("%s (%s) and %s (%s) must not lie in each other: the data directory holds the keys of rosdock.",
				CoreDataDir, data, DockerStacksDir, stacks))
		}
	}
	if c.program&Agent != 0 {
		p, n := agentRules(c, has, valid)
		return append(problems, p...), n
	}
	p, n := serverRules(c, has, valid)
	problems, notices = append(problems, p...), append(notices, n...)
	if !valid(AuthMode, AuthPassword, AuthPasswordHash, AuthTOTPSecret, AuthProxyUserHeader, AuthProxyLogoutURL, HTTPTrustedProxyCIDRs) {
		return problems, notices
	}

	pw, hash, totp := has(AuthPassword), has(AuthPasswordHash), has(AuthTOTPSecret)
	if pw && hash {
		problems = append(problems, fmt.Sprintf(
			"%s and %s are both set. Keep only one of them, preferably %s%s.",
			AuthPassword, AuthPasswordHash, AuthPassword, FileSuffix))
	}

	switch c.values[AuthMode].Raw {
	case ModePassword:
		if !pw && !hash {
			problems = append(problems, fmt.Sprintf(
				"%s%s is not set. Mode password needs a password of at least %d characters: set %s%s, or %s%s with a hash from rosdock-server password-hash. rosdock never creates a password.",
				AuthPassword, FileSuffix, MinPasswordChars, AuthPassword, FileSuffix, AuthPasswordHash, FileSuffix))
		}
		for _, name := range []string{AuthProxyUserHeader, AuthProxyLogoutURL} {
			if has(name) {
				problems = append(problems, fmt.Sprintf(
					"%s is only used in mode proxy. Remove it, or set %s=proxy.", name, AuthMode))
			}
		}
	case ModeProxy:
		if !has(HTTPTrustedProxyCIDRs) {
			problems = append(problems, fmt.Sprintf(
				"%s is required in mode proxy: set the address of the login proxy in front of rosdock.",
				HTTPTrustedProxyCIDRs))
		}
		if !has(AuthProxyUserHeader) {
			problems = append(problems, fmt.Sprintf(
				"%s is required in mode proxy: set the header that carries the user name, for example X-authentik-username (Authentik) or Remote-User (Authelia).",
				AuthProxyUserHeader))
		}
		// D-111: in mode proxy the login proxy alone protects rosdock. A password or TOTP
		// secret would protect nothing: from stage B2 on a session can deploy a container
		// that reads its file. Refused, so that nobody relies on it.
		for _, s := range []struct {
			set  bool
			name string
		}{{pw, AuthPassword}, {hash, AuthPasswordHash}, {totp, AuthTOTPSecret}} {
			if s.set {
				problems = append(problems, fmt.Sprintf(
					"%s is only used in mode password. In mode proxy the login proxy protects rosdock: remove it, and require a second factor at the login proxy.",
					s.name))
			}
		}
	}

	// D-41: a range wider than one address lets everything in it set the proxy headers.
	if has(HTTPTrustedProxyCIDRs) {
		prefixes, err := parsePrefixes(c.values[HTTPTrustedProxyCIDRs].Raw)
		if err == nil {
			for _, p := range prefixes {
				if p.Bits() < p.Addr().BitLen() {
					notices = append(notices, Notice{
						Code:   "config.trusted_proxy_wide",
						Params: map[string]string{"cidr": p.String()},
						Text: fmt.Sprintf(
							"%s contains %s, which covers more than one address; everything there can set X-Forwarded-For and, in mode proxy, the user header. Use the single address of the proxy.",
							HTTPTrustedProxyCIDRs, p),
					})
				}
			}
		}
	}
	return problems, notices
}

// within reports whether the directory a is b or lies in it.
func within(a, b string) bool {
	a, b = path.Clean(a), path.Clean(b)
	return a == b || b == "/" || strings.HasPrefix(a, b+"/")
}

// serverRules checks the agent and repository settings of the server (architecture 5.15,
// D-46).
func serverRules(c *Config, has func(string) bool, valid func(...string) bool) (problems []string, notices []Notice) {
	if valid(CoreMetricsBuffer, CoreMetricsRetention) {
		// A buffer longer than the retention would send values the server drops (D-126 (1)).
		if buf, days := atoi(c.values[CoreMetricsBuffer].Raw), atoi(c.values[CoreMetricsRetention].Raw); buf > days*24 {
			problems = append(problems, fmt.Sprintf("%s (%d) must be at most %s times 24 (%d).",
				CoreMetricsBuffer, buf, CoreMetricsRetention, days*24))
		}
	}
	if valid(HTTPPort, HTTPAgentPort) {
		if ap := c.values[HTTPAgentPort].Raw; ap != "0" && ap == c.values[HTTPPort].Raw {
			problems = append(problems, fmt.Sprintf("%s must differ from %s, or be 0.", HTTPAgentPort, HTTPPort))
		}
	}
	if valid(AgentPollTimeout, AgentStaleAfter, AgentDeadAfter) {
		poll, stale, dead := atoi(c.values[AgentPollTimeout].Raw), atoi(c.values[AgentStaleAfter].Raw), atoi(c.values[AgentDeadAfter].Raw)
		if stale < poll+15 {
			problems = append(problems, fmt.Sprintf("%s (%d) must be at least %s plus 15 (%d); otherwise healthy agents look delayed.",
				AgentStaleAfter, stale, AgentPollTimeout, poll+15))
		}
		if dead <= stale {
			problems = append(problems, fmt.Sprintf("%s (%d) must be longer than %s (%d).", AgentDeadAfter, dead, AgentStaleAfter, stale))
		}
	}
	if valid(SecretsRepoMode) && c.values[SecretsRepoMode].Raw == "plaintext" {
		notices = append(notices, Notice{
			Code: "config.secrets_plaintext",
			Text: fmt.Sprintf("%s is plaintext: .env files enter the repository with readable passwords. Use encrypted.", SecretsRepoMode),
		})
	}
	if valid(RepoRemoteURL, RepoRemoteToken, RepoRemoteUser, RepoRemoteCAFile) {
		remote := has(RepoRemoteURL)
		if remote && !has(RepoRemoteToken) {
			problems = append(problems, fmt.Sprintf("%s needs %s%s: an access token that may read and write the repository.",
				RepoRemoteURL, RepoRemoteToken, FileSuffix))
		}
		if !remote {
			for _, name := range []string{RepoRemoteToken, RepoRemoteCAFile} {
				if has(name) {
					problems = append(problems, fmt.Sprintf("%s is only used with %s. Remove it, or set the remote.", name, RepoRemoteURL))
				}
			}
			if c.values[RepoRemoteUser].Source != FromDefault {
				problems = append(problems, fmt.Sprintf("%s is only used with %s. Remove it, or set the remote.", RepoRemoteUser, RepoRemoteURL))
			}
		}
	}
	return problems, notices
}

// agentRules: the server addresses are required; http:// only with the switch, which, like
// switching off the certificate check, gives a warning (prompt 5.3, D-30, M-PROTO-08).
func agentRules(c *Config, has func(string) bool, valid func(...string) bool) (problems []string, notices []Notice) {
	if !valid(AgentServerURLs, AgentInsecureHTTP, AgentInsecureTLS) {
		return nil, nil
	}
	if !has(AgentServerURLs) {
		problems = append(problems, fmt.Sprintf("%s is required: the address of the rosdock server, for example https://rosdock.example.com.", AgentServerURLs))
	}
	insecureHTTP := c.values[AgentInsecureHTTP].Raw == "true"
	for _, u := range c.URLs(AgentServerURLs) {
		if strings.HasPrefix(u, "http://") && !insecureHTTP {
			problems = append(problems, fmt.Sprintf("%s contains %s; the agent needs https://. For tests only, set %s=true.",
				AgentServerURLs, u, AgentInsecureHTTP))
		}
	}
	if insecureHTTP {
		notices = append(notices, Notice{Code: "config.agent_insecure_http",
			Text: fmt.Sprintf("%s=true: http:// addresses are allowed; anyone on the way sees paths, sizes and times. Use https://.", AgentInsecureHTTP)})
	}
	if c.values[AgentInsecureTLS].Raw == "true" {
		notices = append(notices, Notice{Code: "config.agent_insecure_tls",
			Text: fmt.Sprintf("%s=true: the server's certificate is not checked; anyone on the way sees paths, sizes and times and can block. Prefer %s.",
				AgentInsecureTLS, AgentServerCAFile)})
	}
	return problems, notices
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
