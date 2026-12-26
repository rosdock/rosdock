# rosdock threat model

Status: **confirmed by the owner on 2026-12-11, stage 0; self-checked in stages A1, A2, A3, A4.1, A4.2, G1, A4.3.1, A4.3.2, A4.4, A5, B1 (parts 1 to 3), A6, I2 and B2.1 (part a, part b)** (A1: M-DOCKER-01, M-REPO-05, M-SUP-02 refined; review A1, separate review on 2026-12-12 without findings. A2: M-AUTH-05, M-UI-01, M-SUP-03, R-5, R-8, R-18, A10 updated; review A2, separate review on 2026-12-12 without findings. A3: AS-7, R-9, R-14, R-20 updated, R-21 and A14 added, M-PROTO-06, M-PROTO-07 and the jobs part of M-PROTO-10 moved to A4 (D-54); review A3, separate review on 2026-12-12 without findings. A4.1: TB6, M-DOCKER-02, M-DOCKER-03 and M-PROTO-12 updated for the server's own host, the reveal limit and the history; review A4.1, separate review on 2026-12-13 without findings. A4.2: R-4, M-AVAIL-01 and M-UI-02 updated, R-22 added; review A4.2, separate review on 2026-12-13 without findings. G1: unchanged; review G1, separate review on 2026-12-14 without findings. D-111 on 2026-12-14: R-3, R-18, A2, A10 and M-AUTH-07 updated, mode `proxy` without reconfirmation. D-112 on the same day: M-UI-01 extended by the checks for other sources. D-113: R-23 added, M-API-01 updated, tokens without an expiry. A4.3.1: unchanged; review A4.3.1, separate review on 2026-12-15 without high or medium findings. A4.3.2: R-7 and R-22 updated for hidden findings (`ignore`, D-118); review A4.3.2, separate review on 2026-12-15 without a finding of a confidence of 8/10 or more. A4.4: M-NET-01 updated for the list in `_rosdock.yml`, the fixed table of token and CDN hosts and the dial to the checked address (D-75, D-129); review A4.4, separate review on 2026-12-16 without a finding of a confidence of 8/10 or more. D-132: M-REPO-06 added for plaintext secrets in the repository, built from B1 on. A5: M-UI-01 allows images from `blob:` for the PNG export, M-UI-04 extended to the PNG and the anonymised export (D-140); review A5. B1: M-FS-05 refined for what a scan offers (D-150, D-151); review B1. A6: M-UI-02 extended to the Markdown of tasks (D-160); review A6. B1, part 2: M-REPO-06 refined, gitleaks is a program of the server image and checks the whole repository at the commit of the settings in effect; names with a meaning of their own never come from a host (D-161); review B1. I2: M-NET-03 names the DNS servers of the DNS check as allowed outgoing connections, A13 a DNS server as a source of malicious answers (D-162); review I2. B2.1a: M-DOCKER-05 and M-FS-04, -07, -08 refined, M-DOCKER-06 to -08 and M-FS-09 new (D-176, D-182, D-183); review B2). Code may be written (5.1). Every later stage checks it in its security review (`docs/security/reviews/<stage>.md`) and updates it when the design changes.

German translation: [threat-model.de.md](threat-model.de.md). Architecture: [../architecture.md](../architecture.md); this document refers to its sections as "arch. 5.4", and to its decisions and open points as D-… and O-….

Section numbers in parentheses, such as (5.2), refer to the specification of the project, which is not published.

---

## 1. Summary

rosdock manages Docker hosts. Each agent has the full Docker socket and is therefore root on its host. The server can give any job to any agent. **A weakness in rosdock is a weakness in the whole infrastructure it manages.** Security has priority over convenience and speed.

The design rests on these pillars:

1. **No access without login.** Every route has an auth class; a route without one does not start (arch. 7).
2. **The agent trusts only the server's key, not the network.** Every message in both directions is signed twice (ML-DSA-87 and ECDSA P-384) and encrypted end to end (HPKE with the hybrid post-quantum KEM MLKEM1024-P384). TLS is mandatory, but no protection depends on it (arch. 5, D-1, D-25).
3. **Identity comes only from keys.** An agent can deliver data only about itself (5.3).
4. **Changes of trust need a person.** New agent keys, age recipients and looser deploy policies from the Git remote take effect only after confirmation (arch. 6.3, D-2).
5. **Nothing secret is stored or shown where it does not belong.** Secrets never reach the database, logs, audit log, commits, exports or API responses; the agent redacts hidden values before they leave the host (5.11, 6.18).
6. **All external input is hostile.** Docker data, repository content, agent messages, registry and Prometheus responses are parsed with limits and never executed or rendered as HTML.

Some risks remain by design. Section 4 states them openly.

---

## 2. System and trust boundaries

```
                    TB2 (other web pages in the same browser)
                         │
 ┌─────────┐  TB1   ┌────▼──────────────────────────────────────────┐  TB3   ┌─────────┐  TB6   ┌───────────────┐
 │ browser ├───────▶│                 rosdock-server                │◀───────┤  agent  ├───────▶│ Docker socket │
 │ Ansible │ HTTPS  │ UI, /api, /api/confirm, /api/v1, /agent/v1    │ HTTPS  │         │        │ containers    │
 └─────────┘        │ repo (git) · sops/age · SQLite · own host     │ +sig   └────┬────┘        └───────────────┘
                    └───┬──────────────┬──────────────┬─────────────┘ +HPKE       │ TB8
                    TB4 │          TB5 │          TB7 │                            ▼
                  Git remote     registries,    repo content               stack directories
                                 Prometheus     processed on the server    on the host
```

| ID | Boundary | Untrusted side |
|---|---|---|
| TB1 | network → server HTTP | anyone who can reach the server under any of its addresses |
| TB2 | other web pages → the admin's browser session | any site the admin visits |
| TB3 | agent ↔ server, including everything in between (proxies, TLS-inspecting proxies, DNS, alternative addresses) | network path; a compromised agent |
| TB4 | server ↔ Git remote | the remote and anyone with write access to it |
| TB5 | server → registries and Prometheus | registry responses, redirects, token endpoints; Prometheus responses |
| TB6 | Docker daemon and containers → agent, and → server for its own host (D-87) | names, labels, environment, commands, file names: anyone who can start a container on the host |
| TB7 | repository content → processing on the server (git, sops, YAML, `docker compose config`) | anyone with write access to the remote |
| TB8 | jobs → files and commands on the host | content of the job (comes from the repository) |
| TB9 | source code and CI → images | contributors, CI, build dependencies |
| TB10 | local users and other containers → data directories, admin socket, trusted proxy range | other processes on the server's or a managed host |

---

## 3. Assets

| ID | Asset | Where | Impact if lost |
|---|---|---|---|
| AS-1 | root on every managed host | through agents and the Docker socket | total |
| AS-2 | server seed (signs jobs, decrypts agent messages) | server data directory, later `_server/signing.key` (sops) | control of every agent |
| AS-3 | age private key | server data directory | all secrets in the repository |
| AS-4 | secret values (stack `.env`, global, site, agent secrets, registry and NPM credentials) | repository (encrypted), job payloads in transit, stack directories on hosts (0600) | depends on the secret |
| AS-5 | agent seeds | data directory of each agent | act as that agent, receive its secrets |
| AS-6 | login credentials: password, TOTP secret, sessions, CSRF tokens, reconfirmation | server environment and files, database (hashes) | access to the UI |
| AS-7 | machine tokens, invite tokens, the token for the Git remote | database (hashes); the Git token in the server's environment or a file | API access; enrolment as an agent; write access to the remote (attacker A5) |
| AS-8 | integrity of the repository (what is deployed) | server repository, Git remote | code execution on hosts |
| AS-9 | trust state: accepted agent keys, age recipients, deploy policies | database, mirrored in the repository | see AS-4, AS-5, AS-8 |
| AS-10 | audit log | database | covering tracks |
| AS-11 | inventory: topology, addresses, routes and their protection | database, exports | reconnaissance |
| AS-12 | availability of server and agents | – | no management, no warnings |

---

## 4. Stated openly: risks that remain by design

| ID | Risk | Why it stays | What reduces it |
|---|---|---|---|
| R-1 | **A compromised server is root on every host.** | The server may do everything on every agent; approvals on the agent would be useless, because whoever may deploy can start a container with the Docker socket (5.1). | login (5.2), TOTP strongly recommended, never on the internet without login proxy or VPN, key files only with 0600, small server image, this threat model |
| R-2 | **Write access to the Git remote is root on the hosts as soon as a change is deployed.** A stack can mount the Docker socket, run privileged or mount `/`. | Deploying repository content is rosdock's purpose. | trust changes and looser deploy policies need confirmation (D-2); changes from the remote never trigger `remove` (5.7); few writers, 2FA and branch protection on the remote |
| R-3 | **A stolen session cookie can reveal hidden values (6.18) and open a shell in a container (6.20) without reconfirmation.** This holds in every login mode: reveal and shell are not reconfirmation actions (5.1). Most secrets are deployed as environment variables, so reconfirmation for "view secrets" protects the central store, not the deployed values. A shell in a container with the Docker socket or `privileged` is root on that host. A secret of rosdock itself that is set directly in the environment (`ROSDOCK_REPO_REMOTE_TOKEN`; in mode `password` also `ROSDOCK_AUTH_PASSWORD` and `ROSDOCK_AUTH_TOTP_SECRET`, which mode `proxy` refuses) can also be revealed, on the page of the server's own container (D-87). | deliberate decision in 5.1; the direct variables stay, accepted by the owner on 2026-12-14 | `HttpOnly; Secure; SameSite=Strict`, idle timeout (12 h default, shorter is better), logout ends all streams, reveal values only in page memory, every reveal in the audit log (D-31); for a directly set secret a notice under "Settings" and at start recommends `…_FILE` (`config.secret_direct`), which only shows the path |
| R-4 | A compromised agent can deliver false data **about itself**: state, metrics, reachability, and the findings derived from them. It sees everything its own stacks receive, including their secrets. | The server cannot verify what a host reports about itself. | data is bound to the agent's key; nothing about other agents (5.3, 5.4); the site of an agent, which decides the scope of machine tokens, is kept only on the server, so an agent cannot move itself (D-93); views computed from its data are bounded (M-AVAIL-01) |
| R-5 | Brute-force protection lets an attacker who reaches the login lock out the admin (per IP behind the same NAT; the global limit for everyone). | Unlimited attempts would be worse. | do not expose the login; mode `proxy`; locks end after 15 minutes; the global limit is a rate, not a lock (D-43) |
| R-6 | The login page and the static UI files are reachable without login; their file names reveal the build. | The browser has to load the login page (D-11). | the files contain no data; `/healthz` returns only `ok` |
| R-7 | Whoever can start containers on a host (root there anyway) controls names and labels, and thus the display: `rosdock.ignore`, `rosdock.auth: app`/`public` and `rosdock.hostports` can hide warnings. | Labels are the specified way to mark intent (6.15, 6.19). | ignored findings stay visible in a separate list, with their reason and where they were hidden; a label without a reason hides nothing; `public` needs a reason; the UI shows every label; the findings of the settings and the clock of a host cannot be hidden (D-118) |
| R-8 | In mode `proxy`, anything that can send requests from an address in `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` can claim any user name. | rosdock cannot tell a proxy from another process at the same address. | narrow range (ideally the proxy's single address), rosdock's port not reachable for other containers in that network, warning for wide ranges (D-41), reconfirmation with TOTP; the login proxy removes a user header the client sent (`docs/login-proxy.md`, checked with Traefik 3.8.2), and a header with two values is refused |
| R-9 | Between agent and server, metadata stays visible (time, size, addresses) and the connection can be blocked. A hijacked alternative server address (for example a spoofed name in a home network) can block an agent. Content recorded today stays secret only as long as ML-KEM-1024 or P-384 holds, and signatures only as long as ML-DSA-87 or ECDSA P-384 holds. Whoever replays a recorded agent message after more than 5 minutes makes the server show a clock-skew warning for that agent. | Encryption hides content, not traffic; no procedure is proven secure forever. | HPKE end to end with a hybrid post-quantum KEM and two signatures (D-25); fail-over to the next address; a replayed message changes nothing else, and the clock-skew warning disappears with the agent's next valid message |
| R-10 | The Docker API allowlist only limits rosdock's own Docker code. The Compose CLI and every deployed container with the socket have full access. | Deploying needs the full socket (5.5). | allowlist test; no shell; arguments never assembled into a command line |
| R-11 | The image signature proves that an image comes from our CI, not that the code is good (5.12). | – | 2FA, branch protection (nothing without a pull request to `dev`), separate security review per stage (11) |
| R-12 | The audit log lives in the server's database. Whoever controls the server can change it. | An external copy is not part of the specification. | – (could be suggested later) |
| R-13 | Container logs shown in the UI can contain secrets. | Logs are what they are. | not stored on the server, not in the audit log, console logs or exports (6.20) |
| R-14 | Whoever holds an invite token within its 15 minutes can enrol as that agent and receives what that agent will receive. Whoever can change the invite on its way to the host can also put in the fingerprint of an own server; the new agent then talks only to that server. The shell block the UI shows for a new host contains the token, so it ends up in that host's shell history. | The token has to reach the new host somehow; the same was true for the server key variable it replaces (D-9). | one-time, 15 minutes, bound to one name, audited, key ID of the enrolled agent shown in the UI; the agent logs the fingerprint of the pinned server key at start, the UI shows the server's fingerprint; treat like a password (Ansible: `no_log`); after enrolment or 15 minutes the token is worthless, and the agent no longer needs the token file |
| R-15 | Server and agent run as root with `CHOWN`, `DAC_OVERRIDE`, `FOWNER` (D-3). | They must write into stack directories of other users and give files their owner (5.6). | everything else dropped, `read_only`, `no-new-privileges`; with the Docker socket they are root-equivalent anyway |
| R-16 | A recovery from the repository accepts its trust state once (`trust.imported`). A manipulated repository then brings manipulated keys. | Without the old database there is nothing else to compare against. | warning in the UI; the recovery guide says to check `_agents/` and `.sops.yaml` first; the keys in `.sops.yaml` count only after a person has seen and confirmed them (D-153) |
| R-17 | Registries are trusted for image content. With `rosdock.update.auto`, rosdock pulls whatever a tag points to. | rosdock never changes a tag, but cannot judge an image. | automatic updates are off unless switched on per container; warning for `latest`, `stable`, `main` and major-only tags (6.11) |
| R-18 | Mode `proxy` has no reconfirmation (D-111). A stolen session at the login proxy, or anything that can send requests from the trusted proxy range (R-8), reaches every action under `/api/confirm/`: in mode `proxy` such a session means full access to rosdock. | A confirmation of rosdock's own would not hold: from B2 on a session can deploy a container that reads the file of a password or TOTP secret (O-18). Decided by the owner on 2026-12-14, deviating from 5.2. | `docs/login-proxy.md`: a second factor for all of rosdock at the login proxy and short idle sessions there and with `ROSDOCK_AUTH_SESSION_IDLE_HOURS`; password and TOTP secret are refused in mode `proxy`, so that nobody relies on them; a sign-out button with `ROSDOCK_AUTH_PROXY_LOGOUT_URL` |
| R-19 | Secrets that were encrypted to a classic age recipient before (for example in an existing repository taken over by rosdock) stay in the Git history. Whoever has a copy of the remote can decrypt them once X25519 falls. | The Git history cannot safely be rewritten afterwards. | rosdock encrypts only to post-quantum recipients (D-27); with a classic key file the UI shows the migration, including changing the secrets (arch. 8.3) |
| R-20 | With `ROSDOCK_AGENT_INSECURE_TLS_ENABLED=true`, anyone between agent and reverse proxy can present any certificate. That person sees paths, sizes and times of the agent's requests and can block them, but reads and changes nothing. | Requested for addresses without a public certificate (D-30). | every message signed and encrypted with the pinned key (M-PROTO-03), fingerprint at enrollment (M-PROTO-02); loud warnings; a private CA is recommended and can be given with `ROSDOCK_AGENT_SERVER_CA_FILE` (O-2) |
| R-21 | A machine token with the right `agent:replace` can replace every agent in its scope: whoever holds it enrols an own key under an existing name and then receives what that agent receives. | Reinstalling a host with Ansible needs it (6.12); the same action in the browser requires reconfirmation (5.2), which a token cannot give. | only `agent:read` is preselected; scope, expiry and client ranges per token; creating a token requires reconfirmation; every use in the audit log; every replacement is a commit to `_agents/` with the new key ID; the replaced agent is locked out at once and logs that its key is no longer accepted |
| R-22 | **Whoever can write to the Git remote can change the settings kept in `_rosdock.yml`** (D-92): IP plan, graph, colours of networks, machines and sites, the route settings and the hidden findings (`ignore`, D-118). They take effect as soon as they are adopted, without confirmation. Moving a host into another site moves it into the scope of the machine tokens of that site (5.8). | Settings in the UI are stored in the repository so that they are versioned and can be changed there too (D-92); R-2 gives a writer to the remote more anyway. | login, proxies, the remote and the connection of the agents stay environment variables (D-92); of the settings kept there sites and machines touch a security rule, the scope of machine tokens, and hidden findings can hide a warning, but each stays in the list of hidden findings with its reason; that is this risk; every change from the UI is a commit with its author and an audit entry; a site that contradicts the site of the machine widens no token's scope (D-98); few writers, 2FA and branch protection on the remote |
| R-23 | **A machine token may never expire** (D-113). If it gets out, it works until someone revokes it, not only until its expiry. | A playbook or a monitoring that runs for years would otherwise fail every 90 days without notice; the owner chose it. | only on purpose: in the UI a choice of its own with a warning, in the API `never_expires` without days (missing days stay an error); such tokens are marked in the list, every token unused for over 90 days too; client ranges, rights and scope as for every token; every request in the audit log; revoking takes one click without reconfirmation |
| R-24 | **The public images are built and signed on GitHub** (D-136). Whoever takes over the organisation `rosdock`, the export's deploy key or `dev` in the internal main repository can publish images that pass the check by identity. | Building where the source is public is what lets anyone check the origin; a key of our own would have to lie on GitHub as well. | 2FA required in the organisation, the ruleset on `main` and on tags `v*` (M-SUP-10), the export's checks (M-SUP-09); the provenance names the commit and every signature is in Rekor, so a foreign image can be traced |

---

## 5. Attackers and what they must not achieve

Rows A1–A7 are the minimum from 5.1. A8–A15 follow from the architecture.

| ID | Attacker | Must not achieve | Mitigations | Remaining |
|---|---|---|---|---|
| A1 | someone on the network without access | any page with data, any data, any action | M-AUTH-01…13, M-API-02, M-PROTO-03, M-PROTO-11, M-PROTO-15, M-UI-01, M-AVAIL-01 | R-5, R-6 |
| A2 | someone with a stolen session cookie | dangerous actions without reconfirmation: view or change secrets in the central store (6.8), remove a stack, create machine tokens, replace or revoke agents (5.2); also accept trust changes, change registry credentials, rotate the server key | M-AUTH-05, M-AUTH-06, M-AUTH-07, M-AUTH-11 | **R-3**: reveal and shell work without reconfirmation; R-18: mode `proxy` has no reconfirmation (D-111); O-18 |
| A3 | a compromised agent | data or jobs of other agents, delivering data in the name of others, secrets of other hosts, the server | M-PROTO-05, M-PROTO-06, M-PROTO-09, M-PROTO-12, M-PROTO-13, M-SEC-04, fuzzing (10) | R-4 |
| A4 | someone between agent and server, also with a valid TLS certificate, also behind an alternative server address | inject or replay jobs (5.1); **read content** (D-1); learn the invite token | M-PROTO-02, M-PROTO-03, M-PROTO-04, M-PROTO-07, M-PROTO-11, M-PROTO-14, M-PROTO-16, M-SEC-07 | R-9, R-20 |
| A5 | someone with write access to the Git remote | swap the server's public key on an agent; write files outside a stack directory; deploy unencrypted secrets (5.1); without confirmation: swap or add agent keys, change age recipients, loosen deploy policies (D-2); take over the server (A8) | M-PROTO-02, M-FS-01…04, M-REPO-04, M-REPO-07, M-REPO-08, M-REPO-09 | **R-2**: root on hosts once a change is deployed |
| A6 | a malicious container name, label, file name or Compose content | run code, leave paths, manipulate the UI (XSS) | M-DOCKER-04…08, M-FS-01…09, M-REPO-05, M-UI-02 | R-7 |
| A7 | a malicious registry or redirect | requests into the internal network (SSRF) | M-NET-01, M-NET-03 | – |
| A8 | malicious repository content, processed on the server | read files outside the repository (age key, server seed), run code on the server, make the server connect anywhere | M-FS-03, M-FS-06, M-FS-08, M-REPO-05, M-REPO-07 | – |
| A9 | a malicious web page open in the admin's browser | actions in the admin's name (CSRF), a cross-site WebSocket to a shell, clickjacking, DNS rebinding | M-AUTH-06, M-AUTH-11, M-AUTH-12, M-UI-01 | – |
| A10 | another container or process inside the trusted proxy range (mode `proxy`) | log in by setting the user header | documentation, D-41 | **R-8**, R-18 |
| A11 | a local user or container on a managed host without Docker access | read the agent seed or deployed secrets | M-SEC-06, M-FS-07 | users with Docker access are root (out of scope) |
| A12 | a compromised CI or source repository | images that pass the signature check | M-SUP-03, M-SUP-05, M-SUP-06, M-SUP-08, M-SUP-09, M-SUP-10 | R-11, R-24 |
| A13 | malicious responses from Prometheus, Nginx Proxy Manager (O-5), a DNS server of the DNS check or a Docker daemon | XSS, exhaustion of memory or time, influence on other hosts | M-NET-02, M-NET-03, M-UI-02, M-AVAIL-01, M-PROTO-12 | – |
| A14 | someone with a stolen machine token | more than its rights and scope allow: other agents, the UI, other API paths; use from outside its client ranges | M-API-01…05, M-AUTH-09 | **R-21**, R-23 |
| A15 | an outsider on GitHub (issue, pull request, fork) | run code with secrets or write rights, get a change into `main` or into an image, give instructions to a person or an AI through an imported text | M-SUP-10, M-SUP-11 | R-24 |

---

## 6. Mitigations

Every mitigation gets at least one test that tries to break it (1.6, 10). The test column describes what the test does; the stage column says when it is built. The review of each stage lists the actual test names.

### 6.1 Login and sessions (5.2)

| ID | Mitigation | Test | Stage |
|---|---|---|---|
| M-AUTH-01 | No start without credentials. Mode `password`: exactly one password source, at least 16 characters, never generated by rosdock. Mode `proxy`: trusted proxy range and user header required; password and TOTP optional, only for reconfirmation (5.2, R-18). Both modes: `_FILE` and direct variant both set → abort; direct variant → warning | start in both modes with every missing, short and double combination → exit with one line naming the variable | A2 |
| M-AUTH-02 | Password checked against an argon2id/bcrypt hash in constant time; a plain password from the environment is hashed at start and dropped | wrong passwords rejected; comparison uses only constant-time functions | A2 |
| M-AUTH-03 | TOTP: Base32, at least 160 bits (abort otherwise), ±1 time step, each code only once; the last used step is persisted and survives a restart | reuse rejected, also after a restart; step ±2 rejected | A2 |
| M-AUTH-04 | Per IP a growing delay from 5 failures, 15-minute lock from 10, plus a global limit; client address from `X-Forwarded-For` only if the peer is in `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` (D-12); all in the audit log | 10 failures → lock; forged `X-Forwarded-For` from another peer ignored; global limit applies | A2 |
| M-AUTH-05 | Session: 32 random bytes, cookie `HttpOnly; Secure; SameSite=Strict; Path=/`, only SHA-256 stored, idle expiry, logout ends it at once; a fingerprint of the login settings (`auth_state`) ends all sessions when password or TOTP secret change; in mode `proxy` bound to the user name of the header | database contains no session ID; after a password change the old cookie gets 401; other header user → session invalid | A2 |
| M-AUTH-06 | CSRF token on every state-changing request of a session (classes `session` and `confirm`), and `Origin` must equal the UI address (`ROSDOCK_HTTP_UI_URL`, D-29). Agent messages (`/agent/v1/`) and machine tokens carry no cookie; their signature or token takes the place of the CSRF token | every state-changing session route (enumerated) without token, with a wrong token or foreign `Origin` → 403 | A2 |
| M-AUTH-07 | Reconfirmation checked on the server, in mode `password`: 10 minutes, this session only, required for every route under `/api/confirm/` except `/api/confirm/session`, which grants it. Mode `proxy` has none (D-111) | every confirm route without reconfirmation → 403; reconfirmation of session A not valid for B; expired after 10 minutes; in mode `proxy` a confirm route works with session, Origin and CSRF token, and `/api/confirm/session` answers 409 (`TestProxy`) | A2 |
| M-AUTH-08 | Mode `proxy`: trusted ranges required (abort otherwise); login paths from other addresses → 403; user header required (403 if missing); the header from other addresses is discarded | one test per case | A2 |
| M-AUTH-09 | Default deny: every route declares its auth class; a route without one prevents the start | test enumerates all routes and calls each without credentials → 401/403, except the public list | A2 |
| M-AUTH-10 | Public responses carry no data: `/healthz` returns only `ok` | body and headers of `/healthz` checked | A1 |
| M-AUTH-11 | Browser WebSocket: `Origin` check, session, one-time ticket as first message, bound to the session; logout closes it | foreign `Origin` → rejected; reused ticket → rejected; logout closes the stream | B6 |
| M-AUTH-12 | The UI port accepts only the host of `ROSDOCK_HTTP_UI_URL` in `Host`, except `/healthz` and `/agent/v1/` (D-29); `X-Forwarded-Host` is never used | request with a foreign `Host` → 421, also with a matching `X-Forwarded-Host`; simulated DNS rebinding (foreign host and `Origin`) → nothing served; `/healthz` with `localhost` → `ok` | A2 |
| M-AUTH-13 | The agent port has its own router with only the agent routes (D-28) | every UI, API and login path on the agent port → 404, also with the UI host name in `Host` | A3 |

### 6.2 Machine API (5.8)

| ID | Mitigation | Test | Stage |
|---|---|---|---|
| M-API-01 | Tokens random, shown once, only SHA-256 stored; rights, scope, expiry (or none, only on purpose: D-113, R-23), optional client ranges | expired, wrong range, missing right → rejected; no expiry only with `never_expires` and without days, such a token works after 100 years (`TestNeverExpires`); database contains no token | A3 |
| M-API-02 | Without a valid token the same 401 for every path under `/api/v1/`, existing or not | responses for existing and non-existing agents and paths are byte-identical | A3 |
| M-API-03 | Agents outside the scope answered like missing ones (404); invites outside the scope 403 | one test per case | A3 |
| M-API-04 | Rate limit per token; every request in the audit log | limit → 429; audit entries present | A3 |
| M-API-05 | Responses never contain a private key or a secret; only the invite token, which carries the fingerprint of the server key (D-14) | canary test M-SEC-01 | A3 |

### 6.3 Agent ↔ server (5.3, 5.4, arch. 5)

| ID | Mitigation | Test | Stage |
|---|---|---|---|
| M-PROTO-01 | The agent creates its seed itself; no message type has a field for a private key | a known seed never appears in any message the agent sends | A3 |
| M-PROTO-02 | The agent executes only messages verified with the pinned server key. It pins the key at enrollment only if it matches the fingerprint in the invite; afterwards the key changes only through a job signed with the old key. No variable and no repository file can change it (D-9) | job signed with another key → rejected, nothing executed; server key that does not match the fingerprint → not pinned, next address | A3 (rotation B7) |
| M-PROTO-03 | Every message signed twice (ML-DSA-87 and ECDSA P-384, both required) and encrypted; checks in the fixed order of arch. 5.4 | a flipped bit in every part → rejected; only one of the two signatures valid → rejected; a message encrypted for another recipient → rejected | A3 |
| M-PROTO-04 | Time ±5 minutes, nonce cache, recipient check; responses bound to the request nonce | replay → rejected; old time → rejected and clock skew recorded; old response to a new request → rejected | A3 |
| M-PROTO-05 | Identity only from the key; a name in the content that does not match → whole message dropped, audit `error`, security warning at the agent | agent B sends data with the name of C → rejected, nothing changes at C (5.3) | A3 |
| M-PROTO-06 | Job results only for jobs delivered to exactly this agent, only once; streams bound to agent, job and session | B sends a result for a job of C, and opens a stream for a job of C → rejected, nothing changes at C (5.3) | A4, B6 |
| M-PROTO-07 | Jobs expire; the agent refuses expired jobs; job IDs are deduplicated across restarts; interrupted jobs are not repeated | expired job not executed; same job twice → executed once, also across a restart | A4 |
| M-PROTO-08 | HTTPS required; `http://` only with `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED=true`, certificate check off only with `ROSDOCK_AGENT_INSECURE_TLS_ENABLED=true` (D-30); both with loud warnings | `http://` without the variable → start aborted; self-signed certificate without the switch → refused, with the switch → accepted and warned | A3 |
| M-PROTO-09 | Size limits before any processing; strict JSON (unknown fields, duplicate keys, trailing data); decompression limit | tests at each limit; fuzzing of the envelope and every message body (10) | A3 |
| M-PROTO-10 | Revocation takes effect at once: open poll answered, streams closed, jobs cancelled, key unknown | revoke during an open poll and an open stream | A3 (poll, key), A4 (jobs), B6 (streams) |
| M-PROTO-11 | Invite: one-time, 15 minutes, bound to one name, only a hash stored, token only inside the encrypted and signed `enroll`; a repeat succeeds only with the same key | reuse, expiry, other name, used token with another key → rejected | A3 |
| M-PROTO-12 | The server sets and checks every limit per agent (requests, sizes, sessions, backfill rate). The history of starts and stops (D-78) takes from one delivery at most 2,000 entries, only with times inside the kept window and not ahead of the server's clock, and keeps them for `ROSDOCK_CORE_METRICS_RETENTION_DAYS` | an agent above its limits gets 429/413; other agents are not affected; a state with times outside the window adds nothing to the history | A3, A4.1, A5 |
| M-PROTO-13 | State deliveries only newer than the stored state (epoch, seq, time); metrics idempotent | replayed old full state → no change | A3, A5 |
| M-PROTO-14 | Several server addresses: the agent recognises the server only by its pinned key, never by address or certificate; fail-over changes no check | a server with a valid certificate but another key → agent rejects it and moves on | A3 |
| M-PROTO-15 | Unauthenticated failures counted per IP and globally; logged at `warn` with rate limit | flood of invalid messages → 429, the console is not flooded | A3 |
| M-PROTO-16 | Fixed test vectors for key derivation, HPKE with MLKEM1024-P384, ML-DSA-87, ECDSA P-384, fingerprint and envelope (D-25) | a Go version that changes any output fails CI before a release | A3 |

### 6.4 Docker and commands (5.5)

| ID | Mitigation | Test | Stage |
|---|---|---|---|
| M-DOCKER-01 | Allowlist of Docker API calls (arch. 8.4); forbidden calls are refused before sending. The official client opens upgraded connections (attach, exec start) with its own dialer, outside the allowlist: only `internal/dockerapi` may import the client, and it offers such a call only with its own check (B6) | every forbidden call → refused, nothing reaches the daemon; no other package imports the client | A1/A4 |
| M-DOCKER-02 | The agent redacts before anything leaves the host, the server for its own host before it keeps the state (same code, `internal/hostrun`): all values of environment variables, values of labels and arguments matching the patterns; built-in patterns cannot be removed; only the fixed nginx-proxy names pass (6.15) | container with a known secret in `Env`, a label and the command → state shows only `***` | A4 |
| M-DOCKER-03 | Reveal: one signed direct job per click; plain text only to the requesting browser request, `no-store`, not stored, not logged; one audit entry without values: who, when, agent, container (D-31); at most 30 a minute per session (D-82); on the server's own host the job runs in-process (D-87) | the secret appears only in the reveal response (6.18); the audit log holds the entry, never the value; the 31st reveal of a minute is refused before a job | A4 |
| M-DOCKER-04 | Programs without a shell, `--` before names and paths, explicit environment, timeout, limited output | names with shell characters and leading `-` arrive unchanged as one argument; the environment of the call contains none of rosdock's variables | A1 |
| M-DOCKER-05 | Compose always with explicit project directory and files, and after `config` with the project name it chose, taken only if it belongs to this folder (D-182); always `--env-file`, the `.env` of the payload or `/dev/null`; a `.env` that sets a setting of Compose (`COMPOSE_…`) or sends it to another daemon, builder or credentials (`DOCKER_HOST`, `DOCKER_CONTEXT`, `DOCKER_CONFIG`, `BUILDX_…` …) is refused, wherever a statement can start (D-183); never `--remove-orphans`, never `-v` | `.env` with `COMPOSE_FILE` has no effect; `COMPOSE_REMOVE_ORPHANS`, `DOCKER_HOST` in the `.env`, also after `export` and a tab or after a quoted value on the same line → refused (`TestCheckEnv`, `TestDeployReadChecks`); `COMPOSE_PROJECT_NAME` or `name:` of containers in another folder, of another stack's folder or `rosdock` → `deploy.project_foreign` (`TestDeployProjectName`) | B2.1 |
| M-DOCKER-06 | A deploy that gains access to the host needs a person (D-176): the agent makes the summary again from the files it wrote, with the variables resolved, and refuses with `deploy.access_unconfirmed` before pull and up if it finds more than the payload allows; bind sources inside the stack that lead through a link, or lie below a folder that a container of the stack or any running container may write, count as outside; volumes that are not the stack's own count | privileged, capabilities, devices, namespaces of the host, security options, bind mounts, local volumes with `o: bind`, configs and secrets outside, `volumes_from`, `use_api_socket`, GPUs, privileged hooks, network and entitlements of a build, binds below a writable folder, volumes on a device, external or of another project, `label` options and custom profiles → found (`TestParseAccess`, `TestParseWritableVolumesSecurity`, with the real Compose CLI `TestParseRealCompose`); more than allowed → nothing starts (`TestDeployAccessUnconfirmed`) | B2.1 |
| M-DOCKER-07 | The log of a job never holds a secret (D-20): the values of the secret files of the payload are blacked out before the agent sends a line, as are the errors of Compose, which also pass the rules of A4.1, also in lines longer than a part of the log; control characters and terminal sequences are removed; a deploy or check whose paths or names hold the value of a secret file is refused, so that the summary never carries it | `TestDeployNewStack`, `TestDeployConfigError`, `TestSecretMask`, `TestJobLogLongLine`, `TestDeployReadChecks`, `FuzzCleanLog` | B2.1 |
| M-DOCKER-08 | Compose runs nothing of a stack in the container of the agent, whose files are the agent's own (key, data): a service with `provider` is refused (Compose would start its program), and a build reads only from the folder of the stack, never through a link, for context, Dockerfile (also with a remote context), additional contexts, SSH keys, build secrets and local caches, read as buildx reads them (keys in any case, no quotes, no comma or equals sign in a path or name that Compose writes into such a list); entitlements of a build only `network.host` and `security.insecure`, as Compose passes them on to buildx as `--allow`; env and label files only from the payload, as Compose resolves them (`--no-env-resolution`); nothing Compose reads (also the Compose files and a seccomp profile) in a folder that a container may write, where a link could be swapped in before the next step (D-183) | `build: /var/lib/rosdock`, a sibling folder, `dockerfile: /etc/x`, `ssh: id=/root/.ssh/id_rsa`, `cache_to: type=local,dest=…`, also as `DEST=`, with a space or in quotes, an absolute `dockerfile` with a git context, a comma in the file, variable or target of a build secret, `entitlements: [fs.read=…]`, a build secret from `PATH`, `GIT_…` or `SSH_AUTH_SOCK`, `provider` → refused before pull and up (`TestParseRefusesBuildsAndProviders`); a build, env file or profile below a writable folder, an env file outside the stack or only on the host, the stack folder mounted writable → refused (`TestParseWritableVolumesSecurity`, `TestDeployReadChecks`) | B2.1 |

### 6.5 Files and paths (5.6)

| ID | Mitigation | Test | Stage |
|---|---|---|---|
| M-FS-01 | Every access to stack directories and the server's working tree through `os.Root`: no `..`, absolute paths or symlinks | test and fuzzing with such paths | A1 |
| M-FS-02 | Names checked everywhere they arrive (UI, API, repository, agent): stack pattern, agent as lowercase DNS name, reserved names | test and fuzzing at every entry point | A1 |
| M-FS-03 | Repository content read from git objects of a fixed commit; only regular files; size limits | symlink, submodule and oversized entries → rejected | A3 |
| M-FS-04 | The agent writes only files of the stack from the repository and deletes only files from its manifest with an unchanged checksum; every file operation goes through the folder of the stack opened as its own root, so that a link a container swaps in never leads into another stack; new folders get mode and owner on the opened folder, never through a link | foreign files stay untouched; changed files are not deleted (`TestDeployRemovesOnlyUnchanged`); nothing is written through a link (`TestDeployRefusesLinks`, `TestSub`) | B2.1 |
| M-FS-05 | The agent never searches mounted directories; adoption reads only inside the stacks directory through `os.Root`, only files its own scan offers, and never those that hold secrets by their name or by their use as `env_file` or secret, whatever else they are, also when another stack, a Compose file at the top of the stacks directory, `build.ssh` or `docker compose --env-file` uses them; when a stack points where the agent cannot follow, it reads no such file on the whole host (D-150, D-151); data and stacks directory must not overlap, checked by agent and server | Compose label pointing to `agent.key`, to another stack or outside → nothing read; `.env`, the file of a secret that a container mounts, a symlink or a file in a mounted directory → refused; overlapping directories → start aborted | B1 |
| M-FS-06 | YAML with limits on size, depth and aliases | "billion laughs" rejected; fuzzing | A1 |
| M-FS-07 | New files get the owner of the Compose file (else of the folder of the stack or of the stacks directory); an overwritten file keeps owner and mode; secret files `0600`, and `files` of D-177 cannot give them to group or others; `files` sets only permission bits and numeric owners, only on files of the payload | owner and mode checked after a deploy (`TestDeployFileAttr`, `TestDeployChangedOnHost`); setuid refused (`TestPayloadCheck`, `TestOwnerAndSum`) | B2.1 |
| M-FS-08 | `docker compose config` only after path checks: `include`, `extends`, `env_file` and `label_file` inside the stack, no address, no variable, no home folder, only files of the repository; merge keys are followed, and a file that is not one readable YAML document, a YAML tag other than the plain ones and `!reset`/`!override`, or an include with `project_directory` is refused; the `.env` beside an included file must be in the repository or absent on the host (D-17, D-183); a check runs on the host in `run/<job>/stack/` of its data directory, files `0600`, removed after the job and at every start; its answer never holds the resolved file | Compose file with `env_file` to a key or `include: ../../` or an address, through a merge key, behind `!!binary`, in a second document, too deep, with `project_directory` or only on the host, also the `.env` of an include → refused before Compose runs (`TestCheckRefs`, `FuzzCheckRefs`, `TestDeployRefusesForeignInclude`); `TestStackCheck` | B2.1 |
| M-FS-09 | A file changed on the host is never overwritten without a choice (O-17): only if its content is the new one, the one the server expects, the one in the manifest, or the one a person chose to overwrite; otherwise nothing is written | `TestDeployChangedOnHost` | B2.1 |

### 6.6 Repository and Git remote (5.7, 6.1, 6.8)

| ID | Mitigation | Test | Stage |
|---|---|---|---|
| M-REPO-01 | No webhook; the server only fetches `ROSDOCK_REPO_BRANCH` | – (no endpoint exists; route test M-AUTH-09) | A3 |
| M-REPO-02 | A non-fast-forward change from the remote is not applied, but reported | force push on the remote → nothing applied, audit and UI notice | A3 |
| M-REPO-03 | Changes from the remote never trigger `remove` | deleted stack in the remote → no remove job | B5 |
| M-REPO-04 | Trust changes from the remote need confirmation; revocations apply at once; encryption and queue use only the accepted state (arch. 6.3) | swapped `.pub` → old key stays the only valid one; new recipient → not used; `deploy: immediate` → not effective until accepted | A3, B3, B4 |
| M-REPO-05 | Hardened git: no hooks, no submodules, no diff/merge/filter drivers, only HTTPS remotes, TLS certificate of the remote checked (arch. 8.2, D-32) | repository with `.gitattributes` drivers, `.gitmodules` and hook files → nothing executed | A3 |
| M-REPO-06 | Plaintext secrets are found with gitleaks before every commit (taking over, editor, editing in the archive, a new stack, deploy) and in the whole repository at the commit of the settings in effect, so also in what comes from the remote; if gitleaks cannot check, nothing is taken over; a file taken over with a finding enters the repository only after a decision, the editor warns, the archive refuses it (hiding a finding is a setting of a host, D-189), what is in the repository is the finding `repo.secret`; the value, nor any part of it, is never in an answer, a log or the audit log (D-132) | a Compose file with a GitHub token taken over → shown, not committed without a decision; the token in no answer, log or audit entry; a sops-encrypted file → not checked; `gitleaks:allow` or a `.gitleaksignore` in the files → found all the same | B1, extended in B2 and B3 (D-132) |
| M-REPO-07 | sops: only age, metadata checked before every call, explicit accepted recipients, minimal environment (D-18); only post-quantum age recipients (D-27) | file naming a Vault or KMS key → refused before sops runs; classic `age1…` or `ssh-` recipient → refused when encrypting, pending change cannot be accepted; key and values in no argument, environment or file on a disk, messages of sops never passed on (D-154) | B3 |
| M-REPO-08 | A file that `.sops.yaml` says must be encrypted, but is not → audit and hint "change the passwords" (B3), not deployed (B2) | plain file from the remote → listed, audit; deploy blocked | B3, B2 |
| M-REPO-09 | The agent's own stack (`<agent>/rosdock/`) is deployed only with an image digest the server has verified | changed image in `<agent>/rosdock/` from the remote → no deploy | B7 |

### 6.7 Outbound connections (5.9, 5.12)

| ID | Mitigation | Test | Stage |
|---|---|---|---|
| M-NET-01 | Registries only from the list `registries` in `/_rosdock.yml` (D-75; without the key the nine public ones of the old version), only HTTPS, no credentials; token services and redirects only to the registry itself and the hosts of the fixed table in `docs/updates.md`, only for registries in the list; every name is resolved first, any address that is not public is refused (private, loopback, link-local, CGNAT, documentation and other special ranges, also IPv4 inside IPv6 and NAT64), and the connection goes to exactly the address checked; through `HTTPS_PROXY` the name is checked before the proxy resolves it again (review A4.4); answers at most 4 MiB, at most 30 pages and 10,000 tags, 2 minutes per reference | redirect to `169.254.169.254`, token realm on another host, DNS answer with a private address, a second DNS answer after the check, a link to another host → refused (`netx`, `imageupd` tests) | A4.4 (D-75, D-129) |
| M-NET-02 | Prometheus: only `ROSDOCK_PROMETHEUS_URL`, only query paths, redirects only to the same address, limits; `{host}` escaped; the browser sends only a panel name and a time range | agent name with regex characters changes no query; unknown panel → 404 | A5 |
| M-NET-03 | No connections other than to registries, the Git remote, Prometheus and (agent) the server, plus (agent) a configured Nginx Proxy Manager once O-5 is decided, and (server) the DNS servers of the DNS check that the admin enters (D-162: at most five, plain, over TLS or over HTTPS; HTTPS without proxy and without redirects, TLS against the system's roots plus `ROSDOCK_NET_DNS_CHECK_CA_FILE`), and (agent, D-171, off by default) the DNS server of its own system for `dns.lookup`, never an address from the server; Docker only over its local socket; no telemetry | every HTTP client and every dialer is created through one place (`internal/netx`) that checks the destination; a test of the syntax tree finds any other | A1 |

### 6.8 User interface (5.10)

| ID | Mitigation | Test | Stage |
|---|---|---|---|
| M-UI-01 | CSP without `unsafe-inline` and `unsafe-eval`, only own sources (nonces only where a library needs them; none so far; images also from `blob:` URLs, which only the page itself can make, for the PNG export, D-140), Trusted Types (`require-trusted-types-for 'script'`, only the policies `vue` and `rosdock-sw`); `nosniff`, `Referrer-Policy: same-origin`, `frame-ancestors 'none'`, `Permissions-Policy`, HSTS when rosdock does TLS itself | headers checked on every type of response; no directive of the CSP names another source, and `blob:` stands only in `img-src` (`TestPolicy`); the end-to-end tests fail on any CSP or Trusted Types violation and on any request to another server; the CI searches the source and the build for other sources (D-112) | A2 |
| M-UI-02 | No `v-html` and no `innerHTML` with data; a lint rule in CI; the graph draws names as SVG text; the Markdown of tasks is turned into Vue elements from its tokens, HTML in it stays text, links only `http`, `https` and `mailto`, no images (D-160) | XSS payloads in container names, labels, file names, route hosts, Prometheus labels and the text of tasks are shown as text (Playwright, `markdown.test.ts`) | A2, A4, A6 |
| M-UI-03 | Error messages without internal details | provoked internal error → only a code | A2 |
| M-UI-04 | SVG export without scripts and external references, its font embedded; PNG without text chunks; an anonymised export is anonymised on the server, so no real name reaches the browser but the stack names when kept and public images (D-140) | export with hostile names contains no `<script>`, no `href`, no `<image>` or `<foreignObject>`; the PNG keeps only the chunks of the picture; known values of a test host are in no anonymised export, and graph and reach are the same before and after (`internal/server/export`) | A5 |

### 6.9 Secrets in operation (5.11)

| ID | Mitigation | Test | Stage |
|---|---|---|---|
| M-SEC-01 | **Canary test:** known secrets (password, TOTP secret, tokens, invite tokens, age key, seeds, environment values) are fed through every path; logs (also at `debug`), audit log, database file, commits, exports, API responses and error messages are searched | no canary found, except in the reveal response and in the one-time responses that create a machine token or an invite (M-API-01, M-API-05) | A2, extended in every stage |
| M-SEC-02 | Central redaction of all log output: known secrets and fields with suspicious names → `***` | as M-SEC-01 with `ROSDOCK_LOG_LEVEL=debug` | A1 |
| M-SEC-03 | Shell content and container logs are never recorded or logged | canary typed into a shell → not found anywhere | B6 |
| M-SEC-04 | Agents receive only the variables of their own stacks; never the age key; per-job `DOCKER_CONFIG` deleted after the job | payload for agent B contains no secret of agent A | B3 |
| M-SEC-05 | Payloads with secrets rendered on demand, never stored (D-20) | after a deploy the database and job logs contain no canary | B2/B3 |
| M-SEC-06 | Key files (server seed, age key) created with `0600`; group or other access → start aborted | file with `0644` → start aborted | A3, B3 |
| M-SEC-07 | No compression of messages that carry secrets (D-21) | flag set on a payload message → rejected | B2 |

### 6.10 Containers and supply chain (5.12)

| ID | Mitigation | Test | Stage |
|---|---|---|---|
| M-SUP-01 | Images without a shell where possible; `read_only`, `cap_drop: [ALL]` plus `CHOWN`, `DAC_OVERRIDE`, `FOWNER` (D-3), `no-new-privileges` | CI checks image configuration and every example in `examples/` | A1 |
| M-SUP-02 | Programs in the images with fixed versions and checked checksums (`build/checksums.txt`, for gitleaks and buildx `build/gitleaks/go.sum` and `build/buildx/go.sum`; against the release's checksum file or the Go checksum database where one exists; the Docker CLI has none, its checksum is recorded at the first download). git with a fixed version from Alpine packages, whose signatures apk checks; its libraries follow the security updates of Alpine 3.25 and are listed with version in the image (D-36) | CI build fails on a wrong or missing checksum | A1 |
| M-SUP-03 | CI: `govulncheck`, `go vet`, `staticcheck`, `gosec`, `npm audit` and `npm audit signatures`, Semgrep, licence check (Go and npm), SBOM | CI | A1, A2 |
| M-SUP-04 | Build test: the agent program contains no packages of the UI, SQLite, git or sops | build test | A1 |
| M-SUP-05 | Self-update: the server checks the cosign signature (ECDSA, standard library, key built in; algorithm per O-14); agents pull only by digest from a signed job | unsigned image, wrong signature → no update | B7 |
| M-SUP-06 | 2FA, branch protection with the checks of the CI required before every merge (D-133), every change through a pull request to `dev`, separate security review per stage | organisational, checked in every review | all |
| M-SUP-07 | sops in the server image is version 3.12.0 or later (age post-quantum keys, D-27) | CI reads the version from the built image and fails below 3.12.0 | A1 |
| M-SUP-08 | Internal test images (D-89): only from a version after all checks, signed | internal process | CI (D-89) |
| M-SUP-09 | Export to GitHub (D-134): only by hand and only an internally tested version; the job fails if an internal path or name, a secret (gitleaks) or a foreign identity is in the whole exported history, if the newest version is not the tested one, or if the push would not be a fast-forward; a published tag is never moved; each deploy key writes only to its one repository and is not on GitHub | the export's own test before every run; gitleaks must find a made-up key, otherwise the export stops | V1.4 |
| M-SUP-10 | Workflows on GitHub (D-136, D-137): pull requests only read, get no secrets, no `pull_request_target`, actions pinned to a commit; no secret but the automatic token; only runners hosted by GitHub; workflows of every outside contributor only after the owner's approval; write rights only per job (`packages`, `id-token`, `attestations` to publish the images, `contents` only to create the release of a tag) in the image workflow on a push to `main` or a tag `v*`, besides `security-events` for the results of CodeQL; a ruleset on `main` and on tags `v*` that only the export's deploy key bypasses; 2FA required in the organisation; images pushed by digest, signed without a key and given a SLSA provenance before they are tagged | the test `tools/workflows` (in the CI on GitHub and internally) reads every workflow and fails on `pull_request_target` or `workflow_run`, on a workflow without its own `permissions`, on an action without a commit hash or an image without a digest, on write right for a whole workflow or in a job not made for it (`packages`, `id-token`, `attestations` only in the image job, `contents` only in the release job, which must run only for a tag `v*`, `security-events` only in the job of CodeQL), and on any write right in a workflow that a pull request starts, except `security-events` of CodeQL, on a runner not hosted by GitHub and on any secret but the automatic token; it has a case for every rule that must fail; `cosign verify` by identity and `gh attestation verify` in the same job after signing | V1.2 |
| M-SUP-11 | Taking over from GitHub (D-138): only reading, with a fine-grained read-only token; texts of outsiders are never rendered and never treated as instructions; values from secret scanning are never taken over | own tests | V1.3 |

### 6.11 Logging and availability (6.16, 7)

| ID | Mitigation | Test | Stage |
|---|---|---|---|
| M-LOG-01 | Same message at most once per 10 minutes with a counter | 1000 identical warnings → one line with a counter | A1 |
| M-AVAIL-01 | Limits and timeouts everywhere: header timeout, body sizes, SSE connections per session, streams, queue. Views computed from the data of a host cost what their result holds, not what the host sends: the stack grid of the IP plan visits only the blocks of its range (at most 1,024, at most 8 networks named per block), the graph routes at most 4,000 lines | slow headers time out; oversized bodies → 413; 2,000 networks with 64 subnets up to `0.0.0.0/1` → grid in well under a second (`TestStackGridHostile`); 4,800 lines → graph without lines (`graph.test.ts`) | A1–A3, A4.2 |
| M-AVAIL-02 | The server throttles backfill of metrics (7) | load test: 1000 agents backfill after the server was off for ten minutes while they measured every 10 seconds, as many values as one hour at the default of 60 seconds | M1 |
| M-AVAIL-03 | Grace period after a server restart before agents count as unreachable (6.23) | restart → no agent red within the grace period | A3 |

---

## 7. Keeping this document current

- Every stage review (`docs/security/reviews/<stage>.md`) states whether this model still holds, and changes it if not.
- A new endpoint, message type, command, file or right without an entry here is a review finding.
- Accepted risks (section 4) are added only with a reason, never silently.
