// Package api holds the browser endpoints of stage A2 that are not part of the login: the
// audit log and the settings (architecture 7.2).
package api

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/config"
	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/httpserver"
)

// CodeFilterInvalid is the error of an invalid audit filter.
const CodeFilterInvalid = "audit.filter.invalid"

// AuditPage is the answer of GET /api/audit.
type AuditPage struct {
	Entries []audit.Entry `json:"entries"`
	// Next is the cursor of the next, older page; empty if there is none.
	Next string `json:"next"`
}

// Audit is GET /api/audit?from=&to=&level=&code=&actor=&trigger=&agent=&stack=&before=&limit=.
// Times are RFC 3339; level is a comma-separated list; code is a code or a prefix ending in
// "."; before is the cursor of the previous page.
func Audit(al *audit.Log, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, err := parseFilter(r.URL.Query())
		if err != nil {
			httpserver.WriteError(w, http.StatusBadRequest, CodeFilterInvalid, nil)
			return
		}
		entries, next, err := al.Query(r.Context(), f)
		if errors.Is(err, audit.ErrFilter) {
			httpserver.WriteError(w, http.StatusBadRequest, CodeFilterInvalid, nil)
			return
		}
		if err != nil {
			log.Error("cannot read the audit log; check the data directory", logx.KeyArea, "audit", "err", err)
			httpserver.WriteError(w, http.StatusInternalServerError, "http.internal", nil)
			return
		}
		if entries == nil {
			entries = []audit.Entry{}
		}
		httpserver.WriteJSON(w, http.StatusOK, AuditPage{Entries: entries, Next: next})
	}
}

var errFilter = errors.New("invalid filter")

// maxFilterValue bounds a text filter; names in rosdock are much shorter.
const maxFilterValue = 256

func parseFilter(q url.Values) (audit.Filter, error) {
	var f audit.Filter
	for k, v := range q {
		if len(v) != 1 || len(v[0]) > maxFilterValue {
			return f, errFilter
		}
		switch k {
		case "from", "to", "level", "code", "actor", "trigger", "agent", "stack", "before", "limit":
		default:
			return f, errFilter
		}
	}
	var err error
	if f.From, err = parseTime(q.Get("from")); err != nil {
		return f, err
	}
	if f.To, err = parseTime(q.Get("to")); err != nil {
		return f, err
	}
	if lv := q.Get("level"); lv != "" {
		for l := range strings.SplitSeq(lv, ",") {
			f.Levels = append(f.Levels, audit.Level(l))
		}
	}
	f.Code, f.Actor, f.Agent, f.Stack, f.Before = q.Get("code"), q.Get("actor"), q.Get("agent"), q.Get("stack"), q.Get("before")
	f.Trigger = audit.Trigger(q.Get("trigger"))
	if l := q.Get("limit"); l != "" {
		if f.Limit, err = strconv.Atoi(l); err != nil || f.Limit < 1 {
			return f, errFilter
		}
	}
	return f, nil
}

func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, errFilter
	}
	return t.UTC(), nil
}

// Setting is one variable on the settings page.
type Setting struct {
	Name   string `json:"name"`
	Area   string `json:"area"`
	Value  string `json:"value"`  // "***" for a secret that is set, "" if unset
	Source string `json:"source"` // default, env, file or unset
	Secret bool   `json:"secret"`
	// Description in English and German. A language without one shows the English text.
	Description map[string]string `json:"description"`
}

// Notice is a warning about the configuration, translated by the UI (D-41).
type Notice struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params"`
}

// SettingsPage is the answer of GET /api/settings.
type SettingsPage struct {
	Settings []Setting `json:"settings"`
	Notices  []Notice  `json:"notices"`
	Debug    bool      `json:"debug"`
}

var sources = map[config.Source]string{
	config.FromDefault: "default",
	config.FromEnv:     "env",
	config.FromFile:    "file",
	config.Unset:       "unset",
}

// Settings is GET /api/settings: the effective configuration with its origin; secrets only
// as *** (prompt 5.11).
func Settings(cfg *config.Config) http.HandlerFunc {
	page := SettingsPage{Settings: []Setting{}, Notices: []Notice{}, Debug: cfg.String(config.LogLevel) == "debug"}
	for _, v := range cfg.Values() {
		s := Setting{
			Name: v.Var.Name, Area: v.Var.Area, Value: v.Raw, Source: sources[v.Source], Secret: v.Var.Secret,
			Description: map[string]string{"en": v.Var.DescEN, "de": v.Var.DescDE},
		}
		if v.Var.Secret && v.Raw != "" {
			s.Value = "***"
		}
		page.Settings = append(page.Settings, s)
	}
	for _, n := range cfg.Notices() {
		if n.Params == nil {
			n.Params = map[string]string{}
		}
		page.Notices = append(page.Notices, Notice{Code: n.Code, Params: n.Params})
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		httpserver.WriteJSON(w, http.StatusOK, page)
	}
}
