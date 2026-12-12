package agents

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/auth"
	"github.com/rosdock/rosdock/internal/server/store"
)

// inbound is a message that passed every check of architecture 5.4 up to step 11.
type inbound struct {
	agent *agent // nil for enroll
	key   *protocol.PublicKey
	msg   *protocol.Message
	ip    netip.Addr
}

// endpoint describes what one agent endpoint accepts.
type endpoint struct {
	maxBody  int64
	maxPlain int
	types    []string // allowed message types (step 11)
	enroll   bool     // the key comes from the body (step 4)
}

// receive runs the checks of architecture 5.4 in their order and stops at the first that
// fails; nothing has an effect before the handler runs (step 12). It writes the answer
// itself when it returns false.
func (r *Registry) receive(w http.ResponseWriter, req *http.Request, ep endpoint) (*inbound, bool) {
	now := r.o.Now()
	ip := auth.ClientAddr(req, r.o.Trusted)
	// A client that failed too often recently is turned away before any work (M-PROTO-15).
	if wait, ok := r.failures.blocked(ip, now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		w.WriteHeader(http.StatusTooManyRequests)
		return nil, false
	}
	// Step 1: size, through a limited reader.
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, ep.maxBody))
	if err != nil {
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		r.fail(req.Context(), ip, now, "a message from an agent could not be read")
		w.WriteHeader(status)
		return nil, false
	}
	// Steps 2 and 3: version, length, decryption with the server's key.
	o, err := protocol.Open(r.o.Key, body)
	if err != nil {
		r.fail(req.Context(), ip, now, "a message that is not for this server or is damaged was refused")
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	// Step 4: the key. For enroll it is in the body, which is read before the signatures
	// only to find that key; nothing else of it is used before step 5.
	var key *protocol.PublicKey
	var a *agent
	var msg *protocol.Message
	if ep.enroll {
		plain, err := o.Payload(ep.maxPlain)
		if err == nil {
			msg, err = protocol.Decode(plain)
		}
		var e protocol.Enroll
		if err == nil && msg.Type == protocol.TypeEnroll && msg.DecodeBody(&e) == nil {
			key, _ = protocol.ParsePublicKey(e.PublicKey)
		}
		if key == nil || key.ID() != o.KeyID {
			r.fail(req.Context(), ip, now, "an enrollment without a valid key was refused")
			w.WriteHeader(http.StatusUnauthorized)
			return nil, false
		}
	} else {
		r.mu.Lock()
		a = r.byKey[o.KeyID]
		if a != nil {
			key = a.key
		}
		r.mu.Unlock()
		if a == nil {
			r.fail(req.Context(), ip, now, "a message with an unknown or revoked key was refused; a revoked agent needs a new invite")
			w.WriteHeader(http.StatusUnauthorized)
			return nil, false
		}
	}
	// Step 5: both signatures.
	if err := o.Verify(key); err != nil {
		r.fail(req.Context(), ip, now, "a message with a wrong signature was refused")
		name := ""
		if a != nil {
			name = a.name
		}
		r.throttled(req.Context(), audit.ProtocolSignatureBad, name, ip, audit.Warn)
		w.WriteHeader(http.StatusUnauthorized)
		return nil, false
	}
	in := &inbound{agent: a, key: key, ip: ip}
	// From here on the sender is known: answers are sealed to its key.
	// Steps 6 and 7: flags, decompression with a limit, strict JSON.
	if msg == nil {
		plain, err := o.Payload(ep.maxPlain)
		if err != nil {
			r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeBodyInvalid, nil)
			return nil, false
		}
		if msg, err = protocol.Decode(plain); err != nil {
			r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeBodyInvalid, nil)
			return nil, false
		}
	}
	in.msg = msg
	// The limit of the agent (M-PROTO-12), after decoding, so that the agent can tell the
	// answer belongs to its request.
	if a != nil {
		if wait, ok := r.allow(a, now); !ok {
			r.sealError(w, in, nil, http.StatusTooManyRequests, protocol.CodeRateLimited,
				map[string]string{"seconds": strconv.Itoa(int(wait.Seconds()) + 1)})
			return nil, false
		}
	}
	// Step 8: sender and recipient. Identity comes only from the key; a name that does not
	// match drops the whole message (prompt 5.3).
	wantFrom := ""
	if a != nil {
		wantFrom = a.name
	}
	if msg.From != wantFrom || msg.To != protocol.ServerName {
		r.senderMismatch(req.Context(), in, now)
		r.sealError(w, in, nil, http.StatusForbidden, protocol.CodeSenderMismatch, nil)
		return nil, false
	}
	// Step 9: time.
	if !msg.InTime(now) {
		r.clockSkew(req.Context(), in, msg.Skew(now))
		r.sealError(w, in, nil, http.StatusBadRequest, protocol.CodeClockSkew, map[string]string{"server_time": protocol.FormatTime(now)})
		return nil, false
	}
	// Step 10: nonce.
	if !r.nonces.add(o.KeyID, msg.Nonce, now) {
		name := ""
		if a != nil {
			name = a.name
		}
		r.throttled(req.Context(), audit.ProtocolReplay, name, ip, audit.Warn)
		r.sealError(w, in, nil, http.StatusConflict, protocol.CodeReplay, nil)
		return nil, false
	}
	// Step 11: type for this endpoint; compression only for types that may carry it.
	okType := false
	for _, t := range ep.types {
		okType = okType || msg.Type == t
	}
	if !okType || msg.ReplyTo != "" || (o.Compressed() && !protocol.Compressible(msg.Type)) {
		r.sealError(w, in, msg, http.StatusBadRequest, protocol.CodeType, nil)
		return nil, false
	}
	if a != nil {
		r.mu.Lock()
		r.contact(a, now)
		if a.clockSkew != 0 {
			a.clockSkew = 0
			go r.storeSkew(a.name, 0) // #nosec G118 -- outlives the request on purpose; storeSkew has its own timeout
		}
		r.mu.Unlock()
	}
	return in, true
}

