package routes

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/yamlx"
)

// Configuration files of proxies from the repository (D-63, D-116). The stack folder of a
// proxy comes from its Compose label com.docker.compose.project.working_dir: the parent of it
// is the stacks directory of the host. A bind mount below that parent maps to the same path
// below <agent>/ in the repository. The server reads only Git objects of a fixed commit and
// only inside the folder of the agent; a mount elsewhere stays "not evaluated".

// Notes on a configuration file (FileStatus.Note), translated by the UI.
const (
	NoteMissing     = "file.missing"     // not in the repository (yet): B1, or commit it by hand
	NoteOutside     = "file.outside"     // the mount is not below the stack folder, or there is no Compose label
	NoteUnsupported = "file.unsupported" // a format rosdock does not read, such as TOML
	NoteInvalid     = "file.invalid"     // the file cannot be read as YAML
	NoteTooMany     = "file.too_many"
)

// MaxProxyFiles bounds the files read for one proxy.
const MaxProxyFiles = 64

// fileLimits bound a configuration file: small, little nesting.
var fileLimits = yamlx.Limits{MaxBytes: 1 << 20, MaxDepth: 32, MaxNodes: 100_000}

// stackFolder is the form of a stack folder in the repository (architecture 6.1); folders
// that start with "_" hold rosdock's own files and secrets and are never read as a proxy file.
var stackFolder = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// repoPath maps the path p inside container c to a path in the repository. It returns the
// path, or "" and a note.
func (h *host) repoPath(c *protocol.Container, p string) (string, string) {
	p = path.Clean(p)
	var m *protocol.Mount
	for i := range c.Mounts {
		x := &c.Mounts[i]
		d := path.Clean(x.Destination)
		if x.Type == "bind" && (p == d || strings.HasPrefix(p, strings.TrimSuffix(d, "/")+"/")) && (m == nil || len(d) > len(path.Clean(m.Destination))) {
			m = x
		}
	}
	if m == nil {
		return "", NoteMissing
	}
	src := path.Join(m.Source, strings.TrimPrefix(p, path.Clean(m.Destination)))
	wd := path.Clean(c.Labels["com.docker.compose.project.working_dir"])
	if !strings.HasPrefix(wd, "/") || wd == "/" || !strings.HasPrefix(src, "/") {
		return "", NoteOutside
	}
	rel, ok := strings.CutPrefix(src, path.Dir(wd)+"/")
	if path.Dir(wd) == "/" {
		rel, ok = strings.CutPrefix(src, "/")
	}
	if !ok || rel == "" {
		return "", NoteOutside
	}
	first, _, _ := strings.Cut(rel, "/")
	if !stackFolder.MatchString(first) {
		return "", NoteOutside
	}
	for _, el := range strings.Split(rel, "/") {
		if strings.HasPrefix(el, ".env") || protocol.EnvFile(el) || el == ".." {
			return "", NoteOutside // secrets of a stack (6.8) are never read as proxy files
		}
	}
	return h.in.Agent + "/" + rel, ""
}

// readFiles returns the files of the repository at or below the path p inside container c,
// with a status for each mount that was looked at.
func (h *host) readFiles(c *protocol.Container, p string) (map[string][]byte, FileStatus) {
	st := FileStatus{Mount: p}
	rp, note := h.repoPath(c, p)
	if rp == "" {
		st.Note = note
		return nil, st
	}
	st.Path = rp
	if h.in.Files == nil {
		st.Note = NoteMissing
		return nil, st
	}
	files := h.in.Files.Below(rp)
	if len(files) == 0 {
		st.Note = NoteMissing
		return nil, st
	}
	if len(files) > MaxProxyFiles {
		st.Note = NoteTooMany
		return nil, st
	}
	st.Read = true
	return files, st
}

// node helpers: Traefik reads its keys without regard to case.
func get(n *yaml.Node, key string) *yaml.Node {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		n = n.Content[0]
	}
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if strings.EqualFold(n.Content[i].Value, key) {
			return n.Content[i+1]
		}
	}
	return nil
}

func str(n *yaml.Node) string {
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return n.Value
}

func list(n *yaml.Node) []string {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.ScalarNode {
		return splitList(n.Value)
	}
	var out []string
	if n.Kind == yaml.SequenceNode {
		for _, c := range n.Content {
			if c.Kind == yaml.ScalarNode {
				out = append(out, c.Value)
			}
		}
	}
	return out
}

// pairs returns the entries of a mapping in the order of the file.
func pairs(n *yaml.Node) [][2]*yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	out := make([][2]*yaml.Node, 0, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		out = append(out, [2]*yaml.Node{n.Content[i], n.Content[i+1]})
	}
	return out
}

// isYAML tells the formats rosdock reads by the name of a file.
func isYAML(p string) bool {
	return strings.HasSuffix(p, ".yml") || strings.HasSuffix(p, ".yaml")
}

