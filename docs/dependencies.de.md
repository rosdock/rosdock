# Abhängigkeiten

*English: [dependencies.md](dependencies.md)*

Jede Abhängigkeit braucht einen Grund (Auftrag 4.3): wofür, warum die Standardbibliothek von Go nicht reicht, und ihre Lizenz. Bibliotheken dürfen nur Lizenzen haben, die mit MIT vereinbar sind und rosdock nicht unter eine andere Lizenz zwingen: MIT, BSD-2-Clause, BSD-3-Clause, Apache-2.0, ISC, 0BSD, Unlicense, MPL-2.0 (nur unveränderte Dateien). Die CI prüft das mit `go-licenses` für Go und mit `web/scripts/licenses.mjs` für npm. Programme in den Images werden nur aufgerufen, nie eingebunden; dort sind auch Copyleft-Lizenzen erlaubt.

Die vollständige, erzeugte Liste mit Versionen ist `THIRD_PARTY_LICENSES` (im Repo und in jedem Image).

## Go-Bibliotheken

| Modul | Wofür | Warum nicht die Standardbibliothek | Lizenz | Seit |
|---|---|---|---|---|
| `go.yaml.in/yaml/v4` | `internal/yamlx`: YAML lesen (Compose-Dateien, `_rosdock.yml`) mit Grenzen; `internal/server/rosdockyml`: `_rosdock.yml` ändern, mit Kommentaren (A3); seit B1 auch im Agent, für die Dateien, die eine Compose-Datei nennt (`internal/stackfiles`, D-150) | Go hat keinen YAML-Parser. Es ist die Bibliothek, die `compose-go` nutzt, also liest rosdock YAML genau wie Compose; eine YAML-Bibliothek statt zwei | Apache-2.0 (mit Teilen unter MIT) | A1 |
| `github.com/moby/moby/client` | `internal/dockerapi`: Docker-API (jetzt Ping; Lesen und Bedienen ab A4) | der Auftrag verlangt den offiziellen Client (4.1); allein die API-Typen sind Tausende Zeilen | Apache-2.0 | A1 |
| `modernc.org/sqlite` | `internal/server/store`: die Datenbank des Servers (Sitzungen, Protokoll, Agenten, Einladungen, Maschinen-Tokens; später Jobs, Metriken) | Go hat keine Datenbank. Der Auftrag verlangt SQLite ohne cgo (4.1); das hier ist SQLite nach Go übersetzt, die Programme bleiben statisch (`CGO_ENABLED=0`) und lassen sich ohne C-Compiler für alle vier Plattformen bauen. Nur im Server | BSD-3-Clause; einige Dateien unter MIT, Apache-2.0 und MPL-2.0, unverändert genutzt | A2 |
| `golang.org/x/crypto` | `internal/server/auth`: argon2id und bcrypt für das Anmelde-Passwort (5.2) | die Standardbibliothek hat beides nicht; das Modul pflegt das Go-Team. Nur im Server | BSD-3-Clause | A2 |
| `filippo.io/age` | `internal/server/secrets`: age-Schlüssel erzeugen und lesen (6.8, D-152). Verschlüsseln tut sops | die Standardbibliothek hat ML-KEM, aber nicht das Format der age-Schlüssel, und ein falscher Schlüssel sperrte den Benutzer von den Passwörtern aus. Vom Autor von age. Bringt `filippo.io/hpke` (BSD-3-Clause) mit, den Schlüsselaustausch seiner Post-Quanten-Schlüssel. Nur im Server (M-SUP-04) | BSD-3-Clause | B3 |
| `golang.org/x/sys` | `internal/server/secrets`: `memfd_create`, damit der private Schlüssel ohne Platte zu sops kommt (D-154); war über `golang.org/x/term` schon dabei | `syscall` ist eingefroren und hat diesen Aufruf nicht; vom Go-Team | BSD-3-Clause | B3 |
| `golang.org/x/term` | `rosdock-server password-hash`: liest das Passwort, ohne es im Terminal zu zeigen; `rosdock-server totp-secret`: zeichnet den QR-Code nur in einem Terminal | die Standardbibliothek kann das Echo eines Terminals nicht abschalten; vom Go-Team. Nur im Server | BSD-3-Clause | A2 |
| `golang.org/x/net` | `internal/server/dnscheck`: nur sein Paket `dns/dnsmessage`, um DNS-Fragen zu bauen und die Antworten der DNS-Prüfung zu lesen (D-162) | die Standardbibliothek löst Namen auf, kann aber keinen gewählten DNS-Server nach einer Art fragen und zeigt nicht, wohin ein CNAME führt; vom Go-Team, und die Standardbibliothek nutzt denselben Code selbst. Nur im Server | BSD-3-Clause | I2 |
| `rsc.io/qr` | `rosdock-server totp-secret`: die `otpauth://`-Adresse als QR-Code im Terminal, zum Scannen mit der Authenticator-App | die Standardbibliothek hat keinen QR-Encoder, und ein eigener wären einige hundert Zeilen Fehlerkorrektur und Masken, die man selbst testen müsste. Von Russ Cox aus dem Go-Team, ohne eigene Abhängigkeiten; der QR-Standard ändert sich nicht, deshalb ist das letzte Release (2018) kein Problem. Nur im Server | BSD-3-Clause | nach A4.1 |

