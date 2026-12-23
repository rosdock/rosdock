# Dependencies

*Deutsch: [dependencies.de.md](dependencies.de.md)*

Every dependency needs a reason (prompt 4.3): what it is for, why the Go standard library is not enough, and its licence. Libraries may only use licences that are compatible with MIT and do not force another licence on rosdock: MIT, BSD-2-Clause, BSD-3-Clause, Apache-2.0, ISC, 0BSD, Unlicense, MPL-2.0 (unchanged files only). CI checks this with `go-licenses` for Go and with `web/scripts/licenses.mjs` for npm. Programs in the images are only called, never linked; copyleft licences are allowed there.

The full generated list with versions is `THIRD_PARTY_LICENSES` (in the repository and in every image).

## Go libraries

| Module | Used for | Why not the standard library | Licence | Since |
|---|---|---|---|---|
| `go.yaml.in/yaml/v4` | `internal/yamlx`: reading YAML (Compose files, `_rosdock.yml`) with limits; `internal/server/rosdockyml`: changing `_rosdock.yml` with its comments kept (A3); since B1 also in the agent, for the files a Compose file names (`internal/stackfiles`, D-150) | Go has no YAML parser. This is the library `compose-go` uses, so rosdock reads YAML exactly like Compose; one YAML library instead of two | Apache-2.0 (with parts under MIT) | A1 |
| `github.com/moby/moby/client` | `internal/dockerapi`: Docker API (ping now; reading and operating from A4) | the prompt asks for the official client (4.1); the API types alone are thousands of lines | Apache-2.0 | A1 |
| `modernc.org/sqlite` | `internal/server/store`: the server's database (sessions, audit log, agents, invites, machine tokens; later jobs, metrics) | Go has no database engine. The prompt asks for SQLite without cgo (4.1); this is SQLite translated to Go, so the programs stay static (`CGO_ENABLED=0`) and build for all four platforms without a C compiler. Server only | BSD-3-Clause; a few files under MIT, Apache-2.0 and MPL-2.0, used unchanged | A2 |
| `golang.org/x/crypto` | `internal/server/auth`: argon2id and bcrypt for the login password (5.2) | the standard library has neither; this module is maintained by the Go team. Server only | BSD-3-Clause | A2 |
| `filippo.io/age` | `internal/server/secrets`: creating and reading age keys (6.8, D-152). sops does the encrypting | the standard library has ML-KEM, but not the format of age keys, and a wrong key would lock the user out of the passwords. From the author of age. Brings `filippo.io/hpke` (BSD-3-Clause), the key exchange of its post-quantum keys. Server only (M-SUP-04) | BSD-3-Clause | B3 |
| `golang.org/x/sys` | `internal/server/secrets`: `memfd_create`, so that the private key reaches sops without a disk (D-154); was there before through `golang.org/x/term` | `syscall` is frozen and does not have this call; from the Go team | BSD-3-Clause | B3 |
| `golang.org/x/term` | `rosdock-server password-hash`: reads the password without showing it on the terminal; `rosdock-server totp-secret`: draws the QR code only on a terminal | the standard library cannot switch off the echo of a terminal; from the Go team. Server only | BSD-3-Clause | A2 |
| `golang.org/x/net` | `internal/server/dnscheck`: only its package `dns/dnsmessage`, to build DNS questions and read the answers of the DNS check (D-162) | the standard library resolves names, but cannot ask a chosen DNS server for one type and does not show where a CNAME leads; from the Go team, and the standard library uses the same code itself. Server only | BSD-3-Clause | I2 |
| `rsc.io/qr` | `rosdock-server totp-secret`: the `otpauth://` address as a QR code in the terminal, to scan with the authenticator app | the standard library has no QR encoder, and one of our own would be several hundred lines of error correction and masks to test. By Russ Cox of the Go team, no dependencies of its own; the QR standard does not change, so its last release (2018) is no concern. Server only | BSD-3-Clause | after A4.1 |

### Only in tests

These modules are in `go.mod` but linked into no program, so they are not in `THIRD_PARTY_LICENSES`.

| Module | Used for | Why not the standard library | Licence | Since |
|---|---|---|---|---|
| `github.com/santhosh-tekuri/jsonschema/v6` | `internal/server/export`: checks every export of the tests against `docs/export.schema.json` (6.17, D-140) | Go cannot check JSON Schema. The library implements draft 2020-12 completely and has no dependencies besides `golang.org/x/text`. Only in this test | Apache-2.0 | A5 |
| `golang.org/x/text` | brought by `jsonschema` (Unicode in formats) | from the Go team | BSD-3-Clause | A5 |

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

