package server

import (
	"context"
	"log/slog"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/events"
)

// navRecount is how often the numbers of the navigation are counted again, so that errors
// older than 24 hours drop out without a new entry.
const navRecount = 5 * time.Minute

// navInfo is the event "nav": the errors of the last 24 hours as a number in the navigation
// (prompt 6.14).
type navInfo struct {
	Errors      int `json:"errors"`
	Unreachable int `json:"unreachable"` // agents not reachable and not muted (6.23)
	Pending     int `json:"pending"`     // trust changes that wait for a person (architecture 6.3)
	Findings    int `json:"findings"`    // findings with level error that are not hidden (D-122)
	Updates     int `json:"updates"`     // containers with a new image under their tag or a pulled one (D-129)
}

type nav struct {
	audit *audit.Log
	hub   *events.Hub
	log   *slog.Logger
	now   func() time.Time
	dirty chan struct{}
	// unreachable and pending count agents and open trust changes; nil before they exist.
	unreachable func() int
	pending     func(context.Context) int
	findings    func() int
	updates     func() int
}

func newNav(al *audit.Log, log *slog.Logger) *nav {
	return &nav{audit: al, log: log, now: time.Now, dirty: make(chan struct{}, 1)}
}

func (n *nav) count(ctx context.Context) (navInfo, error) {
	c, err := n.audit.CountErrors(ctx, n.now().Add(-24*time.Hour))
	// A count cut off by the shutdown is no fault of the data directory.
	if err != nil && ctx.Err() == nil {
		n.log.Error("cannot count the errors of the audit log; check the data directory", logx.KeyArea, "audit", "err", err)
	}
	info := navInfo{Errors: c}
	if n.unreachable != nil {
		info.Unreachable = n.unreachable()
	}
	if n.pending != nil {
		info.Pending = n.pending(ctx)
	}
	if n.findings != nil {
		info.Findings = n.findings()
	}
	if n.updates != nil {
		info.Updates = n.updates()
	}
	return info, err
}

// snapshot is the state sent when a stream opens.
func (n *nav) snapshot(ctx context.Context) (any, error) {
	return n.count(ctx)
}

// changed asks for a new count. It never blocks: the audit log calls it.
func (n *nav) changed() {
	select {
	case n.dirty <- struct{}{}:
	default:
	}
}

// run sends the number after every new error entry, and every navRecount if it changed. It
// ends with ctx, without a last count: nobody is left to receive it.
func (n *nav) run(ctx context.Context) {
	last, _ := n.count(ctx)
	t := time.NewTicker(navRecount)
	defer t.Stop()
	for {
		force := false
		select {
		case <-ctx.Done():
			return
		case <-n.dirty:
			force = true
		case <-t.C:
		}
		// When the end comes together with a change or a tick, select picks one of the three
		// at random. After the end nothing is counted: the query would only be cut off.
		if ctx.Err() != nil {
			return
		}
		cur, err := n.count(ctx)
		if err == nil && (force || cur != last) {
			last = cur
			n.hub.Publish(events.TopicNav, events.TopicNav, cur)
		}
	}
}
