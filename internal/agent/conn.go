package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rosdock/rosdock/internal/netx"
	"github.com/rosdock/rosdock/internal/protocol"
	"github.com/rosdock/rosdock/internal/version"
)

// Errors of a request to the server.
var (
	ErrUnauthorized = errors.New("the server does not accept this agent's key") // revoked, replaced or unknown
	ErrUnreachable  = errors.New("no server address works")
	ErrAnswer       = errors.New("the answer of the server was refused") // not signed with the pinned key, or not for this request
)

// RemoteError is a sealed error from the server.
type RemoteError struct {
	Status int
	Code   string
	Params map[string]string
}

func (e *RemoteError) Error() string {
	return fmt.Sprintf("the server refused the message: %s (HTTP %d)", e.Code, e.Status)
}

// RateLimited is a refusal because the agent sent too much; RetryAfter says when to try.
type RateLimited struct {
	RetryAfter time.Duration
}

func (e *RateLimited) Error() string {
	return "the server asks to wait " + e.RetryAfter.String()
}

// maxRetryAfter bounds what a 429 may ask: the header of a 429 without a message is not
// authenticated, and a huge value would stop the agent for good.
const maxRetryAfter = time.Hour

// rateLimited is the refusal for a 429 that asks to wait secs seconds: at least one, at
// most maxRetryAfter.
func rateLimited(secs string) *RateLimited {
	n, _ := strconv.Atoi(secs)
	return &RateLimited{RetryAfter: time.Duration(min(max(n, 1), int(maxRetryAfter/time.Second))) * time.Second}
}

// conn talks to the server under its list of addresses (architecture 5.15). It recognises
// the server only by its pinned key, never by address or certificate (M-PROTO-14).
type conn struct {
	urls   []string
	client *http.Client
	own    *protocol.PrivateKey
	log    *slog.Logger
	now    func() time.Time

	mu        sync.Mutex
	server    *protocol.PublicKey // pinned
	name      string              // empty until enrolled; answers are then addressed to the key ID
	cur       int                 // address in use
	switched  time.Time           // when the agent moved to a fallback address
	triedBack time.Time
}

type connOptions struct {
	URLs         []string
	CAPEM        []byte
	InsecureHTTP bool
	InsecureTLS  bool
	Own          *protocol.PrivateKey
	Log          *slog.Logger
	Now          func() time.Time
}

func newConn(o connOptions) (*conn, error) {
	var hosts []string
	for _, raw := range o.URLs {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("invalid server address %q", raw)
		}
		hosts = append(hosts, strings.ToLower(u.Host))
	}
	schemes := []string{"https"}
	if o.InsecureHTTP {
		schemes = append(schemes, "http")
	}
	c, err := netx.NewClient(netx.Policy{
		Name: "server", Schemes: schemes, Hosts: hosts, Proxy: true,
		// The longest poll the server can ask for, plus the margin of architecture 5.15.
		Timeout:       300*time.Second + protocol.ClientTimeoutExtra,
		ExtraRootsPEM: o.CAPEM, InsecureTLS: o.InsecureTLS,
	})
	if err != nil {
		return nil, err
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	return &conn{urls: o.URLs, client: c, own: o.Own, log: o.Log, now: now}, nil
}

func (c *conn) setIdentity(server *protocol.PublicKey, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.server, c.name = server, name
}

// inUse returns the address the agent uses now.
func (c *conn) inUse() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.urls[c.cur]
}

// order returns the addresses to try, starting with the one in use; on a fallback address,
// every 5 minutes the earlier ones first (architecture 5.15).
func (c *conn) order() []int {
	c.mu.Lock()
	defer c.mu.Unlock()
	start := c.cur
	if c.cur > 0 && c.now().Sub(c.triedBack) >= protocol.RetryPreferredAfter {
		c.triedBack = c.now()
		start = 0
	}
	var out []int
	for i := start; i < len(c.urls); i++ {
		out = append(out, i)
	}
	return out
}

func (c *conn) use(i int) {
	c.mu.Lock()
	prev := c.cur
	c.cur = i
	if i > 0 && prev != i {
		c.switched, c.triedBack = c.now(), c.now()
	}
	url := c.urls[i]
	c.mu.Unlock()
	if prev != i {
		c.log.Info("the agent uses another server address", "address", url)
	}
}

