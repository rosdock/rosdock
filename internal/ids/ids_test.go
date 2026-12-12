package ids

import (
	"slices"
	"testing"
	"time"
)

func TestFormat(t *testing.T) {
	for range 1000 {
		if id := New(); !Valid(id) {
			t.Fatalf("invalid id %q", id)
		}
	}
	for _, bad := range []string{"", "x", "0190a5b4-0000-4000-8000-000000000000", "0190A5B4-0000-7000-8000-000000000000",
		"0190a5b4-0000-7000-c000-000000000000", "0190a5b4000070008000000000000000"} {
		if Valid(bad) {
			t.Errorf("%q valid", bad)
		}
	}
}

func TestOrderedByTime(t *testing.T) {
	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	var list []string
	for i := range 100 {
		list = append(list, At(base.Add(time.Duration(i)*time.Millisecond)))
	}
	if !slices.IsSorted(list) {
		t.Error("IDs of later times do not sort after earlier ones")
	}
	if got := At(base)[:13]; got != "01a26944-1800" {
		t.Errorf("time prefix = %s", got)
	}
}

// IDs of the same millisecond sort in the order they were made.
func TestOrderedWithinMillisecond(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	list := make([]string, 10000)
	for i := range list {
		list[i] = At(now)
		if !Valid(list[i]) || list[i][:13] != "01a26944-1800" {
			t.Fatalf("id %q", list[i])
		}
	}
	if !slices.IsSorted(list) {
		t.Error("IDs of one millisecond are not in order")
	}
	// An earlier time still gets its own prefix.
	if got := At(now.Add(-time.Second))[:13]; got != "01a26944-1418" {
		t.Errorf("earlier time prefix = %s", got)
	}
}

func TestUnique(t *testing.T) {
	seen := map[string]bool{}
	now := time.Now()
	for range 100000 {
		id := At(now)
		if seen[id] {
			t.Fatal("duplicate id")
		}
		seen[id] = true
	}
}
