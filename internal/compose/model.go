package compose

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/rosdock/rosdock/internal/protocol"
)

// Model is what rosdock needs of the output of `docker compose config --format json`. It
// never keeps the environment of the services: that output holds the values of the
// variables and of the env files, which must not leave the host (D-183).
type Model struct {
	Name     string             // the project name Compose chose (D-182)
	Services map[string]Service // by name
	// External networks and volumes, by the names Docker knows them under (D-180).
	ExternalNetworks []string
	ExternalVolumes  []string
	// Writable are the folders and files of the stack that a container may write, as absolute
	// paths of the host: what a service mounts without read_only, and what Parse was told the
	// running containers write. A link can appear below them at any time (D-183).
	Writable []string
	// EnvFiles are the env and label files of the services, relative to the stack, as Compose
	// resolves them; they must be files of the payload (D-183).
	EnvFiles []string
}

// Service is one service of a model.
type Service struct {
	Build bool // it has a build section
	// Mounts are the folders and files of the host the service sees, as absolute paths: bind
	// mounts, local volumes bound to a folder, and the files of configs and secrets (D-178).
	Mounts []string
}

// raw mirrors the parts of the output that rosdock reads; everything else is passed over.
type raw struct {
	Name     string                `json:"name"`
	Services map[string]rawService `json:"services"`
	Networks map[string]rawObject  `json:"networks"`
	Volumes  map[string]rawObject  `json:"volumes"`
	Configs  map[string]rawObject  `json:"configs"`
	Secrets  map[string]rawObject  `json:"secrets"`
}

type rawObject struct {
	Name       string            `json:"name"`
	External   bool              `json:"external"`
	Driver     string            `json:"driver"`
	DriverOpts map[string]string `json:"driver_opts"`
	File       string            `json:"file"`
	// Environment is the variable a secret takes its value from.
	Environment string `json:"environment"`
}

type rawService struct {
	EnvFile           []rawEnvFile              `json:"env_file"`
	LabelFile         []string                  `json:"label_file"`
	Build             *rawBuild                 `json:"build"`
	Provider          jsontext.Value            `json:"provider"`
	Privileged        bool                      `json:"privileged"`
	PostStart         []rawHook                 `json:"post_start"`
	PreStop           []rawHook                 `json:"pre_stop"`
	UseAPISocket      bool                      `json:"use_api_socket"`
	Gpus              []jsontext.Value          `json:"gpus"`
	Deploy            *rawDeploy                `json:"deploy"`
	Networks          map[string]jsontext.Value `json:"networks"`
	CapAdd            []string                  `json:"cap_add"`
	Devices           []rawDevice               `json:"devices"`
	DeviceCgroupRules []string                  `json:"device_cgroup_rules"`
	NetworkMode       string                    `json:"network_mode"`
	Pid               string                    `json:"pid"`
	Ipc               string                    `json:"ipc"`
	Uts               string                    `json:"uts"`
	UsernsMode        string                    `json:"userns_mode"`
	Cgroup            string                    `json:"cgroup"`
	SecurityOpt       []string                  `json:"security_opt"`
	Volumes           []rawMount                `json:"volumes"`
	VolumesFrom       []string                  `json:"volumes_from"`
	Configs           []rawRef                  `json:"configs"`
	Secrets           []rawRef                  `json:"secrets"`
}

// rawBuild is the build section of a service. The Compose CLI reads its paths in the container
// of the agent, not on the host, so they must lie inside the stack (D-183).
type rawBuild struct {
	Context            string            `json:"context"`
	Dockerfile         string            `json:"dockerfile"`
	AdditionalContexts map[string]string `json:"additional_contexts"`
	Network            string            `json:"network"`
	Privileged         bool              `json:"privileged"`
	Entitlements       []string          `json:"entitlements"`
	SSH                []string          `json:"ssh"`
	Secrets            []rawRef          `json:"secrets"`
	CacheFrom          []string          `json:"cache_from"`
	CacheTo            []string          `json:"cache_to"`
}

// rawEnvFile is an env file of a service, as `config --no-env-resolution` writes it.
type rawEnvFile struct {
	Path string `json:"path"`
}

