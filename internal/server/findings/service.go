package findings

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"maps"
	"sort"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/logx"
	"github.com/rosdock/rosdock/internal/server/leaks"
	"github.com/rosdock/rosdock/internal/server/rosdockyml"
	"github.com/rosdock/rosdock/internal/server/store"
)

// The current findings of every host (D-120): computed after every delivery of a state and
// every change of the settings, kept in memory and in the table findings, so that "since when"
// survives a restart. A finding that is gone is deleted.

// MaxPerHost bounds the findings of one host; the worst are kept (TB6).
const MaxPerHost = 5000

// refresh is how often last_seen of an unchanged finding is written again.
const refresh = 15 * time.Minute

// settle lets deliveries that arrive together share one computation.
const settle = 500 * time.Millisecond

// ServiceOptions are what the service needs from the rest of the server.
type ServiceOptions struct {
	DB  *store.DB
	Log *slog.Logger
	Now func() time.Time
	// Input returns what the rules of a host read; false if there is no such host any more.
	Input func(agent string) (Input, bool)
	// Hosts returns the names of all hosts, the server's own included.
	Hosts func() []string
	// Config returns the settings in effect.
	Config func() *rosdockyml.Config
	// Outside returns the plaintext secrets in files outside the folders of the hosts (D-161);
	// nil for none.
	Outside func() []leaks.Leak
	// OnChange is called after the findings of a host changed; "" for those of the settings.
	OnChange func(agent string)
}

// Service keeps the findings up to date.
type Service struct {
	o     ServiceOptions
	mu    sync.Mutex
	cur   map[string][]Finding // agent → findings, sorted; "" for the settings
	dirty map[string]bool
	all   bool
	wake  chan struct{}
}

