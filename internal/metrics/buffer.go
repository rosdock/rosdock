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
	// A segment ends every hour and at every start, however small it is: so a segment counts
	// at least one block of the disk against the bound, and there are at most maxSegmentFiles.
	blockBytes      = 4 << 10
	maxSegmentFiles = 4096
	// listLimit bounds the listing of the folder at the start.
	listLimit = 100_000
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
	// appendFile is d.AppendFile; tests make it fail as a full disk does.
	appendFile func(name string, data []byte, perm fs.FileMode) error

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
// a crash left without its last line is read up to there; appends go to a new segment. What
// it cannot read (a damaged cursor, a segment it cannot stat) does not stop it: a damaged
// cursor sends again from the start, and Append removes old segments down to the bounds.
func OpenBuffer(d *safefs.Dir, hours int, now func() time.Time) (*Buffer, error) {
	if now == nil {
		now = time.Now
	}
	if err := d.Mkdir(BufferDir, 0o700); err != nil {
		return nil, fmt.Errorf("cannot create %s/: %w", BufferDir, err)
	}
	b := &Buffer{d: d, now: now, hours: max(hours, 1), maxBytes: MaxBufferBytes, appendFile: d.AppendFile}
	entries, _, err := d.ReadDir(BufferDir, listLimit)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		start, ok := segmentStart(e.Name)
		if !ok || !e.Regular {
			continue
		}
		name := BufferDir + "/" + e.Name
		var size int64
		if st, err := d.Stat(name); err == nil {
			size = st.Size()
		}
		// One it cannot stat still counts (at least a block) and goes when it is the oldest.
		b.segments = append(b.segments, segment{name: name, start: start, size: size})
	}
	if raw, err := d.ReadFile(cursorFile, 4<<10); err == nil {
		_ = json.Unmarshal(raw, &b.sent)
		b.sent.Offset = max(b.sent.Offset, 0)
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

// cost is what a segment counts against the bound: at least one block of the disk.
func (s segment) cost() int64 { return max(s.size, blockBytes) }

func (b *Buffer) cost() int64 {
	var n int64
	for _, s := range b.segments {
		n += s.cost()
	}
	return n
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
	if b.cost() > b.maxBytes+segmentBytes {
		// Only when old segments could not be removed: the bound holds all the same.
		var err error
		dropped, err = b.prune(now)
		if b.cost() > b.maxBytes+segmentBytes {
			if err == nil {
				return dropped, errors.New("the buffer is full")
			}
			return dropped, fmt.Errorf("the buffer is full and its oldest segments cannot be removed: %w", err)
		}
	}
	last := len(b.segments) - 1
	if b.cur == "" || last < 0 || b.segments[last].name != b.cur ||
		b.segments[last].size+int64(len(line)) > segmentBytes || now-b.segments[last].start >= int64(segmentAge/time.Second) {
		// Names stay in order even if the clock goes back: after the last segment, and after
		// the one the server has, which Ack may have removed already.
		start := now
		if last >= 0 {
			start = max(start, b.segments[last].start+1)
		}
		if sent, ok := segmentStart(strings.TrimPrefix(b.sent.Segment, BufferDir+"/")); ok {
			start = max(start, sent+1)
		}
		b.segments = append(b.segments, segment{name: segmentName(start), start: start})
		b.cur = b.segments[len(b.segments)-1].name
	}
	if err := b.appendFile(b.cur, line, 0o600); err != nil {
		// Part of the line may be in the file: then take its real size, and append the next
		// record to a new segment, so that it does not join the cut line. Nothing written (a
		// full disk): the next record goes to the same segment, so that failing rounds do not
		// leave a new empty file each.
		cur := &b.segments[len(b.segments)-1]
		st, serr := b.d.Stat(b.cur)
		switch {
		case serr == nil && st.Size() == cur.size: // nothing written
		case errors.Is(serr, fs.ErrNotExist) && cur.size == 0: // not even created
		default:
			if serr == nil {
				cur.size = st.Size()
			}
			b.cur = ""
		}
		more, _ := b.prune(now)
		return dropped || more, err
	}
	b.segments[len(b.segments)-1].size += int64(len(line))
	// The record is kept. A segment that cannot be removed counts against the bound, newer
	// ones go instead; only when nothing can go does the check above refuse.
	more, _ := b.prune(now)
	return dropped || more, nil
}

// prune removes whole segments, never the one appended to: those whose values are all older
// than the buffer's hours (a segment holds at most segmentAge), then the oldest while the
// buffer is above its bound or has too many files. A segment that cannot be removed stays
// and counts, and the next one goes instead, so that the bound holds; the error is returned.
func (b *Buffer) prune(now int64) (dropped bool, err error) {
	cutoff := now - int64(b.hours)*3600 - int64(segmentAge/time.Second)
	total, files := b.cost(), len(b.segments)
	var keep []segment
	for i, s := range b.segments {
		if i == len(b.segments)-1 || s.name == b.cur || (s.start >= cutoff && total <= b.maxBytes && files <= maxSegmentFiles) {
			keep = append(keep, b.segments[i:]...)
			break
		}
		if rerr := b.d.Remove(s.name); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = fmt.Errorf("cannot remove %s: %w", s.name, rerr)
			keep = append(keep, s)
			continue
		}
		if s.name > b.sent.Segment || (s.name == b.sent.Segment && b.sent.Offset < s.size) {
			dropped = true // values the server did not have yet
		}
		total -= s.cost()
		files--
	}
	b.segments = keep
	return dropped, err
}

