package yamlx

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// laughs builds the classic "billion laughs" document: each level refers nine times to
// the previous one.
func laughs(levels int) []byte {
	var b strings.Builder
	b.WriteString("l0: &l0 [lol, lol, lol, lol, lol, lol, lol, lol, lol]\n")
	for i := 1; i <= levels; i++ {
		fmt.Fprintf(&b, "l%d: &l%d [", i, i)
		for j := range 9 {
			if j > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "*l%d", i-1)
		}
		b.WriteString("]\n")
	}
	return []byte(b.String())
}

func TestBillionLaughs(t *testing.T) {
	start := time.Now()
	var out any
	err := Decode(laughs(9), &out, Default)
	if err == nil {
		t.Fatal("billion laughs accepted")
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
	// A few aliases are fine.
	if err := Decode(laughs(2), &out, Default); err != nil {
		t.Errorf("small alias document refused: %v", err)
	}
}

func TestLimits(t *testing.T) {
	small := Limits{MaxBytes: 100, MaxDepth: 3, MaxNodes: 20}
	cases := map[string]string{
		"size":  "a: " + strings.Repeat("x", 100),
		"depth": "a: {b: {c: {d: 1}}}",
		"nodes": "[1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20]",
		"alias": "a: &a [1, 2, 3, 4, 5]\nb: [*a, *a, *a]",
	}
	for name, doc := range cases {
		if _, err := Parse([]byte(doc), small); !errors.Is(err, ErrLimit) {
			t.Errorf("%s: err = %v, want ErrLimit", name, err)
		}
	}
	if _, err := Parse([]byte("a: {b: {c: 1}}"), small); err != nil {
		t.Errorf("within limits: %v", err)
	}
}

func TestDeepNesting(t *testing.T) {
	doc := strings.Repeat("[", 10000) + strings.Repeat("]", 10000)
	if _, err := Parse([]byte(doc), Default); err == nil {
		t.Fatal("deep nesting accepted")
	}
}

func TestSingleDocument(t *testing.T) {
	if _, err := Parse([]byte("a: 1\n---\nb: 2\n"), Default); err == nil {
		t.Error("two documents accepted")
	}
	if _, err := Parse([]byte(""), Default); err == nil {
		t.Error("empty input accepted")
	}
}

func TestDuplicateKeys(t *testing.T) {
	if _, err := Parse([]byte("a: 1\na: 2\n"), Default); err == nil {
		t.Error("duplicate key accepted")
	}
}

func TestKnownFields(t *testing.T) {
	var v struct {
		Name string `yaml:"name"`
	}
	if err := Decode([]byte("name: x\n"), &v, Default); err != nil || v.Name != "x" {
		t.Fatalf("decode: %v %+v", err, v)
	}
	if err := Decode([]byte("name: x\nnmae: y\n"), &v, Default); err == nil {
		t.Error("unknown field accepted")
	}
}

func FuzzParse(f *testing.F) {
	f.Add(laughs(3))
	f.Add([]byte("a: &a {b: *a}"))
	f.Add([]byte("services:\n  web:\n    image: nginx\n"))
	f.Add([]byte("<<: *x"))
	small := Limits{MaxBytes: 4096, MaxDepth: 16, MaxNodes: 500}
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, err := Parse(data, small); err != nil {
			return
		}
		// Whatever passed the limits must decode without panic.
		var out any
		_ = Decode(data, &out, small)
	})
}