// NewService loads the stored findings.
func NewService(ctx context.Context, o ServiceOptions) (*Service, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	s := &Service{o: o, cur: map[string][]Finding{}, dirty: map[string]bool{}, all: true, wake: make(chan struct{}, 1)}
	rows, err := o.DB.Read().QueryContext(ctx, `SELECT agent, code, kind, object, level, params, hidden_by, reason, first_seen, last_seen FROM findings`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var f Finding
		var params string
		var by, reason sql.NullString
		var first, last string
		if err := rows.Scan(&f.Agent, &f.Code, &f.Kind, &f.Object, &f.Level, &params, &by, &reason, &first, &last); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(params), &f.Params); err != nil || f.Params == nil {
			f.Params = map[string]string{}
		}
		if by.Valid {
			f.Hidden = &Hidden{By: by.String, Reason: reason.String}
		}
		f.FirstSeen, _ = store.ParseTime(first)
		f.LastSeen, _ = store.ParseTime(last)
		s.cur[f.Agent] = append(s.cur[f.Agent], f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, fs := range s.cur {
		Sort(fs)
	}
	return s, nil
}

// Changed asks for the findings of a host to be computed again; "" for all hosts and the
// settings, as after a change of the settings. It never blocks.
func (s *Service) Changed(agent string) {
	s.mu.Lock()
	if agent == "" {
		s.all = true
	} else {
		s.dirty[agent] = true
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run computes the findings whenever something changed, all of them at the start, until ctx
// ends.
func (s *Service) Run(ctx context.Context) {
	s.Changed("")
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(settle):
		}
		s.Flush(ctx)
	}
}

// Flush computes what was asked for since the last time, now.
func (s *Service) Flush(ctx context.Context) {
	s.mu.Lock()
	all, dirty := s.all, s.dirty
	s.all, s.dirty = false, map[string]bool{}
	known := map[string]bool{}
	for a := range s.cur {
		known[a] = true
	}
	s.mu.Unlock()
	if all {
		dirty[""] = true
		for _, h := range s.o.Hosts() {
			dirty[h] = true
		}
		for a := range known { // hosts that are gone lose their findings
			dirty[a] = true
		}
	}
	names := make([]string, 0, len(dirty))
	for a := range dirty {
		names = append(names, a)
	}
	sort.Strings(names)
	for _, a := range names {
		if ctx.Err() != nil {
			return
		}
		s.update(ctx, a)
	}
}

// update computes and stores the findings of one host, or of the settings for "".
func (s *Service) update(ctx context.Context, agent string) {
	var next []Finding
	if agent == "" {
		var outside []leaks.Leak
		if s.o.Outside != nil {
			outside = s.o.Outside()
		}
		next = Settings(s.o.Config(), outside)
	} else if in, ok := s.o.Input(agent); ok {
		next = Host(in)
	}
	if len(next) > MaxPerHost {
		next = next[:MaxPerHost] // sorted: errors first
	}
	now := s.o.Now().UTC()
	s.mu.Lock()
	old := s.cur[agent]
	s.mu.Unlock()
	merged, changed, due := merge(old, next, now)
	if !changed && !due {
		return
	}
	if err := s.store(ctx, agent, merged); err != nil {
		s.o.Log.Error("cannot store the findings of a host; check the data directory", logx.KeyArea, "findings", "agent", agent, "err", err)
	}
	s.mu.Lock()
	if len(merged) == 0 {
		delete(s.cur, agent)
	} else {
		s.cur[agent] = merged
	}
	s.mu.Unlock()
	if changed && s.o.OnChange != nil {
		s.o.OnChange(agent)
	}
}

// merge gives next the times of old: first_seen stays, last_seen moves on when the finding
// changed or refresh has passed. changed: a finding came, went or changed; due: only last_seen
// needs writing.
func merge(old, next []Finding, now time.Time) (out []Finding, changed, due bool) {
	prev := make(map[Key]Finding, len(old))
	for _, f := range old {
		prev[f.Key()] = f
	}
	for i := range next {
		f := &next[i]
		o, ok := prev[f.Key()]
		delete(prev, f.Key())
		if !ok {
			f.FirstSeen, f.LastSeen, changed = now, now, true
			continue
		}
		f.FirstSeen, f.LastSeen = o.FirstSeen, o.LastSeen
		if !same(o, *f) {
			f.LastSeen, changed = now, true
		} else if now.Sub(o.LastSeen) >= refresh {
			f.LastSeen, due = now, true
		}
	}
	return next, changed || len(prev) > 0, due
}

func same(a, b Finding) bool {
	if a.Level != b.Level || !maps.Equal(a.Params, b.Params) || (a.Hidden == nil) != (b.Hidden == nil) {
		return false
	}
	return a.Hidden == nil || *a.Hidden == *b.Hidden
}

// store replaces the findings of a host in the table.
func (s *Service) store(ctx context.Context, agent string, fs []Finding) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return s.o.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM findings WHERE agent = ?`, agent); err != nil {
			return err
		}
		if len(fs) == 0 {
			return nil
		}
		st, err := tx.PrepareContext(ctx, `INSERT INTO findings (agent, code, kind, object, level, params, hidden_by, reason, first_seen, last_seen)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		for _, f := range fs {
			params, err := json.Marshal(f.Params)
			if err != nil {
				return err
			}
			var by, reason any
			if f.Hidden != nil {
				by, reason = f.Hidden.By, f.Hidden.Reason
			}
			if _, err := st.ExecContext(ctx, agent, f.Code, f.Kind, f.Object, f.Level, string(params), by, reason,
				store.Time(f.FirstSeen), store.Time(f.LastSeen)); err != nil {
				return err
			}
		}
		return nil
	})
}

// All returns the current findings of every host and of the settings, sorted; callers must
// not change them.
func (s *Service) All() []Finding {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Finding
	for _, fs := range s.cur {
		out = append(out, fs...)
	}
	Sort(out)
	return out
}

// Of returns the current findings of one host, sorted; callers must not change them.
func (s *Service) Of(agent string) []Finding {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur[agent]
}

// Get returns one current finding.
func (s *Service) Get(k Key) (Finding, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.cur[k.Agent] {
		if f.Key() == k {
			return f, true
		}
	}
	return Finding{}, false
}

// Counts are the findings shown, by level, and the hidden ones.
type Counts struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
	Infos    int `json:"infos"`
	Hidden   int `json:"hidden"`
}

// CountOf counts findings.
func CountOf(fs []Finding) Counts {
	var c Counts
	for _, f := range fs {
		switch {
		case f.Hidden != nil:
			c.Hidden++
		case f.Level == Error:
			c.Errors++
		case f.Level == Warning:
			c.Warnings++
		default:
			c.Infos++
		}
	}
	return c
}

// Counts returns the counts of every host with findings; "" for the settings.
func (s *Service) Counts() map[string]Counts {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Counts, len(s.cur))
	for a, fs := range s.cur {
		out[a] = CountOf(fs)
	}
	return out
}
