// Package dnsq asks a DNS server about a name: by UDP and TCP, over TLS or over HTTPS
// (architecture D-162). The check of the server (dnscheck) and the lookups of an agent (D-171)
// use it. It asks; it never changes a record.
package dnsq

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/rosdock/rosdock/internal/netx"
)

// queryTimeout bounds one question (D-162). A variable only for the tests, which give it more
// time: with -race on a slow machine one TLS handshake can take longer.
var queryTimeout = 5 * time.Second

// Bounds of one question (D-162).
const (
	maxAnswer  = 64 << 10 // bytes of an answer
	MaxAddrs   = 20       // addresses kept of an answer
	maxCNAMEs  = 10       // names kept of a chain
	maxReach   = 20       // names of a chain past them, compared with a target; resolvers stop sooner
	udpSize    = 1232     // offered with EDNS(0), as DNS flag day 2020 advises
	maxClients = 16       // clients of DoH kept, one for each host
	dnsMessage = "application/dns-message"
)

// Codes of an answer that is no answer to the question, fixed words without anything the other
// side sent (D-162).
const (
	CodeTimeout     = "timeout"     // no answer within 5 seconds
	CodeUnreachable = "unreachable" // the DNS server cannot be reached
	CodeRefused     = "refused"     // it refuses to answer
	CodeServFail    = "servfail"    // it cannot answer now
	CodeBadAnswer   = "bad_answer"  // the answer does not fit the question or cannot be read
	CodeOther       = "rcode"       // another answer code
	CodeTLS         = "tls"         // the certificate of DoT or DoH is not valid for the name
	CodeHTTP        = "http_status" // DoH answered with another status than 200, a redirect too
)

// Answer is what a DNS server said about a name.
type Answer struct {
	// Exists: there is a record of the type, or a chain of CNAMEs to one.
	Exists bool
	// NXDomain: the name does not exist at all.
	NXDomain bool
	Addrs    []netip.Addr // A or AAAA, at most MaxAddrs
	CNAMEs   []string     // the chain, lower case, without the final dot, at most maxCNAMEs
	// Reach: the names of the chain past CNAMEs, for the comparison with a target only.
	Reach []string
	// More: the answer had more addresses or names than are kept.
	More bool
	// Code is set when the server gave no answer to the question (CodeTimeout and the others).
	Code string
}

// Query asks with the certificates of the system only; see Querier.
var Query = Querier(nil)

// Querier returns how rosdock asks a DNS server about a name with type A or AAAA. The server is
// host:port by UDP, and by TCP when the answer is cut short; tls://host:port for DNS over TLS;
// or the URL of DNS over HTTPS (RFC 8484). Certificates are always checked, against those of the
// system and extraRoots (ROSDOCK_DNS_CHECK_CA_FILE); DoH follows no redirect.
func Querier(extraRoots []byte) QueryFunc {
	q := &querier{roots: extraRoots, doh: map[string]*http.Client{}}
	return q.query
}

type querier struct {
	roots []byte
	mu    sync.Mutex
	doh   map[string]*http.Client // by host
}

func (c *querier) query(ctx context.Context, server, name string, typ dnsmessage.Type) Answer {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	q, err := question(name, typ)
	if err != nil {
		return Answer{Code: CodeBadAnswer}
	}
	id, msg, err := request(q)
	if err != nil {
		return Answer{Code: CodeBadAnswer}
	}
	var b []byte
	switch {
	case strings.HasPrefix(server, "https://"):
		var code string
		if b, code = c.post(ctx, server, msg); code != "" {
			return Answer{Code: code}
		}
	case strings.HasPrefix(server, "tls://"):
		addr := strings.TrimPrefix(server, "tls://")
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return Answer{Code: CodeUnreachable}
		}
		conn, err := netx.DialDNSOverTLS(ctx, addr, host, c.roots)
		if err != nil {
			return Answer{Code: netCode(ctx, err)}
		}
		if b, err = exchange(ctx, conn, false, id, msg); err != nil {
			return Answer{Code: netCode(ctx, err)}
		}
	default:
		if b, err = dialExchange(ctx, "udp", server, id, msg); err != nil {
			return Answer{Code: netCode(ctx, err)}
		}
		if a, truncated := read(b, id, q); truncated {
			if b, err = dialExchange(ctx, "tcp", server, id, msg); err != nil {
				return Answer{Code: netCode(ctx, err)}
			}
		} else {
			return a
		}
	}
	a, truncated := read(b, id, q)
	if truncated {
		return Answer{Code: CodeBadAnswer} // cut short by a stream as well
	}
	return a
}

