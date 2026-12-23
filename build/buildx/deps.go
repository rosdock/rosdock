//go:build deps

// Package buildx is no program of rosdock: its go.mod pins buildx, which the Dockerfile builds
// from source into the agent image, and newer versions of libraries that the release of buildx
// still has with known vulnerabilities. The imports keep them direct requirements, so that
// Renovate updates them.
package buildx

import (
	_ "github.com/docker/buildx/version"
	_ "github.com/moby/go-archive"
	_ "golang.org/x/net/http2"
)
