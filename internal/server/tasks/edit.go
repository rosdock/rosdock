package tasks

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

// NextDue returns the due date of the next task of a repeating one (D-160): the due date
// moved on by the interval until it lies after today. From the 31st, a month without it gets
// its last day.
func NextDue(due, repeat string, today time.Time) (string, error) {
	d, err := ParseDate(due)
	if err != nil {
		return "", err
	}
	t := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	for n := 1; ; n++ {
		var next time.Time
		switch repeat {
		case RepeatWeekly:
			next = d.AddDate(0, 0, 7*n)
		case RepeatMonthly:
			next = addMonths(d, n)
		case RepeatYearly:
			next = addMonths(d, 12*n)
		default:
			return "", errors.New("repeat: weekly, monthly or yearly")
		}
		if next.After(t) {
			return next.Format(time.DateOnly), nil
		}
		if n > 100000 {
			return "", errors.New("due: too far in the past")
		}
	}
}

// addMonths adds n months to d and keeps the day, or takes the last day of a shorter month.
func addMonths(d time.Time, n int) time.Time {
	first := time.Date(d.Year(), d.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(d.Day(), last)-1)
}

// box is a list item that starts with a check box: "- [ ] text", "* [x] text", "1. [ ] text",
// also indented or in a quote.
var box = regexp.MustCompile(`^((?:[ \t]*>)*[ \t]*(?:[-*+]|[0-9]{1,9}[.)])[ \t]+\[)([ xX])(\][ \t])`)

// ErrBoxMoved: the line has no check box in the state the UI showed; the text changed.
var ErrBoxMoved = errors.New("the check box is not where it was")

// SetBox sets the check box in line (0-based, in the text below the head) to checked. want
// is the state the UI showed before the click.
func SetBox(body string, line int, want, checked bool) (string, error) {
	lines := strings.Split(body, "\n")
	if line < 0 || line >= len(lines) {
		return "", ErrBoxMoved
	}
	m := box.FindStringSubmatchIndex(lines[line])
	if m == nil {
		return "", ErrBoxMoved
	}
	cur := lines[line][m[4]:m[5]] != " "
	if cur != want {
		return "", ErrBoxMoved
	}
	mark := " "
	if checked {
		mark = "x"
	}
	lines[line] = lines[line][:m[4]] + mark + lines[line][m[5]:]
	return strings.Join(lines, "\n"), nil
}

// ClearBoxes empties every check box of the text, for the next task of a repeating one.
// Lines inside a fenced code block stay as they are.
func ClearBoxes(body string) string {
	lines := strings.Split(body, "\n")
	eachBox(lines, func(i int, m []int) {
		lines[i] = lines[i][:m[4]] + " " + lines[i][m[5]:]
	})
	return strings.Join(lines, "\n")
}

// CountBoxes counts the check boxes of the text and the checked ones, outside fenced code
// blocks like ClearBoxes (D-167: the steps of a task in the list).
func CountBoxes(body string) (done, total int) {
	lines := strings.Split(body, "\n")
	eachBox(lines, func(i int, m []int) {
		total++
		if lines[i][m[4]:m[5]] != " " {
			done++
		}
	})
	return done, total
}

// eachBox calls fn with each line that starts with a check box and the match of box, skipping
// fenced code blocks.
func eachBox(lines []string, fn func(i int, m []int)) {
	fence := ""
	for i, l := range lines {
		t := strings.TrimLeft(l, " \t>")
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = t[:3]
			continue
		}
		if m := box.FindStringSubmatchIndex(l); m != nil {
			fn(i, m)
		}
	}
}
