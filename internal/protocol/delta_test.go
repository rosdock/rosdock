package protocol

import (
	"reflect"
	"strings"
	"testing"
)

func cid(c byte) string { return strings.Repeat(string(c), 64) }

func TestDiffApply(t *testing.T) {
	host := &Host{Name: "nas", SystemTime: "2026-12-12T10:00:00+01:00"}
	prev := &StateObjects{
		Host:       host,
		Containers: []Container{{ID: cid('a'), Name: "a", State: "running"}, {ID: cid('b'), Name: "b", State: "running"}},
		Volumes:    []Volume{{Name: "v1", SizeBytes: -1}},
	}
	next := &StateObjects{
		Host:       &Host{Name: "nas", SystemTime: "2026-12-12T10:05:00+01:00"}, // only the clock moved
		Containers: []Container{{ID: cid('a'), Name: "a", State: "exited"}, {ID: cid('c'), Name: "c"}},
		Volumes:    []Volume{{Name: "v1", SizeBytes: -1}},
		Networks:   []Network{{ID: cid('d'), Name: "n"}},
	}
	up, del := Diff(prev, next)
	if up == nil || up.Host != nil || len(up.Containers) != 2 || len(up.Volumes) != 0 || len(up.Networks) != 1 {
		t.Fatalf("upsert = %+v", up)
	}
	if del == nil || !reflect.DeepEqual(del.Containers, []string{cid('b')}) || len(del.Volumes) != 0 {
		t.Fatalf("delete = %+v", del)
	}
	got, err := Apply(prev, up, del)
	if err != nil {
		t.Fatal(err)
	}
	want := *next
	want.Host = host // the old clock stays: the host did not count as changed
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("Apply = %+v\nwant %+v", got, want)
	}
	if prev.Containers[0].State != "running" || len(prev.Containers) != 2 {
		t.Error("Apply changed its base")
	}
	if up, del := Diff(next, next); up != nil || del != nil {
		t.Errorf("no change gave %+v %+v", up, del)
	}
	// A changed offset counts.
	moved := *next
	moved.Host = &Host{Name: "nas", SystemTime: "2026-12-12T10:05:00Z"}
	if up, _ := Diff(next, &moved); up == nil || up.Host == nil {
		t.Error("a new UTC offset was not sent")
	}
	// From nothing, everything is new.
	if up, del := Diff(nil, next); up == nil || len(up.Containers) != 2 || del != nil {
		t.Errorf("from nil: %+v %+v", up, del)
	}
}

func TestApplyLimits(t *testing.T) {
	many := make([]Network, MaxNetworks)
	for i := range many {
		many[i] = Network{ID: cid('a')[:60] + strings.Repeat("0", 4-len(itoa(i))) + itoa(i)}
	}
	base := &StateObjects{Networks: many}
	if _, err := Apply(base, &StateObjects{Networks: []Network{{ID: cid('f')}}}, nil); err == nil {
		t.Error("a delta beyond the limit was applied")
	}
}

func itoa(i int) string {
	const digits = "0123456789"
	if i < 10 {
		return digits[i : i+1]
	}
	return itoa(i/10) + digits[i%10:i%10+1]
}

func TestStateChecks(t *testing.T) {
	ok := func(o *StateObjects) error {
		return (&State{Mode: StateFull, Epoch: NewEpoch(), Seq: 1, Collected: "2026-12-12T10:00:00.000Z", Objects: o}).Check()
	}
	// A health check switched off, as the agent sends it.
	if err := ok(&StateObjects{Containers: []Container{{ID: cid('a'), Name: "a", Healthcheck: &Healthcheck{Disabled: true, Test: []string{}}}}}); err != nil {
		t.Errorf("a check switched off: %v", err)
	}
	if err := ok(&StateObjects{Containers: []Container{{ID: cid('a'), Name: "a"}, {ID: cid('a'), Name: "b"}}}); err == nil {
		t.Error("a duplicate container was accepted")
	}
	if err := ok(&StateObjects{Containers: []Container{{ID: cid('a'), Name: "a\u202e"}}}); err == nil {
		t.Error("an invisible character was accepted")
	}
	if err := ok(&StateObjects{Containers: []Container{{ID: cid('a'), Labels: map[string]string{"x": strings.Repeat("v", MaxLongText+1)}}}}); err == nil {
		t.Error("a long label was accepted")
	}
	if err := ok(&StateObjects{Containers: []Container{{ID: cid('a'), Cmd: []string{"sh", "-c", "a\nb\tc"}}}}); err != nil {
		t.Errorf("a line feed in a command was refused: %v", err)
	}
	if err := ok(&StateObjects{Volumes: []Volume{{Name: "../x"}}}); err == nil {
		t.Error("an invalid volume name was accepted")
	}
	if err := ok(&StateObjects{Images: []Image{{ID: "sha256:abc"}}}); err == nil {
		t.Error("an invalid image ID was accepted")
	}
	if err := ok(&StateObjects{Containers: []Container{{ID: cid('a'), Ports: []Port{{Port: 70000}}}}}); err == nil {
		t.Error("an invalid port was accepted")
	}
	d := &State{Mode: StateDelta, Epoch: NewEpoch(), Seq: 2, BaseSeq: 1, Collected: "2026-12-12T10:00:00.000Z",
		Delete: &StateDelete{Containers: []string{"x"}}}
	if err := d.Check(); err == nil {
		t.Error("an invalid delete was accepted")
	}
	d.Delete.Containers = []string{cid('a')}
	if err := d.Check(); err != nil {
		t.Errorf("a delete-only delta was refused: %v", err)
	}
	d.Delete = nil
	if err := d.Check(); err == nil {
		t.Error("an empty delta was accepted")
	}
}
