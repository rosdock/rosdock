# Dependencies

*Deutsch: [dependencies.de.md](dependencies.de.md)*

Every dependency needs a reason (prompt 4.3): what it is for, why the Go standard library is not enough, and its licence. Libraries may only use licences that are compatible with MIT and do not force another licence on rosdock: MIT, BSD-2-Clause, BSD-3-Clause, Apache-2.0, ISC, 0BSD, Unlicense, MPL-2.0 (unchanged files only). CI checks this with `go-licenses`. Programs in the images are only called, never linked; copyleft licences are allowed there.

The full generated list with versions is `THIRD_PARTY_LICENSES` (in the repository and in every image).

## Go libraries

| Module | Used for | Why not the standard library | Licence | Since |
|---|---|---|---|---|
| `go.yaml.in/yaml/v4` | `internal/yamlx`: reading YAML (Compose files, `_rosdock.yml`) with limits | Go has no YAML parser. This is the library `compose-go` uses, so rosdock reads YAML exactly like Compose; one YAML library instead of two | Apache-2.0 (with parts under MIT) | A1 |
| `github.com/moby/moby/client` | `internal/dockerapi`: Docker API (ping now; reading and operating from A4) | the prompt asks for the official client (4.1); the API types alone are thousands of lines | Apache-2.0 | A1 |
| `modernc.org/sqlite` | `internal/server/store`: the server's database (sessions, audit log; later agents, jobs, metrics) | Go has no database engine. The prompt asks for SQLite without cgo (4.1); this is SQLite translated to Go, so the programs stay static (`CGO_ENABLED=0`) and build for all four platforms without a C compiler. Server only | BSD-3-Clause; a few files under MIT, Apache-2.0 and MPL-2.0, used unchanged | A2 |
| `golang.org/x/crypto` | `internal/server/auth`: argon2id and bcrypt for the login password (5.2) | the standard library has neither; this module is maintained by the Go team. Server only | BSD-3-Clause | A2 |
| `golang.org/x/term` | `rosdock-server password-hash`: reads the password without showing it on the terminal | the standard library cannot switch off the echo of a terminal; from the Go team. Server only | BSD-3-Clause | A2 |

### Pulled in by the Docker client

These modules are not used by rosdock's own code. They come with `github.com/moby/moby/client` and cannot be left out without leaving the official client.

| Module | Purpose inside the Docker client | Licence |
|---|---|---|
| `github.com/moby/moby/api` | API types | Apache-2.0 |
| `github.com/containerd/errdefs`, `github.com/containerd/errdefs/pkg` | error classes | Apache-2.0 |
| `github.com/distribution/reference` | image references | Apache-2.0 |
| `github.com/docker/go-connections` | socket helpers | Apache-2.0 |
| `github.com/docker/go-units` | sizes and durations | Apache-2.0 |
| `github.com/moby/docker-image-spec`, `github.com/opencontainers/image-spec`, `github.com/opencontainers/go-digest` | image specification types and digests | Apache-2.0 |
| `go.opentelemetry.io/otel`, `/otel/trace`, `/otel/metric`, `/otel/log`, `go.opentelemetry.io/auto/sdk`, `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp` | tracing hooks around every request. rosdock registers no exporter, so nothing is recorded or sent (no telemetry, prompt 5.12) | Apache-2.0, parts BSD-3-Clause |
| `github.com/go-logr/logr`, `github.com/go-logr/stdr` | logging interface of OpenTelemetry | Apache-2.0 |
| `github.com/felixge/httpsnoop` | used by `otelhttp` | MIT |
| `github.com/cespare/xxhash/v2` | hashing inside OpenTelemetry | MIT |

### Pulled in by SQLite and x/term

These modules come with `modernc.org/sqlite` (and `golang.org/x/sys` also with `golang.org/x/term`) and are linked only into the server.

| Module | Purpose inside SQLite | Licence |
|---|---|---|
| `modernc.org/libc`, `modernc.org/mathutil`, `modernc.org/memory` | the C library and memory allocator SQLite was translated against | BSD-3-Clause |
| `github.com/dustin/go-humanize` | size formatting in the C library layer | MIT |
| `github.com/google/uuid` | temporary file names | BSD-3-Clause |
| `github.com/remyoudompheng/bigfft` | large-number multiplication used by `mathutil` | BSD-3-Clause |
| `golang.org/x/sys` | system calls of the C library layer and of `golang.org/x/term` | BSD-3-Clause |
