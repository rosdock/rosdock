package dnsq

import (
	"os"
	"testing"
	"time"
)

// TestMain gives a question more time than a real one has: with -race on a slow runner the
// first TLS handshake alone took longer than five seconds. Tests that wait for the time to run
// out set a shorter one in their context.
func TestMain(m *testing.M) {
	queryTimeout = 30 * time.Second
	os.Exit(m.Run())
}