// failover reports whether an error means: try the next address (connection, TLS, timeout,
// or a proxy that cannot reach the server).
func failover(status int, err error) bool {
	if err != nil {
		return true
	}
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

// fetchServerKey gets the server's key string from every address in turn and accepts the
// first whose SHA-384 equals fp, the fingerprint in the invite (architecture 5.6). A key that
// does not match is never used, wherever it comes from.
func (c *conn) fetchServerKey(ctx context.Context, fp protocol.Fingerprint) (*protocol.PublicKey, error) {
	for i, base := range c.urls {
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		req, err := http.NewRequestWithContext(rctx, http.MethodGet, base+"/agent/v1/server-key", nil)
		if err != nil {
			cancel()
			continue
		}
		resp, err := c.client.Do(req)
		if err != nil {
			cancel()
			c.log.Warn("the server address cannot be reached", "address", base, "err", err)
			continue
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, protocol.MaxServerKeyResponse+1))
		_ = resp.Body.Close()
		cancel()
		if err != nil || resp.StatusCode != http.StatusOK || len(b) > protocol.MaxServerKeyResponse {
			c.log.Warn("the server address gave no key", "address", base, "status", resp.StatusCode)
			continue
		}
		pk, err := protocol.ParsePublicKey(strings.TrimSpace(string(b)))
		if err != nil {
			c.log.Error("the server address gave something that is not a rosdock key; it is not used", "address", base)
			continue
		}
		if pk.Fingerprint() != fp {
			c.log.Error("the key at this server address does not match the fingerprint of the invite; it is not used. Check the address and the invite",
				"address", base, "fingerprint", pk.Fingerprint().String())
			continue
		}
		c.use(i)
		return pk, nil
	}
	return nil, ErrUnreachable
}

// exchange sends one message and returns the server's answer of type typ+".ok". Every
// answer is checked: opened with the own key, both signatures of the pinned server key,
// from the server, to this agent, in time, for exactly this request (architecture 5.4).
func (c *conn) exchange(ctx context.Context, path, typ string, body any, gzip bool, timeout time.Duration, out any) error {
	return c.exchangeAs(ctx, path, typ, body, gzip, timeout, typ+".ok", protocol.MaxPollResponse, out)
}

// exchangeAs is exchange for an answer of type answer and of at most maxAnswer bytes on the
// wire, such as job.payload to job.payload.request.
func (c *conn) exchangeAs(ctx context.Context, path, typ string, body any, gzip bool, timeout time.Duration, answer string, maxAnswer int, out any) error {
	c.mu.Lock()
	server, name := c.server, c.name
	c.mu.Unlock()
	if server == nil {
		return errors.New("no pinned server key")
	}
	to := name
	if to == "" {
		to = c.own.Public().ID().String()
	}
	for _, i := range c.order() {
		base := c.urls[i]
		payload, nonce, err := protocol.Encode(typ, name, protocol.ServerName, c.now(), "", body)
		if err != nil {
			return err
		}
		flags := byte(0)
		if gzip {
			payload, flags = protocol.Compress(payload), protocol.FlagGzip
		}
		env, err := protocol.Seal(c.own, server, flags, payload)
		if err != nil {
			return err
		}
		rctx, cancel := context.WithTimeout(ctx, timeout)
		req, err := http.NewRequestWithContext(rctx, http.MethodPost, base+path, bytes.NewReader(env))
		if err != nil {
			cancel()
			return err
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("User-Agent", "rosdock-agent/"+version.Version)
		resp, err := c.client.Do(req)
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.log.Warn("the server address cannot be reached; trying the next one", "address", base, "err", err)
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, int64(maxAnswer)+1))
		_ = resp.Body.Close()
		cancel()
		if failover(resp.StatusCode, rerr) {
			c.log.Warn("the server address does not answer properly; trying the next one", "address", base, "status", resp.StatusCode)
			continue
		}
		c.use(i)
		if len(raw) > maxAnswer {
			return ErrAnswer
		}
		if len(raw) == 0 {
			switch resp.StatusCode {
			case http.StatusUnauthorized:
				return ErrUnauthorized
			case http.StatusTooManyRequests:
				return rateLimited(resp.Header.Get("Retry-After"))
			}
			return fmt.Errorf("the server answered HTTP %d without a message", resp.StatusCode)
		}
		m, err := c.open(raw, server, to, nonce, maxAnswer)
		if err != nil {
			return err
		}
		if m.Type == protocol.TypeError {
			var e protocol.Error
			if err := m.DecodeBody(&e); err != nil {
				return ErrAnswer
			}
			if e.Code == protocol.CodeRateLimited {
				return rateLimited(e.Params["seconds"])
			}
			return &RemoteError{Status: resp.StatusCode, Code: e.Code, Params: e.Params}
		}
		if m.Type != answer || resp.StatusCode != http.StatusOK {
			return ErrAnswer
		}
		return m.DecodeBody(out)
	}
	return ErrUnreachable
}

// open checks an answer of the server.
func (c *conn) open(raw []byte, server *protocol.PublicKey, to, nonce string, maxPlain int) (*protocol.Message, error) {
	o, err := protocol.Open(c.own, raw)
	if err != nil {
		return nil, ErrAnswer
	}
	if o.KeyID != server.ID() || o.Verify(server) != nil {
		c.log.Error("an answer was not signed with the pinned server key; it is ignored. Someone between agent and server may be trying to interfere")
		return nil, ErrAnswer
	}
	plain, err := o.Payload(maxPlain)
	if err != nil {
		return nil, ErrAnswer
	}
	m, err := protocol.Decode(plain)
	if err != nil || m.From != protocol.ServerName || m.To != to || m.ReplyTo != nonce {
		return nil, ErrAnswer
	}
	if !m.InTime(c.now()) {
		c.log.Error("the clock of this host differs from the server's by more than 5 minutes; set up NTP", "skew", m.Skew(c.now()).Round(time.Second))
		return nil, ErrAnswer
	}
	return m, nil
}
