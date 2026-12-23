# rosdock images (prompt 3, architecture 9, D-36):
#
#   docker buildx build --target server -t rosdock-server .
#   docker buildx build --target agent  -t rosdock-agent  .
#
# Platforms: linux/amd64, linux/arm64, linux/arm/v7, linux/arm/v6. Every stage that runs
# a command runs on the build machine ($BUILDPLATFORM) and produces files for the target
# platform, so no emulation is needed. The final images are FROM scratch, without a shell.
#
# Programs have fixed versions (the ARGs below, kept up to date by Renovate) and checked
# checksums from build/checksums.txt. A wrong or missing checksum stops the build. After a
# version change run "go run ./tools/pins" to refresh the checksums (D-37).

# renovate: datasource=github-releases depName=docker/cli extractVersion=^v(?<version>.+)$
ARG DOCKER_CLI_VERSION=29.10.2
# renovate: datasource=github-releases depName=docker/compose
ARG COMPOSE_VERSION=v5.8.1
# renovate: datasource=github-releases depName=getsops/sops
ARG SOPS_VERSION=v3.13.3
# renovate: datasource=repology depName=alpine_3_25/git versioning=loose
ARG GIT_VERSION=2.56.1-r0
# renovate: datasource=repology depName=alpine_3_25/ca-certificates versioning=loose
ARG CA_CERTIFICATES_VERSION=20261020-r0

ARG VERSION=dev
ARG COMMIT=unknown
# The agent image the invite names; empty means the public one on ghcr.io (D-134).
ARG AGENT_IMAGE=

# --- Web UI ------------------------------------------------------------------------------

# The UI is the same for every platform, so it is built once on the build machine. npm ci
# installs exactly web/package-lock.json, checks its integrity hashes and runs no package
# scripts (web/.npmrc: ignore-scripts). The licence texts of the libraries the UI depends
# on go into the server image next to those of the Go modules.
FROM --platform=$BUILDPLATFORM node:26.15.1-alpine3.25@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json web/.npmrc ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit
COPY web/ ./
RUN set -eu; \
    npm run build; \
    node scripts/licenses.mjs check; \
    node scripts/licenses.mjs copy /out/usr/share/licenses/rosdock/web

# --- Go programs -------------------------------------------------------------------------

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.25@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS go-base
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-mod=readonly GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY tools/ tools/
COPY build/build-go.sh build/
COPY LICENSE THIRD_PARTY_LICENSES ./

# The server embeds the built UI (package web, D-42) and the translation files, which it
# also uses for commit messages (prompt 6.2).
FROM go-base AS go-server
ARG TARGETOS TARGETARCH TARGETVARIANT VERSION COMMIT AGENT_IMAGE
COPY web/embed.go web/
COPY web/src/locales/ web/src/locales/
COPY --from=web /src/web/dist/ui/ web/dist/ui/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    sh build/build-go.sh rosdock-server

FROM go-base AS go-agent
ARG TARGETOS TARGETARCH TARGETVARIANT VERSION COMMIT
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    sh build/build-go.sh rosdock-agent

# --- Downloaded programs -----------------------------------------------------------------

FROM --platform=$BUILDPLATFORM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e AS fetch-base
COPY build/checksums.txt /checksums.txt
COPY --chmod=0755 build/fetch.sh /usr/local/bin/fetch

# Docker CLI and Compose: both images.
FROM fetch-base AS docker
ARG TARGETARCH TARGETVARIANT DOCKER_CLI_VERSION COMPOSE_VERSION
WORKDIR /tmp/dl
RUN set -eu; \
    case "$TARGETARCH$TARGETVARIANT" in \
      amd64) d=x86_64;  c=x86_64 ;; \
      arm64|arm64v8) d=aarch64; c=aarch64 ;; \
      armv7) d=armhf;   c=armv7 ;; \
      armv6) d=armel;   c=armv6 ;; \
      *) echo "unsupported platform $TARGETARCH$TARGETVARIANT" >&2; exit 1 ;; \
    esac; \
    fetch "docker-$DOCKER_CLI_VERSION-$d.tgz" "https://download.docker.com/linux/static/stable/$d/docker-$DOCKER_CLI_VERSION.tgz"; \
    tar -xzf "docker-$DOCKER_CLI_VERSION-$d.tgz" docker/docker; \
    install -D -m 0755 docker/docker /out/usr/local/bin/docker; \
    fetch "docker-compose-$COMPOSE_VERSION-linux-$c" "https://github.com/docker/compose/releases/download/$COMPOSE_VERSION/docker-compose-linux-$c"; \
    install -D -m 0755 "docker-compose-$COMPOSE_VERSION-linux-$c" /out/usr/local/lib/docker/cli-plugins/docker-compose

