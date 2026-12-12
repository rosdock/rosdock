// Package logx sets up console logging for rosdock (prompt 6.16, architecture 10).
//
// Every line goes through one Handler, which
//   - filters by level (error, warn, info, debug); the start line always passes,
//   - replaces known secrets and values of attributes with suspicious names by *** (M-SEC-02),
//     also at debug,
//   - prints the same message (level, area, text) at most once per Window and then a line
//     with the number of repetitions (M-LOG-01). Debug lines are not suppressed.
//
// Times are UTC, levels lowercase.
package logx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Window is the time in which the same message is printed only once.
const Window = 10 * time.Minute

// maxEntries bounds the memory for suppressed messages. Messages are constant texts, so
// this is far more than rosdock uses.
const maxEntries = 1024

// Keys of the common attributes. Every line carries an area; host, stack and job where
// they exist, so that the line can be matched with the audit log and the job log.
const (
	KeyArea  = "area"
	KeyHost  = "host"
	KeyStack = "stack"
	KeyJob   = "job"
)

// Options configure New.
type Options struct {
	Level  string    // error, warn, info or debug
	Format string    // text or json
	Out    io.Writer // usually os.Stderr
	Now    func() time.Time
}

// ParseLevel turns one of error, warn, info, debug into a slog level.
func ParseLevel(s string) (slog.Level, error) {
	switch s {
	case "error":
		return slog.LevelError, nil
	case "warn":
		return slog.LevelWarn, nil
	case "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	}
	return 0, fmt.Errorf("unknown log level %q", s)
}

// New returns a logger and its handler. Call Handler.Close at shutdown to print pending
// repetition counts, and run Handler.FlushLoop to print them while running.
func New(o Options) (*slog.Logger, *Handler, error) {
	level, err := ParseLevel(o.Level)
	if err != nil {
		return nil, nil, err
	}
	if o.Out == nil {
		return nil, nil, errors.New("logx: no output")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	ho := &slog.HandlerOptions{Level: slog.LevelDebug, ReplaceAttr: replaceAttr}
	var inner slog.Handler
	switch o.Format {
	case "text":
		inner = slog.NewTextHandler(o.Out, ho)
	case "json":
		inner = slog.NewJSONHandler(o.Out, ho)
	default:
		return nil, nil, fmt.Errorf("unknown log format %q", o.Format)
	}
	h := &Handler{c: &core{
		inner: inner,
		level: level,
		now:   o.Now,
		seen:  map[string]*entry{},
	}}
	return slog.New(h), h, nil
}

// Start logs the start line. It is printed at every level (prompt 6.16: exactly one line at
// start, the only exception from the level).
func Start(l *slog.Logger, msg string, args ...any) {
	l.Log(context.WithValue(context.Background(), startKey{}, true), slog.LevelInfo, msg, args...)
}

// ErrorLog returns a standard logger for libraries such as net/http that write through
// the handler at warn, with the given area.
func ErrorLog(h *Handler, area string) *log.Logger {
	return slog.NewLogLogger(h.WithAttrs([]slog.Attr{slog.String(KeyArea, area)}), slog.LevelWarn)
}

type startKey struct{}

func isStart(ctx context.Context) bool {
	v, _ := ctx.Value(startKey{}).(bool)
	return v
}

type core struct {
	mu      sync.Mutex
	inner   slog.Handler
	level   slog.Level
	now     func() time.Time
	secrets []string // sorted longest first
	seen    map[string]*entry
}

type entry struct {
	start time.Time
	count int          // suppressed since start
	last  *slog.Record // the last suppressed line, already redacted
}

// Handler is the slog.Handler of rosdock. All copies made by WithAttrs and WithGroup share
// the level, the secrets and the repetition state.
type Handler struct {
	c    *core
	goas []groupOrAttrs
}

type groupOrAttrs struct {
	group string
	attrs []slog.Attr
}

// Enabled reports whether a line of this level is printed.
func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= h.c.level || isStart(ctx)
}

// WithAttrs returns a handler that adds attrs to every line.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	return &Handler{c: h.c, goas: append(h.goas[:len(h.goas):len(h.goas)], groupOrAttrs{attrs: attrs})}
}

// WithGroup returns a handler that puts later attributes into the group name.
func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &Handler{c: h.c, goas: append(h.goas[:len(h.goas):len(h.goas)], groupOrAttrs{group: name})}
}