### Nur in Tests

Diese Module stehen in `go.mod`, werden aber in kein Programm gelinkt und stehen deshalb nicht in `THIRD_PARTY_LICENSES`.

| Modul | Wofür | Warum nicht die Standardbibliothek | Lizenz | Seit |
|---|---|---|---|---|
| `github.com/santhosh-tekuri/jsonschema/v6` | `internal/server/export`: prüft jeden Export der Tests gegen `docs/export.schema.json` (6.17, D-140) | Go kann kein JSON Schema prüfen. Die Bibliothek setzt Draft 2020-12 vollständig um und hat außer `golang.org/x/text` keine Abhängigkeiten. Nur in diesem Test | Apache-2.0 | A5 |
| `golang.org/x/text` | von `jsonschema` mitgebracht (Unicode bei Formaten) | vom Go-Team | BSD-3-Clause | A5 |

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

## npm-Pakete der Oberfläche

Die Oberfläche wird mit Vite gebaut und in `rosdock-server` eingebettet (Auftrag 4.2, Paket `web`). `web/package-lock.json` legt jede Version mit Prüfsumme fest; `npm ci` installiert genau das und führt keine Install-Skripte aus (`web/.npmrc`, Bedrohungsmodell M-SUP-02). Die CI prüft die Signaturen der Registry (`npm audit signatures`), bekannte Lücken (`npm audit`: in den Paketen der Oberfläche gar keine, in den Werkzeugen keine ab „moderate“) und die Lizenzen (`web/scripts/licenses.mjs check`): Jedes Paket, das in die Oberfläche gelangen kann, braucht eine der Lizenzen oben; `go test ./tools/thirdparty` prüft dasselbe. „Kann in die Oberfläche gelangen“ heißt: erreichbar von den `dependencies` in `web/package.json` über Abhängigkeiten, optionale Abhängigkeiten und Peer-Abhängigkeiten, die nicht optional sind. Das ist mehr, als das Bundle enthält, nie weniger. Sie stehen in `THIRD_PARTY_LICENSES`, und das Server-Image enthält ihre Lizenztexte unter `/usr/share/licenses/rosdock/web/`.

### In der Oberfläche

