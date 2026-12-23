# rosdock

*English: [README.md](README.md)*

rosdock verwaltet Docker-Compose-Stacks auf vielen Hosts aus einem Git-Repo: ein Server mit der Oberfläche und auf jedem Docker-Host ein kleiner Agent, der sich selbst mit dem Server verbindet.

**Stand: im Bau.** Dies ist der Neubau in Go, Bauabschnitt B1: Der Server hat seine Oberfläche (Englisch und Deutsch, als App installierbar) mit Anmeldung, Protokoll und Einstellungen, sein Repo mit freiwilligem Git-Remote und Maschinen-Tokens für Ansible und Überwachung. Agenten werden in der Oberfläche, auf der Kommandozeile des Servers oder über die API eingeladen, melden sich mit eigenem Schlüssel an und halten einen Long-Poll zum Server; der Server zeigt, ob jeder erreichbar ist. Jeder Agent und der eigene Host des Servers melden alles, was Docker über ihre Container, Volumes, Images und Netze sagt, mit verdeckten Geheimnissen; ein Klick deckt einen verdeckten Wert auf. Die Host-Seiten zeigen das mit dem Verlauf der Starts und Stopps, in der Zeitzone des Browsers, des Servers oder des Hosts, und zeichnen die Netze eines Hosts als Netzplan mit IP-Plan. Jeder Host listet seine Reverse Proxys und Routen mit dem, von wo sie erreichbar sind und was sie schützt; eine aus dem Internet offene Route fällt rot auf, und der Netzplan zeigt das Internet als Wolke. Wie die Hosts mit dem Internet verbunden sind, wird in der Oberfläche eingestellt. Die Startseite ordnet die Hosts nach Standorten; Maschinen fassen die Hosts zusammen, die auf ihnen laufen; Strg+K durchsucht alles. Funde zeigen, was auf jedem Host einen Blick braucht, etwa einen Port am Reverse Proxy vorbei oder ein Netz in einem verbotenen Bereich, jeweils mit dem, was zu tun ist; ein gewollter Fund wird mit Grund ausgeblendet ([docs/findings.de.md](docs/findings.de.md)). Der Server fragt die Registries, für welche Container es ein neueres Image oder eine höhere Version gibt, und zeigt für jeden Stack den Befehl zum Aktualisieren ([docs/updates.de.md](docs/updates.de.md)). Der Netzplan eines oder vieler Hosts lässt sich als SVG, PNG oder JSON exportieren, auf Wunsch anonymisiert, um ihn jemandem zu zeigen ([docs/export.de.md](docs/export.de.md)). Eine kurze Aufgabenliste hält fest, was noch zu tun ist, je Aufgabe eine Markdown-Datei im Repository, mit Schritten zum Abhaken und einem Knopf an jedem Fund ([docs/tasks.de.md](docs/tasks.de.md)). Stacks eines Hosts lassen sich ins Repository übernehmen, `.env`-Dateien nur verschlüsselt und der Rest vorher auf Passwörter geprüft ([docs/repository.de.md](docs/repository.de.md)). Bearbeiten und Ausrollen von Stacks kommt in den nächsten Bauabschnitten. Der Plan steht in [docs/architecture.de.md](docs/architecture.de.md), das Bedrohungsmodell in [docs/security/threat-model.de.md](docs/security/threat-model.de.md).

## Lizenz

rosdock steht unter der [MIT-Lizenz](LICENSE). Bibliotheken und Programme anderer stehen mit Version und Lizenz in [THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES); jedes Image enthält ihre Lizenztexte unter `/usr/share/licenses/`. Warum jede Abhängigkeit da ist: [docs/dependencies.de.md](docs/dependencies.de.md).

## Images

| Image | enthält | Größe (amd64) |
|---|---|---|
| `rosdock-server` | `rosdock-server` mit der Oberfläche, Docker-CLI mit Compose und buildx, git, sops, gitleaks | 340 MB |
| `rosdock-agent` | `rosdock-agent`, Docker-CLI mit Compose und buildx | 199 MB |

