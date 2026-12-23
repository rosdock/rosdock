package metricsdb

import (
	"context"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

// D-174: every container is in exactly one of the seven states.
func TestCountStates(t *testing.T) {
	o := &protocol.StateObjects{Containers: []protocol.Container{
		{Name: "a", State: "running"},
		{Name: "b", State: "running", Health: "healthy"},
		{Name: "c", State: "running", Health: "starting"},
		{Name: "d", State: "running", Health: "unhealthy"},
		{Name: "e", State: "restarting", ExitCode: 1},
		{Name: "f", State: "paused"},
		{Name: "g", State: "exited", ExitCode: 0}, // Sablier starts it on demand
		{Name: "h", State: "exited", ExitCode: 0},
		{Name: "i", State: "created"},
		{Name: "j", State: "exited", ExitCode: 137},
		{Name: "k", State: "dead"},
		{Name: "l", State: "running", Health: "unhealthy"}, // named for Sablier, but running
	}}
	got := CountStates(o, func(name string) bool { return name == "g" || name == "l" })
	want := States{Running: 3, Unhealthy: 2, Restarting: 1, Paused: 1, Sleeping: 1, Stopped: 2, Failed: 2}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if (CountStates(nil, nil) != States{}) {
		t.Fatal("a host without a state has containers")
	}
}

// The states lie on the minute, once each, under the series of the host, and go with the
// retention like the other days.
func TestAddStates(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	s, db := openStore(t, &now)
	ctx := context.Background()
	at := now.Add(30 * time.Second)
	if err := s.AddStates(ctx, at, map[string]States{"nas": {Running: 3, Failed: 1}, "pi": {Sleeping: 2}}); err != nil {
		t.Fatal(err)
	}
	// The same minute again changes nothing.
	if err := s.AddStates(ctx, at.Add(10*time.Second), map[string]States{"nas": {Running: 9}}); err != nil {
		t.Fatal(err)
	}
	table := statesTable(day(at.Unix()))
	var n, running, failed int
	var tm int64
	if err := db.Read().QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil || n != 2 {
		t.Fatalf("rows %d %v", n, err)
	}
	if err := db.Read().QueryRow(`SELECT m.t, m.running, m.failed FROM `+table+` m JOIN series s ON s.id = m.series
		WHERE s.agent = 'nas' AND s.container = ''`).Scan(&tm, &running, &failed); err != nil || running != 3 || failed != 1 || tm%60 != 0 {
		t.Fatalf("nas: %d %d %d %v", tm, running, failed, err)
	}

	// Past the retention the day goes as a whole.
	now = now.Add(s.Retention() + 48*time.Hour)
	if err := s.Clean(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Read().QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name = ?`, table).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the old day of the states is still there: %d %v", n, err)
	}
}
