package metrics

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/safefs"
)

func openDir(t *testing.T) (*safefs.Dir, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "data")
	d, err := safefs.PrivateDir(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d, p
}

func record(at int64) protocol.MetricsRecord {
	return protocol.MetricsRecord{Host: &protocol.HostSample{Time: at, CPUs: 2}}
}

func times(rs []protocol.MetricsRecord) []int64 {
	var out []int64
	for _, r := range rs {
		out = append(out, r.Host.Time)
	}
	return out
}

func segmentFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, BufferDir))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), segmentPrefix) {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestBuffer(t *testing.T) {
	d, dir := openDir(t)
	now := time.Unix(1_800_000_000, 0)
	b, err := OpenBuffer(d, 24, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(filepath.Join(dir, BufferDir)); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("folder: %v %v", st, err)
	}
	if rs, _, err := b.Next(1 << 20); err != nil || len(rs) != 0 {
		t.Fatalf("empty buffer: %v %v", rs, err)
	}
	for i := range int64(5) {
		now = now.Add(time.Minute)
		if dropped, err := b.Append(record(1_800_000_000 + 60*(i+1))); err != nil || dropped {
			t.Fatal(dropped, err)
		}
	}
	if b.Size() == 0 {
		t.Error("size 0")
	}
	// Next with a small budget gives the oldest first, at least one.
	rs, pos, err := b.Next(1)
	if err != nil || len(rs) != 1 || rs[0].Host.Time != 1_800_000_060 {
		t.Fatalf("%v %v", times(rs), err)
	}
	if err := b.Ack(pos); err != nil {
		t.Fatal(err)
	}
	rs, _, _ = b.Next(1 << 20)
	if got := times(rs); len(got) != 4 || got[0] != 1_800_000_120 {
		t.Fatalf("after the ack: %v", got)
	}
	if st, err := os.Lstat(filepath.Join(dir, cursorFile)); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("cursor: %v %v", st, err)
	}

	// After a restart: the cursor holds, appends go to a new segment.
	b2, err := OpenBuffer(d, 24, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if rs, _, _ := b2.Next(1 << 20); len(rs) != 4 {
		t.Fatalf("after a restart: %v", times(rs))
	}
	now = now.Add(time.Minute)
	if _, err := b2.Append(record(now.Unix())); err != nil {
		t.Fatal(err)
	}
	if n := len(segmentFiles(t, dir)); n != 2 {
		t.Errorf("%d segments, want 2", n)
	}
	// Everything acknowledged: old segments go, the one appended to stays.
	rs, pos, _ = b2.Next(1 << 20)
	if len(rs) != 5 {
		t.Fatalf("got %v", times(rs))
	}
	if err := b2.Ack(pos); err != nil {
		t.Fatal(err)
	}
	if n := len(segmentFiles(t, dir)); n != 1 {
		t.Errorf("%d segments after the ack, want 1", n)
	}
	if rs, _, _ := b2.Next(1 << 20); len(rs) != 0 {
		t.Errorf("everything was acknowledged: %v", times(rs))
	}
}

// A segment ends after an hour; segments older than the buffer's hours go, and losing
// values the server did not have is reported.
func TestBufferHours(t *testing.T) {
	d, dir := openDir(t)
	now := time.Unix(1_800_000_000, 0)
	b, err := OpenBuffer(d, 2, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	var dropped bool
	for i := range 6 * 60 { // six hours, one record a minute
		now = now.Add(time.Minute)
		dr, err := b.Append(record(now.Unix()))
		if err != nil {
			t.Fatal(i, err)
		}
		dropped = dropped || dr
	}
	if !dropped {
		t.Error("removing unsent values was not reported")
	}
	rs, _, _ := b.Next(1 << 30)
	oldest := rs[0].Host.Time
	// At most the buffer's hours plus the segment that holds their start.
	if age := now.Unix() - oldest; age > 3*3600 || age < 2*3600 {
		t.Errorf("the oldest value is %d s old", age)
	}
	if n := len(segmentFiles(t, dir)); n > 4 {
		t.Errorf("%d segments", n)
	}
}

// The buffer never grows above its bound: the oldest segments go.
func TestBufferBound(t *testing.T) {
	d, _ := openDir(t)
	now := time.Unix(1_800_000_000, 0)
	b, err := OpenBuffer(d, protocol.MaxMetricsBufferHours, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	b.maxBytes = 4 << 20 // MaxBufferBytes would mean writing more than the slow runner likes
	big := protocol.MetricsRecord{}
	for i := range 200 {
		big.Containers = append(big.Containers, protocol.ContainerWindow{Name: strings.Repeat("x", 200) + string(rune('a'+i%26)) + string(rune('a'+i/26)), Start: 1_800_000_000, Readings: 1})
	}
	for range 120 { // about 90 KiB each: 10 MiB in all
		now = now.Add(time.Minute)
		if _, err := b.Append(big); err != nil {
			t.Fatal(err)
		}
		if b.Size() > b.maxBytes+segmentBytes {
			t.Fatalf("size %d above the bound", b.Size())
		}
	}
	if b.Size() < b.maxBytes/2 {
		t.Errorf("size %d: too much was removed", b.Size())
	}
}

// A crash in the middle of an append leaves a line without its end: it is skipped, and the
// records before and after it are read.
func TestBufferCrash(t *testing.T) {
	d, dir := openDir(t)
	now := time.Unix(1_800_000_000, 0)
	b, err := OpenBuffer(d, 24, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Append(record(1_800_000_001)); err != nil {
		t.Fatal(err)
	}
	seg := segmentFiles(t, dir)[0]
	f, err := os.OpenFile(filepath.Join(dir, BufferDir, seg), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"host":{"t":18000`)
	_ = f.Close()
	// Damaged files and strange names in the folder do not stop the buffer.
	_ = os.WriteFile(filepath.Join(dir, BufferDir, "seg-zz.jsonl"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, cursorFile), []byte("{"), 0o600)

	b2, err := OpenBuffer(d, 24, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if _, err := b2.Append(record(1_800_000_002)); err != nil {
		t.Fatal(err)
	}
	rs, pos, err := b2.Next(1 << 20)
	if got := times(rs); err != nil || len(got) != 2 || got[0] != 1_800_000_001 || got[1] != 1_800_000_002 {
		t.Fatalf("%v %v", got, err)
	}
	if err := b2.Ack(pos); err != nil {
		t.Fatal(err)
	}
	if rs, _, _ := b2.Next(1 << 20); len(rs) != 0 {
		t.Errorf("after the ack: %v", times(rs))
	}
}

// The folder of the buffer must be a real folder: a symlink is refused (M-FS-01).
func TestBufferSymlink(t *testing.T) {
	d, dir := openDir(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, BufferDir)); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenBuffer(d, 24, nil); err == nil {
		t.Error("a symlinked folder was used")
	}
}

// A failed append (here: the segment is no longer a regular file) does not spoil the next
// records: they go to a new segment, and the buffer reads on (review M1, L1).
func TestBufferAppendFails(t *testing.T) {
	d, dir := openDir(t)
	now := time.Unix(1_800_000_000, 0)
	b, err := OpenBuffer(d, 24, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Append(record(1_800_000_001)); err != nil {
		t.Fatal(err)
	}
	seg := filepath.Join(dir, BufferDir, segmentFiles(t, dir)[0])
	if err := os.Remove(seg); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(seg, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Append(record(1_800_000_002)); err == nil {
		t.Fatal("appending to a directory worked")
	}
	now = now.Add(time.Second)
	if _, err := b.Append(record(1_800_000_003)); err != nil {
		t.Fatalf("the next record: %v", err)
	}
	rs, _, err := b.Next(1 << 20)
	if got := times(rs); len(got) != 1 || got[0] != 1_800_000_003 {
		t.Fatalf("%v %v", got, err)
	}
}

// A segment that cannot be removed does not lift the bound: newer ones go instead, and when
// nothing can go, appends are refused (review M1, L2).
func TestBufferRemoveFails(t *testing.T) {
	d, dir := openDir(t)
	now := time.Unix(1_800_000_000, 0)
	b, err := OpenBuffer(d, 24, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	b.maxBytes = 2 << 20
	big := protocol.MetricsRecord{Host: &protocol.HostSample{Time: 1}}
	for i := range 2000 {
		big.Containers = append(big.Containers, protocol.ContainerWindow{Name: "c" + strings.Repeat("x", 20) + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676)), Start: 1_800_000_000, Readings: 1})
	}
	if _, err := b.Append(big); err != nil {
		t.Fatal(err)
	}
	// The oldest segment turns into a directory, which Remove refuses.
	oldest := filepath.Join(dir, BufferDir, segmentFiles(t, dir)[0])
	_ = os.Remove(oldest)
	if err := os.Mkdir(oldest, 0o700); err != nil {
		t.Fatal(err)
	}
	b.segments[0].size = 1 << 20 // it still counts
	for range 20 {
		now = now.Add(time.Minute)
		_, _ = b.Append(big)
		if b.cost() > b.maxBytes+segmentBytes {
			t.Fatalf("cost %d above the bound", b.cost())
		}
	}
	// With the bound filled by what cannot be removed, appends are refused.
	b.segments[0].size = 4 << 20
	if _, err := b.Append(big); err == nil {
		t.Error("an append above the bound was taken")
	}
}

// Many small segments (a quiet host whose server stays away, or many restarts) are bounded
// in number, and a damaged cursor or folder content does not stop the start (review L3).
func TestBufferFiles(t *testing.T) {
	d, dir := openDir(t)
	if err := os.Mkdir(filepath.Join(dir, BufferDir), 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range maxSegmentFiles + 50 {
		name := filepath.Join(dir, segmentName(int64(1_700_000_000+i)))
		if err := os.WriteFile(name, []byte(`{"host":{"t":1700000000,"cpus":1}}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, cursorFile), 0o700); err != nil { // not a file
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000+maxSegmentFiles+100, 0)
	b, err := OpenBuffer(d, protocol.MaxMetricsBufferHours, func() time.Time { return now })
	if err != nil {
		t.Fatalf("the start failed: %v", err)
	}
	dropped, err := b.Append(record(now.Unix()))
	if err != nil || !dropped {
		t.Fatalf("dropped %v, %v", dropped, err)
	}
	if n := len(segmentFiles(t, dir)); n > maxSegmentFiles {
		t.Errorf("%d segments, at most %d", n, maxSegmentFiles)
	}
}

// A cursor with a negative offset (a damaged or tampered file) does not crash the agent.
func TestBufferNegativeCursor(t *testing.T) {
	d, dir := openDir(t)
	now := time.Unix(1_800_000_000, 0)
	b, err := OpenBuffer(d, 24, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Append(record(1_800_000_001)); err != nil {
		t.Fatal(err)
	}
	cursor := `{"segment":"` + BufferDir + "/" + segmentFiles(t, dir)[0] + `","offset":-50}`
	if err := os.WriteFile(filepath.Join(dir, cursorFile), []byte(cursor), 0o600); err != nil {
		t.Fatal(err)
	}
	b2, err := OpenBuffer(d, 24, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if rs, _, err := b2.Next(1 << 20); err != nil || len(rs) != 1 {
		t.Fatalf("%v %v", times(rs), err)
	}
	if err := b2.Ack(Position{Segment: "x", Offset: -1}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b2.Next(1 << 20); err != nil {
		t.Fatal(err)
	}
}

// A full disk: each failing round goes to the same segment, not to a new empty file, so that
// the old values are not pushed out by empty files (review M1, second round, 1).
func TestBufferDiskFull(t *testing.T) {
	d, dir := openDir(t)
	now := time.Unix(1_800_000_000, 0)
	b, err := OpenBuffer(d, 24, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Append(record(1_800_000_000)); err != nil {
		t.Fatal(err)
	}
	full := errors.New("no space left on device")
	b.appendFile = func(name string, _ []byte, _ fs.FileMode) error {
		f, err := os.OpenFile(filepath.Join(dir, filepath.FromSlash(name)), os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			_ = f.Close()
		}
		return full
	}
	for range 5000 {
		now = now.Add(10 * time.Second)
		if _, err := b.Append(record(now.Unix())); !errors.Is(err, full) {
			t.Fatalf("append: %v", err)
		}
	}
	// 5000 rounds of 10 seconds are about 14 hours: a new segment each hour at most.
	if n := len(segmentFiles(t, dir)); n > 16 {
		t.Errorf("%d segment files", n)
	}
	rs, _, err := b.Next(1 << 20)
	if got := times(rs); len(got) != 1 || got[0] != 1_800_000_000 {
		t.Errorf("%v %v", got, err)
	}
}

// What the server has is not reported as lost when it goes; a late Ack does not move the
// cursor back; a new segment never sorts before the cursor, even after the clock went back
// (review M1, second round, 4 and 5; AI review of 3171c03).
func TestBufferCursor(t *testing.T) {
	d, dir := openDir(t)
	now := time.Unix(1_800_000_000, 0)
	b, err := OpenBuffer(d, 1, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Append(record(1_800_000_000)); err != nil {
		t.Fatal(err)
	}
	_, pos, err := b.Next(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Ack(pos); err != nil {
		t.Fatal(err)
	}
	if err := b.Ack(Position{Segment: pos.Segment, Offset: 0}); err != nil || b.sent != pos {
		t.Errorf("a late ack: %v %+v", err, b.sent)
	}
	now = now.Add(3 * time.Hour)
	if dropped, err := b.Append(record(now.Unix())); err != nil || dropped {
		t.Errorf("dropped %v, %v: the server had it", dropped, err)
	}

	// After a restart with the clock behind the cursor, and every segment sent and removed.
	_, pos, _ = b.Next(1 << 20)
	if err := b.Ack(pos); err != nil {
		t.Fatal(err)
	}
	b, err = OpenBuffer(d, 1, func() time.Time { return time.Unix(1_700_000_000, 0) })
	if err != nil {
		t.Fatal(err)
	}
	_, pos, _ = b.Next(1 << 20)
	if err := b.Ack(pos); err != nil {
		t.Fatal(err)
	}
	if len(segmentFiles(t, dir)) != 0 {
		t.Fatalf("segments %v", segmentFiles(t, dir))
	}
	if _, err := b.Append(record(1_700_000_000)); err != nil {
		t.Fatal(err)
	}
	rs, _, err := b.Next(1 << 20)
	if got := times(rs); len(got) != 1 || got[0] != 1_700_000_000 {
		t.Errorf("after the clock went back: %v %v", got, err)
	}
}

// Lines the server would refuse (a damaged file) are passed over and never stand before the
// rest (review M1, second round, 3).
func TestBufferRefusedLines(t *testing.T) {
	d, dir := openDir(t)
	if err := os.Mkdir(filepath.Join(dir, BufferDir), 0o700); err != nil {
		t.Fatal(err)
	}
	content := `{"host":{"t":1,"cpus":1}}` + "\n{}\nnull\n" + `{"host":{"t":-5,"cpus":1}}` + "\n" + `{"host":{"t":2,"cpus":1}}` + "\n"
	seg := filepath.Join(dir, filepath.FromSlash(segmentName(1_800_000_000)))
	if err := os.WriteFile(seg, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := OpenBuffer(d, 24, func() time.Time { return time.Unix(1_800_000_100, 0) })
	if err != nil {
		t.Fatal(err)
	}
	rs, pos, err := b.Next(1 << 20)
	if got := times(rs); len(got) != 2 || got[0] != 1 || got[1] != 2 || pos.Offset != int64(len(content)) {
		t.Errorf("%v %+v %v", got, pos, err)
	}
}

// Pending tells whether the server lacks values: after an append, not after the Ack of all.
func TestBufferPending(t *testing.T) {
	d, _ := openDir(t)
	now := time.Unix(1_800_000_000, 0)
	b, err := OpenBuffer(d, 24, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if b.Pending() {
		t.Error("an empty buffer is pending")
	}
	for i := range 3 {
		if _, err := b.Append(record(1_800_000_000 + int64(i))); err != nil {
			t.Fatal(err)
		}
	}
	if !b.Pending() {
		t.Error("not pending after appends")
	}
	rs, pos, _ := b.Next(1)
	if len(rs) != 1 {
		t.Fatalf("%d records", len(rs))
	}
	if err := b.Ack(pos); err != nil || !b.Pending() {
		t.Errorf("after one of three: %v %v", err, b.Pending())
	}
	_, pos, _ = b.Next(1 << 20)
	if err := b.Ack(pos); err != nil || b.Pending() {
		t.Errorf("after all: %v %v", err, b.Pending())
	}
}

// A delivery holds at most as many records as the server takes, however small they are: a
// long outage of a quiet host yields thousands of host records within a megabyte (review
// M1 2a, 3).
func TestBufferNextRecords(t *testing.T) {
	d, _ := openDir(t)
	now := time.Unix(1_800_000_000, 0)
	b, err := OpenBuffer(d, 24, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2500 {
		if _, err := b.Append(record(1_800_000_000 + int64(i))); err != nil {
			t.Fatal(err)
		}
	}
	var got int
	for range 3 {
		rs, pos, err := b.Next(protocol.MetricsDeliveryBytes)
		if err != nil || len(rs) == 0 || len(rs) > protocol.MaxMetricsRecords {
			t.Fatalf("%d records: %v", len(rs), err)
		}
		m := protocol.Metrics{Records: rs}
		if err := m.Check(); err != nil {
			t.Fatalf("the server would refuse it: %v", err)
		}
		got += len(rs)
		if err := b.Ack(pos); err != nil {
			t.Fatal(err)
		}
	}
	if got != 2500 || b.Pending() {
		t.Errorf("%d records sent, pending %v", got, b.Pending())
	}
}
