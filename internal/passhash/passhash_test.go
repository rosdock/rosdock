package passhash

import (
	"encoding/base64"
	"strings"
	"testing"
)

var (
	salt16 = base64.RawStdEncoding.EncodeToString([]byte("0123456789abcdef"))
	key32  = base64.RawStdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
)

func argon(params string) string {
	return "$argon2id$v=19$" + params + "$" + salt16 + "$" + key32
}

func TestParseArgon2id(t *testing.T) {
	h, err := Parse(argon("m=65536,t=3,p=4"))
	if err != nil {
		t.Fatal(err)
	}
	if h.Algorithm != Argon2id || h.MemoryKiB != 65536 || h.Passes != 3 || h.Threads != 4 ||
		string(h.Salt) != "0123456789abcdef" || len(h.Key) != 32 {
		t.Errorf("parsed %+v", h)
	}
	// The OWASP minimum and a pair with more memory and one pass are accepted.
	for _, p := range []string{"m=19456,t=2,p=1", "m=47104,t=1,p=1"} {
		if _, err := Parse(argon(p)); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestParseBcrypt(t *testing.T) {
	const good = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	h, err := Parse(good)
	if err != nil {
		t.Fatal(err)
	}
	if h.Algorithm != Bcrypt || h.Cost != 10 {
		t.Errorf("parsed %+v", h)
	}
	for _, prefix := range []string{"$2b$", "$2y$"} {
		if _, err := Parse(prefix + good[4:]); err != nil {
			t.Errorf("%s: %v", prefix, err)
		}
	}
}

func TestParseRefused(t *testing.T) {
	const bc = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	cases := map[string]string{
		"empty":             "",
		"plain password":    "correct horse battery staple",
		"argon2i":           "$argon2i$v=19$m=65536,t=3,p=4$" + salt16 + "$" + key32,
		"argon2d":           "$argon2d$v=19$m=65536,t=3,p=4$" + salt16 + "$" + key32,
		"version 16":        "$argon2id$v=16$m=65536,t=3,p=4$" + salt16 + "$" + key32,
		"missing part":      "$argon2id$v=19$m=65536,t=3,p=4$" + salt16,
		"extra part":        argon("m=65536,t=3,p=4") + "$x",
		"order":             argon("t=3,m=65536,p=4"),
		"leading zero":      argon("m=065536,t=3,p=4"),
		"sign":              argon("m=+65536,t=3,p=4"),
		"memory too low":    argon("m=8192,t=4,p=1"),
		"too weak":          argon("m=19456,t=1,p=1"),
		"memory too high":   argon("m=2097152,t=1,p=1"),
		"passes zero":       argon("m=65536,t=0,p=1"),
		"passes too high":   argon("m=65536,t=17,p=1"),
		"threads zero":      argon("m=65536,t=3,p=0"),
		"threads too high":  argon("m=65536,t=3,p=17"),
		"threads overflow":  argon("m=65536,t=3,p=4294967297"),
		"short salt":        "$argon2id$v=19$m=65536,t=3,p=4$" + base64.RawStdEncoding.EncodeToString([]byte("short")) + "$" + key32,
		"short key":         "$argon2id$v=19$m=65536,t=3,p=4$" + salt16 + "$" + base64.RawStdEncoding.EncodeToString([]byte("short")),
		"padded salt":       "$argon2id$v=19$m=65536,t=3,p=4$" + salt16 + "==$" + key32,
		"bad base64":        "$argon2id$v=19$m=65536,t=3,p=4$!!!!!!!!!!!!!!!!!!!!!!$" + key32,
		"bcrypt cost low":   "$2a$09$" + bc[7:],
		"bcrypt cost high":  "$2a$17$" + bc[7:],
		"bcrypt cost text":  "$2a$1x$" + bc[7:],
		"bcrypt cost sign":  "$2a$+9$" + bc[7:],
		"bcrypt short":      bc[:59],
		"bcrypt long":       bc + "x",
		"bcrypt alphabet":   bc[:59] + "!",
		"bcrypt 2x variant": "$2x$" + bc[4:],
	}
	for name, s := range cases {
		_, err := Parse(s)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if s != "" && strings.Contains(err.Error(), s) {
			t.Errorf("%s: error contains the hash", name)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(argon("m=65536,t=3,p=4"))
	f.Add("$2b$12$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy")
	f.Fuzz(func(t *testing.T, s string) {
		h, err := Parse(s)
		if err != nil {
			return
		}
		switch h.Algorithm {
		case Argon2id:
			if h.MemoryKiB < MinMemoryKiB || h.MemoryKiB > MaxMemoryKiB || h.Passes < 1 || h.Passes > MaxPasses ||
				h.Threads < 1 || h.Threads > MaxThreads || len(h.Salt) < MinSaltBytes || len(h.Key) < MinKeyBytes {
				t.Fatalf("accepted out-of-range parameters: %+v", h)
			}
		case Bcrypt:
			if h.Cost < MinBcryptCost || h.Cost > MaxBcryptCost || len(s) != 60 {
				t.Fatalf("accepted invalid bcrypt: %+v", h)
			}
		default:
			t.Fatalf("unknown algorithm %d", h.Algorithm)
		}
	})
}