# buildx: both images. With it Compose builds with BuildKit, the builder of the Docker daemon,
# instead of the classic builder, which fails on RUN --mount, heredocs and "# syntax=". Its
# state goes into the DOCKER_CONFIG of each job, which is removed at the end of the job. Built
# like gitleaks from source, with the versions of build/buildx/go.mod: the release of buildx has
# old libraries and an old Go with known vulnerabilities. go.sum holds the checksums.
FROM go-base AS buildx
ARG TARGETOS TARGETARCH TARGETVARIANT
COPY build/buildx/go.mod build/buildx/go.sum /buildx/
WORKDIR /buildx
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    set -eu; \
    mod=github.com/docker/buildx; \
    version=$(go list -m -f '{{.Version}}' "$mod"); \
    GOOS="$TARGETOS" GOARCH="$TARGETARCH" GOARM="${TARGETVARIANT#v}" \
        go build -mod=readonly -trimpath -ldflags "-s -w -X $mod/version.Version=$version" \
        -o /out/usr/local/lib/docker/cli-plugins/docker-buildx "$mod/cmd/buildx"

# sops: server only. Built for every platform from the source of the fixed version, with the
# Go version of this build, so that fixes in Go reach sops without waiting for a release
# (D-39). The module checksum is pinned in build/checksums.txt; the go command also checks
# it against the public checksum database.
FROM go-base AS sops
ARG TARGETOS TARGETARCH TARGETVARIANT SOPS_VERSION
COPY build/checksums.txt /checksums.txt
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    set -eu; \
    mod="github.com/getsops/sops/v3@$SOPS_VERSION"; \
    want=$(awk -v f="go:$mod" '$2 == f { print $1 }' /checksums.txt); \
    [ -n "$want" ] || { echo "no checksum for go:$mod in build/checksums.txt; run: go run ./tools/pins" >&2; exit 1; }; \
    got=$(go mod download -json "$mod" | awk -F'"' '$2 == "Sum" { print $4 }'); \
    [ "$got" = "$want" ] || { echo "checksum mismatch for $mod: $got" >&2; exit 1; }; \
    cd "$(go env GOMODCACHE)/$mod"; \
    GOOS="$TARGETOS" GOARCH="$TARGETARCH" GOARM="${TARGETVARIANT#v}" \
        go build -trimpath -ldflags "-s -w" -o /out/usr/local/bin/sops ./cmd/sops

# gitleaks: server only, for plaintext secrets in the repository (D-132, D-161). Built like sops
# from source, but with the versions of build/gitleaks/go.mod: the last release of gitleaks has
# old libraries with known vulnerabilities. go.sum holds the checksums.
FROM go-base AS gitleaks
ARG TARGETOS TARGETARCH TARGETVARIANT
COPY build/gitleaks/go.mod build/gitleaks/go.sum /gitleaks/
WORKDIR /gitleaks
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    set -eu; \
    mod=github.com/zricethezav/gitleaks/v8; \
    version=$(go list -m -f '{{.Version}}' "$mod"); \
    GOOS="$TARGETOS" GOARCH="$TARGETARCH" GOARM="${TARGETVARIANT#v}" \
        go build -mod=readonly -trimpath -ldflags "-s -w -X $mod/version.Version=$version" \
        -o /out/usr/local/bin/gitleaks "$mod"