| Paket | Wofür | Warum | Lizenz | Seit |
|---|---|---|---|---|
| `vue` | die Oberfläche | der Auftrag legt Vue 3 fest (4.2) | MIT | A2 |
| `vue-router` | Seiten, Deep-Links, der Weg zur Anmeldung und zurück | der Auftrag verlangt einen Router (4.2). Version 5, die aktuelle (Entscheidung des Eigentümers): Sie enthält auch ein Build-Plugin für Routen aus Dateinamen, das rosdock nicht nutzt; dessen Abhängigkeiten stehen unten und sind nicht in der Oberfläche | MIT | A2 |
| `vue-i18n` | Texte in jeder Sprache, Sprachwechsel | der Auftrag legt `vue-i18n` fest (8) | MIT | A2 |
| `intl-messageformat` | liest die Texte als ICU MessageFormat: Pluralformen jeder Sprache (`{count, plural, one {# Eintrag} other {# Einträge}}`), Zahlen über `Intl` | der Auftrag verlangt Pluralformen in ICU-Syntax (8); `vue-i18n` hat eine eigene Syntax mit `\|`. Das ist die ICU-Umsetzung von FormatJS, von vielen Projekten genutzt; sie braucht kein `eval`, das die CSP verbietet. Tags in Texten bleiben Text | BSD-3-Clause | A2 |
| `marked` | zerlegt das Markdown der Aufgaben in Tokens; die Oberfläche baut daraus selbst Vue-Elemente (D-160) | der Text einer Aufgabe ist Markdown (D-105). Genutzt wird nur der Lexer, nie die HTML-Ausgabe, also kein HTML-String und kein `v-html` (5.10). Er hat keine eigenen Abhängigkeiten. `markdown-it` schied aus: Es bringt `argparse` unter PSF-2.0 mit, das nicht auf der Liste oben steht | MIT | A6 |
| `uplot` | zeichnet die Diagramme der Metriken über die Zeit (D-174, `UiTimeChart`) | 6.22 verlangt eine kleine Diagramm-Bibliothek ohne weitere Abhängigkeiten und nennt uPlot. Es hat keine Abhängigkeiten, etwa 50 KB verkleinert, zeichnet auf ein Canvas und bleibt schnell mit einer Woche Werte je Minute. Es braucht kein `eval` und schreibt keinen HTML-String, nur `element.style`, was die CSP erlaubt. Sein Stylesheet wird nicht genutzt: Farben, Schrift und Abstände kommen aus dem Designsystem (D-106, D-107), die wenigen Regeln, die sein DOM braucht, stehen in `web/src/design/charts.css`. Legende, Tooltip und Tabelle sind eigene Bausteine. Die kleinen Linien der Host-Liste (`UiSparkline`) und die Zustände (`UiStateChart`) sind eigenes SVG | MIT | M1 |
| `@fontsource-variable/inter`, `@fontsource-variable/space-grotesk`, `@fontsource/ibm-plex-mono` | die Schriften der Oberfläche (D-107): Inter für Text, Space Grotesk für Überschriften und große Zahlen, IBM Plex Mono für technische Werte. Genutzt werden nur die woff2-Dateien des lateinischen Zeichensatzes, zusammen rund 100 KB | keine Bibliothek, sondern Schriftdateien. Von einem fremden Server laden verbietet die CSP (5.10); die Pakete liefern feste Versionen, die Renovate aktuell hält, samt Lizenztext. Kein Code | OFL-1.1, für Schriften erlaubt (4.3) | G1 |

Keine Store-Bibliothek: Der Auftrag will einen Store „nur wo nötig“ (4.2), und bisher reichen zwei reaktive Objekte (`session.ts`, `events.ts`).

### Von diesen mitgebracht

| Paket | Zweck | Lizenz |
|---|---|---|
| `@vue/runtime-dom`, `@vue/runtime-core`, `@vue/reactivity`, `@vue/shared` | die Teile von Vue, die in der Oberfläche laufen | MIT |
| `@vue/compiler-*`, `@vue/server-renderer`, `@babel/*`, `estree-walker`, `magic-string`, `@jridgewell/sourcemap-codec`, `postcss`, `nanoid`, `picocolors`, `source-map-js`, `entities`, `csstype` | Abhängigkeiten des Pakets `vue` zum Übersetzen von Templates und für Server-Rendering; die Templates übersetzt der Build, nichts davon ist in der Oberfläche | MIT, BSD-2-Clause, BSD-3-Clause, ISC |
| `@intlify/core-base`, `@intlify/shared`, `@intlify/message-compiler`, `@intlify/devtools-types` | der Kern von `vue-i18n`; sein eigener Text-Compiler wird mitgebündelt, aber nicht benutzt | MIT |
| `@vue/devtools-api`, `@vue/devtools-kit`, `@vue/devtools-shared`, `birpc`, `hookable`, `perfect-debounce` | Anschlüsse von `vue-router` und `vue-i18n` für die Vue-Devtools des Browsers, im Build abgeschaltet | MIT |
| `unplugin`, `unplugin-utils`, `@vue-macros/common`, `ast-kit`, `ast-walker-scope`, `magic-string-ast`, `acorn`, `chokidar`, `readdirp`, `fdir`, `picomatch`, `tinyglobby`, `mlly`, `pkg-types`, `local-pkg`, `confbox`, `exsolve`, `quansync`, `pathe`, `ufo`, `scule`, `muggle-string`, `nostics`, `webpack-virtual-modules`, `@rolldown/pluginutils`, `@types/estree`, weitere `@jridgewell/*` | das Build-Plugin von `vue-router` 5 für Routen aus Dateinamen; rosdock nutzt es nicht, und nichts davon ist in der Oberfläche | MIT |
| `@formatjs/icu-messageformat-parser`, `@formatjs/icu-skeleton-parser`, `@formatjs/fast-memoize` | Parser und Zwischenspeicher von `intl-messageformat` | MIT |

