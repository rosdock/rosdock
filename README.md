# rosdock

*Deutsch: [README.de.md](README.de.md)*

rosdock manages Docker Compose stacks on many hosts from one Git repository: a server with the UI, and a small agent on every Docker host that connects to the server on its own.

**Status: under construction.** This is the rebuild in Go, stage B1: the server has its UI (English and German, installable as an app) with sign-in, the audit log and the settings, its repository with an optional Git remote, and machine tokens for Ansible and monitoring. Agents are invited in the UI, on the server's command line or through the API, enroll with their own key and keep a long poll to the server; the server shows whether each is reachable. Every agent and the server's own host report everything Docker tells about their containers, volumes, images and networks, with secrets hidden; a click reveals a hidden value. The host pages show this with the history of starts and stops, in the time zone of the browser, the server or the host, and draw the networks of a host as a graph with an IP plan. Each host lists its reverse proxies and routes with where they can be reached from and what protects them; a route open to the internet stands out in red, and the graph shows the internet as a cloud. How hosts are connected to the internet is set in the UI. The start page groups the hosts by site; machines hold the hosts that run on them; Ctrl+K searches everything. Findings show what may need a look on each host, such as a port past the reverse proxy or a network in a forbidden range, each with what to do; one meant to be so is hidden with a reason ([docs/findings.md](docs/findings.md)). The server asks the registries which containers have a newer image or a higher version and shows the command to update each stack ([docs/updates.md](docs/updates.md)). The network map of one host or many can be exported as SVG, PNG or JSON, anonymised if you like, to show it to someone ([docs/export.md](docs/export.md)). A short task list keeps what is still to do, one Markdown file per task in the repository, with steps to check off and a button at every finding ([docs/tasks.md](docs/tasks.md)). Stacks of a host are taken over into the repository, `.env` files only encrypted and the rest checked for passwords first ([docs/repository.md](docs/repository.md)). Editing and deploying stacks comes in the next stages. The plan is in [docs/architecture.md](docs/architecture.md), the threat model in [docs/security/threat-model.md](docs/security/threat-model.md).

## Licence

rosdock is licensed under the [MIT licence](LICENSE). Libraries and programs from others are listed with version and licence in [THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES); every image carries their licence texts under `/usr/share/licenses/`. Why each dependency is there: [docs/dependencies.md](docs/dependencies.md).

## Images

| Image | Contains | Size (amd64) |
|---|---|---|
| `rosdock-server` | `rosdock-server` with the UI, Docker CLI with Compose and buildx, git, sops, gitleaks | 340 MB |
| `rosdock-agent` | `rosdock-agent`, Docker CLI with Compose and buildx | 199 MB |

The size is what `docker image inspect` reports with the containerd image store: the unpacked files plus the packed layers that containerd keeps as well (for the agent about 147 MB and 52 MB). Most of it are the programs rosdock calls, unpacked: Docker CLI 35 MB, Compose 34 MB, buildx 68 MB (so that Compose builds with BuildKit), sops 51 MB, gitleaks about 20 MB, git with its libraries 18 MB; `rosdock-server` itself, with the UI, SQLite and the time zone data, is 16 MB. CI fails if an image grows beyond 350 MB (server) or 210 MB (agent); the CI on GitHub, which counts only the unpacked files, fails beyond 260 MB (server) or 210 MB (agent). Both images are built `FROM scratch` and contain no shell. Platforms: `linux/amd64`, `linux/arm64`, `linux/arm/v7`, `linux/arm/v6`.

The images are on GitHub's registry, built and signed there from this repository (architecture D-136). Tags: `X.Y.Z` (a version, fixed), `X.Y` (the newest fix of a version), `latest` (the newest version) and `dev` (the newest published development state). A version image is built from the git tag `vX.Y.Z`, `dev` from the branch `main`; the signature check below accepts exactly these two. The first version is `0.1.0`, a preview: it shows what runs on your Docker hosts, but does not manage stacks yet. Use `0.1` to get its fixes.

```
ghcr.io/rosdock/rosdock-server:0.1
ghcr.io/rosdock/rosdock-agent:0.1
```

They are signed with cosign without a key: the signature names the workflow of this repository that built the image, and each image has a SLSA provenance that names the commit. Check the signature before the first start, with cosign 3 or later:

```
cosign verify ghcr.io/rosdock/rosdock-server:0.1 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github\.com/rosdock/rosdock/\.github/workflows/images\.yml@refs/(heads/main|tags/v[0-9]+\.[0-9]+\.[0-9]+)$'
```

The same for `rosdock-agent`. The provenance can be checked with `gh attestation verify oci://ghcr.io/rosdock/rosdock-server:0.1 --owner rosdock`.

`:0.1` moves to every fix of 0.1, `:latest` to every new version and `:dev` with every publication, so a later `docker compose pull` fetches a newer image than the one you checked. To stay on what you checked, use `X.Y.Z` or the digest that `cosign verify` prints (`image: ghcr.io/rosdock/rosdock-server@sha256:…`).

