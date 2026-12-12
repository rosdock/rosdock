// Package auth is the login of rosdock-server (prompt 5.2, threat model 6.1): password and
// TOTP or a login proxy, sessions, CSRF, reconfirmation and the limits against password
// guessing.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"

	"github.com/rosdock/rosdock/internal/passhash"
)

// Parameters of the argon2id hashes rosdock creates: the second recommendation of RFC 9106
// (64 MiB, three passes, four lanes), within the limits of internal/passhash.
const (
	hashMemoryKiB = 64 * 1024
	hashPasses    = 3
	hashThreads   = 4
	hashSaltBytes = 16
	hashKeyBytes  = 32
)

// maxParallelHashes bounds how many password checks run at once. Each argon2id check needs
// its memory (64 MiB with rosdock's parameters); without a bound, parallel login attempts
// could use up the server's memory.
const maxParallelHashes = 2

// HashPassword returns a new argon2id hash of pw with a random salt, in the PHC format that
// ROSDOCK_AUTH_PASSWORD_HASH accepts.
func HashPassword(pw string) string {
	salt := make([]byte, hashSaltBytes)
	_, _ = rand.Read(salt) // crypto/rand.Read never fails (Go 1.24+)
	return hashWithSalt(pw, salt)
}

func hashWithSalt(pw string, salt []byte) string {
	key := argon2.IDKey([]byte(pw), salt, hashPasses, hashMemoryKiB, hashThreads, hashKeyBytes)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", hashMemoryKiB, hashPasses, hashThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

// verifier checks passwords against one hash.
type verifier struct {
	hash passhash.Hash
	sem  chan struct{}
}

func newVerifier(encoded string) (*verifier, error) {
	h, err := passhash.Parse(encoded)
	if err != nil {
		return nil, err
	}
	return &verifier{hash: h, sem: make(chan struct{}, maxParallelHashes)}, nil
}

// verify reports whether pw matches. The comparison takes the same time for every wrong
// password of the same length; the work of the hash dominates by far (prompt 5.2).
func (v *verifier) verify(ctx context.Context, pw string) (bool, error) {
	select {
	case v.sem <- struct{}{}:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	defer func() { <-v.sem }()
	switch v.hash.Algorithm {
	case passhash.Argon2id:
		h := v.hash
		key := argon2.IDKey([]byte(pw), h.Salt, h.Passes, h.MemoryKiB, h.Threads, uint32(len(h.Key))) // #nosec G115 -- at most 64 bytes, checked by passhash
		return subtle.ConstantTimeCompare(key, h.Key) == 1, nil
	case passhash.Bcrypt:
		err := bcrypt.CompareHashAndPassword([]byte(v.hash.Encoded), []byte(pw))
		if err == nil {
			return true, nil
		}
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) || errors.Is(err, bcrypt.ErrPasswordTooLong) {
			return false, nil
		}
		return false, err
	}
	return false, errors.New("auth: unknown hash algorithm")
}

// fingerprint identifies the hash without revealing anything a hash does not already show.
func (v *verifier) fingerprint() [32]byte {
	return sha256.Sum256([]byte(v.hash.Encoded))
}
