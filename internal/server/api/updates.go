package api

import (
	"cmp"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/agents"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/imageupd"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/updates"
)

// Error codes of the endpoints of stage A4.4, translated by the UI.
const (
	CodeUpdatesOff     = "updates.off"
	CodeUpdatesRunning = "updates.running"
	CodeUpdatesTooSoon = "updates.too_soon"
	// CodeUpdatesRefsInvalid: the list of references to check is empty, too long or holds
	// something that is no image reference.
	CodeUpdatesRefsInvalid = "updates.refs_invalid"
)

// maxCheckRefs is how many references one request may ask to check.
const maxCheckRefs = 64

// Updates are the endpoints of the image updates (stage A4.4, D-129).
type Updates struct {
	Svc  *updates.Service
	Reg  *agents.Registry
	View *View // for writing the settings
	Log  *slog.Logger
}

// HostImages is what the update service reads of a host. A host that delivered a state has
// a known image list, even an empty one.
func HostImages(hs agents.HostState) updates.HostImages {
	h := updates.HostImages{Name: hs.Info.Name}
	if s := hs.Stacks.Scan; s != nil && s.Problem == "" {
		h.StacksDir = s.Dir
	}
	if o := hs.Objects; o != nil {
		h.Containers, h.Images = o.Containers, o.Images
		if h.Images == nil {
			h.Images = []protocol.Image{}
		}
		if o.Host != nil {
			h.Arch = o.Host.Architecture
		}
	}
	return h
}

// stateOrder sorts states by how much they need an action, as in the old version.
var stateOrder = []string{imageupd.StateUpdate, imageupd.StateMoved, imageupd.StateNewer, imageupd.StateError, imageupd.StateOK,
	imageupd.StatePending, imageupd.StateLocal, imageupd.StatePinned, imageupd.StateSkip, imageupd.StateNoCheck, imageupd.StateOff,
	imageupd.StateUnknown, imageupd.StateNone}

// actionStates ask for something to be done: a new image, a pulled one, a higher tag.
var actionStates = []string{imageupd.StateUpdate, imageupd.StateMoved, imageupd.StateNewer}

func stateRank(s string) int {
	if i := slices.Index(stateOrder, s); i >= 0 {
		return i
	}
	return len(stateOrder)
}

// UpdateContainer is a container in a group of the update page.
type UpdateContainer struct {
	Host    string          `json:"host"`
	Site    string          `json:"site,omitempty"`
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Image   string          `json:"image"` // as the container names it
	Project string          `json:"project,omitempty"`
	Service string          `json:"service,omitempty"`
	State   string          `json:"state"` // of the container
	Update  imageupd.Status `json:"update"`
	// Stale: the image is up to date, but its newest version is older than
	// updates.stale_after_days (no update for a long time).
	Stale bool `json:"stale,omitzero"`
	// Command updates the image of this container in its stack, only with an update or a
	// pulled image (D-141, D-142); CommandFor names the containers it recreates.
	Command    string   `json:"command,omitempty"`
	CommandFor []string `json:"command_for,omitempty"`
	// CommandThere is the command without ssh, when Command starts with it (D-145).
	CommandThere string `json:"command_there,omitempty"`
	// CommandFrom says where a command of one's own comes from: "rule", "host" or "label"; empty
	// for the fixed Compose command.
	CommandFrom string `json:"command_from,omitempty"`
}

// UpdateCounts are the counts of the update page: those of updates.Count and the containers
// without an update for a long time.
type UpdateCounts struct {
	updates.Counts
	Stale int `json:"stale"`
}

// UpdateGroup are the containers of one image (or one base).
type UpdateGroup struct {
	Image      string            `json:"image"` // the reference checked; for a base, the base
	Base       bool              `json:"base"`
	State      string            `json:"state"` // the state that needs the most action
	Newer      string            `json:"newer,omitempty"`
	Checked    time.Time         `json:"checked,omitzero"`
	Error      string            `json:"error,omitempty"`
	Commands   []ImageCommand    `json:"commands,omitempty"` // one per stack with an update
	Containers []UpdateContainer `json:"containers"`
}