// staticConfig is what rosdock reads from Traefik's static configuration file.
type staticConfig struct {
	entrypoints    map[string]int
	fileDirectory  string
	fileName       string
	exposedDefault *bool
	internal       internalUse
}

// staticPlaces gives the places where Traefik looks for its static file, in its order: the file
// of --configFile, else traefik.toml, .yaml and .yml in /etc/traefik, $XDG_CONFIG_HOME,
// $HOME/.config and the working directory. A place that rosdock cannot work out, such as the home
// of another user, is left out.
func staticPlaces(c *protocol.Container, configFile string) []string {
	wd := cmp.Or(c.WorkingDir, "/")
	abs := func(f string) string {
		if !path.IsAbs(f) {
			f = path.Join(wd, f)
		}
		return path.Clean(f)
	}
	if configFile != "" {
		return []string{abs(configFile)}
	}
	env := map[string]string{}
	for _, e := range c.Env {
		if k, v, ok := strings.Cut(e, "="); ok {
			env[k] = v
		}
	}
	bases := []string{"/etc/traefik", env["XDG_CONFIG_HOME"]}
	if home, ok := env["HOME"]; ok {
		bases = append(bases, path.Join(home, ".config"))
	} else if c.User == "" || c.User == "root" || c.User == "0" || strings.HasPrefix(c.User, "0:") || strings.HasPrefix(c.User, "root:") {
		bases = append(bases, "/root/.config")
	}
	bases = append(bases, wd)
	var out []string
	for _, b := range bases {
		for _, ext := range []string{".toml", ".yaml", ".yml"} {
			if f := abs(path.Join("/", b, "traefik"+ext)); !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	return out
}

// mountedOther reports whether a mount that rosdock cannot read, such as a volume, covers p.
func mountedOther(c *protocol.Container, p string) bool {
	for _, m := range c.Mounts {
		d := path.Clean(m.Destination)
		if m.Type != "bind" && (p == d || strings.HasPrefix(p, strings.TrimSuffix(d, "/")+"/")) {
			return true
		}
	}
	return false
}

// staticTraefik reads Traefik's static configuration from the repository, at the first place of
// staticPlaces it finds (D-116). It adds the file provider and exposedByDefault to the arguments,
// which win if both name them. sure is false if the proxy may have a static file that rosdock did
// not read: one it cannot read, or one at an earlier place that a folder of the repository without
// the file or a volume is mounted at.
func (h *host) staticTraefik(p *proxyState, a *traefikArgs) (eps map[string]int, sure bool) {
	sure = true
	for _, f := range staticPlaces(p.c, a.configFile) {
		files, st := h.readFiles(p.c, f)
		if st.Note == NoteMissing && a.configFile == "" {
			// The default places are only tried. One that a folder of the repository or a
			// volume is mounted at may hold the file on the host while the repository does not.
			sure = sure && st.Path == "" && !mountedOther(p.c, f)
			continue
		}
		if st.Read && !isYAML(f) {
			st.Read, st.Note = false, NoteUnsupported
		}
		var sc *staticConfig
		if st.Read {
			sc = parseStatic(files[st.Path])
			if sc == nil {
				st.Read, st.Note = false, NoteInvalid
			}
		}
		p.Files = append(p.Files, st)
		if sc == nil {
			return nil, false
		}
		if a.fileDirectory == "" && a.fileName == "" {
			a.fileDirectory, a.fileName = sc.fileDirectory, sc.fileName
		}
		if sc.exposedDefault != nil && !a.exposedSet {
			a.exposedDefault = *sc.exposedDefault
		}
		a.fileInternal = sc.internal.on()
		// A default place before this one may hold a file on the host that Traefik reads
		// instead: then rosdock is not sure either.
		return sc.entrypoints, sure
	}
	return nil, sure
}

func parseStatic(data []byte) *staticConfig {
	doc, err := yamlx.Parse(data, fileLimits)
	if err != nil {
		return nil
	}
	sc := &staticConfig{entrypoints: map[string]int{}}
	for _, kv := range pairs(get(doc, "entryPoints")) {
		// As written: Traefik compares the names of entry points exactly (D-190).
		sc.entrypoints[kv[0].Value] = addressPort(str(get(kv[1], "address")))
	}
	file := get(get(doc, "providers"), "file")
	sc.fileDirectory, sc.fileName = str(get(file, "directory")), str(get(file, "filename"))
	if v := get(get(get(doc, "providers"), "docker"), "exposedByDefault"); v != nil {
		b := !strings.EqualFold(str(v), "false")
		sc.exposedDefault = &b
	}
	if v := get(get(doc, "api"), "insecure"); v != nil {
		sc.internal.set("api.insecure", str(v))
	}
	if v := get(get(get(doc, "providers"), "rest"), "insecure"); v != nil {
		sc.internal.set("providers.rest.insecure", str(v))
	}
	for _, sec := range []struct {
		key  string
		node *yaml.Node
	}{{"ping", get(doc, "ping")}, {"metrics.prometheus", get(get(doc, "metrics"), "prometheus")}} {
		switch {
		case sec.node == nil:
		case sec.node.Kind == yaml.ScalarNode && sec.node.Tag != "!!null":
			sc.internal.set(sec.key, sec.node.Value) // ping: false
		default:
			sc.internal.set(sec.key, "true")
			for _, kv := range pairs(sec.node) {
				sc.internal.set(sec.key+"."+strings.ToLower(kv[0].Value), str(kv[1]))
			}
		}
	}
	return sc
}

// dynamicTraefik reads Traefik's dynamic configuration files from the repository: the file
// provider's directory (with its subfolders) or file.
func (h *host) dynamicTraefik(p *proxyState, a *traefikArgs) *traefikConf {
	where := a.fileDirectory
	if where == "" {
		where = a.fileName
	}
	if where == "" {
		return nil
	}
	files, st := h.readFiles(p.c, where)
	t := &traefikConf{middlewares: map[string]*middleware{}, services: map[string]*service{}, tlsOptions: map[string]bool{}}
	if !st.Read {
		t.files = append(t.files, st)
		return t
	}
	paths := make([]string, 0, len(files))
	for f := range files {
		paths = append(paths, f)
	}
	sort.Strings(paths)
	for _, f := range paths {
		fs := FileStatus{Mount: path.Join(where, strings.TrimPrefix(f, st.Path)), Path: f, Read: true}
		switch {
		case !isYAML(f) && strings.HasSuffix(f, ".toml"):
			fs.Read, fs.Note = false, NoteUnsupported
		case !isYAML(f):
			continue // certificates and other files next to the configuration
		default:
			if !parseDynamic(files[f], f, t) {
				fs.Read, fs.Note = false, NoteInvalid
			}
		}
		t.files = append(t.files, fs)
	}
	t.byFile = true
	return t
}

// parseDynamic adds the routers, middlewares, services and TLS options of one dynamic file.
// Traefik's templates ({{ … }}) make a file unreadable as YAML; it is then not evaluated.
func parseDynamic(data []byte, file string, t *traefikConf) bool {
	doc, err := yamlx.Parse(data, fileLimits)
	if err != nil {
		return false
	}
	for _, proto := range []string{"http", "tcp", "udp"} {
		sec := get(doc, proto)
		for _, kv := range pairs(get(sec, "routers")) {
			r := kv[1]
			t.routers = append(t.routers, &router{proto: proto, name: kv[0].Value, provider: "file", file: file,
				rule: str(get(r, "rule")), middlewares: strings.Join(list(get(r, "middlewares")), ","),
				entrypoints: strings.Join(list(get(r, "entryPoints")), ","), service: str(get(r, "service")),
				priority: str(get(r, "priority")), tlsOptions: str(get(get(r, "tls"), "options")),
				tls: get(r, "tls") != nil, certResolver: str(get(get(r, "tls"), "certResolver"))})
		}
		for _, kv := range pairs(get(sec, "middlewares")) {
			if tvs := pairs(kv[1]); len(tvs) > 0 { // one type per middleware
				tv := tvs[0]
				m := &middleware{typ: strings.ToLower(tv[0].Value)}
				switch m.typ {
				case "forwardauth":
					m.address = str(get(tv[1], "address"))
				case "chain":
					m.chain = list(get(tv[1], "middlewares"))
				case "plugin":
					if plugin := get(tv[1], "sablier"); plugin != nil {
						m.sablier = &sablierUse{}
						for _, o := range pairs(plugin) {
							m.sablier.set(o[0].Value, strings.Join(list(o[1]), ","))
						}
					}
				case "ipallowlist", "ipwhitelist":
					m.ranges, m.ipStrategy = list(get(tv[1], "sourceRange")), get(tv[1], "ipStrategy") != nil
				}
				t.middlewares[kv[0].Value+"@file"] = m
			}
		}
		for _, kv := range pairs(get(sec, "services")) {
			s := &service{}
			if servers := get(get(kv[1], "loadBalancer"), "servers"); servers != nil && servers.Kind == yaml.SequenceNode && len(servers.Content) > 0 {
				s.url = str(get(servers.Content[0], "url"))
				if s.url == "" {
					s.url = str(get(servers.Content[0], "address"))
					if s.url != "" {
						s.url = "tcp://" + s.url
					}
				}
			}
			t.services[kv[0].Value+"@file"] = s
		}
	}
	for _, kv := range pairs(get(get(doc, "tls"), "options")) {
		typ := strings.ToLower(str(get(get(kv[1], "clientAuth"), "clientAuthType")))
		t.tlsOptions[kv[0].Value+"@file"] = typ == "requireandverifyclientcert"
	}
	return true
}
