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
| `ROSDOCK_CORE_DATA_DIR` | server, agent | `/data` | Pfad | – | Datenordner. Server: Datenbank, Repo, Schlüssel und Job-Logs. Agent: sein Schlüssel, sein Name und der festgehaltene Schlüssel des Servers; ein benanntes Volume nehmen, nie einen Ordner im Stack-Ordner. Hier ein Volume einhängen. rosdock legt seine Dateien mit Modus 0600 an und lehnt einen Ordner ab, in den andere schreiben dürfen. |
| `ROSDOCK_CORE_HOST_NAME` | server | – | Text | – | **Pflicht.** Name des eigenen Hosts des Servers, ein DNS-Name in Kleinbuchstaben wie `rosdock.example.org`. Der Server zeigt und verwaltet ihn wie einen Agenten; kein Agent kann diesen Namen bekommen. |
| `ROSDOCK_CORE_COLLECT_INTERVAL_SECONDS` | server | `30` | 5–3600 | – | Wie oft jeder Agent, und der Server für seinen eigenen Host, Container, Netze, Volumes und Images aus Docker liest. Änderungen, die Docker als Ereignis meldet, gehen zusätzlich sofort raus. Der Server gibt den Wert an die Agenten weiter. |
| `ROSDOCK_CORE_DISK_USAGE_INTERVAL_SECONDS` | server | `3600` | 60–604800 | – | Wie oft die Größen von Volumes und Images gelesen werden (`system/df` von Docker). Dieser Aufruf ist auf Hosts mit vielen Volumes teuer. Der Server gibt den Wert an die Agenten weiter. |
| `ROSDOCK_CORE_METRICS_RETENTION_DAYS` | server | `7` | 1–3650 | – | Tage, die der Server die Metriken und den Verlauf der Starts und Stopps von Containern behält. Alte Tage gehen als Ganzes. |
| `ROSDOCK_CORE_METRICS_INTERVAL_SECONDS` | server | `60` | 10–3600 | – | Wie oft jeder Agent, und der Server für seinen eigenen Host, CPU, Speicher, Netz und Platte der Container misst (`stats` von Docker). Die Werte der Container werden als Mittel und Maximum von 5 Minuten behalten. Der Server gibt den Wert an die Agenten weiter. |
| `ROSDOCK_CORE_METRICS_BUFFER_HOURS` | server | `24` | 1–87600 | – | Stunden, die ein Agent seine Messwerte auf seiner eigenen Platte behält, solange er den Server nicht erreicht; er schickt sie später nach, die ältesten zuerst. Höchstens die Tage aus ROSDOCK_CORE_METRICS_RETENTION_DAYS. Der Puffer eines Agenten wird nie größer als 64 MiB. Der Server gibt den Wert an die Agenten weiter. |
| `ROSDOCK_HTTP_PORT` | server | `8080` | 1–65535 | – | TCP-Port der Oberfläche, der APIs, von `/healthz` und der Agent-Endpunkte. Reines HTTP: TLS macht der Reverse-Proxy vor rosdock. |
| `ROSDOCK_HTTP_AGENT_PORT` | server | `0` | 0–65535 | – | Optionaler zweiter TCP-Port, der nur die Agent-Endpunkte `/agent/v1/` bedient und sonst nichts, unter jedem Hostnamen. Adressen des Reverse-Proxys nur für Agenten hierher leiten (VPN-Namen, LAN-Adressen). `0` schaltet ihn aus. |
| `ROSDOCK_HTTP_UI_URL` | server | – | `https://…`, `http://…` | – | **Pflicht.** Adresse der Oberfläche, wie der Browser sie sieht, z. B. `https://rosdock.example.com`. Der UI-Port beantwortet nur Anfragen für diesen Hostnamen (außer `/healthz` und den Agent-Endpunkten), und `Origin` des Browsers muss dazu passen. `http://` nur für `localhost` und Loopback-Adressen. |
| `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` | server | – | IP-Bereiche | – | Adressen des Reverse-Proxys oder Login-Proxys vor rosdock, durch Komma getrennt (`172.18.0.5` oder `172.18.0.0/16`). Nur von diesen Adressen liest rosdock `X-Forwarded-For` für die Adresse des Clients und im Modus `proxy` die Kopfzeile mit dem Benutzernamen. Pflicht im Modus `proxy`. Am besten die einzelne Adresse des Proxys: Alles andere in einem weiteren Bereich kann diese Kopfzeilen ebenfalls setzen. |
| `ROSDOCK_AUTH_MODE` | server | `password` | `password`, `proxy` | – | Wie man sich anmeldet: `password` (eigene Anmeldung von rosdock mit einem Passwort und optional TOTP) oder `proxy` (ein Login-Proxy wie Authentik, Authelia oder oauth2-proxy vor rosdock reicht den Benutzernamen in einer Kopfzeile weiter). |
| `ROSDOCK_AUTH_PASSWORD` | server | – | Text | ja, auch `ROSDOCK_AUTH_PASSWORD_FILE` | Das Passwort für die Anmeldung, mindestens 16 Zeichen. rosdock bildet beim Start den Hash und behält nur ihn. Genau eines von dieser und `ROSDOCK_AUTH_PASSWORD_HASH` setzen. Nur im Modus `password`; im Modus `proxy` schützt der Login-Proxy rosdock (D-111). |
| `ROSDOCK_AUTH_PASSWORD_HASH` | server | – | Text | ja, auch `ROSDOCK_AUTH_PASSWORD_HASH_FILE` | Hash des Passworts statt des Passworts selbst: argon2id oder bcrypt, erzeugt mit `rosdock-server password-hash`. |
| `ROSDOCK_AUTH_TOTP_SECRET` | server | – | Text | ja, auch `ROSDOCK_AUTH_TOTP_SECRET_FILE` | TOTP-Geheimnis (Base32, mindestens 160 Bit), erzeugt mit `rosdock-server totp-secret`. Ist es gesetzt, brauchen Anmeldung und erneute Bestätigung zusätzlich einen Einmal-Code. Dringend empfohlen. Nur im Modus `password`; im Modus `proxy` gehört der zweite Faktor zum Login-Proxy (D-111). |
| `ROSDOCK_AUTH_PROXY_USER_HEADER` | server | – | Text | – | Kopfzeile, in der der Login-Proxy den Benutzernamen weiterreicht, z. B. `X-authentik-username` (Authentik) oder `Remote-User` (Authelia). Pflicht im Modus `proxy`, ohne Standardwert. Eine Anfrage ohne sie bekommt 403. |
| `ROSDOCK_AUTH_PROXY_LOGOUT_URL` | server | – | `https://…`, `http://…` | – | Abmelde-Adresse des Login-Proxys, z. B. `https://rosdock.example.com/outpost.goauthentik.io/sign_out` (Authentik), `https://rosdock.example.com/oauth2/sign_out` (oauth2-proxy) oder `https://auth.example.com/logout` (Authelia). `http://` nur für `localhost`. Nur im Modus `proxy`. Ist sie gesetzt, zeigt die Oberfläche einen Knopf zum Abmelden: Er beendet die Sitzung in rosdock und öffnet danach diese Adresse. Ohne sie gibt es keinen Knopf (D-111). |
| `ROSDOCK_AUTH_SESSION_IDLE_HOURS` | server | `12` | 1–720 | – | Eine Sitzung endet nach so vielen Stunden ohne Aktivität. Kürzer ist sicherer: Mit einem gestohlenen Sitzungs-Cookie lassen sich verdeckte Werte aufdecken und eine Shell öffnen, ohne erneute Bestätigung. |
| `ROSDOCK_AGENT_SERVER_URLS` | server, agent | – | Liste von `https://…`, `http://…` | – | Adressen des Servers, durch Komma getrennt, die bevorzugte zuerst. Agent: Pflicht; er nimmt die erste Adresse, die funktioniert, und geht zu einer früheren zurück, sobald sie wieder geht. Server: die Liste für neue Einladungen; ohne Angabe `ROSDOCK_HTTP_UI_URL`. `http://` nur mit `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED`. |
| `ROSDOCK_AGENT_SERVER_CA_FILE` | agent | – | Pfad | – | Zertifikate einer eigenen CA (PEM), die der Agent für die Adressen des Servers zusätzlich zu den öffentlichen annimmt. Der sauberere Weg für Adressen wie `https://192.168.88.1`, als die Prüfung abzuschalten. |
| `ROSDOCK_AGENT_INVITE_TOKEN` | agent | – | Text | ja, auch `ROSDOCK_AGENT_INVITE_TOKEN_FILE` | Einladungs-Token vom Server (`rdi1.…`), nur für den ersten Start. Ist der Agent angemeldet, wird es nicht mehr gebraucht: Datei löschen und Variable entfernen; solange sie gesetzt ist, warnt der Agent beim Start. Eine fehlende Datei ist dann kein Fehler. |
| `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED` | agent | `false` | `true`, `false` | – | `http://`-Adressen des Servers erlauben. Jede Nachricht bleibt signiert und verschlüsselt, aber jeder auf dem Weg sieht Pfade, Größen und Zeiten. Nur für Tests; der Agent warnt beim Start und jede Stunde. |
| `ROSDOCK_AGENT_INSECURE_TLS_ENABLED` | agent | `false` | `true`, `false` | – | Das Zertifikat der Adressen des Servers nicht prüfen, z. B. bei einem selbst signierten Zertifikat unter `https://192.168.88.1`. Kein Schutz hängt daran: Jede Nachricht ist mit dem festgehaltenen Schlüssel des Servers signiert und verschlüsselt. Wer auf dem Weg sitzt, sieht Pfade, Größen und Zeiten und kann blockieren. Der Agent warnt beim Start und jede Stunde; `ROSDOCK_AGENT_SERVER_CA_FILE` ist der sauberere Weg. |
| `ROSDOCK_AGENT_POLL_TIMEOUT_SECONDS` | server | `55` | 10–300 | – | Wie lange der Server den Long-Poll eines Agenten offen hält, wenn nichts zu tun ist. Unter den Zeitlimits von Proxys und NAT auf dem Weg halten; der Server teilt jedem Agenten den Wert mit. |
| `ROSDOCK_AGENT_STALE_AFTER_SECONDS` | server | `120` | 30–86400 | – | Ein Agent ohne Kontakt seit so vielen Sekunden gilt als verzögert. Muss länger sein als die Wartezeit des Long-Polls plus 15 Sekunden. |
| `ROSDOCK_AGENT_DEAD_AFTER_SECONDS` | server | `300` | 60–604800 | – | Ein Agent ohne Kontakt seit so vielen Sekunden gilt als nicht erreichbar: rot, ganz oben in der Übersicht und in der Navigation gezählt. Zugleich die Schonfrist nach einem Start des Servers. Muss länger sein als `ROSDOCK_AGENT_STALE_AFTER_SECONDS`. |
| `ROSDOCK_DOCKER_HOST_URL` | server, agent | `unix:///var/run/docker.sock` | `unix://…` | – | Docker-Socket. Nur lokale Unix-Sockets (`unix:///pfad`): rosdock spricht nie über das Netz mit Docker. Der Server liest darüber seinen eigenen Host (`ROSDOCK_CORE_HOST_NAME`). |
| `ROSDOCK_DOCKER_STACKS_DIR` | server, agent | `/opt/docker` | Pfad | – | Der Ordner des Hosts mit deinen Stacks, je Stack ein Ordner mit einer Compose-Datei, also `/opt/docker/<stack>/compose.yaml`. Unter demselben Pfad einbinden: `/opt/docker:/opt/docker`. rosdock zeigt die Dateien dort, vergleicht sie mit seinem Repo und rollt dorthin aus; nur lesbar eingebunden (`:ro`) rollt es nicht aus; ohne ihn zeigt es nur, was Docker weiß. Er darf den Datenordner nicht enthalten und nicht in ihm liegen. |
| `ROSDOCK_REPO_REMOTE_URL` | server | – | `https://…` | – | Optionales Git-Remote des Repos, nur `https://`, z. B. `https://git.example.org/ops/rosdock.git`. Der Server holt von dort ab und schiebt dorthin; Agenten sprechen nie damit. Braucht ein Token: `ROSDOCK_REPO_REMOTE_TOKEN_FILE` oder `ROSDOCK_REPO_REMOTE_TOKEN`. |
| `ROSDOCK_REPO_REMOTE_TOKEN` | server | – | Text | ja, auch `ROSDOCK_REPO_REMOTE_TOKEN_FILE` | Zugangs-Token für das Git-Remote mit dem Recht, das Repo zu lesen und zu schreiben. Es erreicht git nur als Kopfzeile des einen Aufrufs, nie in Argumenten, Dateien oder Logs. |
| `ROSDOCK_REPO_REMOTE_USER` | server | `rosdock` | Text | – | Benutzername, der mit dem Token geschickt wird. Die meisten Git-Hosts ignorieren ihn bei Zugangs-Tokens; Deploy-Tokens von GitLab brauchen ihren eigenen Benutzernamen. |
| `ROSDOCK_REPO_REMOTE_CA_FILE` | server | – | Pfad | – | Zertifikate einer eigenen CA (PEM) für ein Git-Remote, dessen Zertifikat keine öffentliche CA ausgestellt hat. Das Zertifikat des Remotes wird immer geprüft. |
| `ROSDOCK_REPO_BRANCH` | server | `main` | Text | – | Branch des Repos, auf dem rosdock arbeitet. Nur dieser Branch wird vom Remote abgeholt. |
| `ROSDOCK_REPO_POLL_INTERVAL_MINUTES` | server | `15` | 0–1440 | – | Alle so vielen Minuten holt der Server Änderungen vom Remote ab; `0` nur auf Anforderung („Jetzt abrufen“ in der Oberfläche) und vor jedem Commit. Änderungen aus dem Remote, auch Sperren durch Löschen einer Schlüsseldatei dort, wirken erst nach einem Abruf; Aktionen in der Oberfläche und der API wirken sofort. |
| `ROSDOCK_REPO_COMMIT_LANGUAGE` | server | `en` | Text | – | Sprache der Commit-Nachrichten, die rosdock schreibt, aus denselben Übersetzungsdateien wie die Oberfläche, z. B. `de`. |
| `ROSDOCK_SECRETS_REPO_MODE` | server | `encrypted` | `encrypted`, `off`, `plaintext` | – | Wie `.env`-Dateien im Repo liegen. `encrypted`: mit sops und age verschlüsselt, die Namen bleiben lesbar (empfohlen; einrichten unter *Einstellungen → Verschlüsselung*). `off`: rosdock legt sie nicht ins Repo und rollt darum keinen Stack aus, dessen `.env` nur auf dem Host liegt: rosdock gibt Compose nur die `.env` aus dem Repo (`--env-file`), der Stack bekäme also keine ihrer Variablen. `plaintext`: lesbar für alle, die das Repo lesen können; nur zum Testen. |
| `ROSDOCK_SECRETS_AGE_KEY` | server | – | Text | ja, auch `ROSDOCK_SECRETS_AGE_KEY_FILE` | Der age-Schlüssel, der die `.env`-Dateien des Repos entschlüsselt (`AGE-SECRET-KEY-PQ-1…`). Nur nötig für einen eigenen Schlüssel oder einen anderen Ablageort. Ohne ihn erzeugt rosdock einen Schlüssel auf der Seite *Einstellungen → Verschlüsselung* und legt ihn als `keys/age.key` in den Datenordner. |
| `ROSDOCK_AUDIT_RETENTION_DAYS` | server | `7` | 0–36500 | – | Tage, die das Protokoll seine Einträge behält; `0` behält sie für immer. Alte Einträge werden beim Start und einmal am Tag entfernt. Beendete Aufträge bleiben ebenso lange, die der DNS-Prüfung durch die Agenten nur ein bis zwei Tage. Die Git-Historie bleibt unberührt. |
| `ROSDOCK_LOG_LEVEL` | server, agent | `warn` | `error`, `warn`, `info`, `debug` | – | Niedrigste Stufe, die auf der Konsole erscheint. `warn` schreibt eine Startzeile und danach nur Warnungen und Fehler. `debug` zeigt jeden Schritt und steht in der Startzeile, damit es nicht aus Versehen an bleibt. |
| `ROSDOCK_LOG_FORMAT` | server, agent | `text` | `text`, `json` | – | Format der Konsolenzeilen: `text` (Schlüssel=Wert) oder `json` (ein Objekt pro Zeile). |
| `ROSDOCK_NET_DNS_CHECK_CA_FILE` | server | – | Pfad | – | Zertifikate einer eigenen CA (PEM) für DNS-Server der DNS-Prüfung, die über TLS oder HTTPS gefragt werden und deren Zertifikat keine öffentliche CA ausgestellt hat. Ihr Zertifikat wird immer geprüft. |
| `ROSDOCK_UI_DEFAULT_LANGUAGE` | server | `en` | Text | – | Sprache der Oberfläche, wenn der Browser keine verlangt, die rosdock hat. Jeder kann die Sprache in der Oberfläche umschalten. Der Wert muss eine Sprachdatei der Oberfläche nennen, z. B. `en` oder `de`. |
| `ROSDOCK_UI_DEFAULT_TIMEZONE_MODE` | server | `browser` | `browser`, `server`, `host` | – | Zeitzone, in der die Oberfläche Zeiten zeigt, bis jemand in der Oberfläche eine andere wählt: `browser`, `server` (aus `TZ`, ohne `TZ` UTC) oder `host` (`timezone` in `_rosdock.yml`, sonst die UTC-Abweichung, die Docker meldet). Gespeichert und übertragen wird immer UTC. |

<!-- END GENERATED: variables -->
