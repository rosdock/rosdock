// Package ids creates the IDs rosdock uses for audit entries, jobs and invites: 128 bits,
// ordered by time, the random part from crypto/rand (architecture 10). The format is that of
// a UUID version 7 (RFC 9562), so that other tools can read it.
package ids

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"regexp"
	"time"
)

// New returns a new ID for the time now.
func New() string {
	return At(time.Now())
}

// At returns a new ID for the time t: 48 bits of Unix milliseconds, then 74 random bits.
func At(t time.Time) string {
	var b [16]byte
	_, _ = rand.Read(b[:])      // crypto/rand.Read never fails (Go 1.24+)
	ms := uint64(t.UnixMilli()) // #nosec G115 -- times before 1970 do not occur
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], ms)
	copy(b[:6], ts[2:])
	b[6] = 0x70 | b[6]&0x0f // version 7
	b[8] = 0x80 | b[8]&0x3f // variant 10
	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], b[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], b[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], b[8:10])
	out[23] = '-'
	hex.Encode(out[24:], b[10:])
	return string(out[:])
}

var pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// Valid reports whether s has the form of an ID created by this package.
func Valid(s string) bool {
	return pattern.MatchString(s)
}
