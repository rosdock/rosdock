package agents

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
)

// The files of the stacks of every host (architecture D-150). The server asks each host for
// them with a job adopt.scan: once it is connected, then every hour, and a minute after a
// container started or stopped. What a host answered stays in memory; after a restart of the
// server it is asked again.
const (
	scanEvery  = time.Hour
	scanSettle = time.Minute
	scanRetry  = 5 * time.Minute
	scanOld    = 24 * time.Hour // for a host whose rosdock does not know the job
	// maxScans bounds the hosts asked at once, so that a start with many of them stays calm.
	maxScans = 8
)

// CodeScanOld: the rosdock of the host is too old to list its stacks.
const CodeScanOld = "stacks.agent_old"

// codeScanFailed: the server itself could not ask, such as for a database that does not write.
const codeScanFailed = "stacks.scan_failed"

// Stacks is what is known about the files of the stacks of a host.
type Stacks struct {
	Scan     *protocol.StackScan // the last answer; nil before the first. Shared: never changed
	At       time.Time           // when it was asked for
	Code     string              // why the last try gave no answer; "" if it did
	Scanning bool
}

// stackScan is the state of it. Fields are guarded by Registry.mu.
type stackScan struct {
	last    Stacks
	next    time.Time     // when to ask again; zero means now
	version string        // of the rosdock that gave the last answer
	done    chan struct{} // closed when the running scan ends; nil without one
	again   bool          // the containers changed while a scan was running
}

func (s *stackScan) state() Stacks {
	out := s.last
	out.Scanning = s.done != nil
	return out
}

// soon asks again in a moment: the containers changed, so the files may have too.
func (s *stackScan) soon(now time.Time) {
	s.again = s.done != nil
	if at := now.Add(scanSettle); s.next.After(at) {
		s.next = at
	}
}

// scanDue starts the scans whose time has come.
func (r *Registry) scanDue(ctx context.Context) {
	if !r.o.ScanStacks {
		return
	}
	now := r.o.Now()
	var due []string
	r.mu.Lock()
	running := 0
	all := make([]*agent, 0, len(r.byName)+1)
	if r.local != nil {
		all = append(all, r.local)
	}
	for _, a := range r.byName {
		all = append(all, a)
	}
	for _, a := range all {
		if a.stacks.done != nil {
			running++
		}
	}
	for _, a := range all {
		if running+len(due) >= maxScans || r.closed {
			break
		}
		// Only after the first state: the host is up and has its settings. A new version of its
		// rosdock may know what the old one did not.
		if a.stacks.done == nil && a.objects != nil && (a == r.local || r.connected(a, now)) &&
			(!now.Before(a.stacks.next) || a.stacks.last.Code == CodeScanOld && a.version != a.stacks.version) {
			due = append(due, a.name)
		}
	}
	r.mu.Unlock()
	for _, name := range due {
		go func() {
			if err := r.ScanStacks(ctx, name); err != nil && ctx.Err() == nil {
				r.log.Debug("the stacks of a host could not be listed", logx.KeyArea, "jobs", "agent", name, "err", err)
			}
		}()
	}
}

// ScanStacks asks a host for the files of its stacks and waits for the answer. Two calls at
// the same time share one job.
func (r *Registry) ScanStacks(ctx context.Context, name string) error {
	r.mu.Lock()
	a := r.host(name)
	if a == nil {
		r.mu.Unlock()
		return ErrNotFound
	}
	if done := a.stacks.done; done != nil {
		r.mu.Unlock()
		select {
		case <-done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if a != r.local && !r.connected(a, r.o.Now()) {
		r.mu.Unlock()
		return ErrUnreachable
	}
	done, at := make(chan struct{}), r.o.Now()
	a.stacks.done = done
	r.mu.Unlock()

	// The job goes on when the caller leaves: its answer serves everybody.
	scan, code, err := r.scan(context.WithoutCancel(ctx), name)

	r.mu.Lock()
	s := &a.stacks
	changed := s.last.Code != code || scan != nil && !reflect.DeepEqual(s.last.Scan, scan)
	s.last.Code, s.version, s.done = code, a.version, nil
	switch {
	case scan != nil:
		s.last.Scan, s.last.At, s.next = scan, at, at.Add(scanEvery)
	case code == CodeScanOld:
		s.next = at.Add(scanOld)
	default:
		s.next = at.Add(scanRetry)
	}
	if s.again && code != CodeScanOld {
		s.again = false
		s.soon(r.o.Now())
	}
	r.mu.Unlock()
	close(done)
	if changed {
		r.changed(name)
	}
	return err
}

func (r *Registry) scan(ctx context.Context, name string) (*protocol.StackScan, string, error) {
	j, err := r.newJob(ctx, name, protocol.KindAdoptScan, audit.ActorBot, protocol.AdoptScanParams{})
	if err != nil {
		return nil, codeScanFailed, err
	}
	res, err := r.wait(ctx, j)
	var je *JobError
	switch {
	case errors.As(err, &je) && je.Code == protocol.ResultKindUnknown:
		return nil, CodeScanOld, err
	case errors.As(err, &je):
		return nil, je.Code, err
	case errors.Is(err, ErrJobExpired):
		return nil, protocol.ResultExpired, err
	case err != nil:
		return nil, codeScanFailed, err
	}
	var scan protocol.StackScan
	if err := res.DecodeData(&scan); err != nil { // checked when it arrived
		return nil, CodeResultInvalid, err
	}
	return &scan, "", nil
}
