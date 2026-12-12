package protocol

import (
	"bytes"
	"crypto"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "write testdata/vectors.json from the current implementation")

// vectors are fixed outputs of the cryptography (threat model M-PROTO-16, D-25). A Go
// version that changes any of them fails here, before a release: the KEM comes from an IETF
// draft, and agents and server of different builds must still understand each other.
// Regenerate only on purpose, together with a new protocol version:
//
//	go test ./internal/protocol -run TestVectors -update
type vectors struct {
	Comment string `json:"comment"`
	Parties []struct {
		Seed            string `json:"seed"`                 // hex
		MLDSASeed       string `json:"mldsa_seed"`           // hex, HKDF "rosdock/1 ml-dsa-87"
		ECDSAScalar     string `json:"ecdsa_scalar"`         // hex, d after FIPS 186-5 A.2.1
		KEMSeed         string `json:"kem_seed"`             // hex, HKDF "rosdock/1 kem"
		KeyStringSHA256 string `json:"public_string_sha256"` // hex, SHA-256 of the key string
		KeyID           string `json:"public_id"`
		Fingerprint     string `json:"fingerprint"`
	} `json:"parties"`
	Payload            string `json:"payload"`
	SigMLDSASHA256     string `json:"sig_mldsa_deterministic_sha256"` // hex, SHA-256 of the signature
	SigECDSA           string `json:"sig_ecdsa_rfc6979"`              // hex
	Envelope           string `json:"envelope"`                       // base64, party 0 → party 1
	EnvelopeSHA256     string `json:"envelope_sha256"`
	CompressedEnvelope string `json:"compressed_envelope"` // base64, party 1 → party 0, FlagGzip
}

const vectorPayload = `{"body":{},"from":"","nonce":"AAAAAAAAAAAAAAAAAAAAAA","reply_to":"","to":"server","ts":"2026-12-11T09:30:00.000Z","type":"enroll"}`

func vectorKeys(t *testing.T) []*PrivateKey {
	var out []*PrivateKey
	for _, s := range []string{
		"000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f",
		"ffeeddccbbaa99887766554433221100ffeeddccbbaa99887766554433221100",
	} {
		seed, _ := hex.DecodeString(s)
		k, err := NewPrivateKey(seed)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, k)
	}
	return out
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestVectors(t *testing.T) {
	path := filepath.Join("testdata", "vectors.json")
	keys := vectorKeys(t)
	seeds := []string{
		"000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f",
		"ffeeddccbbaa99887766554433221100ffeeddccbbaa99887766554433221100",
	}
	data := signedData(0, []byte(vectorPayload))
	sigM, err := keys[0].mldsa.SignDeterministic(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha512.Sum384(data)
	sigE, err := keys[0].ecdsa.Sign(nil, digest[:], crypto.SHA384)
	if err != nil {
		t.Fatal(err)
	}

	if *update {
		var v vectors
		v.Comment = "Fixed outputs of the rosdock protocol, version 1 (internal/protocol/vectors_test.go). Do not edit."
		for i, k := range keys {
			kb, err := k.kem.Bytes()
			if err != nil {
				t.Fatal(err)
			}
			eb, err := k.ecdsa.Bytes()
			if err != nil {
				t.Fatal(err)
			}
			v.Parties = append(v.Parties, struct {
				Seed            string `json:"seed"`
				MLDSASeed       string `json:"mldsa_seed"`
				ECDSAScalar     string `json:"ecdsa_scalar"`
				KEMSeed         string `json:"kem_seed"`
				KeyStringSHA256 string `json:"public_string_sha256"`
				KeyID           string `json:"public_id"`
				Fingerprint     string `json:"fingerprint"`
			}{
				Seed: seeds[i], MLDSASeed: hex.EncodeToString(k.mldsa.Bytes()), ECDSAScalar: hex.EncodeToString(eb),
				KEMSeed: hex.EncodeToString(kb), KeyStringSHA256: sum([]byte(k.Public().String())),
				KeyID: k.Public().ID().String(), Fingerprint: k.Public().Fingerprint().String(),
			})
		}
		v.Payload = vectorPayload
		v.SigMLDSASHA256 = sum(sigM)
		v.SigECDSA = hex.EncodeToString(sigE)
		env, err := seal(keys[0], keys[1].Public(), 0, []byte(vectorPayload), true)
		if err != nil {
			t.Fatal(err)
		}
		v.Envelope = base64.StdEncoding.EncodeToString(env)
		v.EnvelopeSHA256 = sum(env)
		cenv, err := seal(keys[1], keys[0].Public(), FlagGzip, Compress([]byte(vectorPayload)), true)
		if err != nil {
			t.Fatal(err)
		}
		v.CompressedEnvelope = base64.StdEncoding.EncodeToString(cenv)
		b, _ := json.MarshalIndent(v, "", "  ")
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Parties) != len(keys) {
		t.Fatal("vectors: wrong number of parties")
	}
	for i, k := range keys {
		p := v.Parties[i]
		kb, _ := k.kem.Bytes()
		eb, _ := k.ecdsa.Bytes()
		for name, got := range map[string][2]string{
			"ML-DSA seed":  {hex.EncodeToString(k.mldsa.Bytes()), p.MLDSASeed},
			"ECDSA scalar": {hex.EncodeToString(eb), p.ECDSAScalar},
			"KEM seed":     {hex.EncodeToString(kb), p.KEMSeed},
			"key string":   {sum([]byte(k.Public().String())), p.KeyStringSHA256},
			"key ID":       {k.Public().ID().String(), p.KeyID},
			"fingerprint":  {k.Public().Fingerprint().String(), p.Fingerprint},
		} {
			if got[0] != got[1] {
				t.Errorf("party %d: %s changed: %s, vector %s", i, name, got[0], got[1])
			}
		}
	}
	if sum(sigM) != v.SigMLDSASHA256 {
		t.Error("deterministic ML-DSA-87 signature changed")
	}
	if hex.EncodeToString(sigE) != v.SigECDSA {
		t.Error("RFC 6979 ECDSA P-384 signature changed")
	}
	for i, tc := range []struct {
		env      string
		from, to *PrivateKey
		gzip     bool
	}{{v.Envelope, keys[0], keys[1], false}, {v.CompressedEnvelope, keys[1], keys[0], true}} {
		env, err := base64.StdEncoding.DecodeString(tc.env)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && sum(env) != v.EnvelopeSHA256 {
			t.Fatal("vectors file changed")
		}
		o, err := Open(tc.to, env)
		if err != nil {
			t.Fatalf("envelope %d: HPKE with MLKEM1024-P384 no longer opens it: %v", i, err)
		}
		if err := o.Verify(tc.from.Public()); err != nil {
			t.Fatalf("envelope %d: signatures no longer verify: %v", i, err)
		}
		if o.Compressed() != tc.gzip {
			t.Fatalf("envelope %d: flags", i)
		}
		got, err := o.Payload(1 << 10)
		if err != nil || !bytes.Equal(got, []byte(vectorPayload)) {
			t.Fatalf("envelope %d: payload changed: %v", i, err)
		}
	}
}
