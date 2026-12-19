package audit

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// D-143: every entry says who or what started it, and for what rosdock did by itself why.
func TestTrigger(t *testing.T) {
	l, _ := newLog(t)
	ctx := context.Background()
	for _, e := range []Entry{
		{Level: Info, Code: AgentUnmuted, Actor: ActorUser, Result: OK},
		{Level: Info, Code: AgentUnmuted, Actor: "erika", Result: OK},
		{Level: Info, Code: AgentUnmuted, Actor: "apikit", Result: OK}, // a person, not "api:"
		{Level: Info, Code: AgentInvited, Actor: "rosdock-cli", Result: OK},
		{Level: Info, Code: TokenUsed, Actor: "api:ansible", Result: OK},
		{Level: Info, Code: Cleaned, Actor: ActorBot, Result: OK},
		{Level: Warn, Code: AgentUnreachable, Actor: ActorBot, Result: Failed},
	} {
		if err := l.Record(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	for trigger, want := range map[Trigger][]string{
		TriggerPerson: {"apikit", "erika", ActorUser, "rosdock-cli"},
		TriggerAPI:    {"api:ansible"},
		TriggerAuto:   {ActorBot, ActorBot},
	} {
		got, _, err := l.Query(ctx, Filter{Trigger: trigger})
		if err != nil {
			t.Fatal(err)
		}
		var actors []string
		for _, e := range got {
			actors = append(actors, e.Actor)
			if e.Trigger != trigger || (e.Cause != "") != (trigger == TriggerAuto) {
				t.Errorf("%s: trigger %q, cause %q", e.Actor, e.Trigger, e.Cause)
			}
		}
		slices.Sort(actors)
		slices.Sort(want)
		if !slices.Equal(actors, want) {
			t.Errorf("%s: %v, want %v", trigger, actors, want)
		}
	}
	if _, _, err := l.Query(ctx, Filter{Trigger: "robot"}); !errors.Is(err, ErrFilter) {
		t.Errorf("unknown trigger: %v", err)
	}
}

// Every code has a cause that the UI can name, also one added later.
func TestCauses(t *testing.T) {
	for code := range Codes {
		if c := causeOf(code); !slices.Contains(Causes, c) {
			t.Errorf("%s: cause %q", code, c)
		}
	}
	for code, want := range map[string]string{Cleaned: CauseSchedule, AgentUnreachable: CauseAgent, RepoAdopted: CauseRemote,
		TrustPending: CauseRemote, AgentRevoked: CauseRemote, RateLimited: CauseAccess, TokenRefused: CauseAccess, RepoCommitFailed: CauseChange} {
		if got := causeOf(code); got != want {
			t.Errorf("%s: %q, want %q", code, got, want)
		}
	}
}
