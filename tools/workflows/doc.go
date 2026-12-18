// Package workflows holds only a test: it reads every workflow under .github/workflows and fails
// when one of them could give an outsider more than reading (threat model M-SUP-10, architecture
// D-137). It fails on a trigger pull_request_target or workflow_run, which run with the rights of
// the repository; on a workflow without "permissions" of its own, which would get the default
// rights of the token; on a write right outside the image workflow (packages, id-token,
// attestations, and contents for the release of a tag) and CodeQL (security-events); on a write
// right in a workflow that a pull request starts, except the results of CodeQL; on an action not
// pinned to a commit or a Docker image without a digest; on a runner that GitHub does not host,
// which would run a stranger's code on a machine of our own; and on any secret but the automatic
// token. Run it with "go test ./tools/workflows".
package workflows
