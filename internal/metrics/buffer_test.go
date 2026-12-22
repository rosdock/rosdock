package metrics

import (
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
