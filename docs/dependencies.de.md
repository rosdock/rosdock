# Abhängigkeiten

*English: [dependencies.md](dependencies.md)*

Jede Abhängigkeit braucht einen Grund (Auftrag 4.3): wofür, warum die Standardbibliothek von Go nicht reicht, und ihre Lizenz. Bibliotheken dürfen nur Lizenzen haben, die mit MIT vereinbar sind und rosdock nicht unter eine andere Lizenz zwingen: MIT, BSD-2-Clause, BSD-3-Clause, Apache-2.0, ISC, 0BSD, Unlicense, MPL-2.0 (nur unveränderte Dateien). Die CI prüft das mit `go-licenses`. Programme in den Images werden nur aufgerufen, nie eingebunden; dort sind auch Copyleft-Lizenzen erlaubt.

Die vollständige, erzeugte Liste mit Versionen ist `THIRD_PARTY_LICENSES` (im Repo und in jedem Image).

## Go-Bibliotheken

| Modul | Wofür | Warum nicht die Standardbibliothek | Lizenz | Seit |
|---|---|---|---|---|
| `go.yaml.in/yaml/v4` | `internal/yamlx`: YAML lesen (Compose-Dateien, `_rosdock.yml`) mit Grenzen | Go hat keinen YAML-Parser. Es ist die Bibliothek, die `compose-go` nutzt, also liest rosdock YAML genau wie Compose; eine YAML-Bibliothek statt zwei | Apache-2.0 (mit Teilen unter MIT) | A1 |
| `github.com/moby/moby/client` | `internal/dockerapi`: Docker-API (jetzt Ping; Lesen und Bedienen ab A4) | der Auftrag verlangt den offiziellen Client (4.1); allein die API-Typen sind Tausende Zeilen | Apache-2.0 | A1 |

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
