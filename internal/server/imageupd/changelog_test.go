package imageupd

import "testing"

func TestValidLink(t *testing.T) {
	for s, want := range map[string]bool{
		"https://github.com/immich-app/immich/releases": true,
		"http://wiki.example.org/changes#v2":            true,
		"":                                              false,
		"javascript:alert(1)":                           false,
		"https://user:pw@example.org/":                  false,
		"https:example.org":                             false,
		"ftp://example.org/":                            false,
		"//example.org/":                                false,
		"https://example.org/a b":                       false,
		"https://example.org/\n":                        false,
		"https://" + string(make([]byte, 600)):          false,
	} {
		if ValidLink(s) != want {
			t.Errorf("ValidLink(%q) = %v", s, !want)
		}
	}
}

func TestNormalizePattern(t *testing.T) {
	for in, want := range map[string]string{
		"nginx":                     "docker.io/library/nginx",
		"grafana/*":                 "docker.io/grafana/*",
		"ghcr.io/immich-app/*":      "ghcr.io/immich-app/*",
		"registry.local:5000/app":   "registry.local:5000/app",
		"localhost/app":             "localhost/app",
		"index.docker.io/library/*": "docker.io/library/*",
		"docker.io/nginx":           "docker.io/library/nginx",
		"index.docker.io/redis":     "docker.io/library/redis",
	} {
		if got := NormalizePattern(in); got != want {
			t.Errorf("NormalizePattern(%q) = %q, want %q", in, got, want)
		}
	}
	for p, want := range map[string]bool{"nginx": true, "ghcr.io/*/*": true, "Nginx": false, "[a-": false, "a b": false, "": false, "nginx\n": false} {
		if ValidPattern(p) != want {
			t.Errorf("ValidPattern(%q) = %v", p, !want)
		}
	}
}

func TestReleasePage(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/immich-app/immich":     "https://github.com/immich-app/immich/releases",
		"https://github.com/immich-app/immich.git": "https://github.com/immich-app/immich/releases",
		"https://GitHub.com/traefik/traefik/":      "https://github.com/traefik/traefik/releases",
		"https://codeberg.org/forgejo/forgejo":     "https://codeberg.org/forgejo/forgejo/releases",
		"https://gitea.com/gitea/runner":           "https://gitea.com/gitea/runner/releases",
		"https://gitlab.com/group/sub/project":     "https://gitlab.com/group/sub/project/-/releases",
		"https://github.com/immich-app":            "",
		"https://github.com/a/b/tree/main":         "",
		"http://github.com/a/b":                    "",
		"https://example.org/a/b":                  "",
		"https://github.com/a/b?x=1":               "",
		"https://github.com/a/%2e%2e":              "",
		"https://github.com/a/b\"><script>":        "",
		"":                                         "",
	} {
		if got := ReleasePage(in); got != want {
			t.Errorf("ReleasePage(%q) = %q, want %q", in, got, want)
		}
	}
}

// D-77, D-139: the label wins, then the first matching rule, then the release page; a
// self-built image gets no release page of its base.
func TestChangelog(t *testing.T) {
	ref, _ := ParseRef("ghcr.io/immich-app/immich-server:v1.2")
	nginx, _ := ParseRef("nginx:1.27")
	rules := []ChangelogRule{
		{Image: "nginx", URL: "https://nginx.org/en/CHANGES"},
		{Image: "ghcr.io/immich-app/*", URL: "https://immich.app/changes"},
		{Image: "ghcr.io/*/*", URL: "https://example.org/never"},
	}
	src := map[string]string{LabelSource: "https://github.com/immich-app/immich"}
	cases := []struct {
		labels map[string]string
		ref    Ref
		local  bool
		want   string
	}{
		{map[string]string{LabelChangelog: "https://own.example/log", LabelSource: "https://github.com/a/b"}, ref, false, "https://own.example/log"},
		{map[string]string{LabelChangelog: "javascript:alert(1)"}, nginx, false, "https://nginx.org/en/CHANGES"},
		{src, ref, false, "https://immich.app/changes"},
		{nil, ref, true, "https://immich.app/changes"},
		{src, Ref{}, false, "https://github.com/immich-app/immich/releases"},
		{map[string]string{LabelSource: "https://github.com/docker-library/python"}, Ref{}, true, ""},
		{nil, Ref{Registry: "quay.io", Repo: "x/y"}, false, ""},
	}
	for i, c := range cases {
		if got := Changelog(c.labels, c.ref, c.local, rules); got != c.want {
			t.Errorf("case %d: %q, want %q", i, got, c.want)
		}
	}
	if got := Changelog(src, ref, false, nil); got != "https://github.com/immich-app/immich/releases" {
		t.Errorf("without rules: %q", got)
	}
}
