package rosdockyml

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rosdock/rosdock/internal/server/imageupd"
)

// MaxRegistries is the most allowed registries in the key registries.
const MaxRegistries = 64

// UpdateSettings is the key updates of the global file (D-129): how image updates are
// checked. They replace the variables ROSDOCK_UPDATE_* of the old version.
type UpdateSettings struct {
	// CheckIntervalHours between two checks of the same image; 0 switches the checks off.
	CheckIntervalHours int `json:"check_interval_hours"`
	// RequestPauseSeconds between two requests to registries, so that rate limits hold.
	RequestPauseSeconds int `json:"request_pause_seconds"`
	// StaleAfterDays: an image whose newest version is older than this shows as "no update
	// for a long time"; 0 switches that off.
	StaleAfterDays int `json:"stale_after_days"`
	// Platform for the build date of a base image ("linux/amd64"); "" = that of the host.
	Platform string `json:"platform"`
	// CheckAt is a time of day "HH:MM" in the server's time zone at which the rounds start
	// (D-166); "" starts them an interval after the last one.
	CheckAt string `json:"check_at"`
}

// DefaultUpdates is updates without the key.
var DefaultUpdates = UpdateSettings{CheckIntervalHours: 24, RequestPauseSeconds: 10, StaleAfterDays: 180}

type updatesYAML struct {
	CheckIntervalHours  *int    `yaml:"check_interval_hours"`
	RequestPauseSeconds *int    `yaml:"request_pause_seconds"`
	StaleAfterDays      *int    `yaml:"stale_after_days"`
	Platform            *string `yaml:"platform"`
	CheckAt             *string `yaml:"check_at"`
}

func (u updatesYAML) compile() (UpdateSettings, error) {
	out := DefaultUpdates
	if u.CheckIntervalHours != nil {
		out.CheckIntervalHours = *u.CheckIntervalHours
	}
	if u.RequestPauseSeconds != nil {
		out.RequestPauseSeconds = *u.RequestPauseSeconds
	}
	if u.StaleAfterDays != nil {
		out.StaleAfterDays = *u.StaleAfterDays
	}
	if u.Platform != nil {
		out.Platform = *u.Platform
	}
	if u.CheckAt != nil {
		out.CheckAt = *u.CheckAt
	}
	return out, out.Check()
}

// Check checks the update settings.
func (u UpdateSettings) Check() error {
	if u.CheckIntervalHours < 0 || u.CheckIntervalHours > 720 {
		return errors.New("updates.check_interval_hours: 0 (off) or from 1 to 720")
	}
	if u.RequestPauseSeconds < 1 || u.RequestPauseSeconds > 300 {
		return errors.New("updates.request_pause_seconds: from 1 to 300")
	}
	if u.StaleAfterDays < 0 || u.StaleAfterDays > 3650 {
		return errors.New("updates.stale_after_days: 0 (off) or from 1 to 3650")
	}
	if _, ok := imageupd.ParsePlatform(u.Platform); u.Platform != "" && !ok {
		return errors.New("updates.platform: empty or a platform such as linux/amd64 or linux/arm/v7")
	}
	if _, _, ok := ParseClock(u.CheckAt); u.CheckAt != "" && !ok {
		return errors.New("updates.check_at: empty or a time of day such as 03:00")
	}
	if u.CheckAt != "" && u.CheckIntervalHours > 0 && !SlotHours(u.CheckIntervalHours) {
		return errors.New("updates.check_at: with a time of day, check_interval_hours is 1, 2, 3, 4, 6, 8, 12 or whole days (24, 48, ...)")
	}
	return nil
}

// ParseClock reads a time of day "HH:MM" with two digits each, from 00:00 to 23:59.
func ParseClock(s string) (hour, minute int, ok bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, 0, false
	}
	for _, i := range []int{0, 1, 3, 4} {
		if s[i] < '0' || s[i] > '9' {
			return 0, 0, false
		}
	}
	hour, minute = int(s[0]-'0')*10+int(s[1]-'0'), int(s[3]-'0')*10+int(s[4]-'0')
	return hour, minute, hour < 24 && minute < 60
}

// SlotHours reports whether rounds at a fixed time of day can keep the interval (D-166): it
// fits into a day a whole number of times, or it is whole days.
func SlotHours(h int) bool {
	return h > 0 && (24%h == 0 || h%24 == 0)
}

// checkRegistries checks the key registries.
func checkRegistries(list *[]string) error {
	if list == nil {
		return nil
	}
	if len(*list) > MaxRegistries {
		return fmt.Errorf("registries: at most %d", MaxRegistries)
	}
	seen := map[string]bool{}
	for _, r := range *list {
		if !imageupd.ValidRegistry(r) {
			return fmt.Errorf("registries: %q is not a registry such as ghcr.io or registry.example.com:5000 (lowercase)", r)
		}
		if seen[r] {
			return fmt.Errorf("registries: %q twice", r)
		}
		seen[r] = true
	}
	return nil
}

// Registries returns the registries rosdock may ask for image updates (D-75): the key
// registries of the global file, else the public registries of the old version. An empty
// list allows none.
func (c *Config) Registries() []string {
	if g, _ := c.files[GlobalPath].(*global); g != nil && g.Registries != nil {
		out := slices.Clone(*g.Registries)
		slices.Sort(out)
		return out
	}
	return imageupd.DefaultRegistries()
}

// RegistriesSet reports whether the global file has the key registries.
func (c *Config) RegistriesSet() bool {
	g, _ := c.files[GlobalPath].(*global)
	return g != nil && g.Registries != nil
}