// ImageCommand updates one image in one stack by hand until rosdock does it itself (D-142):
// all containers of the stack that use it, the others stay as they are.
type ImageCommand struct {
	Host       string   `json:"host"`
	Project    string   `json:"project,omitempty"`
	Containers []string `json:"containers"` // the containers it is for
	Command    string   `json:"command"`
	// CommandThere is the command without ssh, when Command starts with it (D-145).
	CommandThere string `json:"command_there,omitempty"`
	// CommandFrom is "rule", "host" or "label" for a command of one's own (D-141), empty for the
	// fixed Compose command.
	CommandFrom string `json:"command_from,omitempty"`
	// Stack: the stack has a command of its own and is only updated as a whole.
	Stack bool `json:"stack,omitzero"`
}

// UpdateStack are the containers of one Compose stack on one host (D-139); the containers
// of a host outside any stack form one more with an empty project. An image used in several
// stacks shows in each.
type UpdateStack struct {
	Host        string `json:"host"`
	Site        string `json:"site,omitempty"`
	Project     string `json:"project,omitempty"`
	State       string `json:"state"`             // the state that needs the most action
	Command     string `json:"command,omitempty"` // only with an update or a pulled image
	CommandFrom string `json:"command_from,omitempty"`
	// CommandThere is the command without ssh, when Command starts with it (D-145).
	CommandThere string            `json:"command_there,omitempty"`
	Containers   []UpdateContainer `json:"containers"` // most action first
}

// UpdatesPage is the answer of GET /api/updates.
type UpdatesPage struct {
	// Access is how a person gets to the hosts that have it set (D-145).
	Access map[string]HostAccess `json:"access"`
	Meta   updates.Meta          `json:"meta"`
	Counts UpdateCounts          `json:"counts"`
	Groups []UpdateGroup         `json:"groups"` // most action first
	Stacks []UpdateStack         `json:"stacks"` // most action first
}

