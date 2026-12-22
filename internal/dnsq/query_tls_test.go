package dnsq

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/dnsq/dnsqtest"

	"golang.org/x/net/dns/dnsmessage"
)

// testCert returns a certificate of its own CA for 127.0.0.1 and dns.test, and that CA as PEM.
func testCert(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "dns.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:    []string{"dns.test"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// startTLS answers DNS over TLS on 127.0.0.1 with cert.
func startTLS(t *testing.T, f *dnsqtest.Server, cert tls.Certificate) string {
	t.Helper()
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				var size [2]byte
				if _, err := io.ReadFull(c, size[:]); err != nil {
					return
				}
				msg := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(c, msg); err != nil {
					return
				}
				out := f.Answer(msg, "tls")
				head := make([]byte, 2)
				binary.BigEndian.PutUint16(head, uint16(len(out)))
				_, _ = c.Write(append(head, out...))
			}()
		}
	}()
	return "tls://" + l.Addr().String()
}

// startDoH answers DNS over HTTPS at /dns-query; mode makes it misbehave: redirect, status, type,
// big.
func startDoH(t *testing.T, f *dnsqtest.Server, cert tls.Certificate, mode string) string {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "redirect":
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
			return
		case "status":
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/dns-query" || r.Header.Get("Content-Type") != dnsMessage {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		msg, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		out := f.Answer(msg, "https")
		switch mode {
		case "type":
			w.Header().Set("Content-Type", "text/html")
		case "big":
			w.Header().Set("Content-Type", dnsMessage)
			out = append(out, make([]byte, maxAnswer)...)
		default:
			w.Header().Set("Content-Type", dnsMessage+"; charset=binary")
		}
		_, _ = w.Write(out)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.URL + "/dns-query"
}

// D-162: DNS over TLS and over HTTPS, the certificate always checked, against the CA of its own
// that ROSDOCK_NET_DNS_CHECK_CA_FILE names.
func TestQueryEncrypted(t *testing.T) {
	cert, ca := testCert(t)
	ctx := context.Background()
	f := &dnsqtest.Server{Zone: dnsqtest.TestZone}
	dot, doh := startTLS(t, f, cert), startDoH(t, f, cert, "")
	q := Querier(ca)
	for _, srv := range []string{dot, doh} {
		a := q(ctx, srv, "app.example.org", dnsmessage.TypeA)
		if a.Code != "" || !slices.Equal(a.Addrs, []netip.Addr{netip.MustParseAddr("192.168.1.10")}) {
			t.Errorf("%s: %+v", srv, a)
		}
		if a = q(ctx, srv, "none.example.org", dnsmessage.TypeA); !a.NXDomain {
			t.Errorf("%s NXDOMAIN: %+v", srv, a)
		}
		// Without the CA, or for a name the certificate does not hold: no answer counts.
		if a = Query(ctx, srv, "app.example.org", dnsmessage.TypeA); a.Code != CodeTLS {
			t.Errorf("%s without the CA: %+v", srv, a)
		}
	}
	if a := q(ctx, strings.Replace(dot, "127.0.0.1", "localhost", 1), "app.example.org", dnsmessage.TypeA); a.Code != CodeTLS && a.Code != CodeUnreachable {
		t.Errorf("another name: %+v", a)
	}
	asked := f.Asked()
	if !slices.Contains(asked, "tls A app.example.org") || !slices.Contains(asked, "https A app.example.org") {
		t.Errorf("asked: %v", asked)
	}
	// DoH follows no redirect; another status, type or a too large answer is no answer.
	for mode, code := range map[string]string{"redirect": CodeHTTP, "status": CodeHTTP, "type": CodeBadAnswer, "big": CodeBadAnswer} {
		srv := startDoH(t, &dnsqtest.Server{Zone: dnsqtest.TestZone}, cert, mode)
		if a := q(ctx, srv, "app.example.org", dnsmessage.TypeA); a.Code != code {
			t.Errorf("%s: %+v, want %s", mode, a, code)
		}
	}
	// Cut short over a stream: no answer, as there is nothing to fall back to.
	short := &dnsqtest.Server{Zone: dnsqtest.TestZone, Truncate: true, TCPToo: true}
	for _, srv := range []string{startTLS(t, short, cert), startDoH(t, short, cert, "")} {
		if a := q(ctx, srv, "app.example.org", dnsmessage.TypeA); a.Code != CodeBadAnswer {
			t.Errorf("%s cut short: %+v", srv, a)
		}
	}
	// Nothing listens: unreachable, never content of the other side.
	if a := q(ctx, "tls://127.0.0.1:1", "app.example.org", dnsmessage.TypeA); a.Code != CodeUnreachable {
		t.Errorf("closed port: %+v", a)
	}
}

// TestQuerierClients: one client per host, and no more than maxClients kept.
func TestQuerierClients(t *testing.T) {
	c := &querier{doh: map[string]*http.Client{}}
	for i := range maxClients + 3 {
		if _, err := c.client("dns" + string(rune('a'+i)) + ".example.net"); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.doh) > maxClients {
		t.Errorf("%d clients kept", len(c.doh))
	}
	a, _ := c.client("dns.example.net")
	b, _ := c.client("dns.example.net")
	if a != b {
		t.Error("a second client for the same host")
	}
}
