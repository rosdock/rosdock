# Konfiguration

*English: [configuration.md](configuration.md)*

rosdock wird nur über Umgebungsvariablen eingestellt. `rosdock-server` und `rosdock-agent` lesen dasselbe Schema; die Tabelle sagt, welches Programm welche Variable nutzt. Eine Variable steht hier ab dem Bauabschnitt, der sie nutzt (Architektur D-35).

## Prüfung beim Start

- Eine unbekannte `ROSDOCK_*`-Variable bricht den Start ab, mit dem ähnlichsten gültigen Namen als Vorschlag. Ein Tippfehler wird nie still ignoriert.
- Eine Variable des anderen Programms bricht den Start ebenfalls ab (zum Beispiel `ROSDOCK_HTTP_PORT` beim Agenten).
- Ein ungültiger oder leerer Wert bricht den Start ab. Jedes Problem steht in einer eigenen Zeile, alle auf einmal.
- Variablen fremder Programme behalten ihre üblichen Namen: `HTTPS_PROXY`, `NO_PROXY`, `TZ`.

## Geheimnisse

Jedes Geheimnis gibt es zweimal: `NAME_FILE` (empfohlen) nennt eine Datei mit dem Wert, `NAME` enthält den Wert direkt und erzeugt beim Start eine Warnung. Sind beide gesetzt, bricht der Start ab. Die Datei wird mit absolutem Pfad angegeben, muss eine reguläre Datei mit höchstens 64 KiB sein und darf nicht leer sein; ein Zeilenumbruch am Ende wird entfernt. Geheimnisse erscheinen nie in der Ausgabe von `config`, in Logs oder in Fehlermeldungen.

## Wirksame Konfiguration anzeigen

```
docker exec rosdock-server rosdock-server config
docker exec rosdock-agent rosdock-agent config
```

Jede Zeile zeigt `NAME=WERT` und die Herkunft: `default` (Standard), `variable` (Variable) oder `file <pfad>` (Datei). Geheimnisse erscheinen als `***`.

## Namensschema

`ROSDOCK_<BEREICH>_<NAME>[_<EINHEIT>][_FILE]`

- Genau ein Bereich aus einer festen Liste: `CORE`, `HTTP`, `AUTH`, `AGENT`, `DOCKER`, `REPO`, `SECRETS`, `QUEUE`, `AUDIT`, `LOG`, `UPDATE`, `REGISTRY`, `NET`, `VIEW`, `UI`, `PROMETHEUS`. Ein neuer Bereich kommt nur mit Begründung in diesem Dokument dazu.
- Zeit und Größe tragen ihre Einheit: `_SECONDS`, `_MINUTES`, `_HOURS`, `_DAYS`, `_BYTES`.
- Ja/Nein endet auf `_ENABLED` und kennt nur `true` oder `false`, immer positiv formuliert.
- Listen stehen im Plural und werden durch Kommas getrennt; Leerzeichen werden ignoriert.
- Auswahlwerte sind kleingeschrieben, die Variable endet auf `_MODE`. **Ausnahme:** `ROSDOCK_LOG_LEVEL` und `ROSDOCK_LOG_FORMAT` behalten die Namen, die „Level“ und „Format“ überall sonst haben (Architektur D-38).
- Adressen enden auf `_URL`, Bereiche auf `_CIDR`/`_CIDRS`, Ordner auf `_DIR`, Dateien auf `_FILE`.
- Gleicher Name in Server und Agent, wenn er dasselbe bedeutet.

Ein Test in `internal/config` prüft jede Regel. Die Tabelle unten wird aus der einzigen Quelle `internal/config/vars.go` erzeugt; die CI schlägt fehl, wenn sie nicht aktuell ist. Neu erzeugen:

```
go test ./internal/config -run TestDocs -update
```

## Variablen

<!-- BEGIN GENERATED: variables (go test ./internal/config -run TestDocs -update) -->

| Variable | Programm | Standard | Werte | Geheimnis | Beschreibung |
|---|---|---|---|---|---|
| `ROSDOCK_HTTP_PORT` | server | `8080` | 1–65535 | – | TCP-Port der Oberfläche, der APIs, von `/healthz` und der Agent-Endpunkte. Reines HTTP: TLS macht der Reverse-Proxy vor rosdock. |
| `ROSDOCK_LOG_LEVEL` | server, agent | `warn` | `error`, `warn`, `info`, `debug` | – | Niedrigste Stufe, die auf der Konsole erscheint. `warn` schreibt eine Startzeile und danach nur Warnungen und Fehler. `debug` zeigt jeden Schritt und steht in der Startzeile, damit es nicht aus Versehen an bleibt. |
| `ROSDOCK_LOG_FORMAT` | server, agent | `text` | `text`, `json` | – | Format der Konsolenzeilen: `text` (Schlüssel=Wert) oder `json` (ein Objekt pro Zeile). |
| `ROSDOCK_DOCKER_HOST_URL` | agent | `unix:///var/run/docker.sock` | `unix://…` | – | Docker-Socket. Nur lokale Unix-Sockets (`unix:///pfad`): rosdock spricht nie über das Netz mit Docker. |

<!-- END GENERATED: variables -->
