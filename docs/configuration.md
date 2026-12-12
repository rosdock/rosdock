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
| `ROSDOCK_CORE_DATA_DIR` | server | `/data` | path | – | Data directory of the server: database, later the repository, keys and job logs. Mount a volume here. rosdock creates its files with mode 0600 and refuses a directory that others may write to. |
| `ROSDOCK_HTTP_PORT` | server | `8080` | 1–65535 | – | TCP port of the UI, the APIs, `/healthz` and the agent endpoints. Plain HTTP: TLS is done by the reverse proxy in front of rosdock. |
| `ROSDOCK_HTTP_UI_URL` | server | – | `https://…`, `http://…` | – | **Required.** Address of the UI as the browser sees it, for example `https://rosdock.example.com`. The UI port answers only requests for this host name (except `/healthz` and the agent endpoints), and the browser's `Origin` must match it. `http://` only for `localhost` and loopback addresses. |
| `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` | server | – | IP ranges | – | Addresses of the reverse proxy or login proxy in front of rosdock, comma-separated (`172.18.0.5` or `172.18.0.0/16`). Only from these addresses rosdock reads `X-Forwarded-For` for the client address and, in mode `proxy`, the user header. Required in mode `proxy`. Use the proxy's single address: anything else in a wider range can set these headers too. |
| `ROSDOCK_AUTH_MODE` | server | `password` | `password`, `proxy` | – | How users log in: `password` (rosdock's own login with one password and optional TOTP) or `proxy` (a login proxy such as Authentik, Authelia or oauth2-proxy in front of rosdock passes the user name in a header). |
| `ROSDOCK_AUTH_PASSWORD` | server | – | text | yes, also `ROSDOCK_AUTH_PASSWORD_FILE` | The login password, at least 16 characters. rosdock hashes it at start and keeps only the hash. Set exactly one of this and `ROSDOCK_AUTH_PASSWORD_HASH` in mode `password`; in mode `proxy` it is used only to reconfirm dangerous actions. |
| `ROSDOCK_AUTH_PASSWORD_HASH` | server | – | text | yes, also `ROSDOCK_AUTH_PASSWORD_HASH_FILE` | Hash of the login password instead of the password itself: argon2id or bcrypt, created with `rosdock-server password-hash`. |
| `ROSDOCK_AUTH_TOTP_SECRET` | server | – | text | yes, also `ROSDOCK_AUTH_TOTP_SECRET_FILE` | TOTP secret (Base32, at least 160 bits), created with `rosdock-server totp-secret`. If set, login and reconfirmation also need a one-time code. Strongly recommended, and in mode `proxy` the real protection of dangerous actions. |
| `ROSDOCK_AUTH_PROXY_USER_HEADER` | server | – | text | – | Header in which the login proxy passes the user name, for example `X-authentik-username` (Authentik) or `Remote-User` (Authelia). Required in mode `proxy`, no default. A request without it gets 403. |
| `ROSDOCK_AUTH_SESSION_IDLE_HOURS` | server | `12` | 1–720 | – | A session ends after this many hours without activity. Shorter is safer: a stolen session cookie can reveal hidden values and open a shell without reconfirmation. |
| `ROSDOCK_DOCKER_HOST_URL` | agent | `unix:///var/run/docker.sock` | `unix://…` | – | Docker socket. Only local Unix sockets (`unix:///path`): rosdock never talks to Docker over the network. |
| `ROSDOCK_AUDIT_RETENTION_DAYS` | server | `7` | 0–36500 | – | Days the audit log keeps its entries; `0` keeps them forever. Old entries are removed at start and once a day. The Git history is not touched. |
| `ROSDOCK_LOG_LEVEL` | server, agent | `warn` | `error`, `warn`, `info`, `debug` | – | Lowest level written to the console. `warn` prints one start line and then only warnings and errors. `debug` follows every step and is shown in the start line, so that it does not stay on by accident. |
| `ROSDOCK_LOG_FORMAT` | server, agent | `text` | `text`, `json` | – | Format of the console lines: `text` (key=value) or `json` (one object per line). |
| `ROSDOCK_UI_DEFAULT_LANGUAGE` | server | `en` | text | – | Language of the UI when the browser asks for none that rosdock has. Each user can switch the language in the UI. The value must name a language file of the UI, such as `en` or `de`. |

<!-- END GENERATED: variables -->