## npm packages of the UI

The UI is built with Vite and embedded into `rosdock-server` (prompt 4.2, package `web`). `web/package-lock.json` fixes every version with its checksum; `npm ci` installs exactly that and runs no install scripts (`web/.npmrc`, threat model M-SUP-02). CI checks the registry signatures (`npm audit signatures`), known vulnerabilities (`npm audit`: none at all in the packages of the UI, none from "moderate" up in the tools) and the licences (`web/scripts/licenses.mjs check`): every package that can reach the UI needs one of the licences above; `go test ./tools/thirdparty` checks the same. "Can reach the UI" means: reachable from the `dependencies` in `web/package.json` over dependencies, optional dependencies and peer dependencies that are not optional. That is more than the bundle holds, never less. They are listed in `THIRD_PARTY_LICENSES`, and the server image carries their licence texts under `/usr/share/licenses/rosdock/web/`.

### In the UI

| Package | Used for | Why | Licence | Since |
|---|---|---|---|---|
| `vue` | the UI | prompt 4.2 sets Vue 3 | MIT | A2 |
| `vue-router` | pages, deep links, the way to the sign-in page and back | prompt 4.2 asks for a router. Version 5, the current one (decided by the owner): it also contains a build plugin for routes from file names, which rosdock does not use; its dependencies are listed below and are not in the UI | MIT | A2 |
| `vue-i18n` | texts in every language, switching the language | prompt 8 sets `vue-i18n` | MIT | A2 |
| `intl-messageformat` | reads the texts as ICU MessageFormat: plural forms of each language (`{count, plural, one {# entry} other {# entries}}`), numbers through `Intl` | prompt 8 asks for plural forms in ICU syntax; `vue-i18n` has its own syntax with `\|`. This is the ICU implementation of FormatJS, used by many projects; it needs no `eval`, which the CSP forbids. Tags in texts stay text | BSD-3-Clause | A2 |
| `marked` | reads the Markdown of the tasks into tokens; the UI builds Vue elements from them itself (D-160) | the text of a task is Markdown (D-105). Only its lexer is used, never its HTML output, so no HTML string and no `v-html` (5.10). It has no dependencies of its own. `markdown-it` was out: it brings `argparse` under PSF-2.0, which is not on the list above | MIT | A6 |
| `uplot` | draws the charts over time of the metrics (D-174, `UiTimeChart`) | 6.22 asks for a small chart library without further dependencies and names uPlot. It has no dependencies, about 50 KB minified, draws on a canvas and stays fast with a week of values per minute. It needs no `eval` and writes no HTML string, only `element.style`, which the CSP allows. Its stylesheet is not used: colours, fonts and spacing come from the design system (D-106, D-107), the few rules its DOM needs are in `web/src/design/charts.css`. Legend, tooltip and table are our own components. The small lines of the host list (`UiSparkline`) and the states (`UiStateChart`) are our own SVG | MIT | M1 |
| `@fontsource-variable/inter`, `@fontsource-variable/space-grotesk`, `@fontsource/ibm-plex-mono` | the fonts of the UI (D-107): Inter for text, Space Grotesk for headings and large numbers, IBM Plex Mono for technical values. Only the woff2 files of the Latin characters are used, about 100 KB together | not a library but font files. Loading them from another server is forbidden by the CSP (5.10); the packages give fixed versions that Renovate keeps current, with the licence text. No code | OFL-1.1, allowed for fonts (4.3) | G1 |

No store library: prompt 4.2 asks for one "only where needed", and two reactive objects (`session.ts`, `events.ts`) are enough so far.

### Pulled in by these

