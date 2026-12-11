# Dependencies

*Deutsch: [dependencies.de.md](dependencies.de.md)*

Every dependency needs a reason (prompt 4.3): what it is for, why the Go standard library is not enough, and its licence. Libraries may only use licences that are compatible with MIT and do not force another licence on rosdock: MIT, BSD-2-Clause, BSD-3-Clause, Apache-2.0, ISC, 0BSD, Unlicense, MPL-2.0 (unchanged files only). CI checks this with `go-licenses`. Programs in the images are only called, never linked; copyleft licences are allowed there.

The full generated list with versions is `THIRD_PARTY_LICENSES` (in the repository and in every image).

## Go libraries

| Module | Used for | Why not the standard library | Licence | Since |
|---|---|---|---|---|
| `go.yaml.in/yaml/v4` | `internal/yamlx`: reading YAML (Compose files, `_rosdock.yml`) with limits | Go has no YAML parser. This is the library `compose-go` uses, so rosdock reads YAML exactly like Compose; one YAML library instead of two | Apache-2.0 (with parts under MIT) | A1 |