# git with its libraries and the CA certificates from Alpine packages (D-36): installed for
# the target architecture into an empty root, without running any package script. apk checks
# the signatures of the index and the packages. The package list with versions and licences
# goes into the image; their licence texts come from build/licenses. /etc/os-release lets
# scanners such as Trivy find the packages and their security fixes.
FROM --platform=$BUILDPLATFORM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e AS git
ARG TARGETARCH TARGETVARIANT GIT_VERSION CA_CERTIFICATES_VERSION
RUN set -eu; \
    case "$TARGETARCH$TARGETVARIANT" in \
      amd64) a=x86_64 ;; arm64|arm64v8) a=aarch64 ;; armv7) a=armv7 ;; armv6) a=armhf ;; \
      *) echo "unsupported platform $TARGETARCH$TARGETVARIANT" >&2; exit 1 ;; \
    esac; \
    mkdir -p /r/etc/apk/keys; \
    cp /usr/share/apk/keys/$a/* /r/etc/apk/keys/; \
    cp /etc/apk/repositories /r/etc/apk/repositories; \
    apk add --root /r --arch "$a" --initdb --no-scripts --no-cache \
        "git=$GIT_VERSION" "ca-certificates-bundle=$CA_CERTIFICATES_VERSION"; \
    rm -rf /r/etc/apk /r/var/cache; \
    cp /etc/os-release /etc/alpine-release /r/etc/; \
    mkdir -p /r/usr/share/licenses/alpine; \
    awk -F: '$1 == "P" { p = $2 } $1 == "V" { v = $2 } $1 == "L" { print p "\t" v "\t" substr($0, 3) }' \
        /r/lib/apk/db/installed | sort > /r/usr/share/licenses/alpine/packages.tsv; \
    test ! -e /r/bin/sh; \
    test -z "$(find /r -name busybox -o -name sh -o -name ash -o -name bash)"

# Files every image needs: /tmp as mount point, root as the only user.
FROM --platform=$BUILDPLATFORM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e AS base-files
RUN set -eu; \
    mkdir -p /out/etc /out/tmp; chmod 1777 /out/tmp; \
    echo 'root:x:0:0:root:/tmp:/nonexistent' > /out/etc/passwd; \
    echo 'root:x:0:' > /out/etc/group

# --- Images ------------------------------------------------------------------------------

FROM scratch AS agent
ARG VERSION COMMIT
COPY --from=base-files /out/ /
COPY --from=docker /out/ /
COPY build/licenses/docker-cli/ /usr/share/licenses/docker-cli/
COPY build/licenses/docker-compose/ /usr/share/licenses/docker-compose/
COPY --from=buildx /out/ /
COPY build/licenses/docker-buildx/ /usr/share/licenses/docker-buildx/
# The CA certificates, for the server's public certificate (stage A3); only the bundle file of
# the Alpine package, not the package itself.
COPY --from=git /r/etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY build/licenses/ca-certificates-bundle/ /usr/share/licenses/ca-certificates-bundle/
COPY --from=go-agent /out/ /
LABEL org.opencontainers.image.title="rosdock-agent" \
      org.opencontainers.image.description="rosdock agent: runs on every managed Docker host" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.source="https://github.com/rosdock/rosdock" \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.revision="$COMMIT"
USER 0:0
ENTRYPOINT ["/usr/local/bin/rosdock-agent"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 CMD ["/usr/local/bin/rosdock-agent", "healthcheck"]

FROM scratch AS server
ARG VERSION COMMIT
COPY --from=base-files /out/ /
COPY --from=git /r/ /
COPY --from=docker /out/ /
COPY --from=sops /out/ /
COPY --from=gitleaks /out/ /
COPY --from=buildx /out/ /
COPY build/licenses/ /usr/share/licenses/
COPY --from=web /out/ /
COPY --from=go-server /out/ /
LABEL org.opencontainers.image.title="rosdock-server" \
      org.opencontainers.image.description="rosdock server: UI, API, repository and hub for the agents" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.source="https://github.com/rosdock/rosdock" \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.revision="$COMMIT"
USER 0:0
ENTRYPOINT ["/usr/local/bin/rosdock-server"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 CMD ["/usr/local/bin/rosdock-server", "healthcheck"]
