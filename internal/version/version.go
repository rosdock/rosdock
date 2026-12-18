// Package version holds the version and commit of the running program.
//
// The values are set at build time with
//
//	-ldflags "-X github.com/rosdock/rosdock/internal/version.Version=... -X ...Commit=..."
//
// A plain "go build" without these flags reports "dev" and "unknown".
package version

// Version is the version of the build, "dev" for development builds.
var Version = "dev"

// Commit is the Git commit the build was made from.
var Commit = "unknown"

// AgentImage is the agent image that the invite tells a new host to run (D-134, D-136). A build
// for the own network sets its registry with -X ...AgentImage=...; without it the public image
// on ghcr.io is named.
var AgentImage = "ghcr.io/rosdock/rosdock-agent:dev"

// String returns version and commit in one string, for example "dev (unknown)".
func String() string {
	return Version + " (" + Commit + ")"
}
