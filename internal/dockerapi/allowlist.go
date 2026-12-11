package dockerapi

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// ErrNotAllowed is wrapped by errors for Docker API calls outside the allowlist.
var ErrNotAllowed = errors.New("call not on the Docker API allowlist")

// Segment patterns. Docker names and IDs start with a letter or digit and contain only
// letters, digits, '_', '.' and '-'. Image references may contain '/', ':' and '@'.
var (
	idPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	imagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@-]*$`)
	versionPart  = regexp.MustCompile(`^/v[0-9]+\.[0-9]+/`)
)

// A rule allows one method on one path pattern. Segments in braces are placeholders:
// {id} is one Docker name or ID, {image} is an image reference of one or more segments.
type rule struct {
	method  string
	pattern string
	query   func(q map[string][]string) error
}

// rules is the allowlist of architecture 8.4. New calls only after asking (prompt 5.5).
var rules = []rule{
	// read
	{method: http.MethodHead, pattern: "/_ping"},
	{method: http.MethodGet, pattern: "/_ping"},
	{method: http.MethodGet, pattern: "/version"},
	{method: http.MethodGet, pattern: "/info"},
	{method: http.MethodGet, pattern: "/system/df"},
	{method: http.MethodGet, pattern: "/events"},
	{method: http.MethodGet, pattern: "/containers/json"},
	{method: http.MethodGet, pattern: "/containers/{id}/json"},
	{method: http.MethodGet, pattern: "/containers/{id}/stats", query: statsWithoutStream},
	{method: http.MethodGet, pattern: "/containers/{id}/logs"},
	{method: http.MethodGet, pattern: "/networks"},
	{method: http.MethodGet, pattern: "/networks/{id}"},
	{method: http.MethodGet, pattern: "/volumes"},
	{method: http.MethodGet, pattern: "/volumes/{id}"},
	{method: http.MethodGet, pattern: "/images/json"},
	{method: http.MethodGet, pattern: "/images/{image}/json"},
	{method: http.MethodGet, pattern: "/exec/{id}/json"},
	// operate
	{method: http.MethodPost, pattern: "/containers/{id}/start"},
	{method: http.MethodPost, pattern: "/containers/{id}/stop"},
	{method: http.MethodPost, pattern: "/containers/{id}/restart"},
	{method: http.MethodDelete, pattern: "/containers/{id}"},
	{method: http.MethodPost, pattern: "/containers/{id}/exec"},
	{method: http.MethodPost, pattern: "/exec/{id}/start"},
	{method: http.MethodPost, pattern: "/exec/{id}/resize"},
	{method: http.MethodDelete, pattern: "/volumes/{id}"},
	{method: http.MethodDelete, pattern: "/images/{image}"},
	{method: http.MethodDelete, pattern: "/networks/{id}"},
	{method: http.MethodPost, pattern: "/containers/prune"},
	{method: http.MethodPost, pattern: "/images/prune"},
	{method: http.MethodPost, pattern: "/volumes/prune"},
	{method: http.MethodPost, pattern: "/networks/prune"},
	{method: http.MethodPost, pattern: "/build/prune"},
}

func statsWithoutStream(q map[string][]string) error {
	v := q["stream"]
	if len(v) != 1 || (v[0] != "0" && v[0] != "false") {
		return errors.New("stats only with stream=false")
	}
	return nil
}

// allow checks one request against the allowlist before it is sent.
func allow(req *http.Request) error {
	u := req.URL
	if u.RawPath != "" || u.Opaque != "" || u.Fragment != "" {
		return fmt.Errorf("%w: %s with an encoded path", ErrNotAllowed, req.Method)
	}
	p := u.Path
	if loc := versionPart.FindStringIndex(p); loc != nil {
		p = p[loc[1]-1:]
	}
	if !cleanPath(p) {
		return fmt.Errorf("%w: %s %s", ErrNotAllowed, req.Method, p)
	}
	for _, r := range rules {
		if r.method != req.Method || !match(r.pattern, p) {
			continue
		}
		if r.query != nil {
			if err := r.query(u.Query()); err != nil {
				return fmt.Errorf("%w: %s %s: %v", ErrNotAllowed, req.Method, p, err)
			}
		}
		return nil
	}
	return fmt.Errorf("%w: %s %s", ErrNotAllowed, req.Method, p)
}

// cleanPath refuses empty segments, "." and "..", and a trailing slash.
func cleanPath(p string) bool {
	if !strings.HasPrefix(p, "/") || len(p) < 2 || strings.HasSuffix(p, "/") {
		return false
	}
	for _, s := range strings.Split(p[1:], "/") {
		if s == "" || s == "." || s == ".." {
			return false
		}
	}
	return true
}

// match compares a clean path with a pattern.
func match(pattern, p string) bool {
	ps := strings.Split(pattern[1:], "/")
	ss := strings.Split(p[1:], "/")
	for i, seg := range ps {
		switch seg {
		case "{id}":
			if i >= len(ss) || !idPattern.MatchString(ss[i]) {
				return false
			}
		case "{image}":
			// One or more segments, followed by exactly the rest of the pattern.
			rest := ps[i+1:]
			n := len(ss) - i - len(rest)
			if n < 1 {
				return false
			}
			for _, s := range ss[i : i+n] {
				if !imagePattern.MatchString(s) {
					return false
				}
			}
			return equal(rest, ss[i+n:])
		default:
			if i >= len(ss) || ss[i] != seg {
				return false
			}
		}
	}
	return len(ss) == len(ps)
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
