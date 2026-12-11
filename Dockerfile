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

# --- Go programs -------------------------------------------------------------------------

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.25@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS go-base
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-mod=readonly GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY tools/ tools/
COPY build/build-go.sh build/
COPY LICENSE THIRD_PARTY_LICENSES ./

FROM go-base AS go-server
ARG TARGETOS TARGETARCH TARGETVARIANT VERSION COMMIT
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    sh build/build-go.sh rosdock-server

FROM go-base AS go-agent
ARG TARGETOS TARGETARCH TARGETVARIANT VERSION COMMIT
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    sh build/build-go.sh rosdock-agent

# --- Downloaded programs -----------------------------------------------------------------

FROM --platform=$BUILDPLATFORM alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc AS fetch-base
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

# sops: server only. Ready-made for amd64 and arm64; for arm/v7 and arm/v6 built from the
# source of the same version, whose module checksum is pinned in build/checksums.txt (4.1).
FROM go-base AS sops
ARG TARGETARCH TARGETVARIANT SOPS_VERSION
COPY build/checksums.txt /checksums.txt
COPY --chmod=0755 build/fetch.sh /usr/local/bin/fetch
WORKDIR /tmp/dl
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    set -eu; \
    case "$TARGETARCH" in \
      amd64|arm64) \
        fetch "sops-$SOPS_VERSION.linux.$TARGETARCH" "https://github.com/getsops/sops/releases/download/$SOPS_VERSION/sops-$SOPS_VERSION.linux.$TARGETARCH"; \
        install -D -m 0755 "sops-$SOPS_VERSION.linux.$TARGETARCH" /out/usr/local/bin/sops ;; \
      arm) \
        mod="github.com/getsops/sops/v3@$SOPS_VERSION"; \
        want=$(awk -v f="go:$mod" '$2 == f { print $1 }' /checksums.txt); \
        [ -n "$want" ] || { echo "no checksum for go:$mod in build/checksums.txt" >&2; exit 1; }; \
        got=$(go mod download -json "$mod" | awk -F'"' '$2 == "Sum" { print $4 }'); \
        [ "$got" = "$want" ] || { echo "checksum mismatch for $mod: $got" >&2; exit 1; }; \
        cd "$(go env GOMODCACHE)/$mod"; \
        GOOS=linux GOARCH=arm GOARM="${TARGETVARIANT#v}" go build -trimpath -ldflags "-s -w" -o /out/usr/local/bin/sops ./cmd/sops ;; \
      *) echo "unsupported platform $TARGETARCH" >&2; exit 1 ;; \
    esac

# git with its libraries and the CA certificates from Alpine packages (D-36): installed for
# the target architecture into an empty root, without running any package script. apk checks
# the signatures of the index and the packages. The package list with versions and licences
# goes into the image; their licence texts come from build/licenses. /etc/os-release lets
# scanners such as Trivy find the packages and their security fixes.
FROM --platform=$BUILDPLATFORM alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc AS git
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
FROM --platform=$BUILDPLATFORM alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc AS base-files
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
COPY build/licenses/ /usr/share/licenses/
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
