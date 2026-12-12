// Package passhash parses the password hashes rosdock accepts in ROSDOCK_AUTH_PASSWORD_HASH
// (prompt 5.2): argon2id in the PHC string format and bcrypt.
//
// It only parses and checks the parameters, with the standard library. Verification and
// hashing live in internal/server/auth, so that the agent, which shares the configuration
// code, links no password hashing.
package passhash

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Algorithm is the kind of a hash.
type Algorithm uint8

// The accepted algorithms.
const (
	Argon2id Algorithm = iota + 1
	Bcrypt
)

// Limits for argon2id. The lower ones follow the OWASP minimum (19 MiB, two passes, or more
// memory with fewer passes); the upper ones keep a typo from using all memory at every login.
const (
	MinMemoryKiB    = 19 * 1024
	MinMemoryPasses = 2 * MinMemoryKiB // memory × passes, in KiB
	MaxMemoryKiB    = 1024 * 1024
	MaxPasses       = 16
	MaxThreads      = 16
	MinSaltBytes    = 16
	MaxSaltBytes    = 64
	MinKeyBytes     = 16
	MaxKeyBytes     = 64
)

// Limits for bcrypt. Below 10 is too fast; above 16 one login takes many seconds.
const (
	MinBcryptCost = 10
	MaxBcryptCost = 16
)

// Hash is a parsed password hash.
type Hash struct {
	Algorithm Algorithm
	Encoded   string // the hash as given

	// argon2id
	MemoryKiB uint32
	Passes    uint32
	Threads   uint8
	Salt      []byte
	Key       []byte

	// bcrypt
	Cost int
}

// Parse checks s and returns its parameters. Errors never contain s.
func Parse(s string) (Hash, error) {
	switch {
	case strings.HasPrefix(s, "$argon2id$"):
		return parseArgon2id(s)
	case strings.HasPrefix(s, "$2a$"), strings.HasPrefix(s, "$2b$"), strings.HasPrefix(s, "$2y$"):
		return parseBcrypt(s)
	}
	return Hash{}, errors.New("not an argon2id or bcrypt hash; create one with rosdock-server password-hash")
}

func parseArgon2id(s string) (Hash, error) {
	// $argon2id$v=19$m=65536,t=3,p=4$<salt>$<key>
	parts := strings.Split(s, "$")
	if len(parts) != 6 || parts[0] != "" {
		return Hash{}, errors.New("argon2id: expected $argon2id$v=19$m=…,t=…,p=…$salt$hash")
	}
	if parts[2] != "v=19" {
		return Hash{}, errors.New("argon2id: only version 19 is supported")
	}
	h := Hash{Algorithm: Argon2id, Encoded: s}
	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return Hash{}, errors.New("argon2id: expected the parameters m, t and p, in this order")
	}
	for i, key := range []string{"m", "t", "p"} {
		val, ok := strings.CutPrefix(params[i], key+"=")
		if !ok || val == "" || (len(val) > 1 && val[0] == '0') {
			return Hash{}, errors.New("argon2id: expected the parameters m, t and p, in this order")
		}
		n, err := strconv.ParseUint(val, 10, 32)
		if err != nil {
			return Hash{}, fmt.Errorf("argon2id: parameter %s is not a number", key)
		}
		switch key {
		case "m":
			h.MemoryKiB = uint32(n)
		case "t":
			h.Passes = uint32(n)
		case "p":
			if n > MaxThreads {
				return Hash{}, fmt.Errorf("argon2id: p must be from 1 to %d", MaxThreads)
			}
			h.Threads = uint8(n) // #nosec G115 -- checked against MaxThreads above
		}
	}
	switch {
	case h.MemoryKiB < MinMemoryKiB || h.MemoryKiB > MaxMemoryKiB:
		return Hash{}, fmt.Errorf("argon2id: m must be from %d to %d KiB", MinMemoryKiB, MaxMemoryKiB)
	case h.Passes < 1 || h.Passes > MaxPasses:
		return Hash{}, fmt.Errorf("argon2id: t must be from 1 to %d", MaxPasses)
	case uint64(h.MemoryKiB)*uint64(h.Passes) < MinMemoryPasses:
		return Hash{}, errors.New("argon2id: too weak; use at least m=19456,t=2 or create a new hash with rosdock-server password-hash")
	case h.Threads < 1:
		return Hash{}, fmt.Errorf("argon2id: p must be from 1 to %d", MaxThreads)
	}
	var err error
	if h.Salt, err = base64.RawStdEncoding.Strict().DecodeString(parts[4]); err != nil {
		return Hash{}, errors.New("argon2id: the salt is not valid base64 without padding")
	}
	if h.Key, err = base64.RawStdEncoding.Strict().DecodeString(parts[5]); err != nil {
		return Hash{}, errors.New("argon2id: the hash is not valid base64 without padding")
	}
	if len(h.Salt) < MinSaltBytes || len(h.Salt) > MaxSaltBytes {
		return Hash{}, fmt.Errorf("argon2id: the salt must have %d to %d bytes", MinSaltBytes, MaxSaltBytes)
	}
	if len(h.Key) < MinKeyBytes || len(h.Key) > MaxKeyBytes {
		return Hash{}, fmt.Errorf("argon2id: the hash must have %d to %d bytes", MinKeyBytes, MaxKeyBytes)
	}
	return h, nil
}

// bcryptAlphabet is the base64 alphabet of bcrypt.
const bcryptAlphabet = "./ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

func parseBcrypt(s string) (Hash, error) {
	// $2b$12$<22 characters salt><31 characters hash>
	if len(s) != 60 || s[6] != '$' {
		return Hash{}, errors.New("bcrypt: expected $2b$<cost>$ followed by 53 characters")
	}
	cost, err := strconv.Atoi(s[4:6])
	if err != nil || s[4] < '0' || s[4] > '9' {
		return Hash{}, errors.New("bcrypt: the cost is not a two-digit number")
	}
	if cost < MinBcryptCost || cost > MaxBcryptCost {
		return Hash{}, fmt.Errorf("bcrypt: the cost must be from %d to %d", MinBcryptCost, MaxBcryptCost)
	}
	for i := 7; i < len(s); i++ {
		if !strings.ContainsRune(bcryptAlphabet, rune(s[i])) {
			return Hash{}, errors.New("bcrypt: invalid character in salt or hash")
		}
	}
	return Hash{Algorithm: Bcrypt, Encoded: s, Cost: cost}, nil
}
