package imageupd

import (
	"net/url"
	"path"
	"strings"
	"unicode"
)

// Labels that lead to a changelog (D-77).
const (
	LabelChangelog = "rosdock.changelog"               // a link set by hand
	LabelSource    = "org.opencontainers.image.source" // the repository the image is built from
)

// Limits of a changelog rule (D-139).
const (
	MaxLinkLen        = 512
	MaxRulePatternLen = 128
	MaxChangelogRules = 128
)

// ChangelogRule is an entry of the key changelogs of the global file (D-139): the link to
// the changelog of every image whose name matches the pattern.
type ChangelogRule struct {
	Image string `json:"image"` // "ghcr.io/immich-app/*", "nginx"
	URL   string `json:"url"`
}

// ValidLink accepts an absolute http or https link with a host and without user data, at
// most 512 characters and without control characters or spaces. A link is shown, never
// fetched; anything else could be a script.
func ValidLink(s string) bool {
	if s == "" || len(s) > MaxLinkLen || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && u.Opaque == ""
}

// patternChars is what a pattern may hold: the characters of an image name and * or ?.
func patternChars(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("._-/:*?", r)
}

// ValidPattern accepts a pattern of image names: lowercase letters, digits, ". _ - / :" and
// the wildcards * (any characters but /) and ? (one character), at most 128 characters.
func ValidPattern(p string) bool {
	if p == "" || len(p) > MaxRulePatternLen || strings.IndexFunc(p, func(r rune) bool { return !patternChars(r) }) >= 0 {
		return false
	}
	_, err := path.Match(p, "")
	return err == nil
}

// NormalizePattern writes a pattern the way Docker writes names: "nginx" is
// "docker.io/library/nginx", "grafana/*" is "docker.io/grafana/*". A first part with a dot
// or a port, or "localhost", names a registry.
func NormalizePattern(p string) string {
	first, _, found := strings.Cut(p, "/")
	switch {
	case !found:
		return "docker.io/library/" + p
	case strings.ContainsAny(first, ".:") || first == "localhost":
		if first == "index.docker.io" || first == "registry-1.docker.io" || first == "docker.io" {
			rest := p[len(first)+1:]
			if !strings.Contains(rest, "/") {
				rest = "library/" + rest // docker.io/nginx is docker.io/library/nginx
			}
			return "docker.io/" + rest
		}
		return p
	}
	return "docker.io/" + p
}

// ReleasePage returns the page of the releases of a repository on GitHub, Codeberg,
// gitea.com or GitLab, from the label org.opencontainers.image.source (D-77); "" for anything else.
func ReleasePage(source string) string {
	u, err := url.Parse(strings.TrimSpace(source))
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	host := strings.ToLower(u.Host)
	parts := strings.Split(strings.Trim(strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), ".git"), "/"), "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || strings.IndexFunc(p, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-", r))
		}) >= 0 {
			return ""
		}
	}
	base := "https://" + host + "/" + strings.Join(parts, "/")
	switch host {
	case "github.com", "codeberg.org", "gitea.com":
		if len(parts) == 2 {
			return base + "/releases"
		}
	case "gitlab.com":
		if len(parts) >= 2 && len(parts) <= 22 { // a group, up to 20 subgroups, the project
			return base + "/-/releases"
		}
	}
	return ""
}

// Changelog returns the link to the changelog of a container (D-77, D-139): its label
// rosdock.changelog (Docker gives a container the labels of its image too), else the first
// rule whose pattern matches the name of its image, else the release page of the repository
// in org.opencontainers.image.source. A self-built image gets no release page: its source
// label is the one of its base. Every link is checked, an invalid one is left out.
func Changelog(labels map[string]string, ref Ref, local bool, rules []ChangelogRule) string {
	if l := strings.TrimSpace(labels[LabelChangelog]); ValidLink(l) {
		return l
	}
	if ref.Registry != "" {
		name := ref.Name()
		for _, r := range rules {
			if ok, _ := path.Match(NormalizePattern(r.Image), name); ok && ValidLink(r.URL) {
				return r.URL
			}
		}
	}
	if local {
		return ""
	}
	return ReleasePage(labels[LabelSource])
}
