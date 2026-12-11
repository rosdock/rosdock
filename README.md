# rosdock

*Deutsch: [README.de.md](README.de.md)*

rosdock manages Docker Compose stacks on many hosts from one Git repository: a server with the UI, and a small agent on every Docker host that connects to the server on its own.

**Status: under construction.** This is the rebuild in Go, stage A1 (skeleton): both programs start, read their configuration, log and report their health. Nothing else works yet. The plan is in [docs/architecture.md](docs/architecture.md), the threat model in [docs/security/threat-model.md](docs/security/threat-model.md).

## Licence

rosdock is licensed under the [MIT licence](LICENSE). Libraries and programs from others are listed with version and licence in [THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES); every image carries their licence texts under `/usr/share/licenses/`. Why each dependency is there: [docs/dependencies.md](docs/dependencies.md).

## Images

| Image | Contains | Size (amd64, unpacked) |
|---|---|---|
| `rosdock-server` | `rosdock-server`, Docker CLI with Compose, git, sops | 202 MB |
| `rosdock-agent` | `rosdock-agent`, Docker CLI with Compose | 103 MB |

Most of it are the programs rosdock calls: Docker CLI 35 MB, Compose 34 MB, sops 52 MB, git with its libraries 18 MB; rosdock itself is 8 MB. CI fails if an image grows beyond 225 MB (server) or 115 MB (agent). Both images are built `FROM scratch` and contain no shell. Platforms: `linux/amd64`, `linux/arm64`, `linux/arm/v7`, `linux/arm/v6`.

The images are not published yet. Build them yourself:

```
docker buildx build --target server -t rosdock-server:dev .
docker buildx build --target agent  -t rosdock-agent:dev  .
```

## Running

Compose examples with the required hardening and health checks: [examples/server](examples/server/compose.yaml), [examples/agent](examples/agent/compose.yaml). All settings are environment variables: [docs/configuration.md](docs/configuration.md).

```
docker exec rosdock-server rosdock-server config        # effective configuration
docker exec rosdock-agent rosdock-agent healthcheck     # what the health check sees
```

## Development

Linux hosts with Docker Engine are the only target; Windows is not supported. Tests need Linux, for example in a container:

```
docker run --rm -v "$PWD:/src" -w /src golang:1.27.5-alpine3.25 go test ./...
```

Generated files, checked by CI:

- `docs/configuration*.md`: `go test ./internal/config -run TestDocs -update`
- `THIRD_PARTY_LICENSES`: `go run ./tools/thirdparty list > THIRD_PARTY_LICENSES`
- `build/checksums.txt` after a version change in the `Dockerfile`: `go run ./tools/pins`, then review the diff

Each stage ends with a security review in [docs/security/reviews/](docs/security/reviews/).