// fail counts a failure of a client that is not yet known, and logs it (rate-limited by
// the logger, M-PROTO-15).
func (r *Registry) fail(ctx context.Context, ip netip.Addr, now time.Time, msg string) {
	if r.failures.add(ip, now) {
		r.throttled(ctx, audit.ProtocolRefused, "", ip, audit.Warn)
	}
	r.log.Warn(msg, "ip", ip.String())
}

// reply seals body as the answer typ to the message of in.
func (r *Registry) reply(w http.ResponseWriter, in *inbound, status int, typ string, body any) {
	// An agent that is not enrolled yet has no name: answers to it are addressed to its key
	// ID, which it checks instead (architecture 5.6).
	to := in.key.ID().String()
	if in.agent != nil {
		to = in.agent.name
	}
	replyTo := ""
	if in.msg != nil {
		replyTo = in.msg.Nonce
	}
	payload, _, err := protocol.Encode(typ, protocol.ServerName, to, r.o.Now(), replyTo, body)
	if err != nil {
		r.log.Error("cannot encode an answer to an agent; this is a bug in rosdock, please report it", "type", typ, "err", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	env, err := protocol.Seal(r.o.Key, in.key, 0, payload)
	if err != nil {
		r.log.Error("cannot seal an answer to an agent", "type", typ, "err", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(env)))
	w.WriteHeader(status)
	_, _ = w.Write(env) // #nosec G705 -- a sealed binary envelope as application/octet-stream, with nosniff
}

// sealError answers with a sealed error; msg may be nil before the payload is decoded.
func (r *Registry) sealError(w http.ResponseWriter, in *inbound, msg *protocol.Message, status int, code string, params map[string]string) {
	if msg != nil {
		in.msg = msg
	}
	r.reply(w, in, status, protocol.TypeError, protocol.Error{Code: code, Params: params})
}

// senderMismatch: a message claims another name than its key's. Nothing of it is stored;
// the event is an error in the audit log and a security warning at the agent (prompt 5.3).
func (r *Registry) senderMismatch(ctx context.Context, in *inbound, now time.Time) {
	name := ""
	if in.agent != nil {
		name = in.agent.name
	}
	r.log.Error("an agent sent a message in another name; it was dropped. Check the host of this agent", "agent", name, "claimed", in.msg.From)
	_ = r.o.Audit.Record(ctx, audit.Entry{Level: audit.Error, Code: audit.ProtocolSenderBad, Agent: name, Actor: audit.ActorBot, Result: audit.Rejected,
		Params: map[string]string{"claimed": clip(in.msg.From), "type": clip(in.msg.Type)}})
	if in.agent == nil {
		return
	}
	r.mu.Lock()
	in.agent.warningCode, in.agent.warningTime = audit.ProtocolSenderBad, now
	r.mu.Unlock()
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE agents SET warning_code = ?, warning_time = ? WHERE name = ?`, audit.ProtocolSenderBad, store.Time(now), name)
		return err
	}); err != nil {
		r.log.Error("cannot store a security warning; check the data directory", "agent", name, "err", err)
	}
	r.changed(name)
}

func clip(s string) string {
	if len(s) > 253 {
		return s[:253]
	}
	return s
}

// clockSkew records that an agent's clock is off by more than 5 minutes (prompt 8.1). A
// replayed old message can cause this too; the next valid message clears it.
func (r *Registry) clockSkew(ctx context.Context, in *inbound, skew time.Duration) {
	if in.agent == nil {
		return
	}
	r.mu.Lock()
	changed := in.agent.clockSkew == 0
	in.agent.clockSkew = skew
	name := in.agent.name
	r.mu.Unlock()
	r.log.Warn("the clock of an agent is off by more than 5 minutes; its messages are refused. Set up NTP on the host",
		"agent", name, "seconds", int(skew.Seconds()))
	if changed {
		r.storeSkew(name, skew)
		_ = r.o.Audit.Record(ctx, audit.Entry{Level: audit.Error, Code: audit.AgentClockSkew, Agent: name, Actor: audit.ActorBot, Result: audit.Rejected,
			Params: map[string]string{"seconds": strconv.Itoa(int(skew.Seconds()))}})
	}
}

func (r *Registry) storeSkew(name string, skew time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var v any
	if skew != 0 {
		v = skew.Milliseconds()
	}
	if err := r.o.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE agents SET clock_skew_ms = ? WHERE name = ?`, v, name)
		return err
	}); err != nil {
		r.log.Error("cannot store the clock skew of an agent", "agent", name, "err", err)
	}
	r.changed(name)
}

