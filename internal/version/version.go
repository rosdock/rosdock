// Package version holds the version and commit of the running program.
//
// Both values are set at build time with
//
//	-ldflags "-X github.com/rosdock/rosdock/internal/version.Version=... -X ...Commit=..."
//
// A plain "go build" without these flags reports "dev" and "unknown".
package version

// Version is the version of the build, "dev" for development builds.
var Version = "dev"

// Commit is the Git commit the build was made from.
var Commit = "unknown"

// String returns version and commit in one string, for example "dev (unknown)".
func String() string {
	return Version + " (" + Commit + ")"
}
