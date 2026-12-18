package export

import (
	"crypto/rand"
	"math/big"
)

// Rand draws the random numbers of an export: the order of the pseudonyms and the networks of
// the addresses. Outside the tests it is Random; a test may pass a generator with a fixed seed
// (*math/rand/v2.Rand has the method).
type Rand interface {
	// IntN returns a number in [0, n); n > 0.
	IntN(n int) int
}

// Random returns the generator of an export. Its numbers come from crypto/rand, so neither the
// pseudonyms nor the networks of an export can be foretold, and two exports cannot be joined
// (D-140).
func Random() Rand { return cryptoRand{} }

type cryptoRand struct{}

func (cryptoRand) IntN(n int) int {
	if n <= 0 {
		panic("export: IntN with n <= 0")
	}
	// rand.Int draws evenly from [0, n), so the result fits in an int.
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic("export: crypto/rand failed: " + err.Error()) // cannot happen (crypto/rand)
	}
	return int(v.Int64())
}

// perm returns the numbers 0 … n-1 in random order (Fisher–Yates).
func perm(r Rand, n int) []int {
	p := make([]int, n)
	for i := range p {
		j := r.IntN(i + 1)
		p[i] = p[j]
		p[j] = i
	}
	return p
}