// throttled records an event at most once a minute per code, agent and address, with the
// number of occurrences since the last entry, so that a flood cannot fill the audit log.
func (r *Registry) throttled(ctx context.Context, code, agent string, ip netip.Addr, level audit.Level) {
	n, due := r.throttle.hit(code+"|"+agent+"|"+ip.String(), r.o.Now())
	if !due {
		return
	}
	params := map[string]string{"count": strconv.Itoa(n)}
	for _, p := range audit.Codes[code] {
		if p == "ip" {
			params["ip"] = ip.String()
		}
	}
	_ = r.o.Audit.Record(ctx, audit.Entry{Level: level, Code: code, Agent: agent, Actor: audit.ActorBot, Result: audit.Rejected, Params: params})
}

// nonceCache remembers the nonces of every sender for the window of architecture 5.4,
// step 10. It lives in memory; replays after a restart are harmless (architecture 5.4).
type nonceCache struct {
	mu      sync.Mutex
	senders map[protocol.KeyID]map[string]time.Time
	swept   time.Time
}

// maxNoncesPerSender bounds the memory of one sender; at 10 requests per second within the
// window an agent needs at most 6000.
const maxNoncesPerSender = 8192

func newNonceCache() *nonceCache {
	return &nonceCache{senders: map[protocol.KeyID]map[string]time.Time{}}
}

// add reports whether nonce is new for the sender, and remembers it.
func (c *nonceCache) add(sender protocol.KeyID, nonce string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now.Sub(c.swept) >= time.Minute || now.Before(c.swept) {
		c.sweep(now)
	}
	m := c.senders[sender]
	if m == nil {
		m = map[string]time.Time{}
		c.senders[sender] = m
	}
	if t, ok := m[nonce]; ok && now.Sub(t) < protocol.NonceWindow {
		return false
	}
	if len(m) >= maxNoncesPerSender {
		for n, t := range m {
			if now.Sub(t) >= protocol.NonceWindow {
				delete(m, n)
			}
		}
		if len(m) >= maxNoncesPerSender {
			return false // more than the rate limit allows: refuse rather than forget
		}
	}
	m[nonce] = now
	return true
}

// sweep drops nonces older than the window and senders without any, so that memory follows
// the requests of the last window: not every key that ever sent an enroll, and not up to
// maxNoncesPerSender for each of 1000 agents.
func (c *nonceCache) sweep(now time.Time) {
	c.swept = now
	for s, m := range c.senders {
		for n, t := range m {
			if now.Sub(t) >= protocol.NonceWindow {
				delete(m, n)
			}
		}
		if len(m) == 0 {
			delete(c.senders, s)
		}
	}
}

// forget drops the nonces of a sender, after its key was revoked.
func (c *nonceCache) forget(sender protocol.KeyID) {
	c.mu.Lock()
	delete(c.senders, sender)
	c.mu.Unlock()
}

