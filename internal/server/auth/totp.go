package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- TOTP (RFC 6238) as authenticator apps use it; HMAC-SHA1 is not affected by SHA-1 collisions
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TOTP parameters as every authenticator app supports them (RFC 6238): HMAC-SHA1, six
// digits, 30-second steps. Codes of the previous and the next step are accepted too
// (prompt 5.2: window ±1 step).
const (
	totpDigits = 6
	totpStep   = 30
	totpWindow = 1
)

// totpSecretBytes is the size of a new secret: 160 bits, the minimum of prompt 5.2 and the
// size RFC 4226 recommends.
const totpSecretBytes = 20

// NewTOTPSecret returns a new secret in Base32 without padding, as authenticator apps expect.
func NewTOTPSecret() string {
	b := make([]byte, totpSecretBytes)
	_, _ = rand.Read(b) // crypto/rand.Read never fails (Go 1.24+)
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
}

// OTPAuthURL returns the otpauth:// address for an authenticator app.
func OTPAuthURL(secret, account string) string {
	label := "rosdock"
	if account != "" {
		label += ":" + account
	}
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", "rosdock")
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprint(totpDigits))
	q.Set("period", fmt.Sprint(totpStep))
	return (&url.URL{Scheme: "otpauth", Host: "totp", Path: "/" + label, RawQuery: q.Encode()}).String()
}

// totpStepAt returns the time step of t.
func totpStepAt(t time.Time) int64 {
	return t.Unix() / totpStep
}

// totpCode returns the code of secret for step.
func totpCode(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step)) // #nosec G115 -- steps are positive
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, n%1_000_000)
}

// totpMatch returns the step whose code equals code, within the window around now. Every
// candidate is compared, in constant time, so that the time does not show which one matched.
func totpMatch(secret []byte, code string, now time.Time) (int64, bool) {
	code = strings.ReplaceAll(code, " ", "")
	if len(code) != totpDigits {
		return 0, false
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	cur := totpStepAt(now)
	var found int64
	ok := 0
	for d := int64(-totpWindow); d <= totpWindow; d++ {
		s := cur + d
		eq := subtle.ConstantTimeCompare([]byte(totpCode(secret, s)), []byte(code))
		// Keep the latest matching step, so that a code is never accepted twice.
		found = int64(subtle.ConstantTimeSelect(eq, int(s), int(found))) // #nosec G115 -- steps fit into 32 bits until the year 4000
		ok |= eq
	}
	return found, ok == 1
}
