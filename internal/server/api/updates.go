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
)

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
	// Command updates this one container by hand: only with an update or a pulled image,
	// and only for a service of a stack whose folder is known (D-139).
	Command string `json:"command,omitempty"`
}

// UpdateGroup are the containers of one image (or one base).
type UpdateGroup struct {
	Image      string            `json:"image"` // the reference checked; for a base, the base
	Base       bool              `json:"base"`
	State      string            `json:"state"` // the state that needs the most action
	Newer      string            `json:"newer,omitempty"`
	Checked    time.Time         `json:"checked,omitzero"`
	Error      string            `json:"error,omitempty"`
	Containers []UpdateContainer `json:"containers"`
}

// StackCommand is the command to update a stack by hand until rosdock does it itself (D-129).
type StackCommand struct {
	Host    string `json:"host"`
	Project string `json:"project"`
	Dir     string `json:"dir"`
	Command string `json:"command"`
}

// UpdateStack are the containers of one Compose stack on one host (D-139); the containers
// of a host outside any stack form one more with an empty project. An image used in several
// stacks shows in each.
type UpdateStack struct {
	Host       string            `json:"host"`
	Site       string            `json:"site,omitempty"`
	Project    string            `json:"project,omitempty"`
	State      string            `json:"state"`             // the state that needs the most action
	Command    string            `json:"command,omitempty"` // only with an update or a pulled image
	Containers []UpdateContainer `json:"containers"`        // most action first
}

// UpdatesPage is the answer of GET /api/updates.
type UpdatesPage struct {
	Meta     updates.Meta   `json:"meta"`
	Counts   updates.Counts `json:"counts"`
	Groups   []UpdateGroup  `json:"groups"`   // most action first
	Stacks   []UpdateStack  `json:"stacks"`   // most action first
	Commands []StackCommand `json:"commands"` // stacks with an update or a pulled image
}

