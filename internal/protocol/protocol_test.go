package protocol

import (
	"bytes"
	"crypto"
	"crypto/hpke"
	"crypto/sha512"
	"errors"
	"strings"
	"testing"
	"time"
)

func mustKey(t testing.TB, seed byte) *PrivateKey {
	t.Helper()
	k, err := NewPrivateKey(bytes.Repeat([]byte{seed}, SeedSize))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestKeyString(t *testing.T) {
	k := mustKey(t, 1)
	s := k.Public().String()
	if len(s) != KeyStringSize || !strings.HasPrefix(s, KeyPrefix) {
		t.Fatalf("key string has %d characters", len(s))
	}
	if KeyStringSize > 5900 || KeyStringSize < 5700 {
		t.Fatalf("KeyStringSize = %d, architecture 5.2 says about 5800", KeyStringSize)
	}
	pk, err := ParsePublicKey(s)
	if err != nil {
		t.Fatal(err)
	}
	if !pk.Equal(k.Public()) || pk.ID() != k.Public().ID() || pk.Fingerprint() != k.Public().Fingerprint() {
		t.Fatal("parsed key differs")
	}
	sum := sha512.Sum384(pk.raw)
	if len(pk.ID().String()) != 22 {
		t.Fatal("key ID is not 22 characters")
	}
	if !bytes.Equal(pk.id[:], sum[:16]) || len(pk.Fingerprint().String()) != 64 {
		t.Fatal("key ID or fingerprint not as in architecture 5.2")
	}
	// The same seed gives the same keys; another seed other keys.
	if !mustKey(t, 1).Public().Equal(pk) || mustKey(t, 2).Public().Equal(pk) {
		t.Fatal("derivation is not a function of the seed")
	}
	id, err := ParseKeyID(pk.ID().String())
	if err != nil || id != pk.ID() {
		t.Fatal("key ID round trip")
	}
	fp, err := ParseFingerprint(pk.Fingerprint().String())
	if err != nil || fp != pk.Fingerprint() {
		t.Fatal("fingerprint round trip")
	}
}

func TestParsePublicKeyRefuses(t *testing.T) {
	good := mustKey(t, 3).Public().String()
	raw := append([]byte(nil), mustKey(t, 3).Public().raw...)
	notOnCurve := append([]byte(nil), raw...)
	notOnCurve[MLDSAPublicKeySize+50] ^= 1 // a point of P-384 that is not on the curve
	compressed := append([]byte(nil), raw...)
	compressed[MLDSAPublicKeySize] = 0x02 // not the uncompressed form
	cases := map[string]string{
		"empty":         "",
		"prefix":        "rosdock2:" + good[len(KeyPrefix):],
		"short":         good[:len(good)-1],
		"long":          good + "A",
		"padding":       good[:len(good)-2] + "==",
		"std base64":    strings.ReplaceAll(strings.ReplaceAll(good, "-", "+"), "_", "/"),
		"not on curve":  KeyPrefix + b64.EncodeToString(notOnCurve),
		"compressed":    KeyPrefix + b64.EncodeToString(compressed),
		"line break":    good[:100] + "\n" + good[101:],
		"non-zero bits": good[:len(good)-1] + nextChar(good[len(good)-1]),
	}
	for name, s := range cases {
		if _, err := ParsePublicKey(s); !errors.Is(err, ErrKey) {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
}

// nextChar returns another base64url character, so that the padding bits of the last
// character may become non-zero.
func nextChar(c byte) string {
	if c == 'A' {
		return "B"
	}
	return "A"
}

func TestNewPrivateKeyRefusesBadSeed(t *testing.T) {
	for _, n := range []int{0, 31, 33, 64} {
		if _, err := NewPrivateKey(make([]byte, n)); !errors.Is(err, ErrKey) {
			t.Errorf("seed of %d bytes accepted", n)
		}
	}
	if len(NewSeed()) != SeedSize || bytes.Equal(NewSeed(), NewSeed()) {
		t.Fatal("NewSeed")
	}
}

func TestSealOpen(t *testing.T) {
	a, b := mustKey(t, 1), mustKey(t, 2)
	payload := []byte(`{"hello":"world"}`)
	env, err := Seal(a, b.Public(), 0, payload)
	if err != nil {
		t.Fatal(err)
	}
	if overhead := len(env) - len(payload); overhead > 6500 {
		t.Fatalf("overhead %d bytes, architecture 5.3 says about 6.3 KiB", overhead)
	}
	o, err := Open(b, env)
	if err != nil {
		t.Fatal(err)
	}
	if o.KeyID != a.Public().ID() {
		t.Fatal("key ID is not the sender's")
	}
	if err := o.Verify(a.Public()); err != nil {
		t.Fatal(err)
	}
	got, err := o.Payload(1 << 10)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("payload %q, %v", got, err)
	}
	// Encryption hides the payload.
	if bytes.Contains(env, payload) || bytes.Contains(env, []byte("hello")) {
		t.Fatal("payload visible in the envelope")
	}
	// The same payload twice gives two different envelopes.
	env2, _ := Seal(a, b.Public(), 0, payload)
	if bytes.Equal(env, env2) {
		t.Fatal("encryption is deterministic")
	}
}

// M-PROTO-03: a flipped bit in any part of the envelope is refused.
func TestFlippedBitsRefused(t *testing.T) {
	a, b := mustKey(t, 1), mustKey(t, 2)
	env, err := Seal(a, b.Public(), 0, []byte(`{"x":1}`))
	if err != nil {
		t.Fatal(err)
	}
	positions := []int{0, 1, EncSize / 2, EncSize, EncSize + 1, EncSize + 20, len(env) / 2, len(env) - 17, len(env) - 1}
	for i := 0; i < len(env); i += 97 {
		positions = append(positions, i)
	}
	for _, p := range positions {
		bad := append([]byte(nil), env...)
		bad[p] ^= 0x10
		o, err := Open(b, bad)
		if err == nil {
			err = o.Verify(a.Public())
		}
		if err == nil {
			t.Fatalf("flipped bit at %d accepted", p)
		}
	}
	for _, n := range []int{0, 1, MinEnvelopeSize - 1, len(env) - 1} {
		if _, err := Open(b, env[:n]); !errors.Is(err, ErrEnvelope) {
			t.Fatalf("envelope cut to %d bytes accepted", n)
		}
	}
}

// M-PROTO-03: a message for another recipient cannot be opened, and a message verified with
// another key is refused.
func TestOtherKeysRefused(t *testing.T) {
	a, b, c := mustKey(t, 1), mustKey(t, 2), mustKey(t, 3)
	env, _ := Seal(a, c.Public(), 0, []byte(`{}`))
	if _, err := Open(b, env); !errors.Is(err, ErrEnvelope) {
		t.Fatal("opened a message for another recipient")
	}
	env, _ = Seal(a, b.Public(), 0, []byte(`{}`))
	o, err := Open(b, env)
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Verify(c.Public()); !errors.Is(err, ErrSignature) {
		t.Fatal("verified with another key")
	}
	if err := o.Verify(nil); !errors.Is(err, ErrSignature) {
		t.Fatal("verified without a key")
	}
}

// sealInner encrypts a hand-made inner message, so that tests can put in wrong signatures.
func sealInner(t *testing.T, to *PublicKey, inner []byte) []byte {
	t.Helper()
	kdf, aead := suite()
	enc, s, err := hpke.NewSender(to.kem, kdf, aead, hpkeInfo)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := s.Seal(hpkeAAD, inner)
	if err != nil {
		t.Fatal(err)
	}
	return append(append([]byte{Version}, enc...), ct...)
}

func inner(id KeyID, sigM, sigE []byte, flags byte, payload []byte) []byte {
	b := append([]byte(nil), id[:]...)
	b = append(b, sigM...)
	b = append(b, byte(len(sigE)))
	b = append(b, sigE...)
	b = append(b, flags)
	return append(b, payload...)
}

// M-PROTO-03: only one of the two signatures valid → refused (D-25).
func TestBothSignaturesRequired(t *testing.T) {
	a, b, other := mustKey(t, 1), mustKey(t, 2), mustKey(t, 4)
	payload := []byte(`{"x":1}`)
	data := signedData(0, payload)
	goodM, _ := a.mldsa.Sign(nil, data, nil)
	digest := sha512.Sum384(data)
	goodE, _ := a.ecdsa.Sign(nil, digest[:], crypto.SHA384)
	badM, _ := other.mldsa.Sign(nil, data, nil)
	badE, _ := other.ecdsa.Sign(nil, digest[:], crypto.SHA384)
	id := a.Public().ID()

	check := func(name string, sigM, sigE []byte, want error) {
		t.Helper()
		o, err := Open(b, sealInner(t, b.Public(), inner(id, sigM, sigE, 0, payload)))
		if err == nil {
			err = o.Verify(a.Public())
		}
		if !errors.Is(err, want) && !(want == nil && err == nil) {
			t.Errorf("%s: got %v, want %v", name, err, want)
		}
	}
	check("both valid", goodM, goodE, nil)
	check("ML-DSA from another key", badM, goodE, ErrSignature)
	check("ECDSA from another key", goodM, badE, ErrSignature)
	check("both from another key", badM, badE, ErrSignature)
	check("ECDSA empty", goodM, nil, ErrEnvelope)
	check("ECDSA too long", goodM, make([]byte, MaxECDSASignatureSize+1), ErrEnvelope)

	// A signature over other flags does not verify: the flags are signed.
	o, err := Open(b, sealInner(t, b.Public(), inner(id, goodM, goodE, FlagGzip, payload)))
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Verify(a.Public()); !errors.Is(err, ErrSignature) {
		t.Fatal("flags are not covered by the signatures")
	}
}

func TestFlagsAndCompression(t *testing.T) {
	a, b := mustKey(t, 1), mustKey(t, 2)
	if _, err := Seal(a, b.Public(), 0x02, []byte(`{}`)); !errors.Is(err, ErrFlags) {
		t.Fatal("unknown flag sealed")
	}
	// An unknown flag that is correctly signed is refused at step 6.
	data := signedData(0x80, []byte(`{}`))
	sigM, _ := a.mldsa.Sign(nil, data, nil)
	digest := sha512.Sum384(data)
	sigE, _ := a.ecdsa.Sign(nil, digest[:], crypto.SHA384)
	o, err := Open(b, sealInner(t, b.Public(), inner(a.Public().ID(), sigM, sigE, 0x80, []byte(`{}`))))
	if err != nil || o.Verify(a.Public()) != nil {
		t.Fatal("setup")
	}
	if _, err := o.Payload(100); !errors.Is(err, ErrFlags) {
		t.Fatal("unknown flag accepted")
	}

	big := bytes.Repeat([]byte("a"), 10000)
	env, err := Seal(a, b.Public(), FlagGzip, Compress(big))
	if err != nil {
		t.Fatal(err)
	}
	o, err = Open(b, env)
	if err != nil || o.Verify(a.Public()) != nil || !o.Compressed() {
		t.Fatal("compressed message")
	}
	if got, err := o.Payload(10000); err != nil || !bytes.Equal(got, big) {
		t.Fatal("decompressed payload differs")
	}
	if _, err := o.Payload(9999); !errors.Is(err, ErrTooLarge) {
		t.Fatal("decompression limit not applied")
	}
	// Uncompressed payloads have the limit too.
	env, _ = Seal(a, b.Public(), 0, big)
	o, _ = Open(b, env)
	_ = o.Verify(a.Public())
	if _, err := o.Payload(100); !errors.Is(err, ErrTooLarge) {
		t.Fatal("limit not applied to an uncompressed payload")
	}
}

func TestDecompress(t *testing.T) {
	z := Compress([]byte("hello"))
	if got, err := Decompress(z, 5); err != nil || string(got) != "hello" {
		t.Fatal(err)
	}
	if _, err := Decompress(append(append([]byte(nil), z...), z...), 100); !errors.Is(err, ErrFlags) {
		t.Fatal("second gzip member accepted")
	}
	if _, err := Decompress(append(append([]byte(nil), z...), 0), 100); !errors.Is(err, ErrFlags) {
		t.Fatal("trailing byte accepted")
	}
	if _, err := Decompress([]byte("not gzip"), 100); !errors.Is(err, ErrFlags) {
		t.Fatal("garbage accepted")
	}
	broken := append([]byte(nil), z...)
	broken[len(broken)-5] ^= 1 // CRC
	if _, err := Decompress(broken, 100); !errors.Is(err, ErrFlags) {
		t.Fatal("wrong checksum accepted")
	}
	// A gzip bomb is cut at the limit.
	bomb := Compress(make([]byte, 64<<20))
	if _, err := Decompress(bomb, 1<<20); !errors.Is(err, ErrTooLarge) {
		t.Fatal("bomb not cut")
	}
}

func TestEncodeDecode(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 30, 0, 123000000, time.UTC)
	p, nonce, err := Encode(TypePoll, "nas.example.org", ServerName, now, "", Poll{Version: "1.0", Platform: "linux/amd64"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := Decode(p)
	if err != nil {
		t.Fatal(err)
	}
	if m.Type != TypePoll || m.From != "nas.example.org" || m.To != ServerName || m.Nonce != nonce || !m.Time.Equal(now) {
		t.Fatalf("decoded %+v", m)
	}
	var body Poll
	if err := m.DecodeBody(&body); err != nil || body.Platform != "linux/amd64" {
		t.Fatal(err)
	}
	if !m.InTime(now.Add(MaxClockSkew)) || m.InTime(now.Add(MaxClockSkew+time.Second)) || m.InTime(now.Add(-MaxClockSkew-time.Second)) {
		t.Fatal("clock window")
	}
	if _, _, err := Encode("BAD TYPE", "", ServerName, now, "", Poll{}); err == nil {
		t.Fatal("invalid type encoded")
	}
	if _, _, err := Encode(TypePoll, "", ServerName, now, "", []int{1}); err == nil {
		t.Fatal("non-object body encoded")
	}
}

// M-PROTO-09: strict JSON.
func TestDecodeStrict(t *testing.T) {
	nonce := NewNonce()
	ok := `{"type":"poll","from":"a","to":"server","ts":"2026-12-11T09:30:00.123Z","nonce":"` + nonce + `","reply_to":"","body":{}}`
	if _, err := Decode([]byte(ok)); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"unknown member":   strings.Replace(ok, `"body"`, `"extra":1,"body"`, 1),
		"duplicate member": strings.Replace(ok, `"body":{}`, `"body":{},"body":{}`, 1),
		"trailing data":    ok + ` {}`,
		"trailing garbage": ok + `x`,
		"two values":       ok + ok,
		"upper-case name":  strings.Replace(ok, `"type"`, `"Type"`, 1),
		"invalid utf-8":    strings.Replace(ok, `"from":"a"`, "\"from\":\"\xff\"", 1),
		"ts without ms":    strings.Replace(ok, "09:30:00.123Z", "09:30:00Z", 1),
		"ts with offset":   strings.Replace(ok, "09:30:00.123Z", "09:30:00.123+00:00", 1),
		"ts lower z":       strings.Replace(ok, "09:30:00.123Z", "09:30:00.123z", 1),
		"short nonce":      strings.Replace(ok, nonce, nonce[:21], 1),
		"padded nonce":     strings.Replace(ok, nonce, nonce+"==", 1),
		"bad reply_to":     strings.Replace(ok, `"reply_to":""`, `"reply_to":"x"`, 1),
		"body array":       strings.Replace(ok, `"body":{}`, `"body":[]`, 1),
		"body string":      strings.Replace(ok, `"body":{}`, `"body":"{}"`, 1),
		"type upper":       strings.Replace(ok, `"type":"poll"`, `"type":"POLL"`, 1),
		"empty to":         strings.Replace(ok, `"to":"server"`, `"to":""`, 1),
		"not an object":    `[]`,
		"empty":            ``,
	}
	for name, s := range cases {
		if _, err := Decode([]byte(s)); !errors.Is(err, ErrPayload) {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
	m, _ := Decode([]byte(strings.Replace(ok, `"body":{}`, `"body":{"version":"1","unknown":true}`, 1)))
	var p Poll
	if err := m.DecodeBody(&p); !errors.Is(err, ErrPayload) {
		t.Fatal("unknown member in the body accepted")
	}
	m, _ = Decode([]byte(strings.Replace(ok, `"body":{}`, `"body":{"state":{"epoch":"","seq":-1}}`, 1)))
	if err := m.DecodeBody(&p); !errors.Is(err, ErrPayload) {
		t.Fatal("negative seq accepted")
	}
}

func TestBodyChecks(t *testing.T) {
	good := State{Mode: StateFull, Epoch: NewEpoch(), Seq: 1, Collected: FormatTime(time.Now()), Objects: &StateObjects{Host: &Host{Name: "nas"}}}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	bad := []State{
		{Mode: StateFull, Epoch: "x", Seq: 1, Collected: good.Collected, Objects: good.Objects},
		{Mode: StateFull, Epoch: good.Epoch, Seq: 0, Collected: good.Collected, Objects: good.Objects},
		{Mode: StateFull, Epoch: good.Epoch, Seq: 1, Collected: "now", Objects: good.Objects},
		{Mode: StateFull, Epoch: good.Epoch, Seq: 1, Collected: good.Collected},
		{Mode: StateFull, Epoch: good.Epoch, Seq: 2, BaseSeq: 1, Collected: good.Collected, Objects: good.Objects},
		{Mode: StateDelta, Epoch: good.Epoch, Seq: 2, BaseSeq: 2, Collected: good.Collected, Upsert: good.Objects},
		{Mode: StateDelta, Epoch: good.Epoch, Seq: 2, Collected: good.Collected, Upsert: good.Objects},
		{Mode: StateDelta, Epoch: good.Epoch, Seq: 2, BaseSeq: 1, Collected: good.Collected, Objects: good.Objects},
		{Mode: "other", Epoch: good.Epoch, Seq: 1, Collected: good.Collected, Objects: good.Objects},
		{Mode: StateFull, Epoch: good.Epoch, Seq: 1, Collected: good.Collected, Objects: &StateObjects{Host: &Host{Name: "a\x00b"}}},
		{Mode: StateFull, Epoch: good.Epoch, Seq: 1, Collected: good.Collected, Objects: &StateObjects{Host: &Host{Name: strings.Repeat("a", 257)}}},
		{Mode: StateFull, Epoch: good.Epoch, Seq: 1, Collected: good.Collected, Objects: &StateObjects{Host: &Host{CPUs: -1}}},
	}
	for i, s := range bad {
		if err := s.Check(); !errors.Is(err, ErrPayload) {
			t.Errorf("state %d accepted", i)
		}
	}
	p := Poll{Platform: "linux/arm/v7", ServerURL: "https://a\u200bb"}
	if err := p.Check(); !errors.Is(err, ErrPayload) {
		t.Fatal("invisible character accepted")
	}
	// The time of the last read that found the state unchanged: in the form of the protocol,
	// and only with the state it is about.
	for read, ok := range map[string]bool{good.Collected: true, "2026-12-22T15:00:00Z": false, "yesterday": false} {
		p := Poll{State: StateRef{Epoch: good.Epoch, Seq: 1, Read: read}}
		if err := p.Check(); (err == nil) != ok {
			t.Errorf("read %q: %v", read, err)
		}
	}
	if err := (&Poll{State: StateRef{Read: good.Collected}}).Check(); !errors.Is(err, ErrPayload) {
		t.Error("read without a state accepted")
	}
	if !ValidPlatform("linux/arm/v7") || !ValidPlatform("linux/amd64") || ValidPlatform("Linux/amd64") || ValidPlatform("linux") {
		t.Fatal("ValidPlatform")
	}
	if !Compressible(TypeState) || !Compressible(TypeMetrics) || Compressible(TypePoll) || Compressible(TypeEnroll) {
		t.Fatal("Compressible")
	}
}

func TestInviteToken(t *testing.T) {
	fp := mustKey(t, 1).Public().Fingerprint()
	tok := NewInviteToken(fp)
	s := tok.String()
	if len(s) != InviteTokenSize || InviteTokenSize < 130 || InviteTokenSize > 150 {
		t.Fatalf("token of %d characters", len(s))
	}
	got, err := ParseInviteToken(s)
	if err != nil || got.String() != s || got.Fingerprint != fp || got.Hash() != tok.Hash() || !ValidInviteID(got.ID) {
		t.Fatal("round trip")
	}
	if NewInviteToken(fp).String() == s {
		t.Fatal("tokens repeat")
	}
	for _, bad := range []string{
		"", s[:len(s)-1], s + "A", "rdi2" + s[4:], strings.Replace(s, ".", ":", 1),
		strings.ToUpper(s[:4]) + s[4:], s[:10] + "+" + s[11:], strings.Replace(s, ".", "..", 1)[:len(s)],
	} {
		if _, err := ParseInviteToken(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if ValidInviteID("") || ValidInviteID("abc") {
		t.Fatal("ValidInviteID")
	}
}

// M-PROTO-01: the seed never appears in a message.
func TestSeedNotInMessage(t *testing.T) {
	seed := bytes.Repeat([]byte{0x5a}, SeedSize)
	a, _ := NewPrivateKey(seed)
	b := mustKey(t, 2)
	payload, _, _ := Encode(TypeEnroll, "", ServerName, time.Now(), "", Enroll{PublicKey: a.Public().String()})
	env, _ := Seal(a, b.Public(), 0, payload)
	o, _ := Open(b, env)
	for _, hay := range [][]byte{env, payload, o.sigM, o.sigE, []byte(a.Public().String())} {
		if bytes.Contains(hay, seed) || bytes.Contains(hay, []byte(b64.EncodeToString(seed))) {
			t.Fatal("seed found in a message")
		}
	}
}

func FuzzOpen(f *testing.F) {
	a, b := mustKey(f, 1), mustKey(f, 2)
	env, _ := Seal(a, b.Public(), 0, []byte(`{}`))
	f.Add(env)
	f.Add([]byte{Version})
	f.Fuzz(func(t *testing.T, msg []byte) {
		o, err := Open(b, msg)
		if err != nil {
			return
		}
		// Only the sealed payload can verify. The seed is compared by content, not with env:
		// each fuzz worker seals its own env.
		ok := o.Verify(a.Public()) == nil
		p, err := o.Payload(1 << 10)
		if ok && (err != nil || string(p) != `{}`) {
			t.Fatal("a changed envelope verified")
		}
	})
}

func FuzzDecode(f *testing.F) {
	p, _, _ := Encode(TypePoll, "a", ServerName, time.Now(), "", Poll{})
	f.Add(p)
	f.Add([]byte(`{"type":"state","from":"a","to":"server","ts":"2026-12-11T09:30:00.123Z","nonce":"AAAAAAAAAAAAAAAAAAAAAA","reply_to":"","body":{"mode":"full"}}`))
	f.Fuzz(func(t *testing.T, payload []byte) {
		m, err := Decode(payload)
		if err != nil {
			return
		}
		for _, v := range []interface{ Check() error }{&Poll{}, &State{}, &Enroll{}} {
			if m.DecodeBody(v) == nil {
				_ = v.Check()
			}
		}
	})
}

func FuzzParsePublicKey(f *testing.F) {
	f.Add(mustKey(f, 1).Public().String())
	f.Add(KeyPrefix)
	f.Fuzz(func(t *testing.T, s string) {
		pk, err := ParsePublicKey(s)
		if err == nil && pk.String() != s {
			t.Fatalf("accepted a second spelling of a key")
		}
	})
}

func FuzzInviteToken(f *testing.F) {
	f.Add(NewInviteToken(mustKey(f, 1).Public().Fingerprint()).String())
	f.Fuzz(func(t *testing.T, s string) {
		tok, err := ParseInviteToken(s)
		if err == nil && tok.String() != s {
			t.Fatalf("accepted a second spelling of a token")
		}
	})
}

func FuzzDecompress(f *testing.F) {
	f.Add(Compress([]byte(`{"a":1}`)))
	f.Fuzz(func(t *testing.T, data []byte) {
		out, err := Decompress(data, 1<<16)
		if err == nil && len(out) > 1<<16 {
			t.Fatal("limit exceeded")
		}
	})
}
