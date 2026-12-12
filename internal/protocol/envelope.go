package protocol

import (
	"bytes"
	"compress/gzip"
	"crypto"
	"crypto/ecdsa"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha512"
	"errors"
	"fmt"
	"io"
)

// Version is the protocol version, the first byte of every envelope (architecture 5.17).
const Version = 1

// Sizes of the envelope (architecture 5.3).
const (
	EncSize               = 1665 // HPKE encapsulated key of MLKEM1024-P384
	MLDSASignatureSize    = mldsa.MLDSA87SignatureSize
	MaxECDSASignatureSize = 104 // ASN.1 DER of two 384-bit integers
	tagSize               = 16  // Poly1305 tag

	innerHeaderSize = KeyIDSize + MLDSASignatureSize + 1 // key ID, ML-DSA signature, length byte
	// MinEnvelopeSize is a lower bound of every envelope: version, enc, the inner header, at
	// least one byte of ECDSA signature, the flags and the tag. Open checks the exact layout.
	MinEnvelopeSize = 1 + EncSize + innerHeaderSize + 1 + 1 + tagSize
)

// Flags of the inner message.
const (
	FlagGzip  byte = 1 << 0 // the payload is gzip-compressed
	flagsMask      = FlagGzip
)

// Fixed strings of version 1 (architecture 5.3).
var (
	hpkeInfo  = []byte("rosdock/1 message")
	hpkeAAD   = []byte("rosdock/1")
	sigPrefix = []byte("rosdock/1 signature\x00")
)

func suite() (hpke.KDF, hpke.AEAD) {
	// ChaCha20-Poly1305 rather than AES-GCM: linux/arm/v6 and v7 have no AES instructions (D-1).
	return hpke.HKDFSHA384(), hpke.ChaCha20Poly1305()
}

// Errors of the steps of architecture 5.4. The receiver maps them to its answer.
var (
	ErrEnvelope  = errors.New("invalid envelope")    // steps 2 and 3
	ErrSignature = errors.New("invalid signature")   // step 5
	ErrFlags     = errors.New("invalid flags")       // step 6
	ErrTooLarge  = errors.New("message too large")   // steps 1 and 6
	ErrPayload   = errors.New("invalid payload")     // step 7
	ErrMessage   = errors.New("message not allowed") // steps 8 to 11
)

// signedData is what both signatures cover: "rosdock/1 signature" || 0x00 || flags || payload.
func signedData(flags byte, payload []byte) []byte {
	d := make([]byte, 0, len(sigPrefix)+1+len(payload))
	d = append(d, sigPrefix...)
	d = append(d, flags)
	return append(d, payload...)
}

// Seal signs payload with from and encrypts it to to (sign, then encrypt). payload is
// already compressed if flags says so.
func Seal(from *PrivateKey, to *PublicKey, flags byte, payload []byte) ([]byte, error) {
	return seal(from, to, flags, payload, false)
}

func seal(from *PrivateKey, to *PublicKey, flags byte, payload []byte, deterministic bool) ([]byte, error) {
	if flags&^flagsMask != 0 {
		return nil, ErrFlags
	}
	data := signedData(flags, payload)
	var sigM []byte
	var err error
	if deterministic {
		sigM, err = from.mldsa.SignDeterministic(data, nil)
	} else {
		sigM, err = from.mldsa.Sign(nil, data, nil)
	}
	if err != nil {
		return nil, err
	}
	digest := sha512.Sum384(data)
	var random io.Reader = rand.Reader
	if deterministic {
		random = nil // RFC 6979
	}
	sigE, err := from.ecdsa.Sign(random, digest[:], crypto.SHA384)
	if err != nil {
		return nil, err
	}
	if len(sigM) != MLDSASignatureSize || len(sigE) == 0 || len(sigE) > MaxECDSASignatureSize {
		return nil, errors.New("protocol: unexpected signature size")
	}
	id := from.public.ID()
	inner := make([]byte, 0, innerHeaderSize+len(sigE)+1+len(payload))
	inner = append(inner, id[:]...)
	inner = append(inner, sigM...)
	inner = append(inner, byte(len(sigE))) // #nosec G115 -- at most MaxECDSASignatureSize (104), checked above
	inner = append(inner, sigE...)
	inner = append(inner, flags)
	inner = append(inner, payload...)

	kdf, aead := suite()
	enc, sender, err := hpke.NewSender(to.kem, kdf, aead, hpkeInfo)
	if err != nil {
		return nil, err
	}
	ct, err := sender.Seal(hpkeAAD, inner)
	if err != nil {
		return nil, err
	}
	if len(enc) != EncSize {
		return nil, errors.New("protocol: unexpected size of the encapsulated key")
	}
	out := make([]byte, 0, 1+len(enc)+len(ct))
	out = append(out, Version)
	out = append(out, enc...)
	return append(out, ct...), nil
}