// Updates returns the update settings (D-129).
func (c *Config) Updates() UpdateSettings {
	if g, _ := c.files[GlobalPath].(*global); g != nil && g.Updates != nil {
		if u, err := g.Updates.compile(); err == nil { // checked in parseGlobal
			return u
		}
	}
	return DefaultUpdates
}

// SetRegistries returns the global file with registries replaced. The list of the old
// version removes the key, so that the default applies again.
func SetRegistries(data []byte, list []string) ([]byte, error) {
	list = slices.Clone(list)
	slices.Sort(list)
	if list == nil {
		list = []string{}
	}
	if err := checkRegistries(&list); err != nil {
		return nil, err
	}
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	return checkedGlobal(setKey(data, "registries", list, slices.Equal(list, imageupd.DefaultRegistries())))
}

// SetUpdates returns the global file with updates replaced; the defaults remove the key.
func SetUpdates(data []byte, u UpdateSettings) ([]byte, error) {
	if err := u.Check(); err != nil {
		return nil, err
	}
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	v := map[string]any{"check_interval_hours": u.CheckIntervalHours, "request_pause_seconds": u.RequestPauseSeconds, "stale_after_days": u.StaleAfterDays}
	if u.Platform != "" {
		v["platform"] = u.Platform
	}
	if u.CheckAt != "" {
		v["check_at"] = u.CheckAt
	}
	return checkedGlobal(setKey(data, "updates", v, u == DefaultUpdates))
}

type changelogYAML struct {
	Image string `yaml:"image"`
	URL   string `yaml:"url"`
}

// checkChangelogs checks the key changelogs (D-139): at most 128 rules, each with a pattern
// of image names and an http(s) link, no pattern twice.
func checkChangelogs(list []changelogYAML) error {
	if len(list) > imageupd.MaxChangelogRules {
		return fmt.Errorf("changelogs: at most %d", imageupd.MaxChangelogRules)
	}
	seen := map[string]bool{}
	for _, r := range list {
		if !imageupd.ValidPattern(r.Image) {
			return fmt.Errorf("changelogs: %q is not a pattern of image names such as nginx or ghcr.io/immich-app/* (lowercase, at most %d characters)", r.Image, imageupd.MaxRulePatternLen)
		}
		if !imageupd.ValidLink(r.URL) {
			return fmt.Errorf("changelogs: the link of %q is not an http or https address (at most %d characters)", r.Image, imageupd.MaxLinkLen)
		}
		n := imageupd.NormalizePattern(r.Image)
		if seen[n] {
			return fmt.Errorf("changelogs: %q twice", r.Image)
		}
		seen[n] = true
	}
	return nil
}

// Changelogs returns the rules of the key changelogs in their order (D-139).
func (c *Config) Changelogs() []imageupd.ChangelogRule {
	g, _ := c.files[GlobalPath].(*global)
	if g == nil || checkChangelogs(g.Changelogs) != nil {
		return nil
	}
	out := make([]imageupd.ChangelogRule, 0, len(g.Changelogs))
	for _, r := range g.Changelogs {
		out = append(out, imageupd.ChangelogRule{Image: r.Image, URL: r.URL})
	}
	return out
}

// SetChangelogs returns the global file with changelogs replaced; an empty list removes the
// key. The order stays: the first matching rule wins.
func SetChangelogs(data []byte, rules []imageupd.ChangelogRule) ([]byte, error) {
	list := make([]changelogYAML, 0, len(rules))
	for _, r := range rules {
		list = append(list, changelogYAML{Image: strings.TrimSpace(r.Image), URL: strings.TrimSpace(r.URL)})
	}
	if err := checkChangelogs(list); err != nil {
		return nil, err
	}
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	return checkedGlobal(setKey(data, "changelogs", list, len(list) == 0))
}

type commandYAML struct {
	Host      string `yaml:"host,omitempty"`
	Stack     string `yaml:"stack,omitempty"`
	Container string `yaml:"container,omitempty"`
	Image     string `yaml:"image,omitempty"`
	Command   string `yaml:"command"`
}

func (c commandYAML) rule() imageupd.CommandRule {
	return imageupd.CommandRule{Host: c.Host, Stack: c.Stack, Container: c.Container, Image: c.Image, Command: c.Command}
}

// checkCommands checks the key update_commands (D-141).
func checkCommands(list []commandYAML) error {
	rules := make([]imageupd.CommandRule, 0, len(list))
	for _, c := range list {
		rules = append(rules, c.rule())
	}
	if err := imageupd.CheckCommandRules(rules); err != nil {
		return fmt.Errorf("update_commands: %w", err)
	}
	return nil
}

// UpdateCommands returns the rules of the key update_commands in their order (D-141).
func (c *Config) UpdateCommands() []imageupd.CommandRule {
	g, _ := c.files[GlobalPath].(*global)
	if g == nil || checkCommands(g.UpdateCommands) != nil {
		return nil
	}
	out := make([]imageupd.CommandRule, 0, len(g.UpdateCommands))
	for _, r := range g.UpdateCommands {
		out = append(out, r.rule())
	}
	return out
}

// SetUpdateCommands returns the global file with update_commands replaced; an empty list
// removes the key (D-141).
func SetUpdateCommands(data []byte, rules []imageupd.CommandRule) ([]byte, error) {
	list := make([]commandYAML, 0, len(rules))
	for _, r := range rules {
		list = append(list, commandYAML{Host: strings.TrimSpace(r.Host), Stack: strings.TrimSpace(r.Stack),
			Container: strings.TrimSpace(r.Container), Image: strings.TrimSpace(r.Image), Command: strings.TrimSpace(r.Command)})
	}
	if err := checkCommands(list); err != nil {
		return nil, err
	}
	if _, err := parseGlobal(data); err != nil {
		return nil, err
	}
	return checkedGlobal(setKey(data, "update_commands", list, len(list) == 0))
}
