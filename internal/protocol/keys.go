// Package protocol is the protocol between agent and server (architecture 5): the keys of
// each party, the sealed envelope of every message, the JSON payload with its strict checks,
// the message types and their limits.
//
// Every message is signed twice, with ML-DSA-87 and ECDSA P-384, and both signatures must
// verify. It is then encrypted with HPKE (KEM MLKEM1024-P384, HKDF-SHA384,
// ChaCha20-Poly1305) to the recipient's key (D-1, D-25). All cryptography comes from the
// Go standard library. Fixed test vectors in testdata catch any change of its output
// (threat model M-PROTO-16).
//
// Server and agent both use this package; it must not import anything of the server.
package protocol

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// SeedSize is the size of the one secret of each party (architecture 5.2, D-10).
const SeedSize = 32

// Sizes of the public parts and of their concatenation (architecture 5.2).
const (
	MLDSAPublicKeySize = mldsa.MLDSA87PublicKeySize // 2592
	ECDSAPublicKeySize = 97                         // uncompressed P-384 point
	KEMPublicKeySize   = 1665                       // ML-KEM-1024 (1568) and P-384 (97)
	PublicKeySize      = MLDSAPublicKeySize + ECDSAPublicKeySize + KEMPublicKeySize
	KeyIDSize          = 16
	FingerprintSize    = 48
)

// KeyPrefix starts every public key string.
const KeyPrefix = "rosdock1:"

// KeyStringSize is the length of a public key string.
var KeyStringSize = len(KeyPrefix) + base64.RawURLEncoding.EncodedLen(PublicKeySize)

// HKDF labels of the three keys derived from a seed (architecture 5.2). They are part of
// the protocol and never change for version 1.
const (
	labelMLDSA = "rosdock/1 ml-dsa-87"
	labelECDSA = "rosdock/1 ecdsa-p384"
	labelKEM   = "rosdock/1 kem"
)

// b64 is the encoding of every binary value in the protocol: base64url without padding,
// strict (no line breaks, no non-zero padding bits).
var b64 = base64.RawURLEncoding.Strict()

// ErrKey is wrapped by every error about a key.
var ErrKey = errors.New("invalid key")

// KeyID selects a key. It only selects; the check is always both signatures.
type KeyID [KeyIDSize]byte

// String returns the key ID as base64url (22 characters), as the UI shows it.
func (id KeyID) String() string {
	return b64.EncodeToString(id[:])
}

// ParseKeyID reads a key ID written by KeyID.String.
func ParseKeyID(s string) (KeyID, error) {
	var id KeyID
	b, err := b64.DecodeString(s)
	if err != nil || len(b) != KeyIDSize {
		return id, fmt.Errorf("%w: not a key ID", ErrKey)
	}
	copy(id[:], b)
	return id, nil
}

// Fingerprint stands in for a whole public key: all 48 bytes of SHA-384 over the key bytes
// (D-26).
type Fingerprint [FingerprintSize]byte

// String returns the fingerprint as base64url (64 characters).
func (f Fingerprint) String() string {
	return b64.EncodeToString(f[:])
}

// ParseFingerprint reads a fingerprint written by Fingerprint.String.
func ParseFingerprint(s string) (Fingerprint, error) {
	var f Fingerprint
	b, err := b64.DecodeString(s)
	if err != nil || len(b) != FingerprintSize {
		return f, fmt.Errorf("%w: not a fingerprint", ErrKey)
	}
	copy(f[:], b)
	return f, nil
}

// PublicKey holds the three public keys of a party.
type PublicKey struct {
	raw   []byte // the 4354 key bytes
	mldsa *mldsa.PublicKey
	ecdsa *ecdsa.PublicKey
	kem   hpke.PublicKey
	id    KeyID
	fp    Fingerprint
}

// ParsePublicKey reads a public key string "rosdock1:<base64url>". Each part must be a
// valid key: an ML-DSA-87 key, a point on P-384, and an MLKEM1024-P384 key.
func ParsePublicKey(s string) (*PublicKey, error) {
	if len(s) != KeyStringSize {
		return nil, fmt.Errorf("%w: a key string has %d characters", ErrKey, KeyStringSize)
	}
	enc, ok := strings.CutPrefix(s, KeyPrefix)
	if !ok {
		return nil, fmt.Errorf("%w: a key string starts with %s", ErrKey, KeyPrefix)
	}
	raw, err := b64.DecodeString(enc)
	if err != nil || len(raw) != PublicKeySize {
		return nil, fmt.Errorf("%w: the key string is not valid base64url", ErrKey)
	}
	return newPublicKey(raw)
}

