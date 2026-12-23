package api

import (
	"slices"
	"strconv"
	"testing"

	"github.com/rosdock/rosdock/internal/server/dnscheck"
)

// D-186: the answers of one name, those of the DNS servers as they are, those of the agents
// counted, with at most 10 of their hosts that found it missing or elsewhere.
func TestDomainRow(t *testing.T) {
	j := dnscheck.Job{Agent: "nas", Container: "web", Record: dnscheck.Record{Name: "*.example.org", Source: "caddy"}}
	results := []dnscheck.Result{
		{Server: "Öffentlich", Outcome: dnscheck.Outcome{State: dnscheck.StateOK}},
		{Server: "Heimnetz", Outcome: dnscheck.Outcome{State: dnscheck.StateOK}},
		{View: "a", Outcome: dnscheck.Outcome{State: dnscheck.StateOK}},
		{View: "b", Outcome: dnscheck.Outcome{State: dnscheck.StateFailed}},
		{View: "c", Outcome: dnscheck.Outcome{State: dnscheck.StatePending}},
	}
	for i := range 12 {
		results = append(results, dnscheck.Result{View: "z" + strconv.Itoa(i), Outcome: dnscheck.Outcome{State: dnscheck.StateMissing}})
	}
	results = append(results, dnscheck.Result{View: "o", Outcome: dnscheck.Outcome{State: dnscheck.StateOther}})
	row := domainRow("nas", "home", j, true, results)
	if row.Skip != dnscheck.SkipWildcard || row.Container != "web" || row.Site != "home" || !row.Checked || !row.Problem {
		t.Errorf("row: %+v", row)
	}
	if len(row.Results) != 2 || row.Results[0].Server != "Heimnetz" {
		t.Errorf("servers: %+v", row.Results)
	}
	if a := row.Agents; a.OK != 1 || a.Failed != 1 || a.Pending != 1 || a.Missing != 12 || a.Other != 1 || len(a.Problems) != 10 || !a.More ||
		!slices.IsSorted(a.Problems) {
		t.Errorf("agents: %+v", a)
	}
	// Only answers that are no problem: no problem, and empty lists, not null.
	row = domainRow("nas", "", j, false, nil)
	if row.Problem || row.Results == nil || row.Agents.Problems == nil {
		t.Errorf("empty: %+v", row)
	}
	row = domainRow("nas", "", j, true, []dnscheck.Result{{Server: "Heimnetz", Outcome: dnscheck.Outcome{State: dnscheck.StateOther}}})
	if !row.Problem {
		t.Error("a DNS server that leads elsewhere is a problem")
	}
}