// post asks a DNS server over HTTPS: the question as the body of a POST, the answer as the body
// of the reply, at most maxAnswer bytes. The code says what went wrong, "" if nothing did.
func (c *querier) post(ctx context.Context, u string, msg []byte) ([]byte, string) {
	parsed, err := url.Parse(u)
	if err != nil {
		return nil, CodeUnreachable
	}
	client, err := c.client(strings.ToLower(parsed.Hostname()))
	if err != nil {
		return nil, CodeUnreachable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(msg))
	if err != nil {
		return nil, CodeUnreachable
	}
	req.Header.Set("Content-Type", dnsMessage)
	req.Header.Set("Accept", dnsMessage)
	resp, err := client.Do(req)
	if errors.Is(err, netx.ErrDestination) {
		return nil, CodeHTTP // a redirect
	}
	if err != nil {
		return nil, netCode(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, CodeHTTP
	}
	if mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || mt != dnsMessage {
		return nil, CodeBadAnswer
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return nil, netCode(ctx, err)
	}
	if len(b) > maxAnswer {
		return nil, CodeBadAnswer
	}
	return b, ""
}

// client returns the client of DoH for host: it reaches only that host, by HTTPS, without a
// proxy and without following a redirect.
func (c *querier) client(host string) (*http.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cl := c.doh[host]; cl != nil {
		return cl, nil
	}
	cl, err := netx.NewClient(netx.Policy{Name: "dns-check", Schemes: []string{"https"}, Hosts: []string{host},
		Timeout: queryTimeout, ExtraRootsPEM: c.roots})
	if err != nil {
		return nil, err
	}
	if len(c.doh) >= maxClients { // the button Test can name any host
		for h, old := range c.doh {
			old.CloseIdleConnections()
			delete(c.doh, h)
		}
	}
	c.doh[host] = cl
	return cl, nil
}

func question(name string, typ dnsmessage.Type) (dnsmessage.Question, error) {
	if !strings.HasSuffix(name, ".") {
		name += "."
	}
	n, err := dnsmessage.NewName(name)
	return dnsmessage.Question{Name: n, Type: typ, Class: dnsmessage.ClassINET}, err
}

// request builds the question with a random id, recursion desired and EDNS(0).
func request(q dnsmessage.Question) (uint16, []byte, error) {
	var buf [2]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return 0, nil, err
	}
	id := binary.BigEndian.Uint16(buf[:])
	b := dnsmessage.NewBuilder(make([]byte, 0, 512), dnsmessage.Header{ID: id, RecursionDesired: true})
	b.EnableCompression()
	if err := b.StartQuestions(); err != nil {
		return 0, nil, err
	}
	if err := b.Question(q); err != nil {
		return 0, nil, err
	}
	if err := b.StartAdditionals(); err != nil {
		return 0, nil, err
	}
	var opt dnsmessage.ResourceHeader
	if err := opt.SetEDNS0(udpSize, dnsmessage.RCodeSuccess, false); err != nil {
		return 0, nil, err
	}
	if err := b.OPTResource(opt, dnsmessage.OPTResource{}); err != nil {
		return 0, nil, err
	}
	msg, err := b.Finish()
	return id, msg, err
}

// dialExchange connects by network (udp or tcp) and exchanges msg.
func dialExchange(ctx context.Context, network, server string, id uint16, msg []byte) ([]byte, error) {
	conn, err := netx.DialDNS(ctx, network, server)
	if err != nil {
		return nil, err
	}
	return exchange(ctx, conn, network == "udp", id, msg)
}

