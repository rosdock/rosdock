# rosdock

*English: [README.md](README.md)*

rosdock verwaltet Docker-Compose-Stacks auf vielen Hosts aus einem Git-Repo: ein Server mit der Oberfläche und auf jedem Docker-Host ein kleiner Agent, der sich selbst mit dem Server verbindet.

**Stand: im Bau.** Dies ist der Neubau in Go, Bauabschnitt A1 (Grundgerüst): Beide Programme starten, lesen ihre Konfiguration, loggen und melden ihren Zustand. Mehr geht noch nicht. Der Plan steht in [docs/architecture.de.md](docs/architecture.de.md), das Bedrohungsmodell in [docs/security/threat-model.de.md](docs/security/threat-model.de.md).

## Lizenz

rosdock steht unter der [MIT-Lizenz](LICENSE). Bibliotheken und Programme anderer stehen mit Version und Lizenz in [THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES); jedes Image enthält ihre Lizenztexte unter `/usr/share/licenses/`. Warum jede Abhängigkeit da ist: [docs/dependencies.de.md](docs/dependencies.de.md).

## Images

| Image | enthält | Größe (amd64, entpackt) |
|---|---|---|
| `rosdock-server` | `rosdock-server`, Docker-CLI mit Compose, git, sops | 201 MB |
| `rosdock-agent` | `rosdock-agent`, Docker-CLI mit Compose | 103 MB |

Den Großteil machen die Programme aus, die rosdock aufruft: Docker-CLI 35 MB, Compose 34 MB, sops 51 MB, git mit seinen Bibliotheken 18 MB; rosdock selbst hat 8 MB. Die CI schlägt fehl, wenn ein Image über 225 MB (Server) oder 115 MB (Agent) wächst. Beide Images werden `FROM scratch` gebaut und enthalten keine Shell. Plattformen: `linux/amd64`, `linux/arm64`, `linux/arm/v7`, `linux/arm/v6`.

Die Images sind noch nicht veröffentlicht. Selbst bauen:

```
docker buildx build --target server -t rosdock-server:dev .
docker buildx build --target agent  -t rosdock-agent:dev  .
```

## Betrieb

Compose-Beispiele mit der nötigen Härtung und den Healthchecks: [examples/server](examples/server/compose.yaml), [examples/agent](examples/agent/compose.yaml). Alle Einstellungen sind Umgebungsvariablen: [docs/configuration.de.md](docs/configuration.de.md).

```
docker exec rosdock-server rosdock-server config        # wirksame Konfiguration
docker exec rosdock-agent rosdock-agent healthcheck     # was der Healthcheck sieht
```

## Entwicklung

Ziel sind nur Linux-Hosts mit Docker Engine; Windows wird nicht unterstützt. Die Tests brauchen Linux, zum Beispiel in einem Container:

```
docker run --rm -v "$PWD:/src" -w /src golang:1.27.5-alpine3.25 go test ./...
```

Erzeugte Dateien, von der CI geprüft:

- `docs/configuration*.md`: `go test ./internal/config -run TestDocs -update`
- `THIRD_PARTY_LICENSES`: `go run ./tools/thirdparty list > THIRD_PARTY_LICENSES`
- `build/checksums.txt` nach einer Versionsänderung im `Dockerfile`: `go run ./tools/pins`, danach den Diff prüfen

Jeder Bauabschnitt endet mit einem Sicherheits-Review in [docs/security/reviews/](docs/security/reviews/).
