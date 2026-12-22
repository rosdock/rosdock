package metrics

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
)

// The buffer of the agent (prompt 6.22, D-126): what it measured, kept on its disk until
// the server has it, so that an outage of the server or of the line loses nothing within
// the buffer's hours. The files lie in metrics/ of the data directory: segments of one
// record per line, each at most an hour or about a megabyte long, and cursor.json, which
// says how far the server has taken them. Old segments go as a whole.
const (
	// BufferDir is the folder of the buffer in the data directory (architecture 6.6).
	BufferDir = "metrics"
	// MaxBufferBytes is the fixed bound of the buffer (D-126 (2)): about a week of a host
	// with 30 containers, a day of one with 400. When it is full, the oldest values go.
	MaxBufferBytes = 64 << 20
	// segmentBytes and segmentAge end a segment; the bound is checked by whole segments.
	segmentBytes = 1 << 20
	segmentAge   = time.Hour
	// MaxRecordBytes bounds one record: a host with MaxContainers containers fits.
	MaxRecordBytes = 8 << 20
	cursorFile     = BufferDir + "/cursor.json"
	segmentPrefix  = "seg-"
	segmentSuffix  = ".jsonl"
	maxSegments    = 100_000 // more never fit in MaxBufferBytes
)

// Position is a place in the buffer: a segment and a byte offset in it.
type Position struct {
	Segment string `json:"segment"`
	Offset  int64  `json:"offset"`
}

// Buffer is the agent's buffer of metrics. It is safe for use by several goroutines.
type Buffer struct {
	d   *safefs.Dir
	now func() time.Time

	maxBytes int64 // MaxBufferBytes; tests make it smaller

	mu       sync.Mutex
	hours    int
	segments []segment // oldest first
	cur      string    // the segment appended to; "" until the first Append of this process
	sent     Position  // how far the server has the values
}

type segment struct {
	name  string
	start int64 // Unix seconds of its first record
	size  int64
}

// OpenBuffer opens the buffer in the data directory d, creating its folder. hours is the
// time it keeps values (ROSDOCK_CORE_METRICS_BUFFER_HOURS from the server). A segment that
// a crash left without its last line is read up to there; appends go to a new segment.
func OpenBuffer(d *safefs.Dir, hours int, now func() time.Time) (*Buffer, error) {
	if now == nil {
		now = time.Now
	}
	if err := d.Mkdir(BufferDir, 0o700); err != nil {
		return nil, fmt.Errorf("cannot create %s/: %w", BufferDir, err)
	}
	b := &Buffer{d: d, now: now, hours: max(hours, 1), maxBytes: MaxBufferBytes}
	entries, more, err := d.ReadDir(BufferDir, maxSegments)
	if err != nil {
		return nil, err
	}
	if more {
		return nil, fmt.Errorf("%s/ holds more than %d files", BufferDir, maxSegments)
	}
	for _, e := range entries {
		start, ok := segmentStart(e.Name)
		if !ok || !e.Regular {
			continue
		}
		name := BufferDir + "/" + e.Name
		st, err := d.Stat(name)
		if err != nil {
			return nil, err
		}
		b.segments = append(b.segments, segment{name: name, start: start, size: st.Size()})
	}
	if raw, err := d.ReadFile(cursorFile, 4<<10); err == nil {
		_ = json.Unmarshal(raw, &b.sent) // a damaged cursor sends again from the start
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return b, nil
}

// segmentStart reads the start from a segment's name seg-<16 hex digits>.jsonl; the fixed
// width sorts the names by time.
func segmentStart(name string) (int64, bool) {
	hex, ok := strings.CutPrefix(name, segmentPrefix)
	if !ok {
		return 0, false
	}
	hex, ok = strings.CutSuffix(hex, segmentSuffix)
	if !ok || len(hex) != 16 {
		return 0, false
	}
	v, err := strconv.ParseInt(hex, 16, 64)
	return v, err == nil && v > 0
}

func segmentName(start int64) string {
	return fmt.Sprintf("%s/%s%016x%s", BufferDir, segmentPrefix, start, segmentSuffix)
}

// SetHours changes the time the buffer keeps values; it applies at the next Append.
func (b *Buffer) SetHours(hours int) {
	b.mu.Lock()
	b.hours = max(hours, 1)
	b.mu.Unlock()
}

// Size is the size of the buffer in bytes.
func (b *Buffer) Size() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	var n int64
	for _, s := range b.segments {
		n += s.size
	}
	return n
}

