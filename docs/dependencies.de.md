# Abhängigkeiten

*English: [dependencies.md](dependencies.md)*

Jede Abhängigkeit braucht einen Grund (Auftrag 4.3): wofür, warum die Standardbibliothek von Go nicht reicht, und ihre Lizenz. Bibliotheken dürfen nur Lizenzen haben, die mit MIT vereinbar sind und rosdock nicht unter eine andere Lizenz zwingen: MIT, BSD-2-Clause, BSD-3-Clause, Apache-2.0, ISC, 0BSD, Unlicense, MPL-2.0 (nur unveränderte Dateien). Die CI prüft das mit `go-licenses`. Programme in den Images werden nur aufgerufen, nie eingebunden; dort sind auch Copyleft-Lizenzen erlaubt.

Die vollständige, erzeugte Liste mit Versionen ist `THIRD_PARTY_LICENSES` (im Repo und in jedem Image).

## Go-Bibliotheken

| Modul | Wofür | Warum nicht die Standardbibliothek | Lizenz | Seit |
|---|---|---|---|---|
| `go.yaml.in/yaml/v4` | `internal/yamlx`: YAML lesen (Compose-Dateien, `_rosdock.yml`) mit Grenzen | Go hat keinen YAML-Parser. Es ist die Bibliothek, die `compose-go` nutzt, also liest rosdock YAML genau wie Compose; eine YAML-Bibliothek statt zwei | Apache-2.0 (mit Teilen unter MIT) | A1 |
| `github.com/moby/moby/client` | `internal/dockerapi`: Docker-API (jetzt Ping; Lesen und Bedienen ab A4) | der Auftrag verlangt den offiziellen Client (4.1); allein die API-Typen sind Tausende Zeilen | Apache-2.0 | A1 |
| `modernc.org/sqlite` | `internal/server/store`: die Datenbank des Servers (Sitzungen, Protokoll; später Agenten, Jobs, Metriken) | Go hat keine Datenbank. Der Auftrag verlangt SQLite ohne cgo (4.1); das hier ist SQLite nach Go übersetzt, die Programme bleiben statisch (`CGO_ENABLED=0`) und lassen sich ohne C-Compiler für alle vier Plattformen bauen. Nur im Server | BSD-3-Clause; einige Dateien unter MIT, Apache-2.0 und MPL-2.0, unverändert genutzt | A2 |
| `golang.org/x/crypto` | `internal/server/auth`: argon2id und bcrypt für das Anmelde-Passwort (5.2) | die Standardbibliothek hat beides nicht; das Modul pflegt das Go-Team. Nur im Server | BSD-3-Clause | A2 |
| `golang.org/x/term` | `rosdock-server password-hash`: liest das Passwort, ohne es im Terminal zu zeigen | die Standardbibliothek kann das Echo eines Terminals nicht abschalten; vom Go-Team. Nur im Server | BSD-3-Clause | A2 |

### Vom Docker-Client mitgebracht

Diese Module nutzt rosdocks eigener Code nicht. Sie kommen mit `github.com/moby/moby/client` und lassen sich nicht weglassen, ohne auf den offiziellen Client zu verzichten.

| Modul | Zweck im Docker-Client | Lizenz |
|---|---|---|
| `github.com/moby/moby/api` | API-Typen | Apache-2.0 |
| `github.com/containerd/errdefs`, `github.com/containerd/errdefs/pkg` | Fehlerklassen | Apache-2.0 |
| `github.com/distribution/reference` | Image-Referenzen | Apache-2.0 |
| `github.com/docker/go-connections` | Socket-Hilfen | Apache-2.0 |
| `github.com/docker/go-units` | Größen und Dauern | Apache-2.0 |
| `github.com/moby/docker-image-spec`, `github.com/opencontainers/image-spec`, `github.com/opencontainers/go-digest` | Typen der Image-Spezifikation und Digests | Apache-2.0 |
| `go.opentelemetry.io/otel`, `/otel/trace`, `/otel/metric`, `/otel/log`, `go.opentelemetry.io/auto/sdk`, `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp` | Tracing-Haken um jede Anfrage. rosdock registriert keinen Exporter, also wird nichts aufgezeichnet oder gesendet (keine Telemetrie, Auftrag 5.12) | Apache-2.0, Teile BSD-3-Clause |
| `github.com/go-logr/logr`, `github.com/go-logr/stdr` | Log-Schnittstelle von OpenTelemetry | Apache-2.0 |
| `github.com/felixge/httpsnoop` | von `otelhttp` genutzt | MIT |
| `github.com/cespare/xxhash/v2` | Hashing in OpenTelemetry | MIT |

### Von SQLite und x/term mitgebracht

Diese Module kommen mit `modernc.org/sqlite` (und `golang.org/x/sys` auch mit `golang.org/x/term`) und werden nur in den Server gelinkt.

| Modul | Zweck in SQLite | Lizenz |
|---|---|---|
| `modernc.org/libc`, `modernc.org/mathutil`, `modernc.org/memory` | die C-Bibliothek und Speicherverwaltung, gegen die SQLite übersetzt wurde | BSD-3-Clause |
| `github.com/dustin/go-humanize` | Formatieren von Größen in der C-Bibliotheksschicht | MIT |
| `github.com/google/uuid` | Namen temporärer Dateien | BSD-3-Clause |
| `github.com/remyoudompheng/bigfft` | Multiplikation großer Zahlen für `mathutil` | BSD-3-Clause |
| `golang.org/x/sys` | Systemaufrufe der C-Bibliotheksschicht und von `golang.org/x/term` | BSD-3-Clause |
