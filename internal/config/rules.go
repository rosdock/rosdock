package config

import (
	"fmt"
)

// checkRules checks rules that span several variables (prompt 5.2, architecture D-41). It
// returns problems that abort the start and notices. A rule is skipped when one of its
// variables is invalid; Load reports that variable already.
func checkRules(c *Config) (problems []string, notices []Notice) {
	if c.program&Server == 0 {
		return nil, nil
	}
	has := func(name string) bool {
		v, ok := c.values[name]
		return ok && v.Source != Unset
	}
	valid := func(names ...string) bool {
		for _, n := range names {
			if _, ok := c.values[n]; !ok {
				return false
			}
		}
		return true
	}
	if !valid(AuthMode, AuthPassword, AuthPasswordHash, AuthTOTPSecret, AuthProxyUserHeader, HTTPTrustedProxyCIDRs) {
		return nil, nil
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
		if has(AuthProxyUserHeader) {
			problems = append(problems, fmt.Sprintf(
				"%s is only used in mode proxy. Remove it, or set %s=proxy.", AuthProxyUserHeader, AuthMode))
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
		if !pw && !hash && !totp {
			notices = append(notices, Notice{
				Code: "config.proxy_confirm_text_only",
				Text: fmt.Sprintf(
					"Dangerous actions are only protected by the login proxy; for real protection set %s%s.",
					AuthTOTPSecret, FileSuffix),
			})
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