// AddSecrets registers values that must never appear in the output. Values shorter than
// four bytes are ignored: replacing them would garble every line, and no rosdock secret is
// that short.
func (h *Handler) AddSecrets(values ...string) {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	for _, v := range values {
		if len(v) < 4 {
			continue
		}
		dup := false
		for _, s := range h.c.secrets {
			if s == v {
				dup = true
				break
			}
		}
		if !dup {
			h.c.secrets = append(h.c.secrets, v)
		}
	}
	// Longest first, so that a secret containing another one is replaced as a whole.
	ss := h.c.secrets
	for i := 1; i < len(ss); i++ {
		for j := i; j > 0 && len(ss[j]) > len(ss[j-1]); j-- {
			ss[j], ss[j-1] = ss[j-1], ss[j]
		}
	}
}

// Handle prints a line, unless it repeats a message printed less than Window ago.
func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	attrs := make([]slog.Attr, 0, r.NumAttrs())
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, a)
		return true
	})
	attrs = nest(h.goas, attrs)

	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	rd := redactor{secrets: h.c.secrets}
	out := slog.NewRecord(r.Time, r.Level, rd.str(r.Message), r.PC)
	for i := range attrs {
		attrs[i] = rd.attr(attrs[i])
	}
	out.AddAttrs(attrs...)

	if r.Level < slog.LevelInfo || isStart(ctx) {
		return h.c.inner.Handle(ctx, out)
	}
	now := h.c.now()
	key := dedupeKey(out.Level, area(attrs), out.Message)
	if e, ok := h.c.seen[key]; ok && now.Sub(e.start) < Window {
		e.count++
		e.last = &out
		return nil
	} else if ok && e.count > 0 {
		out.AddAttrs(slog.Int("repeated", e.count), slog.Time("since", e.start))
	}
	if len(h.c.seen) >= maxEntries {
		h.c.flushLocked(ctx, now, false)
		if len(h.c.seen) >= maxEntries {
			h.c.evictOldestLocked(ctx)
		}
	}
	h.c.seen[key] = &entry{start: now}
	return h.c.inner.Handle(ctx, out)
}

// Flush prints the repetition count of every message whose window has ended.
func (h *Handler) Flush() {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	h.c.flushLocked(context.Background(), h.c.now(), false)
}

// Close prints every pending repetition count. Call it at shutdown.
func (h *Handler) Close() {
	h.c.mu.Lock()
	defer h.c.mu.Unlock()
	h.c.flushLocked(context.Background(), h.c.now(), true)
}

// FlushLoop calls Flush every minute until ctx ends.
func (h *Handler) FlushLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.Flush()
		}
	}
}

func (c *core) flushLocked(ctx context.Context, now time.Time, all bool) {
	for k, e := range c.seen {
		if !all && now.Sub(e.start) < Window {
			continue
		}
		c.summaryLocked(ctx, e, now)
		delete(c.seen, k)
	}
}

func (c *core) evictOldestLocked(ctx context.Context) {
	var oldestKey string
	var oldest *entry
	for k, e := range c.seen {
		if oldest == nil || e.start.Before(oldest.start) {
			oldestKey, oldest = k, e
		}
	}
	if oldest != nil {
		c.summaryLocked(ctx, oldest, c.now())
		delete(c.seen, oldestKey)
	}
}

func (c *core) summaryLocked(ctx context.Context, e *entry, now time.Time) {
	if e.count == 0 || e.last == nil {
		return
	}
	r := e.last.Clone()
	r.Time = now
	r.AddAttrs(slog.Int("repeated", e.count), slog.Time("since", e.start))
	_ = c.inner.Handle(ctx, r) // nowhere left to report a failing console
}

func dedupeKey(level slog.Level, area, msg string) string {
	return level.String() + "\x00" + area + "\x00" + msg
}

func area(attrs []slog.Attr) string {
	for _, a := range attrs {
		if a.Key == KeyArea {
			return a.Value.String()
		}
	}
	return ""
}

// nest applies the groups and attributes of WithGroup and WithAttrs to the line's own
// attributes.
func nest(goas []groupOrAttrs, attrs []slog.Attr) []slog.Attr {
	cur := attrs
	for i := len(goas) - 1; i >= 0; i-- {
		g := goas[i]
		if g.group != "" {
			if len(cur) == 0 {
				continue
			}
			cur = []slog.Attr{{Key: g.group, Value: slog.GroupValue(cur...)}}
			continue
		}
		merged := make([]slog.Attr, 0, len(g.attrs)+len(cur))
		merged = append(merged, g.attrs...)
		cur = append(merged, cur...)
	}
	return cur
}

func replaceAttr(groups []string, a slog.Attr) slog.Attr {
	if len(groups) == 0 && a.Key == slog.LevelKey {
		if l, ok := a.Value.Any().(slog.Level); ok {
			return slog.String(slog.LevelKey, strings.ToLower(l.String()))
		}
	}
	if a.Value.Kind() == slog.KindTime {
		return slog.Time(a.Key, a.Value.Time().UTC())
	}
	return a
}