// Append adds a record and then removes what is older than the buffer's hours or above its
// bound. dropped reports that values the server did not have yet were removed.
func (b *Buffer) Append(r protocol.MetricsRecord) (dropped bool, err error) {
	line, err := json.Marshal(r)
	if err != nil {
		return false, err
	}
	if len(line)+1 > MaxRecordBytes {
		return false, fmt.Errorf("a record of %d bytes is larger than the buffer takes", len(line))
	}
	line = append(line, '\n')
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now().Unix()
	last := len(b.segments) - 1
	if b.cur == "" || last < 0 || b.segments[last].name != b.cur ||
		b.segments[last].size+int64(len(line)) > segmentBytes || now-b.segments[last].start >= int64(segmentAge/time.Second) {
		start := now
		if last >= 0 && start <= b.segments[last].start {
			start = b.segments[last].start + 1 // names stay in order even if the clock goes back
		}
		b.segments = append(b.segments, segment{name: segmentName(start), start: start})
		b.cur = b.segments[len(b.segments)-1].name
	}
	if err := b.d.AppendFile(b.cur, line, 0o600); err != nil {
		return false, err
	}
	b.segments[len(b.segments)-1].size += int64(len(line))
	return b.prune(now), nil
}

// prune removes whole segments, never the one appended to: those whose values are all older
// than the buffer's hours (a segment holds at most segmentAge), then the oldest while the
// buffer is above its bound.
func (b *Buffer) prune(now int64) (dropped bool) {
	cutoff := now - int64(b.hours)*3600 - int64(segmentAge/time.Second)
	var total int64
	for _, s := range b.segments {
		total += s.size
	}
	for len(b.segments) > 1 {
		s := b.segments[0]
		if s.start >= cutoff && total <= b.maxBytes {
			break
		}
		if err := b.d.Remove(s.name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			break
		}
		if s.name >= b.sent.Segment {
			dropped = true
		}
		total -= s.size
		b.segments = b.segments[1:]
	}
	return dropped
}

// Next returns the oldest records the server does not have yet, at most about maxBytes of
// them but at least one, and the position after them for Ack. No records: the server has
// everything. Lines that cannot be read (the end of a segment a crash cut off) are skipped.
func (b *Buffer) Next(maxBytes int) ([]protocol.MetricsRecord, Position, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []protocol.MetricsRecord
	pos := b.sent
	used := 0
	for _, s := range b.segments {
		if s.name < pos.Segment {
			continue
		}
		offset := int64(0)
		if s.name == pos.Segment {
			offset = pos.Offset
		}
		if offset >= s.size {
			pos = Position{Segment: s.name, Offset: s.size}
			continue
		}
		raw, err := b.d.ReadFile(s.name, segmentBytes+MaxRecordBytes)
		if err != nil {
			return out, pos, err
		}
		raw = raw[min(offset, int64(len(raw))):]
		for len(raw) > 0 {
			i := bytes.IndexByte(raw, '\n')
			if i < 0 {
				// The end of a segment without its newline: cut off by a crash. Only an old
				// segment can have it, appends go to a new one.
				offset += int64(len(raw))
				break
			}
			if len(out) > 0 && used+i > maxBytes {
				return out, Position{Segment: s.name, Offset: offset}, nil
			}
			var r protocol.MetricsRecord
			if json.Unmarshal(raw[:i], &r) == nil {
				out = append(out, r)
				used += i
			}
			offset += int64(i) + 1
			raw = raw[i+1:]
		}
		pos = Position{Segment: s.name, Offset: offset}
	}
	return out, pos, nil
}

// Ack records that the server has everything up to pos and removes the segments it has
// completely, but not the one appended to.
func (b *Buffer) Ack(pos Position) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	raw, err := json.Marshal(pos)
	if err != nil {
		return err
	}
	if err := b.d.WriteFile(cursorFile, raw, 0o600); err != nil {
		return err
	}
	b.sent = pos
	for len(b.segments) > 0 {
		s := b.segments[0]
		done := s.name < pos.Segment || (s.name == pos.Segment && pos.Offset >= s.size)
		if !done || s.name == b.cur {
			break
		}
		if err := b.d.Remove(s.name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		b.segments = b.segments[1:]
	}
	return nil
}
