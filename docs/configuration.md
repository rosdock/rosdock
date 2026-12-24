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
| `ROSDOCK_CORE_DATA_DIR` | server, agent | `/data` | path | – | Data directory. Server: database, repository, keys and job logs. Agent: its key, its name and the pinned server key; use a named volume, never a directory inside the stacks directory. Mount a volume here. rosdock creates its files with mode 0600 and refuses a directory that others may write to. |
| `ROSDOCK_CORE_HOST_NAME` | server | – | text | – | **Required.** Name of the server's own host, a lowercase DNS name such as `rosdock.example.org`. The server shows and manages it like an agent; no agent can have this name. |
| `ROSDOCK_CORE_COLLECT_INTERVAL_SECONDS` | server | `30` | 5–3600 | – | How often every agent, and the server for its own host, reads containers, networks, volumes and images from Docker. Changes that Docker reports as events are sent at once in addition. The server gives the value to the agents. |
| `ROSDOCK_CORE_DISK_USAGE_INTERVAL_SECONDS` | server | `3600` | 60–604800 | – | How often the sizes of volumes and images are read (Docker's `system/df`). This call is costly on hosts with many volumes. The server gives the value to the agents. |
| `ROSDOCK_CORE_METRICS_RETENTION_DAYS` | server | `7` | 1–3650 | – | Days the server keeps the metrics and the history of container starts and stops. Old days go as a whole. |
| `ROSDOCK_CORE_METRICS_INTERVAL_SECONDS` | server | `60` | 10–3600 | – | How often every agent, and the server for its own host, measures CPU, memory, network and disk of the containers (Docker's `stats`). The values of the containers are kept as the mean and maximum of 5 minutes. The server gives the value to the agents. |
| `ROSDOCK_CORE_METRICS_BUFFER_HOURS` | server | `24` | 1–87600 | – | Hours an agent keeps its measured values on its own disk while it cannot reach the server; it sends them later, oldest first. At most the days of ROSDOCK_CORE_METRICS_RETENTION_DAYS. The buffer of an agent never grows past 64 MiB. The server gives the value to the agents. |
| `ROSDOCK_HTTP_PORT` | server | `8080` | 1–65535 | – | TCP port of the UI, the APIs, `/healthz` and the agent endpoints. Plain HTTP: TLS is done by the reverse proxy in front of rosdock. |
| `ROSDOCK_HTTP_AGENT_PORT` | server | `0` | 0–65535 | – | Optional second TCP port that serves only the agent endpoints `/agent/v1/` and nothing else, under every host name. Point agent-only addresses of the reverse proxy here (VPN names, LAN addresses). `0` switches it off. |
| `ROSDOCK_HTTP_UI_URL` | server | – | `https://…`, `http://…` | – | **Required.** Address of the UI as the browser sees it, for example `https://rosdock.example.com`. The UI port answers only requests for this host name (except `/healthz` and the agent endpoints), and the browser's `Origin` must match it. `http://` only for `localhost` and loopback addresses. |
| `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` | server | – | IP ranges | – | Addresses of the reverse proxy or login proxy in front of rosdock, comma-separated (`172.18.0.5` or `172.18.0.0/16`). Only from these addresses rosdock reads `X-Forwarded-For` for the client address and, in mode `proxy`, the user header. Required in mode `proxy`. Use the proxy's single address: anything else in a wider range can set these headers too. |
| `ROSDOCK_AUTH_MODE` | server | `password` | `password`, `proxy` | – | How users log in: `password` (rosdock's own login with one password and optional TOTP) or `proxy` (a login proxy such as Authentik, Authelia or oauth2-proxy in front of rosdock passes the user name in a header). |
| `ROSDOCK_AUTH_PASSWORD` | server | – | text | yes, also `ROSDOCK_AUTH_PASSWORD_FILE` | The login password, at least 16 characters. rosdock hashes it at start and keeps only the hash. Set exactly one of this and `ROSDOCK_AUTH_PASSWORD_HASH`. Mode `password` only; in mode `proxy` the login proxy protects rosdock (D-111). |
| `ROSDOCK_AUTH_PASSWORD_HASH` | server | – | text | yes, also `ROSDOCK_AUTH_PASSWORD_HASH_FILE` | Hash of the login password instead of the password itself: argon2id or bcrypt, created with `rosdock-server password-hash`. |
| `ROSDOCK_AUTH_TOTP_SECRET` | server | – | text | yes, also `ROSDOCK_AUTH_TOTP_SECRET_FILE` | TOTP secret (Base32, at least 160 bits), created with `rosdock-server totp-secret`. If set, login and reconfirmation also need a one-time code. Strongly recommended. Mode `password` only; in mode `proxy` the second factor belongs to the login proxy (D-111). |
| `ROSDOCK_AUTH_PROXY_USER_HEADER` | server | – | text | – | Header in which the login proxy passes the user name, for example `X-authentik-username` (Authentik) or `Remote-User` (Authelia). Required in mode `proxy`, no default. A request without it gets 403. |
| `ROSDOCK_AUTH_PROXY_LOGOUT_URL` | server | – | `https://…`, `http://…` | – | Sign-out address of the login proxy, for example `https://rosdock.example.com/outpost.goauthentik.io/sign_out` (Authentik), `https://rosdock.example.com/oauth2/sign_out` (oauth2-proxy) or `https://auth.example.com/logout` (Authelia). `http://` only for `localhost`. Mode `proxy` only. If set, the UI shows a sign-out button: it ends the session in rosdock, then opens this address. Without it there is no button (D-111). |
| `ROSDOCK_AUTH_SESSION_IDLE_HOURS` | server | `12` | 1–720 | – | A session ends after this many hours without activity. Shorter is safer: a stolen session cookie can reveal hidden values and open a shell without reconfirmation. |
| `ROSDOCK_AGENT_SERVER_URLS` | server, agent | – | list of `https://…`, `http://…` | – | Addresses of the server, comma-separated, the preferred one first. Agent: required; it uses the first address that works and goes back to an earlier one when it works again. Server: the list that goes into new invites; without it, `ROSDOCK_HTTP_UI_URL`. `http://` only with `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED`. |
| `ROSDOCK_AGENT_SERVER_CA_FILE` | agent | – | path | – | Certificates of a private CA (PEM) that the agent accepts for the server's addresses, in addition to the public ones. The cleaner way for addresses such as `https://192.168.88.1` than switching the check off. |
| `ROSDOCK_AGENT_INVITE_TOKEN` | agent | – | text | yes, also `ROSDOCK_AGENT_INVITE_TOKEN_FILE` | Invite token from the server (`rdi1.…`), only for the first start. Once the agent is enrolled it is no longer used: delete the file and remove the variable; while it is set, the agent warns at start. A missing file is no error then. |
| `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED` | agent | `false` | `true`, `false` | – | Allow `http://` addresses of the server. Every message stays signed and encrypted, but anyone on the way sees paths, sizes and times. Only for tests; the agent warns at start and every hour. |
| `ROSDOCK_AGENT_INSECURE_TLS_ENABLED` | agent | `false` | `true`, `false` | – | Do not check the certificate of the server's addresses, for example for a self-signed certificate at `https://192.168.88.1`. No protection depends on it: every message is signed and encrypted with the pinned server key. Anyone on the way sees paths, sizes and times and can block. The agent warns at start and every hour; `ROSDOCK_AGENT_SERVER_CA_FILE` is the cleaner way. |
| `ROSDOCK_AGENT_POLL_TIMEOUT_SECONDS` | server | `55` | 10–300 | – | How long the server holds an agent's long poll open when there is nothing to do. Keep it below the timeouts of proxies and NAT on the way; the server tells every agent the value. |
| `ROSDOCK_AGENT_STALE_AFTER_SECONDS` | server | `120` | 30–86400 | – | An agent without contact for this long counts as delayed. Must be longer than the poll timeout plus 15 seconds. |
| `ROSDOCK_AGENT_DEAD_AFTER_SECONDS` | server | `300` | 60–604800 | – | An agent without contact for this long counts as unreachable: red, at the top of the overview and counted in the navigation. Also the grace period after a server start. Must be longer than `ROSDOCK_AGENT_STALE_AFTER_SECONDS`. |
| `ROSDOCK_DOCKER_HOST_URL` | server, agent | `unix:///var/run/docker.sock` | `unix://…` | – | Docker socket. Only local Unix sockets (`unix:///path`): rosdock never talks to Docker over the network. The server reads its own host (`ROSDOCK_CORE_HOST_NAME`) through it. |
| `ROSDOCK_DOCKER_STACKS_DIR` | server, agent | `/opt/docker` | path | – | The folder of the host that holds your stacks, one folder with a Compose file for each, as `/opt/docker/<stack>/compose.yaml`. Mount it at the same path: `/opt/docker:/opt/docker`. rosdock shows the files there, compares them with its repository and deploys into it; mounted read-only (`:ro`) it does not deploy; without the mount it shows only what Docker tells. It must not contain the data directory, nor lie in it. |
| `ROSDOCK_REPO_REMOTE_URL` | server | – | `https://…` | – | Optional Git remote of the repository, `https://` only, for example `https://git.example.org/ops/rosdock.git`. The server fetches from it and pushes to it; agents never talk to it. Needs a token: `ROSDOCK_REPO_REMOTE_TOKEN_FILE`, or `ROSDOCK_REPO_REMOTE_TOKEN`. |
| `ROSDOCK_REPO_REMOTE_TOKEN` | server | – | text | yes, also `ROSDOCK_REPO_REMOTE_TOKEN_FILE` | Access token for the Git remote with the right to read and write the repository. It reaches git only as a header of the one call, never in arguments, files or logs. |
| `ROSDOCK_REPO_REMOTE_USER` | server | `rosdock` | text | – | User name sent with the token. Most Git hosts ignore it for access tokens; GitLab deploy tokens need their own user name. |
| `ROSDOCK_REPO_REMOTE_CA_FILE` | server | – | path | – | Certificates of a private CA (PEM) for a Git remote whose certificate no public CA issued. The certificate of the remote is always checked. |
| `ROSDOCK_REPO_BRANCH` | server | `main` | text | – | Branch of the repository that rosdock works on. Only this branch is fetched from the remote. |
| `ROSDOCK_REPO_POLL_INTERVAL_MINUTES` | server | `15` | 0–1440 | – | Every this many minutes the server fetches changes from the remote; `0` only on demand ("Fetch now" in the UI) and before every commit. Changes from the remote, also revocations by deleting a key file there, take effect only after a fetch; actions in the UI and the API take effect at once. |
| `ROSDOCK_REPO_COMMIT_LANGUAGE` | server | `en` | text | – | Language of the commit messages rosdock writes, from the same translation files as the UI, for example `de`. |
| `ROSDOCK_SECRETS_REPO_MODE` | server | `encrypted` | `encrypted`, `off`, `plaintext` | – | How `.env` files are kept in the repository. `encrypted`: encrypted with sops and age, the names stay readable (recommended; set up under *Settings → Encryption*). `off`: rosdock does not put them into the repository, and so it does not deploy a stack whose `.env` is only on the host: rosdock passes Compose only the `.env` from the repository (`--env-file`), so the stack would get none of its variables. `plaintext`: readable for everybody who can read the repository; only for tests. |
| `ROSDOCK_SECRETS_AGE_KEY` | server | – | text | yes, also `ROSDOCK_SECRETS_AGE_KEY_FILE` | The age key that decrypts the `.env` files of the repository (`AGE-SECRET-KEY-PQ-1…`). Only needed to use a key of your own or to put it into a file of your choice. Without it, rosdock creates a key on the page *Settings → Encryption* and keeps it as `keys/age.key` in the data directory. |
| `ROSDOCK_AUDIT_RETENTION_DAYS` | server | `7` | 0–36500 | – | Days the audit log keeps its entries; `0` keeps them forever. Old entries are removed at start and once a day. Ended jobs stay as long, those of the DNS check by the agents only one to two days. The Git history is not touched. |
| `ROSDOCK_LOG_LEVEL` | server, agent | `warn` | `error`, `warn`, `info`, `debug` | – | Lowest level written to the console. `warn` prints one start line and then only warnings and errors. `debug` follows every step and is shown in the start line, so that it does not stay on by accident. |
| `ROSDOCK_LOG_FORMAT` | server, agent | `text` | `text`, `json` | – | Format of the console lines: `text` (key=value) or `json` (one object per line). |
| `ROSDOCK_NET_DNS_CHECK_CA_FILE` | server | – | path | – | Certificates of a private CA (PEM) for DNS servers of the DNS check that are asked over TLS or HTTPS with a certificate no public CA issued. Their certificate is always checked. |
| `ROSDOCK_UI_DEFAULT_LANGUAGE` | server | `en` | text | – | Language of the UI when the browser asks for none that rosdock has. Each user can switch the language in the UI. The value must name a language file of the UI, such as `en` or `de`. |
| `ROSDOCK_UI_DEFAULT_TIMEZONE_MODE` | server | `browser` | `browser`, `server`, `host` | – | Time zone in which the UI shows times, until someone chooses another one in the UI: `browser`, `server` (from `TZ`, UTC without it) or `host` (`timezone` in `_rosdock.yml`, else the UTC offset that Docker reports). Stored and sent is always UTC. |

<!-- END GENERATED: variables -->