Or build them yourself:

```
docker buildx build --target server -t rosdock-server:dev .
docker buildx build --target agent  -t rosdock-agent:dev  .
```

## Running

Compose examples with the required hardening and health checks, for rosdock's own folder `/opt/rosdock` with the data in `./data` and a network of their own (architecture D-91): [examples/server](examples/server/compose.yaml), [examples/agent](examples/agent/compose.yaml). All settings are environment variables: [docs/configuration.md](docs/configuration.md). Setting up agents, also with Ansible: [docs/agents.md](docs/agents.md). The repository and its Git remote: [docs/repository.md](docs/repository.md).

```
docker exec rosdock-server rosdock-server config        # effective configuration
docker exec rosdock-server rosdock-server agent invite nas.example.org   # invite an agent
docker exec rosdock-agent rosdock-agent healthcheck     # what the health check sees
```

## Sign-in

`ROSDOCK_AUTH_MODE` has two values (details in [docs/configuration.md](docs/configuration.md)):

- `password` (default): one password, no user names. Put it into a file and set `ROSDOCK_AUTH_PASSWORD_FILE` (at least 16 characters; rosdock never creates one), or a hash from `rosdock-server password-hash`. One-time codes (TOTP) are optional and strongly recommended: `rosdock-server totp-secret` prints a secret, and for the authenticator app the key in groups of four, a QR code to scan (on a terminal) and the `otpauth://` address; only the secret goes to standard output, so `(umask 077 && docker run --rm ghcr.io/rosdock/rosdock-server:0.1 totp-secret > secrets/totp)` writes just the secret into the file. Set it as `ROSDOCK_AUTH_TOTP_SECRET_FILE`.
- `proxy`: a login proxy in front of rosdock signs people in and passes the user name in a header. rosdock accepts the header only from `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` and refuses every request without it.

| Login proxy | `ROSDOCK_AUTH_PROXY_USER_HEADER` | rosdock behind it |
|---|---|---|
| Authelia (with Traefik) | `Remote-User` | middlewares `rosdock-no-user@docker,authelia@docker` |
| authentik (forward auth with Traefik) | `X-authentik-username` | middlewares `rosdock-no-user@docker,authentik@docker` |
| oauth2-proxy (as reverse proxy) | `X-Forwarded-Preferred-Username` or `X-Forwarded-User` | `--upstream=http://rosdock-server:8080/` |

The complete examples, what the login proxy has to do, and what each one offers for `/api/confirm/`, where dangerous actions are confirmed: [docs/login-proxy.md](docs/login-proxy.md). In mode `proxy` the login proxy alone protects rosdock: require a second factor there. rosdock then asks for no password or one-time code of its own, and refuses to start with them (D-111). `ROSDOCK_AUTH_PROXY_LOGOUT_URL` adds a sign-out button.

## Development

Linux hosts with Docker Engine are the only target; Windows is not supported. The server embeds the UI from `web/dist/ui` and does not start without it, so build the UI first (Node 24 or later; `npm ci` runs no install scripts, see `web/.npmrc`):

```
cd web && npm ci && npm run build && cd ..
```

Tests need Linux, and git with `git-http-backend` for the repository tests, for example in a container:

```
docker run --rm -v "$PWD:/src" -w /src golang:1.27.5-alpine3.25 sh -c "apk add -q git git-daemon && go test ./..."
```

The UI has its own checks in `web/`: `npm run lint` (also finds fixed texts, `v-html` and `innerHTML`), `npm run typecheck`, `npm test`, `npm run check:i18n` (keys, arguments and plural forms of every language), `npm run check:licenses`. The end-to-end tests run against a server built with the UI, in the Playwright image the CI uses; the server's own host is a replay of the recorded Docker of `internal/dockerapi/dockertest/lxc` (`web/e2e/docker-replay.mjs`):

```
CGO_ENABLED=0 go build -o web/rosdock-server ./cmd/rosdock-server
docker run --rm --ipc=host -v "$PWD:/src" -w /src/web -e E2E_SERVER_BIN=/src/web/rosdock-server -e CI=1 \
  mcr.microsoft.com/playwright:v1.66.0-noble npx playwright test
```

Generated files, checked by CI:

- `docs/configuration*.md`: `go test ./internal/config -run TestDocs -update`
- `THIRD_PARTY_LICENSES`: `go run ./tools/thirdparty write`
- `build/checksums.txt` after a version change in the `Dockerfile`: `go run ./tools/pins`, then review the diff

Development happens in a separate main repository; this one receives its published state (architecture D-134). Its CI runs the full chain of checks, tests, images and an AI review on every pull request before it is merged (D-90). Here on GitHub, every push and pull request runs the tests and CodeQL, and a published state builds the images (D-136, D-137). Contributions: see `CONTRIBUTING.md`.

The UI is built from the components of its design system: [docs/design.md](docs/design.md), with a pattern page for `npm run dev`.

Each stage ends with a security review in [docs/security/reviews/](docs/security/reviews/).
