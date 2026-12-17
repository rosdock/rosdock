// Package imageupd finds image updates (architecture D-64, D-75, D-129): which image
// references can be checked, which tag is newer, and what the state of a container's image
// is. It follows the logic of the old version; the questions to registries are asked
// through the Registry interface, so this package itself opens no connection.
package imageupd

import (
	"regexp"
	"strings"
)

// MaxRefLen is the longest image reference that is parsed at all.
const MaxRefLen = 512

var (
	digestRE   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	registryRE = regexp.MustCompile(`^[a-z0-9.:-]{1,253}$`)
	repoRE     = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,254}$`)
	tagRE      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	imageIDRE  = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
)

// Ref is an image reference in full form: "nginx" is docker.io, library/nginx, latest.
type Ref struct {
	Registry string // lowercase host, with port if any: "docker.io", "registry.local:5000"
	Repo     string // "library/nginx"
	Tag      string // "" only when the reference names a digest and no tag
	Digest   string // "sha256:…" or ""
}

// ValidDigest reports whether d is a digest of the form sha256:<64 hex digits>.
func ValidDigest(d string) bool { return digestRE.MatchString(d) }

// ParseRef reads an image reference as Docker writes it. Plain image IDs (sha256:…) and
// anything that is not a reference give false.
func ParseRef(s string) (Ref, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > MaxRefLen || strings.HasPrefix(s, "sha256:") || imageIDRE.MatchString(s) {
		return Ref{}, false
	}
	name, digest, _ := strings.Cut(s, "@")
	if digest != "" && !digestRE.MatchString(digest) {
		return Ref{}, false
	}
	tag := ""
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name, tag = name[:i], name[i+1:]
	}
	r := Ref{Registry: "docker.io", Repo: name, Digest: digest}
	if first, rest, ok := strings.Cut(name, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		r.Registry, r.Repo = strings.ToLower(first), rest
	}
	if r.Registry == "index.docker.io" || r.Registry == "registry-1.docker.io" {
		r.Registry = "docker.io"
	}
	if r.Registry == "docker.io" && !strings.Contains(r.Repo, "/") {
		r.Repo = "library/" + r.Repo
	}
	if !registryRE.MatchString(r.Registry) || !repoRE.MatchString(r.Repo) || (tag != "" && !tagRE.MatchString(tag)) {
		return Ref{}, false
	}
	switch {
	case tag != "":
		r.Tag = tag
	case digest == "":
		r.Tag = "latest"
	}
	return r, true
}

// Name is registry and repository: "docker.io/library/nginx".
func (r Ref) Name() string { return r.Registry + "/" + r.Repo }

// String is the reference in full form: "docker.io/library/nginx:latest", with "@digest"
// when there is one.
func (r Ref) String() string {
	s := r.Name()
	if r.Tag != "" {
		s += ":" + r.Tag
	}
	if r.Digest != "" {
		s += "@" + r.Digest
	}
	return s
}

// WithTag is the reference with another tag and without a digest.
func (r Ref) WithTag(tag string) Ref { return Ref{Registry: r.Registry, Repo: r.Repo, Tag: tag} }