// List is GET /api/updates: every container grouped by its image (prompt 9) and by its
// stack (D-139).
func (u *Updates) List(w http.ResponseWriter, _ *http.Request) {
	cfg := u.Reg.Config()
	out := UpdatesPage{Access: map[string]HostAccess{}, Meta: u.Svc.Meta(), Groups: []UpdateGroup{}, Stacks: []UpdateStack{}}
	groups := map[string]*UpdateGroup{}
	needing := map[string][]needed{} // by group: the containers with an update or a pulled image
	byStack := map[[2]string]*UpdateStack{}
	staleAfter, now := staleAfterOf(cfg), time.Now()
	rules := cfg.CommandRules()
	for _, hs := range u.Reg.Hosts() {
		h := HostImages(hs)
		if a := accessOf(cfg, h.Name); a != nil {
			out.Access[h.Name] = *a
		}
		st := u.Svc.Statuses(h, cfg)
		n := updates.Count(st)
		out.Counts.Update += n.Update
		out.Counts.Newer += n.Newer
		out.Counts.Moved += n.Moved
		commands := commandsByContainer(rules, h, st)
		for _, c := range h.Containers {
			s := st[c.ID]
			key, base := s.Ref, false
			if s.Base != "" {
				key, base = s.Base, true
			}
			if key == "" {
				key = c.Image
			}
			g := groups[key]
			if g == nil {
				g = &UpdateGroup{Image: key, Base: base, State: s.State}
				groups[key] = g
			}
			if stateRank(s.State) < stateRank(g.State) {
				g.State = s.State
			}
			if s.Newer != "" {
				g.Newer = s.Newer
			}
			if s.Checked.After(g.Checked) {
				g.Checked, g.Error = s.Checked, s.Error
			}
			project, dir := c.Labels["com.docker.compose.project"], c.Labels["com.docker.compose.project.working_dir"]
			uc := UpdateContainer{Host: h.Name, Site: hs.Info.Site, ID: c.ID, Name: c.Name, Image: c.Image,
				Project: project, Service: c.Labels["com.docker.compose.service"], State: c.State, Update: s,
				Stale: staleOf(s, staleAfter, now)}
			act := hasUpdate(s)
			if act {
				ic := commands[c.ID]
				uc.CommandFrom, uc.CommandFor = ic.CommandFrom, ic.Containers
				uc.Command, uc.CommandThere = overSSH(cfg.Access[h.Name].SSH, ic.Command, ic.CommandFrom)
				needing[key] = append(needing[key], neededOf(rules, h.Name, c))
			}
			if uc.Stale {
				out.Counts.Stale++
			}
			g.Containers = append(g.Containers, uc)
			k := [2]string{h.Name, project}
			st := byStack[k]
			if st == nil {
				st = &UpdateStack{Host: h.Name, Site: hs.Info.Site, Project: project, State: s.State}
				byStack[k] = st
			}
			if stateRank(s.State) < stateRank(st.State) {
				st.State = s.State
			}
			st.Containers = append(st.Containers, uc)
			if act && project != "" && st.Command == "" {
				st.Command, st.CommandFrom = stackCommand(rules, h.Name, project, dir)
				st.Command, st.CommandThere = overSSH(cfg.Access[h.Name].SSH, st.Command, st.CommandFrom)
			}
		}
	}
	byAction := func(a, b UpdateContainer) int {
		return cmp.Or(cmp.Compare(stateRank(a.Update.State), stateRank(b.Update.State)), dnsCompare(a.Host, b.Host), cmp.Compare(a.Name, b.Name))
	}
	for _, st := range byStack {
		slices.SortFunc(st.Containers, byAction)
		out.Stacks = append(out.Stacks, *st)
	}
	slices.SortFunc(out.Stacks, func(a, b UpdateStack) int {
		// The containers outside a stack come last on their level.
		return cmp.Or(cmp.Compare(stateRank(a.State), stateRank(b.State)), cmp.Compare(boolInt(a.Project == ""), boolInt(b.Project == "")),
			cmp.Compare(a.Project, b.Project), dnsCompare(a.Host, b.Host))
	})
	for key, g := range groups {
		slices.SortFunc(g.Containers, byAction)
		g.Commands = imageCommands(needing[key])
		for i, ic := range g.Commands {
			g.Commands[i].Command, g.Commands[i].CommandThere = overSSH(cfg.Access[ic.Host].SSH, ic.Command, ic.CommandFrom)
		}
		out.Groups = append(out.Groups, *g)
	}
	slices.SortFunc(out.Groups, func(a, b UpdateGroup) int {
		return cmp.Or(cmp.Compare(stateRank(a.State), stateRank(b.State)), cmp.Compare(a.Image, b.Image))
	})
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// hasUpdate says whether a container can be updated with its tag: a new image in the
// registry, or one pulled already.
func hasUpdate(s imageupd.Status) bool {
	return s.State == imageupd.StateUpdate || s.State == imageupd.StateMoved
}

// needed is a container with an update and what its command needs.
type needed struct {
	host, project, name string
	dir, service        string // of the fixed Compose command
	cmd, from           string // "" without a command of its own
	stack, stackFrom    string // the command of its stack, when the stack has one of its own (D-141)
}

func neededOf(rules []imageupd.CommandRule, host string, c protocol.Container) needed {
	n := needed{host: host, project: c.Labels["com.docker.compose.project"], name: c.Name,
		dir: c.Labels["com.docker.compose.project.working_dir"], service: c.Labels["com.docker.compose.service"]}
	if n.cmd, n.from = containerCommand(rules, host, c.Name, c.Image, c.Labels); n.cmd == "" {
		n.stack, n.stackFrom = imageupd.StackRule(rules, host, n.project)
	}
	return n
}

// commandsByContainer are the commands of the stack view by container ID: one for all
// containers of a stack that use the same image, so that none stays on the old one (D-142).
// A stack with a rule of its own has its command at the stack.
func commandsByContainer(rules []imageupd.CommandRule, h updates.HostImages, st map[string]imageupd.Status) map[string]ImageCommand {
	ids := map[[2]string]map[string]string{} // project and image → container name → ID
	lists := map[[2]string][]needed{}
	for _, c := range h.Containers {
		if !hasUpdate(st[c.ID]) {
			continue
		}
		k := [2]string{c.Labels["com.docker.compose.project"], c.Image}
		if ids[k] == nil {
			ids[k] = map[string]string{}
		}
		ids[k][c.Name] = c.ID
		lists[k] = append(lists[k], neededOf(rules, h.Name, c))
	}
	out := map[string]ImageCommand{}
	for k, list := range lists {
		for _, ic := range imageCommands(list) {
			if ic.Stack {
				continue
			}
			for _, name := range ic.Containers {
				out[ids[k][name]] = ic
			}
		}
	}
	return out
}

// imageCommands are the commands for the containers of one image: the fixed Compose command
// once per stack with all their services, a command of one's own once for all containers it
// is the same for, and the command of a stack that is only updated as a whole. Containers
// without a command are left out.
func imageCommands(list []needed) []ImageCommand {
	type key struct{ host, project, dir, cmd string }
	groups := map[key]*ImageCommand{}
	services := map[key][]string{}
	for _, n := range list {
		k := key{host: n.host, project: n.project, cmd: cmp.Or(n.cmd, n.stack)}
		if k.cmd == "" {
			continue
		}
		compose := n.cmd != "" && n.from == ""
		if compose {
			k.dir, k.cmd = n.dir, ""
		}
		g := groups[k]
		if g == nil {
			g = &ImageCommand{Host: n.host, Project: n.project, Command: k.cmd, CommandFrom: n.from}
			if n.cmd == "" {
				g.Stack, g.CommandFrom = true, n.stackFrom
			}
			groups[k] = g
		}
		g.Containers = append(g.Containers, n.name)
		if compose && !slices.Contains(services[k], n.service) {
			services[k] = append(services[k], n.service)
		}
	}
	var out []ImageCommand
	for k, g := range groups {
		slices.Sort(g.Containers)
		if sv := services[k]; len(sv) > 0 {
			slices.Sort(sv)
			g.Command = serviceCommand(k.dir, sv...)
		}
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b ImageCommand) int {
		return cmp.Or(dnsCompare(a.Host, b.Host), cmp.Compare(boolInt(a.Project == ""), boolInt(b.Project == "")),
			cmp.Compare(a.Project, b.Project), cmp.Compare(a.Containers[0], b.Containers[0]))
	})
	return out
}

