package auth

import (
	"math"
	"net/netip"
	"sync"
	"time"
)

// Limits against password guessing (prompt 5.2, threat model M-AUTH-04, D-43). They count
// login and reconfirmation attempts together.
const (
	delayAfter   = 5                // failures per client before the growing delay starts
	lockAfter    = 10               // failures per client that lock it
	lockDuration = 15 * time.Minute // length of a lock
	forgetAfter  = 15 * time.Minute // a client without failures for this long starts again at zero
	maxDelay     = 5 * time.Minute  // the growing delay never exceeds this

	globalPerMinute = 60 // D-43: at most 60 attempts a minute across all clients …
	globalBurst     = 30 // … with a burst of 30

	maxClients = 100_000 // memory bound of the per-client table
)

// Decision is the answer of the limiter to an attempt.
type Decision struct {
	Allowed    bool
	RetryAfter time.Duration // when not allowed
	Global     bool          // refused by the global limit, not by the client's own
}

type client struct {
	failures    int
	lastFailure time.Time
	notBefore   time.Time // no attempt before this time (delay or lock)
}

// Limiter keeps the counters in memory (architecture 6.4). A restart forgets them; the
// global rate still bounds what an attacker gains by restarts they cannot cause anyway.
type Limiter struct {
	mu      sync.Mutex
	now     func() time.Time
	clients map[netip.Prefix]*client
	tokens  float64
	updated time.Time
}

// NewLimiter returns an empty limiter.
func NewLimiter() *Limiter {
	return &Limiter{now: time.Now, clients: map[netip.Prefix]*client{}, tokens: globalBurst}
}

// key groups addresses: one IPv4 address, or one IPv6 /64, which a single attacker
// usually has in full.
func key(a netip.Addr) netip.Prefix {
	a = a.Unmap().WithZone("")
	if a.Is4() {
		return netip.PrefixFrom(a, 32)
	}
	p, _ := a.Prefix(64)
	return p
}

// Allow decides whether an attempt from addr may be checked now. An allowed attempt takes
// one token of the global rate.
func (l *Limiter) Allow(addr netip.Addr) Decision {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if c := l.clients[key(addr)]; c != nil {
		l.expire(key(addr), c, now)
		if now.Before(c.notBefore) {
			return Decision{RetryAfter: c.notBefore.Sub(now)}
		}
	}
	l.refill(now)
	if l.tokens < 1 {
		wait := time.Duration((1 - l.tokens) / globalPerMinute * float64(time.Minute))
		return Decision{RetryAfter: max(wait, time.Second), Global: true}
	}
	l.tokens--
	return Decision{Allowed: true}
}

func (l *Limiter) refill(now time.Time) {
	if !l.updated.IsZero() {
		l.tokens += now.Sub(l.updated).Minutes() * globalPerMinute
		l.tokens = math.Min(l.tokens, globalBurst)
	}
	l.updated = now
}

// expire forgets a client whose last failure is long enough ago and whose lock has ended.
func (l *Limiter) expire(k netip.Prefix, c *client, now time.Time) {
	if now.Sub(c.lastFailure) >= forgetAfter && !now.Before(c.notBefore) {
		delete(l.clients, k)
		*c = client{}
	}
}

// Failure records a failed attempt from addr. It reports whether this failure locked the
// client, so that the caller can record the lock.
func (l *Limiter) Failure(addr netip.Addr) (locked bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	k := key(addr)
	c := l.clients[k]
	if c == nil {
		if len(l.clients) >= maxClients {
			l.evict(now)
		}
		c = &client{}
		l.clients[k] = c
	}
	c.failures++
	c.lastFailure = now
	switch {
	case c.failures >= lockAfter:
		// The lock ends together with forgetAfter, so the client then starts at zero.
		c.notBefore = now.Add(lockDuration)
		return true
	case c.failures >= delayAfter:
		// 1, 2, 4, 8 … seconds after the 5th, 6th, 7th, 8th … failure.
		d := time.Second << (c.failures - delayAfter)
		c.notBefore = now.Add(min(d, maxDelay))
	}
	return false
}

// Success forgets the failures of addr.
func (l *Limiter) Success(addr netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.clients, key(addr))
}

// evict makes room: first clients that would be forgotten anyway, then the oldest.
func (l *Limiter) evict(now time.Time) {
	var oldest netip.Prefix
	var oldestAt time.Time
	for k, c := range l.clients {
		if now.Sub(c.lastFailure) >= forgetAfter && !now.Before(c.notBefore) {
			delete(l.clients, k)
			continue
		}
		if oldestAt.IsZero() || c.lastFailure.Before(oldestAt) {
			oldest, oldestAt = k, c.lastFailure
		}
	}
	if len(l.clients) >= maxClients {
		delete(l.clients, oldest)
	}
}
