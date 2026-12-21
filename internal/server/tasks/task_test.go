package tasks

import (
	"strings"
	"testing"
	"time"
)

const sample = `---
title: Backups prüfen
status: open
priority: high
tags: [wartung, backup]
due: 2027-01-31
repeat: monthly
links:
  - host: nas
    container: pihole
  - finding:
      host: nas
      code: socket.mounted
      kind: container
      object: pihole
created:
  at: 2026-12-20T10:00:00Z
  by: admin
---

Schritte:

- [ ] Snapshot ansehen
- [x] Restore testen
`

func TestParseAndFormat(t *testing.T) {
	task, err := Parse("backup", []byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if task.Title != "Backups prüfen" || task.Priority != PriorityHigh || task.Due != "2027-01-31" || task.Repeat != RepeatMonthly ||
		len(task.Tags) != 2 || len(task.Links) != 2 || task.Links[1].Finding.Code != "socket.mounted" || task.Created.By != "admin" {
		t.Fatalf("%+v", task)
	}
	if !strings.HasPrefix(task.Body, "Schritte:") || task.Version != VersionOf([]byte(sample)) {
		t.Fatalf("%q", task.Body)
	}
	out, err := Format(task)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse("backup", out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if again.Title != task.Title || again.Due != task.Due || again.Body != task.Body || len(again.Links) != 2 || !again.Created.At.Equal(task.Created.At) {
		t.Fatalf("%+v\n%s", again, out)
	}
	// Written by hand with CR LF and nothing but a title.
	min, err := Parse("x", []byte("---\r\ntitle: Kurz\r\n---\r\n"))
	if err != nil || min.Priority != PriorityNormal || min.Status != StatusOpen || min.Body != "" || min.Tags == nil || min.Links == nil {
		t.Fatalf("%+v %v", min, err)
	}
}

func TestParseRefuses(t *testing.T) {
	big := "---\ntitle: x\n---\n" + strings.Repeat("a", MaxBodyBytes+1)
	for name, src := range map[string]string{
		"no head":        "title: x\n",
		"no end":         "---\ntitle: x\n",
		"unknown key":    "---\ntitle: x\nowner: me\n---\n",
		"no title":       "---\npriority: low\n---\n",
		"two lines":      "---\ntitle: \"a\\nb\"\n---\n",
		"priority":       "---\ntitle: x\npriority: urgent\n---\n",
		"due":            "---\ntitle: x\ndue: 2027-02-30\n---\n",
		"repeat no due":  "---\ntitle: x\nrepeat: weekly\n---\n",
		"repeat":         "---\ntitle: x\ndue: 2027-01-01\nrepeat: daily\n---\n",
		"tag":            "---\ntitle: x\ntags: [\"a b\"]\n---\n",
		"tag twice":      "---\ntitle: x\ntags: [Bug, bug]\n---\n",
		"done open":      "---\ntitle: x\ndone: {at: 2026-01-01T00:00:00Z, by: a}\n---\n",
		"done no stamp":  "---\ntitle: x\nstatus: done\n---\n",
		"link two":       "---\ntitle: x\nlinks: [{site: home, host: nas}]\n---\n",
		"link none":      "---\ntitle: x\nlinks: [{}]\n---\n",
		"link no host":   "---\ntitle: x\nlinks: [{container: pihole}]\n---\n",
		"link name":      "---\ntitle: x\nlinks: [{host: NAS}]\n---\n",
		"finding code":   "---\ntitle: x\nlinks: [{finding: {code: X, kind: host, object: nas}}]\n---\n",
		"body too large": big,
		"not utf-8":      "---\ntitle: \xff\n---\n",
		"alias":          "---\ntitle: &a x\ntags: *a\n---\n",
	} {
		if _, err := Parse("x", []byte(src)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for id, ok := range map[string]bool{"abc": true, "backup-pruefen": true, "a": true, "-a": false, "A": false, "a_b": false,
		strings.Repeat("a", 64): true, strings.Repeat("a", 65): false, "": false} {
		if ValidID(id) != ok {
			t.Errorf("%q: %v", id, !ok)
		}
	}
	for p, want := range map[string]string{"_tasks/a.md": "a", "_tasks/sub/a.md": "", "_tasks/a.txt": "", "x/_tasks/a.md": "", "_tasks/.md": ""} {
		if id, _ := IDOf(p); id != want {
			t.Errorf("%s: %q", p, id)
		}
	}
}

func TestNextDue(t *testing.T) {
	today := time.Date(2027, 3, 10, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ due, repeat, want string }{
		{"2027-03-10", RepeatWeekly, "2027-03-17"},
		{"2027-03-12", RepeatWeekly, "2027-03-19"},
		{"2027-01-01", RepeatWeekly, "2027-03-12"},
		{"2027-01-31", RepeatMonthly, "2027-03-31"},
		{"2026-12-31", RepeatMonthly, "2027-03-31"},
		{"2027-03-10", RepeatMonthly, "2027-04-10"},
		{"2026-01-31", RepeatMonthly, "2027-03-31"},
		{"2024-02-29", RepeatYearly, "2028-02-29"},
		{"2026-02-28", RepeatYearly, "2028-02-28"},
	} {
		got, err := NextDue(tc.due, tc.repeat, today)
		if err != nil || got != tc.want {
			t.Errorf("%s %s: %s %v, want %s", tc.due, tc.repeat, got, err, tc.want)
		}
	}
	// Monthly from the 31st: a shorter month gets its last day.
	if got, _ := NextDue("2027-01-31", RepeatMonthly, time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC)); got != "2027-02-28" {
		t.Fatal(got)
	}
	if _, err := NextDue("2027-01-31", "daily", today); err == nil {
		t.Fatal("daily accepted")
	}
}

func TestBoxes(t *testing.T) {
	// A lone CR ends a line, as for marked in the UI: line 1 is the box "m".
	cr, err := Parse("cr", []byte("---\ntitle: T\ncreated: {at: 2027-01-01T00:00:00Z, by: x}\n---\n\nx\r- [ ] m\n- [ ] k"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := SetBox(cr.Body, 1, false, true); err != nil || got != "x\n- [x] m\n- [ ] k" {
		t.Fatalf("%q %v", got, err)
	}
	body := "Text\n- [ ] eins\n  * [x] zwei\n> 1. [ ] drei\n```\n- [x] code\n```\n- [] kein"
	got, err := SetBox(body, 1, false, true)
	if err != nil || !strings.Contains(got, "- [x] eins") {
		t.Fatalf("%q %v", got, err)
	}
	if got, err = SetBox(got, 2, true, false); err != nil || !strings.Contains(got, "  * [ ] zwei") {
		t.Fatalf("%q %v", got, err)
	}
	if got, err = SetBox(got, 3, false, true); err != nil || !strings.Contains(got, "> 1. [x] drei") {
		t.Fatalf("%q %v", got, err)
	}
	for _, tc := range []struct {
		line int
		want bool
	}{{0, false}, {1, false}, {7, false}, {-1, false}, {99, false}} {
		if _, err := SetBox(got, tc.line, tc.want, true); err == nil {
			t.Errorf("line %d accepted", tc.line)
		}
	}
	cleared := ClearBoxes(got)
	if strings.Contains(cleared, "[x] eins") || strings.Contains(cleared, "[x] drei") || !strings.Contains(cleared, "- [x] code") {
		t.Fatalf("%q", cleared)
	}
	// The steps of the list: the boxes outside the code block, "[]" is none.
	if done, total := CountBoxes(got); done != 2 || total != 3 {
		t.Errorf("CountBoxes: %d of %d, want 2 of 3", done, total)
	}
	if done, total := CountBoxes(cleared); done != 0 || total != 3 {
		t.Errorf("CountBoxes after clearing: %d of %d", done, total)
	}
}
