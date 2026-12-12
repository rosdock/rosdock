package protocol

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"strings"
)

// InvitePrefix starts every invite token (architecture 5.6).
const InvitePrefix = "rdi1"

// Sizes of the parts of an invite token before encoding.
const (
	inviteIDSize     = 16
	inviteSecretSize = 32
)

// InviteTokenSize is the length of an invite token: about 140 characters.
var InviteTokenSize = len(InvitePrefix) + 3 +
	b64.EncodedLen(inviteIDSize) + b64.EncodedLen(inviteSecretSize) + b64.EncodedLen(FingerprintSize)

// InviteToken is "rdi1.<id>.<secret>.<fingerprint>": id 16 random bytes, secret 32 random
// bytes, the fingerprint of the server key, all base64url. The server stores only ID and
// Hash; the token itself is shown once and travels to the server only inside the sealed
// enroll message (D-8).
type InviteToken struct {
	ID          string
	secret      string
	Fingerprint Fingerprint
}

// NewInviteToken returns a new token for the server key with fingerprint fp.
func NewInviteToken(fp Fingerprint) InviteToken {
	var id [inviteIDSize]byte
	var secret [inviteSecretSize]byte
	_, _ = rand.Read(id[:]) // crypto/rand.Read never fails (Go 1.24+)
	_, _ = rand.Read(secret[:])
	return InviteToken{ID: b64.EncodeToString(id[:]), secret: b64.EncodeToString(secret[:]), Fingerprint: fp}
}

// String returns the whole token, secret included.
func (t InviteToken) String() string {
	return strings.Join([]string{InvitePrefix, t.ID, t.secret, t.Fingerprint.String()}, ".")
}

// Hash returns SHA-256 of the whole token, which is all the server stores (prompt 5.11).
func (t InviteToken) Hash() [32]byte {
	return sha256.Sum256([]byte(t.String()))
}

// ParseInviteToken reads a token in exactly the form of String.
func ParseInviteToken(s string) (InviteToken, error) {
	bad := fmt.Errorf("%w: not an invite token (%s.…)", ErrPayload, InvitePrefix)
	if len(s) != InviteTokenSize {
		return InviteToken{}, bad
	}
	parts := strings.Split(s, ".")
	if len(parts) != 4 || parts[0] != InvitePrefix {
		return InviteToken{}, bad
	}
	for i, size := range []int{inviteIDSize, inviteSecretSize} {
		b, err := b64.DecodeString(parts[i+1])
		if err != nil || len(b) != size {
			return InviteToken{}, bad
		}
	}
	fp, err := ParseFingerprint(parts[3])
	if err != nil {
		return InviteToken{}, bad
	}
	return InviteToken{ID: parts[1], secret: parts[2], Fingerprint: fp}, nil
}

// ValidInviteID reports whether s has the form of the id part of an invite token.
func ValidInviteID(s string) bool {
	if len(s) != b64.EncodedLen(inviteIDSize) {
		return false // checked first: a long input is never decoded
	}
	b, err := b64.DecodeString(s)
	return err == nil && len(b) == inviteIDSize
}
