//go:build deps

// Package gitleaks is no program of rosdock: its go.mod pins gitleaks, which the Dockerfile and
// the CI build from source (architecture D-161), and newer versions of libraries that the last
// release of gitleaks still has with known vulnerabilities. The imports keep them direct
// requirements, so that Renovate updates them.
package gitleaks

import (
	_ "github.com/andybalholm/brotli"
	_ "github.com/klauspost/compress/zstd"
	_ "github.com/nwaples/rardecode/v2"
	_ "github.com/ulikunitz/xz"
	_ "github.com/zricethezav/gitleaks/v8/version"
	_ "golang.org/x/crypto/bcrypt"
	_ "golang.org/x/text/transform"
)
