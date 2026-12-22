package dnscheck

import (
	"context"
	"testing"

	"github.com/rosdock/rosdock/internal/dnsq/dnsqtest"

	"golang.org/x/net/dns/dnsmessage"
)

func TestSkip(t *testing.T) {
	for r, want := range map[Record]string{
		{Name: "app.example.org"}:                   "",
		{Name: "App.Example.org.", Type: "AAAA"}:    "",
		{Name: "*.example.org"}:                     SkipWildcard,
		{Name: "app.example.org", Type: "TXT"}:      SkipType,
		{Name: "localhost"}:                         SkipName,
		{Name: "a b.example.org"}:                   SkipName,
		{Name: "app..example.org"}:                  SkipName,
		{Name: ""}:                                  SkipName,
		{Name: "_dmarc.example.org", Type: "CNAME"}: "",
	} {
		if got := Skip(r); got != want {
			t.Errorf("%+v: %q", r, got)
		}
	}
}

func TestCheck(t *testing.T) {
	f := &dnsqtest.Server{Zone: dnsqtest.TestZone}
	srv := f.Start(t)
	ctx := context.Background()
	for _, c := range []struct {
		r     Record
		state string
		code  string
	}{
		{Record{Name: "app.example.org", Target: "192.168.1.10"}, StateOK, ""},
		{Record{Name: "app.example.org"}, StateOK, ""},
		{Record{Name: "app.example.org", Type: "A", Target: "192.168.1.11"}, StateOther, ""},
		{Record{Name: "alias.example.org", Type: "CNAME", Target: "Proxy.example.org."}, StateOK, ""},
		{Record{Name: "alias.example.org", Target: "192.168.1.20"}, StateOK, ""},
		{Record{Name: "alias.example.org", Type: "CNAME", Target: "other.example.org"}, StateOther, ""},
		{Record{Name: "six.example.org", Target: "fd00::10"}, StateOK, ""},
		{Record{Name: "six.example.org", Type: "AAAA", Target: "fd00:0::10"}, StateOK, ""},
		{Record{Name: "six.example.org", Type: "A"}, StateMissing, ""},
		{Record{Name: "none.example.org"}, StateMissing, ""},
		{Record{Name: "empty.example.org"}, StateMissing, ""},
		{Record{Name: "*.example.org"}, StateSkipped, SkipWildcard},
	} {
		got := Check(ctx, Query, srv, c.r)
		if got.State != c.state || got.Code != c.code {
			t.Errorf("%+v: %+v", c.r, got)
		}
	}
	bad := &dnsqtest.Server{Zone: dnsqtest.TestZone, RCode: dnsmessage.RCodeServerFailure}
	if got := Check(ctx, Query, bad.Start(t), Record{Name: "app.example.org"}); got.State != StateFailed || got.Code != CodeServFail {
		t.Errorf("servfail: %+v", got)
	}
}

func TestCheckAnswers(t *testing.T) {
	q := func(_ context.Context, _, _ string, _ dnsmessage.Type) Answer {
		a := Answer{Exists: true, More: true}
		for i := range 25 {
			a.CNAMEs = append(a.CNAMEs, "n"+string(rune('a'+i))+".example.org")
		}
		return a
	}
	got := Check(context.Background(), q, "x", Record{Name: "app.example.org"})
	if got.State != StateOK || len(got.Answers) != maxAddrs || !got.More {
		t.Errorf("%+v", got)
	}
}
