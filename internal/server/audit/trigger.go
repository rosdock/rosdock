package audit

import "strings"

// Trigger says who or what started an action (D-143), read from the actor: the same names
// stand in Rosdock-Trigger of a commit (prompt 6.2).
type Trigger string

// The triggers. A name that rosdock does not know is a person: the login proxy names people.
const (
	TriggerPerson Trigger = "person" // in the UI or with the command line on the server
	TriggerAPI    Trigger = "api"    // a script with a machine token
	TriggerAuto   Trigger = "auto"   // rosdock by itself
)

// actorAPI starts the actor of a machine token: "api:<name>".
const actorAPI = "api:"

// TriggerOf returns the trigger of an actor.
func TriggerOf(actor string) Trigger {
	switch {
	case actor == ActorBot:
		return TriggerAuto
	case strings.HasPrefix(actor, actorAPI):
		return TriggerAPI
	}
	return TriggerPerson
}

// Causes of what rosdock does by itself; the UI translates each.
const (
	CauseAgent    = "agent"    // an agent reported something or fell silent
	CauseRemote   = "remote"   // a change in the Git remote
	CauseAccess   = "access"   // a refused access
	CauseSchedule = "schedule" // a plan, such as the age of the entries
	CauseChange   = "change"   // the result of another change
)

// Causes lists the causes, for the test of the translations.
var Causes = []string{CauseAgent, CauseRemote, CauseAccess, CauseSchedule, CauseChange}

// causeOf says why rosdock recorded an event by itself.
func causeOf(code string) string {
	switch code {
	case Cleaned:
		return CauseSchedule
	case SessionsRevoked, RepoCommitFailed:
		return CauseChange
	case AgentRevoked, ConfigInvalid: // removed or broken in the remote
		return CauseRemote
	case TokenRefused, ProtocolRefused, ProtocolSignatureBad:
		return CauseAccess
	}
	area, _, _ := strings.Cut(code, ".")
	switch area {
	case "auth":
		return CauseAccess
	case "repo", "trust", "secrets":
		return CauseRemote
	}
	return CauseAgent
}

// label fills in the trigger and, for what rosdock did by itself, the cause.
func (e *Entry) label() {
	if e.Trigger = TriggerOf(e.Actor); e.Trigger == TriggerAuto {
		e.Cause = causeOf(e.Code)
	}
}
