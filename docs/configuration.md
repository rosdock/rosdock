# Configuration

*Deutsch: [configuration.de.md](configuration.de.md)*

rosdock is configured only through environment variables. `rosdock-server` and `rosdock-agent` read the same scheme; the table says which program uses which variable. A variable appears here from the stage that uses it (architecture D-35).

## Checks at start

- An unknown `ROSDOCK_*` variable stops the start, with the closest valid name as a suggestion. A typo is never silently ignored.
- A variable of the other program also stops the start (for example `ROSDOCK_HTTP_PORT` at the agent).
- An invalid or empty value stops the start. Every problem is printed on its own line, all at once.
- Variables of other programs keep their usual names: `HTTPS_PROXY`, `NO_PROXY`, `TZ`.

## Secrets

Every secret exists twice: `NAME_FILE` (recommended) names a file that holds the value, `NAME` holds the value directly and causes a warning at start. Setting both stops the start. The file must be given with an absolute path, must be a regular file of at most 64 KiB and must not be empty; one trailing line break is removed. Secrets never appear in the output of `config`, in logs or in error messages.

## Show the effective configuration

```
docker exec rosdock-server rosdock-server config
docker exec rosdock-agent rosdock-agent config
```

Each line shows `NAME=VALUE` and the source: `default`, `variable` or `file <path>`. Secrets are shown as `***`.

## Naming scheme

`ROSDOCK_<AREA>_<NAME>[_<UNIT>][_FILE]`

- Exactly one area from a fixed list: `CORE`, `HTTP`, `AUTH`, `AGENT`, `DOCKER`, `REPO`, `SECRETS`, `QUEUE`, `AUDIT`, `LOG`, `UPDATE`, `REGISTRY`, `NET`, `VIEW`, `UI`, `PROMETHEUS`. A new area is added only with a reason in this document.
- Time and size carry their unit: `_SECONDS`, `_MINUTES`, `_HOURS`, `_DAYS`, `_BYTES`.
- Yes/no ends in `_ENABLED` and takes `true` or `false`, always phrased positively.
- Lists are plural and separated by commas; spaces are ignored.
- Selection values are lowercase and the variable ends in `_MODE`. **Exception:** `ROSDOCK_LOG_LEVEL` and `ROSDOCK_LOG_FORMAT` keep the names that "level" and "format" have everywhere else (architecture D-38).
- Addresses end in `_URL`, ranges in `_CIDR`/`_CIDRS`, directories in `_DIR`, files in `_FILE`.
- The same name in server and agent when it means the same.

A test in `internal/config` checks every rule. The table below is generated from the single source in `internal/config/vars.go`; CI fails if it is out of date. To regenerate it:

```
go test ./internal/config -run TestDocs -update
```

## Variables

<!-- BEGIN GENERATED: variables (go test ./internal/config -run TestDocs -update) -->

| Variable | Program | Default | Values | Secret | Description |
|---|---|---|---|---|---|
| `ROSDOCK_HTTP_PORT` | server | `8080` | 1–65535 | – | TCP port of the UI, the APIs, `/healthz` and the agent endpoints. Plain HTTP: TLS is done by the reverse proxy in front of rosdock. |
| `ROSDOCK_LOG_LEVEL` | server, agent | `warn` | `error`, `warn`, `info`, `debug` | – | Lowest level written to the console. `warn` prints one start line and then only warnings and errors. `debug` follows every step and is shown in the start line, so that it does not stay on by accident. |
| `ROSDOCK_LOG_FORMAT` | server, agent | `text` | `text`, `json` | – | Format of the console lines: `text` (key=value) or `json` (one object per line). |
| `ROSDOCK_DOCKER_HOST_URL` | agent | `unix:///var/run/docker.sock` | `unix://…` | – | Docker socket. Only local Unix sockets (`unix:///path`): rosdock never talks to Docker over the network. |

<!-- END GENERATED: variables -->
