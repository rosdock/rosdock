package updates

import (
	"testing"
	"time"
	_ "time/tzdata" // Europe/Berlin also where the system has no zone files

	"github.com/rosdock/rosdock/internal/server/rosdockyml"
)

// D-166: with a time of day the rounds start at that time, and for an interval below a day
// each interval after it; a round asked by hand does not move them, an old start gives a slot
// in the past.
func TestNextRound(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{o: Options{Zone: berlin}}
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, berlin) }
	u := func(hours int, checkAt string) rosdockyml.UpdateSettings {
		return rosdockyml.UpdateSettings{CheckIntervalHours: hours, CheckAt: checkAt}
	}
	for _, c := range []struct {
		name    string
		started time.Time
		u       rosdockyml.UpdateSettings
		want    time.Time
	}{
		{"no time: an interval later", at(18, 14, 7), u(24, ""), at(19, 14, 7)},
		{"daily, the round at the time", at(18, 3, 0).Add(5 * time.Second), u(24, "03:00"), at(19, 3, 0)},
		{"daily, a round by hand in the afternoon", at(18, 14, 0), u(24, "03:00"), at(19, 3, 0)},
		{"daily, a round by hand just after midnight", at(18, 0, 30), u(24, "03:00"), at(18, 3, 0)},
		{"daily, a round by hand in the evening", at(18, 21, 0), u(24, "03:00"), at(19, 3, 0)},
		{"daily, a round by hand just before the slot", at(18, 2, 30), u(24, "03:00"), at(19, 3, 0)},
		{"hourly, the round at the time", at(18, 3, 0), u(1, "03:00"), at(18, 4, 0)},
		{"every 6 hours from 03:00", at(18, 3, 0), u(6, "03:00"), at(18, 9, 0)},
		{"every 6 hours, slots wrap past midnight", at(18, 21, 0), u(6, "03:00"), at(19, 3, 0)},
		{"every 6 hours, by hand in between", at(18, 10, 0), u(6, "03:00"), at(18, 15, 0)},
		{"every 8 hours from 23:30", at(18, 23, 30), u(8, "23:30"), at(19, 7, 30)},
		{"every 2 days", at(18, 3, 0), u(48, "03:00"), at(20, 3, 0)},
		{"every 2 days, by hand", at(18, 14, 0), u(48, "03:00"), at(20, 3, 0)},
		{"every 3 days", at(18, 3, 0), u(72, "03:00"), at(21, 3, 0)},
		{"every 3 days, by hand", at(18, 14, 0), u(72, "03:00"), at(21, 3, 0)},
		{"every 10 days", at(1, 3, 0), u(240, "03:00"), at(11, 3, 0)},
		{"an interval that does not fit counts from the start", at(18, 14, 0), u(5, "03:00"), at(18, 19, 0)},
		{"the server was off: the slot is in the past", at(10, 3, 0), u(24, "03:00"), at(11, 3, 0)},
	} {
		if got := s.nextRound(c.started, c.u); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got.In(berlin), c.want)
		}
	}
	// Over the change to summer time the slot stays at 03:00 of the clock on the wall.
	before := time.Date(2027, 3, 27, 3, 0, 0, 0, berlin)
	if got, want := s.nextRound(before, u(24, "03:00")), time.Date(2027, 3, 28, 3, 0, 0, 0, berlin); !got.Equal(want) {
		t.Errorf("summer time: %v, want %v", got, want)
	}
	// Without a zone the time counts in UTC.
	s = &Service{}
	if got, want := s.nextRound(time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC), u(24, "03:00")), time.Date(2026, 12, 19, 3, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("UTC: %v, want %v", got, want)
	}
}
