// Package netview prepares the Docker data of a host for the graph, the IP plan and the
// search (prompt 2.1, 6.21, D-67, D-95, D-96, D-101): the purpose, hub and colour of every
// network and the role of every container. The layout is done by the browser (D-79).
package netview

import (
	"hash/fnv"
	"math"
	"strconv"
)

// Family is one family of network colours: three tones from dark to light (D-83).
type Family struct {
	Name  string    `json:"name"`
	Tones [3]string `json:"tones"`
}

// Palette holds the colours networks get without a setting (D-83). No green, yellow or red,
// which belong to the protection kinds of 6.15; white text on every tone keeps WCAG AA, and
// the colours stay apart under simulated red-green deficiency (palette_test.go). Changing a
// value changes the colour of networks on every host and in every export.
var Palette = [8]Family{
	{"teal", [3]string{"#084949", "#076262", "#027c7c"}},
	{"sky", [3]string{"#004e6f", "#06658e", "#0f7eae"}},
	{"blue", [3]string{"#012775", "#123d93", "#2855ad"}},
	{"indigo", [3]string{"#23086b", "#342684", "#473e9e"}},
	{"violet", [3]string{"#502180", "#663a99", "#7d52b3"}},
	{"plum", [3]string{"#510057", "#6a1c70", "#833688"}},
	{"rose", [3]string{"#7b0f4d", "#952c63", "#b0457b"}},
	{"graphite", [3]string{"#2e3339", "#43484e", "#595e64"}},
}

// Text colours on a network colour.
const (
	TextLight = "#ffffff"
	TextDark  = "#1b1f27"
)

// ProtectionColors are the colours of the protection kinds (6.15): open, restricted and
// protected. A colour set by hand close to one of them gets a warning (D-97).
var ProtectionColors = []string{"#d64545", "#d9a21a", "#2fae61"}

func hash(s string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return h.Sum32()
}

// AutoColor returns the colour of a network without a setting: the family follows from
// its Compose project (else from its name), the tone from its name, so the networks of a
// stack share a family and a network has the same colour everywhere (6.21, D-83).
func AutoColor(project, network string) string {
	key := project
	if key == "" {
		key = network
	}
	return Palette[hash(key)%uint32(len(Palette))].Tones[hash(network)%3]
}

// FamilyColor returns the middle tone of the family of a name, for a purpose without a
// colour of its own.
func FamilyColor(name string) string {
	return Palette[hash(name)%uint32(len(Palette))].Tones[1]
}

// rgb reads #rrggbb.
func rgb(c string) (r, g, b float64, ok bool) {
	if len(c) != 7 || c[0] != '#' {
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(c[1:], 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return float64(v>>16) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255, true
}

func linear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

// Luminance is the relative luminance of WCAG 2.
func Luminance(c string) float64 {
	r, g, b, ok := rgb(c)
	if !ok {
		return 0
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

// Contrast is the contrast ratio of WCAG 2.
func Contrast(a, b string) float64 {
	la, lb := Luminance(a), Luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// TextOn returns the text colour with the higher contrast on c (D-97).
func TextOn(c string) string {
	if Contrast(c, TextLight) >= Contrast(c, TextDark) {
		return TextLight
	}
	return TextDark
}

// oklab converts linear sRGB to OKLab.
func oklab(r, g, b float64) [3]float64 {
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	return [3]float64{
		0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
		1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
		0.0259040371*l + 0.7827717662*m - 0.8086757660*s,
	}
}

// Simulations of colour vision deficiency (Machado, Oliveira, Fernandes 2009, severity 1).
var (
	Deuteranopia = [3][3]float64{{0.367322, 0.860646, -0.227968}, {0.280085, 0.672501, 0.047413}, {-0.011820, 0.042940, 0.968881}}
	Protanopia   = [3][3]float64{{0.152286, 1.052583, -0.204868}, {0.114503, 0.786281, 0.099216}, {-0.003882, -0.048116, 1.051998}}
)

// Distance is the distance of two colours in OKLab; with a simulation matrix, as a person
// with that deficiency sees them.
func Distance(a, b string, sim *[3][3]float64) float64 {
	pa, pb := point(a, sim), point(b, sim)
	return math.Sqrt((pa[0]-pb[0])*(pa[0]-pb[0]) + (pa[1]-pb[1])*(pa[1]-pb[1]) + (pa[2]-pb[2])*(pa[2]-pb[2]))
}

func point(c string, sim *[3][3]float64) [3]float64 {
	r, g, b, _ := rgb(c)
	v := [3]float64{linear(r), linear(g), linear(b)}
	if sim != nil {
		var w [3]float64
		for i := range 3 {
			w[i] = min(1, max(0, sim[i][0]*v[0]+sim[i][1]*v[1]+sim[i][2]*v[2]))
		}
		v = w
	}
	return oklab(v[0], v[1], v[2])
}

// NearProtection reports whether a colour is so close to a protection colour that the
// two could be taken for each other (D-97), also with a red-green deficiency.
func NearProtection(c string) bool {
	for _, p := range ProtectionColors {
		if Distance(c, p, nil) < nearLimit || Distance(c, p, &Deuteranopia) < nearLimitSim || Distance(c, p, &Protanopia) < nearLimitSim {
			return true
		}
	}
	return false
}

// The distances in OKLab below which a colour counts as close to a protection colour, for
// normal vision and under a simulated red-green deficiency. The palette keeps at least 0.1
// and 0.06 from all of them.
const (
	nearLimit    = 0.08
	nearLimitSim = 0.04
)

// Tones returns all colours of the palette, family by family, for the colour picker.
func Tones() []string {
	out := make([]string, 0, len(Palette)*3)
	for _, f := range Palette {
		out = append(out, f.Tones[:]...)
	}
	return out
}