// stackCommand is the command for a stack (D-141): a rule of one's own for it, else the
// fixed Compose command when its folder is known; "" when there is none.
func stackCommand(rules []imageupd.CommandRule, host, project, dir string) (cmd, from string) {
	if c, from := imageupd.StackRule(rules, host, project); c != "" {
		return c, from
	}
	if safeDir(dir) {
		return updateCommand(dir), ""
	}
	return "", ""
}

// overSSH puts ssh with the address of the host in front of the fixed Compose command (D-145),
// so that it runs from the computer of the person; there is the command as it was, for a
// terminal that is on the host already. A command of one's own stays as it is written: it may
// already connect, or run somewhere else. So does one that no quotes make safe in every shell.
func overSSH(address, cmd, from string) (out, there string) {
	if address == "" || cmd == "" || from != "" {
		return cmd, ""
	}
	a, err := rosdockyml.ParseSSH(address)
	if err != nil {
		return cmd, "" // cannot happen: checked when the settings are read
	}
	line, ok := a.Command(cmd)
	if !ok {
		return cmd, ""
	}
	return line, cmd
}

// containerCommand is the command for one container (D-141). A rule on the server weighs
// more than the label, which anyone who starts containers on the host can set: first a
// rule for the container, then one for its image. A stack with a rule of its own is
// updated as a whole, so its containers get no command of their own beyond such rules.
// Then the label rosdock.update.command, last the fixed Compose command for the service.
func containerCommand(rules []imageupd.CommandRule, host, name, image string, labels map[string]string) (cmd, from string) {
	if c, ok := imageupd.ContainerRule(rules, host, name, image); ok {
		return c, imageupd.FromRule
	}
	project := labels["com.docker.compose.project"]
	if c, _ := imageupd.StackRule(rules, host, project); c != "" {
		return "", ""
	}
	if c := imageupd.LabelCommandOf(labels); c != "" {
		return c, imageupd.FromLabel
	}
	dir, service := labels["com.docker.compose.project.working_dir"], labels["com.docker.compose.service"]
	if project != "" && safeDir(dir) && safeService(service) {
		return serviceCommand(dir, service), ""
	}
	return "", ""
}

