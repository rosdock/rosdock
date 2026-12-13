package main

import (
	"io"
	"os"
	"strings"

	"golang.org/x/term"
	"rsc.io/qr"
)

// qrQuiet is the light border around the code, in modules, as the QR standard asks. It must be
// at least 1: qrText relies on the last row being light.
const qrQuiet = 4

// qrText draws text as a QR code for a terminal: two rows of modules per line with the half
// blocks ▀ and ▄, black on white set by colour codes, so that it scans on light and dark
// terminals alike.
//
// A code always has an odd number of rows, border included. So the last line holds only the
// top half, a light border row over the terminal's own background, and the border is the
// same on all four sides.
func qrText(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	width, end := code.Size+2*qrQuiet, code.Size+qrQuiet
	var b strings.Builder
	for y := -qrQuiet; y < end; y += 2 {
		if y+1 == end {
			b.WriteString("\x1b[97;49m" + strings.Repeat("▀", width) + "\x1b[0m\n")
			continue
		}
		b.WriteString("\x1b[30;107m")
		for x := -qrQuiet; x < code.Size+qrQuiet; x++ {
			top, bottom := code.Black(x, y), code.Black(x, y+1)
			switch {
			case top && bottom:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bottom:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String(), nil
}

// isTerminal reports whether w is a terminal; a buffer or a pipe is not.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd())) // #nosec G115 -- a file descriptor fits into int
}
