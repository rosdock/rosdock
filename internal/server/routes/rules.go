package routes

import (
	"regexp"
	"strings"
)

// Reading Traefik rules: only what the model needs (host names, paths, health paths, catch-all,
// client address filters). A rule rosdock cannot read leaves the route open or not evaluated,
// never protected.

var (
	ruleCall   = regexp.MustCompile(`\b(Host|HostSNI|HostRegexp|Path|PathPrefix|PathRegexp|ClientIP)\(\s*([^)]*)\)`)
	ruleString = regexp.MustCompile("[`\"']([^`\"']*)[`\"']")
)

// ruleArgs returns the arguments of every call of fn in rule, in order. A negated call ("!Host(…)")
// names what the route does not serve, so it is left out.
func ruleArgs(rule, fn string) []string {
	var out []string
	for _, idx := range ruleCall.FindAllStringSubmatchIndex(rule, -1) {
		if rule[idx[2]:idx[3]] != fn || negated(rule, idx[0]) {
			continue
		}
		for _, s := range ruleString.FindAllStringSubmatch(rule[idx[4]:idx[5]], -1) {
			out = append(out, s[1])
		}
	}
	return out
}

// negated reports whether a "!" applies to the call that starts at pos: directly before it, or
// before a group that encloses it, as in "!(Host(…) && ClientIP(…))". Quoted strings are
// skipped, so a parenthesis inside a pattern does not count.
func negated(rule string, pos int) bool {
	if bangBefore(rule, pos) {
		return true
	}
	var groups []bool // one per open parenthesis: whether a "!" stands before it
	var quote byte
	for i := 0; i < pos && i < len(rule); i++ {
		c := rule[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '`' || c == '"' || c == '\'':
			quote = c
		case c == '(':
			groups = append(groups, bangBefore(rule, i))
		case c == ')' && len(groups) > 0:
			groups = groups[:len(groups)-1]
		}
	}
	for _, n := range groups {
		if n {
			return true
		}
	}
	return false
}

// bangBefore reports whether a "!" stands before position pos, with only spaces or opening
// parentheses between.
func bangBefore(rule string, pos int) bool {
	i := pos - 1
	for i >= 0 && (rule[i] == ' ' || rule[i] == '(') {
		i--
	}
	return i >= 0 && rule[i] == '!'
}

// RuleHosts returns the host names of a rule (Host, HostSNI without "*").
func RuleHosts(rule string) []string {
	var out []string
	for _, h := range append(ruleArgs(rule, "Host"), ruleArgs(rule, "HostSNI")...) {
		h = strings.ToLower(h)
		if h != "" && h != "*" && !contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// RulePaths returns the paths of a rule (Path, PathPrefix).
func RulePaths(rule string) []string {
	var out []string
	for _, p := range append(ruleArgs(rule, "Path"), ruleArgs(rule, "PathPrefix")...) {
		if p != "" && !contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// HasClientIP reports whether a rule limits the client address (ClientIP).
func HasClientIP(rule string) bool {
	for _, alt := range strings.Split(rule, "||") {
		if len(ruleArgs(alt, "ClientIP")) == 0 {
			return false // an alternative without an address limit reaches the route from anywhere
		}
	}
	return true
}

// anything matches the patterns of HostRegexp that let every host name through.
var anything = map[string]bool{".+": true, ".*": true, "^.+$": true, "^.*$": true, "{host:.+}": true, "{host:.*}": true, "{any:.+}": true, "{name:.+}": true}

// IsCatchAll reports whether a rule is for all other addresses (6.15): no host name, and a
// HostRegexp that lets every name through, or only the path "/". HostSNI names a host as Host
// does (RuleHosts).
func IsCatchAll(rule string) bool {
	if rule == "" || len(RuleHosts(rule)) > 0 || strings.Contains(rule, "||") || strings.Contains(rule, "!") {
		return false
	}
	paths := ruleArgs(rule, "PathPrefix")
	exact := len(ruleArgs(rule, "Path")) + len(ruleArgs(rule, "PathRegexp"))
	root := exact == 0
	for _, p := range paths {
		root = root && p == "/"
	}
	for _, re := range ruleArgs(rule, "HostRegexp") {
		if anything[re] {
			return root // every host, but only the path "/" (or no path)
		}
	}
	return len(ruleArgs(rule, "HostRegexp")) == 0 && len(paths) == 1 && root
}

// IsHealthRule reports whether a rule serves only the health paths of the label rosdock.health
// ("/api/health,/healthz"), as in the old version (D-69): every alternative of the rule (split
// at ||) must ask for such a path; PathRegexp never counts. PathPrefix compares characters, not
// path segments, in Traefik: PathPrefix(`/api/health`) also serves /api/healthcheck. A prefix
// is therefore only safe when it ends inside an allowed path, such as "/api/health/".
func IsHealthRule(rule, health string) bool {
	var allowed []string
	for _, p := range strings.Split(health, ",") {
		p = strings.TrimSpace(p)
		if strings.HasPrefix(p, "/") {
			allowed = append(allowed, strings.TrimRight(p, "/"))
		}
	}
	if len(allowed) == 0 || rule == "" || strings.Contains(rule, "PathRegexp") || strings.Contains(rule, "!") {
		return false
	}
	for _, alt := range strings.Split(rule, "||") {
		found := false
		for _, m := range ruleCall.FindAllStringSubmatch(alt, -1) {
			if m[1] != "Path" && m[1] != "PathPrefix" {
				continue
			}
			found = true
			ps := ruleString.FindAllStringSubmatch(m[2], -1)
			if len(ps) == 0 {
				return false
			}
			for _, s := range ps {
				if !pathOK(s[1], allowed, m[1] == "PathPrefix") {
					return false
				}
			}
		}
		if !found {
			return false // an alternative without a path opens the whole host
		}
	}
	return true
}

func pathOK(path string, allowed []string, prefix bool) bool {
	if prefix {
		for _, a := range allowed {
			if a != "" && strings.HasPrefix(path, a+"/") {
				return true
			}
		}
		return false
	}
	path = strings.TrimRight(path, "/")
	for _, a := range allowed {
		if a != "" && (path == a || strings.HasPrefix(path, a+"/")) {
			return true
		}
	}
	return false
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