// safeDir accepts an absolute folder without control characters and quotes, short enough to
// show; anything else gets no command rather than one that could be misread.
func safeDir(d string) bool {
	return strings.HasPrefix(d, "/") && len(d) <= 512 && !strings.ContainsFunc(d, func(r rune) bool { return unicode.IsControl(r) || r == '\'' })
}

// safeService accepts the name of a Compose service as Compose itself does.
func safeService(s string) bool {
	return serviceName.MatchString(s)
}

var serviceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

// serviceCommand is updateCommand for some services of the stack: their image pulled or built,
// then only their containers recreated, the others left as they are (--no-deps).
func serviceCommand(dir string, services ...string) string {
	service := strings.Join(services, " ")
	return "cd '" + dir + "' && docker compose pull --ignore-buildable " + service + " && docker compose build --pull --no-cache " + service +
		" && docker compose up -d --no-deps " + service
}

// staleAfterOf is updates.stale_after_days as a duration; 0 if switched off.
func staleAfterOf(cfg *rosdockyml.Config) time.Duration {
	return time.Duration(cfg.Updates().StaleAfterDays) * 24 * time.Hour
}

// staleOf says whether an image is up to date but its newest version (for a self-built
// image: its base) is older than the setting: no update for a long time. An image with an
// update waiting is old because it was not pulled, not because nobody builds it.
func staleOf(s imageupd.Status, after time.Duration, now time.Time) bool {
	if after <= 0 || s.State != imageupd.StateOK {
		return false
	}
	t := s.Created
	if s.Base != "" {
		t = s.BaseCreated
	}
	return !t.IsZero() && now.Sub(t) > after
}