func newPublicKey(raw []byte) (*PublicKey, error) {
	m, rest := raw[:MLDSAPublicKeySize], raw[MLDSAPublicKeySize:]
	e, k := rest[:ECDSAPublicKeySize], rest[ECDSAPublicKeySize:]
	mk, err := mldsa.NewPublicKey(mldsa.MLDSA87(), m)
	if err != nil {
		return nil, fmt.Errorf("%w: ML-DSA-87 part: %v", ErrKey, err)
	}
	ek, err := ecdsa.ParseUncompressedPublicKey(elliptic.P384(), e)
	if err != nil {
		return nil, fmt.Errorf("%w: ECDSA P-384 part: %v", ErrKey, err)
	}
	kk, err := hpke.MLKEM1024P384().NewPublicKey(k)
	if err != nil {
		return nil, fmt.Errorf("%w: KEM part: %v", ErrKey, err)
	}
	pk := &PublicKey{raw: bytes.Clone(raw), mldsa: mk, ecdsa: ek, kem: kk}
	sum := sha512.Sum384(raw)
	copy(pk.id[:], sum[:KeyIDSize])
	pk.fp = sum
	return pk, nil
}

// String returns the public key string.
func (pk *PublicKey) String() string {
	return KeyPrefix + b64.EncodeToString(pk.raw)
}

// ID returns the key ID: the first 16 bytes of SHA-384 over the key bytes.
func (pk *PublicKey) ID() KeyID {
	return pk.id
}

// Fingerprint returns all 48 bytes of SHA-384 over the key bytes.
func (pk *PublicKey) Fingerprint() Fingerprint {
	return pk.fp
}

// Equal reports whether pk and other are the same key.
func (pk *PublicKey) Equal(other *PublicKey) bool {
	return other != nil && bytes.Equal(pk.raw, other.raw)
}

// PrivateKey holds the three private keys derived from one seed (D-10).
type PrivateKey struct {
	mldsa  *mldsa.PrivateKey
	ecdsa  *ecdsa.PrivateKey
	kem    hpke.PrivateKey
	public *PublicKey
}

// NewSeed returns a new seed from crypto/rand.
func NewSeed() []byte {
	s := make([]byte, SeedSize)
	_, _ = rand.Read(s) // crypto/rand.Read never fails (Go 1.24+)
	return s
}

// p384Order is the order n of the group of P-384.
var p384Order = elliptic.P384().Params().N

// NewPrivateKey derives the three keys from a seed with HKDF-SHA-384 (salt empty, one label
// per key):
//
//   - ML-DSA-87: the private key from the 32-byte seed HKDF(seed, "rosdock/1 ml-dsa-87");
//   - ECDSA P-384: c = HKDF(seed, "rosdock/1 ecdsa-p384") with 56 bytes, d = (c mod (n−1)) + 1
//     (FIPS 186-5, appendix A.2.1);
//   - KEM MLKEM1024-P384: the private key from the 32-byte seed HKDF(seed, "rosdock/1 kem"),
//     which the KEM expands itself (draft-ietf-hpke-pq).
func NewPrivateKey(seed []byte) (*PrivateKey, error) {
	if len(seed) != SeedSize {
		return nil, fmt.Errorf("%w: a seed has %d bytes", ErrKey, SeedSize)
	}
	mseed, err := hkdf.Key(sha512.New384, seed, nil, labelMLDSA, mldsa.PrivateKeySize)
	if err != nil {
		return nil, err
	}
	mk, err := mldsa.NewPrivateKey(mldsa.MLDSA87(), mseed)
	if err != nil {
		return nil, err
	}
	// FIPS 186-5, A.2.1: N = 384 bits; c has N + 64 bits, so the bias of the reduction is
	// at most 2^-64.
	c, err := hkdf.Key(sha512.New384, seed, nil, labelECDSA, 384/8+8)
	if err != nil {
		return nil, err
	}
	nm1 := new(big.Int).Sub(p384Order, big.NewInt(1))
	d := new(big.Int).SetBytes(c)
	d.Mod(d, nm1).Add(d, big.NewInt(1))
	ek, err := ecdsa.ParseRawPrivateKey(elliptic.P384(), d.FillBytes(make([]byte, 384/8)))
	if err != nil {
		return nil, err
	}
	kseed, err := hkdf.Key(sha512.New384, seed, nil, labelKEM, 32)
	if err != nil {
		return nil, err
	}
	kk, err := hpke.MLKEM1024P384().NewPrivateKey(kseed)
	if err != nil {
		return nil, err
	}
	epub, err := ek.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	raw := make([]byte, 0, PublicKeySize)
	raw = append(raw, mk.PublicKey().Bytes()...)
	raw = append(raw, epub...)
	raw = append(raw, kk.PublicKey().Bytes()...)
	pub, err := newPublicKey(raw)
	if err != nil {
		return nil, err
	}
	return &PrivateKey{mldsa: mk, ecdsa: ek, kem: kk, public: pub}, nil
}

// Public returns the public keys.
func (k *PrivateKey) Public() *PublicKey {
	return k.public
}
