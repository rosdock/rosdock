package api

import (
	"net/http"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/httpserver"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// ThresholdLevels are the thresholds of the metrics of a host or a site by level (D-174, step
// 6b), so that a form can show what its level takes from the levels above.
type ThresholdLevels struct {
	Global    rosdockyml.MetricsSettings  `json:"global"`
	Site      string                      `json:"site,omitempty"`
	SiteLevel *rosdockyml.MetricsSettings `json:"site_level,omitempty"`
	Agent     *rosdockyml.MetricsSettings `json:"agent,omitempty"`
}

// thresholdLevelsOf returns the levels of a site, and with agent also those of the host.
func thresholdLevelsOf(cfg *rosdockyml.Config, site, agent string) ThresholdLevels {
	out := ThresholdLevels{Global: cfg.GlobalMetrics(), Site: site}
	if site != "" {
		s := cfg.SiteMetrics(site)
		out.SiteLevel = &s
	}
	if agent != "" {
		a := cfg.AgentMetrics(agent)
		out.Agent = &a
	}
	return out
}

// ThresholdSettingsPage is the answer of GET /api/settings/thresholds and of GET
// /api/hosts/{agent}/thresholds: the levels, and the problem of the file of the level of the
// page if it cannot be read (D-48).
type ThresholdSettingsPage struct {
	ThresholdLevels
	Problem *rosdockyml.Problem `json:"problem,omitempty"`
}

func problemOf(cfg *rosdockyml.Config, path string) *rosdockyml.Problem {
	for _, p := range cfg.Problems {
		if p.Path == path {
			return &p
		}
	}
	return nil
}

// GetThresholdSettings is GET /api/settings/thresholds.
func (v *View) GetThresholdSettings(w http.ResponseWriter, _ *http.Request) {
	cfg := v.Reg.Config()
	httpserver.WriteJSON(w, http.StatusOK, ThresholdSettingsPage{ThresholdLevels: thresholdLevelsOf(cfg, "", ""), Problem: problemOf(cfg, rosdockyml.GlobalPath)})
}

// GetHostThresholds is GET /api/hosts/{agent}/thresholds: the levels of a host.
func (v *View) GetHostThresholds(w http.ResponseWriter, r *http.Request) {
	hs, err := v.Reg.Host(r.PathValue("agent"))
	if err != nil {
		httpserver.WriteError(w, http.StatusNotFound, CodeHostNotFound, nil)
		return
	}
	cfg := v.Reg.Config()
	name := hs.Info.Name
	httpserver.WriteJSON(w, http.StatusOK, ThresholdSettingsPage{ThresholdLevels: thresholdLevelsOf(cfg, cfg.SiteOf[name], name),
		Problem: problemOf(cfg, rosdockyml.AgentPath(name))})
}

// PutThresholdSettings is PUT /api/settings/thresholds: the key metrics of the global file.
func (v *View) PutThresholdSettings(w http.ResponseWriter, r *http.Request) {
	var m rosdockyml.MetricsSettings
	if !httpserver.ReadJSON(w, r, maxSettingsBody, &m) {
		return
	}
	if err := v.Reg.SetGlobalThresholds(r.Context(), m, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PutSiteThresholds is PUT /api/sites/{site}/thresholds: the key metrics of a site.
func (v *View) PutSiteThresholds(w http.ResponseWriter, r *http.Request) {
	site := r.PathValue("site")
	if !rosdockyml.SitePattern.MatchString(site) {
		httpserver.WriteError(w, http.StatusNotFound, CodeSiteNotFound, nil)
		return
	}
	var m rosdockyml.MetricsSettings
	if !httpserver.ReadJSON(w, r, maxSettingsBody, &m) {
		return
	}
	if err := v.Reg.SetSiteThresholds(r.Context(), site, m, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PutHostThresholds is PUT /api/hosts/{agent}/thresholds: the key metrics in the file of a
// host.
func (v *View) PutHostThresholds(w http.ResponseWriter, r *http.Request) {
	var m rosdockyml.MetricsSettings
	if !httpserver.ReadJSON(w, r, maxSettingsBody, &m) {
		return
	}
	if err := v.Reg.SetHostThresholds(r.Context(), r.PathValue("agent"), m, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// WatchSettingsPage is the answer of GET /api/settings/watch (B2.2, D-187): the key watch of the
// global file, how long the host watches without it, and the problem of the file if it cannot
// be read (D-48).
type WatchSettingsPage struct {
	Watch          rosdockyml.WatchSettings `json:"watch"`
	DefaultSeconds int                      `json:"default_seconds"`
	MaxSeconds     int                      `json:"max_seconds"`
	MaxPatterns    int                      `json:"max_patterns"`
	MaxPattern     int                      `json:"max_pattern"`
	Problem        *rosdockyml.Problem      `json:"problem,omitempty"`
}

// GetWatchSettings is GET /api/settings/watch.
func (v *View) GetWatchSettings(w http.ResponseWriter, _ *http.Request) {
	cfg := v.Reg.Config()
	httpserver.WriteJSON(w, http.StatusOK, WatchSettingsPage{
		Watch: cfg.GlobalWatch(), DefaultSeconds: protocol.DefaultWatchSeconds, MaxSeconds: protocol.MaxWatchSeconds,
		MaxPatterns: protocol.MaxWatchPatterns, MaxPattern: protocol.MaxWatchPattern, Problem: problemOf(cfg, rosdockyml.GlobalPath),
	})
}

// PutWatchSettings is PUT /api/settings/watch: the key watch of the global file.
func (v *View) PutWatchSettings(w http.ResponseWriter, r *http.Request) {
	var s rosdockyml.WatchSettings
	if !httpserver.ReadJSON(w, r, maxSettingsBody, &s) {
		return
	}
	if err := v.Reg.SetGlobalWatch(r.Context(), s, actorOf(r)); err != nil {
		v.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
