// Package dnscheck asks a DNS server whether the records that dnsweaver should create exist,
// and where they lead (architecture D-162). It asks; it never changes a record.
package dnscheck

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// Bounds of one question (D-162).
const (
	queryTimeout = 5 * time.Second
	maxAnswer    = 64 << 10 // bytes of an answer
	maxAddrs     = 20       // addresses kept of an answer
	maxCNAMEs    = 10       // names kept of a chain
	maxReach     = 20       // names of a chain past them, compared with a target; resolvers stop sooner
	udpSize      = 1232     // offered with EDNS(0), as DNS flag day 2020 advises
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
)

// Answer is what a DNS server said about a name.
type Answer struct {
	// Exists: there is a record of the type, or a chain of CNAMEs to one.
	Exists bool
	// NXDomain: the name does not exist at all.
	NXDomain bool
	Addrs    []netip.Addr // A or AAAA, at most maxAddrs
	CNAMEs   []string     // the chain, lower case, without the final dot, at most maxCNAMEs
	// reach: the names of the chain past CNAMEs, for the comparison with a target only.
	reach []string
	// More: the answer had more addresses or names than are kept.
	More bool
	// Code is set when the server gave no answer to the question (CodeTimeout and the others).
	Code string
}

// Query asks server (host:port) about name with type A or AAAA, by UDP, and by TCP when the
// answer is cut short.
func Query(ctx context.Context, server, name string, typ dnsmessage.Type) Answer {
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
	b, err := exchange(ctx, "udp", server, id, msg)
	if err != nil {
		return Answer{Code: netCode(ctx, err)}
	}
	a, truncated := read(b, id, q)
	if truncated {
		if b, err = exchange(ctx, "tcp", server, id, msg); err != nil {
			return Answer{Code: netCode(ctx, err)}
		}
		if a, truncated = read(b, id, q); truncated {
			return Answer{Code: CodeBadAnswer} // cut short by TCP as well
		}
	}
	return a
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

// exchange sends msg and returns the answer, with the length prefix of TCP (RFC 1035 4.2.2). By
// UDP it waits past datagrams with another id: a forged one does not end the question.
func exchange(ctx context.Context, network, server string, id uint16, msg []byte) ([]byte, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, network, server)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if network == "udp" {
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
	var ne net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout() {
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
		if !validName(next) {
			// Shown on the page and in findings: only names as rosdock asks them.
			return Answer{Code: CodeBadAnswer}, false
		}
		// The whole chain counts for the addresses; only the first names are kept.
		if len(a.CNAMEs) < maxCNAMEs {
			a.CNAMEs = append(a.CNAMEs, next)
		} else {
			a.More = true
			if len(a.reach) < maxReach {
				a.reach = append(a.reach, next)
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
	if len(a.Addrs) >= maxAddrs {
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