| Package | Purpose | Licence |
|---|---|---|
| `@vue/runtime-dom`, `@vue/runtime-core`, `@vue/reactivity`, `@vue/shared` | the parts of Vue the UI runs | MIT |
| `@vue/compiler-*`, `@vue/server-renderer`, `@babel/*`, `estree-walker`, `magic-string`, `@jridgewell/sourcemap-codec`, `postcss`, `nanoid`, `picocolors`, `source-map-js`, `entities`, `csstype` | dependencies of the `vue` package for compiling templates and for server rendering; the build compiles the templates, none of it is in the UI | MIT, BSD-2-Clause, BSD-3-Clause, ISC |
| `@intlify/core-base`, `@intlify/shared`, `@intlify/message-compiler`, `@intlify/devtools-types` | the core of `vue-i18n`; its own message compiler is bundled but not used | MIT |
| `@vue/devtools-api`, `@vue/devtools-kit`, `@vue/devtools-shared`, `birpc`, `hookable`, `perfect-debounce` | hooks of `vue-router` and `vue-i18n` for the browser's Vue devtools, switched off in the build | MIT |
| `unplugin`, `unplugin-utils`, `@vue-macros/common`, `ast-kit`, `ast-walker-scope`, `magic-string-ast`, `acorn`, `chokidar`, `readdirp`, `fdir`, `picomatch`, `tinyglobby`, `mlly`, `pkg-types`, `local-pkg`, `confbox`, `exsolve`, `quansync`, `pathe`, `ufo`, `scule`, `muggle-string`, `nostics`, `webpack-virtual-modules`, `@rolldown/pluginutils`, `@types/estree`, further `@jridgewell/*` | the build plugin of `vue-router` 5 for routes from file names; rosdock does not use it, and none of it is in the UI | MIT |
| `@formatjs/icu-messageformat-parser`, `@formatjs/icu-skeleton-parser`, `@formatjs/fast-memoize` | parser and cache of `intl-messageformat` | MIT |

### Tools (only for building and testing, not in the UI)

`vite` and `@vitejs/plugin-vue` (build), `typescript` and `vue-tsc` (type check), `eslint` with `eslint-plugin-vue`, `typescript-eslint`, `@vue/eslint-config-typescript` and `globals` (lint, including fixed texts, `v-html` and `innerHTML`), `vitest` with `happy-dom` (unit tests), `@playwright/test` (end-to-end tests), `@types/node`. Their dependencies are checked by `npm audit` as well; their licences are listed by `licenses.mjs`, because they are not shipped. TypeScript is 6.0, because `typescript-eslint` does not support 6.1 yet. Left out on purpose: `@intlify/eslint-plugin-vue-i18n` and `@vue/test-utils` brought tools with known vulnerabilities (`glob`, `minimatch`); `vue/no-bare-strings-in-template` of `eslint-plugin-vue` finds fixed texts, and components are mounted with `createApp` in the tests.

## npm packages of the documentation website

The documentation website in `docs/` (D-170) is built with Astro and goes into no image; it has its own `docs/package.json` with `docs/package-lock.json` and installs without install scripts like the UI (`docs/.npmrc`). The CI checks signatures and vulnerabilities as for the UI in the job `seite`, and the licences with `docs/scripts/licenses.mjs`. Because everything here is a build tool and only parts of it end up in the built site, the script checks every package in the lock file, not only the reachable ones. Allowed on top of the licences above: OFL-1.1 for the fonts, BlueOak-1.0.0 (like MIT, its only condition is a notice) and CC0-1.0 (public domain, no condition at all), and LGPL-3.0-or-later only for libvips from `@img/sharp-*`, as long as it stays an optional dependency. The packages are not in `THIRD_PARTY_LICENSES`, because they are in no image.

| Package | For | Why | Licence |
|---|---|---|---|
| `astro` | builds static HTML pages from Markdown | the framework Starlight builds on; the site needs no server and no JavaScript to be read | MIT |
| `@astrojs/starlight` | sidebar, search (Pagefind, in the browser without another server), languages, notes | a ready documentation template with English and German and accessibility built in; an own layout would need a lot of care | MIT |
| `starlight-llms-txt` | writes `llms.txt` as a table of contents for AI tools, with `llms-full.txt`, `llms-small.txt` and one file per area of the sidebar | so a language model can load only the area a question needs | MIT |
| `@fontsource-variable/inter`, `@fontsource-variable/space-grotesk`, `@fontsource/ibm-plex-mono` | the same fonts as the UI (D-107), Latin characters only | as for the UI | OFL-1.1 |

`astro` brings `sharp` with libvips as an optional dependency; npm installs it, the site never calls it (`passthroughImageService` in `docs/astro.config.mjs`). The LGPL binds only who passes libvips on; `docs/scripts/check-dist.mjs` checks that nothing of it ends up in `docs/dist/`. `css-what` and `css-select` (through `svgo`) are raised in `docs/package.json` to the versions with fixed vulnerabilities (`overrides`); the entry can go once `svgo` requires `css-what` 8.1 or later.