// exchange sends msg over conn, which it closes, and returns the answer: by a stream (TCP or
// TLS) with the length prefix (RFC 1035 4.2.2). By UDP it waits past datagrams with another id:
// a forged one does not end the question.
func exchange(ctx context.Context, conn net.Conn, udp bool, id uint16, msg []byte) ([]byte, error) {
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if udp {
		if _, err := conn.Write(msg); err != nil {
			return nil, err
		}
		buf := make([]byte, maxAnswer)
		for {
			n, err := conn.Read(buf)
			if err != nil {
				return nil, err
			}
			if n >= 2 && binary.BigEndian.Uint16(buf) == id {
				return buf[:n], nil
			}
		}
	}
	if len(msg) > math.MaxUint16 {
		return nil, errors.New("dns question too long")
	}
	out := make([]byte, 2+len(msg))
	binary.BigEndian.PutUint16(out, uint16(len(msg))) // #nosec G115 -- checked above
	copy(out[2:], msg)
	if _, err := conn.Write(out); err != nil {
		return nil, err
	}
	var size [2]byte
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		return nil, err
	}
	buf := make([]byte, binary.BigEndian.Uint16(size[:]))
	if _, err := io.ReadFull(conn, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// netCode turns an error of the network into a code.
func netCode(ctx context.Context, err error) string {
	var (
		ne   net.Error
		cv   *tls.CertificateVerificationError
		ua   x509.UnknownAuthorityError
		he   x509.HostnameError
		inv  x509.CertificateInvalidError
		alrt tls.AlertError
	)
	switch {
	case errors.As(err, &cv), errors.As(err, &ua), errors.As(err, &he), errors.As(err, &inv), errors.As(err, &alrt):
		return CodeTLS
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return CodeTimeout
	}
	return CodeUnreachable
}

// read takes the answer apart. It counts only with the id and the question that were sent.
func read(b []byte, id uint16, q dnsmessage.Question) (Answer, bool) {
	var p dnsmessage.Parser
	h, err := p.Start(b)
	if err != nil || h.ID != id || !h.Response {
		return Answer{Code: CodeBadAnswer}, false
	}
	qs, err := p.AllQuestions()
	if err != nil || len(qs) != 1 || qs[0].Type != q.Type || qs[0].Class != q.Class || !strings.EqualFold(qs[0].Name.String(), q.Name.String()) {
		return Answer{Code: CodeBadAnswer}, false
	}
	if h.Truncated {
		return Answer{}, true
	}
	switch h.RCode {
	case dnsmessage.RCodeSuccess:
	case dnsmessage.RCodeNameError:
		return Answer{NXDomain: true}, false
	case dnsmessage.RCodeServerFailure:
		return Answer{Code: CodeServFail}, false
	case dnsmessage.RCodeRefused:
		return Answer{Code: CodeRefused}, false
	default:
		return Answer{Code: CodeOther}, false
	}
	// Only records of the name asked count, and of the names its chain of CNAMEs leads to.
	type addr struct {
		owner string
		ip    netip.Addr
	}
	cnames := map[string]string{}
	var addrs []addr
	for {
		rh, err := p.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			break
		}
		if err != nil {
			return Answer{Code: CodeBadAnswer}, false
		}
		owner := Normalize(rh.Name.String())
		switch {
		case rh.Type == dnsmessage.TypeA && q.Type == dnsmessage.TypeA:
			r, err := p.AResource()
			if err != nil {
				return Answer{Code: CodeBadAnswer}, false
			}
			addrs = append(addrs, addr{owner, netip.AddrFrom4(r.A)})
		case rh.Type == dnsmessage.TypeAAAA && q.Type == dnsmessage.TypeAAAA:
			r, err := p.AAAAResource()
			if err != nil {
				return Answer{Code: CodeBadAnswer}, false
			}
			addrs = append(addrs, addr{owner, netip.AddrFrom16(r.AAAA)})
		case rh.Type == dnsmessage.TypeCNAME:
			r, err := p.CNAMEResource()
			if err != nil {
				return Answer{Code: CodeBadAnswer}, false
			}
			if _, ok := cnames[owner]; !ok {
				cnames[owner] = Normalize(r.CNAME.String())
			}
		default:
			if err := p.SkipAnswer(); err != nil {
				return Answer{Code: CodeBadAnswer}, false
			}
		}
	}
	var a Answer
	chain := map[string]bool{Normalize(q.Name.String()): true}
	for cur := Normalize(q.Name.String()); ; {
		next, ok := cnames[cur]
		if !ok || chain[next] {
			break
		}
		if !ValidName(next) {
			// Shown on the page and in findings: only names as rosdock asks them.
			return Answer{Code: CodeBadAnswer}, false
		}
		// The whole chain counts for the addresses; only the first names are kept.
		if len(a.CNAMEs) < maxCNAMEs {
			a.CNAMEs = append(a.CNAMEs, next)
		} else {
			a.More = true
			if len(a.Reach) < maxReach {
				a.Reach = append(a.Reach, next)
			}
		}
		chain[next], cur = true, next
	}
	for _, r := range addrs {
		if chain[r.owner] {
			a.add(r.ip)
		}
	}
	return a, false
}

func (a *Answer) add(ip netip.Addr) {
	a.Exists = true
	if slices.Contains(a.Addrs, ip) {
		return
	}
	if len(a.Addrs) >= MaxAddrs {
		a.More = true
		return
	}
	a.Addrs = append(a.Addrs, ip)
}

// Normalize writes a name as rosdock compares it: lower case, without the final dot.
func Normalize(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
}

// SystemServer returns the first DNS server of resolv.conf as host:port, "" if there is none.
// Docker hands the DNS servers of its host to the container, or its own one at 127.0.0.11.
func SystemServer(path string) string {
	f, err := os.Open(path) // #nosec G304 -- the path is fixed by the server, never from a request
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	s := bufio.NewScanner(io.LimitReader(f, 64<<10))
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 2 || fields[0] != "nameserver" {
			continue
		}
		ip, err := netip.ParseAddr(fields[1]) // with the zone of a link-local address
		if err != nil {
			continue
		}
		return netip.AddrPortFrom(ip, 53).String()
	}
	return ""
}