// updateCommand is the fixed command of D-129 for a folder: pull what can be pulled, build
// what is built from scratch with its base pulled (no cache, so that a build that clones code
// gets the new code too, D-139), then recreate.
func updateCommand(dir string) string {
	return "cd '" + dir + "' && docker compose pull --ignore-buildable && docker compose build --pull --no-cache && docker compose up -d"
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Check is POST /api/updates/check: a run at once, at most every 10 minutes.
func (u *Updates) Check(w http.ResponseWriter, _ *http.Request) {
	switch err := u.Svc.CheckNow(); {
	case err == nil:
		w.WriteHeader(http.StatusAccepted)
	case errors.Is(err, updates.ErrOff):
		httpserver.WriteError(w, http.StatusConflict, CodeUpdatesOff, nil)
	case errors.Is(err, updates.ErrRunning):
		httpserver.WriteError(w, http.StatusConflict, CodeUpdatesRunning, nil)
	default:
		httpserver.WriteError(w, http.StatusTooManyRequests, CodeUpdatesTooSoon, nil)
	}
}

type checkRefsRequest struct {
	Refs []string `json:"refs"`
}

// CheckRefsAnswer says how many references were added; 0 if all were checked a moment ago
// or are waiting already.
type CheckRefsAnswer struct {
	Queued int `json:"queued"`
}

// CheckRefs is POST /api/updates/check/refs: check these references next, a stack or an
// image asked by hand. 202 with the number added; 400 updates.refs_invalid, 409 updates.off.
func (u *Updates) CheckRefs(w http.ResponseWriter, r *http.Request) {
	var req checkRefsRequest
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	if len(req.Refs) == 0 || len(req.Refs) > maxCheckRefs || slices.ContainsFunc(req.Refs, func(ref string) bool {
		_, ok := imageupd.ParseRef(ref)
		return !ok || len(ref) > 512
	}) {
		httpserver.WriteError(w, http.StatusBadRequest, CodeUpdatesRefsInvalid, nil)
		return
	}
	n, err := u.Svc.CheckRefs(req.Refs)
	if errors.Is(err, updates.ErrOff) {
		httpserver.WriteError(w, http.StatusConflict, CodeUpdatesOff, nil)
		return
	}
	httpserver.WriteJSON(w, http.StatusAccepted, CheckRefsAnswer{Queued: n})
}

// AllImageRow is an image of a host on the page "All images" (prompt 2.1: with age).
type AllImageRow struct {
	Host     string    `json:"host"`
	ID       string    `json:"id"`
	Name     string    `json:"name"` // first tag, else the ID
	Tags     []string  `json:"tags,omitzero"`
	Created  time.Time `json:"created,omitzero"`
	AgeDays  int       `json:"age_days"` // -1 if the build date is unknown
	Stale    bool      `json:"stale"`    // older than updates.stale_after_days, no update waiting
	Size     int64     `json:"size_bytes"`
	UsedBy   []string  `json:"used_by"`
	Orphaned bool      `json:"orphaned"`
	State    string    `json:"state,omitempty"`   // update state of its containers, the one needing most action
	Ref      string    `json:"ref,omitempty"`     // the reference checked for its containers, to check it by hand
	Checking bool      `json:"checking,omitzero"` // Ref waits for a check asked by hand
	Checked  time.Time `json:"checked,omitzero"`  // when Ref was last checked
}

// Images is GET /api/images?q=&host=&stale=true|false&orphaned=true|false&sort=name|age|size|host&offset=&limit=.
func (u *Updates) Images(w http.ResponseWriter, r *http.Request) {
	lq, ok := parseList(r.URL.Query(), []string{"age", "name", "size", "host"}, "host", "stale", "orphaned")
	stale, staleSet, okStale := lq.flag("stale")
	orphaned, orphanedSet, okOrphaned := lq.flag("orphaned")
	if !ok || !okStale || !okOrphaned {
		httpserver.WriteError(w, http.StatusBadRequest, CodeListInvalid, nil)
		return
	}
	cfg := u.Reg.Config()
	staleAfter := staleAfterOf(cfg)
	now, asked := time.Now(), u.Svc.Meta().Asked
	var rows []AllImageRow
	for _, hs := range u.Reg.Hosts() {
		if lq.filter["host"] != "" && hs.Info.Name != lq.filter["host"] || hs.Objects == nil {
			continue
		}
		h := HostImages(hs)
		st := u.Svc.Statuses(h, cfg)
		usage := usageOf(hs.Objects)
		stateOf, refOf := map[string]string{}, map[string]string{}
		for _, c := range h.Containers {
			if s, ok := stateOf[c.ImageID]; !ok || stateRank(st[c.ID].State) < stateRank(s) {
				stateOf[c.ImageID] = st[c.ID].State
			}
			if ref := cmp.Or(st[c.ID].Base, st[c.ID].Ref); ref != "" && refOf[c.ImageID] == "" {
				refOf[c.ImageID] = ref
			}
		}
		for _, im := range h.Images {
			row := AllImageRow{Host: h.Name, ID: im.ID, Name: imageName(im), Tags: im.Tags, Size: im.SizeBytes, UsedBy: usage.images[im.ID],
				AgeDays: -1, State: stateOf[im.ID], Ref: refOf[im.ID]}
			row.Checking = row.Ref != "" && slices.Contains(asked, row.Ref)
			if row.Ref != "" {
				if r, ok := u.Svc.Result(row.Ref); ok {
					row.Checked = r.Checked
				}
			}
			if row.UsedBy == nil {
				row.UsedBy = []string{}
			}
			row.Orphaned = len(row.UsedBy) == 0
			if t, err := time.Parse(time.RFC3339Nano, im.Created); err == nil && imageupd.ValidCreated(t, now) {
				row.Created, row.AgeDays = t.UTC(), int(now.Sub(t).Hours()/24)
				row.Stale = staleAfter > 0 && now.Sub(t) > staleAfter && !slices.Contains(actionStates, row.State)
			}
			if !lq.matches(append([]string{im.ID, h.Name}, im.Tags...)...) || staleSet && row.Stale != stale || orphanedSet && row.Orphaned != orphaned {
				continue
			}
			rows = append(rows, row)
		}
	}
	writePage(w, sortPage(rows, lq, map[string]func(a, b AllImageRow) int{
		"age":  func(a, b AllImageRow) int { return cmp.Compare(a.AgeDays, b.AgeDays) },
		"size": func(a, b AllImageRow) int { return cmp.Compare(a.Size, b.Size) },
		"host": func(a, b AllImageRow) int { return cmp.Or(dnsCompare(a.Host, b.Host), cmp.Compare(a.Name, b.Name)) },
	}, func(x AllImageRow) string { return x.Name }))
}

// KnownRegistry is a row of the fixed table of D-75, shown on the page "Registries".
type KnownRegistry = imageupd.KnownRegistry

// UpdateSettingsPage is the answer of GET /api/settings/updates.
type UpdateSettingsPage struct {
	Updates       rosdockyml.UpdateSettings `json:"updates"`
	Defaults      rosdockyml.UpdateSettings `json:"defaults"`
	Registries    []string                  `json:"registries"`
	RegistriesSet bool                      `json:"registries_set"` // false: the default list applies
	Known         []KnownRegistry           `json:"known"`
	Changelogs    []imageupd.ChangelogRule  `json:"changelogs"`      // D-139
	Commands      []imageupd.CommandRule    `json:"update_commands"` // D-141
	Problem       *rosdockyml.Problem       `json:"problem,omitempty"`
}

// Settings is GET /api/settings/updates: the update settings and the allowed registries.
func (u *Updates) Settings(w http.ResponseWriter, _ *http.Request) {
	cfg := u.Reg.Config()
	out := UpdateSettingsPage{Updates: cfg.Updates(), Defaults: rosdockyml.DefaultUpdates, Registries: cfg.Registries(),
		RegistriesSet: cfg.RegistriesSet(), Known: imageupd.KnownRegistries(), Changelogs: cfg.Changelogs(),
		Commands: cfg.UpdateCommands()}
	for _, p := range cfg.Problems {
		if p.Path == rosdockyml.GlobalPath {
			out.Problem = &p
		}
	}
	if out.Registries == nil {
		out.Registries = []string{}
	}
	if out.Changelogs == nil {
		out.Changelogs = []imageupd.ChangelogRule{}
	}
	if out.Commands == nil {
		out.Commands = []imageupd.CommandRule{}
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// PutSettings is PUT /api/settings/updates with the whole key updates (D-129).
func (u *Updates) PutSettings(w http.ResponseWriter, r *http.Request) {
	var s rosdockyml.UpdateSettings
	if !httpserver.ReadJSON(w, r, maxBody, &s) {
		return
	}
	if err := u.Reg.SetUpdates(r.Context(), s, actorOf(r)); err != nil {
		u.View.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type registriesRequest struct {
	Registries []string `json:"registries"`
}

// PutRegistries is PUT /api/settings/registries with the whole list (D-75).
func (u *Updates) PutRegistries(w http.ResponseWriter, r *http.Request) {
	var req registriesRequest
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	if err := u.Reg.SetRegistries(r.Context(), req.Registries, actorOf(r)); err != nil {
		u.View.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type changelogsRequest struct {
	Changelogs []imageupd.ChangelogRule `json:"changelogs"`
}

// PutChangelogs is PUT /api/settings/changelogs with the whole list (D-139).
func (u *Updates) PutChangelogs(w http.ResponseWriter, r *http.Request) {
	var req changelogsRequest
	if !httpserver.ReadJSON(w, r, maxBody, &req) {
		return
	}
	if err := u.Reg.SetChangelogs(r.Context(), req.Changelogs, actorOf(r)); err != nil {
		u.View.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// maxCommandsBody fits 128 rules with commands of 1024 characters.
const maxCommandsBody = 256 << 10

type commandsRequest struct {
	Commands []imageupd.CommandRule `json:"update_commands"`
}

// PutUpdateCommands is PUT /api/settings/update-commands with the whole list (D-141).
func (u *Updates) PutUpdateCommands(w http.ResponseWriter, r *http.Request) {
	var req commandsRequest
	if !httpserver.ReadJSON(w, r, maxCommandsBody, &req) {
		return
	}
	if err := u.Reg.SetUpdateCommands(r.Context(), req.Commands, actorOf(r)); err != nil {
		u.View.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
