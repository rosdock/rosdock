# rosdock architecture

Status: **written in stage 0, changed in stages A1, A2, A3, A4, G1 and V1** (D-32 to D-138). This document fixes the agent ↔ server protocol, the data model and the list of endpoints. Later stages refine it and record every change in their security review (`docs/security/reviews/<stage>.md`).

German translation: [architecture.de.md](architecture.de.md). Threat model: [security/threat-model.md](security/threat-model.md).

Section numbers in parentheses, such as (5.3) or (6.15), refer to the specification of the project, which is not published. Decisions taken while writing this document are listed as D-1 … in [section 12](#12-decisions); questions for later stages are listed as O-1 … in [section 13](#13-open-points).

---

## 1. Scope

rosdock shows Docker hosts and manages their Compose stacks, for any number of hosts. It is designed and tested for 1000 agents per server (7). This document covers:

- the components and where they run (sections 2–4),
- the protocol between agent and server (section 5),
- the data model: repository, `_rosdock.yml`, database, data directories (section 6),
- every HTTP endpoint (section 7),
- the external programs rosdock calls and the Docker API calls it may use (section 8),
- the container setup (section 9) and cross-cutting rules (section 10).

---

## 2. Overview

```
                      fetch / push (HTTPS)                       long poll, deliveries, streams
   Git remote  ◀──────────────────────────  rosdock-server  ◀──────────────────────────────────  rosdock-agent
                                            │  repo (git)         HTTPS, outbound from the agent     │
   registries  ◀── update checks (HTTPS) ───│  sops / age         every message signed (ML-DSA+ECDSA) │ Docker socket
   Prometheus  ◀── queries (optional) ──────│  SQLite             and encrypted (HPKE, post-quantum)  ▼
                                            │  Docker socket (own host)                   /opt/docker/<stack>/
   browser ── HTTPS (session) ─────────────▶│  UI (embedded), /api, /api/confirm                 (deployed copy + data)
   Ansible ── HTTPS (bearer token) ────────▶│  /api/v1
```

- **The agent opens every connection.** The server never connects to an agent and never learns an address or port it could connect to (3).
- **Only the server talks to the Git remote**, and only outbound (`fetch`, `push`). There is no webhook (5.7).
- **The server is also a host.** It collects its own host in-process and runs jobs for it in-process, with the same code as the agent (`ROSDOCK_CORE_HOST_NAME`).
- **The server can be reachable under several addresses.** For example, the UI at `rosdock.example.com`, while agents also reach it at `rosdock.vpn-2.example.de`, `rosdock.vpn2.fritz.box` or `192.168.88.1`. Each agent has an ordered list and uses the first address that works (section 5.15).
- **Two ports, TLS at the reverse proxy.** The UI port serves the UI, the APIs and the agent endpoints, so agents can also deliver through the UI address. An optional agent port serves only the agent endpoints; addresses that lead there offer nothing else (section 5.15).

### 2.1 Programs and images

| Image | Program | Contains | Does not contain |
|---|---|---|---|
| `rosdock-server` | `cmd/rosdock-server` | UI (via `embed`), API, queue, SQLite, `git`, `sops`, Docker CLI with Compose, collector for its own host | – |
| `rosdock-agent` | `cmd/rosdock-agent` | collector, job runner, Docker CLI with Compose | UI, Vue files, SQLite, `git`, `sops`, age key, API |

Command-line subcommands (always with the program name): `rosdock-server password-hash`, `rosdock-server totp-secret`, `rosdock-server age-key show` and `rosdock-server age-key new` (D-152), `rosdock-server agent invite`, `rosdock-server config`, `rosdock-server healthcheck`, `rosdock-agent config`, `rosdock-agent status`, `rosdock-agent healthcheck` (D-33).

`password-hash`, `totp-secret` and both `config` commands work offline. Both `healthcheck` commands only look at the local process: the server's at `127.0.0.1`, the agent's through the state its main loop writes (D-33). `rosdock-server agent invite` asks the running server over the local admin socket (section 7.6), because only the running server may write to the database and the repository (D-16).

### 2.2 Go module layout

One Go module. Shared code lives in `internal/`. A build test checks the import graph of `cmd/rosdock-agent`: it must not reach `internal/server/...`, the embedded UI, SQLite, or the git and sops wrappers (3).

| Package | Purpose | Used by |
|---|---|---|
| `internal/config` | single source of all variables (4.4): name, type, default, area, secret, description en/de; parsing, start checks, `config` output, generated docs | both |
| `internal/logx` | `log/slog` setup, central redaction, suppression of repeated lines (6.16) | both |
| `internal/names` | validation of stack, agent, container, network and volume names | both |
| `internal/safefs` | file access through `os.Root`, size limits, regular files only | both |
| `internal/yamlx` | YAML parsing with limits on size, depth and aliases | both |
| `internal/protocol` | key strings, envelope, HPKE, signatures, message types, limits | both |
| `internal/dockerapi` | Docker client with the allowlist of API calls (section 8.4) | both |
| `internal/collect` | collection of state and metrics, redaction of hidden values (6.18) | both |
| `internal/hostrun` | what runs on one Docker host: the collector (state, changes, disk usage) and the jobs; the agent delivers over the network, the server for its own host in-process (D-87) | both |
| `internal/execx` | runs programs without a shell, with explicit environment and timeout | both |
| `internal/compose` | Compose CLI calls, `compose-go` parsing with path checks | both |
| `internal/agent/...` | enrollment, poller, job runner, deploy, streams, metrics buffer | agent |
| `internal/server/...` | HTTP, auth, audit, store, repo, secrets, trust, queue, hub, state, findings, proxies, updates, metrics, prometheus, export, admin socket | server |
| `web/` | Vue 3, TypeScript, Vite; built files embedded into the server | server |

---

## 3. Server components

The server is one process. Components talk through Go channels and interfaces, not through the network.

| Component | Task | Concurrency |
|---|---|---|
| HTTP server | two listeners: UI port and optional agent port (section 5.15); routes by auth class (section 7), security headers, limits | one goroutine per request |
| Auth | password/TOTP or proxy header, sessions, CSRF, reconfirmation, brute-force limits | in-memory counters, sessions in DB |
| Agent hub | open long polls, delivery of jobs, verification of agent messages, stream relay | one waiter per agent; a new poll replaces the old one |
| State store | latest state per agent (from deliveries), summaries for lists and search | in memory; snapshots persisted on change, debounced |
| Findings | derives findings (6.19) from state, config and metrics | runs on state or config change |
| Queue | queued jobs, policies, time windows, sites, waves, limits (6.10) | one scheduler goroutine |
| Repo worker | every git operation: fetch, rebase, commit, push, reads of commits | **single** worker, one commit per action |
| Secrets | sops calls, composing `.env` per stack, recipients | called by repo worker and job payload rendering |
| Trust | accepted agent keys, age recipients, deploy policies; pending changes from the remote (section 6.3) | changes go through the DB writer |
| DB writer | every SQLite write, batched | **single** writer goroutine, WAL mode |
| Update checker | registry checks (central, each image once), `git ls-remote` for `rosdock.update.git` | rate-limited worker pool |
| Metrics | batched writes into daily tables, daily cleanup | background goroutine, never blocks writes |
| Prometheus | panel queries against `ROSDOCK_PROMETHEUS_URL`, short cache, per-session limit | on request |
| Export | anonymised dataset (6.17) | on request |
| Audit | event codes with parameters (6.14), retention cleanup | writes through the DB writer |
| Event bus | server-sent events to browsers, only changes, only subscribed topics | one goroutine per SSE connection |
| Local host | collector and job runner for `ROSDOCK_CORE_HOST_NAME`, in-process (`internal/hostrun`, D-87) | same code as the agent, without network |
| Admin socket | local Unix socket for `rosdock-server agent invite` | section 7.6 |

## 4. Agent components

| Component | Task |
|---|---|
| Enrollment | first start: create key seed, enroll with the invite token (section 5.6) |
| Poller | long poll, acks, reconnect with backoff and jitter |
| Collector | full state at start, then changes from Docker `events`; `system/df` at most every `ROSDOCK_CORE_DISK_USAGE_INTERVAL_SECONDS` |
| Redaction | replaces hidden values with `***` before anything leaves the host (6.18) |
| Job runner | executes signed jobs; one job per stack at a time; records job IDs (section 5.8) |
| Deployer | writes stack files through `os.Root`, keeps the manifest, runs Compose (6.9) |
| Streams | outbound WebSocket per log or shell session (section 5.13) |
| Metrics buffer | ring buffer on disk, duration from the server (`ROSDOCK_CORE_METRICS_BUFFER_HOURS`, D-126), fixed limit in MB, oldest first on backfill |

---

## 5. Agent ↔ server protocol

### 5.1 Goals

1. Only the server can give an agent a job; only the agent can deliver data under its name (5.3).
2. Nobody between agent and server can read, change, replay or reorder messages, **even with a valid TLS certificate** (D-1). TLS stays mandatory, but no protection depends on it.
3. Every limit is set and checked by the server, whatever the agent does (5.4).
4. Works behind NAT, CGNAT, mobile networks, HTTP proxies and with changing addresses: the agent needs only outbound HTTPS to the server.
5. Content recorded today stays secret even if today's elliptic curves fall later, through a classical attack or a quantum computer (D-25).

### 5.2 Keys

Each party has **one 32-byte seed** from `crypto/rand`. Three keys are derived from it with HKDF-SHA-384, each with its own label (D-10):

| Key | Procedure | HKDF label | Public part |
|---|---|---|---|
| signing key 1 | ML-DSA-87 (FIPS 204, `crypto/mldsa`), private key from a 32-byte seed | `rosdock/1 ml-dsa-87` | 2592 bytes |
| signing key 2 | ECDSA P-384 with SHA-384 (`crypto/ecdsa`), private scalar derived as in FIPS 186-5, appendix A.2.1 | `rosdock/1 ecdsa-p384` | 97 bytes (uncompressed point) |
| encryption key | HPKE KEM MLKEM1024-P384 (hybrid of ML-KEM-1024 and P-384, `crypto/hpke`), private key from a 32-byte seed, which the KEM itself expands with SHAKE256 into the 64-byte ML-KEM-1024 seed and the P-384 key (draft-ietf-hpke-pq) | `rosdock/1 kem` | 1665 bytes |

- **Two signatures, both required.** A message counts only if both verify. It stays unforgeable as long as one of the two procedures holds: ML-DSA against a quantum computer, ECDSA P-384 in case lattices turn out weaker than thought (D-25).
- **Hybrid encryption.** Content stays secret as long as ML-KEM-1024 or P-384 holds.
- **Why P-384 and not Ed25519 or X25519:** the NSA advisory of 2 December 2026 asks operators to inventory EdDSA and every elliptic curve except P-384 and P-521. That covers Ed25519 and X25519. The reason given are findings by AI companies, not quantum computers; details are not public (D-25).
- One seed per party keeps one secret to protect: on the server it is the file that later goes encrypted into the repo as `_server/signing.key` (6.1); on the agent it is `agent.key` in its data directory.
- **Derivation** (fixed in A3, D-10): HKDF-SHA-384 with the seed as secret and an empty salt. ML-DSA-87: the private key from the 32-byte output for `rosdock/1 ml-dsa-87`. ECDSA P-384: 56 bytes c for `rosdock/1 ecdsa-p384`, d = (c mod (n−1)) + 1 (FIPS 186-5, A.2.1). KEM: the 32-byte output for `rosdock/1 kem` as the private key of MLKEM1024-P384. ML-DSA signs with an empty context; both signatures cover the same bytes. Fixed outputs of every step, signatures (deterministic ML-DSA, RFC 6979 ECDSA) and two envelopes are in `internal/protocol/testdata/vectors.json` (threat model M-PROTO-16).

**Public key string.** All three public keys together, as one string:

```
rosdock1:<base64url without padding of mldsa87_public (2592 bytes) || ecdsa_p384_public (97 bytes) || kem_public (1665 bytes)>
```

- About 5800 characters. Nobody copies it by hand.
- `_agents/<agent>.pub` holds the agent's key string (one line).
- The agent fetches the server's key string at enrollment and checks it against the fingerprint in the invite (section 5.6). There is no variable for it (D-9).
- **Key ID:** the first 16 bytes of SHA-384 over the 4354 key bytes, shown in the UI as base64url (22 characters). It only selects the key; the check is always both signatures.
- **Fingerprint:** all 48 bytes of SHA-384 over the key bytes, as base64url (64 characters). It is part of the invite and is shown in the UI next to the server key. It stands in for the whole key, so it must be infeasible to find a second key with the same value, also with a quantum computer; the 16-byte key ID is too short for that (D-26).

### 5.3 Message format

Every message in both directions, including the handshake of a stream, uses this binary envelope (`Content-Type: application/octet-stream`):

```
outer (HTTP body)
  version      1 byte      protocol version = 1
  enc          1665 bytes  HPKE encapsulated key (MLKEM1024-P384)
  ciphertext   rest        HPKE ciphertext of the inner message

inner (plaintext after decryption)
  key ID       16 bytes    sender
  sig_mldsa    4627 bytes  ML-DSA-87 signature
  sig_len      1 byte      length n of the ECDSA signature, at most 104
  sig_ecdsa    n bytes     ECDSA P-384 signature, ASN.1 DER
  flags        1 byte      bit 0 = payload is gzip-compressed, other bits must be 0
  payload      rest        UTF-8 JSON, possibly gzip-compressed

both signatures over  "rosdock/1 signature" || 0x00 || flags || payload
```

- **Encryption:** HPKE (RFC 9180, `crypto/hpke`, Go 1.27 or later), mode base, KEM MLKEM1024-P384 (draft-ietf-hpke-pq), KDF HKDF-SHA384, AEAD ChaCha20-Poly1305. `info` = `rosdock/1 message`, `aad` = `rosdock/1`. ChaCha20-Poly1305 rather than AES-GCM because `linux/arm/v6` and `linux/arm/v7` have no AES instructions (D-1); its 256-bit key is also enough against a quantum computer.
- **The KEM comes from an IETF draft.** Fixed test vectors in the repository catch any change in Go's implementation before a release (D-25, threat model M-PROTO-16).
- **Sign, then encrypt.** The signatures prove the sender; the encryption hides the content and the signatures from anyone in between.
- **Overhead:** about 6.3 KiB per message (1665 + 16 + 4627 + 1 + 104 + 1 bytes, plus the 16-byte AEAD tag). Stream frames carry no signature and add only the tag (section 5.13). At 1000 agents, with a poll every 55 seconds and metrics every 60 seconds, this is roughly 3–4 Mbit/s at the server; the load test (A5) checks it.
- **Compression** only for `state` and `metrics`. Messages that carry secrets (job payloads, job results, reveal results, stream frames) are never compressed, so that a ciphertext reveals at most the length of its content, never anything about the content itself through how well it compresses (a side channel like CRIME or BREACH) (D-21).

**Payload (JSON):**

```json
{
  "type": "poll",
  "from": "nas.zingst.example.org",
  "to": "server",
  "ts": "2026-12-11T09:30:00.123Z",
  "nonce": "3q2-7wAAAAAAAAAAAAAAAA",
  "reply_to": "",
  "body": { }
}
```

| Field | Meaning |
|---|---|
| `type` | message type (section 5.5) |
| `from` | `server` or the agent name; must match the name bound to the key ID |
| `to` | `server` or the agent name of the recipient |
| `ts` | time of sending, UTC, ISO 8601 with milliseconds and `Z` |
| `nonce` | 16 random bytes, base64url |
| `reply_to` | in a response: the `nonce` of the request it answers, otherwise empty |
| `body` | content, defined per type; unknown fields are rejected |

**Identity is never taken from content.** The sender is the key ID that verifies the signature. `from` exists only to be checked against it. Data fields that happen to contain a hostname (e.g. `Name` from Docker `info`) are data about the agent, not identity, and are stored under the agent that signed the message.

### 5.4 Receiving a message

The receiver checks in this order and stops at the first failure. Nothing has any effect before step 12.

| Step | Check | On failure |
|---|---|---|
| 1 | HTTPS (or `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED=true`), method, path, body size ≤ limit of the endpoint (section 5.16), read through a limited reader | 400/413, counted per IP |
| 2 | version byte = 1, minimum length | 400 |
| 3 | HPKE open with own KEM key | 400, counted per IP |
| 4 | key ID known and not revoked (server); key ID = pinned server key (agent). For `enroll`: key ID = ID of the key in the body | 401 |
| 5 | both signatures: ML-DSA-87 and ECDSA P-384; one failing is enough to reject | 401, `warn` (rate-limited), audit |
| 6 | flags valid; decompress with size limit | 400 |
| 7 | strict JSON: no unknown fields, no duplicate keys, no trailing data, depth and length limits | 400 |
| 8 | `from` = name bound to the key ID, `to` = own name | **whole message dropped**, audit `error`, security warning at the agent (5.3) |
| 9 | `ts` within ±5 minutes of own clock | rejected; the server records the clock skew at the agent (8.1) |
| 10 | `nonce` not seen from this sender in the last 10 minutes | rejected, audit |
| 11 | `type` allowed on this endpoint; in a response `reply_to` = nonce of the own request | rejected |
| 12 | body checks per type (names, counts, sizes), bindings (job delivered to this agent, stream session, sequence numbers) | rejected, audit |

Error responses to requests that failed before step 5 carry no body and no detail. Requests from known agents that fail later get a sealed `error` response with a code.

**Replay after a restart.** The nonce cache lives in memory. Replays are still harmless after a restart: a response is accepted only for the request nonce it names (step 11); state deliveries must be newer than the stored state (section 5.10); metrics are deduplicated by time; a job result is accepted once; jobs are deduplicated by ID on the agent (section 5.8).

### 5.5 Endpoints and message types

| Endpoint | Request | Response | Stage |
|---|---|---|---|
| `GET /agent/v1/server-key` | – (no body, not signed) | the server's public key string as `text/plain` (section 5.6) | A3 |
| `POST /agent/v1/enroll` | `enroll` | `enroll.ok` | A3 |
| `POST /agent/v1/poll` | `poll` | `poll.ok` | A3 |
| `POST /agent/v1/state` | `state` | `state.ok` | A3 (object `host` from Docker `info` and `version`, D-58), A4 (full data) |
| `POST /agent/v1/metrics` | `metrics` | `metrics.ok` | A5 |
| `POST /agent/v1/jobs/payload` | `job.payload.request` | `job.payload` | B2 |
| `POST /agent/v1/jobs/log` | `job.log` | `job.log.ok` | B2 |
| `POST /agent/v1/jobs/result` | `job.result` | `job.result.ok` | A4 (reveal), B2 |
| `GET /agent/v1/stream` (WebSocket) | `stream.open`, then frames | `stream.accept`, then frames | B6 |

Job IDs travel only inside the signed body, never in the path.

### 5.6 Enrollment

```
Admin / Ansible                    Server                                   Agent (first start)
  create agent "nas" ──────────▶  invite: id, SHA-256(token), name,
                                   15 min, one-time
  ◀── invite token (contains the fingerprint of the server key) ──
  start agent with ROSDOCK_AGENT_SERVER_URLS, _INVITE_TOKEN_FILE ──────────────────────────▶
                                                                            seed → agent.key (0600)
                                  ◀── GET /agent/v1/server-key
                                  ── server key string ────────────────────▶
                                                                            SHA-384 = fingerprint?
                                                                            no: next address
                                                                            yes: pin in agent.json
                                  ◀── enroll {invite_token, public_key, version, platform}
                                      signed with the new keys, encrypted to the pinned server key
                                   checks token (hash, constant time),
                                   not expired, not used, name;
                                   stores keys, commits _agents/nas.pub,
                                   audit agent.enrolled
                                  ── enroll.ok {agent, key_id, poll_timeout_seconds} ──▶
                                                                            stores name in agent.json
```

- **Invite token:** `rdi1.<id>.<secret>.<fingerprint>`; id 16 random bytes, secret 32 random bytes, fingerprint of the server key (section 5.2), all base64url, about 140 characters. The server stores only the id and SHA-256 of the whole token (5.11), the agent name, the purpose (`new` or `replace`), expiry and creator.
- **The server key comes with the invite** (D-9). The agent fetches the full key string from `GET /agent/v1/server-key` and accepts it only if its SHA-384 equals the fingerprint. On a mismatch it logs an `error` line and tries the next address (section 5.15).
- **Pinning:** the agent stores the accepted key string in `agent.json` before it sends `enroll`. From then on it uses only this key. The key changes only through a rotation job (section 5.14); no variable and no file in the repository can change it (threat model A5).
- The token travels only inside the encrypted, signed `enroll` message. Anyone in between can neither read it nor bind it to another key (D-8).
- **Retry:** if `enroll.ok` is lost, the agent sends `enroll` again with the same key. The server answers again if the invite was used by exactly this key, otherwise 401.
- After enrollment the agent ignores the token and logs a `warn` line at start while the variable is still set (5.4). Its file may then be gone: a missing token file is no error once the agent is enrolled (D-51).
- **Addresses before the name** (D-58): in `enroll` the field `from` is empty, because the agent learns its name only from `enroll.ok`; the server's answers to it carry the agent's key ID in `to`, which the agent checks instead of a name.
- **A new invite** for an agent that never enrolled ends its older invites; an enrolled agent gets 409, a revoked one needs `replace` (D-50).
- A lost data directory means a lost agent key. The agent then needs a new invite with purpose `replace` (section 5.14).

### 5.7 Long poll

- The agent sends `poll` with `acks` (job IDs received since the last poll), `state_seq` and a short status (Docker reachable, agent version, buffer fill level). In A3 the body has the status, the server address in use and the epoch and sequence of the last state; `acks` and the job descriptors of `poll.ok` come with the jobs in A4 (D-54), the buffer fill level with the metrics in A5.
- The server answers **at once** if there are jobs to offer or a directive changed; otherwise it answers with an empty `poll.ok` after `ROSDOCK_AGENT_POLL_TIMEOUT_SECONDS` (default 55).
- `poll.ok` carries: `jobs` (descriptors, section 5.8), `resync_state` (send a full state), `metrics_backfill` (allowed batches per minute, section 5.11) and `poll_timeout_seconds`.
- After receiving jobs the agent polls again immediately and acknowledges them in `acks`.
- **One open poll per agent.** A new poll answers the old one with an empty response.
- Every verified message counts as contact (6.23). The last contact is kept in memory and written only on a change of the reachability state.

### 5.8 Jobs

**Two classes** (D-4):

| Class | Kinds | Rules |
|---|---|---|
| `queued` | `stack.deploy`, `stack.remove`, `agent.configure`, `agent.update`, `server_key.rotate` | run through the queue with policies, time windows, sites, waves and limits (6.10); expiry: end of the time window, otherwise 24 h after the job became ready (O-3) |
| `direct` | `reveal`, `logs.open`, `exec.open`, `container.start`, `container.stop`, `container.restart`, `container.remove`, `volume.remove`, `image.remove`, `network.remove`, `prune.preview`, `prune.run`, `adopt.scan`, `adopt.read` | immediate, signed, in the audit log (`reveal` without values, D-31); expiry 2 minutes; ignore time windows and pauses; a direct job that changes containers of a stack while a queued job runs on that stack is rejected with `stack.busy` |

**Descriptor** (inside `poll.ok`): `id` (128-bit, time-ordered, UUIDv7 layout), `class`, `kind`, `stack` (if any), `params` (small, never secret), `created`, `expires`.

**Life cycle on the server:**

```
queued ──(policy allows)──▶ ready ──▶ offered ──(ack)──▶ acked ──(job.log / result)──▶ running ──▶ succeeded | failed
   │                          │          │                                                          
   └──────── cancelled ◀──────┴──────────┴──▶ expired (not acked before `expires`)
```

- Offered jobs that are not acknowledged are offered again with the next poll until they expire.
- **On the agent:** receive → write the ID to `jobs.json` → acknowledge → execute → result. An ID already in `jobs.json` is acknowledged again but never executed again. IDs stay in `jobs.json` until their `expires` has passed.
- A job that was running when the agent stopped reports `interrupted` after the restart and is **not** repeated (1.2). A person decides what happens next.
- One job per stack at a time, checked on the server and on the agent.
- The agent rejects a job whose `expires` lies in the past (`rejected: expired`).
- Deploy never uses `--remove-orphans` or `-v`. `stack.remove` runs `down` without `-v` (6.9).

### 5.9 Job payloads

A `stack.deploy` descriptor names only the stack and the commit. The agent fetches the content with `job.payload.request`. The server **renders the payload on demand**: the stack's files at that commit from git objects, plus the `.env` composed from secrets (6.8). Decrypted secrets exist only in memory and in the encrypted message; they are never written to the database, a job log or the server's disk (D-20).

`job.payload` body: list of files (path relative to the stack, mode `0644`/`0755`/`0600`, content base64, SHA-256), the composed `.env`, secret files, registry `config.json` (if needed), the Compose steps to run.

### 5.10 State deliveries

- **Full state** at agent start and on `resync_state`: `{"mode":"full","epoch":"<random>","seq":1,"collected":"…","objects":{…}}`. Objects: `host`, `containers`, `networks`, `volumes`, `images`, `disk_usage`, `settings` (mirror of the agent's effective settings, without secrets).
- **Changes** afterwards: `{"mode":"delta","epoch":"…","base_seq":41,"seq":42,"upsert":{…},"delete":{…}}`.
- The server applies a delta only if `epoch` and `base_seq` match its stored state; otherwise it answers `state.ok` with `resync: true`. It accepts a full state only if `collected` is newer than the stored one. Replays therefore change nothing.
- Everything is stored under the agent that signed the message (5.3). Values are already redacted (`***`) by the agent.

### 5.11 Metrics and backfill

- Host values per interval (`ROSDOCK_CORE_METRICS_INTERVAL_SECONDS`, default 60). Container values are aggregated **on the agent** into 5-minute mean and maximum before they are buffered and sent (D-22).
- The agent keeps unsent points in its ring buffer and sends them oldest first, in batches.
- `poll.ok` tells each agent how many backfill batches per minute it may send. The server lowers the rate when many agents backfill at the same time (7). Live points are always allowed.
- The server stores points idempotently: a repeated point (same agent, series, time) is ignored.

### 5.12 Job logs, results, reveal

- `job.log`: `{"job","seq","stream":"stdout|stderr|rosdock","text"}`; `text` holds at most 64 KiB of raw output, and the agent splits output so that the encoded message stays within 128 KiB, because a control character takes 6 bytes in JSON (section 5.16); at most 16 MiB per job (then truncated with a note). Accepted only for a job delivered to this agent and not finished. Stored as `jobs/<id>.log`, gzip-compressed when the job ends, streamed live to the UI.
- `job.result`: `{"job","status":"succeeded|failed|rejected|interrupted","code","params","steps","data"}`. Accepted exactly once, only from the agent the job was delivered to.
- **Reveal** (6.18): the browser's request waits until the agent's `job.result` arrives (at most until the job expires). `data` holds the plaintext values. The server passes them to exactly this browser request with `Cache-Control: no-store`, keeps nothing and logs nothing. The audit log gets one entry without values: who, when, which agent and container (D-31).

### 5.13 Streams (logs and shell)

```
Browser                         Server                                   Agent
POST …/exec ──────────────▶  direct job exec.open {session, …},
◀── {session, ticket} ──────  one-time ticket for the browser
WS /api/streams/{session} ─▶  (first message: ticket)
                              ── poll.ok {exec.open} ──────────────────▶
                              ◀── WS /agent/v1/stream: stream.open {job, session, enc_a}   (signed, encrypted)
                              checks: job delivered to this agent, kind, not expired,
                              session not open yet, ≤ ROSDOCK_AGENT_EXEC_MAX_SESSIONS
                              ── stream.accept {session, enc_s} ──────────────────────────▶ (signed, encrypted)
◀════ plaintext over TLS ════▶  relay  ◀════ frames, HPKE context per direction ═════════▶
```

- The handshake is signed (6.20). Each side sets up an HPKE context to the other side's static KEM key (`enc_a`, `enc_s`, MLKEM1024-P384). Every frame is encrypted and authenticated in its context; the sequence number is implicit (RFC 9180, section 5.2). A frame adds only the 16-byte tag, no signature. A dropped, repeated or reordered frame fails and closes the stream. This protects every frame, as 5.3 requires, not only the handshake (D-6).
- Frame payload: 1 byte type (`data`, `resize`, `exit`, `error`, `close`) + data, at most 64 KiB.
- WebSocket ping every 20 seconds (3). Limits: `ROSDOCK_AGENT_EXEC_IDLE_TIMEOUT_MINUTES` (default 15), `ROSDOCK_AGENT_EXEC_MAX_SESSIONS` (default 3), checked by the server.
- Logout, revocation of the agent and expiry of the session close every stream at once.
- The server relays and never stores or logs stream content (5.11).

### 5.14 Revocation, replacement, server key rotation

- **Revoke:** delete the key from the trust state, commit the removal of `_agents/<agent>.pub`, answer the open poll, close all streams, cancel all jobs of the agent. From then on its key ID is unknown (401). Takes effect at once (5.3).
- **Replace:** revoke as above, then a new invite with purpose `replace` for the same name (6.12).
- **Server key rotation** (B7): a `server_key.rotate` job, signed with the **old** key, carries the new key string. The agent stores it in `agent.json` and uses it from then on. The UI shows a warning until someone acknowledges the change (5.4). New invites carry the fingerprint of the new key.

### 5.15 Connection handling and server addresses

- Reconnect: exponential backoff with full jitter, starting at 1 second, at most 60 seconds (3).
- Random delay of 0–10 seconds at agent start (7).
- HTTP client timeout = poll timeout + 15 seconds. `HTTPS_PROXY` and `NO_PROXY` are honoured.
- Only HTTPS. `http://` only with `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED=true`, with a `warn` line at start and every hour, and a warning in the UI.
- **Certificate check off** (D-30): with `ROSDOCK_AGENT_INSECURE_TLS_ENABLED=true` the agent does not check the server's certificate, for example for `https://192.168.88.1` with a self-signed certificate at the reverse proxy. No protection is lost: every message is signed and encrypted with the pinned server key, and enrollment checks the fingerprint (section 5.6). Someone in between additionally sees paths, sizes and times, and can block. `warn` line at start and every hour, warning at the agent in the UI. A private CA (`ROSDOCK_AGENT_SERVER_CA_FILE`, O-2) is the cleaner way.

**Several server addresses** (D-23). Example: the UI is at `rosdock.example.com`; agents can also deliver through `rosdock.vpn-2.example.de`, `rosdock.vpn2.fritz.box` or `https://192.168.88.1`, whichever they can reach.

- `ROSDOCK_AGENT_SERVER_URLS` is an ordered list of one or more addresses, the preferred one first. 5.4 calls it `ROSDOCK_AGENT_SERVER_URL`; it is renamed because lists end in the plural (4.4 rule 4, D-24).
- The agent uses the first address that works. If a request fails (connection, TLS, timeout, HTTP 502/503/504 from a proxy), it moves to the next address. After the last one it waits with the backoff above and starts again at the first.
- While it uses a fallback address, it tries the addresses before it every 5 minutes and goes back as soon as one works.
- One address at a time: long poll, deliveries and streams of an agent all use the address in use. A switch opens a new poll; the server answers the old one (section 5.7).
- **Security does not depend on the address.** Every message is signed and encrypted with the pinned server key (sections 5.2, 5.3). A wrong or hijacked address, such as a spoofed name in a home network, can block an agent, but cannot read or forge anything; the agent then moves on to the next address. At enrollment the fingerprint in the invite plays this role: a server key that does not match is not pinned (section 5.6). Every address still needs HTTPS. TLS is terminated by the reverse proxy; for addresses without a public certificate see `ROSDOCK_AGENT_INSECURE_TLS_ENABLED` below and O-2.
- The agent reports the address in use in every `poll`. The server stores it on change, and the UI shows it at the agent. The agent logs a switch at `info`.
- On the server, `ROSDOCK_AGENT_SERVER_URLS` (same name, same meaning, 4.4 rule 9) holds the default list for invites: it goes into the command to copy (6.12) and into the invite response of the API. The invite dialog can change the list for one agent; later changes go through the agent settings (6.13).

**Two ports** (D-28). TLS is terminated by the reverse proxy; both ports speak plain HTTP and are reachable only for it.

- **UI port** `ROSDOCK_HTTP_PORT`: UI, `/api`, `/api/v1`, `/healthz` and the agent endpoints `/agent/v1/`. Agents can therefore also deliver through the normal UI address.
- **Agent port** `ROSDOCK_HTTP_AGENT_PORT` (optional): only `/agent/v1/`. It has its own router with no other route: no login page, no UI, no API, whatever host name a request carries. Every other path answers 404.
- **Several agent endpoints:** the reverse proxy accepts the agent addresses (VPN names, `fritz.box` names, LAN addresses such as `192.168.88.1`), terminates TLS and forwards them to the agent port. Even a wrong proxy rule cannot expose the UI under an agent address.
- **Example:** `rosdock.example.com` → UI port; `rosdock.vpn2.fritz.box` and `192.168.88.1` → agent port. Agent list: `https://rosdock.vpn2.fritz.box, https://192.168.88.1, https://rosdock.example.com`. The documentation shows this for each supported reverse proxy.
- **Why not by host name alone:** the client chooses the `Host` header. Whoever reaches an agent address could otherwise ask for the UI host name and get the UI. Only a separate router separates.

**UI address** (D-29). `ROSDOCK_HTTP_UI_URL` holds the address of the UI and is required.

- On the UI port every request except `/healthz` and `/agent/v1/` must carry this host name in `Host`, otherwise 421. The reverse proxy passes the original `Host` on, as Traefik, Caddy and Nginx Proxy Manager do by default. `X-Forwarded-Host` is never used: a proxy may pass on a value the client set.
- The browser's `Origin` must equal this address. A foreign page that points its own name at the server (DNS rebinding) therefore gets nothing.
- `/healthz` stays reachable for the container health check (`localhost`). Agent paths are protected by their keys, not by the name, so agents may use any name that leads to the UI port.

### 5.16 Limits

Initial values. They become constants in A3 and are checked again in the load test (A5).

| What | Limit |
|---|---|
| `enroll`, `poll`, `job.payload.request` request | 32 KiB (about 6.3 KiB of it is envelope; `enroll` also carries the agent's key string of about 5.8 KiB) |
| `GET /agent/v1/server-key` response | 8 KiB |
| `poll.ok` response | 1 MiB |
| `state` | 8 MiB on the wire, 32 MiB decompressed |
| `metrics` | 1 MiB on the wire, 4 MiB decompressed |
| `job.payload` response | 32 MiB; repo files 1 MiB each, 16 MiB per stack |
| `job.log` | 128 KiB per encoded message (`text` at most 64 KiB of raw output; the agent splits earlier when JSON escaping would exceed the limit); 16 MiB per job |
| `job.result` | 1 MiB |
| stream frame | 64 KiB |
| requests per agent | 10 per second, burst 30 (deliveries); one open poll |
| unauthenticated agent requests | failures counted per IPv4 address or IPv6 /64 (2 a second, burst 120) and globally (50 a second, burst 2000); above it 429 before any decryption. Generous on purpose: many agents may share an address behind carrier-grade NAT (D-59) |
| WebSocket handshake | 10 seconds until `stream.open`, otherwise closed |
| HTTP | `ReadHeaderTimeout` 10 s, headers 16 KiB |

### 5.17 Versioning

- The version byte of the envelope changes only with an incompatible format.
- Version 1 is post-quantum from the start (D-25). There is no older version to stay compatible with.
- **A server must accept the protocol of the previous server release.** Agents are updated after the server, through the server, so they must still be able to receive the update job (6.9).
- The agent reports its version and platform in every `poll`. The UI warns when agent and server versions differ.

---

## 6. Data model

### 6.1 Repository

The layout follows 6.1. Additional rules:

- **Names:** top-level folders are agent names (lowercase DNS names, RFC 1123, at most 253 characters) or reserved names starting with `_`. Stack folders match `^[a-z0-9][a-z0-9_-]{0,62}$`. The stack name `rosdock` is reserved for the agent itself. The name `ROSDOCK_CORE_HOST_NAME` is reserved for the server's host.
- **Only regular files:** the server reads repository content from **git objects of a fixed commit** (`git ls-tree -z`, `git cat-file --batch`), not from the working tree. Entries with mode `120000` (symlink) or `160000` (submodule) are rejected; size limits per file and per stack (section 5.16).
- **`_agents/<agent>.pub`:** the agent's key string (section 5.2). It mirrors the trust state in the database (section 6.3).
- **`_server/signing.key`** (from B3): the server's seed, encrypted with sops. Fetched only if there is no local key (6.8).
- **Commits:** one commit per action (6.1), message format as in 6.2. Author as in 5.2, committer always `rosdock-bot`.

### 6.2 `_rosdock.yml`

Levels: global (`/_rosdock.yml`), site (block `sites.<site>` in the global file), agent (`<agent>/_rosdock.yml`), stack (`<agent>/<stack>/_rosdock.yml`). The more specific level wins. Parsed with `internal/yamlx` (limits as in 5.6); unknown keys are rejected with the line number.

Keys named in the specification:

| Key | Levels | Section |
|---|---|---|
| `deploy` (`repo`, `window`, `days`, `timezone`) | all | 6.10 |
| `sites` (`agents`, `parallel`, `canary`) | global | 6.10 |
| `assignments` | global | 6.7 |
| `timezone` | site, agent | 8.1 |
| `auth_providers` | global, agent | 6.15 |
| `network_colors` | global, agent | 6.21 |
| `redact_patterns` (only additions; the built-in patterns cannot be removed) | global, agent | 6.18 |
| `metrics.thresholds` | global, site, agent | 6.22 |
| `prometheus` (`host_match`, `panels`) | global, site, agent | 6.22 |
| `machines` | global, site | 6.24 |
| `machine` | agent | 6.24 |
| `ip_plan` (`forbidden_cidrs`, `legacy_network`, `stack_cidr`, `stack_reserved_cidrs`, `purposes`) | global | 2.1, D-92 |
| `graph` (`collapse_networks_at`, `lines_max_members`) | global | 2.1, D-92 |
| `integrations` (`sablier`, `dnsweaver`: `false` switches one off; on without the key; for an agent also `true`, and what is missing follows the global switch) | global, agent | D-147, D-158 |
| `internet` (`inbound`, `outbound`) | global, site, agent | D-66, D-119 |
| `vpn_cidrs` | global, site, agent | 6.19, D-81 |
| `proxies` | agent | 6.15, D-81 |
| `ignore` (`networks`, `containers`) | global, agent | 6.19, D-81, D-118 |

Keys the specification mentions without a name (VPN ranges for WireGuard 6.19, ignored findings for networks 6.19, mute 6.23, reverse proxy of a host 6.15) are named in the stage that builds them, after asking. Named so far: `mute` (A3, D-49); `internet`, `vpn_cidrs`, `proxies`, `ignore.networks` and `registries` (A4, D-66, D-75, D-81); `ignore.containers` (A4.3, D-118); `ip_plan` and `graph` (A4.2, D-92) and `updates` (A4.4, D-129) for what 4.4 named as variables.

### 6.3 Trust state and changes from the remote

Some repository content decides **who is trusted**. A change to it from the Git remote does not take effect by itself (D-2):

| Content | Change from the remote | Takes effect |
|---|---|---|
| `_agents/<agent>.pub` removed | revocation | **at once** (safe direction) |
| `_agents/<agent>.pub` added or changed | new or replaced agent key | only after confirmation |
| age recipients in `.sops.yaml` | any change of the recipient set | only after confirmation; a classic recipient can never be accepted (section 8.3) |
| `deploy` at any level | change to `manual` | at once (safe direction) |
| `deploy` at any level | any other change | only after confirmation |
| `_server/signing.key` | changed while a local key exists | never; warning (6.8) |

- The server keeps the **accepted state** in the database (`trusted_agent_keys`, `trusted_recipients`, `trusted_deploy_policies`). Encryption always passes the accepted recipients explicitly to sops; the queue always uses the accepted policies.
- A detected change becomes a **pending change** with the commit and a diff. The UI shows it as a warning. *Accept* (with reconfirmation, 5.2) makes it the accepted state; *Reject* writes a commit that restores the accepted state (O-9).
- Changes made through the rosdock UI or API are accepted by the action itself.
- **Recovery** (empty database, repository present): the current repository content is accepted once, with audit event `trust.imported` at level `warn` and a warning in the UI. The keys in `.sops.yaml` are not taken over like that: the person who confirms the backup of the age key sees them and accepts them with it (D-153).

### 6.4 Server database (SQLite)

`modernc.org/sqlite`, WAL, one writer goroutine. Times are stored in UTC as ISO 8601 text with `Z` (8.1). Exception: the metrics tables store Unix seconds as integers (O-4). **No secret, password, token or private key is ever stored** (5.11); only hashes where noted.

| Table | Content (main columns) | Stage |
|---|---|---|
| `agents` | name, key ID and public key string of the **accepted** key (the trust state for agent keys, D-57), enrolled/created, created by, revoked, reachability state, last contact (on state change), server address in use (on change), version, platform, Docker answers, clock skew, security warning (code, time) | A3 |
| `invites` | id, SHA-256 of token, agent name, purpose, expires, created by, used at, used by key ID | A3 |
| `trusted_recipients`, `trusted_deploy_policies` | accepted trust state (section 6.3); for agent keys it is in `agents` (D-57) | B3, B4 |
| `pending_trust_changes` | kind, scope, old, new, commit, detected, decided, by, decision | A3 |
| `sessions` | SHA-256 of session ID, actor, created, last seen, reconfirmed until. The CSRF token is derived from the session ID with an HMAC and not stored | A2 |
| `auth_state` | salt for a password set as plain text, fingerprint of the login settings (a change ends all sessions), last used TOTP time step | A2 |
| `api_tokens` | id, name, SHA-256 of secret, rights, scope (sites, name patterns), allowed CIDRs, expires (NULL: never, D-113, migration 5), created, created by, last used, revoked | A3 |
| `audit` | time, level, event code, parameters (JSON, never secret), agent, stack, container, actor, reason, result, commit, digests, job ID | A2 |
| `host_snapshots` | agent, epoch, seq, collected, received, snapshot (gzip JSON, redacted) | A3/A4 |
| `jobs` | id, class, kind, agent, stack, params (never secret), commit, actor, reason, status, timestamps, expires, wave, result code, result (never secret), log file | A3 |
| `container_history`, `host_gaps` | starts, stops and removals of containers by agent and name, with exit code; times a host was not reachable (D-78) | A4.1 |
| `queue_pauses`, `waves`, `wave_members` | queue state (6.10) | B4 |
| `image_checks` | one row per checked reference (an image or the base of a self-built one): the digest under the tag and since when, the higher tag and since when, last check, error code, the build date of a base with the digest it belongs to, the local digests the check knew, when a container last wanted it; rows not wanted for 30 days are deleted (migration 7, `docs/updates.md`) | A4.4 (D-129) |
| `series` | integer ID per (agent) and (agent, container name) for metrics | A5 |
| `metrics_host_YYYYMMDD`, `metrics_container_YYYYMMDD` | one table per day, one row per series and time, values as columns (6.22) | A5 |
| `repo_state` | not needed: heads and pending pushes are refs of the repository, the last fetch and its result are kept in memory and fetched again at start (D-57) | – |
| `findings` | agent, code, kind and name of the object, level, parameters (JSON, never secret), first seen, last seen (D-120) | A4.3.2 |
| `kv` | small server states, e.g. "age key backed up" confirmed | A3 |

Login attempts and locks, the nonce cache and threshold timers for findings live **in memory**.

### 6.5 Server data directory (`ROSDOCK_CORE_DATA_DIR`)

| Path | Content | Mode |
|---|---|---|
| `rosdock.db` (+ `-wal`, `-shm`) | database | 0600 |
| `keys/server.key` | server seed (until B3 the only copy) | 0600, start aborts if group or others have any access |
| `keys/age.key` | age key, if rosdock created it (6.8, D-152): a post-quantum identity `AGE-SECRET-KEY-PQ-1…` (section 8.3) | 0600, same check |
| `repo/` | the **bare** repository, without a working tree (D-56) | 0700 |
| `jobs/<id>.log.gz` | job logs | 0600 |
| `tmp/` | temporary files, e.g. stack files for `docker compose config` | 0700, emptied at start |
| `home/` | `HOME` for git and sops: empty except `hooks/`, the empty directory of `core.hooksPath`; anything else stops the start, so that no `.netrc` or `.gitconfig` is read (D-56) | 0700 |
| `admin.sock` | admin socket (section 7.6) | 0600 |

### 6.6 Agent data directory

The folder `/opt/rosdock/data` on the host, mounted as `./data:/data` (D-91). **It must not lie inside `ROSDOCK_DOCKER_STACKS_DIR`, and the stacks directory must not lie inside it.** The agent checks this at start and refuses to start otherwise (D-19).

| Path | Content | Mode |
|---|---|---|
| `agent.key` | seed | 0600 |
| `agent.json` | agent name, pinned server key string(s), enrolled at | 0600 |
| `jobs.json` | received job IDs with expiry and state | 0600 |
| `manifests/<stack>.json` | files rosdock deployed: path, SHA-256, owner, mode | 0600 |
| `metrics/` | ring buffer | 0700 |
| `run/` | per-job working files, e.g. `DOCKER_CONFIG` for registry credentials; deleted after the job | 0700 |

### 6.7 Stack directory on a host

`ROSDOCK_DOCKER_STACKS_DIR/<stack>/` is mounted into the agent at the **same absolute path** as on the host, because Compose resolves relative bind mounts on the client side. It contains the deployed copy and the data of the stack. The agent writes only files that belong to the stack in the repository and deletes only files from its manifest whose checksum is unchanged (5.6).

---

## 7. Endpoints

**Auth classes:**

| Class | Meaning |
|---|---|
| `public` | no login; only `/healthz`, the static UI shell, the login itself (`POST /api/auth/login`, with brute-force limits) and the server's public key (`/agent/v1/server-key`) |
| `session` | login (password or proxy); state-changing requests also need the CSRF token and a matching `Origin` |
| `confirm` | like `session`, plus a valid reconfirmation (10 minutes, this session only). Every route of this class lies under `/api/confirm/` (5.2) |
| `token` | `Authorization: Bearer` machine token with the named right; every request is audited |
| `agent` | signed and encrypted agent message (section 5) |

The router knows every route with its class. A route without a class does not start (default deny). A test enumerates all routes and checks the class. The agent port has its own router with only the routes of section 5.5; a test checks that every other route answers 404 there (D-28).

### 7.1 Public

| Method | Path | Purpose | Stage |
|---|---|---|---|
| GET | `/healthz` | `ok`, nothing else | A1 |
| GET | `/`, `/assets/*`, `/manifest.webmanifest`, `/sw.js`, `/icons/*`, and every other path outside `/api/`, `/agent/` and `/healthz` (D-42) | static UI shell and login page; contain no data (D-11) | A2 |
| GET | `/agent/v1/server-key` | the server's public key string, for enrollment (section 5.6); counted per IP like other unauthenticated agent requests | A3 |

### 7.2 Browser API (`session` unless marked `confirm`)

| Method | Path | Purpose | Stage |
|---|---|---|---|
| GET | `/api/auth/session` | mode, logged in, actor, CSRF token, reconfirmed until, debug active, versions | A2 |
| POST | `/api/auth/login` | password (+ TOTP); only in mode `password`; brute-force limits (`public`) | A2 |
| POST | `/api/auth/logout` | ends the session and all its streams | A2 |
| POST | `/api/confirm/session` | reconfirmation: password and TOTP if set, mode `password` only; in mode `proxy` 409, there is no reconfirmation (D-111, threat model R-18) — `confirm` path, needs only `session` | A2 |
| GET | `/api/events` | server-sent events, topics of the visible page | A2 |
| GET | `/api/audit` | audit log with filters, also by trigger (`trigger=person`, `api`, `auto`; D-143) | A2 |
| GET | `/api/settings` | effective configuration with origin, secrets as `***`, warnings | A2 |
| GET | `/api/agents`, `/api/agents/{agent}` | agents with reachability | A3 |
| POST | `/api/agents` | create agent (name, site) and invite (6.12) | A3 |
| POST | `/api/confirm/agents/{agent}/replace` | replace (`confirm`) | A3 |
| POST | `/api/confirm/agents/{agent}/revoke` | revoke (`confirm`) | A3 |
| PUT, DELETE | `/api/agents/{agent}/mute` | mute until a time / unmute (commit) | A3 |
| POST | `/api/agents/{agent}/security-warning/acknowledge` | acknowledge a security warning | A3 |
| GET | `/api/tokens` | machine tokens (no secrets) | A3 |
| POST | `/api/confirm/tokens` | create a machine token; secret shown once (`confirm`) | A3 |
| DELETE | `/api/tokens/{id}` | revoke a machine token | A3 |
| GET | `/api/trust/pending` | pending trust changes (section 6.3) | A3 |
| POST | `/api/confirm/trust/{id}/accept`, `/reject` | decide (`confirm`) | A3 |
| GET | `/api/repo/status` | remote state, last fetch, conflicts | A3 |
| POST | `/api/repo/fetch` | fetch from the remote now instead of at the next poll; adopts nothing without the usual checks (D-45) | A3 |
| POST | `/api/trust/imported/acknowledge` | acknowledge that the agent keys were taken over from the repository (section 6.3, R-16) | A3 |
| GET | `/api/overview`, `/api/search` | start page, search (Ctrl+K, D-99, D-100) | A4.2 |
| GET | `/api/sites`, `/api/sites/{site}` | sites with their machines and hosts (D-99); from A4.4 with the numbers of updates and upgrades (D-85) | A4.2 |
| GET | `/api/machines`, `/api/machines/{machine}` | machines and guests (6.24) | A4.2 |
| PUT, DELETE | `/api/machines/{machine}` | change machine configuration (commit, D-98) | A4.2 |
| PUT, DELETE | `/api/hosts/{agent}/machine` | the machine of a host (commit, D-98) | A4.2 |
| PUT | `/api/hosts/{agent}/integrations` | the switches of the host `{"sablier": null, "dnsweaver": false}`: `true` or `false` for it alone, `null` as global; all `null` take the key out (commit, D-158). `GET /api/hosts/{agent}` names them under `integrations` with the global ones | after A5 |
| PUT | `/api/hosts/{agent}/access` | how to get to a host to update it: `{"ssh", "url", "command"}`, what is empty is left out (commit, D-145) | after A5 |
| PUT, DELETE | `/api/hosts/{agent}/site` | the site of a host in `sites`, set only on the server (commit, D-93) | A4.2 |
| GET | `/api/hosts`, `/api/hosts/{agent}` | host list (filter, sort, pages on the server), host summary; agents and the server's own host (D-87). A4.1 builds the plain list as the start page; the host list of D-61 with sites and machines follows in A4.2; from A4.3.2 with the numbers of shown errors and warnings among the findings; from A4.4 with three numbers: the containers with an update, with an upgrade and with a pulled image | A4.1 |
| GET | `/api/hosts/{agent}/containers`, `/containers/{container}`, `/volumes`, `/images`, `/networks` | data of the host view (6.18): containers, volumes and images with the containers that use them, containers with `group=stack` kept together by stack, with the number of containers per stack (D-141, D-142), networks with their members, also empty ones; from A4.4 the update state of each container's image (D-129) | A4.1 |
| GET | `/api/hosts/{agent}/containers/{container}/history` | starts, stops and removals of the container's name over `ROSDOCK_CORE_METRICS_RETENTION_DAYS`, and the times the host was not reachable (D-78) | A4.1 |
| GET | `/api/hosts/{agent}/graph` | graph of the host: containers and networks with purpose, hub and colour (D-101) | A4.2 |
| GET | `/api/hosts/{agent}/ip-plan` | IP plan of the host: hub networks by number, stack grid, progress, next free numbers (D-95, D-96); from A4.3.2 the containers of the reverse proxies, for the alias of the planner (D-124) | A4.2 |
| GET | `/api/hosts/{agent}/routes` | reverse proxies and routes of the host with exposure and protection, the internet access in effect and the route settings by level; `?container=` only the routes to and through that container (6.15, D-116, D-123) | A4.3.1 |
| PUT | `/api/hosts/{agent}/route-settings` | `internet`, `vpn_cidrs`, `proxies` and `auth_providers` in the file of the host (commit, D-117) | A4.3.1 |
| POST | `/api/hosts/{agent}/containers/{container}/reveal` | reveal hidden values; `no-store`; audit entry without values; at most 30 a minute per session (6.18, D-31, D-82) | A4.1 |
| GET | `/api/findings` | findings of all hosts and of the settings, errors first; filters `host`, `site`, `level`, `code`; hidden ones in a list of their own; counts (`docs/findings.md`, D-118, D-122) | A4.3.2 |
| GET | `/api/hosts/{agent}/findings` | findings of one host, shown and hidden (D-122) | A4.3.2 |
| POST | `/api/hosts/{agent}/findings/hide`, `/show` | hide a finding of a container or network with a reason in `ignore` of the file of the host, or show it again; 409 for a finding that cannot be hidden, one hidden already, and for `show` one that a label or the global file hides (commit, D-118) | A4.3.2 |
| PUT | `/api/networks/colors` | network colour overrides (commit, D-97) | A4.2 |
| GET, PUT | `/api/settings/ip-plan`, `/api/settings/graph` | settings of IP plan and graph (PUT: commit, D-92) | A4.2 |
| GET, PUT | `/api/settings/integrations` | the switches `{"sablier": true, "dnsweaver": true}` (PUT: both, commit, D-147); GET adds on how many hosts their labels are in use | I1 |
| GET, PUT | `/api/settings/routes` | `internet`, `vpn_cidrs` and `auth_providers` of the global file (PUT: commit, D-117) | A4.3.1 |
| PUT | `/api/sites/{site}/route-settings` | `internet` and `vpn_cidrs` of a site named in the global file (commit, D-117) | A4.3.1 |
| GET | `/api/updates` | every container grouped by its image and by its stack, most action first; the state of the checks; per stack the fixed command to copy, per container with an update and per image and stack the command for its image, "no update for a long time" (`docs/updates.md`, D-129, D-139, D-141, D-142) | A4.4 |
| POST | `/api/updates/check` | start a check now: 202; 409 `updates.off` or `updates.running`, 429 `updates.too_soon` (at most every 10 minutes) | A4.4 |
| POST | `/api/updates/check/refs` | check these references next (`{"refs": [...]}`, at most 64): 202 with `queued`, 0 if all were checked in the last minute; 400 `updates.refs_invalid`, 409 `updates.off` (D-141) | A4.4 |
| GET | `/api/images` | all images of all hosts with age and update state; filters `host`, `stale`, `orphaned`; sort `age`, `name`, `size`, `host`; with the reference to check by hand (D-141) | A4.4 |
| GET, PUT | `/api/settings/updates` | GET: key `updates` with defaults, the allowed registries and the fixed table of D-75; PUT: key `updates` of the global file (commit, D-129) | A4.4 |
| PUT | `/api/settings/registries` | key `registries` of the global file; the default list removes the key (commit, D-75) | A4.4 |
| PUT | `/api/settings/changelogs` | key `changelogs` of the global file; an empty list removes the key (commit, D-139) | A4.4 |
| PUT | `/api/settings/update-commands` | key `update_commands` of the global file (`{"update_commands": [...]}`); an empty list removes the key (commit, D-141) | A4.4 |
| GET | `/api/hosts/{agent}/metrics`, `/api/hosts/{agent}/containers/{container}/metrics` | metrics from the server's database | A5 |
| GET | `/api/hosts/{agent}/prometheus/{panel}`, `/api/machines/{machine}/prometheus/{panel}` | Prometheus panel by name and time range; never PromQL from the browser | A5 |
| POST | `/api/export` | export data set `rosdock-export/2` (scope, hosts, format, anonymised, stack names, pictures), also for the report and the table of the findings (`md`, `csv`, D-146) and the table of the hosts (`hosts_csv`, D-156); `no-store`; an entry in the audit log first; 400 `export.invalid`, 404 `host.not_found` (`docs/export.md`, D-140) | A5 |
| GET | `/api/hosts/{agent}/stacks`, `/api/stacks/{agent}/{stack}` | stacks of a host with their state, and one stack with its files (6.3, D-150); both with when the files were read and why not; 404 `host.not_found`, `stack.not_found` | B1 |
| POST | `/api/hosts/{agent}/stacks/scan` | read the files of the stacks again: 204 when the host answered; 503 `agent.unreachable` (D-150) | B1 |
| GET, POST | `/api/stacks/{agent}/{stack}/adopt` | adoption proposal / adopt (commit) | B1 |
| POST | `/api/hosts/{agent}/adopt-all` | adopt all stacks of a host | B1 |
| POST | `/api/stacks/{agent}/{stack}/ignore` | add to `.rosdockignore` (commit) | B1 |
| GET | `/api/stacks/{agent}/{stack}/files`, `/files/{path}` | files of a stack | B2 |
| PUT | `/api/stacks/{agent}/{stack}/files` | save several files, one commit, optionally deploy | B2 |
| POST | `/api/stacks/{agent}/{stack}/files/restore` | restore a deleted file | B2 |
| GET | `/api/stacks/{agent}/{stack}/history`, `/commits/{sha}` | history and diff, read only | B2 |
| POST | `/api/stacks/{agent}` | new stack | B2 |
| GET | `/api/templates` | templates | B2 |
| POST | `/api/stacks/{agent}/{stack}/deploy` | deploy | B2 |
| POST | `/api/confirm/stacks/{agent}/{stack}/remove` | remove, name typed (`confirm`) | B2 |
| PUT | `/api/stacks/{agent}/{stack}/services/{service}/auth-mode` | label `rosdock.auth` (commit) | B2 |
| GET | `/api/queue`, `/api/jobs/{id}`, `/api/jobs/{id}/log` | queue, job, job log | B2 |
| POST | `/api/jobs/{id}/cancel`, `/api/jobs/{id}/run-now` | cancel, run now | B2 |
| GET | `/api/secrets`, `/api/secrets/status` | secret names, levels and usage, key status — no values | B3 |
| GET, PUT, DELETE | `/api/confirm/secrets/{level}/{scope}/{name}` | view, change, delete a value (`confirm`) | B3 |
| POST | `/api/confirm/secrets/key-backed-up`, `/api/confirm/secrets/recipients` | "key backed up", add recipient (`confirm`) | B3 |
| GET | `/api/registries` | allowed registries, credentials present yes/no | B3 |
| PUT, DELETE | `/api/confirm/registries/{host}/credentials` | registry credentials (`confirm`) | B3 |
| POST | `/api/queue/pause`, `/api/queue/resume` | pause globally or per site | B4 |
| POST | `/api/waves/{id}/continue`, `/abort` | waves | B4 |
| GET | `/api/policies/effective` | effective policy with origin | B4 |
| GET, PUT | `/api/shared-stacks`, `/api/shared-stacks/{name}/assignments` | shared stacks (commit) | B4 |
| POST | `/api/stacks/{agent}/{stack}/fork` | split a shared stack for this host | B4 |
| PUT | `/api/stacks/{agent}/{stack}/services/{service}/auto-update` | label `rosdock.update.auto` (commit) | B5 |
| POST | `/api/hosts/{agent}/containers/{container}/start`, `/stop`, `/restart` | container actions | B6 |
| POST | `/api/hosts/{agent}/containers/{container}/remove` | delete container, name typed | B6 |
| POST | `/api/hosts/{agent}/containers/{container}/logs`, `/exec` | open a log or shell session → ticket | B6 |
| GET | `/api/streams/{session}` | WebSocket browser ↔ server; `Origin` check, ticket as first message | B6 |
| POST | `/api/hosts/{agent}/volumes/{volume}/remove`, `/images/{image}/remove`, `/networks/{network}/remove` | delete | B6 |
| POST | `/api/hosts/{agent}/prune/preview`, `/prune` | clean up | B6 |
| GET, PUT | `/api/agents/{agent}/settings` | agent settings (6.13) | B7 |
| POST | `/api/agents/{agent}/update` | self-update | B7 |
| POST | `/api/agents/{agent}/server-key-change/acknowledge` | acknowledge a server key change | B7 |
| POST | `/api/confirm/server-key/rotate` | rotate the server key (`confirm`) | B7 |

The exact shape of each request and response is fixed in the stage that builds it. Changes to this list are recorded in that stage's review.

**Lists** (from A4.1, prompt 9): `?q=` (text in the name, case ignored), `?sort=` (a key of the list, with `-` before it for descending), `?offset=`, `?limit=` (1 to 500, default 100) and the filters of the list, such as `?orphaned=true`. Any other parameter is refused with `list.invalid`. The answer is `{"items": […], "total": n}`, where `total` counts the items on all pages that match. A container is addressed by its full ID or its name.

### 7.3 Machine API (`token`)

| Method | Path | Right | Response | Stage |
|---|---|---|---|---|
| GET | `/api/v1/agents?status=` | `agent:read` | agents in scope, e.g. `status=unreachable` | A3 |
| GET | `/api/v1/agents/{agent}` | `agent:read` | 200 / 404 | A3 |
| POST | `/api/v1/agents/{agent}/invite` | `agent:invite` | 201 with invite token (contains the fingerprint of the server key) and server addresses / 409 if it exists | A3 |
| POST | `/api/v1/agents/{agent}/replace` | `agent:replace` | 201 with invite token (contains the fingerprint of the server key) and server addresses; old key invalid at once | A3 |
| GET | `/api/v1/health/agents` | `agent:read` | number of agents per reachability state | A3 |

- Without a valid token every path under `/api/v1/`, existing or not, returns the same 401 (5.8).
- An agent outside the token's scope is answered like a missing one (404); an invite for a name or site outside the scope is 403. A site that the agent does not have yet must be named in the token's scope (or the token is for all agents): a token for name patterns alone cannot put an agent into a site (separate review of A3).
- The invite token is the only key material the API returns. It is needed to start an agent (6.12) and carries the fingerprint of the server's public key. No private key and no other secret is ever returned (D-14).

### 7.4 Agent endpoints (`agent`)

See section 5.5. They answer on the UI port and on the agent port, under every host name (section 5.15). In mode `proxy` these paths, `/api/v1/` and `/healthz` are accepted from any client address; the restriction to `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` applies to all paths that need a login (D-13).

### 7.5 Server-sent events

One SSE connection per browser tab. Topics follow the visible page; the browser changes them by reconnecting with new topics. Hidden tabs pause the connection (9). Events carry only changes, never secrets.

Topics: `nav` (numbers of the navigation), `audit` (new entries), `agents` (an agent changed), `repo` (repository and trust changes), `hosts` (from A4.1: the state or reachability of a host changed), `findings` (from A4.3.2: the findings of a host changed; the name is empty for the settings of all hosts), `updates` (from A4.4: results of the image checks changed, or a check started or ended; the event carries nothing). The events of `agents`, `hosts` and `findings` carry only the name; the page fetches what it shows. From A4.3.2 `nav` also counts the shown errors among the findings, from A4.4 the containers with an update or a pulled image (not those with only an upgrade, which needs a change of the Compose file).

### 7.6 Local admin socket

`ROSDOCK_CORE_DATA_DIR/admin.sock`, Unix socket, mode 0600, owner of the server process. It serves only `rosdock-server agent invite` (same checks and audit as the UI, actor `rosdock-cli`). Whoever can open the socket can already read the server's keys in the same directory, so it adds no new privilege (D-16).

---

## 8. External programs and Docker API

### 8.1 Rules for every program call

`internal/execx` only: `exec.Command` with single arguments, never a shell; `--` before paths and names where the program supports it; **explicit environment** (nothing inherited); timeout per call; output limited; command and duration logged at `debug`, without values of secrets (5.5, 6.16).

### 8.2 git (server)

- **A bare repository** (D-56): there is no working tree, so no checkout ever follows a symlink, an attribute or a hook from the repository. Content is read from Git objects (`ls-tree`, `cat-file`); a commit is built through a private index file (`read-tree`, `update-index --index-info`, `write-tree`, `commit-tree`) and the branch moves with `update-ref` from the old value only. A rebase replays each local commit with `git merge-tree --write-tree`.
- Environment: `HOME=<data>/home`, `GIT_DIR`, `GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_TERMINAL_PROMPT=0`, `GIT_ASKPASS=`, `GIT_LITERAL_PATHSPECS=1`, `GIT_NO_REPLACE_OBJECTS=1`, `GIT_ATTR_NOSYSTEM=1`, `LC_ALL=C`, `TZ=UTC`; for remote calls also `HTTPS_PROXY` and `NO_PROXY` of rosdock's own environment.
- Configuration set by rosdock for every call through `GIT_CONFIG_COUNT`, which takes precedence over the repository's own configuration (D-56): `core.hooksPath` pointing to an empty directory, `core.fsmonitor=false`, `core.symlinks=false`, `protocol.allow=never` with `protocol.https.allow=always`, `submodule.recurse=false`, `transfer.fsckObjects=true`, `http.followRedirects=false`, `http.sslVerify=true`, `credential.helper=` (none), `user.useConfigOnly=true`, `attr.tree` set to the empty tree (attributes of the content never select a driver), no diff, merge or filter drivers. Diffs with `--no-textconv --no-ext-diff`.
- Fetches only `ROSDOCK_REPO_BRANCH`. A non-fast-forward change (force push that would discard local commits) is not applied, but reported (5.7).
- Only HTTPS remotes with a token (D-32). The remote's TLS certificate is always checked, against the system roots and an optional `ROSDOCK_REPO_REMOTE_CA_FILE`. The token reaches git only as `http.<remote>.extraHeader: Authorization: Basic …` (user `ROSDOCK_REPO_REMOTE_USER`) in the environment of the one call: never in arguments, in a configuration file, in the URL or in logs; redirects are off, so it never goes to another host (D-46).
- **Before every commit** the server fetches and rebases (6.1), bounded to 30 seconds; after a failure it commits locally for a minute without trying again. Without a reachable remote the commit stays local and the push follows; the answer to an action never waits for the push (D-47).

### 8.3 sops (server)

- Only age. Before every decryption rosdock reads the sops metadata of the file and refuses files that name anything other than age recipients (no KMS, GCP, Azure, Vault, PGP). sops can therefore never be made to connect anywhere (D-18).
- Encryption passes the **accepted** recipients explicitly and a neutral configuration, never the `.sops.yaml` from the repo directly (section 6.3).
- Environment: only `SOPS_AGE_KEY_FILE`, `HOME`, `TMPDIR`. No cloud credentials, no proxy variables. The key is a file in memory, the plain text goes through pipes (D-154).
- **Only post-quantum age recipients** (D-27): rosdock encrypts only to `age1pq1…` recipients (hybrid of ML-KEM-768 and X25519). sops encrypts the data key of a file separately for every recipient. A single classic recipient (`age1…` without `pq`, `ssh-…`) would therefore make every secret of that file readable once X25519 falls. rosdock refuses such a recipient when encrypting, and a pending change that adds one cannot be accepted (section 6.3).
- **Key file:** a key that rosdock creates (6.8) is a post-quantum identity (`AGE-SECRET-KEY-PQ-1…`). A classic identity in the key file is used only to decrypt existing files. The UI then shows a warning with the migration: add a post-quantum identity, re-encrypt every file (*Encrypt* on the page of the encryption), then **change** the secrets, because the old encrypted copies stay in the Git history (threat model R-19).
- The emergency key (second recipient, 6.8) must be post-quantum as well. `rosdock-server age-key new` creates such a key; `age-keygen` does by default from age 1.4.0 on, before that with `-pq`.
- **Version:** sops 3.12.0 or later, the first version with age post-quantum keys. The image starts with 3.13.3; a CI test checks the minimum (threat model M-SUP-07).

### 8.4 Docker API (allowlist in `internal/dockerapi`)

| Allowed | Calls |
|---|---|
| read | `GET /_ping` (also `HEAD`, which the client tries first), `/version`, `/info`, `/system/df`, `/events`, `/containers/json`, `/containers/{id}/json`, `/containers/{id}/stats?stream=false`, `/containers/{id}/logs`, `/networks`, `/networks/{id}`, `/volumes`, `/volumes/{name}`, `/images/json`, `/images/{name}/json`, `/exec/{id}/json` |
| operate | `POST /containers/{id}/start`, `/stop`, `/restart`; `DELETE /containers/{id}`; `POST /containers/{id}/exec`, `/exec/{id}/start`, `/exec/{id}/resize`; `DELETE /volumes/{name}`, `/images/{name}`, `/networks/{id}`; `POST /containers/prune`, `/images/prune`, `/volumes/prune`, `/networks/prune`, `/build/prune` |
| **forbidden** | everything else, in particular `archive`, `export`, `commit`, `plugins`, `swarm`, `services`, `nodes`, `secrets`, `configs`, `containers/create`, `images/create`, `build`, `containers/{id}/update`, `auth` |

A test sends every forbidden call through the client and expects a refusal before any request is sent. New calls only after asking (5.5).

The allowlist covers rosdock's own Docker code. The Compose CLI, which rosdock calls for deploys, has full access to the socket.

### 8.5 Docker Compose

- Always with `--project-name <stack>`, `--project-directory <dir>` and `--file` for each file, so that a `.env` cannot redirect the project (`COMPOSE_PROJECT_NAME`, `COMPOSE_FILE`).
- Deploy: write files → `pull --ignore-buildable` → `build --pull` → `up -d` (6.9). Never `--remove-orphans`, never `-v`.
- `DOCKER_CONFIG` points to a per-job directory with only the needed registry credentials (6.8).
- **On the server** (`docker compose config -q` before saving, 6.5): rosdock first checks with `compose-go` that every file Compose reads while loading (`include`, `extends.file`, `env_file`) stays inside the stack. It then runs Compose in an empty temporary directory with the stack's files. Secrets reach Compose as environment variables of the process, never as a file (D-17).

---

## 9. Container setup

| | Server | Agent |
|---|---|---|
| base | `scratch` without a shell; git and its libraries from Alpine packages (D-36) | `scratch` without a shell, as small as possible |
| programs | Docker CLI, Compose, git, sops ≥ 3.12.0 (fixed versions, checked checksums, licences under `/usr/share/licenses/`) | Docker CLI, Compose |
| user | root (uid 0) | root (uid 0) |
| capabilities | `cap_drop: [ALL]`, `cap_add: [CHOWN, DAC_OVERRIDE, FOWNER]` | same |
| other | `read_only: true`, `no-new-privileges`, `tmpfs` for `/tmp`, health check `rosdock-server healthcheck` (D-33) | same, health check `rosdock-agent healthcheck` |
| mounts | Docker socket, data directory, stacks directory (same path as on the host) | same |
| ports | UI port and optional agent port, plain HTTP, reachable only for the reverse proxy, which terminates TLS (section 5.15) | none: the agent opens every connection |

**Why three capabilities** (D-3): the agent writes into stack directories that belong to other users and gives new files the owner of the Compose file (5.6). Without `DAC_OVERRIDE` it could not write there, without `CHOWN` it could not set the owner, without `FOWNER` it could not set modes on files it does not own. Everything else stays dropped. Through the Docker socket the process is equivalent to root on the host anyway; these capabilities add no access beyond the mounted directories.

---

## 10. Cross-cutting rules

- **Configuration** (4.4): one source in `internal/config`; unknown `ROSDOCK_*` variables and invalid values abort the start with a suggestion for the closest valid name; every secret has `_FILE` and a direct variant (warning); both set = abort.
- **Logging** (6.16): `log/slog`, levels as specified, one start line, repeated lines at most once per 10 minutes with a counter, central redaction also at `debug`.
- **Errors:** API errors are `{"error":{"code":"stack.name.invalid","params":{…}}}` with a fitting HTTP status, without paths or stack traces; details in the log (5.10, 8).
- **Audit:** event codes with parameters, e.g. `agent.enrolled`, `agent.revoked`, `auth.login.failed`, `auth.locked`, `protocol.sender_mismatch`, `trust.change.pending`, `job.finished`.
- **Time:** UTC everywhere in storage and transport (8.1); conversion to a display time zone only in the UI: the browser's, the server's (`TZ`, UTC without it) or the host's (`timezone` from `_rosdock.yml`, else the UTC offset of Docker's `SystemTime`), chosen in the top bar and kept in the browser, default `ROSDOCK_UI_DEFAULT_TIMEZONE_MODE`. In the view "host", a time that belongs to no host (the audit log) is shown in the server's zone. Beside a time stands its zone when it is not the browser's; the tooltip shows UTC.
- **IDs:** 128-bit, time-ordered, random part from `crypto/rand`.
- **Go 1.27 or later**, for `crypto/mldsa` and `crypto/hpke` with MLKEM1024-P384. All protocol cryptography comes from the standard library.
- **Planned dependencies** (justified in `docs/dependencies.md` in the stage that adds them): Docker client (Apache-2.0), `compose-go` (Apache-2.0), `modernc.org/sqlite` (BSD-3-Clause), `golang.org/x/crypto` for argon2id/bcrypt (BSD-3-Clause), `filippo.io/age` only to create and parse age keys (BSD-3-Clause, B3), a YAML library (as used by `compose-go`), a WebSocket library (B6); UI: Vue, Vue Router, vue-i18n, CodeMirror 6, xterm.js, uPlot (all MIT), `intl-messageformat` for ICU plural forms (BSD-3-Clause, A2), a Markdown parser for the tasks (A6, D-105), `github.com/sigstore/sigstore-go` for signatures by identity and attestations (Apache-2.0, B2, D-131), `github.com/zricethezav/gitleaks/v8` for plaintext secrets in the repository (MIT, B1, D-132).

---

## 11. Stage mapping

| Stage | Parts of this document |
|---|---|
| A1 | 2.2, 8.1, 9, 10 (configuration, logging), `/healthz` |
| A2 | 7.1, 7.2 (auth, audit, settings, events), 6.4 (`sessions`, `auth_state`, `audit`) |
| A3 | 5 (without jobs, payload, logs, streams, D-54), 6.1, 6.2 (`sites`, `mute`), 6.3 (agent keys), 6.4 (agents, invites, trust changes, tokens, host snapshots, kv), 7.3, 7.6, 8.2 |
| A4 | in four parts (D-61): A4.1 5.8 and 5.12 (the jobs, with `reveal` as the first kind, D-54), 5.10 (full data), 8.4 (read); A4.2 graph, IP plan, machines; A4.3 in two parts (D-115): A4.3.1 routes, A4.3.2 findings; A4.4 image updates only (D-128, D-129); 6.2 (new keys, D-81) |
| G1 | design in two parts (D-106, D-109), after A4.2 and before A4.3: G1.1 variables, fonts, components, pattern page; G1.2 moving all pages and the frame over |
| V1 | publishing on GitHub (D-134 to D-138), before A5, in five parts: V1.1 preparing the repository (module path, changelog, documentation without anything internal); V1.2 the workflows and images on GitHub (D-136, D-137), so that CodeQL checks the whole code from the first push; V1.3 the organisation `rosdock` with its `.github` repository and the import (D-138); V1.4 the export and the first push (D-134); V1.5 the release `v0.1.0` (D-135) |
| A5 | export (D-140) and load test; the metrics (5.11, metrics tables with the buffer of the agents and the gaps of the server, D-126) and Prometheus are put off (D-157) |
| I1 | integrations with Sablier and dnsweaver (D-147 to D-149), one pull request |
| F1 | findings as the one place for what can be improved (D-159), after V1.5, one pull request |
| A6 | tasks (D-105) |
| B1–B7 | as listed per endpoint in section 7; B1 in several pull requests, first showing the stacks (D-150, D-151); B1 also the base image from the Dockerfile (D-130) and plaintext secrets when taking over, B2 and B3 their extension (D-132); B3.1 (right after B3) notifications (D-104) |

---

## 12. Decisions

Taken in stage 0. D-1 to D-4 were asked and answered on 2026-12-11. D-23 and D-28 to D-30 were requested on the same day, and D-9, D-25 to D-27 (post-quantum) and D-31 were decided on the same day. D-32 to D-37 were decided in stage A1 on 2026-12-11. D-38 was proposed in stage A1 and confirmed by the owner on 2026-12-12; D-39 was decided by the owner on the same day. D-40 to D-44 were decided by the owner in stage A2 on 2026-12-12. D-45 to D-55 were proposed and confirmed by the owner in stage A3 (D-45 at the owner’s request) on 2026-12-12; D-56 to D-60 are own decisions of stage A3, confirmed by the owner on 2026-12-14. D-61 to D-86 were proposed for stage A4 and confirmed by the owner on 2026-12-12; D-75 and D-76 go beyond the proposal at the owner's request. D-87 is an own decision of stage A4.1, confirmed by the owner on 2026-12-13. D-88 to D-91 were decided by the owner on the same day. D-92 and D-93 were decided by the owner for stage A4.2 on 2026-12-13; D-94 to D-101 were proposed for it and confirmed on the same day. D-102 (watching after an update), D-103 (Renovate and documentation in CI), D-104 (notifications) and D-105 (tasks) were decided by the owner on the same day, D-106 (design system) on 2026-12-14. D-107 to D-110 were proposed for stage G1 and confirmed on the same day. D-111 (mode `proxy`, after A2) was decided by the owner on the same day, and D-112 (nothing from the internet) requested on the same day. The others follow from the specification and are listed so they can be checked.

| ID | Decision | Reason |
|---|---|---|
| D-1 | Every agent ↔ server message is also encrypted end to end (HPKE, RFC 9180, KEM MLKEM1024-P384, ChaCha20-Poly1305) | someone with a valid TLS certificate, such as a TLS-inspecting company proxy, would otherwise read decrypted secrets, revealed values, shells and logs (answered; KEM per D-25) |
| D-2 | Security-relevant changes from the remote take effect only after confirmation (section 6.3) | someone with write access to the remote could otherwise swap an agent key and receive that host's secrets without any deploy, add an age recipient, or switch deploys to `immediate` (answered) |
| D-3 | Server and agent run as root (uid 0) with `cap_drop: [ALL]` plus `CHOWN`, `DAC_OVERRIDE`, `FOWNER` | 5.12 vs 5.6; section 9 (answered; root confirmed by the owner on 2026-12-12 in stage A1) |
| D-4 | Two job classes: `queued` and `direct` (section 5.8) | interactive actions must not wait for time windows or waves (answered) |
| D-5 | Findings are derived on the server, not on the agent | rules, thresholds and ignore lists live on the server; the agent stays small; the binding of all delivered data to the sender (5.3) is unchanged |
| D-6 | Every stream frame is encrypted and authenticated, not only the handshake | 5.3 requires every message to be protected; 6.20 names only the signed handshake |
| D-7 | Responses are bound to the request nonce; jobs are acknowledged explicitly | replays stay harmless after a restart; a lost response does not lose a job |
| D-8 | The invite token travels only inside the encrypted, signed `enroll` message | nobody in between can read it or bind it to another key |
| D-9 | No `ROSDOCK_AGENT_SERVER_PUBLIC_KEY`: the invite carries the fingerprint of the server key; the agent fetches the key, checks it and pins it (section 5.6) | decided on 2026-12-11: one thing less to copy; the variable was needed only for the first contact, was stale after a rotation, could be changed through the agent's own stack in the repository, and would be about 5800 characters long. Deviation from 5.3/5.4, which name the variable; the rule behind it (the agent knows the server key and runs only jobs signed with it) is unchanged |
| D-10 | One seed per party; all keys derived with HKDF-SHA-384 and separate labels | one secret per party; `_server/signing.key` stays one file |
| D-11 | Static UI shell and login page are reachable without login | the browser must load the login page; the files contain no data |
| D-12 | `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` also decides in mode `password` whether `X-Forwarded-For` is used for the client address | behind a reverse proxy, per-IP brute-force limits would otherwise lock out everyone at once |
| D-13 | In mode `proxy` the address restriction applies to login paths; agent paths, `/api/v1/` and `/healthz` are accepted from any address | these paths have their own checks; agents do not come through the login proxy |
| D-14 | The machine API returns the invite token, which carries the fingerprint of the server key | required by 6.12; documented exception to "the API never returns a key or a secret" (5.8) |
| D-15 | Interactive direct jobs expire after 2 minutes, queued jobs at the end of their time window or 24 hours after they became ready | 5.3 requires an expiry; values may change (O-3) |
| D-16 | `rosdock-server agent invite` uses a local Unix socket (section 7.6) | only the running server writes database and repository |
| D-17 | `docker compose config` on the server only after path checks, secrets via process environment | repo content must not read the server's keys (threat model, A8) |
| D-18 | sops: only age, metadata checked before every call, explicit recipients | a malicious `.sops.yaml` or file could otherwise make sops connect to arbitrary addresses (SSRF) |
| D-19 | The agent's data directory and the stacks directory must not overlap | otherwise adoption or deploy could read or overwrite the agent's key |
| D-20 | Job payloads with secrets are rendered on demand and never stored | 5.11: no secret in the database or in job logs |
| D-21 | Compression only for `state` and `metrics` | with compression the length of a ciphertext would depend on the content of secrets (side channel like CRIME or BREACH); the plain length stays visible |
| D-22 | The agent aggregates container metrics to 5-minute values before buffering | smaller buffer and less traffic; the server cannot verify agent data anyway |
| D-23 | The server can be reachable under several addresses; each agent has an ordered list and fails over (section 5.15) | asked for on 2026-12-11: UI under one name, agents also through VPN names or LAN addresses when available |
| D-24 | `ROSDOCK_AGENT_SERVER_URL` (5.4) becomes `ROSDOCK_AGENT_SERVER_URLS` | it is a list; 4.4 rule 4 requires the plural |
| D-25 | Post-quantum from protocol version 1: hybrid KEM MLKEM1024-P384 for encryption; two signatures, ML-DSA-87 and ECDSA P-384, both required; no Ed25519, no X25519 (section 5.2) | decided on 2026-12-11 after the NSA advisory of 2 December 2026 (inventory EdDSA and every curve except P-384 and P-521) and because of "record now, decrypt later"; each half protects if the other one fails; deviation from 4.1, which names `crypto/ed25519`; everything from the Go standard library |
| D-26 | Invite and pinning use the full SHA-384 fingerprint, not the 16-byte key ID | the fingerprint stands in for the key, so a second key with the same value must be infeasible to find, also with a quantum computer |
| D-27 | sops: only post-quantum age recipients; classic identities only to decrypt old files; sops 3.12.0 or later (section 8.3) | sops encrypts the data key per recipient; one classic recipient would undo the protection of every secret in a file |
| D-28 | Two ports: the UI port serves everything including the agent endpoints; the optional agent port serves only `/agent/v1/` with its own router (section 5.15) | requested on 2026-12-11: agents deliver through the UI address and through several agent-only addresses where nothing else is possible; a separation by host name alone protects nothing, because the client chooses the `Host` header |
| D-29 | `ROSDOCK_HTTP_UI_URL` is required; the UI port accepts only this host, except `/healthz` and `/agent/v1/`; `Origin` must equal it | separates the UI address from the agent addresses; protects against DNS rebinding; the `Origin` check compares with a fixed address instead of the request's own |
| D-30 | `ROSDOCK_AGENT_INSECURE_TLS_ENABLED=true` switches off the agent's certificate check, with loud warnings | requested on 2026-12-11 for addresses without a public certificate; no protection depends on TLS (D-1, D-25); safer than plain `http://`, which 5.4 already allows with a switch |
| D-31 | Every reveal writes an audit entry: who, when, which agent and container; never the values | decided by the owner on 2026-12-11 (AI review finding 17): after a stolen cookie (R-3) it is the only trace. Deviates from 6.14, which leaves revealing out of the audit log |
| D-32 | The server talks to the Git remote only over HTTPS with a token; the server image contains no ssh client | decided by the owner on 2026-12-11, answers O-1 differently from its recommendation: one program and its libraries fewer in the image. The token, how it reaches git without appearing in arguments, the repository configuration or logs, and an optional CA for the remote are fixed in A3 |
| D-33 | Two more subcommands: `rosdock-server healthcheck` (`GET /healthz` at `127.0.0.1`) and `rosdock-agent healthcheck` (reads the state that the agent's main loop writes to a private directory under `/tmp`); the Compose examples use them | requested by the owner on 2026-12-11: both containers get a health check in Compose, and the images have no shell and no curl. The agent counts as healthy while its main loop runs and Docker answers. The connection to the server does not count, so that a server outage does not make every agent unhealthy (decided on the same day) |
| D-34 | `ROSDOCK_CORE_MODE` (old `ROSDOCK_MODE`) is dropped | server and agent are two programs (3); decided on 2026-12-11 |
| D-35 | A variable enters the single source (4.4 rule 13) in the stage that uses it | decided on 2026-12-11: a variable of a later stage aborts the start as unknown, instead of being accepted without effect |
| D-36 | Both images are built `FROM scratch`, without a shell. git comes from Alpine packages: fixed Alpine release (by digest) and fixed git version, signatures and checksums checked by apk, installed for the target platform into an empty directory on the build machine, without emulation. Its libraries follow the security updates of the Alpine release; the image lists them with version and licence | decided by the owner on 2026-12-11: there is no static git with a published checksum, and building it from source would need emulation for arm (4.1) |
| D-37 | Renovate keeps the dependencies up to date (`renovate.json`); how it runs is an internal process | |
| D-38 | `ROSDOCK_LOG_LEVEL` and `ROSDOCK_LOG_FORMAT` keep their names from 6.16, although 4.4 rule 5 wants selection variables to end in `_MODE`. The naming test lists them as the only exceptions | proposed in stage A1, confirmed by the owner on 2026-12-12: 6.16 names them explicitly, and "level" and "format" are the usual terms; `ROSDOCK_LOG_LEVEL_MODE` would only be harder to find |
| D-39 | sops is built from the source of its fixed version for all four platforms, with the Go version of the image build, instead of using the ready-made binaries for amd64 and arm64. Findings that remain in sops' own dependencies are listed one by one in `.trivyignore.yaml`, per program, with reason and expiry date | decided by the owner on 2026-12-12: the ready-made sops 3.13.3 was built with Go 1.26.5 and carries 13 fixed Go vulnerabilities; deviates from 4.1 |
| D-40 | The PWA icons, the favicon and the logo on the login page come from the logo of the old version (`rosdock_python/web/logo`). Only the image is taken over, no code | decided by the owner on 2026-12-12: it is the project's existing logo; 2.1 forbids taking over code and logic, not images |
| D-41 | A range in `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` that covers more than one address gives a `warn` line at start and a permanent note under "Settings"; rosdock starts anyway | answers O-8, decided by the owner on 2026-12-12: any container in such a range can set the user header (threat model R-8); an abort would force a fixed address onto proxies in Docker networks |
| D-42 | Every `GET` outside `/api/`, `/agent/` and `/healthz` is answered with the UI shell (`index.html`), so that the UI can use normal paths such as `/audit`. Missing files under `/assets/` and `/icons/` and unknown paths under `/api/` and `/agent/` stay 404 | decided by the owner on 2026-12-12: the shell contains no data (D-11); bookmarks and reloads work without a list of pages kept twice, in Go and in Vue; extends the public list in section 7.1 |
| D-43 | The global limit against password guessing (5.2) is a rate: at most 60 login and reconfirmation attempts per minute across all clients, burst 30; above it 429 with `Retry-After`. The per-IP limits (growing delay from 5 failures, 15-minute lock from 10) stay | decided by the owner on 2026-12-12: slows distributed guessing and bounds CPU and memory for argon2id, without locking the admin out for 15 minutes (threat model R-5); 5.2 names no number |
| D-44 | The UI uses `vue-router` 5, the current major version, although it brings a build plugin for routes from file names with about 50 packages that rosdock does not use and that are not in the UI. They count as shipped packages (licence list, licence texts in the image) | decided by the owner on 2026-12-12; the proposal was version 4 with one dependency |
| D-45 | `ROSDOCK_REPO_POLL_INTERVAL_MINUTES` (default 15, `0` = only on demand) instead of `ROSDOCK_REPO_POLL_INTERVAL_SECONDS` (default 60), and a button "Fetch now" (`POST /api/repo/fetch`) | requested by the owner on 2026-12-12: only the server fetches, one call per interval, but changes from the remote (also revocations by deleting a key file there) arrive up to 15 minutes later; deviates from 6.1 |
| D-46 | The token of the Git remote goes to git as a Basic header `http.<remote>.extraHeader` through `GIT_CONFIG_COUNT`, only in the environment of the one call; user `ROSDOCK_REPO_REMOTE_USER` (default `rosdock`); redirects off; optional `ROSDOCK_REPO_REMOTE_CA_FILE` | answers the open part of D-32; no helper program and no shell needed; confirmed by the owner on 2026-12-12 |
| D-47 | Without a reachable remote, commits stay local and are pushed later ("push pending"); the fetch before a commit is bounded; the answer to an action does not wait for the push. A rebase conflict of local commits is reported, nothing is adopted, local commits go on | revocation must take effect at once (5.3) and never fail because the Git host is down; confirmed by the owner on 2026-12-12 |
| D-48 | Sites already in A3: an agent with a site goes into `sites.<site>.agents` of `/_rosdock.yml` with the commit that creates it. The reader of `_rosdock.yml` knows only the keys of the stages built so far and refuses others with their line; also refused: keys that are not plain names, anchors and aliases, control characters. An invalid file keeps its last valid content in effect, with a warning in the UI and an audit entry. rosdock edits the files as a YAML node tree: comments and order stay, indentation becomes 2 spaces | 6.12 and 5.8 need sites; like D-35 for variables; the fuzzer found the cases of the second sentence (review A3); confirmed by the owner on 2026-12-12 |
| D-49 | Muting is `mute: {until: <RFC 3339>, reason: <text, optional>}` in `<agent>/_rosdock.yml`, at most 366 days ahead; the button writes it, "Unmute" removes it; an expired entry has no effect and is not removed automatically | 6.23 names no key (section 6.2); nothing is deleted without a person (1.2); confirmed by the owner on 2026-12-12 |
| D-50 | `invite` for an agent that was created but never enrolled gives a new token and ends the older ones; 409 only for an enrolled agent; a revoked agent needs `replace` | a second run of Ansible after 15 minutes succeeds; revoking stays deliberate; confirmed by the owner on 2026-12-12 (the rule for revoked agents is an own addition) |
| D-51 | The invite shows one block to paste: it writes `/opt/rosdock/compose.yaml` (until D-91 `/opt/docker/rosdock`) (hardened as in `examples/agent`, addresses filled in) and `secrets/invite-token` with `umask 077` and starts the agent; `./secrets` is mounted as a directory, so the token file can be deleted after enrollment | 6.12 asks for a command to copy; confirmed by the owner on 2026-12-12 |
| D-52 | Machine tokens: `rdt1.<id>.<secret>`, only SHA-256 stored; expiry required, at most 365 days (90 suggested; since D-113 also "never expires", only on purpose); scope: sites and/or name patterns with `*` and `?`, or "all agents" chosen explicitly; optional client ranges; 60 requests a minute per token, burst 30; every request in the audit log; revoking without reconfirmation; at most 200 active tokens | 5.8 names rights, scope, expiry and ranges without numbers; confirmed by the owner on 2026-12-12 (the maximum of 200 is an own addition) |
| D-53 | Commit messages use the keys `commit.*` of the UI's translation files, with simple placeholders only (no plural or select), formatted by a small function in the server; `npm run check:i18n` enforces it; the server embeds every language file | 6.2 asks for the same files as the UI; no MessageFormat library in Go; confirmed by the owner on 2026-12-12 |
| D-54 | The jobs (descriptors in `poll.ok`, `acks`, `jobs.json`, expiry, `job.result`, table `jobs`, threat model M-PROTO-06/07, O-3) come in A4 with `reveal` as their first kind | A3 has no kind of job; code without a user would be tested only with an invented kind (1.8); confirmed by the owner on 2026-12-12 |
| D-55 | `ROSDOCK_CORE_HOST_NAME` is required from A3. Reserved agent names: the server's host name and `server`, the name of the server in the protocol | the name is reserved before an agent can take it (section 6.1); confirmed by the owner on 2026-12-12 |
| D-56 | The server's repository is bare: no working tree, every read from Git objects, commits through a private index, rebase with `git merge-tree`. The hardening of git goes through `GIT_CONFIG_COUNT` with `GIT_CONFIG_GLOBAL=/dev/null` instead of a configuration file in `home/` | own decision of A3: nothing in the repository can reach the file system of the server through a checkout; settings in the environment take precedence over the repository's own configuration; deviates from sections 6.5 and 8.2 of stage 0 |
| D-57 | The accepted agent keys are the columns `key_id` and `public_key` of `agents`; there is no table `trusted_agent_keys` and no `repo_state`. Every commit about an agent writes its accepted key into `_agents/<agent>.pub`, or removes the file, from the database at the moment of the commit, whatever action caused it | own decision of A3: one place for the trust state; repository and database agree in any order of commits; the repository's refs already hold its state |
| D-58 | In A3 `state` carries only the object `host` (Docker `info` and `version`); `enroll` has an empty `from`, and answers to a not yet enrolled agent are addressed to its key ID. The agent image contains the CA certificates (the bundle file of `ca-certificates-bundle`) | own decision of A3: the rest of the state is A4; the agent learns its name from `enroll.ok`; the agent now checks the server's public certificate |
| D-59 | Limits of section 5.16 for unauthenticated agent requests: 2 failures a second per IPv4 address or IPv6 /64 (burst 120), 50 a second overall (burst 2000), then 429 before decryption; audit entries for refusals at most once a minute per event, agent and address, with their number. Per agent 10 requests a second (burst 30), the long poll included | own numbers of A3; generous per address because of carrier-grade NAT; the load test (A5) checks them |
| D-60 | Two more browser endpoints: `POST /api/repo/fetch` (D-45) and `POST /api/trust/imported/acknowledge`; the navigation counts unreachable agents and open trust changes; the admin socket answers only `POST /invite` | own decisions of A3 |
| D-61 | Stage A4 is built in four parts, each with its own pull request and security review (`docs/security/reviews/A4.1.md` …): **A4.1** jobs with `reveal`, all Docker data (6.18), the server's own host, pages for host, containers, volumes, images and networks, start/stop history, time zones (8.1); **A4.2** graph, network colours (6.21), IP plan, machines (6.24), overview, sites, host list, search; **A4.3** reverse proxies and login services (6.15), findings (6.19), internet access (11.1); **A4.4** image updates and host packages (D-88; narrowed by D-128 to the image updates) | A4 is about three times the size of A3; smaller reviews find more. Deviates from 11 (one stage, one pull request) |
| D-62 | Nginx Proxy Manager moves to B3 (answers O-5). Until then rosdock recognises NPM by its image and shows its routes as "not evaluated" | the agent would need read-only credentials as a secret, which exist only from B3, and a local connection to NPM |
| D-63 | Proxy configuration from files (Traefik dynamic files, Caddyfile, `config.yml` of cloudflared, SWAG configurations) is read from the repository at a fixed commit and takes effect once the files are there (B1 or committed by hand). Which file belongs to which proxy follows from the proxy container's mounts below `ROSDOCK_DOCKER_STACKS_DIR` (default `/opt/docker`, A4.3); a mount elsewhere stays "not evaluated" | 6.15 names the repository as source; the agent reads no files outside the stack directory (6.18) |
| D-64 | Image update detection is part A4.4 (answers O-7). Private registries need credentials, which come as secrets in B3. Registries that resolve to private addresses stay refused; there is no exception list for now (answers O-6) | 2.1 counts image updates as viewing; 5.9 |
| D-65 | A4 shows the resource limits of a container only; measured values (CPU, memory) come with the metrics in A5 | 6.22: the UI never asks an agent live; the old version showed them at every collection |
| D-66 | Internet access (answers 11.1) is two settings per host in `_rosdock.yml` (global, site, agent): `internet: {inbound: public\|forwarded\|none, outbound: direct\|proxy\|none}`, defaults `public` and `direct`. `inbound` decides the internet cloud and whether a route counts as `internet`. A container without network has no internet; one only in `internal` networks has internet only through a container with `rosdock.role: egress` that gets out itself; one with a normal network or `network_mode: host` inherits `outbound`. Names of set `HTTP_PROXY`/`HTTPS_PROXY` variables are shown, never their values. `ROSDOCK_VIEW_INTERNET_MODE` is dropped | the old version mixed both directions: `ROSDOCK_INTERNET` meant reachable from the internet, the globe at a container meant "network not internal", so a host showed "no internet" and every container "direct". Deviates from the mapping in 4.4 |
| D-67 | Network purposes and hubs follow the old version (`purpose_of`, `role_of`, `hubOf`): a network has a purpose if its range lies in the purpose's range; a name pattern counts only when set; placeholders `{service}` and `{hub}` (`{hub}` = `ROSDOCK_NET_PURPOSE_<PURPOSE>_NAME`); a colour only from `_COLOR`, otherwise automatic (6.21); no guessed hub: without one the network is drawn as a line between the stacks | 2.1 asks before taking logic over; the old version guessed the alphabetically first member and had a fixed palette |
| D-68 | The checks of the IP plan (old `ipAnalysis`) become findings with codes: only when the setting is present, one finding per object and cause at the highest level, naming rule of 6.19, overlaps also for IPv6. The planner stays as before | the old version checked against `172.16.0.0/16` without a setting, used a wrong naming rule and gave several warnings per cause (6.19) |
| D-69 | Routes follow the model of 6.15. Traefik: a redirect is recognised by the middleware type (`redirectscheme`, `redirectregex`), middlewares are resolved from the labels of all containers, also stopped ones; the check for health paths (`rosdock.health`, with the `PathPrefix` trap) is taken over unchanged; VPN entrypoints come from `_rosdock.yml` (D-81) instead of the fixed name `wg_signage` | the old version detected redirects by name, saw only running containers and knew only Authentik |
| D-70 | Sablier is recognised by the label `sablier.enable=true` or the Traefik plugin middleware `sablier` | old `sablier_of`, unchanged |
| D-71 | Hidden arguments (6.18): every element of `Cmd` and `Entrypoint` is checked on its own and inside (for `sh -c "…"`), in the forms `--name=value`, `name=value`, `--name value` and `-name value`; passwords in URLs (`user:pw@`) are always hidden; name patterns match regardless of case. `ROSDOCK_COMMAND_MASK` and the label `rosdock.command` are dropped | the old `mask_command` worked on one string and could be switched off, which 5.5 no longer allows; hiding too much is harmless, a click reveals |
| D-72 | A container has the Docker socket if a bind mount's source ends in `docker.sock` or `containerd.sock`, or is a parent directory of the default sockets (`/`, `/run`, `/var/run`, `/run/docker`, `/var/run/docker`, `/run/containerd`) | the old `isSock` missed mounts of a parent directory |
| D-73 | The entry of a host is a recognised reverse proxy (6.15) or a container with the label `rosdock.role: entry`. The guess "publishes 80 and 443" and `ROSDOCK_VIEW_ENTRY_CONTAINERS` are dropped | 6.15 recognises proxies by image or `_rosdock.yml`; a guess would mark any web server as entry. Deviates from the mapping in 4.4 |
| D-74 | The egress proxy (`rosdock.role: egress`) works as in the old version (`egressVia`, `inetAccess`: reachable through an `internal` network, helpers of the proxy's own stack excluded, bypass reported), together with D-66 | old logic, no weakness found |
| D-75 | Image updates follow the old logic (`parse_ref`, `newer_tag`, `version_key`, `stable_newer` with channel tags, `base_status`). **Allowed registries are kept only in the UI**: `registries` in `/_rosdock.yml`, every change a commit and an audit entry, adding without reconfirmation; without the key the nine public registries of the old version apply. Token and CDN hosts come from a fixed, documented table and only for listed registries; after DNS resolution no private, loopback or link-local address; HTTPS only. Tag patterns use Go's `regexp` without a helper process. `ROSDOCK_REGISTRY_ALLOWED_HOSTS` is dropped; the page "Registries" (list) comes in A4.4, credentials in B3 | decided by the owner on 2026-12-12. The rule of 5.9 stays, only the source of the list changes; whoever adds a registry can only cause requests without credentials to public addresses. Deviates from 4.4 and from the variable named in 5.9 |
| D-76 | `ROSDOCK_UPDATE_COMMAND_TEMPLATE` and the SSH settings of the old version are dropped. Updates are started in the UI from B2 (deploy) and B5 (automatic); until then the update page shows what is new, without a command | decided by the owner on 2026-12-12. Deviates from the mapping in 4.4 |
| D-77 | Link to a changelog: label `rosdock.changelog`, otherwise the release page from `org.opencontainers.image.source` (GitHub, Codeberg, GitLab); only `http(s)` links | old `changelog_url`; the label is not in the list of 2.1 |
| D-78 | Start and stop times are derived on the server from `StartedAt` and `FinishedAt` of the delivered state, which Docker sets to the exact times, and stored in `container_history` for `ROSDOCK_CORE_METRICS_RETENTION_DAYS` (default 7, from A4.1); a container that disappears is recorded as gone at the time of the state. Times while the agent was not reachable count as unknown (`host_gaps`). Several starts within one delivery (a few seconds) show only the last one; the restart count shows the others | old `hist_*` (7 days, file); exact times without a change of the protocol or the agent, nothing lost when a delivery fails. Changed by the owner on 2026-12-12 from "Docker events on the agent" |
| D-79 | The graph is an own TypeScript module (pure functions, Vitest), drawn as SVG through Vue templates, without a graph library, with the model of the old version (stack frames, hub boxes and rings, a lane per purpose, column "without members", group "without Compose", internet cloud). Old tests kept: no overlap, empty hub networks, shared descent, no lines through other boxes, egress cases, shared network namespace, hub network of another stack, search, chip contrast, filter, network labels; adapted: hatching (new protection kinds), IP plan, host choice as DNS tree; dropped: `wg_signage`, SSH command, old language files, JSON export (new in A5) | 2.1 allows the old layout as a template; principle 1.5 |
| D-80 | Environment variables are global (IP plan, purposes, UI); what differs per host is in `_rosdock.yml`. `ROSDOCK_CORE_COLLECT_INTERVAL_SECONDS` (default 30) and `ROSDOCK_CORE_DISK_USAGE_INTERVAL_SECONDS` (default 3600) are set on the server and go to the agents in `poll.ok` (`settings`), together with `redact_patterns`; the agent host keeps only the variables for the connection (5.4). Per agent they become adjustable in B7 (6.13) | in the old version every host had its own environment |
| D-81 | New keys in `_rosdock.yml`: `internet` (D-66; global, site, agent), `vpn_cidrs` (WireGuard ranges, 6.19; global, site, agent), `proxies` (per container name: `kind`, exposure per entrypoint such as `{wg_signage: vpn}`; agent), `ignore.networks` (`<network>: {codes, reason}`; global, agent), `registries` (D-75; global). The UI writes machines into the global file; they are also read under `sites.<site>`; a machine in both places is a finding at level `error` | 6.2 names these keys only after asking |
| D-82 | Reveal: one direct job per click, for one value or for all of a container; the agent reads the container again and checks its ID; without an open poll of the agent the answer is `agent.unreachable` at once, otherwise the request waits at most until the job expires (2 minutes); at most 30 reveals a minute per session. Job expiry stays fixed (answers O-3) | R-3 accepts reveal without reconfirmation; the limit bounds load and mass reading |
| D-83 | Network colours (6.21): 8 colour families with 3 tones each; the family follows from a hash of the Compose project (otherwise of the network name), the tone from the network name; no green, yellow or red; tests check AA contrast and the distance between colours under simulated red-green deficiency. The colour picker asks "all hosts" or "this host" | 6.21 asks for stable colours, families per stack and readability |
| D-84 | Time zones (8.1): `ROSDOCK_UI_DEFAULT_TIMEZONE_MODE` defaults to `browser`; `timezone` in `_rosdock.yml` must be an IANA name; a clock skew above 5 minutes is also a finding | 8.1 |
| D-85 | Overview (9): the number of updates comes with A4.4; waiting jobs stay hidden until B2; the search (Ctrl+K) runs on the server over hosts, containers, networks, IP addresses, sites and machines | 9 |
| D-86 | Finding codes are listed in `docs/findings.md` (en/de). For known images with their own login rosdock only suggests `app-login`, never sets it; the switch that writes the label comes in B2 | 6.15: never report "protected" when it is not certain |
| D-87 | The server's own host (`ROSDOCK_CORE_HOST_NAME`): the collector and the jobs of the agent live in `internal/hostrun`; the agent delivers over its connection, the server hands the state to its registry in-process and runs the jobs of its host there, at most 4 at once. State and jobs are stored like those of an agent (`host_snapshots`, `jobs`, audit entries name the host). The host has no key, no invite and no long poll; the actions on agents (revoke, replace, mute, trust) do not apply to it, and the agent list does not show it. It counts as reachable while the server runs; whether Docker answers is its own status. The server reads its Docker through `ROSDOCK_DOCKER_HOST_URL` (default `/var/run/docker.sock`) and starts without it. It loads the settings of the repository before it serves and before it collects, so that the first state of its host and the first settings of an agent are hidden by `redact_patterns` | confirmed by the owner on 2026-12-13. "Same code as the agent, without network" (3); an agent key for the own host would put a key into `_agents/` that nobody can replace or revoke |
| D-88 | **Host packages, optional.** A small POSIX-sh script `rosdock-host-check` comes with the agent image (printed by `rosdock-agent host-script`); the administrator installs it on the host with a systemd timer (every 6 hours), so an image update never changes code that root runs. It runs as root: `apt-get update` (waiting for the apt lock), the upgradable packages with installed and new version and whether they come from a security source, and whether a reboot is needed (`/var/run/reboot-required`; outside containers such as LXC also the running against the newest installed kernel). It writes a plain line format, not JSON, into a folder, **default `/opt/rosdock/host-check/`** (D-91), next to the agent's `compose.yaml`; another folder is an option of the script, atomically by renaming. The agent, and the server for its own host (D-87), reads the folder **read-only** at the fixed container path `/host-check`; which host folder that is, the mount decides. **Without the mount the feature is off**, without a warning and without a variable; a mounted folder without a file, or with one older than two days, shows as stale, a script older than the image as outdated. The agent checks the content strictly and with size limits and sends it with the state. rosdock shows the updates (of them security) and "reboot needed" on the host page and in the host list, where both sort as problems; it installs nothing. apt first, other package managers later. Set aside without a stage (D-128) | decided by the owner on 2026-12-13. A file instead of a port on 127.0.0.1: the agent keeps no listening port (2), nobody else on the host can report, and the result waits while the agent is down. Its own folder instead of the agent's data folder: that holds the agent's private key (mode 0700) and stays the agent's alone |
| D-89 | Every version is built as an image and tested internally before it is published (D-134); the public images: D-136 | internal process |
| D-90 | Internal process of the CI; the checks on GitHub: D-137 | |
| D-91 | **rosdock's own folder and networks.** On every host rosdock lives in **`/opt/rosdock`**, outside the stacks directory `/opt/docker`: `compose.yaml`, `secrets/` and the data folder **`./data`**, mounted as `./data:/data` instead of a named volume, so that it lies next to the Compose file and is backed up with it (server: keys, database, repository; agent: its key). The Compose project is named `rosdock` (`name: rosdock`). The server is only in the network **`rosdock`** (`172.30.0.0/28`, dynamic addresses only from `172.30.0.8/29`), which it shares with nothing but the reverse proxy; the proxy joins it with the fixed address `172.30.0.2`, the one address in `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS`, and rosdock publishes no port. The agent is in its own network **`rosdock-agent`** (`172.30.0.16/28`) and publishes no port. This applies to `examples/`, the copy block of the invite (D-51) and the Ansible example, which also refuses a folder inside `/opt/docker`; `examples/examples_test.go` checks it | decided by the owner on 2026-12-13. `./data` inside `/opt/docker/rosdock` would break D-19: adopting or deploying a stack could read the agent's key or put it into the repository. A network shared with other containers would let each of them reach rosdock past the proxy and, in mode `proxy`, send the user header itself. A fixed range keeps rosdock's examples within its own rules (6.19) |
| D-92 | **Environment variables only where they must be.** A variable is only for what has to be fixed before the server reads its repository, or what decides security: data folder, ports, login, trusted proxies, Git remote, logs and the connection of the agents; the variables of A1 to A4.1 stay. Everything else is kept in the UI and stored in `/_rosdock.yml`, each change a commit and an audit entry, effective without a restart; a file that cannot be read keeps its last valid content (D-48). For A4.2 the key `ip_plan` replaces `ROSDOCK_NET_*` (purposes as a list, whose order replaces `ROSDOCK_NET_PURPOSE_ORDER`), and the key `graph` replaces `ROSDOCK_UI_COLLAPSE_NETWORKS_AT_COUNT` and `ROSDOCK_UI_LINES_MAX_MEMBERS`; both are edited on the page "IP plan and graph" of the settings. The settings of later stages named in 4.4 (`ROSDOCK_UPDATE_*`, `ROSDOCK_QUEUE_MAX_PARALLEL`) are checked against this rule in their stage | decided by the owner on 2026-12-13. Whoever can push to the remote can change these settings as well; that is only acceptable for settings that cannot weaken a security rule, which is why login, proxies and the remote stay variables. Sites (since A3) and machines are the accepted exception: they set the scope of machine tokens (R-22). Deviates from the mapping in 4.4 |
| D-93 | **The site is kept only on the server.** The site of an agent and its machine are set in the server's repository: in the UI, through the API (an invite takes a site only with a token whose scope names it, 5.8) or by editing the repository. The agent has no variable for it, does not know it and sends nothing that changes it, so a compromised agent cannot move itself into another site and thereby into the scope of other tokens | decided by the owner on 2026-12-13. So since A3; written down because the site decides the scope of machine tokens |
| D-94 | Scope of A4.2 (D-61): the graph without internet cloud, globes and egress (D-66, D-74) and without the protection of routes, which depend on proxies and internet access (A4.3); until then only a container with `rosdock.role: entry` is an entry. The IP plan with matrix, stack grid, progress and planner; its checks (D-68) and the colours of the cells by finding come with the findings in A4.3. Machines without Prometheus values and without guests from the pve-exporter (A5); contradicting sites and a machine in two places show as a note until A4.3, then as finding `error`. The overview gets the columns errors (A4.3), updates (A4.4) and waiting jobs (B2) with their stages | confirmed by the owner on 2026-12-13 |
| D-95 | **Service numbers and planner.** The number of a hub network counts in /24 steps from the start of its purpose's range, from 1. The `cidr` of a purpose is IPv4 from /16 to /23. The planner is taken over: Compose blocks to copy, a stack network with the next free /24 of `stack_cidr` (counting on from the lowest one in use) and a random IPv6 ULA /64, hub networks `internal: true` with one number for all chosen purposes and the `docker network connect` commands; it offers no number beyond the smallest purpose range. The hint `traefik.docker.network` returns in A4.3, when the hub is recognised as Traefik; writing into the repository comes with the editor (B2). Without `stack_cidr` there is neither stack grid nor stack planner | confirmed by the owner on 2026-12-13. The old version (`numbering`, `planHub`) took the third octet as number and added it to the start of the range, which is only right for a /16; planner from `ipPlanner`, `planCommands`, `nextStackNet` |
| D-96 | **Progress away from the old flat network** (`ip_plan.legacy_network`): done is a container outside the old network that is in at least one hub network; open is a container in the old network; entries and hubs do not count | confirmed by the owner on 2026-12-13. The old `renderIp` counted `traefik.enable=true`, which only knows Traefik |
| D-97 | **Colour picker** (6.21, D-83): one of the 24 tones of the palette or any `#rrggbb`; rosdock picks the dark text `#1b1f27` or white itself, whichever contrasts more: for the palette that is at least WCAG AA, for a free colour of middle lightness (such as `#808080`: 4.2:1 and 4.0:1) neither reaches it; a free colour close to green, yellow or red gives a warning and is saved anyway. Each change is a commit and an audit entry, without reconfirmation; "this host" writes `<host>/_rosdock.yml`, for the server's own host too | confirmed by the owner on 2026-12-13 |
| D-98 | **Machines in the UI** (6.24, D-81): forms for a machine (name, site, guests without rosdock with kind and VMID) and for the machine of an agent (name, kind, VMID), each change a commit and an audit entry, without reconfirmation. New machines go into the global file, existing ones are changed where they are. A machine that agents point to cannot be deleted; the answer names them. Machine names follow the rule of site names. If the site of an agent in `sites` contradicts the site of its machine, the agent is shown at the machine's site and counts for the scope of no machine token. `/api/v1` gets no machine endpoints in A4.2 | confirmed by the owner on 2026-12-13, together with D-93. The safe direction: a contradiction must not widen the scope of a token |
| D-99 | **Start page, sites, host list** (9, 1.9): with sites the start page shows a card per site with hosts, unreachable agents and containers (running of all), problems first, and a card "without site"; without sites it is the host list. The page of a site lists its machines (with the number and state of their guests) and its hosts, both with sort and filter. The host list shows the columns site and machine only when there are any, sorts problems first by default and by name like a DNS tree (labels from the right); the separate host drop-down of the old version goes. Muted agents are no problem and show grey as "muted" | confirmed by the owner on 2026-12-13. Adapted from the old test "host choice … DNS tree" (D-79) |
| D-100 | **Search** (Ctrl+K, extends D-85): on the server over hosts, containers, networks, IP addresses (the address of a container or the subnet that contains it), sites, machines, stacks (Compose projects) and guests; from 2 characters, at most 8 hits per group | confirmed by the owner on 2026-12-13 |
| D-101 | **Graph model on the server, layout in the browser.** The server computes purpose, hub and colour of each network in Go (`GET /api/hosts/{agent}/graph`); the TypeScript module of D-79 lays out and draws. Below 640 px the graph is a list (stack, containers, networks); a button opens it full screen with dragging and two-finger zoom | confirmed by the owner on 2026-12-13. Findings, search and overview need the same classification on the server from A4.3 |
| D-102 | **Watching after an update**. After `up -d` in a rollout (6.9), in a wave (6.10) and in automatic image updates (6.11), rosdock watches the containers for a while, **2 minutes by default**. There is one value for all, set in `_rosdock.yml` and in the UI; no environment variable and no label per container (D-92). It watches restarts, exit code and health check, and log lines with a warning or an error (`WARN`, `ERROR`, `FATAL`, `panic`, `Traceback`, `level=warn`, `level=error`; more patterns in `_rosdock.yml`). The result is shown on the job and on the container: "clean", "with warnings (n)" or "error", with at most 20 striking lines, redacted first with the rules of A4.1 (logs can hold secrets). rosdock only reports: there is no automatic rollback (that stays with the self-update, 6.9); in a wave, errors and restarts stop the wave, warnings only when set so. Lines that came before the update as well count for now. B2 names the keys; built in B2 | decided by the owner on 2026-12-13. Adds to 6.9 to 6.11: there a job ended with `up -d`, and "stable" in 6.10 was not defined. One value instead of a label per container because the owner wants as few knobs as possible |
| D-103 | Renovate writes generated files such as `THIRD_PARTY_LICENSES` itself; internal process | |
| D-104 | **Notifications** (6.25). The server sends events over outgoing channels, built like Uptime Kuma (one adapter per service with `send`), but with few adapters of its own: `webhook` (a fixed JSON or an own body from a `text/template` over the same fields, extra headers), `ntfy`, `gotify`, `email` (SMTP) and `apprise` (an Apprise API), which reaches the other services (Telegram, Discord, Matrix, Teams, Signal, SMS …). Events come in groups (agents, containers, rollout, host, findings, repo, security; later waves, updates, agent care, tasks), each with a severity (info, warning, error). Rules per channel: groups, lowest severity, optionally only some sites or hosts; no rules per container or per event. One message per cause until it is resolved, then one "resolved"; at most 30 per channel and hour, beyond that one summary; a muted agent (6.23) sends nothing. Channels and rules in `_rosdock.yml` and the UI, no environment variable (D-92); the secret parts encrypted with sops/age in the repo (6.8), never in the database (5.11). A channel created or changed on the remote sends only after a confirmation in the UI (R-22). Only the server sends; targets in the internal network are allowed, no redirects to another host, timeout 10 s, three tries, only the status of the answer counts. Built in a stage of its own, B3.1, right after B3; later stages add their events | decided by the owner on 2026-12-13. The plan had no notifications. About 100 adapters as in Uptime Kuma would be code, secrets and tests for services nobody here can check; Apprise covers them. Not before B3, because without sops/age there is no place for the secrets |
| D-105 | **Tasks** (6.26). A lean task list in rosdock, in the file `_tasks.yml` of the repository, not in the database; every change in the UI is a commit with the name of the signed-in person (D-92), so Git holds the history. A task has a title (plain text, at most 200 characters), a text in Markdown (at most 10 KB), open or done with time and person, priority low, normal or high, free tags, an optional due date (a day; overdue from the next day in the server's time zone) and links to hosts, stacks, containers (by host and name), sites and machines; at most 2 000 tasks. Markdown is parsed into tokens and rendered directly as Vue elements, never as an HTML string and never with `v-html` (5.10); HTML in the text shows as text, links only `http`, `https` and `mailto`, no images. A page with filters, a box "Open tasks" on the start page, counts and "Add task" on host, stack and container, the search (D-100); later a group "Tasks" in the notifications (D-104) and the tasks in the JSON export, not in the anonymised one. Not in the first stage: assignees, comments, attachments, sync with Gitea or GitHub issues. Built in a stage of its own, A6, after A5 | decided by the owner on 2026-12-13 (repository, A6 after A5, due date). Markdown at the owner's wish. In the repository rather than the database: history, editing in an editor and a new server for free; the price is one commit per change. A6 needs only hosts, sites and machines, which exist since A4.2 |
| D-106 | **Design: an own design system** (stage G1, after A4.2 and before A4.3). The UI gets its own small design system, no CSS framework (4.2): colours, spacing, font sizes, radii and heights as CSS variables in one place, plus Vue components every page uses (page header with actions, box with a header bar, list of facts, button in four kinds, status badge, notice, form field, empty state, table, tabs). The style mixes two drafts: from B the dense, calm display for much data (small type, boxes with a header bar, technical values in a monospace font), from C the plain-language summary in the page header and notices about problems as a box of their own with a next step. Controls at least 44 × 44 px on touch devices and at least 24 × 24 px with a mouse (9, WCAG 2.5.8). Texts follow `docs/i18n/glossary.md` ("Who we write for"), without addressing the reader. Order: screenshots of all pages and a list of flaws; variables, components and a pattern page that only the development mode serves; the owner approves the look on the pattern page; all pages move over, with the E2E tests in all six projects. From A4.3 on, new pages use only these components. Recurring elements and flows are never rebuilt per page (9, "Bausteine statt Einzelanfertigung"). Colours come from the logo, each with a mark, a text step (at least 4.5:1 on white and on the tint) and a tint: navy `#1B4F72` as the main colour (white text 8.7:1); blue `#2E86AB`, text `#186F91`, tint `#E3F0F8` for links and notes; red `#E4572E`, text `#BA3607`, tint `#FBE4DE` for errors; amber `#F2A541` only as a fill with text in the logo's dark navy `#12344B` (6.3:1; the normal navy reaches only 4.25:1 there), mark and text `#9A5700`, tint `#FDF0D9` for warnings; green (not in the logo, lightness and saturation of the logo blue) `#539261`, text `#3A7548`, tint `#E6F4E9` for "all fine"; grey from navy `#65747F`, text `#5C6A74`, tint `#EEF1F5` for quiet things. A state always shows a symbol and a word. | Decided by the owner on 2026-12-14, after the host page looked "thrown together": design is the next stage; draft B goes in the right direction, a mix of B and C is wanted; an own system rather than daisyUI; 44 px only on touch; impersonal texts. On the same day the owner approved the host page draft that mixes B and C, and asked that red, yellow and the other colours follow the logo and that recurring elements are built as components, so that no page reinvents the wheel. An own system because Tailwind and daisyUI contradict 4.2, would bring a build tool with native binaries, and their default look would need heavy bending for the dense display |
| D-107 | **Fonts served by rosdock** (G1). The UI uses the fonts of the draft: Inter for text, Space Grotesk for headings and large numbers, IBM Plex Mono for technical values. rosdock serves them itself as woff2, from the Fontsource npm packages, Latin characters only; never from another server (5.10). A missing character falls back to the system font. The fonts are under the SIL Open Font License 1.1, which covers only the font itself; it is therefore also allowed for fonts (4.3), for packages under `@fontsource/` and `@fontsource-variable/` | Confirmed by the owner on 2026-12-14. The CSP forbids Google Fonts, and every page view would reach Google; system fonts would look different from the approved draft on every computer |
| D-108 | **Frame of the UI** (G1). Header as in the draft: logo and name, a search field with the hint Ctrl+K, a small button with the chosen time zone that opens a menu with time zone and language, and sign out. Pages below an area highlight it in the navigation (a host highlights "Hosts"). Below 640 px the bar at the bottom holds five items: overview, hosts, agents, audit log and "More" with machines, repository, API tokens and settings; a count on an item under "More" shows on "More" too. Pages below an area show a path (Hosts / web-01) instead of back links of their own | Confirmed by the owner on 2026-12-14. Eight items did not fit side by side at the bottom, two large selects for time zone and language pushed the search into a magnifier, and there were three kinds of back links |
| D-109 | **Pattern page and the parts of G1**. The pattern page is an entry of its own, `web/patterns.html`, which only the development server (`npm run dev`) serves; it does not go into `dist/` or the image. For the approval it is also published as a private page. G1 has two parts: G1.1 variables, fonts, components and the pattern page, merged after the approval; G1.2 moves all pages and the frame over, with the review `docs/security/reviews/G1.md`. There is one density; the compact/comfortable switch of the draft does not exist, touch devices get 44 px through `pointer: coarse`. The focus ring is the logo blue, not red, and borders of input fields reach at least 3:1 (WCAG 1.4.11) | Confirmed by the owner on 2026-12-14. The approval should work without a running server and on any computer; a switch would be one more knob. The red focus ring made an empty field look like an error |
| D-110 | **An agent that never connected**. An agent that was created but never reported is not a problem: the site card shows it in a quiet line of its own ("1 agent waits to be set up"), the host list a dash instead of "0 of 0 running", the agent's page only the facts that exist. Done in G1.2 | Confirmed by the owner on 2026-12-14. In the survey of G1 a site said "All fine" without naming the waiting agent |
| D-111 | **Mode `proxy` without reconfirmation; signing out through the login proxy** (after A2, deviating from 5.2). In mode `proxy` the login proxy alone protects rosdock: routes under `/api/confirm/` need only the session, `Origin` and the CSRF token, `POST /api/confirm/session` answers 409 `auth.reconfirm.unneeded`, and typing the own user name is gone. `ROSDOCK_AUTH_PASSWORD*` and `ROSDOCK_AUTH_TOTP_SECRET*` are refused at start in mode `proxy`. Before revoking or replacing an agent the UI asks "Really …?" itself. New optional variable `ROSDOCK_AUTH_PROXY_LOGOUT_URL` (mode `proxy` only, `https://`, `http://` only for localhost): with it the UI shows a sign-out button that ends the session in rosdock and then opens that address; without it there is no button. Also: expired machine tokens no longer count against the limit of 200. In mode `password` the variables `ROSDOCK_AUTH_PASSWORD` and `ROSDOCK_AUTH_TOTP_SECRET` may still be set directly, next to their `…_FILE` forms; that a signed-in user can then reveal them on the server's own container is accepted (threat model R-3) | Decided by the owner on 2026-12-14 when confirming the own decisions of A2. From B2 on a session can deploy a container that reads any file on the host, including a password or TOTP secret of rosdock, so a confirmation of rosdock's own would not protect against a stolen session at the login proxy; typing the user name never did. A sign-out address in the repository could be bent to a fake login page by anyone with write access, so it is an environment variable |
| D-112 | **Nothing from the internet** (after G1, on 5.10). The UI loads nothing from another server: no fonts, no scripts or stylesheets from CDNs, no images, icons, maps, tracking pixels or analytics; rosdock serves everything itself. A link someone clicks is allowed. Three checks: the CSP names only `'self'` or `'none'` in every directive (`TestPolicy`, also without a scheme such as `fonts.googleapis.com`); `watch()` in the end-to-end tests fails on any request to a host other than `localhost`, even one the CSP would allow; after the job `web` the CI calls the shared workflow `fremdquellen` of the internal CI, which searches the source and the built UI (artifact `oberflaeche`) | Requested by the owner on 2026-12-14. Every page view at another server would tell that third party the admin's address and when rosdock is used, without internet the file would be missing, and another server could bring code into the UI. The CSP already forbids it, but only the browser notices, and only on pages a test opens; the workflow finds it earlier, also in packages, and can be used in other repositories |
| D-113 | **Machine tokens without an expiry** (deviating from 5.8 and D-52). Creating a token offers "never expires" as a choice of its own beside an expiry in days (still at most 365, 90 suggested). The API wants it on purpose: `never_expires: true` without `expires_days`; missing days stay an error, so a client that forgets them gets no token without an end. The dialog warns (limit the client ranges, revoke tokens no longer needed) and shows the day of the expiry while the days are typed; the list marks a token without an expiry and every token not used for over 90 days (from `last_used`, or from its creation if it was never used). `api_tokens.expires` may be NULL (migration 5); the audit entry says `expires: never`; such tokens count against the limit of 200 | Requested by the owner on 2026-12-14. A playbook or a monitoring that runs for years otherwise fails without notice every 90 days. The risk that such a token gets out and works until someone revokes it is accepted as R-23; the warning, the marks in the list, the client ranges and the audit log of every request keep it small |
| D-114 | **Denser tables, hints and fixed terms** (after G1; widens the rule "symbol and word" of D-106 for dense tables). New building blocks: `UiTip` (a hint on hover, on focus and on tap; screen readers read the text in its place, prompt 9 "nothing by hover only"), `UiRing` (how a whole splits into a few parts, the whole as a number in the middle; colours of the states, what is not running as the light track `--color-grey-track`), `UiCodeField` (one input for the one-time code that looks like a row of boxes, so pasting and password managers keep working). Host list: the containers as a ring of running, unhealthy and not running (sleeping with Sablier follows in A4.3), the parts in words in the hint and on phones; Docker version and system only on the page of the host; the server's own host as a pill with a hint; date above time. Containers of a host: state and health as two tiles with symbols of their own, the words in the hint and on phones; the stack below the name; ports short (every address without it, IPv4 and IPv6 once). The graph is called "Netzplan" in German; below 640 px a hint to turn the phone and a button for full screen take the place of the list of containers, which the tab "Containers" already has (deviating from prompt 9, changed there). German "Physischer Rechner" (short "physisch") instead of "Direkt (Bare Metal)". The section "Nicht verwenden" of `docs/i18n/glossary.de.md` lists words the German UI does not use; `TestGermanAvoidedWords` fails when one comes back. Sign-in: language in the top right corner. Sign out as a symbol with its name as tooltip, as on phones | Requested by the owner on 2026-12-14: tables too wide (the containers of a host needed scrolling at 1160 px), the language below the sign-in looked dropped there, some words unclear to beginners. A term once decided has to stay the same in later changes, hence the test |
| D-115 | **Scope of A4.3** (refines D-61): two parts, each with its own pull request and security review. **A4.3.1 routes:** the model of 6.15 with adapters for Traefik (labels and dynamic files), caddy-docker-proxy, Caddyfile, nginx-proxy, SWAG (labels and configurations) and cloudflared (`config.yml`); Nginx Proxy Manager only recognised (D-62); login services; internet access (D-66), egress (D-74) and Sablier (D-70); the graph with internet cloud, globes and the protection of routes; routes at host and container; the forms of D-117. **A4.3.2 findings:** the rules of 6.19, the checks of the IP plan (D-68), clock skew (D-84), contradicting sites and a machine in two places as `error` (D-94), warnings about open routes, hiding (D-118), the table `findings` (D-120), the pages of D-122 | confirmed by the owner on 2026-12-15. A4.3 as one part would be as large as A4.1; findings need the routes, not the other way round |
| D-116 | **Which repository files belong to a proxy** (refines D-63). The stack folder of a proxy follows from the Compose label `com.docker.compose.project.working_dir` of the proxy container: its parent is the stacks directory of the host, its last element the stack. A bind mount whose source lies below that parent maps to the same relative path below `<agent>/` in the repository (`/opt/docker/traefik/dynamic` becomes `<agent>/traefik/dynamic`). The path is cleaned first; a path with `..`, outside the parent or without the label (`docker run`) stays "not evaluated". The server reads only git objects of a fixed commit in the folder of that agent (6.1). The variable `ROSDOCK_DOCKER_STACKS_DIR` named in D-63 comes with B1, where the agent needs it to read and write stacks | confirmed by the owner on 2026-12-15. No new variable (D-92); a tampered agent can point the server only to files of its own folder |
| D-117 | **Settings of A4.3 in the UI** (D-92): forms for `internet` (global, site, agent), `vpn_cidrs` (global, site, agent), `proxies` (agent) and `auth_providers` (global, agent). Each change is a commit and an entry in the audit log, without reconfirmation; a change from the remote takes effect at once | confirmed by the owner on 2026-12-15. These keys change only how routes are judged and shown. Whoever can hide a warning through the remote can also change the stacks (R-2) |
| D-118 | **Hiding a finding** (6.19): besides the label `rosdock.ignore` with `rosdock.ignore.reason` at the container, `ignore.containers` in `<agent>/_rosdock.yml` (`<container>: {codes, reason}`), next to `ignore.networks` (D-81). A finding has a button "Hide" with a required reason, which writes this entry (a commit and an entry in the audit log); "Show again" removes it. It takes effect without deploying. Hidden findings stay visible in a list of their own | confirmed by the owner on 2026-12-15. A label takes effect only after a deploy, which comes in B2 |
| D-119 | **Open routes from the internet:** a route without protection with `exposure: internet` is an `error` only when `internet.inbound: public` is set explicitly at a level of the host (global, site or agent); with the default it is a `warning` (a finding of level warning, not an error). The internet cloud follows the default as in D-66 | confirmed by the owner on 2026-12-15. Most hosts have set nothing yet; the default warning is a deliberate deviation from 6.19, which creates no findings for defaults |
| D-120 | **Findings in the database:** table `findings` (migration 6) with agent, code, kind and name of the object, level, parameters (JSON, never secret), first seen and last seen. The server computes the findings of a host after each state delivery and each change of a setting; a finding that is gone is deleted. The table holds only the current findings; their history comes with the notifications (B3.1, D-104) | confirmed by the owner on 2026-12-15. "Since when" and one notification per cause until it is gone need the first time seen |
| D-121 | **Known images with their own login** (D-86): a fixed list in the code, documented in `docs/findings.md`, no setting. An open route to such an image suggests marking it as "own login" (label `rosdock.auth: app`) | confirmed by the owner on 2026-12-15. A list in the repository would be one more setting; the suggestion never marks anything itself |
| D-122 | **Pages for findings:** a page "Findings" for all hosts with filters for host, site, level and code, errors first, and the hidden findings as a list of their own; reached from "More" and from the counts. A tab "Findings" on the host page; the overview gets the column errors (D-94); the IP plan colours its cells by finding | confirmed by the owner on 2026-12-15 |
| D-123 | **Routes in the UI:** a tab "Routes" on the host page with address (host and path), target (container and port), exposure, protection (colour, symbol and word, 6.15) and source (label, file); the page of a container lists its routes; the host list counts open routes per host apart from "own login" and "public" (6.15); the ring of the host list gets "sleeping (Sablier)" (D-114) | confirmed by the owner on 2026-12-15 |
| D-124 | **Names in internal networks: aliases and `extra_hosts`** (built in A4.3.2). A container only in networks with `internal: true` reaches another service only through a container in a shared network: by an alias at that container (the better way) or by `extra_hosts` with a fixed address. The agent reads `extra_hosts` (`HostConfig.ExtraHosts`); the page of a container shows them next to the aliases. The details of a network in the graph list "Names in this network": the aliases of its members (without the container and service names Docker adds itself) and the `extra_hosts` entries of members that point to an address in this network, each with the container it leads to; if the name is a route of that container as a reverse proxy, the protection of the route stands next to it (6.15). Two findings (6.19): an entry that leads nowhere is a `warning` (the address lies in no network of the container while all of them are internal, or it lies in a network of the container but no container there has it, stopped containers with a fixed address included); an entry that leads to a container whose address in that network is not fixed (no `ipv4_address` or `ipv6_address`) is `info`, with the suggestion of an alias at the target. `host-gateway` counts as reachable unless all networks of the container are internal; with `network_mode: container:…` the networks of that container count, with `network_mode: host` there is no check. The planner of the IP plan takes an optional name for a new service on a network whose hub is a reverse proxy and then also writes the block for the proxy's stack with that alias, like the label `traefik.docker.network` today. Setting an alias by a click and deploying it comes with B2 | confirmed by the owner on 2026-12-15. A container in an internal network cannot reach an address in the LAN; an alias follows the proxy when its address changes, an entry in `extra_hosts` does not |
| D-125 | **Signatures of other images** (built in B2; private registries work once B3 brings their credentials). Voluntary and per image pattern: `image_signatures` in `/_rosdock.yml`, each rule with a pattern (`registry.example/me/*`) and a list of public keys (PEM, as `cosign generate-key-pair` writes them); one matching key is enough, so a key can be changed with a time of overlap and several builders can sign the same images. Before every deploy (6.9, 6.11) of an image that matches a rule, the server, never the agent, resolves the tag to the digest, fetches the signature of that digest from the same registry with the credentials of the pull, checks it against the keys with the Go standard library (as for rosdock's own images, 6.9), checks that the signed content names exactly that digest, and lets the agent pull `image@sha256:…` through the signed job. No connection to Rekor or Sigstore; identities (keyless signing) and provenance are added by D-131. For a rule with keys, a Rekor proof inside the signature is not required. If a step fails, nothing is deployed, and there is a finding (`error`) and an entry in the audit log. Images that match no rule are not checked. The rules belong to the trust state (6.3): a change in the UI needs a reconfirmation (5.2) and is in the audit log; from the remote, a new rule or a removed key takes effect at once (safe direction), every other change only after confirmation | confirmed by the owner on 2026-12-15. Whoever adds a key can let any image through, hence the trust state. Public keys are not secret; in the repository every change has a history with a name, is part of the export and survives a new server (D-92) |
| D-126 | **Buffer of the metrics while the server is down** (built in A5). Only the metrics are buffered: the state is not lost (the agent sends the current state when it reconnects, start and stop times come from Docker, D-78), the agent keeps job results in memory until the job expires, and new jobs arise only at the server. (1) The server sets the duration: `ROSDOCK_CORE_METRICS_BUFFER_HOURS`, default 24, allowed from 1 up to the retention (`ROSDOCK_CORE_METRICS_RETENTION_DAYS` × 24); like D-80 it goes to the agents in `poll.ok`; `ROSDOCK_AGENT_METRICS_BUFFER_HOURS` on the host is dropped. (2) The agent has a fixed limit in MB that cannot be set; when the buffer is full, the oldest values go. (3) The agent keeps the settings it last received in its data directory and collects with them after a restart, even while the server cannot be reached. (4) No value of its own per host; differences per agent come with the agent settings in B7 (6.13). (5) The server writes a timestamp regularly and, when it starts, enters the time from the last stamp to the start as a gap for all hosts in `host_gaps`, so that its own downtime shows as "unknown" in the history | confirmed by the owner on 2026-12-15. The buffer must live in the agent, where the data arises; it is set in one place for all hosts, and the server knows the retention. No place of the setting protects against a taken-over agent, only the server's limits on what it accepts: values only within the retention and not from the future, one row per host or container and time, throttling with 429 (prompt 7, M-AVAIL-02); it can always send false values about itself (R-4). A taken-over server can do nothing with a large buffer that it cannot do already (R-1); the fixed limit protects the disk of the host |
| D-127 | Small updates (digest, patch) are taken over by Renovate after a green CI without a person, minor and major updates only by a person; internal process | |
| D-128 | **A4.4 builds the image updates only.** Host packages (D-88) and backup results of scripts on the host (O-19) are set aside without a stage; they are planned again when the owner wants them. D-88 stays as written, and so does the proposal for the backup results. The notification about a needed reboot and package updates (6.25) comes with D-88 | decided by the owner on 2026-12-16. Narrows D-61 |
| D-129 | **Scope of A4.4** (D-61, D-64, D-75). Only the server asks registries (5.9). The agent already sends everything needed (image ID, tags, digests, labels, build date, architecture), so the protocol does not change. Detected as in the old version: *update* (same tag, new image), *upgrade* (higher version tag; pre-release lines are recognised by channel tags such as `beta` or `next` and skipped, unless the container runs on that line), *pulled* (a newer image is on the host, the container still runs the old one), self-built images by the label `rosdock.update.base`. The labels `rosdock.update` (`off`, `digest`) and `rosdock.update.tags` keep their meaning. Pages "Updates" (grouped by image), "All images" (with age) and "Registries" (list, add, remove; D-75), the number of updates in the overview (D-85) and the state on the container and host pages. Settings under the key `updates` in `/_rosdock.yml`, kept in the UI (D-92), without environment variables: check interval (24 h, at least 1 h, 0 = off), pause between requests (10 s), "no update for a long time" after 180 days, platform for the build date of a base (empty = the host's). Results are kept in SQLite, so a restart does not ask every registry again. No new findings: an update is not an error. Each stack shows a fixed command to copy (`cd <folder> && docker compose pull --ignore-buildable && docker compose build --pull && docker compose up -d`), without a template to set; it goes away once rosdock updates on its own. Not in A4.4: updating (6.11, B5), `rosdock.update.git` (B5), credentials for private registries (B3). One pull request | proposed and confirmed by the owner on 2026-12-16. Deviates from 4.4, which names variables `ROSDOCK_UPDATE_*` |
| D-130 | **Base image from the Dockerfile** (B1). Once the stacks are in the repository (6.4), the server reads the Dockerfile of every service with `build:` (`context` and `dockerfile` in the compose file) and builds nothing. The `FROM` of the last stage counts; a reference to an earlier stage is followed. `ARG` defaults and the `args` of the compose file are resolved; if anything stays open, there is no check and the reason is shown instead of a guess. `FROM scratch` has no base; `FROM image@sha256:…` counts as pinned, like the label with a digest. The label `rosdock.update.base` keeps working and wins over the Dockerfile; `rosdock.update: off` switches the check off. The update page shows where the base comes from (label or Dockerfile with its path). The Dockerfile is only read, with a size limit, and only inside the folder of the stack in the repository: `context` and `dockerfile` are resolved below that folder, and an absolute path, `..` beyond it, a symbolic link or a context given as a URL means no check (`os.Root`, as for O-17); the image name it yields goes through the allowed registries (5.9, D-75) like any other. A4.4 builds the check of a base so that it does not depend on where the base comes from | requested by the owner on 2026-12-16: saves setting the label on every self-built image |
| D-131 | **Signatures by identity and provenance** (extends D-125, built in B2). Besides `keys`, a rule in `image_signatures` may name `identities`: each an issuer, compared exactly (`https://token.actions.githubusercontent.com`), and a pattern for the identity in the certificate, which must be anchored at start and end (`^https://github\.com/owner/repo/\.github/workflows/.+@refs/tags/.+$`), so that not every repository of the issuer passes (keyless signing, as `cosign verify --certificate-identity-regexp … --certificate-oidc-issuer …`). Optionally `attestation: slsa`: a SLSA provenance of the same identity for exactly this digest must exist as well (as `gh attestation verify`). Signatures and attestations come only from the same registry (OCI referrers, or the tags `sha256-<digest>.sig` and `.att`), never from the GitHub API; images whose attestations are kept only at GitHub cannot be checked, which the documentation says. The trust anchors of the public Sigstore instance (Fulcio CA, Rekor and CT log keys) are built into the server image and renewed with updates; there is no connection to Sigstore, Rekor or a TUF repository, and the Rekor entry is checked offline from the proof in the signature, which is required for identities. The anchors of GitHub's own instance (private repositories) are added once needed. Signatures by identity and attestations are verified with `github.com/sigstore/sigstore-go`; signatures with keys stay with the Go standard library as in D-125. Effect, trust state and findings as in D-125 | decided by the owner on 2026-12-16: most images on GitHub are signed without a key, from GitHub Actions; with keys only, they could not be checked. Deviates from D-125 (keys only, standard library only); the network rule of 5.12 stays |
| D-132 | **Finding plaintext secrets in the repository with the rules of gitleaks** (built in B1, extended in B2 and B3). What 6.4 calls "values that look like secrets" and M-REPO-06 "known patterns" is checked by the server with the rules of gitleaks: tokens of GitHub, GitLab, cloud providers and other services, private keys, passwords in URLs, with the entropy and allowlist rules of gitleaks. Every file is checked before rosdock commits it (taking over in B1; editor, new stack and deploy in B2), and every commit that comes from the remote. Files encrypted with sops are not checked; a file that `.sops.yaml` says must be encrypted falls under M-REPO-08. **Effect:** when taking over, rosdock shows a finding with file, line and rule; the file enters the repository only after a decision: leave it out (`.rosdockignore`) or take it over on purpose with a reason. From B3 on there is also "Make it a secret": the value goes encrypted into the `.env` of the right level (6.8), the file gets `${NAME}`, one commit. Before a commit from the editor rosdock warns (M-REPO-06). What is in the repository stands as finding `repo.secret` (level error) with file, line and rule among the findings (6.19) and, like every finding, can be hidden only with a reason (D-118). The hint says that a value once committed or pushed stays in the Git history and must therefore be **changed**, not only removed. **The value itself**, nor any part of it, is never in an answer, a log, the audit log or a finding. **Implementation:** gitleaks as a Go library (`github.com/zricethezav/gitleaks/v8`, MIT) in the server, only on content rosdock hands to it: no call of git, no network; the rules come with the version of rosdock and are kept current through Renovate. If its dependency tree turns out too large in B1, rosdock takes over the rule file of gitleaks (MIT) and checks it itself with `regexp`. The earlier Git history of a repository taken over is not checked; the documentation names `gitleaks git` for that | requested by the owner on 2026-12-16. Refines 6.4 and M-REPO-06 (so far own patterns in B2) and brings the check forward to B1, because taking over stacks would bring most plaintext values into the repository |
| D-133 | Internal process of Renovate (speeds up D-127) | |
| D-134 | **Publishing on GitHub** (stage V1). The organisation `rosdock` holds `rosdock/rosdock` (the code), `rosdock/.github` (the organisation's page in `profile/README.md`; `CONTRIBUTING.md`, `SECURITY.md` and the templates for issues and pull requests) and later `rosdock/docs` (the documentation for users). rosdock is developed and tested internally; a tested version goes to `main` by hand, with its history and unchanged dates. Before every push the export checks that nothing internal and no secret is in the whole history, that the newest version is exactly the tested one and that it only appends; it writes with one deploy key per repository. Commit messages and titles of pull requests are English. The module path is `github.com/rosdock/rosdock` | decided by the owner on 2026-12-17: a history visible from the start |
| D-135 | **Versions and releases.** Semantic versioning with three numbers: a new minor version for new functions (`v0.2.0`), a new patch version for fixes of security holes and severe errors, collected (`v0.1.1`); while the first number is 0, anything may still change; `v1.0.0` only when rosdock is complete. A version is a tag on a commit in `dev` that is already published (on `main`); development builds stay `dev` and `dev-YYYYMMDD` (D-89). The first version `v0.1.0` comes with the start on GitHub, marked as a preview ("overview; does not manage stacks yet"). Until 1.0 only the newest 0.x version is maintained. A maintenance branch `release/vX.Y` is made only when a fix must go into a version while `dev` is already further: there Renovate brings only security updates, fixes of our own code are taken over by hand. `CHANGELOG.md` (English, after "Keep a Changelog") is in the repository; every pull request that changes what users get adds a line under "Unreleased"; updates of dependencies by Renovate add none and are summed up in one line at the version; at a version the section gets its number and becomes the text of the GitHub release (created by the image workflow, D-136). Replaces "releases, version numbers and `main` come later" (11) | decided by the owner on 2026-12-17. Four numbers (`v0.1.2.3`) are not understood by Go, Renovate and the update detection of A4.4. A maintenance branch costs every fix twice and helps only once a version is in use |
| D-136 | **Public images on ghcr.io, built on GitHub.** A workflow in `rosdock/rosdock` (`images.yml`) first runs the whole CI (`ci.yml`) on the same commit and only when it passes builds both images for all four platforms from the exported source: for a tag `vX.Y.Z` (on a commit already on `main`, otherwise the run fails) as `ghcr.io/rosdock/rosdock-server` and `ghcr.io/rosdock/rosdock-agent` with the tags `X.Y.Z`, `X.Y` and, if no higher version exists, `latest`, for every push to `main` with the tag `dev`. A version names the agent image of the same version in its invites, `dev` names `:dev`. Each index is pushed by digest, signed with cosign without a key (the identity of the workflow through GitHub's OIDC, entry in Rekor) and gets a SLSA provenance (`actions/attest`), both stored in the registry as well; the same job checks both (`cosign verify` with the exact identity of the run, `gh attestation verify`); only then is it tagged. For a tag, a job of its own then creates the GitHub release: the text from the section of the version in `CHANGELOG.md` (D-135) and the digests of both images, marked the latest release only if no higher version exists. Only this workflow has `packages: write`, `id-token: write` and `attestations: write`, besides `contents: write` only in the release job, and only on a push to `main` or a tag `v*`, never for a pull request. The README on GitHub names these images and how to check them by identity (`cosign verify --certificate-oidc-issuer https://token.actions.githubusercontent.com --certificate-identity-regexp '^https://github\.com/rosdock/rosdock/\.github/workflows/images\.yml@refs/(heads/main\|tags/v[0-9]+\.[0-9]+\.[0-9]+)$'`). The images in the internal registry (D-89) stay for the own network. The self-update (B7) checks GitHub's images by identity (D-131) instead of `cosign-dev.pub`; decided in B7 with O-14 | decided by the owner on 2026-12-17: the internal registry cannot be reached from outside. Built on GitHub so that the signature and the provenance name the public source and anyone can check where an image comes from |
| D-137 | **Checks and contributions on GitHub.** `ci.yml` runs for every pull request, and through `images.yml` for every push to `main` and every tag: Go (gofmt, vet, staticcheck, gosec, govulncheck, tests with race that also replay the fuzz seeds, build of all platforms, licences; no fuzzing for new inputs, as the log and artifacts of a public repository would show a crashing input before the fix, it runs only internally), the UI (audit, lint, types, texts, tests, licences, build), E2E with Playwright, and both images for amd64 with their checks and a hardened short test; `codeql.yml` (Go, JavaScript/TypeScript and the workflows, queries `security-extended` without `go/log-injection`: the slog handlers escape line breaks, which `TestNoForgedLines` in `internal/logx` checks) on every push to `main`, every pull request and weekly. The test `tools/workflows` (M-SUP-10) checks every workflow, internally too. Workflows of pull requests only read, get no secrets and never use `pull_request_target`; actions are pinned to a commit. The workflows use no secret but the automatic token (the images are signed through OIDC; the keys of export and import stay internal) and run only on runners that GitHub hosts, never on runners of our own, which would run a stranger's code in our network. A ruleset on `main` requires these checks; only the export's deploy key bypasses it, and only it may create tags `v*`. Workflows of every outside contributor run only after the owner approves them (setting "Require approval for all external contributors"); only someone with write access can approve, so a stranger cannot approve their own pull request. Free functions of a public repository: code scanning (CodeQL), secret scanning with push protection, Dependabot alerts without update pull requests (Renovate runs internally), private vulnerability reporting; 2FA is required in the organisation. **Contributions:** every pull request needs an issue first (`CONTRIBUTING.md`, template; the workflow `issue.yml` fails unless the description names an issue of the repository as `#N` or by its link). Pull requests are not merged on GitHub: the change is taken over internally with a line `Co-authored-by:` naming the contributor, and the pull request is closed with a link to the commit | decided by the owner on 2026-12-17. Outsiders see at once whether their change fits; the export would not know a merge on GitHub |
| D-138 | Issues, pull requests and alerts from GitHub are taken over internally, so that nothing reported is lost: only reading, with a read-only token, and texts from outside never count as instructions. Answers are on GitHub | decided by the owner on 2026-12-17 |
| D-139 | **Updates by stack, changelog links, IP filters** (after the first use of A4.4). The page "Updates" groups by Compose stack by default (an image used in several stacks shows in each; containers outside a stack form one group per host), the grouping by image stays one choice away. Under each stack stands the one command to copy; the fixed command of D-129 now builds with `--no-cache`, so that a build that clones code gets the new code too. No command per container. The hosts list shows the update state as a ring: update or pulled, upgrade, the rest; a container with both counts as an update. Links to changelogs as in D-77, between the label and the release page the first rule of the new key `changelogs` of the global file (pattern of image names → `http(s)` link, at most 128, kept in the UI, commit and audit entry `settings.changelogs.changed`). Links out of rosdock open in a new tab without referrer and link only `http(s)`; HTTP routes with a plain host name link `https://<host><path>`. For an `ipAllowList` of Traefik rosdock reads `sourceRange` and narrows the exposure of the route to the widest range, unless the filter uses `ipStrategy`, a tunnel delivers the requests, a range is unreadable, or a range overlaps a Docker network of the host (requests relayed by docker-proxy or another container carry such an address); then it stays *internet* with the reason shown. Credentials for private registries stay in B3, signature checks of other images in B2 (D-125), an own update script with placeholders is drafted first | asked for by the owner on 2026-12-18 (order by stack, one command per stack with a full rebuild, central changelog rules, reading IP filters); the conservative reading of IP filters is proposed and awaits confirmation: it keeps a filter that Docker can bypass from looking safe |
| D-140 | **Export (6.17), flow and deviation.** For `POST /api/export` the server builds the data set `rosdock-export/2` (with "anonymised" already with pseudonyms) and writes the export into the audit log (scope, format, anonymised, stack names shown yes/no); the browser draws SVG and PNG (double resolution) from it with the same layout (`web/src/graph.ts`) as on the screen, so with an anonymised export no real name reaches the browser but the stack names when they are kept and the public images (docs/export.md). A button "Export" on the network map of a host and in the host list (some or all); the dialog chooses format, scope, "anonymised" (preselected), for SVG/PNG "one picture" (hosts one below the other, each with a heading) or "one picture per host" (one ZIP file), and when anonymised the box "Show stack names" (preselected). File name with the name of the server, anonymised only `rosdock`. The font of the UI is embedded in the SVG. Pseudonyms are numbered in a random order per export, so two exports cannot be linked by their names or addresses; the shape of the setup stays (docs/export.md). IP addresses: each network moves to a random network of the same size and kind (private stays private, Tailscale stays Tailscale, public becomes documentation ranges), the place in the network stays. `docs/export.schema.json` by hand; a test checks every export it makes against it (a Go library only for this test). Deviates from 6.17: stack names may stay real in an anonymised export too. For the PNG the browser draws the SVG as an image onto a canvas; for that the CSP allows images from `blob:`, addresses only the page itself can make (M-UI-01). Described in `docs/export.md`. A5 builds the export and the load test first, the metrics (6.22) are put back | decided by the owner on 2026-12-18: where the images can be seen anyway, stack names mostly tell nothing new, and with them an export is much easier to read; whoever has names such as customers or domains in their stacks unticks the box. The owner is still undecided about the metrics |
| D-141 | **Update page after use: filters, commands per container, checks by hand, "no update for a long time"** (changes D-139 in one point: commands per container). The filter of the page *Updates* offers updates and upgrades (default), only updates, only upgrades, "no update for a long time" and all; the number tiles link to their filter. The stack view is a checkbox, on by default (off: by image); the list of containers of a host has the same box and the sort *Stack*, served by `group=stack` (a stack stays together, those outside a stack last) and drawn by `UiTable` with group headings. *Update stack* no longer shows the command under each stack but opens a window (`UiCommandDialog`) that copies it at once; each container with an update or a pulled image in a stack gets a small button with the command for its service (`pull`/`build` of the service, `up -d --no-deps`), only for a service name Compose accepts. *Check now* at a stack and at an image puts those references before the queue (`POST /api/updates/check/refs`, at most 64 waiting, not again within a minute, pause between requests kept). "No update for a long time" (word instead of "old"): up to date (`ok`) and the newest version, for a self-built image its base, older than `stale_after_days`; `0` switches it off; on *All images* an image with an update, pull or higher tag waiting is not marked. Hints are placed against the window, so a table no longer cuts them off; the update column of the hosts list shows only the ring outside phones; a link out shows its address on hover; release pages also from gitea.com; update commands of one's own (key `update_commands` and label `rosdock.update.command`): a rule for the container, then for its image, then the label, then the Compose command, a rule for the host before one for all hosts, a stack with a rule only as a whole; a rule weighs more than the label, which anyone who starts containers on the host can set; rosdock shows and copies them, the window says where one comes from and asks to read one from a label first; "Update da" becomes "Update verfügbar", "Basis-Image neuer – neu bauen" "Basis-Image neuer" | asked for by the owner on 2026-12-18 after using D-139; the window is where running the update by rosdock (live or by script), removing old images and watching the start will be offered later |
| D-142 | **Stacks as blocks, the same two symbols per stack and image** (changes D-141 in two points: the command per container becomes one per image, and the buttons show only a symbol). Where containers stand by stack (*Updates* and the containers of a host), each stack is a block: a frame, a tinted head, a gap to the next, folded with a button, all open at first; the columns line up under one table head. `UiTable` draws the blocks, `StackHead` the head, the same on both pages. On the page of a host the head says how many containers the stack has and how many run; the list is cut into pages, so the server counts (`stacks` in the answer with `group=stack`, all containers of the stack, also those the filter leaves out). A stack and each image have the same two symbols, one below the other: the command, only with an update or a pulled image, and the check, whose hint says when it was last checked. The text of a symbol shows on hover and on focus. The command for an image covers all containers of the stack that use the image and need the update (`pull`/`build` of their services, `up -d --no-deps`), so that none stays on the old one; the view by image has one per stack (`commands` of a group), beside the image or, with several, beside each stack. It replaces the box with the commands of the stacks and `commands` in the answer of `GET /api/updates` | asked for by the owner on 2026-12-18, with a drawing first; a shared image with only one of its containers updated would leave the other on the old version |
| D-143 | **Triggers visible, one round of checks per interval.** Three triggers, read from the actor that also stands in `Rosdock-Trigger` (6.02): *manual* (a person, in the UI or on the command line of the server), *through the API* (`api:<token>`, also scripts and Ansible) and *automatic* (`rosdock-bot`). The audit log shows them as a word with a symbol, with the name or, for *automatic*, the cause (state of an agent, change in the Git remote, refused access, schedule, result of another action), and filters by them; nothing more is stored, so old entries have their trigger too. Nothing is hidden by default. The page *Updates* marks its last round with the same component. The check interval counts from the start of the last round, which the table `kv` now keeps: before, every restart began a whole new round after 20 seconds. A round that a restart cut off goes on; what was checked in the minute before it is not asked again. Busy buttons with a symbol show the turning arrow, still with reduced motion | requested by the client on 2026-12-19, details set by rosdock |
| D-144 | **Small changes after use.** The bar on phones has *Updates* instead of *Agents* (changes D-108); *Agents* is under *More*. The page of a host counts the containers with the Docker socket; the number leads to the list with that filter (`socket=true`). A running container without a health check has a grey second tile with a hint. Volumes without a name (64 hex digits) are marked, and a notice explains why a name is better. The column *Created* of the images is now *Built* and says that this is the day of the maker; the list of the Docker API does not say when an image came to the host. Long names break anywhere on phones | requested by the client on 2026-12-19 |
| D-145 | **Access per host for updates by hand** (changes D-76: there is an ssh address again; adds to D-141). Key `access` in `<host>/_rosdock.yml`, also for the server's own host, changed on the page of the host (box *Access*), each change a commit and an entry in the audit log (`agent.access.changed`, without the link and the command). Three optional parts. **`ssh`**, `user@address:port`: the fixed Compose command starts with `ssh`, the rest in double quotes, which every shell understands, that of Windows too. If the folder of the stack holds a character that a shell reads within them (`$`, `` ` ``, `"`, `\`, `!`, `%`, for PowerShell also `“`, `”` and `„`), the command stays without `ssh`, for a terminal of the host: the folder comes from a label and must not run anything on the computer of the user, and no other quotes hold in `sh`, `cmd.exe` and PowerShell alike. The address may hold nothing that a shell or `ssh` would read as more, and may not be a mistyped IPv4 address. **`url`**, a page with a terminal of the host, such as one of MeshCentral: only `http` and `https`, without credentials. **`command`**, a command of one's own for every stack of the host; `{stack}` becomes the name of the stack, only if Compose accepts it. It counts after a rule for the single stack and before the Compose command; as with a rule, the stack is then only updated as a whole; no `ssh` is put in front. The update window offers *Open SSH* (a link `ssh://`, opened by the program registered on the computer, such as PuTTY) and *Open web page* (a new tab, no referrer). A link cannot carry a command, so the window first copies the command without `ssh` and shows it. rosdock never connects itself (D-32). Whoever can push to the Git remote can change the access; the same already holds for `update_commands` | requested by the client on 2026-12-19, who confirmed the draft |
| D-146 | **Export of the findings** (adds to D-140). The button *Export* on the page *Findings* saves what its filters show, as a report in Markdown or as a table in CSV; every finding with its text and its advice, the hidden ones only when ticked. Both use `POST /api/export` with the formats `md` and `csv`: so anonymising (chosen at first), the audit entry and the limits are those of the other exports, and the browser makes the file. The data set gets the optional key `findings` for those of the settings, which belong to no host (scope *all* only); a reader of version 2 can skip it, so the version stays. Names in the files come from containers and labels: in Markdown every special character is escaped, in CSV no cell can start a formula. CSV uses a semicolon where the comma is the decimal sign, as spreadsheets expect. No PDF: the report prints from any Markdown viewer, and a PDF would need a library | wish of the client on 2026-12-18, format left open; chosen by the author on 2026-12-19 |
| D-147 | **Integrations** (stage I1). rosdock understands the labels of other services that already run on the hosts; nothing is installed into rosdock, so they are not called extensions. Page *Settings → Integrations*, key `integrations` of the global file, one switch per service, for all hosts, on by default: a service shows only where its labels are. Off, rosdock does not read its labels at all. Only labels the agent sends anyway: no access to the API of a service, no credentials, no new connections. Labels are input of others: new readers have limits and fuzz tests | issue of the client, plan shown on 2026-12-18, "then take care of it" on 2026-12-19 |
| D-148 | **Sablier: who wakes what** (widens D-70). rosdock also reads `sablier.group` (several between commas, `default` without), `sablier.running-hours`, `sablier.running-days` and the options `group`, `names` and `sessionDuration` of the Traefik middleware. A route wakes all containers of its group, not only its target; if the Sablier of a middleware is not on the host, its target counts as before. The page of a container shows group, hours, session and the routes that wake it. Three findings: `sablier.group-empty` and `sablier.route-lost` (warnings), `sablier.never-woken` (hint). rosdock reports them only when it can be sure: never-woken only if Sablier and Traefik run on the host and every middleware and file was read | documentation and behaviour of Sablier 1.22 |
| D-149 | **dnsweaver: which names get a record.** Recognised by its image on a running container. Routes of Traefik from labels with a `Host(…)` rule get the mark *DNS through dnsweaver* (its default source); `dnsweaver.enabled=false` leaves a container out. The labels `dnsweaver.hostname`, `dnsweaver.hostnames` and `dnsweaver.records.<name>.hostname`, `.type`, `.target`, `.enabled` stand in a list on the page of the container. The UI says what dnsweaver should create, not what is in the DNS: its sources and providers are in environment variables, whose values never reach the server. No mark for Caddy, nginx-proxy and files, which dnsweaver reads only when set up for it | documentation and behaviour of dnsweaver 3 |
| D-150 | **The files of the stacks come by a job** (B1, first part; changes 5.10, where `stacks` was part of the state). The server asks each host with `adopt.scan`: after its first state, then every hour, a minute after a container started or stopped, and when somebody presses *Read again*; at most 8 hosts at once. The host looks into `ROSDOCK_DOCKER_STACKS_DIR` (`/opt/docker` by default, mounted read-only at the same path) and answers with the folders that hold a Compose file, their files, sizes and SHA-256. Nothing else is sent; contents come only with `adopt.read` for files that the scan offered, when somebody takes a stack over. A job and no new field in the state, because both sides refuse unknown fields: an older agent answers `job.kind_unknown`, and the UI asks to update it. The server keeps the answer in memory and compares the checksums with the repository at the commit of the settings in effect. States until deploying comes (B2): *not in the repo*, *same as in the repo*, *differs from the repo*, *only in the repo*, *not compared*. A stack outside the folder shows from its labels alone. **What is offered:** Compose files, the Dockerfiles and single mounted files they name, and other small text files up to 256 KB. **What is not:** directories that a container mounts (data), files with the names of databases or logs, binaries, symlinks, rosdock's own folder. Files in the repository that a scan leaves out, such as those in a mounted folder, count as *not compared*, never as missing. Reading is bounded: 16 MB per stack, 256 MB per scan, and a cut list says so. Labels name Compose files only inside the folder of their own project and only `.yaml` or `.yml`, since an image can carry them too | decided in stage B1 |
| D-151 | **Files with secrets are named, not read.** `.env` and `*.env`, files under `env_file` and `secrets` of a Compose file or of one it includes or extends, files that a container sees at or below `/run/secrets`, private keys and files named like passwords are in the list without a checksum, and `adopt.read` refuses them, also when they are mounted. While a Compose file cannot be read, or names such a file only through a variable, this holds for everything but Compose files and Dockerfiles. The UI says that they exist and that they enter the repository once rosdock can encrypt them (6.8). Templates such as `.env.example` count as normal files. A file with a harmless name that holds a password is found by the search of D-132 before it enters the repository | decided in stage B1 |
| D-152 | **The key for the `.env` files is created by a person, not by the first start** (changes 6.8, where the first start created it). *Settings → Encryption* has two steps: *Create key*, then *I have saved the key*. Until the second one rosdock encrypts nothing; everything else, also pushing, goes on. With a Git remote the key is created only after a successful fetch, and only if no encrypted file exists anywhere: a new key could never read them. With encrypted files and no key the start is aborted. The private key never reaches the browser (M-API-05), so the backup is a command on the server, `rosdock-server age-key show`; `rosdock-server age-key new` prints a new pair for an emergency key, which rosdock does not keep | decided in stage B3: a key nobody knows of is a key nobody saves, and a key created before the first fetch may be the wrong one |
| D-153 | **Who can decrypt** is the table `trusted_recipients`, nothing else. It is filled when the backup is confirmed, with rosdock's own key and those `.sops.yaml` already names (after a reinstall); the page shows them before. From then on rosdock compares `.sops.yaml` of every commit with the table; a difference waits on the page and at *Repository* until somebody accepts or rejects it, and needs no row of its own, because the comparison always gives it again. The answer names the keys that were shown, so nobody accepts others that came meanwhile. A change without rosdock's own key, with a classic or a damaged one cannot be accepted. At most 10 keys: each makes every file about 4 KB longer | refines D-2 and 6.3 |
| D-154 | **How rosdock calls sops.** When encrypting, the plain text goes in through the standard input; when decrypting, it comes out through the standard output; never to a disk. Only decrypting needs the private key: it is a file in memory (`memfd`) at the standard input of that call, while the encrypted content is a temporary file: sops opens the key once per recipient, and a pipe would be empty the second time. After encrypting, rosdock decrypts the result and compares it. What sops would keep readable or change is refused before, with the line: names that start with `sops_` or end with `_unencrypted`, values over several lines, lines without `=`. The messages of sops quote the file, so rosdock reports only the exit code. Encrypting a file again means decrypting it and encrypting it like a new one, not `sops rotate`: the rules in a file about what stays readable are not covered by its checksum, and sops follows them when it encrypts again (found by the separate review of B3). So an encrypted file may hold only the lines of age, the checksum, the version and the default suffix, and `.sops.yaml` no such rule at all, until partly encrypted YAML comes (O-15). Adding a key encrypts the files that are not for exactly the accepted keys; removing one gives every file a new data key, also one whose lines name only the others already. Files that rosdock cannot encrypt again are named, all in one commit | trial with sops 3.13.3 |
| D-155 | **Which files are encrypted:** every file of the repository whose name ends with `.env`, in every folder; templates such as `.env.example` are not. A readable one from the remote is reported (`secrets.file.plain`), and so is a settings file of sops besides `.sops.yaml` at the top (`secrets.config.stray`), which sops would use below its folder and can be encrypted with a button; the page says that the old version stays in the history and the passwords have to be changed. rosdock never encrypts by itself what somebody else put there. `ROSDOCK_SECRETS_REPO_MODE` can be `off` or, with a warning, `plaintext` | prompt 6.8 |
| D-156 | **The settings of a host on a page of their own** (moves the boxes of D-93/D-98 and D-145 off the host page): where a host runs (site and machine) and how a person gets to it are set on `/hosts/<host>/settings`, reached by the gear at the top right of the host page. The host page names site and machine as links in its head. The host list shows the state, the server and the kind of the machine as a symbol or a small pill with the words in a hint, sorts by connection problems (the default) or by findings, and exports also a table of the hosts (`hosts_csv`): the data set gets the optional keys `reach`, `muted`, `own`, `machine` and `updates` for it, so its version stays; anonymised, the machine gets a pseudonym and no VMID. Later the integrations that are switched off for a single host come there too, in a stage of their own with a plan | asked for by the owner on 2026-12-19: the boxes took the lightness out of the host page |
| D-157 | **Metrics and Prometheus put off.** A5 ends with the export (D-140) and the load test. The metrics (6.22, section 5.11, D-126) and showing panels from Prometheus come later in a stage of their own. Until then rosdock shows only the resource limits of a container (D-65), no measured values for CPU and memory; the old version showed them at every collection. The sentence "after that rosdock fully replaces the old version" of A5 (11) therefore holds only with the metrics | decided by the client on 2026-12-20; D-140 had already put the metrics off, because the client was still undecided |
| D-158 | **Integrations per host** (adds to D-147). In the settings of a host each integration has three positions: *as global*, *on*, *off*. Stored under `integrations` in `<host>/_rosdock.yml`, also for the server's own host; only what is written there differs, everything else follows the global switch, and with everything *as global* the key goes. The value of the host counts, else the global one; that holds for reading the labels, for the findings and for the number of hosts on the page *Settings → Integrations*, which also says how many hosts have a setting of their own. `PUT /api/hosts/{agent}/integrations`, each change a commit and an entry in the audit log (`agent.integrations.changed`). The position *as global* names what holds globally, so nobody has to look it up | requested by the client on 2026-12-19 ("on globally, but not on agent xy"), the three positions confirmed on 2026-12-20 |
| D-159 | **Findings are the one place for what can be improved** (extends 6.19, D-68, D-118). Hints that stood on the pages of a host beside the findings become findings, with a text that says what to do, a link to the object, and a place in the filter, the export and *Hide*. New codes: `volume.unnamed` (hint; a container uses a volume Docker made without a name, which a new container after `docker compose down` does not get back; object: the container), `volume.orphaned` (hint; a volume without a container; object: the volume), `volume.project-gone` (hint; a volume of a Compose project with no container left, for example after the project was renamed; object: the volume, instead of `volume.orphaned`), `stacks.no-dir` (hint; the stacks folder is not mounted, so rosdock cannot read the files; object: the host; cannot be hidden, it goes once the folder is mounted), `sablier.label-invalid` (warning; Sablier cannot read a label and ignores it; object: the container), `dnsweaver.no-reader` (hint; labels for dnsweaver, but no dnsweaver runs on the host; object: the container). New object kind `volume`, hidden with `ignore.volumes` in the file of the host, with the same rules and limits as `ignore.networks`; not in the global file, because volumes belong to one host. The checks of the stacks (D-150) become an input of the rules. The cards of a host stay numbers and lead to the filtered findings; the filter `code` takes several codes and a group such as `socket.*`. The notice in the tab *Volumes* shrinks to one sentence and a link to the findings; the box in the tab *Stacks* keeps the lines to copy, to which the finding `stacks.no-dir` points. Not findings: states and loading (Docker does not answer, no data yet, lists cut short), explanations (files with passwords, *Built*, disk usage), the updates (page of their own) and the notices on the configuration of the server (settings). Later, once rosdock can help with them: `stack.not-in-repo` and `stack.changed-on-host`, with taking over (B1) and rolling out (B2), because a finding whose advice cannot be followed yet only annoys. Built in stage F1 after V1.5 | decided by the client on 2026-12-20, after a list of all hints of the UI |

## 13. Open points

To be decided in the stage named, before it is built. Each has a recommendation.

| ID | Stage | Question | Recommendation |
|---|---|---|---|
| O-1 | – | How does the server verify the SSH host key of the Git remote? Are HTTPS remotes with a token needed as well? | **resolved** on 2026-12-11 by D-32: only HTTPS with a token |
| O-2 | – | Certificates from a private CA, and addresses for which no public CA issues certificates (`192.168.88.1`, `*.fritz.box`, section 5.15) | **resolved** in A3 (confirmed on 2026-12-12): `ROSDOCK_AGENT_SERVER_CA_FILE`, used for every address of the list in addition to the system roots; the switch `ROSDOCK_AGENT_INSECURE_TLS_ENABLED` (D-30) stays |
| O-3 | – | Should the job expiry (D-15) be configurable? | **resolved** in A4 (confirmed on 2026-12-12, D-82): no, fixed values; revisit after the load test |
| O-4 | A5 | Metrics tables store Unix seconds instead of ISO 8601 text (8.1) | yes: about 60 million rows per week at 1000 agents; the API delivers ISO 8601 |
| O-5 | B3 | Nginx Proxy Manager can only be queried from its own host. The agent would need a local connection to NPM, beyond "only outbound HTTPS to the server" (3) | agent queries NPM with read-only credentials delivered as a secret, only the address configured for that host; documented as exception. Moved to B3 with the secrets (D-62) |
| O-6 | – | Registries in the LAN resolve to private addresses, which 5.9 forbids | **resolved** in A4 (confirmed on 2026-12-12, D-64): keep the rule, no exception list for now |
| O-7 | – | Which stage builds image update detection and the "Updates" and "All images" pages (2.1)? | **resolved** in A4 (confirmed on 2026-12-12, D-64): part A4.4 |
| O-8 | – | Warn at start when a CIDR in `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` covers more than one address? Any container in that range can set the user header | **resolved** on 2026-12-12 by D-41: `warn` at start and a note in the settings |
| O-9 | – | *Reject* of a pending trust change: revert commit, or only keep the old state and keep warning? | **resolved** in A3 (confirmed on 2026-12-12): a commit writes the accepted state back, so repository and accepted state agree again |
| O-10 | B7 | The self-update helper container: start through the Compose CLI or allow `containers/create` in the API allowlist? | Compose CLI with a generated file; allowlist unchanged |
| O-11 | – | Post-quantum hybrid KEM | **resolved** on 2026-12-11 by D-25 |
| O-12 | – | Should different sites get different default address lists (e.g. agents at site zingst try `rosdock.vpn2.fritz.box` first)? | **resolved** in A3 (confirmed on 2026-12-12): no; the list per agent in the invite dialog and later in the agent settings (6.13) |
| O-13 | – | Who raises fixed versions (Go, Go modules, npm packages, base images, Docker CLI, Compose, git, sops) when new releases come out? | **resolved** on 2026-12-11 by D-37: Renovate, never automerge |
| O-14 | B7 | The image signature (cosign, 5.12) uses ECDSA P-256 by default, which the NSA advisory of 2 December 2026 also covers | check in B7 which algorithms cosign supports then (P-384, ML-DSA) and ask before choosing |
| O-15 | B3 | Configuration files of a stack sometimes contain secrets inline (an API key in `litellm_config.yaml`), and some programs cannot read them from the environment. 6.5 keeps secret files out of the editor; 6.8 knows only `.env` and whole secret files. How are such files kept encrypted and still edited in the UI? (raised by the owner on 2026-12-12) | first a reference instead of the value (`${VAR}`, `os.environ/VAR`, `*_FILE`); for files that cannot: partly encrypted YAML or JSON with sops (`encrypted_regex` per file in `.sops.yaml`, structure and other values stay readable, also in diffs); the editor opens such a file decrypted after reconfirmation, encrypts it again on save, the agent writes it with `0600`; the commit warning of M-REPO-06 points to these ways. Secrets in a Dockerfile only as build secrets (`RUN --mount=type=secret`, Compose `build.secrets`), never `ARG`/`ENV`, which end up in the image |
| O-16 | B2 | Owner and mode of deployed files: 5.6 gives new files the owner of the Compose file and the payload carries `0644`, `0755` or `0600`. What happens to an existing file whose owner or mode was changed on the host (`chown 472:472 grafana.ini`), and how does a stack state that a file needs a certain owner or mode (`acme.json` `0600`, certificates of uid 999)? (raised by the owner on 2026-12-12) | overwriting keeps the owner and mode of an existing file; optional per stack in `_rosdock.yml`: `files: {<path>: {mode: "0600", owner: "1000:1000"}}`, set at every deploy and shown in the UI; owner only as numbers (uid:gid), no setuid, setgid or sticky bits, only files inside the stack directory (`os.Root`); the manifest records what was set |
| O-17 | B1, B2 | Configuration files that should be backed up in the repository but live inside a mounted data directory (`./data:/data` with `./data/config.yaml`), which 6.4 does not search; and applications that rewrite their own configuration, so that a deploy would overwrite their changes. (raised by the owner on 2026-12-12) | recommend mounting such a file on its own (`./config.yaml:/data/config.yaml`), which 6.4 offers anyway; in addition, pick single small text files inside a data directory by hand ("Add to repository" with a path, through `os.Root`, never a whole directory, same limits as 6.4); for a file in state `changed on host` (6.3) two actions: "Take over from the host" (a commit with the host's content) or "Overwrite with the repository"; a deploy never overwrites such a file without one of them |
| O-18 | B2 | Deploying is no reconfirmation action (5.2), but a deploy can start a container with the Docker socket or with any file of the host. A stolen session can thereby read every secret file of rosdock and get past every confirmation, in mode `password` too. Should deploying (or deploying with the socket, `privileged` or bind mounts outside the stacks directory) need a reconfirmation? (found 2026-12-14 for D-111) | to be decided when B2 is planned; until then the confirmation protects against slips, and against a stolen session only as long as rosdock cannot deploy |
| O-19 | – | Backup results of scripts on the host: a backup script (Proxmox Backup Server, restic, …) stops stacks at night, backs them up and starts them again; rosdock sees only the stops and starts, not whether the backup worked, when it ran and how long it took. As with the host packages (D-88), the script writes its result into a folder that the agent mounts read-only. Open: folder, format and keys, limits, assignment to stacks, when a backup is overdue, backups only or messages from the host in general, how much history (the seven points of the request) | **set aside** with the host packages (D-128, 2026-12-16). Earlier recommendation: build it in A4.4 with the host packages, as both take the same path (mounted folder, line format, strict checks in the agent, "stale", sent with the state); the findings (A4.3.2) and the start/stop history (A4.1) exist by then. The request proposes: a folder of its own, `/opt/rosdock/backup/`, under a fixed container path; one file per backup job with fixed keys; no detection of single tools; backups only; `every_hours` from the file (else 26 h); the last 30 results per job. To be recorded as a decision at the start of A4.4; if A4.4 grows too big, split it there (like D-115). With it, the docs on how to back up the server itself (SQLite: stop it or an export of its own) |
| O-20 | B2 | Checking where an image comes from before an update. The digest only proves that the content is unchanged, not who published it. Ways to check: signatures in the registry (cosign with a key or keyless with an identity such as the release workflow of a repository, Notation; found under the tag `sha256-<digest>.sig` or through the OCI referrers API), signed build attestations (GitHub artifact attestations, through the GitHub API), and digests in the release notes of a project (through the release API of GitHub, Gitea or GitLab; weaker, as an attacker would need registry and release page at once). Many images are not signed at all (`gitea/runner`, checked on 2026-12-18). Checking is only worth something with a rule saying who must have signed (raised by the owner on 2026-12-18) | three levels shown with the update: "signed and verified", "signature found, no rule", "not signed". Rules per image pattern, like the changelog rules (D-139): key or identity (issuer and workflow). Look for signatures with the same registry requests as the update check, no new destination. Comparing with digests in release notes as an extra where a project publishes them. Decide at the start of B2 whether a rule failing blocks the update or only warns |