// Opened is a decrypted message whose signatures are not checked yet. Nothing in it may be
// used before Verify succeeded, except KeyID to find the key.
type Opened struct {
	KeyID   KeyID
	sigM    []byte
	sigE    []byte
	flags   byte
	payload []byte
}

// Open checks the version and the length, and decrypts msg with the own key (architecture
// 5.4, steps 2 and 3).
func Open(own *PrivateKey, msg []byte) (*Opened, error) {
	if len(msg) < MinEnvelopeSize || msg[0] != Version {
		return nil, ErrEnvelope
	}
	kdf, aead := suite()
	r, err := hpke.NewRecipient(msg[1:1+EncSize], own.kem, kdf, aead, hpkeInfo)
	if err != nil {
		return nil, ErrEnvelope
	}
	inner, err := r.Open(hpkeAAD, msg[1+EncSize:])
	if err != nil {
		return nil, ErrEnvelope
	}
	if len(inner) < innerHeaderSize {
		return nil, ErrEnvelope
	}
	o := &Opened{}
	copy(o.KeyID[:], inner[:KeyIDSize])
	o.sigM = inner[KeyIDSize : KeyIDSize+MLDSASignatureSize]
	n := int(inner[innerHeaderSize-1])
	rest := inner[innerHeaderSize:]
	if n == 0 || n > MaxECDSASignatureSize || len(rest) < n+1 {
		return nil, ErrEnvelope
	}
	o.sigE, rest = rest[:n], rest[n:]
	o.flags, o.payload = rest[0], rest[1:]
	return o, nil
}

// Verify checks both signatures with pk (step 5). One failing is enough to reject.
func (o *Opened) Verify(pk *PublicKey) error {
	if pk == nil || pk.ID() != o.KeyID {
		return ErrSignature
	}
	data := signedData(o.flags, o.payload)
	okM := mldsa.Verify(pk.mldsa, data, o.sigM, nil) == nil
	digest := sha512.Sum384(data)
	okE := ecdsa.VerifyASN1(pk.ecdsa, digest[:], o.sigE)
	if !okM || !okE {
		return ErrSignature
	}
	return nil
}

// Compressed reports whether the payload is gzip-compressed. Only valid after Verify.
func (o *Opened) Compressed() bool {
	return o.flags&FlagGzip != 0
}

// Payload checks the flags and returns the payload, decompressed if needed, of at most max
// bytes (step 6). Only valid after Verify.
func (o *Opened) Payload(max int) ([]byte, error) {
	if o.flags&^flagsMask != 0 {
		return nil, ErrFlags
	}
	if o.flags&FlagGzip == 0 {
		if len(o.payload) > max {
			return nil, ErrTooLarge
		}
		return o.payload, nil
	}
	return Decompress(o.payload, max)
}

// Compress gzips a payload for FlagGzip.
func Compress(payload []byte) []byte {
	var b bytes.Buffer
	w, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed) // a valid level never fails
	_, _ = w.Write(payload)                         // writes to a bytes.Buffer never fail
	_ = w.Close()
	return b.Bytes()
}

// Decompress reads exactly one gzip member of at most max bytes, without trailing data.
func Decompress(data []byte, max int) ([]byte, error) {
	br := bytes.NewReader(data)
	zr, err := gzip.NewReader(br)
	if err != nil {
		return nil, ErrFlags
	}
	zr.Multistream(false)
	out, err := io.ReadAll(io.LimitReader(zr, int64(max)+1))
	if err != nil {
		return nil, ErrFlags
	}
	if len(out) > max {
		return nil, ErrTooLarge
	}
	// bytes.Reader is an io.ByteReader, so gzip read no further than its member.
	if br.Len() != 0 {
		return nil, fmt.Errorf("%w: data after the compressed payload", ErrFlags)
	}
	return out, nil
}
