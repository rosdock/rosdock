package netview

import (
	"testing"
)

// D-83: every tone carries white text with WCAG AA, also as a line on the white page.
func TestPaletteContrast(t *testing.T) {
	for _, f := range Palette {
		for _, c := range f.Tones {
			if got := Contrast(c, TextLight); got < 4.5 {
				t.Errorf("%s %s: contrast %.2f with white text", f.Name, c, got)
			}
			if TextOn(c) != TextLight {
				t.Errorf("%s %s: text colour %s", f.Name, c, TextOn(c))
			}
		}
	}
	if TextOn("#f0f0f0") != TextDark || TextOn("#000000") != TextLight {
		t.Fatal("TextOn")
	}
	if c := Contrast("#ffffff", "#000000"); c < 20.9 || c > 21.1 {
		t.Fatalf("contrast black on white %.2f", c)
	}
}

// D-83: the colours stay apart, also under simulated red-green deficiency, and none can be
// taken for a protection colour of 6.15.
func TestPaletteDistances(t *testing.T) {
	all := Tones()
	if len(all) != 24 {
		t.Fatalf("%d tones", len(all))
	}
	for i := range all {
		for j := i + 1; j < len(all); j++ {
			if d := Distance(all[i], all[j], nil); d < 0.05 {
				t.Errorf("%s and %s too close: %.3f", all[i], all[j], d)
			}
		}
		if NearProtection(all[i]) {
			t.Errorf("%s is close to a protection colour", all[i])
		}
		// Protanopia darkens red a lot, so a dark tone comes closer to it there; the hatching
		// and the text of a protection kind still tell them apart (prompt 9: colour is never
		// the only information).
		for _, p := range ProtectionColors {
			for _, sim := range []*[3][3]float64{nil, &Deuteranopia, &Protanopia} {
				limit := 0.1
				if sim != nil {
					limit = 0.06
				}
				if d := Distance(all[i], p, sim); d < limit {
					t.Errorf("%s and protection colour %s: %.3f", all[i], p, d)
				}
			}
		}
	}
	// The families differ in their middle tone also for people with a red-green deficiency.
	for i := range Palette {
		for j := i + 1; j < len(Palette); j++ {
			a, b := Palette[i].Tones[1], Palette[j].Tones[1]
			for name, sim := range map[string]*[3][3]float64{"deuteranopia": &Deuteranopia, "protanopia": &Protanopia} {
				if d := Distance(a, b, sim); d < 0.02 {
					t.Errorf("%s and %s under %s: %.3f", Palette[i].Name, Palette[j].Name, name, d)
				}
			}
		}
		// The tones of a family differ in lightness.
		f := Palette[i].Tones
		if !(Luminance(f[0]) < Luminance(f[1]) && Luminance(f[1]) < Luminance(f[2])) {
			t.Errorf("%s: tones not from dark to light", Palette[i].Name)
		}
	}
	if !NearProtection("#d64546") || !NearProtection("#30ad60") || NearProtection("#2855ad") {
		t.Fatal("NearProtection")
	}
}

// 6.21: the colour follows from names only, networks of a stack share a family.
func TestAutoColor(t *testing.T) {
	if a, b := AutoColor("web", "web_default"), AutoColor("web", "web_default"); a != b {
		t.Fatal("not stable")
	}
	family := func(c string) string {
		for _, f := range Palette {
			for _, t := range f.Tones {
				if t == c {
					return f.Name
				}
			}
		}
		return ""
	}
	for _, n := range []string{"web_default", "web_db", "web_cache", "web_x"} {
		if family(AutoColor("web", n)) != family(AutoColor("web", "web_default")) {
			t.Fatalf("%s left the family of its stack", n)
		}
	}
	if AutoColor("", "traefik_public") != AutoColor("traefik_public", "traefik_public") {
		t.Fatal("without project the name chooses the family")
	}
	// The values are fixed: a change would recolour every network everywhere (6.21).
	if got := AutoColor("web", "web_default"); got != fixedWebDefault {
		t.Fatalf("AutoColor changed: %s", got)
	}
}

const fixedWebDefault = "#004e6f"
