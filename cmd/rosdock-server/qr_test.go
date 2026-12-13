package main

import (
	"strings"
	"testing"

	"rsc.io/qr"
)

func TestGroups(t *testing.T) {
	for in, want := range map[string]string{
		"":          "",
		"ABCD":      "ABCD",
		"ABCDE":     "ABCD E",
		"ABCDEFGH":  "ABCD EFGH",
		"ABCDEFGHI": "ABCD EFGH I",
	} {
		if got := groups(in, 4); got != want {
			t.Errorf("groups(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestQRText draws a code and reads it back from the half blocks: every module of the code
// and of the light border must come out as drawn, and the border is qrQuiet modules wide on
// every side, the bottom included.
func TestQRText(t *testing.T) {
	text := "otpauth://totp/rosdock:rosdock.example.com?algorithm=SHA1&digits=6&issuer=rosdock&period=30&secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	out, err := qrText(text)
	if err != nil {
		t.Fatal(err)
	}
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		t.Fatal(err)
	}
	width := code.Size + 2*qrQuiet
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != (width+1)/2 {
		t.Fatalf("%d lines, want %d", len(lines), (width+1)/2)
	}
	if width%2 == 0 {
		t.Fatalf("width %d is even; a QR code has an odd number of rows", width)
	}
	// The last line holds only the last border row: light half blocks over the terminal's
	// background.
	last := lines[len(lines)-1]
	if want := "\x1b[97;49m" + strings.Repeat("▀", width) + "\x1b[0m"; last != want {
		t.Errorf("last line %q, want %q", last, want)
	}
	for row, line := range lines[:len(lines)-1] {
		cells, ok := strings.CutPrefix(line, "\x1b[30;107m")
		if !ok {
			t.Fatalf("line %d: no colours: %q", row, line)
		}
		if cells, ok = strings.CutSuffix(cells, "\x1b[0m"); !ok {
			t.Fatalf("line %d: no reset: %q", row, line)
		}
		runes := []rune(cells)
		if len(runes) != width {
			t.Fatalf("line %d: %d columns, want %d", row, len(runes), width)
		}
		for col, r := range runes {
			x, y := col-qrQuiet, 2*row-qrQuiet
			top, bottom := code.Black(x, y), code.Black(x, y+1)
			want := map[[2]bool]rune{{true, true}: '█', {true, false}: '▀', {false, true}: '▄', {false, false}: ' '}[[2]bool{top, bottom}]
			if r != want {
				t.Fatalf("line %d, column %d: %q, want %q", row, col, r, want)
			}
		}
	}
	// The border is light: the first and the last line hold no black module.
	if strings.ContainsAny(lines[0], "█▀▄") {
		t.Errorf("first line not light: %q", lines[0])
	}
}