Die Größe ist die, die `docker image inspect` mit dem Image-Speicher von containerd nennt: die entpackten Dateien und dazu die gepackten Schichten, die containerd auch aufbewahrt (beim Agent etwa 147 MB und 52 MB). Den Großteil machen die Programme aus, die rosdock aufruft, entpackt: Docker-CLI 35 MB, Compose 34 MB, buildx 68 MB (damit Compose mit BuildKit baut), sops 51 MB, gitleaks etwa 20 MB, git mit seinen Bibliotheken 18 MB; `rosdock-server` selbst hat mit Oberfläche, SQLite und den Zeitzonen-Daten 16 MB. Die CI schlägt fehl, wenn ein Image über 350 MB (Server) oder 210 MB (Agent) wächst; die CI auf GitHub, die nur die entpackten Dateien zählt, schon über 260 MB (Server) oder 210 MB (Agent). Beide Images werden `FROM scratch` gebaut und enthalten keine Shell. Plattformen: `linux/amd64`, `linux/arm64`, `linux/arm/v7`, `linux/arm/v6`.

Die Images liegen in der Registry von GitHub und werden dort aus diesem Repo gebaut und signiert (Architektur D-136). Tags: `X.Y.Z` (eine Version, fest), `X.Y` (die neueste Korrektur einer Version), `latest` (die neueste Version) und `dev` (der neueste veröffentlichte Entwicklungsstand). Ein Versions-Image wird aus dem Git-Tag `vX.Y.Z` gebaut, `dev` aus dem Branch `main`; die Prüfung der Signatur unten lässt genau diese beiden zu. Die erste Version ist `0.1.0`, eine Vorschau: Sie zeigt, was auf den Docker-Hosts läuft, verwaltet aber noch keine Stacks. Mit `0.1` kommen ihre Korrekturen.

```
ghcr.io/rosdock/rosdock-server:0.1
ghcr.io/rosdock/rosdock-agent:0.1
```

Sie sind mit cosign ohne Schlüssel signiert: Die Signatur nennt den Workflow dieses Repos, der das Image gebaut hat, und jedes Image hat einen SLSA-Herkunftsnachweis, der den Commit nennt. Prüf die Signatur vor dem ersten Start, mit cosign 3 oder neuer:

```
cosign verify ghcr.io/rosdock/rosdock-server:0.1 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github\.com/rosdock/rosdock/\.github/workflows/images\.yml@refs/(heads/main|tags/v[0-9]+\.[0-9]+\.[0-9]+)$'
```

Ebenso für `rosdock-agent`. Den Herkunftsnachweis prüft `gh attestation verify oci://ghcr.io/rosdock/rosdock-server:0.1 --owner rosdock`.

`:0.1` wandert mit jeder Korrektur von 0.1 mit, `:latest` mit jeder neuen Version und `:dev` mit jeder Veröffentlichung; ein späteres `docker compose pull` holt also ein neueres Image als das geprüfte. Um beim geprüften zu bleiben, `X.Y.Z` nehmen oder den Digest, den `cosign verify` ausgibt (`image: ghcr.io/rosdock/rosdock-server@sha256:…`).

Oder selbst bauen:

```
docker buildx build --target server -t rosdock-server:dev .
docker buildx build --target agent  -t rosdock-agent:dev  .
```

## Betrieb

Compose-Beispiele mit der nötigen Härtung und den Healthchecks, für den eigenen Ordner `/opt/rosdock` mit den Daten in `./data` und einem eigenen Netz (Architektur D-91): [examples/server](examples/server/compose.yaml), [examples/agent](examples/agent/compose.yaml). Alle Einstellungen sind Umgebungsvariablen: [docs/configuration.de.md](docs/configuration.de.md). Agenten einrichten, auch mit Ansible: [docs/agents.de.md](docs/agents.de.md). Das Repo und sein Git-Remote: [docs/repository.de.md](docs/repository.de.md).

```
docker exec rosdock-server rosdock-server config        # wirksame Konfiguration
docker exec rosdock-server rosdock-server agent invite nas.example.org   # einen Agenten einladen
docker exec rosdock-agent rosdock-agent healthcheck     # was der Healthcheck sieht
```

## Anmeldung

`ROSDOCK_AUTH_MODE` hat zwei Werte (Einzelheiten in [docs/configuration.de.md](docs/configuration.de.md)):

- `password` (Standard): ein Passwort, keine Benutzernamen. In eine Datei schreiben und `ROSDOCK_AUTH_PASSWORD_FILE` setzen (mindestens 16 Zeichen; rosdock erzeugt nie selbst eins), oder einen Hash aus `rosdock-server password-hash`. Einmal-Codes (TOTP) sind optional und dringend empfohlen: `rosdock-server totp-secret` gibt ein Geheimnis aus, und für die Authenticator-App den Schlüssel in Vierergruppen, einen QR-Code zum Scannen (in einem Terminal) und die `otpauth://`-Adresse; nur das Geheimnis geht auf die Standardausgabe, sodass `(umask 077 && docker run --rm ghcr.io/rosdock/rosdock-server:0.1 totp-secret > secrets/totp)` nur das Geheimnis in die Datei schreibt. Das Geheimnis als `ROSDOCK_AUTH_TOTP_SECRET_FILE` setzen.
- `proxy`: Ein Login-Proxy vor rosdock meldet die Leute an und gibt den Benutzernamen in einer Kopfzeile weiter. rosdock nimmt die Kopfzeile nur von `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` an und lehnt jede Anfrage ohne sie ab.