// rawHook is a hook of post_start or pre_stop: a command run in the container.
type rawHook struct {
	Privileged bool `json:"privileged"`
}

// rawDeploy holds the devices a service reserves, such as GPUs.
type rawDeploy struct {
	Resources struct {
		Reservations *struct {
			Devices []jsontext.Value `json:"devices"`
		} `json:"reservations"`
	} `json:"resources"`
}

// rawDevice is a device in the long form that Compose writes; older versions wrote strings.
type rawDevice struct {
	Source string
}

func (d *rawDevice) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		d.Source, _, _ = strings.Cut(s, ":")
		return nil
	}
	var o struct {
		Source string `json:"source"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	d.Source = o.Source
	return nil
}

type rawMount struct {
	Type     string `json:"type"`
	Source   string `json:"source"`
	ReadOnly bool   `json:"read_only"`
}

type rawRef struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

// maxModel bounds the output of `compose config` that rosdock reads.
const maxModel = 8 << 20

// Lstat tells whether a path of the host, relative to the folder of the stack, leads through a
// symbolic link. Parse uses it for the paths inside the folder: Docker follows a link, so a
// link inside can lead anywhere.
type Lstat func(rel string) (link bool)

// Parse reads the output of `compose config --no-env-resolution --format json` for the stack in
// the folder dir (absolute, as on the host). Paths in the output are those of folder, where
// Compose ran: the folder of the stack, or the folder of a check (D-183), whose paths Parse
// turns into those of dir. writable are paths of the host that running containers may write;
// those inside the stack count as the mounts without read_only do. Parse returns the model and
// the access to the host that the services get (D-176), sorted. It refuses what Compose would
// read outside the stack in the container of the agent (env and label files, builds, seccomp
// profiles), or below a folder a container may write, where a link could be swapped in after
// the check, and services with a provider.
func Parse(out []byte, folder, dir string, lstat Lstat, writable []string) (Model, []protocol.Access, error) {
	if len(out) > maxModel {
		return Model{}, nil, fmt.Errorf("compose: the output of config is too large")
	}
	var r raw
	if err := json.Unmarshal(out, &r); err != nil {
		return Model{}, nil, fmt.Errorf("compose: cannot read the output of config: %w", err)
	}
	m := Model{Name: r.Name, Services: make(map[string]Service, len(r.Services))}
	for name, n := range r.Networks {
		if n.External {
			m.ExternalNetworks = append(m.ExternalNetworks, nameOf(name, n))
		}
	}
	for name, v := range r.Volumes {
		if v.External {
			m.ExternalVolumes = append(m.ExternalVolumes, nameOf(name, v))
		}
	}
	slices.Sort(m.ExternalNetworks)
	slices.Sort(m.ExternalVolumes)
	// host maps a path of the output to one of the host.
	host := func(p string) string {
		p = path.Clean(p)
		if rel, ok := below(folder, p); ok {
			return path.Join(dir, rel)
		}
		if rel, ok := strings.CutPrefix(p, path.Dir(folder)+"/"); ok && folder != dir {
			return path.Join(path.Dir(dir), rel) // ../other of a check folder is ../other of the stack
		}
		return p
	}
	// What containers may write inside the stack: a link can appear below it (D-183).
	for _, w := range writable {
		if w = path.Clean(w); path.IsAbs(w) {
			if _, ok := below(dir, w); ok {
				m.Writable = append(m.Writable, w)
			}
		}
	}
	for _, s := range r.Services {
		for _, v := range s.Volumes {
			src, rw := "", false
			switch v.Type {
			case "bind":
				src, rw = v.Source, !v.ReadOnly
			case "volume":
				if vol, ok := r.Volumes[v.Source]; ok && localBind(vol) {
					src, rw = vol.DriverOpts["device"], !v.ReadOnly && !optionSet(vol.DriverOpts["o"], "ro")
				}
			}
			if rw && path.IsAbs(src) {
				if hp := host(src); hp != "" {
					if _, ok := below(dir, hp); ok {
						m.Writable = append(m.Writable, hp)
					}
				}
			}
		}
	}
	slices.Sort(m.Writable)
	m.Writable = slices.Compact(m.Writable)
	// outside reports whether the host path p lies outside the stack, leads out through a link,
	// or lies below a folder a container may write, where a link can appear later.
	outside := func(p string) bool {
		rel, ok := below(dir, p)
		return !ok || (rel != "." && lstat != nil && lstat(rel)) || Under(p, m.Writable, false)
	}
	// stackFile checks a path that the Compose CLI reads in the container of the agent: it must
	// lie in the stack, never through a link and never where a container may write.
	stackFile := func(p string) (string, bool) {
		hp := host(p)
		rel, ok := below(dir, hp)
		if !ok || (rel != "." && lstat != nil && lstat(rel)) || Under(hp, m.Writable, true) {
			return "", false
		}
		return rel, true
	}
	var access []protocol.Access
	add := func(svc, kind, detail string) {
		access = append(access, protocol.Access{Service: svc, Kind: kind, Detail: detail})
	}
	for name, s := range r.Services {
		if !protocol.ValidService(name) {
			return Model{}, nil, fmt.Errorf("compose: the service name %q is not one rosdock can handle", name)
		}
		if len(s.Provider) > 0 && string(s.Provider) != "null" {
			// Compose runs the program of a provider itself, here in the container of the agent.
			return Model{}, nil, fmt.Errorf("compose: the service %q has a provider; rosdock does not run providers, as "+
				"Compose would start their program in the container of the agent", name)
		}
		envFiles := make([]string, 0, len(s.EnvFile)+len(s.LabelFile))
		for _, e := range s.EnvFile {
			envFiles = append(envFiles, e.Path)
		}
		for _, f := range slices.Concat(envFiles, s.LabelFile) {
			rel, ok := "", path.IsAbs(f)
			if ok {
				rel, ok = stackFile(f)
			}
			if !ok {
				return Model{}, nil, fmt.Errorf("compose: the service %q reads the file %s, which is outside the folder of the "+
					"stack or in a folder a container may write; rosdock reads env and label files only from the stack", name, f)
			}
			m.EnvFiles = append(m.EnvFiles, rel)
		}
		svc := Service{Build: s.Build != nil}
		if s.Privileged || slices.ContainsFunc(s.PostStart, privilegedHook) || slices.ContainsFunc(s.PreStop, privilegedHook) {
			add(name, protocol.AccessPrivileged, "")
		}
		if s.UseAPISocket {
			add(name, protocol.AccessBind, dockerSocket) // Compose mounts the socket of the daemon
		}
		if len(s.Gpus) > 0 || (s.Deploy != nil && s.Deploy.Resources.Reservations != nil &&
			len(s.Deploy.Resources.Reservations.Devices) > 0) {
			add(name, protocol.AccessDevice, "gpus")
		}
		for key := range s.Networks {
			if n, ok := r.Networks[key]; ok && n.External && nameOf(key, n) == "host" {
				add(name, protocol.AccessNamespace, "network_mode=host")
			}
		}
		if b := s.Build; b != nil {
			if err := buildAccess(name, b, r.Secrets, stackFile, add); err != nil {
				return Model{}, nil, err
			}
		}
		for _, c := range s.CapAdd {
			add(name, protocol.AccessCapability, strings.TrimPrefix(strings.ToUpper(c), "CAP_"))
		}
		for _, d := range s.Devices {
			add(name, protocol.AccessDevice, d.Source)
		}
		for _, rule := range s.DeviceCgroupRules {
			add(name, protocol.AccessDevice, rule)
		}
		for _, ns := range [][2]string{{"network_mode", s.NetworkMode}, {"pid", s.Pid}, {"ipc", s.Ipc}, {"uts", s.Uts},
			{"userns_mode", s.UsernsMode}, {"cgroup", s.Cgroup}} {
			if v := ns[1]; v == "host" || strings.HasPrefix(v, "container:") {
				add(name, protocol.AccessNamespace, ns[0]+"="+v)
			}
		}
		for _, o := range s.SecurityOpt {
			off, profile := securityOption(o)
			if profile != "" {
				if _, inStack := stackFile(profile); !path.IsAbs(profile) || !inStack {
					return Model{}, nil, fmt.Errorf("compose: the service %q takes the security profile %s, which is not a file "+
						"of the stack; the Compose CLI reads it in the container of the agent", name, profile)
				}
			}
			if off {
				add(name, protocol.AccessSecurity, o)
			}
		}
		mount := func(p string) {
			p = host(p)
			svc.Mounts = append(svc.Mounts, p)
			if outside(p) {
				add(name, protocol.AccessBind, p)
			}
		}
		for _, v := range s.Volumes {
			switch v.Type {
			case "bind":
				if path.IsAbs(v.Source) {
					mount(v.Source)
				} else {
					add(name, protocol.AccessBind, v.Source) // a form rosdock does not know counts as outside
				}
			case "volume":
				vol, ok := r.Volumes[v.Source]
				switch {
				case !ok:
				case localBind(vol):
					// A local volume with the option bind is a bind mount by another name.
					dev := vol.DriverOpts["device"]
					if !path.IsAbs(dev) {
						// Compose leaves it as it is, and Docker takes it from the root of the host.
						return Model{}, nil, fmt.Errorf("compose: the volume %q binds the folder %q, which is not an absolute path; "+
							"Docker would take it from the root of the host, not from the stack", v.Source, dev)
					}
					mount(dev)
				default:
					if detail := volumeAccess(v.Source, vol, r.Name); detail != "" {
						add(name, protocol.AccessVolume, detail)
					}
				}
			}
		}
		for _, from := range s.VolumesFrom {
			if c, ok := strings.CutPrefix(from, "container:"); ok {
				add(name, protocol.AccessFrom, c)
			} else if _, inStack := r.Services[strings.Split(from, ":")[0]]; !inStack {
				add(name, protocol.AccessFrom, from)
			}
		}
		files := func(refs []rawRef, defs map[string]rawObject) {
			for _, ref := range refs {
				if o, ok := defs[ref.Source]; ok && path.IsAbs(o.File) {
					mount(o.File)
				}
			}
		}
		files(s.Configs, r.Configs)
		files(s.Secrets, r.Secrets)
		slices.Sort(svc.Mounts)
		svc.Mounts = slices.Compact(svc.Mounts)
		m.Services[name] = svc
	}
	slices.Sort(m.EnvFiles)
	m.EnvFiles = slices.Compact(m.EnvFiles)
	slices.SortFunc(access, protocol.CompareAccess)
	access = slices.Compact(access)
	if len(access) > protocol.MaxAccess {
		return Model{}, nil, fmt.Errorf("compose: more than %d accesses to the host", protocol.MaxAccess)
	}
	for _, a := range access {
		if err := a.Check(); err != nil {
			return Model{}, nil, fmt.Errorf("compose: an access to the host that rosdock cannot show: %v", err)
		}
	}
	return m, access, nil
}

// Under reports whether the path p lies below one of roots, or is one of them if equal is set.
func Under(p string, roots []string, equal bool) bool {
	for _, r := range roots {
		if rel, ok := below(r, p); ok && (equal || rel != ".") {
			return true
		}
	}
	return false
}

// localBind reports whether a volume is a local volume bound to a folder of the host.
func localBind(v rawObject) bool {
	return !v.External && (v.Driver == "" || v.Driver == "local") && (optionSet(v.DriverOpts["o"], "bind") || optionSet(v.DriverOpts["o"], "rbind"))
}

// volumeAccess returns what a named volume other than a bound folder reaches, or "": an
// external volume, a volume of another project (by its name), one of another driver, and a
// local one that mounts a device or a file system of the host (D-176). Volumes on tmpfs or on a
// network share (NFS, CIFS) reach nothing of the host.
func volumeAccess(key string, v rawObject, project string) string {
	name := nameOf(key, v)
	switch {
	case v.External:
		return name
	case v.Driver != "" && v.Driver != "local":
		return name + " (driver " + v.Driver + ")"
	case len(v.DriverOpts) > 0:
		switch v.DriverOpts["type"] {
		case "tmpfs", "nfs", "nfs4", "cifs", "smb3":
			return ""
		}
		return name + " (type " + v.DriverOpts["type"] + ", device " + v.DriverOpts["device"] + ")"
	case name != project+"_"+key:
		return name // Compose takes a volume of that name that exists, also one of another stack
	}
	return ""
}

// securityOption reports whether an option of security_opt weakens a protection, and the file of
// a seccomp profile it names, which the Compose CLI reads. Every option of label counts, as
// does a seccomp or AppArmor profile other than the default.
func securityOption(o string) (off bool, profile string) {
	key, val := o, ""
	if i := strings.IndexAny(o, ":="); i >= 0 {
		key, val = o[:i], o[i+1:]
	}
	switch key {
	case "label":
		return true, ""
	case "seccomp":
		switch val {
		case "builtin", "default":
			return false, ""
		case "unconfined":
			return true, ""
		}
		return true, val
	case "apparmor":
		return val != "docker-default", ""
	case "systempaths":
		return val == "unconfined", ""
	case "writable-cgroups":
		return val != "false", ""
	}
	return false, ""
}

// dockerSocket is the socket of the daemon that use_api_socket mounts.
const dockerSocket = "/var/run/docker.sock"

func privilegedHook(h rawHook) bool { return h.Privileged }

// buildAccess adds the access a build gains, and refuses a build that reads a path outside the
// stack: the Compose CLI reads the context, the Dockerfile, additional contexts, SSH keys, build
// secrets and local caches in the container of the agent, whose other files are the agent's own
// (D-183). With buildx, Compose grants exactly these paths with --allow fs.read and fs.write,
// and passes the entitlements of the build on as --allow; buildx reads secrets, SSH keys and
// caches as lists of key=value fields, so rosdock reads them the same way.
func buildAccess(svc string, b *rawBuild, secrets map[string]rawObject, stackFile func(string) (string, bool),
	add func(svc, kind, detail string)) error {
	if b.Privileged {
		add(svc, protocol.AccessPrivileged, "")
	}
	if b.Network == "host" || strings.HasPrefix(b.Network, "container:") {
		add(svc, protocol.AccessNamespace, "build.network="+b.Network)
	}
	for _, e := range b.Entitlements {
		switch e {
		case "security.insecure":
			add(svc, protocol.AccessPrivileged, "")
		case "network.host":
			add(svc, protocol.AccessSecurity, "build.entitlement="+e)
		default:
			// fs.read=/data would hand the build the files of the agent, which no confirmation allows.
			return fmt.Errorf("compose: the service %q builds with the entitlement %q; rosdock allows only network.host and "+
				"security.insecure, as Compose passes it on to buildx", svc, e)
		}
	}
	inside := func(what, p string) error {
		if _, ok := stackFile(p); !ok {
			return fmt.Errorf("compose: the service %q builds with %s %s, which is outside the folder of the stack or in a "+
				"folder a container may write; rosdock builds only from files of the stack", svc, what, p)
		}
		return nil
	}
	// local is a path of the build: absolute, as Compose writes it. Anything else that is not an
	// address counts as outside.
	local := func(what, v string) error {
		if v == "" || remote(v) {
			return nil
		}
		if p, ok := strings.CutPrefix(v, "oci-layout://"); ok {
			p, _, _ = strings.Cut(p, "@")
			v = p
		}
		if !path.IsAbs(v) {
			return fmt.Errorf("compose: the service %q builds with %s %q, a form rosdock does not know", svc, what, v)
		}
		return inside(what, v)
	}
	// field is a value that Compose writes into such a list: a comma, an equals sign, a quote or a
	// line break would start another field, such as a second src, that rosdock does not check.
	field := func(what, v string) error {
		if strings.ContainsAny(v, ",=\"'\r\n") {
			return fmt.Errorf("compose: the service %q builds with %s %q, which holds a comma, an equals sign, a quote or a "+
				"line break; buildx would read it as more than one setting", svc, what, v)
		}
		return nil
	}
	if err := local("the context", b.Context); err != nil {
		return err
	}
	// An absolute Dockerfile is read from the container of the agent also with a remote context.
	if b.Dockerfile != "" && (path.IsAbs(b.Context) || path.IsAbs(b.Dockerfile)) {
		f := b.Dockerfile
		if !path.IsAbs(f) {
			f = path.Join(b.Context, f)
		}
		if err := inside("the Dockerfile", f); err != nil {
			return err
		}
	}
	for _, k := range sortedKeys(b.AdditionalContexts) {
		if err := local("the context "+k, b.AdditionalContexts[k]); err != nil {
			return err
		}
	}
	for _, e := range b.SSH {
		if strings.ContainsAny(e, "\"'\r\n") {
			return field("the SSH key", e)
		}
		_, paths, ok := strings.Cut(e, "=")
		if !ok {
			continue // the SSH agent of the environment: SSH_AUTH_SOCK, which no build secret may set
		}
		for p := range strings.SplitSeq(paths, ",") {
			if err := local("the SSH key", p); err != nil {
				return err
			}
		}
	}
	for _, ref := range b.Secrets {
		// Compose writes id=<target>,type=file,src=<file> or id=<target>,type=env,env=<variable>.
		for _, v := range []string{ref.Source, ref.Target} {
			if err := field("the secret", v); err != nil {
				return err
			}
		}
		o := secrets[ref.Source]
		if err := field("the variable of the secret "+ref.Source, o.Environment); err != nil {
			return err
		}
		if o.Environment != "" && steersBuild(o.Environment) {
			return fmt.Errorf("compose: the service %q builds with the secret %s from the variable %s; Compose sets it for buildx, "+
				"and that variable would change what buildx, BuildKit or git do, so rosdock does not take it", svc, ref.Source, o.Environment)
		}
		if o.Environment == "" && o.File != "" {
			if err := field("the secret "+ref.Source, o.File); err != nil {
				return err
			}
			if err := local("the secret "+ref.Source, o.File); err != nil {
				return err
			}
		}
	}
	// buildx reads a cache as CSV with keys in any case: quotes and line breaks are refused, and
	// every src and dest, however written, must lie inside the stack.
	for _, c := range slices.Concat(b.CacheFrom, b.CacheTo) {
		if strings.ContainsAny(c, "\"'\r\n") {
			return fmt.Errorf("compose: the service %q builds with the cache %q, which holds a quote or a line break; "+
				"rosdock cannot tell which paths buildx would read from it", svc, c)
		}
		for part := range strings.SplitSeq(c, ",") {
			k, v, _ := strings.Cut(part, "=")
			if k = strings.ToLower(strings.TrimSpace(k)); k == "src" || k == "dest" {
				if err := local("the cache", v); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// steersBuild reports whether a variable, set for buildx because a build secret takes its value
// from it, would change what buildx, BuildKit or the git it runs do: the search path, the home and
// temporary folders, the loader, git, the SSH agent, proxies, the settings of Docker and its
// builders, tracing and certificates. Names are compared in upper case.
func steersBuild(name string) bool {
	n := strings.ToUpper(name)
	switch n {
	case "PATH", "HOME", "TMPDIR", "SUDO_UID", "SSH_AUTH_SOCK", "SHELL", "IFS":
		return true
	}
	for _, pre := range []string{"LD_", "GIT_", "XDG_", "BUILDKIT_", "BUILDX_", "DOCKER_", "COMPOSE_", "EXPERIMENTAL_", "OTEL_", "SSL_CERT_", "GODEBUG", "GOMAXPROCS"} {
		if strings.HasPrefix(n, pre) {
			return true
		}
	}
	return strings.HasSuffix(n, "_PROXY")
}

// remote reports whether a context of a build is an address, an image or another service,
// none of which is read from the files of the agent.
func remote(v string) bool {
	for _, pre := range []string{"docker-image://", "service:", "target:", "https://", "http://", "git://", "ssh://", "git@"} {
		if strings.HasPrefix(v, pre) {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// optionSet reports whether the comma separated mount options o hold opt.
func optionSet(o, opt string) bool {
	for part := range strings.SplitSeq(o, ",") {
		if strings.TrimSpace(part) == opt {
			return true
		}
	}
	return false
}

// nameOf is the name Docker knows a network or volume under.
func nameOf(key string, o rawObject) string {
	if o.Name != "" {
		return o.Name
	}
	return key
}

// below returns p relative to dir if p is dir or lies inside it.
func below(dir, p string) (string, bool) {
	if p == dir {
		return ".", true
	}
	rel, ok := strings.CutPrefix(p, dir+"/")
	return rel, ok && rel != ""
}