// List is GET /api/updates: every container grouped by its image (prompt 9) and by its
// stack (D-139).
func (u *Updates) List(w http.ResponseWriter, _ *http.Request) {
	cfg := u.Reg.Config()
	out := UpdatesPage{Meta: u.Svc.Meta(), Groups: []UpdateGroup{}, Stacks: []UpdateStack{}, Commands: []StackCommand{}}
	groups := map[string]*UpdateGroup{}
	stacks := map[[2]string]*StackCommand{}
	byStack := map[[2]string]*UpdateStack{}
	for _, hs := range u.Reg.Hosts() {
		h := HostImages(hs)
		st := u.Svc.Statuses(h, cfg)
		n := updates.Count(st)
		out.Counts.Update += n.Update
		out.Counts.Newer += n.Newer
		out.Counts.Moved += n.Moved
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
				Project: project, Service: c.Labels["com.docker.compose.service"], State: c.State, Update: s}
			act := s.State == imageupd.StateUpdate || s.State == imageupd.StateMoved
			if act && project != "" && safeDir(dir) && safeService(uc.Service) {
				uc.Command = serviceCommand(dir, uc.Service, s.Local)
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
			if !act || project == "" {
				continue
			}
			if stacks[k] == nil && safeDir(dir) {
				stacks[k] = &StackCommand{Host: h.Name, Project: project, Dir: dir, Command: updateCommand(dir)}
				st.Command = stacks[k].Command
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
	for _, g := range groups {
		slices.SortFunc(g.Containers, byAction)
		out.Groups = append(out.Groups, *g)
	}
	slices.SortFunc(out.Groups, func(a, b UpdateGroup) int {
		return cmp.Or(cmp.Compare(stateRank(a.State), stateRank(b.State)), cmp.Compare(a.Image, b.Image))
	})
	for _, c := range stacks {
		out.Commands = append(out.Commands, *c)
	}
	slices.SortFunc(out.Commands, func(a, b StackCommand) int {
		return cmp.Or(dnsCompare(a.Host, b.Host), cmp.Compare(a.Project, b.Project))
	})
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// safeDir accepts an absolute folder without control characters and quotes, short enough to
// show; anything else gets no command rather than one that could be misread.
func safeDir(d string) bool {
	return strings.HasPrefix(d, "/") && len(d) <= 512 && !strings.ContainsFunc(d, func(r rune) bool { return unicode.IsControl(r) || r == '\'' })
}

// updateCommand is the fixed command of D-129 for a folder: pull what can be pulled, build
// what is built from scratch with its base pulled (no cache, so that a build that clones code
// gets the new code too, D-139), then recreate.
func updateCommand(dir string) string {
	return "cd '" + dir + "' && docker compose pull --ignore-buildable && docker compose build --pull --no-cache && docker compose up -d"
}

// serviceNameRE is what Compose allows in the name of a service.
var serviceNameRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

func safeService(s string) bool { return serviceNameRE.MatchString(s) }

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// serviceCommand updates one service of a stack (D-139): a self-built image is built again
// from scratch with its base pulled, any other is pulled; then the container is recreated.
func serviceCommand(dir, service string, local bool) string {
	get := "docker compose pull " + service
	if local {
		get = "docker compose build --pull --no-cache " + service
	}
	return "cd '" + dir + "' && " + get + " && docker compose up -d " + service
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

// AllImageRow is an image of a host on the page "All images" (prompt 2.1: with age).
type AllImageRow struct {
	Host     string    `json:"host"`
	ID       string    `json:"id"`
	Name     string    `json:"name"` // first tag, else the ID
	Tags     []string  `json:"tags,omitzero"`
	Created  time.Time `json:"created,omitzero"`
	AgeDays  int       `json:"age_days"` // -1 if the build date is unknown
	Stale    bool      `json:"stale"`    // older than updates.stale_after_days
	Size     int64     `json:"size_bytes"`
	UsedBy   []string  `json:"used_by"`
	Orphaned bool      `json:"orphaned"`
	State    string    `json:"state,omitempty"` // update state of its containers, the one needing most action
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
	staleAfter := time.Duration(cfg.Updates().StaleAfterDays) * 24 * time.Hour
	now := time.Now()
	var rows []AllImageRow
	for _, hs := range u.Reg.Hosts() {
		if lq.filter["host"] != "" && hs.Info.Name != lq.filter["host"] || hs.Objects == nil {
			continue
		}
		h := HostImages(hs)
		st := u.Svc.Statuses(h, cfg)
		usage := usageOf(hs.Objects)
		stateOf := map[string]string{}
		for _, c := range h.Containers {
			if s, ok := stateOf[c.ImageID]; !ok || stateRank(st[c.ID].State) < stateRank(s) {
				stateOf[c.ImageID] = st[c.ID].State
			}
		}
		for _, im := range h.Images {
			row := AllImageRow{Host: h.Name, ID: im.ID, Name: imageName(im), Tags: im.Tags, Size: im.SizeBytes, UsedBy: usage.images[im.ID],
				AgeDays: -1, State: stateOf[im.ID]}
			if row.UsedBy == nil {
				row.UsedBy = []string{}
			}
			row.Orphaned = len(row.UsedBy) == 0
			if t, err := time.Parse(time.RFC3339Nano, im.Created); err == nil && imageupd.ValidCreated(t, now) {
				row.Created, row.AgeDays = t.UTC(), int(now.Sub(t).Hours()/24)
				row.Stale = now.Sub(t) > staleAfter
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
	Changelogs    []imageupd.ChangelogRule  `json:"changelogs"` // D-139
	Problem       *rosdockyml.Problem       `json:"problem,omitempty"`
}

// Settings is GET /api/settings/updates: the update settings and the allowed registries.
func (u *Updates) Settings(w http.ResponseWriter, _ *http.Request) {
	cfg := u.Reg.Config()
	out := UpdateSettingsPage{Updates: cfg.Updates(), Defaults: rosdockyml.DefaultUpdates, Registries: cfg.Registries(),
		RegistriesSet: cfg.RegistriesSet(), Known: imageupd.KnownRegistries(), Changelogs: cfg.Changelogs()}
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