| Login-Proxy | `ROSDOCK_AUTH_PROXY_USER_HEADER` | rosdock dahinter |
|---|---|---|
| Authelia (mit Traefik) | `Remote-User` | Middlewares `rosdock-no-user@docker,authelia@docker` |
| authentik (Forward-Auth mit Traefik) | `X-authentik-username` | Middlewares `rosdock-no-user@docker,authentik@docker` |
| oauth2-proxy (als Reverse-Proxy) | `X-Forwarded-Preferred-Username` oder `X-Forwarded-User` | `--upstream=http://rosdock-server:8080/` |

Die vollständigen Beispiele, was der Login-Proxy tun muss und was jeder für `/api/confirm/` bietet, wo gefährliche Aktionen bestätigt werden: [docs/login-proxy.de.md](docs/login-proxy.de.md). Im Modus `proxy` schützt allein der Login-Proxy rosdock: Dort einen zweiten Faktor verlangen. rosdock fragt dann kein eigenes Passwort und keinen Einmal-Code ab und startet nicht, wenn sie gesetzt sind (D-111). `ROSDOCK_AUTH_PROXY_LOGOUT_URL` ergänzt einen Knopf zum Abmelden.

## Entwicklung

Ziel sind nur Linux-Hosts mit Docker Engine; Windows wird nicht unterstützt. Der Server bettet die Oberfläche aus `web/dist/ui` ein und startet ohne sie nicht, also zuerst die Oberfläche bauen (Node 24 oder neuer; `npm ci` führt keine Install-Skripte aus, siehe `web/.npmrc`):

```
cd web && npm ci && npm run build && cd ..
```

Die Tests brauchen Linux, und für die Repo-Tests git mit `git-http-backend`, zum Beispiel in einem Container:

```
docker run --rm -v "$PWD:/src" -w /src golang:1.27.5-alpine3.25 sh -c "apk add -q git git-daemon && go test ./..."
```

Die Oberfläche hat eigene Prüfungen in `web/`: `npm run lint` (findet auch feste Texte, `v-html` und `innerHTML`), `npm run typecheck`, `npm test`, `npm run check:i18n` (Schlüssel, Argumente und Pluralformen jeder Sprache), `npm run check:licenses`. Die Ende-zu-Ende-Tests laufen gegen einen Server mit der gebauten Oberfläche, im Playwright-Image, das auch die CI nutzt; der eigene Host des Servers ist eine Wiedergabe des aufgenommenen Docker aus `internal/dockerapi/dockertest/lxc` (`web/e2e/docker-replay.mjs`):

```
CGO_ENABLED=0 go build -o web/rosdock-server ./cmd/rosdock-server
docker run --rm --ipc=host -v "$PWD:/src" -w /src/web -e E2E_SERVER_BIN=/src/web/rosdock-server -e CI=1 \
  mcr.microsoft.com/playwright:v1.66.0-noble npx playwright test
```

Erzeugte Dateien, von der CI geprüft:

- `docs/configuration*.md`: `go test ./internal/config -run TestDocs -update`
- `THIRD_PARTY_LICENSES`: `go run ./tools/thirdparty write`
- `build/checksums.txt` nach einer Versionsänderung im `Dockerfile`: `go run ./tools/pins`, danach den Diff prüfen

Entwickelt wird in einem getrennten Haupt-Repo; dieses hier bekommt dessen veröffentlichten Stand (Architektur D-134). Dessen CI führt bei jedem Pull Request vor dem Merge die ganze Kette aus Prüfungen, Tests, Images und einer KI-Review aus (D-90). Hier auf GitHub laufen bei jedem Push und Pull Request die Tests und CodeQL, und ein veröffentlichter Stand baut die Images (D-136, D-137). Beiträge: siehe `CONTRIBUTING.md`.

Die Oberfläche besteht aus den Bausteinen ihres Designsystems: [docs/design.de.md](docs/design.de.md), mit einer Musterseite für `npm run dev`.

Jeder Bauabschnitt endet mit einem Sicherheits-Review in [docs/security/reviews/](docs/security/reviews/).