// Pending reports whether the buffer holds values the server does not have yet.
func (b *Buffer) Pending() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := len(b.segments) - 1; i >= 0; i-- {
		s := b.segments[i]
		if s.size == 0 {
			continue
		}
		return s.name > b.sent.Segment || (s.name == b.sent.Segment && b.sent.Offset < s.size)
	}
	return false
}

// Next returns the oldest records the server does not have yet, at most about maxBytes and
// at most protocol.MaxMetricsRecords of them, but at least one, and the position after them
// for Ack. No records: the server has everything. Lines that cannot be read (the end of a segment a crash cut off) or that the
// server would refuse (a damaged file) are skipped, so that they never stand before the rest.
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
			offset = max(pos.Offset, 0)
		}
		if offset >= s.size {
			pos = Position{Segment: s.name, Offset: offset} // never back behind what was sent
			continue
		}
		raw, err := b.d.ReadFile(s.name, segmentBytes+MaxRecordBytes)
		if err != nil {
			// A segment that cannot be read (no longer a regular file, gone) would stop
			// every later one: it is passed over.
			pos = Position{Segment: s.name, Offset: max(offset, s.size)}
			continue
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
			// A delivery holds at most MaxMetricsRecords: more the server refuses.
			if len(out) > 0 && (used+i > maxBytes || len(out) >= protocol.MaxMetricsRecords) {
				return out, Position{Segment: s.name, Offset: offset}, nil
			}
			var r protocol.MetricsRecord
			if json.Unmarshal(raw[:i], &r) == nil && r.Check() == nil {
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
// completely, but not the one appended to. A position before the one it has (a late or
// repeated answer) changes nothing. A segment that cannot be removed stays and counts against
// the bound; the position is taken even so, and the error returned.
func (b *Buffer) Ack(pos Position) error {
	pos.Offset = max(pos.Offset, 0)
	b.mu.Lock()
	defer b.mu.Unlock()
	if pos.Segment < b.sent.Segment || (pos.Segment == b.sent.Segment && pos.Offset < b.sent.Offset) {
		return nil
	}
	raw, err := json.Marshal(pos)
	if err != nil {
		return err
	}
	if err := b.d.WriteFile(cursorFile, raw, 0o600); err != nil {
		return err
	}
	b.sent = pos
	var keep []segment
	var failed error
	for i, s := range b.segments {
		done := s.name < pos.Segment || (s.name == pos.Segment && pos.Offset >= s.size)
		if !done || s.name == b.cur {
			keep = append(keep, b.segments[i:]...)
			break
		}
		if err := b.d.Remove(s.name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = fmt.Errorf("cannot remove %s: %w", s.name, err)
			keep = append(keep, s)
		}
	}
	b.segments = keep
	return failed
}