// failureLimit turns away addresses with many failed messages, and everyone when failures
// come from everywhere (M-PROTO-15). It is generous: many agents may share one address
// behind carrier-grade NAT, and one of them failing must not lock out the others.
type failureLimit struct {
	mu     sync.Mutex
	perIP  map[netip.Prefix]*bucket
	global bucket
}

const (
	failPerIPRate    = 2.0   // failures a second per address …
	failPerIPBurst   = 120.0 // … with this burst
	failGlobalRate   = 50.0
	failGlobalBurst  = 2000.0
	maxFailureIPs    = 100_000
	agentRate        = protocol.AgentRequestsPerSecond
	agentBurst       = protocol.AgentRequestBurst
	throttleInterval = time.Minute
)

func newFailureLimit() *failureLimit {
	return &failureLimit{perIP: map[netip.Prefix]*bucket{}, global: bucket{tokens: failGlobalBurst}}
}

func ipKey(a netip.Addr) netip.Prefix {
	a = a.Unmap().WithZone("")
	if a.Is4() {
		return netip.PrefixFrom(a, 32)
	}
	p, _ := a.Prefix(64)
	return p
}

// blocked reports whether ip may send now, and if not, how long to wait.
func (f *failureLimit) blocked(ip netip.Addr, now time.Time) (time.Duration, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.global.peek(now, failGlobalRate, failGlobalBurst) {
		return time.Second, false
	}
	if b := f.perIP[ipKey(ip)]; b != nil && !b.peek(now, failPerIPRate, failPerIPBurst) {
		return time.Duration(float64(time.Second) / failPerIPRate), false
	}
	return 0, true
}

// add counts a failure; it reports whether the address is now over its limit.
func (f *failureLimit) add(ip netip.Addr, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.global.take(now, failGlobalRate, failGlobalBurst)
	k := ipKey(ip)
	b := f.perIP[k]
	if b == nil {
		if len(f.perIP) >= maxFailureIPs {
			for kk, bb := range f.perIP {
				if bb.full(now, failPerIPRate, failPerIPBurst) {
					delete(f.perIP, kk)
				}
			}
			if len(f.perIP) >= maxFailureIPs {
				return true
			}
		}
		b = &bucket{tokens: failPerIPBurst}
		f.perIP[k] = b
	}
	return !b.take(now, failPerIPRate, failPerIPBurst)
}

// bucket is a token bucket.
type bucket struct {
	tokens  float64
	updated time.Time
}

func (b *bucket) refill(now time.Time, rate, burst float64) {
	// A clock that goes back (NTP) adds nothing and takes nothing.
	if !b.updated.IsZero() && now.After(b.updated) {
		b.tokens += now.Sub(b.updated).Seconds() * rate
		if b.tokens > burst {
			b.tokens = burst
		}
	}
	b.updated = now
}

// take takes one token; it reports whether one was there.
func (b *bucket) take(now time.Time, rate, burst float64) bool {
	b.refill(now, rate, burst)
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (b *bucket) peek(now time.Time, rate, burst float64) bool {
	b.refill(now, rate, burst)
	return b.tokens >= 1
}

func (b *bucket) full(now time.Time, rate, burst float64) bool {
	b.refill(now, rate, burst)
	return b.tokens >= burst
}

// allow applies the limit of one agent (architecture 5.16, M-PROTO-12): the server checks
// it whatever the agent does.
func (r *Registry) allow(a *agent, now time.Time) (time.Duration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a.bucket.updated.IsZero() {
		a.bucket.tokens = agentBurst
	}
	if a.bucket.take(now, agentRate, agentBurst) {
		return 0, true
	}
	return time.Duration(float64(time.Second) / agentRate), false
}

// throttle counts events per key and says when one is due for the audit log.
type throttle struct {
	mu   sync.Mutex
	keys map[string]*throttleEntry
}

type throttleEntry struct {
	count int
	last  time.Time
}

func newThrottle() *throttle {
	return &throttle{keys: map[string]*throttleEntry{}}
}

func (t *throttle) hit(key string, now time.Time) (int, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.keys) > 10_000 {
		for k, e := range t.keys {
			if now.Sub(e.last) >= throttleInterval {
				delete(t.keys, k)
			}
		}
	}
	e := t.keys[key]
	if e == nil {
		t.keys[key] = &throttleEntry{last: now}
		return 1, true
	}
	e.count++
	if now.Sub(e.last) < throttleInterval {
		return 0, false
	}
	n := e.count
	e.count, e.last = 0, now
	return n, true
}
