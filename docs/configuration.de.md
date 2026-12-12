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
| `ROSDOCK_CORE_DATA_DIR` | server | `/data` | Pfad | – | Datenordner des Servers: Datenbank, später Repo, Schlüssel und Job-Logs. Hier ein Volume einhängen. rosdock legt seine Dateien mit Modus 0600 an und lehnt einen Ordner ab, in den andere schreiben dürfen. |
| `ROSDOCK_HTTP_PORT` | server | `8080` | 1–65535 | – | TCP-Port der Oberfläche, der APIs, von `/healthz` und der Agent-Endpunkte. Reines HTTP: TLS macht der Reverse-Proxy vor rosdock. |
| `ROSDOCK_HTTP_UI_URL` | server | – | `https://…`, `http://…` | – | **Pflicht.** Adresse der Oberfläche, wie der Browser sie sieht, z. B. `https://rosdock.example.com`. Der UI-Port beantwortet nur Anfragen für diesen Hostnamen (außer `/healthz` und den Agent-Endpunkten), und `Origin` des Browsers muss dazu passen. `http://` nur für `localhost` und Loopback-Adressen. |
| `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` | server | – | IP-Bereiche | – | Adressen des Reverse-Proxys oder Login-Proxys vor rosdock, durch Komma getrennt (`172.18.0.5` oder `172.18.0.0/16`). Nur von diesen Adressen liest rosdock `X-Forwarded-For` für die Adresse des Clients und im Modus `proxy` die Kopfzeile mit dem Benutzernamen. Pflicht im Modus `proxy`. Am besten die einzelne Adresse des Proxys: Alles andere in einem weiteren Bereich kann diese Kopfzeilen ebenfalls setzen. |
| `ROSDOCK_AUTH_MODE` | server | `password` | `password`, `proxy` | – | Wie man sich anmeldet: `password` (eigene Anmeldung von rosdock mit einem Passwort und optional TOTP) oder `proxy` (ein Login-Proxy wie Authentik, Authelia oder oauth2-proxy vor rosdock reicht den Benutzernamen in einer Kopfzeile weiter). |
| `ROSDOCK_AUTH_PASSWORD` | server | – | Text | ja, auch `ROSDOCK_AUTH_PASSWORD_FILE` | Das Passwort für die Anmeldung, mindestens 16 Zeichen. rosdock bildet beim Start den Hash und behält nur ihn. Im Modus `password` genau eines von dieser und `ROSDOCK_AUTH_PASSWORD_HASH` setzen; im Modus `proxy` dient es nur der erneuten Bestätigung gefährlicher Aktionen. |
| `ROSDOCK_AUTH_PASSWORD_HASH` | server | – | Text | ja, auch `ROSDOCK_AUTH_PASSWORD_HASH_FILE` | Hash des Passworts statt des Passworts selbst: argon2id oder bcrypt, erzeugt mit `rosdock-server password-hash`. |
| `ROSDOCK_AUTH_TOTP_SECRET` | server | – | Text | ja, auch `ROSDOCK_AUTH_TOTP_SECRET_FILE` | TOTP-Geheimnis (Base32, mindestens 160 Bit), erzeugt mit `rosdock-server totp-secret`. Ist es gesetzt, brauchen Anmeldung und erneute Bestätigung zusätzlich einen Einmal-Code. Dringend empfohlen, und im Modus `proxy` der eigentliche Schutz gefährlicher Aktionen. |
| `ROSDOCK_AUTH_PROXY_USER_HEADER` | server | – | Text | – | Kopfzeile, in der der Login-Proxy den Benutzernamen weiterreicht, z. B. `X-authentik-username` (Authentik) oder `Remote-User` (Authelia). Pflicht im Modus `proxy`, ohne Standardwert. Eine Anfrage ohne sie bekommt 403. |
| `ROSDOCK_AUTH_SESSION_IDLE_HOURS` | server | `12` | 1–720 | – | Eine Sitzung endet nach so vielen Stunden ohne Aktivität. Kürzer ist sicherer: Mit einem gestohlenen Sitzungs-Cookie lassen sich verdeckte Werte aufdecken und eine Shell öffnen, ohne erneute Bestätigung. |
| `ROSDOCK_DOCKER_HOST_URL` | agent | `unix:///var/run/docker.sock` | `unix://…` | – | Docker-Socket. Nur lokale Unix-Sockets (`unix:///pfad`): rosdock spricht nie über das Netz mit Docker. |
| `ROSDOCK_AUDIT_RETENTION_DAYS` | server | `7` | 0–36500 | – | Tage, die das Protokoll seine Einträge behält; `0` behält sie für immer. Alte Einträge werden beim Start und einmal am Tag entfernt. Die Git-Historie bleibt unberührt. |
| `ROSDOCK_LOG_LEVEL` | server, agent | `warn` | `error`, `warn`, `info`, `debug` | – | Niedrigste Stufe, die auf der Konsole erscheint. `warn` schreibt eine Startzeile und danach nur Warnungen und Fehler. `debug` zeigt jeden Schritt und steht in der Startzeile, damit es nicht aus Versehen an bleibt. |
| `ROSDOCK_LOG_FORMAT` | server, agent | `text` | `text`, `json` | – | Format der Konsolenzeilen: `text` (Schlüssel=Wert) oder `json` (ein Objekt pro Zeile). |
| `ROSDOCK_UI_DEFAULT_LANGUAGE` | server | `en` | Text | – | Sprache der Oberfläche, wenn der Browser keine verlangt, die rosdock hat. Jeder kann die Sprache in der Oberfläche umschalten. Der Wert muss eine Sprachdatei der Oberfläche nennen, z. B. `en` oder `de`. |

<!-- END GENERATED: variables -->
