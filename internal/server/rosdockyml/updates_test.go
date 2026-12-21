package rosdockyml

import (
	"slices"
	"strings"
	"testing"

	"github.com/rosdock/rosdock/internal/server/imageupd"
)

func TestRegistriesKey(t *testing.T) {
	c, err := FromFiles(map[string]string{GlobalPath: "sites: {}\n"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.Registries(), imageupd.DefaultRegistries()) || c.RegistriesSet() {
		t.Errorf("without key: %v", c.Registries())
	}
	c, err = FromFiles(map[string]string{GlobalPath: "registries: [registry.example.com:5000, ghcr.io]\n"})
	if err != nil || !slices.Equal(c.Registries(), []string{"ghcr.io", "registry.example.com:5000"}) || !c.RegistriesSet() {
		t.Errorf("with key: %v, %v", c.Registries(), err)
	}
	c, err = FromFiles(map[string]string{GlobalPath: "registries: []\n"})
	if err != nil || len(c.Registries()) != 0 {
		t.Errorf("empty list allows none: %v, %v", c.Registries(), err)
	}
	for _, bad := range []string{"registries: [GHCR.io]\n", "registries: [ghcr.io, ghcr.io]\n", "registries: [https://ghcr.io]\n",
		"registries: [localhost]\n", "registries: ghcr.io\n", "registries: [" + strings.Repeat("a.b,", MaxRegistries) + "c.d]\n"} {
		if _, err := FromFiles(map[string]string{GlobalPath: bad}); err == nil {
			t.Errorf("accepted: %q", bad)
		}
	} // D-141: 0 switches "no update for a long time" off.
	if c, err := FromFiles(map[string]string{GlobalPath: "updates: {stale_after_days: 0}\n"}); err != nil || c.Updates().StaleAfterDays != 0 {
		t.Errorf("stale off: %v", err)
	}
}

func TestUpdatesKey(t *testing.T) {
	c, _ := FromFiles(map[string]string{GlobalPath: "sites: {}\n"})
	if c.Updates() != DefaultUpdates {
		t.Errorf("default: %+v", c.Updates())
	}
	c, err := FromFiles(map[string]string{GlobalPath: "updates:\n  check_interval_hours: 0\n  platform: linux/arm64\n"})
	want := UpdateSettings{CheckIntervalHours: 0, RequestPauseSeconds: 10, StaleAfterDays: 180, Platform: "linux/arm64"}
	if err != nil || c.Updates() != want {
		t.Errorf("partial: %+v, %v", c.Updates(), err)
	}
	for _, bad := range []string{"updates: {check_interval_hours: -1}\n", "updates: {check_interval_hours: 721}\n",
		"updates: {request_pause_seconds: 0}\n", "updates: {stale_after_days: -1}\n", "updates: {stale_after_days: 3651}\n", "updates: {platform: amd64}\n",
		"updates: {other: 1}\n", "updates: {check_interval_hours: \"24\"}\n",
		// D-166: a time of day as HH:MM, with an interval that fits into a day or is whole days.
		"updates: {check_at: \"3:00\"}\n", "updates: {check_at: \"24:00\"}\n", "updates: {check_at: \"03:60\"}\n",
		"updates: {check_at: \"03:00:00\"}\n", "updates: {check_at: \"０3:00\"}\n",
		"updates: {check_at: \"03:00\", check_interval_hours: 5}\n", "updates: {check_at: \"03:00\", check_interval_hours: 36}\n"} {
		if _, err := FromFiles(map[string]string{GlobalPath: bad}); err == nil {
			t.Errorf("accepted: %q", bad)
		}
	}
}

func TestUpdatesCheckAt(t *testing.T) {
	for _, good := range []string{"updates: {check_at: \"03:00\"}\n", "updates: {check_at: \"23:59\", check_interval_hours: 6}\n",
		"updates: {check_at: \"00:00\", check_interval_hours: 48}\n", "updates: {check_at: \"12:30\", check_interval_hours: 0}\n",
		"updates: {check_at: \"\", check_interval_hours: 5}\n"} {
		if _, err := FromFiles(map[string]string{GlobalPath: good}); err != nil {
			t.Errorf("refused %q: %v", good, err)
		}
	}
	for h, want := range map[int]bool{1: true, 2: true, 3: true, 4: true, 6: true, 8: true, 12: true, 24: true, 48: true, 720: true, 0: false, 5: false, 7: false, 36: false} {
		if SlotHours(h) != want {
			t.Errorf("SlotHours(%d) = %v", h, !want)
		}
	}
}

func TestSetRegistriesAndUpdates(t *testing.T) {
	src := []byte("# head\nsites:\n  home:\n    agents: [a1]\n")
	out, err := SetRegistries(src, []string{"registry.example.com", "ghcr.io"})
	if err != nil || !strings.Contains(string(out), "registries:\n- ghcr.io\n- registry.example.com\n") || !strings.HasPrefix(string(out), "# head\n") {
		t.Fatalf("set: %q, %v", out, err)
	}
	back, err := SetRegistries(out, imageupd.DefaultRegistries())
	if err != nil || strings.Contains(string(back), "registries") {
		t.Errorf("default list keeps the key: %q, %v", back, err)
	}
	if out, err := SetRegistries(src, nil); err != nil || !strings.Contains(string(out), "registries: []") {
		t.Errorf("empty list: %q, %v", out, err)
	}
	if _, err := SetRegistries(src, []string{"Bad"}); err == nil {
		t.Error("invalid registry written")
	}

	u := UpdateSettings{CheckIntervalHours: 6, RequestPauseSeconds: 5, StaleAfterDays: 90, Platform: "linux/arm/v7", CheckAt: "03:15"}
	out, err = SetUpdates(src, u)
	if err != nil {
		t.Fatal(err)
	}
	c, err := FromFiles(map[string]string{GlobalPath: string(out)})
	if err != nil || c.Updates() != u {
		t.Errorf("round trip: %+v, %v\n%s", c.Updates(), err, out)
	}
	back, err = SetUpdates(out, DefaultUpdates)
	if err != nil || strings.Contains(string(back), "updates") {
		t.Errorf("defaults keep the key: %q, %v", back, err)
	}
	if _, err := SetUpdates(src, UpdateSettings{CheckIntervalHours: 24}); err == nil {
		t.Error("invalid settings written")
	}
}