### Werkzeuge (nur zum Bauen und Testen, nicht in der Oberfläche)

`vite` und `@vitejs/plugin-vue` (Build), `typescript` und `vue-tsc` (Typprüfung), `eslint` mit `eslint-plugin-vue`, `typescript-eslint`, `@vue/eslint-config-typescript` und `globals` (Lint, auch für feste Texte, `v-html` und `innerHTML`), `vitest` mit `happy-dom` (Unit-Tests), `@playwright/test` (Ende-zu-Ende-Tests), `@types/node`. Ihre Abhängigkeiten prüft `npm audit` ebenfalls; ihre Lizenzen listet `licenses.mjs` nur auf, weil sie nicht ausgeliefert werden. TypeScript ist 6.0, weil `typescript-eslint` 6.1 noch nicht unterstützt. Bewusst weggelassen: `@intlify/eslint-plugin-vue-i18n` und `@vue/test-utils` brachten Werkzeuge mit bekannten Lücken mit (`glob`, `minimatch`); feste Texte findet `vue/no-bare-strings-in-template` aus `eslint-plugin-vue`, und die Tests binden Komponenten mit `createApp` ein.

## npm-Pakete der Doku-Seite

Die Doku-Seite in `docs/` (D-170) wird mit Astro gebaut und kommt in kein Image; sie hat ein eigenes `docs/package.json` mit `docs/package-lock.json` und installiert wie die Oberfläche ohne Install-Skripte (`docs/.npmrc`). Die CI prüft im Job `seite` Signaturen und Lücken wie bei der Oberfläche und die Lizenzen mit `docs/scripts/licenses.mjs`. Weil alles hier ein Werkzeug zum Bauen ist und nur Teile davon in der gebauten Seite landen, prüft das Skript jedes Paket im Lockfile, nicht nur die erreichbaren. Zu den Lizenzen oben sind erlaubt: OFL-1.1 für die Schriften, BlueOak-1.0.0 (wie MIT, einzige Bedingung ist ein Hinweis) und CC0-1.0 (gemeinfrei, ganz ohne Bedingung) und LGPL-3.0-or-later nur für libvips aus `@img/sharp-*`, solange es eine optionale Abhängigkeit bleibt. Die Pakete stehen nicht in `THIRD_PARTY_LICENSES`, weil sie in keinem Image sind.

| Paket | Wofür | Warum | Lizenz |
|---|---|---|---|
| `astro` | baut aus Markdown statische HTML-Seiten | das Gerüst, auf dem Starlight aufsetzt; die Seite braucht keinen Server und kein JavaScript zum Lesen | MIT |
| `@astrojs/starlight` | Seitenleiste, Suche (Pagefind, im Browser ohne fremden Server), Sprachen, Hinweiskästen | eine fertige Doku-Vorlage, die Englisch und Deutsch und Barrierefreiheit mitbringt; ein eigenes Layout wäre viel Pflege | MIT |
| `starlight-llms-txt` | erzeugt `llms.txt` als Inhaltsverzeichnis für KI-Werkzeuge, dazu `llms-full.txt`, `llms-small.txt` und je Bereich der Seitenleiste eine Datei | so kann ein Sprachmodell nur den Bereich laden, den eine Frage braucht | MIT |
| `@fontsource-variable/inter`, `@fontsource-variable/space-grotesk`, `@fontsource/ibm-plex-mono` | dieselben Schriften wie die Oberfläche (D-107), nur der lateinische Zeichensatz | wie bei der Oberfläche | OFL-1.1 |

`sharp` mit libvips bringt `astro` als optionale Abhängigkeit mit; npm installiert es, die Seite ruft es nie auf (`passthroughImageService` in `docs/astro.config.mjs`). Die LGPL verpflichtet nur, wer libvips weitergibt; `docs/scripts/check-dist.mjs` prüft, dass nichts davon in `docs/dist/` landet. `css-what` und `css-select` (über `svgo`) sind in `docs/package.json` auf die Versionen mit behobenen Lücken gehoben (`overrides`); die Zeile kann weg, sobald `svgo` `css-what` 8.1 oder neuer verlangt.
