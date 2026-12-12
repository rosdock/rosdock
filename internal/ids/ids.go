// Package ids creates the IDs rosdock uses for audit entries, jobs and invites: 128 bits,
// ordered by time, the random part from crypto/rand (architecture 10). An ID is not a
// secret: within one millisecond the next ID follows the last by a random step. The format is that of
// a UUID version 7 (RFC 9562), so that other tools can read it.
package ids

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"regexp"
	"sync"
	"time"
)

// New returns a new ID for the time now.
func New() string {
	return At(time.Now())
}

// last is the random part of the last ID, so that IDs of one millisecond sort in the order
// they were made (RFC 9562, 6.2, method 2): an audit lock must not sort before the failed
// login that caused it.
var last struct {
	sync.Mutex
	ms   uint64
	a, b uint64 // rand_a (12 bits) and rand_b (62 bits)
}

// At returns a new ID for the time t: 48 bits of Unix milliseconds, then 74 bits that are
// random, or, in the millisecond of the last ID, those of the last ID plus a random step.
func At(t time.Time) string {
	var r [14]byte
	_, _ = rand.Read(r[:])      // crypto/rand.Read never fails (Go 1.24+)
	ms := uint64(t.UnixMilli()) // #nosec G115 -- times before 1970 do not occur
	a := uint64(binary.BigEndian.Uint16(r[0:2])) & (1<<12 - 1)
	b := binary.BigEndian.Uint64(r[2:10]) & (1<<62 - 1)
	last.Lock()
	if ms == last.ms {
		step := uint64(binary.BigEndian.Uint32(r[10:14]))%(1<<31) + 1
		a, b = last.a, last.b+step
		if b >= 1<<62 {
			b -= 1 << 62
			a = (a + 1) & (1<<12 - 1)
		}
	}
	last.ms, last.a, last.b = ms, a, b
	last.Unlock()

	var id [16]byte
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], ms)
	copy(id[:6], ts[2:])
	binary.BigEndian.PutUint16(id[6:8], 0x7000|uint16(a)) // #nosec G115 -- a has 12 bits; version 7
	binary.BigEndian.PutUint64(id[8:16], 1<<63|b)         // variant 10, then rand_b
	var out [36]byte
	hex.Encode(out[0:8], id[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], id[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], id[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], id[8:10])
	out[23] = '-'
	hex.Encode(out[24:], id[10:])
	return string(out[:])
}

var pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// Valid reports whether s has the form of an ID created by this package.
func Valid(s string) bool {
	return pattern.MatchString(s)
}
