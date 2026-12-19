# Architektur von rosdock

Stand: **geschrieben in Bauabschnitt 0, geändert in den Bauabschnitten A1, A2, A3, A4, G1 und V1** (D-32 bis D-138). Dieses Dokument legt das Protokoll zwischen Agent und Server, das Datenmodell und die Liste der Endpunkte fest. Spätere Abschnitte verfeinern es und halten jede Änderung in ihrem Sicherheits-Review fest (`docs/security/reviews/<abschnitt>.md`).

Englische Fassung: [architecture.md](architecture.md). Bedrohungsmodell: [security/threat-model.de.md](security/threat-model.de.md).

Nummern in Klammern wie (5.3) oder (6.15) verweisen auf den Auftrag des Projekts, der nicht veröffentlicht ist. Entscheidungen aus diesem Dokument stehen als D-1 … in [Abschnitt 12](#12-entscheidungen), Fragen für spätere Bauabschnitte als O-1 … in [Abschnitt 13](#13-offene-punkte).

---

## 1. Umfang

rosdock zeigt Docker-Hosts an und verwaltet ihre Compose-Stacks, für beliebig viele Hosts. Ausgelegt und getestet wird für 1000 Agenten pro Server (7). Dieses Dokument beschreibt:

- die Bausteine und wo sie laufen (Abschnitte 2–4),
- das Protokoll zwischen Agent und Server (Abschnitt 5),
- das Datenmodell: Repo, `_rosdock.yml`, Datenbank, Datenordner (Abschnitt 6),
- jeden HTTP-Endpunkt (Abschnitt 7),
- die Programme, die rosdock aufruft, und die erlaubten Aufrufe der Docker-API (Abschnitt 8),
- den Aufbau der Container (Abschnitt 9) und übergreifende Regeln (Abschnitt 10).

---

## 2. Überblick

```
                      fetch / push (HTTPS)                       Long-Poll, Lieferungen, Streams
   Git-Remote  ◀──────────────────────────  rosdock-server  ◀──────────────────────────────────  rosdock-agent
                                            │  Repo (git)         HTTPS, vom Agenten ausgehend       │
   Registries  ◀── Update-Prüfung (HTTPS) ──│  sops / age         jede Nachricht doppelt signiert     │ Docker-Socket
   Prometheus  ◀── Abfragen (optional) ─────│  SQLite             und verschlüsselt (Post-Quanten)    ▼
                                            │  Docker-Socket (eigener Host)               /opt/docker/<stack>/
   Browser ── HTTPS (Sitzung) ─────────────▶│  Oberfläche (eingebettet), /api, /api/confirm      (ausgerollte Kopie + Daten)
   Ansible ── HTTPS (Bearer-Token) ────────▶│  /api/v1
```

- **Jede Verbindung baut der Agent auf.** Der Server verbindet sich nie zu einem Agenten und erfährt keine Adresse und keinen Port, die er ansprechen könnte (3).
- **Nur der Server spricht mit dem Git-Remote**, und nur ausgehend (`fetch`, `push`). Einen Webhook gibt es nicht (5.7).
- **Der Server ist selbst ein Host.** Er sammelt seinen eigenen Host im eigenen Prozess und führt dessen Aufträge dort aus, mit demselben Code wie der Agent (`ROSDOCK_CORE_HOST_NAME`).
- **Der Server kann unter mehreren Adressen erreichbar sein.** Zum Beispiel die Oberfläche unter `rosdock.example.com`, während Agenten ihn auch über `rosdock.vpn-2.example.de`, `rosdock.vpn2.fritz.box` oder `192.168.88.1` erreichen. Jeder Agent hat eine geordnete Liste und nimmt die erste Adresse, die funktioniert (Abschnitt 5.15).
- **Zwei Ports, TLS am Reverse-Proxy.** Der Port für die Oberfläche bedient Oberfläche, APIs und die Endpunkte der Agenten; Agenten können also auch über die Adresse der Oberfläche liefern. Ein freiwilliger Port für Agenten bedient nur die Endpunkte der Agenten; Adressen, die dorthin führen, bieten nichts anderes (Abschnitt 5.15).

### 2.1 Programme und Images

| Image | Programm | enthält | enthält **nicht** |
|---|---|---|---|
| `rosdock-server` | `cmd/rosdock-server` | Oberfläche (per `embed`), API, Warteschlange, SQLite, `git`, `sops`, Docker-CLI mit Compose, Sammler für den eigenen Host | – |
| `rosdock-agent` | `cmd/rosdock-agent` | Sammler, Ausführung von Aufträgen, Docker-CLI mit Compose | Oberfläche, Vue-Dateien, SQLite, `git`, `sops`, age-Schlüssel, API |

Befehle für die Kommandozeile (immer mit dem Programmnamen): `rosdock-server password-hash`, `rosdock-server totp-secret`, `rosdock-server agent invite`, `rosdock-server config`, `rosdock-server healthcheck`, `rosdock-agent config`, `rosdock-agent status`, `rosdock-agent healthcheck` (D-33).

`password-hash`, `totp-secret` und beide `config`-Befehle arbeiten ohne laufenden Server. Beide `healthcheck`-Befehle sehen nur auf den eigenen Prozess: der des Servers über `127.0.0.1`, der des Agenten über den Stand, den seine Hauptschleife schreibt (D-33). `rosdock-server agent invite` fragt den laufenden Server über den lokalen Admin-Socket (Abschnitt 7.6), weil nur er in Datenbank und Repo schreiben darf (D-16).

### 2.2 Aufbau des Go-Moduls

Ein Go-Modul. Gemeinsamer Code liegt in `internal/`. Ein Build-Test prüft die Importe von `cmd/rosdock-agent`: Er darf weder `internal/server/...` noch die eingebettete Oberfläche, SQLite oder die Anbindung von git und sops erreichen (3).

| Paket | Aufgabe | genutzt von |
|---|---|---|
| `internal/config` | einzige Quelle aller Variablen (4.4): Name, Typ, Standard, Bereich, Geheimnis, Beschreibung en/de; Einlesen, Prüfung beim Start, Ausgabe von `config`, erzeugte Doku | beiden |
| `internal/logx` | Einrichtung von `log/slog`, zentrale Schwärzung, Unterdrücken wiederholter Zeilen (6.16) | beiden |
| `internal/names` | Prüfung von Stack-, Agent-, Container-, Netz- und Volume-Namen | beiden |
| `internal/safefs` | Dateizugriff über `os.Root`, Größengrenzen, nur reguläre Dateien | beiden |
| `internal/yamlx` | YAML mit Grenzen für Größe, Tiefe und Aliase | beiden |
| `internal/protocol` | Schlüssel-Strings, Umschlag, HPKE, Signaturen, Nachrichtentypen, Grenzen | beiden |
| `internal/dockerapi` | Docker-Client mit der Liste erlaubter API-Aufrufe (Abschnitt 8.4) | beiden |
| `internal/collect` | Sammeln von Zustand und Metriken, Verdecken von Werten (6.18) | beiden |
| `internal/hostrun` | was auf einem Docker-Host läuft: der Sammler (Zustand, Änderungen, Plattenbelegung) und die Aufträge; der Agent liefert über das Netz, der Server für seinen eigenen Host im Prozess (D-87) | beiden |
| `internal/execx` | startet Programme ohne Shell, mit ausdrücklicher Umgebung und Zeitlimit | beiden |
| `internal/compose` | Aufrufe der Compose-CLI, Einlesen mit `compose-go` samt Pfadprüfung | beiden |
| `internal/agent/...` | Anmeldung, Long-Poll, Ausführung von Aufträgen, Ausrollen, Streams, Metrik-Puffer | Agent |
| `internal/server/...` | HTTP, Anmeldung, Protokoll, Datenbank, Repo, Secrets, Vertrauensstand, Warteschlange, Agent-Hub, Zustand, Funde, Proxys, Updates, Metriken, Prometheus, Export, Admin-Socket | Server |
| `web/` | Vue 3, TypeScript, Vite; die gebauten Dateien bettet der Server ein | Server |

---

## 3. Bausteine des Servers

Der Server ist ein einziger Prozess. Die Bausteine sprechen über Go-Channels und Schnittstellen miteinander, nicht über das Netz.

| Baustein | Aufgabe | Nebenläufigkeit |
|---|---|---|
| HTTP-Server | zwei Listener: Port für die Oberfläche und freiwilliger Port für Agenten (Abschnitt 5.15); Routen nach Anmeldeart (Abschnitt 7), Sicherheits-Header, Grenzen | eine Goroutine pro Anfrage |
| Anmeldung | Passwort/TOTP oder Proxy-Kopfzeile, Sitzungen, CSRF, erneute Bestätigung, Schutz gegen Durchprobieren | Zähler im Speicher, Sitzungen in der Datenbank |
| Agent-Hub | offene Long-Polls, Zustellung von Aufträgen, Prüfung der Nachrichten von Agenten, Durchleiten von Streams | ein Wartender pro Agent; ein neuer Poll ersetzt den alten |
| Zustand | letzter Stand pro Agent (aus Lieferungen), Zusammenfassungen für Listen und Suche | im Speicher; Schnappschüsse bei Änderung gespeichert, gebündelt |
| Funde | leitet Funde (6.19) aus Zustand, Einstellungen und Metriken ab | läuft bei Änderung von Zustand oder Einstellungen |
| Warteschlange | Aufträge der Warteschlange, Richtlinien, Zeitfenster, Standorte, Wellen, Grenzen (6.10) | eine Goroutine als Planer |
| Repo-Arbeiter | jede Git-Operation: fetch, rebase, commit, push, Lesen von Commits | **ein einziger** Arbeiter, ein Commit pro Aktion |
| Secrets | Aufrufe von sops, Zusammensetzen der `.env` pro Stack, Empfänger | aufgerufen vom Repo-Arbeiter und beim Erzeugen von Auftragsinhalten |
| Vertrauensstand | angenommene Agent-Schlüssel, age-Empfänger, Richtlinien fürs Ausrollen; offene Änderungen aus dem Remote (Abschnitt 6.3) | Änderungen über den Datenbank-Schreiber |
| Datenbank-Schreiber | jeder Schreibzugriff auf SQLite, gebündelt | **eine einzige** Goroutine, WAL |
| Update-Prüfung | Abfrage der Registries (zentral, jedes Image einmal), `git ls-remote` für `rosdock.update.git` | begrenzter Pool von Arbeitern |
| Metriken | gebündeltes Schreiben in Tagestabellen, tägliches Aufräumen | im Hintergrund, blockiert nie das Schreiben |
| Prometheus | Abfragen von Panels bei `ROSDOCK_PROMETHEUS_URL`, kurzer Zwischenspeicher, Grenze pro Sitzung | auf Anfrage |
| Export | anonymisierter Datensatz (6.17) | auf Anfrage |
| Protokoll | Ereigniscodes mit Parametern (6.14), Aufräumen nach Aufbewahrungsfrist | schreibt über den Datenbank-Schreiber |
| Ereignisse | Server-Sent Events an Browser, nur Änderungen, nur abonnierte Themen | eine Goroutine pro SSE-Verbindung |
| Eigener Host | Sammler und Ausführung für `ROSDOCK_CORE_HOST_NAME` im eigenen Prozess (`internal/hostrun`, D-87) | derselbe Code wie im Agenten, ohne Netz |
| Admin-Socket | lokaler Unix-Socket für `rosdock-server agent invite` | Abschnitt 7.6 |

## 4. Bausteine des Agenten

| Baustein | Aufgabe |
|---|---|
| Anmeldung | erster Start: Seed erzeugen, mit dem Einladungs-Token anmelden (Abschnitt 5.6) |
| Long-Poll | Long-Poll, Quittungen, neu verbinden mit wachsender Wartezeit und Zufall |
| Sammler | voller Stand beim Start, danach Änderungen aus Docker-`events`; `system/df` höchstens alle `ROSDOCK_CORE_DISK_USAGE_INTERVAL_SECONDS` |
| Verdecken | ersetzt verdeckte Werte durch `***`, bevor etwas den Host verlässt (6.18) |
| Ausführung | führt signierte Aufträge aus; ein Auftrag pro Stack gleichzeitig; merkt sich Auftrags-IDs (Abschnitt 5.8) |
| Ausrollen | schreibt Stack-Dateien über `os.Root`, führt das Manifest, ruft Compose auf (6.9) |
| Streams | ausgehender WebSocket pro Log- oder Shell-Sitzung (Abschnitt 5.13) |
| Metrik-Puffer | Ringpuffer auf der Platte, Dauer vom Server (`ROSDOCK_CORE_METRICS_BUFFER_HOURS`, D-126), feste Obergrenze in MB, beim Nachliefern älteste zuerst |

---

## 5. Protokoll Agent ↔ Server

### 5.1 Ziele

1. Nur der Server kann einem Agenten einen Auftrag geben; nur der Agent kann Daten unter seinem Namen liefern (5.3).
2. Niemand zwischen Agent und Server kann Nachrichten lesen, ändern, wieder abspielen oder umsortieren, **auch nicht mit gültigem TLS-Zertifikat** (D-1). TLS bleibt Pflicht, aber kein Schutz hängt davon ab.
3. Jede Grenze setzt und prüft der Server, egal was der Agent tut (5.4).
4. Funktioniert hinter NAT, CGNAT, Mobilfunk, HTTP-Proxys und mit wechselnden Adressen: Der Agent braucht nur ausgehend HTTPS zum Server.
5. Was heute mitgeschnitten wird, bleibt geheim, auch wenn die heutigen elliptischen Kurven später fallen, durch einen klassischen Angriff oder einen Quantencomputer (D-25).

### 5.2 Schlüssel

Jede Seite hat **einen Seed aus 32 Byte** aus `crypto/rand`. Daraus entstehen per HKDF-SHA-384 drei Schlüssel, jeder mit eigenem Label (D-10):

| Schlüssel | Verfahren | HKDF-Label | öffentlicher Teil |
|---|---|---|---|
| Signaturschlüssel 1 | ML-DSA-87 (FIPS 204, `crypto/mldsa`), privater Schlüssel aus einem Seed von 32 Byte | `rosdock/1 ml-dsa-87` | 2592 Byte |
| Signaturschlüssel 2 | ECDSA P-384 mit SHA-384 (`crypto/ecdsa`), privater Skalar abgeleitet nach FIPS 186-5, Anhang A.2.1 | `rosdock/1 ecdsa-p384` | 97 Byte (unkomprimierter Punkt) |
| Schlüssel zum Verschlüsseln | HPKE-KEM MLKEM1024-P384 (Hybrid aus ML-KEM-1024 und P-384, `crypto/hpke`), privater Schlüssel aus einem Seed von 32 Byte, den das KEM selbst per SHAKE256 zum Seed von ML-KEM-1024 (64 Byte) und zum P-384-Schlüssel erweitert (draft-ietf-hpke-pq) | `rosdock/1 kem` | 1665 Byte |

- **Zwei Signaturen, beide Pflicht.** Eine Nachricht zählt nur, wenn beide stimmen. Sie bleibt unfälschbar, solange eins der beiden Verfahren hält: ML-DSA gegen einen Quantencomputer, ECDSA P-384 für den Fall, dass Gitterverfahren schwächer sind als gedacht (D-25).
- **Hybride Verschlüsselung.** Der Inhalt bleibt geheim, solange ML-KEM-1024 oder P-384 hält.
- **Warum P-384 und nicht Ed25519 oder X25519:** Die Warnung der NSA vom 2. Dezember 2026 verlangt, EdDSA und alle elliptischen Kurven außer P-384 und P-521 zu erfassen. Das trifft Ed25519 und X25519. Als Grund nennt sie Funde von KI-Firmen, keine Quantencomputer; Einzelheiten sind nicht öffentlich (D-25).
- Ein Seed pro Seite heißt: ein Geheimnis zu schützen. Auf dem Server ist es die Datei, die später verschlüsselt als `_server/signing.key` ins Repo kommt (6.1), beim Agenten `agent.key` in seinem Datenordner.
- **Ableitung** (in A3 festgelegt, D-10): HKDF-SHA-384 mit dem Seed als Geheimnis und leerem Salt. ML-DSA-87: der private Schlüssel aus der 32-Byte-Ausgabe für `rosdock/1 ml-dsa-87`. ECDSA P-384: 56 Byte c für `rosdock/1 ecdsa-p384`, d = (c mod (n−1)) + 1 (FIPS 186-5, A.2.1). KEM: die 32-Byte-Ausgabe für `rosdock/1 kem` als privater Schlüssel von MLKEM1024-P384. ML-DSA signiert mit leerem Kontext; beide Signaturen decken dieselben Bytes ab. Feste Ergebnisse jedes Schritts, Signaturen (deterministisches ML-DSA, ECDSA nach RFC 6979) und zwei Umschläge stehen in `internal/protocol/testdata/vectors.json` (Bedrohungsmodell M-PROTO-16).

**Schlüssel-String.** Alle drei öffentlichen Schlüssel zusammen in einer Zeichenkette:

```
rosdock1:<base64url ohne Auffüllung von mldsa87_public (2592 Byte) || ecdsa_p384_public (97 Byte) || kem_public (1665 Byte)>
```

- Etwa 5800 Zeichen. Niemand kopiert ihn von Hand.
- `_agents/<agent>.pub` enthält den Schlüssel-String des Agenten (eine Zeile).
- Den Schlüssel-String des Servers holt der Agent bei der Anmeldung und prüft ihn gegen den Fingerabdruck in der Einladung (Abschnitt 5.6). Eine Variable dafür gibt es nicht (D-9).
- **Schlüssel-ID:** die ersten 16 Byte von SHA-384 über die 4354 Schlüsselbytes, in der Oberfläche als base64url (22 Zeichen). Sie wählt nur den Schlüssel aus; geprüft werden immer beide Signaturen.
- **Fingerabdruck:** alle 48 Byte von SHA-384 über die Schlüsselbytes, als base64url (64 Zeichen). Er steht in der Einladung und in der Oberfläche neben dem Serverschlüssel. Er vertritt den ganzen Schlüssel, deshalb darf sich kein zweiter Schlüssel mit demselben Wert finden lassen, auch nicht mit einem Quantencomputer; dafür ist die Schlüssel-ID mit 16 Byte zu kurz (D-26).

### 5.3 Aufbau einer Nachricht

Jede Nachricht in beide Richtungen, auch der Handshake eines Streams, nutzt diesen binären Umschlag (`Content-Type: application/octet-stream`):

```
außen (HTTP-Body)
  version      1 Byte      Protokollversion = 1
  enc          1665 Byte   gekapselter HPKE-Schlüssel (MLKEM1024-P384)
  ciphertext   Rest        HPKE-Chiffretext der inneren Nachricht

innen (Klartext nach dem Entschlüsseln)
  key ID       16 Byte     Absender
  sig_mldsa    4627 Byte   ML-DSA-87-Signatur
  sig_len      1 Byte      Länge n der ECDSA-Signatur, höchstens 104
  sig_ecdsa    n Byte      ECDSA-P-384-Signatur, ASN.1 DER
  flags        1 Byte      Bit 0 = payload ist gzip-komprimiert, alle anderen Bits müssen 0 sein
  payload      Rest        JSON in UTF-8, ggf. gzip-komprimiert

beide Signaturen über  "rosdock/1 signature" || 0x00 || flags || payload
```

- **Verschlüsselung:** HPKE (RFC 9180, `crypto/hpke`, ab Go 1.27), Modus base, KEM MLKEM1024-P384 (draft-ietf-hpke-pq), KDF HKDF-SHA384, AEAD ChaCha20-Poly1305. `info` = `rosdock/1 message`, `aad` = `rosdock/1`. ChaCha20-Poly1305 statt AES-GCM, weil `linux/arm/v6` und `linux/arm/v7` keine AES-Befehle haben (D-1); der Schlüssel mit 256 Bit reicht auch gegen einen Quantencomputer.
- **Das KEM stammt aus einem IETF-Entwurf.** Feste Testvektoren im Repo fangen jede Änderung an der Umsetzung in Go vor einem Release ab (D-25, Bedrohungsmodell M-PROTO-16).
- **Erst signieren, dann verschlüsseln.** Die Signaturen beweisen den Absender, die Verschlüsselung verbirgt Inhalt und Signaturen vor allen dazwischen.
- **Mehraufwand:** etwa 6,3 KiB pro Nachricht (1665 + 16 + 4627 + 1 + 104 + 1 Byte, dazu das AEAD-Tag mit 16 Byte). Stream-Frames tragen keine Signatur und nur das Tag (Abschnitt 5.13). Bei 1000 Agenten, Long-Poll alle 55 Sekunden und Metriken alle 60 Sekunden sind das grob 3–4 Mbit/s am Server; der Lasttest (A5) prüft das.
- **Komprimiert** werden nur `state` und `metrics`. Nachrichten mit Secrets (Auftragsinhalte, Ergebnisse, aufgedeckte Werte, Stream-Frames) werden nie komprimiert, damit ein Chiffretext höchstens die Länge seines Inhalts verrät, aber nie über die Komprimierbarkeit etwas über den Inhalt selbst (Seitenkanal wie bei CRIME oder BREACH) (D-21).

**Payload (JSON):**

```json
{
  "type": "poll",
  "from": "nas.zingst.example.org",
  "to": "server",
  "ts": "2026-12-11T09:30:00.123Z",
  "nonce": "3q2-7wAAAAAAAAAAAAAAAA",
  "reply_to": "",
  "body": { }
}
```

| Feld | Bedeutung |
|---|---|
| `type` | Nachrichtentyp (Abschnitt 5.5) |
| `from` | `server` oder der Name des Agenten; muss zum Namen der Schlüssel-ID passen |
| `to` | `server` oder der Name des empfangenden Agenten |
| `ts` | Sendezeit in UTC, ISO 8601 mit Millisekunden und `Z` |
| `nonce` | 16 zufällige Byte, base64url |
| `reply_to` | in einer Antwort: die `nonce` der beantworteten Anfrage, sonst leer |
| `body` | Inhalt, je Typ festgelegt; unbekannte Felder werden abgelehnt |

**Die Identität kommt nie aus dem Inhalt.** Absender ist die Schlüssel-ID, mit der die Signatur stimmt. `from` gibt es nur, um es dagegen zu prüfen. Datenfelder, die zufällig einen Hostnamen enthalten (z. B. `Name` aus Docker-`info`), sind Daten über den Agenten, keine Identität, und werden unter dem Agenten gespeichert, der die Nachricht signiert hat.

### 5.4 Empfang einer Nachricht

Der Empfänger prüft in dieser Reihenfolge und hört beim ersten Fehler auf. Vor Schritt 12 hat nichts eine Wirkung.

| Schritt | Prüfung | Bei Fehler |
|---|---|---|
| 1 | HTTPS (oder `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED=true`), Methode, Pfad, Größe ≤ Grenze des Endpunkts (Abschnitt 5.16), gelesen über einen begrenzten Reader | 400/413, pro IP gezählt |
| 2 | Versionsbyte = 1, Mindestlänge | 400 |
| 3 | HPKE-Entschlüsselung mit dem eigenen KEM-Schlüssel | 400, pro IP gezählt |
| 4 | Schlüssel-ID bekannt und nicht gesperrt (Server); Schlüssel-ID = fest eingetragener Serverschlüssel (Agent). Bei `enroll`: Schlüssel-ID = ID des Schlüssels im Inhalt | 401 |
| 5 | beide Signaturen: ML-DSA-87 und ECDSA P-384; scheitert eine, wird abgelehnt | 401, `warn` (begrenzt), Protokoll |
| 6 | flags gültig; entpacken mit Größengrenze | 400 |
| 7 | strenges JSON: keine unbekannten Felder, keine doppelten Schlüssel, nichts dahinter, Grenzen für Tiefe und Länge | 400 |
| 8 | `from` = Name zur Schlüssel-ID, `to` = eigener Name | **ganze Nachricht verworfen**, Protokoll `error`, Sicherheitswarnung am Agenten (5.3) |
| 9 | `ts` höchstens ±5 Minuten von der eigenen Uhr entfernt | abgelehnt; der Server vermerkt die Abweichung der Uhr am Agenten (8.1) |
| 10 | `nonce` von diesem Absender in den letzten 10 Minuten nicht gesehen | abgelehnt, Protokoll |
| 11 | `type` an diesem Endpunkt erlaubt; in einer Antwort `reply_to` = Nonce der eigenen Anfrage | abgelehnt |
| 12 | Prüfung des Inhalts je Typ (Namen, Anzahlen, Größen), Bindungen (Auftrag diesem Agenten zugestellt, Stream-Sitzung, Folgenummern) | abgelehnt, Protokoll |

Fehlerantworten auf Anfragen, die vor Schritt 5 scheitern, haben keinen Inhalt und keine Details. Bekannte Agenten, deren Anfrage später scheitert, bekommen eine verschlüsselte `error`-Antwort mit Code.

**Wiederabspielen nach einem Neustart.** Der Nonce-Speicher liegt im Arbeitsspeicher. Auch nach einem Neustart bleibt Wiederabspielen wirkungslos: Eine Antwort gilt nur für die Nonce der Anfrage, die sie nennt (Schritt 11); Lieferungen des Zustands müssen neuer sein als der gespeicherte (Abschnitt 5.10); Metriken werden über die Zeit entdoppelt; ein Ergebnis wird einmal angenommen; Aufträge entdoppelt der Agent über ihre ID (Abschnitt 5.8).

### 5.5 Endpunkte und Nachrichtentypen

| Endpunkt | Anfrage | Antwort | Abschnitt |
|---|---|---|---|
| `GET /agent/v1/server-key` | – (kein Body, nicht signiert) | öffentlicher Schlüssel-String des Servers als `text/plain` (Abschnitt 5.6) | A3 |
| `POST /agent/v1/enroll` | `enroll` | `enroll.ok` | A3 |
| `POST /agent/v1/poll` | `poll` | `poll.ok` | A3 |
| `POST /agent/v1/state` | `state` | `state.ok` | A3 (Objekt `host` aus Docker `info` und `version`, D-58), A4 (alle Daten) |
| `POST /agent/v1/metrics` | `metrics` | `metrics.ok` | A5 |
| `POST /agent/v1/jobs/payload` | `job.payload.request` | `job.payload` | B2 |
| `POST /agent/v1/jobs/log` | `job.log` | `job.log.ok` | B2 |
| `POST /agent/v1/jobs/result` | `job.result` | `job.result.ok` | A4 (Aufdecken), B2 |
| `GET /agent/v1/stream` (WebSocket) | `stream.open`, dann Frames | `stream.accept`, dann Frames | B6 |

Auftrags-IDs stehen nur im signierten Inhalt, nie im Pfad.

### 5.6 Anmeldung eines Agenten

```
Admin / Ansible                    Server                                   Agent (erster Start)
  Agent "nas" anlegen ─────────▶  Einladung: ID, SHA-256(Token), Name,
                                   15 Min., einmal gültig
  ◀── Einladungs-Token (enthält den Fingerabdruck des Serverschlüssels) ──
  Agent starten mit ROSDOCK_AGENT_SERVER_URLS, _INVITE_TOKEN_FILE ─────────────────────────▶
                                                                            Seed → agent.key (0600)
                                  ◀── GET /agent/v1/server-key
                                  ── Schlüssel-String des Servers ─────────▶
                                                                            SHA-384 = Fingerabdruck?
                                                                            nein: nächste Adresse
                                                                            ja: in agent.json festhalten
                                  ◀── enroll {invite_token, public_key, version, platform}
                                      signiert mit den neuen Schlüsseln, verschlüsselt an den festgehaltenen Serverschlüssel
                                   prüft Token (Hash, gleichbleibende Laufzeit),
                                   nicht abgelaufen, nicht benutzt, Name;
                                   speichert Schlüssel, committet _agents/nas.pub,
                                   Protokoll agent.enrolled
                                  ── enroll.ok {agent, key_id, poll_timeout_seconds} ──▶
                                                                            speichert Namen in agent.json
```

- **Einladungs-Token:** `rdi1.<id>.<geheimnis>.<fingerabdruck>`; ID 16 zufällige Byte, Geheimnis 32 zufällige Byte, Fingerabdruck des Serverschlüssels (Abschnitt 5.2), alles base64url, etwa 140 Zeichen. Der Server speichert nur die ID und SHA-256 des ganzen Tokens (5.11), den Agentnamen, den Zweck (`new` oder `replace`), Ablauf und Ersteller.
- **Der Serverschlüssel kommt mit der Einladung** (D-9). Der Agent holt den ganzen Schlüssel-String über `GET /agent/v1/server-key` und nimmt ihn nur an, wenn sein SHA-384 dem Fingerabdruck gleicht. Sonst schreibt er eine `error`-Zeile und versucht die nächste Adresse (Abschnitt 5.15).
- **Festhalten:** Der Agent speichert den angenommenen Schlüssel-String in `agent.json`, bevor er `enroll` schickt. Ab dann nutzt er nur diesen Schlüssel. Er ändert sich nur durch einen Auftrag zum Schlüsselwechsel (Abschnitt 5.14); keine Variable und keine Datei im Repo kann ihn ändern (Bedrohungsmodell A5).
- Das Token reist nur im verschlüsselten, signierten `enroll`. Wer dazwischen sitzt, kann es weder lesen noch an einen anderen Schlüssel binden (D-8).
- **Wiederholung:** Geht `enroll.ok` verloren, schickt der Agent `enroll` mit demselben Schlüssel noch einmal. Der Server antwortet erneut, wenn die Einladung von genau diesem Schlüssel eingelöst wurde, sonst 401.
- Nach der Anmeldung beachtet der Agent das Token nicht mehr und schreibt beim Start eine `warn`-Zeile, solange die Variable noch gesetzt ist (5.4). Seine Datei darf dann fehlen: Eine fehlende Token-Datei ist nach der Anmeldung kein Fehler (D-51).
- **Adresse vor dem Namen** (D-58): In `enroll` ist `from` leer, weil der Agent seinen Namen erst aus `enroll.ok` erfährt; die Antworten des Servers tragen in `to` die Schlüssel-ID des Agenten, die er statt eines Namens prüft.
- **Eine neue Einladung** für einen Agenten, der sich nie angemeldet hat, beendet seine älteren Einladungen; ein angemeldeter Agent bekommt 409, ein gesperrter braucht `replace` (D-50).
- Ein verlorener Datenordner heißt: verlorener Agentschlüssel. Der Agent braucht dann eine neue Einladung mit Zweck `replace` (Abschnitt 5.14).

### 5.7 Long-Poll

- Der Agent schickt `poll` mit `acks` (seit dem letzten Poll erhaltene Auftrags-IDs), `state_seq` und einem kurzen Status (Docker erreichbar, Version, Füllstand des Puffers). In A3 enthält der Inhalt den Status, die benutzte Serveradresse sowie Epoche und Folgenummer des letzten Zustands; `acks` und die Auftragsbeschreibungen in `poll.ok` kommen mit den Aufträgen in A4 (D-54), der Füllstand des Puffers mit den Metriken in A5.
- Der Server antwortet **sofort**, wenn er Aufträge anbieten kann oder sich eine Vorgabe geändert hat, sonst nach `ROSDOCK_AGENT_POLL_TIMEOUT_SECONDS` (Standard 55) mit einem leeren `poll.ok`.
- `poll.ok` enthält: `jobs` (Kurzbeschreibungen, Abschnitt 5.8), `resync_state` (vollen Stand schicken), `metrics_backfill` (erlaubte Pakete pro Minute, Abschnitt 5.11) und `poll_timeout_seconds`.
- Nach dem Empfang von Aufträgen pollt der Agent sofort wieder und quittiert sie in `acks`.
- **Ein offener Poll pro Agent.** Ein neuer Poll beantwortet den alten mit einer leeren Antwort.
- Jede geprüfte Nachricht zählt als Kontakt (6.23). Der letzte Kontakt liegt im Arbeitsspeicher und wird nur bei einem Wechsel des Erreichbarkeitszustands geschrieben.

### 5.8 Aufträge

**Zwei Klassen** (D-4):

| Klasse | Arten | Regeln |
|---|---|---|
| `queued` | `stack.deploy`, `stack.remove`, `agent.configure`, `agent.update`, `server_key.rotate` | laufen über die Warteschlange mit Richtlinien, Zeitfenstern, Standorten, Wellen und Grenzen (6.10); Ablauf: Ende des Zeitfensters, sonst 24 Stunden, nachdem der Auftrag bereit wurde (O-3) |
| `direct` | `reveal`, `logs.open`, `exec.open`, `container.start`, `container.stop`, `container.restart`, `container.remove`, `volume.remove`, `image.remove`, `network.remove`, `prune.preview`, `prune.run`, `adopt.scan`, `adopt.read` | sofort, signiert, im Protokoll (`reveal` ohne Werte, D-31); Ablauf nach 2 Minuten; ohne Zeitfenster und Pausen; ein direkter Auftrag, der Container eines Stacks ändert, während dort ein Auftrag der Warteschlange läuft, wird mit `stack.busy` abgelehnt |

**Kurzbeschreibung** (in `poll.ok`): `id` (128 Bit, zeitlich sortierbar, Aufbau wie UUIDv7), `class`, `kind`, `stack` (falls vorhanden), `params` (klein, nie geheim), `created`, `expires`.

**Lebenslauf auf dem Server:**

```
queued ──(Richtlinie erlaubt)──▶ ready ──▶ offered ──(Quittung)──▶ acked ──(job.log / Ergebnis)──▶ running ──▶ succeeded | failed
   │                               │          │
   └──────── cancelled ◀───────────┴──────────┴──▶ expired (vor `expires` nicht quittiert)
```

- Angebotene, aber nicht quittierte Aufträge werden mit dem nächsten Poll erneut angeboten, bis sie ablaufen.
- **Auf dem Agenten:** empfangen → ID in `jobs.json` schreiben → quittieren → ausführen → Ergebnis. Eine ID, die schon in `jobs.json` steht, wird erneut quittiert, aber nie erneut ausgeführt. IDs bleiben in `jobs.json`, bis ihr `expires` vorbei ist.
- Ein Auftrag, der lief, als der Agent stoppte, meldet nach dem Neustart `interrupted` und wird **nicht** wiederholt (1.2). Wie es weitergeht, entscheidet ein Mensch.
- Ein Auftrag pro Stack gleichzeitig, geprüft auf Server und Agent.
- Der Agent lehnt einen Auftrag ab, dessen `expires` in der Vergangenheit liegt (`rejected: expired`).
- Ausrollen nutzt nie `--remove-orphans` oder `-v`. `stack.remove` führt `down` ohne `-v` aus (6.9).

### 5.9 Inhalt von Aufträgen

Die Kurzbeschreibung von `stack.deploy` nennt nur Stack und Commit. Den Inhalt holt der Agent mit `job.payload.request`. Der Server **erzeugt ihn erst auf Anfrage**: die Dateien des Stacks zu diesem Commit aus den Git-Objekten, dazu die aus den Secrets zusammengesetzte `.env` (6.8). Entschlüsselte Secrets gibt es nur im Arbeitsspeicher und in der verschlüsselten Nachricht; sie landen nie in der Datenbank, einem Job-Log oder auf der Platte des Servers (D-20).

Inhalt von `job.payload`: Liste der Dateien (Pfad relativ zum Stack, Modus `0644`/`0755`/`0600`, Inhalt base64, SHA-256), die zusammengesetzte `.env`, Secrets als Dateien, ggf. eine `config.json` für Registries, die auszuführenden Compose-Schritte.

### 5.10 Lieferungen des Zustands

- **Voller Stand** beim Start des Agenten und auf `resync_state`: `{"mode":"full","epoch":"<zufällig>","seq":1,"collected":"…","objects":{…}}`. Objekte: `host`, `containers`, `networks`, `volumes`, `images`, `stacks` (ausgerollte Dateien mit Prüfsummen, Grundlage für 6.3), `disk_usage`, `settings` (Spiegel der wirksamen Einstellungen des Agenten, ohne Secrets).
- **Änderungen** danach: `{"mode":"delta","epoch":"…","base_seq":41,"seq":42,"upsert":{…},"delete":{…}}`.
- Der Server übernimmt eine Änderung nur, wenn `epoch` und `base_seq` zu seinem gespeicherten Stand passen, sonst antwortet er mit `state.ok` und `resync: true`. Einen vollen Stand nimmt er nur an, wenn `collected` neuer ist als der gespeicherte. Wiederabgespielte Lieferungen ändern daher nichts.
- Alles wird unter dem Agenten gespeichert, der die Nachricht signiert hat (5.3). Die Werte hat der Agent bereits verdeckt (`***`).

### 5.11 Metriken und Nachlieferung

- Host-Werte im Takt (`ROSDOCK_CORE_METRICS_INTERVAL_SECONDS`, Standard 60). Container-Werte fasst **der Agent** zu 5-Minuten-Mittel und -Maximum zusammen, bevor er sie puffert und schickt (D-22).
- Nicht gesendete Werte hält der Agent im Ringpuffer und schickt sie, älteste zuerst, in Paketen.
- `poll.ok` sagt jedem Agenten, wie viele Pakete zum Nachliefern er pro Minute schicken darf. Liefern viele Agenten gleichzeitig nach, senkt der Server die Rate (7). Aktuelle Werte sind immer erlaubt.
- Der Server speichert Werte so, dass Wiederholungen nichts ändern: Ein doppelter Wert (gleicher Agent, gleiche Reihe, gleiche Zeit) wird übergangen.

### 5.12 Job-Logs, Ergebnisse, Aufdecken

- `job.log`: `{"job","seq","stream":"stdout|stderr|rosdock","text"}`; `text` enthält höchstens 64 KiB rohe Ausgabe, und der Agent teilt die Ausgabe so auf, dass die kodierte Nachricht höchstens 128 KiB groß ist, weil ein Steuerzeichen in JSON 6 Byte braucht (Abschnitt 5.16); höchstens 16 MiB pro Auftrag (danach mit Hinweis abgeschnitten). Angenommen nur für einen Auftrag, der diesem Agenten zugestellt wurde und noch nicht beendet ist. Gespeichert als `jobs/<id>.log`, am Ende mit gzip gepackt, live an die Oberfläche gestreamt.
- `job.result`: `{"job","status":"succeeded|failed|rejected|interrupted","code","params","steps","data"}`. Genau einmal angenommen, nur von dem Agenten, dem der Auftrag zugestellt wurde.
- **Aufdecken** (6.18): Die Anfrage des Browsers wartet, bis das `job.result` des Agenten da ist (höchstens bis zum Ablauf des Auftrags). `data` enthält die Klartextwerte. Der Server reicht sie an genau diese Anfrage des Browsers weiter, mit `Cache-Control: no-store`, behält nichts und loggt nichts. Ins Protokoll kommt ein Eintrag ohne Werte: wer, wann, bei welchem Agenten und Container (D-31).

### 5.13 Streams (Logs und Shell)

```
Browser                         Server                                   Agent
POST …/exec ──────────────▶  direkter Auftrag exec.open {session, …},
◀── {session, ticket} ──────  einmal gültiges Ticket für den Browser
WS /api/streams/{session} ─▶  (erste Nachricht: Ticket)
                              ── poll.ok {exec.open} ──────────────────▶
                              ◀── WS /agent/v1/stream: stream.open {job, session, enc_a}   (signiert, verschlüsselt)
                              prüft: Auftrag diesem Agenten zugestellt, Art, nicht abgelaufen,
                              Sitzung noch nicht offen, ≤ ROSDOCK_AGENT_EXEC_MAX_SESSIONS
                              ── stream.accept {session, enc_s} ──────────────────────────▶ (signiert, verschlüsselt)
◀════ Klartext über TLS ═════▶  leitet durch ◀════ Frames, HPKE-Kontext je Richtung ═══▶
```

- Der Handshake ist signiert (6.20). Jede Seite richtet einen HPKE-Kontext zum festen KEM-Schlüssel der anderen Seite ein (`enc_a`, `enc_s`, MLKEM1024-P384). Jeder Frame ist in seinem Kontext verschlüsselt und authentisiert; die Folgenummer steckt implizit darin (RFC 9180, Abschnitt 5.2). Ein Frame trägt nur das Tag mit 16 Byte, keine Signatur. Ein verlorener, doppelter oder umsortierter Frame scheitert und schließt den Stream. So ist jeder Frame geschützt, wie 5.3 es verlangt, nicht nur der Handshake (D-6).
- Inhalt eines Frames: 1 Byte Typ (`data`, `resize`, `exit`, `error`, `close`) + Daten, höchstens 64 KiB.
- WebSocket-Ping alle 20 Sekunden (3). Grenzen: `ROSDOCK_AGENT_EXEC_IDLE_TIMEOUT_MINUTES` (Standard 15), `ROSDOCK_AGENT_EXEC_MAX_SESSIONS` (Standard 3), geprüft vom Server.
- Abmelden, Sperren des Agenten und Ablauf der Sitzung schließen sofort alle Streams.
- Der Server leitet nur durch; er speichert und loggt keine Inhalte von Streams (5.11).

### 5.14 Sperren, Ersetzen, Wechsel des Serverschlüssels

- **Sperren:** Schlüssel aus dem Vertrauensstand löschen, das Löschen von `_agents/<agent>.pub` committen, den offenen Poll beantworten, alle Streams schließen, alle Aufträge des Agenten abbrechen. Danach ist seine Schlüssel-ID unbekannt (401). Wirkt sofort (5.3).
- **Ersetzen:** sperren wie oben, dann eine neue Einladung mit Zweck `replace` für denselben Namen (6.12).
- **Wechsel des Serverschlüssels** (B7): Ein Auftrag `server_key.rotate`, signiert mit dem **alten** Schlüssel, bringt den neuen Schlüssel-String. Der Agent speichert ihn in `agent.json` und nutzt ab dann nur noch ihn. Die Oberfläche warnt, bis jemand den Wechsel bestätigt (5.4). Neue Einladungen tragen den Fingerabdruck des neuen Schlüssels.

### 5.15 Verbindung und Serveradressen

- Neu verbinden: wachsende Wartezeit mit vollem Zufall, ab 1 Sekunde, höchstens 60 Sekunden (3).
- Zufällige Verzögerung von 0–10 Sekunden beim Start des Agenten (7).
- Zeitlimit des HTTP-Clients = Wartezeit des Long-Polls + 15 Sekunden. `HTTPS_PROXY` und `NO_PROXY` werden beachtet.
- Nur HTTPS. `http://` nur mit `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED=true`, mit einer `warn`-Zeile beim Start und jede Stunde und einer Warnung in der Oberfläche.
- **Zertifikatsprüfung aus** (D-30): Mit `ROSDOCK_AGENT_INSECURE_TLS_ENABLED=true` prüft der Agent das Zertifikat des Servers nicht, etwa für `https://192.168.88.1` mit einem selbst signierten Zertifikat am Reverse-Proxy. Es geht kein Schutz verloren: Jede Nachricht ist mit dem festgehaltenen Serverschlüssel signiert und verschlüsselt, und die Anmeldung prüft den Fingerabdruck (Abschnitt 5.6). Wer dazwischen sitzt, sieht zusätzlich Pfade, Größen und Zeiten und kann blockieren. `warn`-Zeile beim Start und jede Stunde, Warnung am Agenten in der Oberfläche. Eine eigene CA (`ROSDOCK_AGENT_SERVER_CA_FILE`, O-2) ist der sauberere Weg.

**Mehrere Serveradressen** (D-23). Beispiel: Die Oberfläche liegt unter `rosdock.example.com`; Agenten können ihre Daten zusätzlich über `rosdock.vpn-2.example.de`, `rosdock.vpn2.fritz.box` oder `https://192.168.88.1` abliefern, je nachdem, was sie erreichen.

- `ROSDOCK_AGENT_SERVER_URLS` ist eine geordnete Liste mit einer oder mehreren Adressen, die bevorzugte zuerst. In 5.4 heißt sie `ROSDOCK_AGENT_SERVER_URL`; sie wird umbenannt, weil Listen im Plural stehen (4.4 Regel 4, D-24).
- Der Agent nimmt die erste Adresse, die funktioniert. Scheitert eine Anfrage (Verbindung, TLS, Zeitlimit, HTTP 502/503/504 von einem Proxy), wechselt er zur nächsten. Nach der letzten wartet er wie oben und beginnt wieder mit der ersten.
- Solange er eine Ausweichadresse nutzt, versucht er alle 5 Minuten die Adressen davor und wechselt zurück, sobald eine funktioniert.
- Immer nur eine Adresse: Long-Poll, Lieferungen und Streams eines Agenten laufen alle über die gerade genutzte. Ein Wechsel öffnet einen neuen Poll; der Server beantwortet den alten (Abschnitt 5.7).
- **Die Sicherheit hängt nicht an der Adresse.** Jede Nachricht ist mit dem fest eingetragenen Serverschlüssel signiert und verschlüsselt (Abschnitte 5.2, 5.3). Eine falsche oder gekaperte Adresse, etwa ein gefälschter Name im Heimnetz, kann einen Agenten aufhalten, aber nichts lesen oder fälschen; der Agent wechselt dann zur nächsten Adresse. Bei der Anmeldung übernimmt der Fingerabdruck aus der Einladung diese Rolle: Ein Serverschlüssel, der nicht passt, wird nicht festgehalten (Abschnitt 5.6). Jede Adresse braucht trotzdem HTTPS. TLS macht der Reverse-Proxy; für Adressen ohne öffentliches Zertifikat siehe `ROSDOCK_AGENT_INSECURE_TLS_ENABLED` unten und O-2.
- Der Agent meldet die genutzte Adresse in jedem `poll`. Der Server speichert sie bei einem Wechsel, die Oberfläche zeigt sie am Agenten. Der Agent loggt einen Wechsel mit `info`.
- Auf dem Server enthält `ROSDOCK_AGENT_SERVER_URLS` (gleicher Name, gleiche Bedeutung, 4.4 Regel 9) die Standardliste für Einladungen: Sie steht im Befehl zum Kopieren (6.12) und in der Antwort der API auf eine Einladung. Im Dialog der Einladung lässt sich die Liste für einen Agenten ändern; spätere Änderungen laufen über die Einstellungen des Agenten (6.13).

**Zwei Ports** (D-28). TLS macht der Reverse-Proxy; beide Ports sprechen reines HTTP und sind nur für ihn erreichbar.

- **Port für die Oberfläche** `ROSDOCK_HTTP_PORT`: Oberfläche, `/api`, `/api/v1`, `/healthz` und die Endpunkte der Agenten `/agent/v1/`. Agenten können also auch über die normale Adresse der Oberfläche liefern.
- **Port für Agenten** `ROSDOCK_HTTP_AGENT_PORT` (freiwillig): nur `/agent/v1/`. Er hat einen eigenen Router ohne jede andere Route: keine Anmeldeseite, keine Oberfläche, keine API, egal welchen Namen eine Anfrage trägt. Jeder andere Pfad antwortet 404.
- **Mehrere Endpunkte für Agenten:** Der Reverse-Proxy nimmt die Agenten-Adressen an (VPN-Namen, `fritz.box`-Namen, LAN-Adressen wie `192.168.88.1`), macht TLS und leitet sie an den Port für Agenten weiter. Selbst eine falsche Regel am Proxy kann die Oberfläche unter einer Agenten-Adresse nicht zeigen.
- **Beispiel:** `rosdock.example.com` → Port für die Oberfläche; `rosdock.vpn2.fritz.box` und `192.168.88.1` → Port für Agenten. Liste beim Agenten: `https://rosdock.vpn2.fritz.box, https://192.168.88.1, https://rosdock.example.com`. Die Dokumentation zeigt das für jeden unterstützten Reverse-Proxy.
- **Warum nicht nur nach Namen:** Die Kopfzeile `Host` wählt der Aufrufer selbst. Wer eine Agenten-Adresse erreicht, könnte sonst den Namen der Oberfläche verlangen und bekäme die Oberfläche. Nur ein eigener Router trennt.

**Adresse der Oberfläche** (D-29). `ROSDOCK_HTTP_UI_URL` enthält die Adresse der Oberfläche und ist Pflicht.

- Auf dem Port für die Oberfläche muss jede Anfrage außer `/healthz` und `/agent/v1/` diesen Namen im `Host` tragen, sonst 421. Der Reverse-Proxy reicht den ursprünglichen `Host` weiter, wie Traefik, Caddy und Nginx Proxy Manager es von sich aus tun. `X-Forwarded-Host` wird nie benutzt: Ein Proxy kann einen Wert durchreichen, den der Client gesetzt hat.
- Der `Origin` des Browsers muss dieser Adresse gleichen. Eine fremde Seite, die ihren eigenen Namen auf den Server zeigen lässt (DNS-Rebinding), bekommt so nichts.
- `/healthz` bleibt für die Gesundheitsprüfung des Containers erreichbar (`localhost`). Pfade der Agenten schützen ihre Schlüssel, nicht der Name; Agenten dürfen also jeden Namen nutzen, der zum Port für die Oberfläche führt.

### 5.16 Grenzen

Anfangswerte. Sie werden in A3 zu Konstanten und im Lasttest (A5) überprüft.

| Was | Grenze |
|---|---|
| Anfrage `enroll`, `poll`, `job.payload.request` | 32 KiB (davon etwa 6,3 KiB Umschlag; `enroll` trägt zusätzlich den Schlüssel-String des Agenten mit etwa 5,8 KiB) |
| Antwort `GET /agent/v1/server-key` | 8 KiB |
| Antwort `poll.ok` | 1 MiB |
| `state` | 8 MiB übertragen, 32 MiB entpackt |
| `metrics` | 1 MiB übertragen, 4 MiB entpackt |
| Antwort `job.payload` | 32 MiB; Dateien aus dem Repo je 1 MiB, 16 MiB pro Stack |
| `job.log` | 128 KiB pro kodierter Nachricht (`text` höchstens 64 KiB rohe Ausgabe; der Agent teilt früher, wenn das Maskieren in JSON die Grenze überschreiten würde); 16 MiB pro Auftrag |
| `job.result` | 1 MiB |
| Stream-Frame | 64 KiB |
| Anfragen pro Agent | 10 pro Sekunde, Spitze 30 (Lieferungen); ein offener Poll |
| Anfragen ohne gültige Signatur | Fehlschläge gezählt pro IPv4-Adresse oder IPv6-/64 (2 pro Sekunde, Spitze 120) und insgesamt (50 pro Sekunde, Spitze 2000); darüber 429 vor jeder Entschlüsselung. Bewusst großzügig: hinter Carrier-Grade-NAT teilen sich viele Agenten eine Adresse (D-59) |
| WebSocket-Handshake | 10 Sekunden bis `stream.open`, sonst geschlossen |
| HTTP | `ReadHeaderTimeout` 10 s, Kopfzeilen 16 KiB |

### 5.17 Versionen

- Das Versionsbyte des Umschlags ändert sich nur bei einem inkompatiblen Format.
- Version 1 ist von Anfang an post-quanten-sicher (D-25). Es gibt keine ältere Version, mit der sie verträglich bleiben müsste.
- **Ein Server muss das Protokoll der vorigen Server-Version annehmen.** Agenten werden nach dem Server aktualisiert, und zwar über den Server; sie müssen den Update-Auftrag also noch empfangen können (6.9).
- Der Agent meldet Version und Plattform in jedem `poll`. Die Oberfläche warnt, wenn Agent und Server verschiedene Versionen haben.

---

## 6. Datenmodell

### 6.1 Repo

Der Aufbau folgt 6.1. Zusätzliche Regeln:

- **Namen:** Ordner der obersten Ebene sind Agentnamen (DNS-Namen in Kleinbuchstaben nach RFC 1123, höchstens 253 Zeichen) oder reservierte Namen mit `_` am Anfang. Stack-Ordner passen auf `^[a-z0-9][a-z0-9_-]{0,62}$`. Der Stack-Name `rosdock` ist für den Agenten selbst reserviert, der Name aus `ROSDOCK_CORE_HOST_NAME` für den Host des Servers.
- **Nur reguläre Dateien:** Der Server liest Inhalte des Repos aus den **Git-Objekten eines festen Commits** (`git ls-tree -z`, `git cat-file --batch`), nicht aus dem Arbeitsverzeichnis. Einträge mit Modus `120000` (Symlink) oder `160000` (Submodul) werden abgelehnt; Größengrenzen pro Datei und pro Stack (Abschnitt 5.16).
- **`_agents/<agent>.pub`:** der Schlüssel-String des Agenten (Abschnitt 5.2). Er spiegelt den Vertrauensstand in der Datenbank (Abschnitt 6.3).
- **`_server/signing.key`** (ab B3): der Seed des Servers, mit sops verschlüsselt. Wird nur geholt, wenn lokal keiner liegt (6.8).
- **Commits:** ein Commit pro Aktion (6.1), Nachrichten wie in 6.2. Autor wie in 5.2, Committer immer `rosdock-bot`.

### 6.2 `_rosdock.yml`

Ebenen: global (`/_rosdock.yml`), Standort (Block `sites.<standort>` in der globalen Datei), Agent (`<agent>/_rosdock.yml`), Stack (`<agent>/<stack>/_rosdock.yml`). Die spezifischere Ebene gewinnt. Eingelesen mit `internal/yamlx` (Grenzen wie in 5.6); unbekannte Schlüssel werden mit Zeilennummer abgelehnt.

Schlüssel, die der Auftrag nennt:

| Schlüssel | Ebenen | Abschnitt |
|---|---|---|
| `deploy` (`repo`, `window`, `days`, `timezone`) | alle | 6.10 |
| `sites` (`agents`, `parallel`, `canary`) | global | 6.10 |
| `assignments` | global | 6.7 |
| `timezone` | Standort, Agent | 8.1 |
| `auth_providers` | global, Agent | 6.15 |
| `network_colors` | global, Agent | 6.21 |
| `redact_patterns` (nur Ergänzungen; die eingebauten Muster lassen sich nicht entfernen) | global, Agent | 6.18 |
| `metrics.thresholds` | global, Standort, Agent | 6.22 |
| `prometheus` (`host_match`, `panels`) | global, Standort, Agent | 6.22 |
| `machines` | global, Standort | 6.24 |
| `machine` | Agent | 6.24 |
| `ip_plan` (`forbidden_cidrs`, `legacy_network`, `stack_cidr`, `stack_reserved_cidrs`, `purposes`) | global | 2.1, D-92 |
| `graph` (`collapse_networks_at`, `lines_max_members`) | global | 2.1, D-92 |
| `internet` (`inbound`, `outbound`) | global, Standort, Agent | D-66, D-119 |
| `vpn_cidrs` | global, Standort, Agent | 6.19, D-81 |
| `proxies` | Agent | 6.15, D-81 |
| `ignore` (`networks`, `containers`) | global, Agent | 6.19, D-81, D-118 |

Schlüssel, die der Auftrag ohne Namen erwähnt (VPN-Bereiche für WireGuard 6.19, ausgeblendete Funde für Netze 6.19, Stummschalten 6.23, Reverse-Proxy eines Hosts 6.15), bekommen ihren Namen in dem Abschnitt, der sie baut, nach Rückfrage. Bisher benannt: `mute` (A3, D-49); `internet`, `vpn_cidrs`, `proxies`, `ignore.networks` und `registries` (A4, D-66, D-75, D-81); `ignore.containers` (A4.3, D-118); `ip_plan` und `graph` (A4.2, D-92) und `updates` (A4.4, D-129) für das, was 4.4 als Variablen nannte.

### 6.3 Vertrauensstand und Änderungen aus dem Remote

Manche Inhalte des Repos entscheiden darüber, **wem vertraut wird**. Eine Änderung daran aus dem Git-Remote wirkt nicht von selbst (D-2):

| Inhalt | Änderung aus dem Remote | wirkt |
|---|---|---|
| `_agents/<agent>.pub` gelöscht | Sperren | **sofort** (sichere Richtung) |
| `_agents/<agent>.pub` neu oder geändert | neuer oder getauschter Agent-Schlüssel | erst nach Bestätigung |
| age-Empfänger in `.sops.yaml` | jede Änderung der Empfänger | erst nach Bestätigung; ein klassischer Empfänger kann nie angenommen werden (Abschnitt 8.3) |
| `deploy` auf irgendeiner Ebene | Wechsel zu `manual` | sofort (sichere Richtung) |
| `deploy` auf irgendeiner Ebene | jede andere Änderung | erst nach Bestätigung |
| `_server/signing.key` | geändert, während lokal ein Schlüssel liegt | nie; Warnung (6.8) |

- Den **angenommenen Stand** hält der Server in der Datenbank (`trusted_agent_keys`, `trusted_recipients`, `trusted_deploy_policies`). Beim Verschlüsseln gibt er sops immer die angenommenen Empfänger ausdrücklich mit; die Warteschlange nutzt immer die angenommenen Richtlinien.
- Eine erkannte Änderung wird zur **offenen Änderung** mit Commit und Diff. Die Oberfläche zeigt sie als Warnung. *Annehmen* (mit erneuter Bestätigung, 5.2) macht sie zum angenommenen Stand; *Ablehnen* schreibt einen Commit, der den angenommenen Stand wiederherstellt (O-9).
- Änderungen über die Oberfläche oder die API von rosdock gelten durch die Aktion selbst als angenommen.
- **Wiederherstellung** (leere Datenbank, Repo vorhanden): Der Stand im Repo wird einmal angenommen, mit dem Ereignis `trust.imported` auf Stufe `warn` und einer Warnung in der Oberfläche.

### 6.4 Datenbank des Servers (SQLite)

`modernc.org/sqlite`, WAL, eine einzige schreibende Goroutine. Zeiten werden in UTC als ISO 8601 mit `Z` gespeichert (8.1). Ausnahme: Die Metrik-Tabellen speichern Unix-Sekunden als Zahl (O-4). **Kein Secret, kein Passwort, kein Token und kein privater Schlüssel wird je gespeichert** (5.11); wo angegeben, nur Hashes.

| Tabelle | Inhalt (wichtige Spalten) | Abschnitt |
|---|---|---|
| `agents` | Name, Schlüssel-ID und Schlüssel-String des **angenommenen** Schlüssels (der Vertrauensstand für Agentschlüssel, D-57), angemeldet/angelegt, angelegt von, gesperrt, Erreichbarkeit, letzter Kontakt (bei Zustandswechsel), genutzte Serveradresse (bei Wechsel), Version, Plattform, Docker antwortet, Abweichung der Uhr, Sicherheitswarnung (Code, Zeit) | A3 |
| `invites` | ID, SHA-256 des Tokens, Agentname, Zweck, Ablauf, angelegt von, eingelöst am, eingelöst mit Schlüssel-ID | A3 |
| `trusted_recipients`, `trusted_deploy_policies` | angenommener Vertrauensstand (Abschnitt 6.3); für Agentschlüssel steht er in `agents` (D-57) | B3, B4 |
| `pending_trust_changes` | Art, Bereich, alt, neu, Commit, erkannt, entschieden, von, Entscheidung | A3 |
| `sessions` | SHA-256 der Sitzungs-ID, Name, angelegt, zuletzt gesehen, bestätigt bis. Das CSRF-Token wird per HMAC aus der Sitzungs-ID abgeleitet und nicht gespeichert | A2 |
| `auth_state` | Salz für ein als Klartext gesetztes Passwort, Fingerabdruck der Anmeldeeinstellungen (eine Änderung beendet alle Sitzungen), zuletzt genutzter TOTP-Zeitschritt | A2 |
| `api_tokens` | ID, Name, SHA-256 des Geheimnisses, Rechte, Rahmen (Standorte, Namensmuster), erlaubte Bereiche, Ablauf (NULL: nie, D-113, Migration 5), angelegt, angelegt von, zuletzt genutzt, gesperrt | A3 |
| `audit` | Zeit, Stufe, Ereigniscode, Parameter (JSON, nie geheim), Agent, Stack, Container, Auslöser, Grund, Ergebnis, Commit, Digests, Auftrags-ID | A2 |
| `host_snapshots` | Agent, Epoche, Folgenummer, gesammelt, empfangen, Schnappschuss (gzip-JSON, verdeckt) | A3/A4 |
| `jobs` | ID, Klasse, Art, Agent, Stack, Parameter (nie geheim), Commit, Auslöser, Grund, Status, Zeitpunkte, Ablauf, Welle, Ergebniscode, Ergebnis (nie geheim), Log-Datei | A3 |
| `container_history`, `host_gaps` | Starts, Stopps und Entfernen von Containern nach Agent und Name, mit Exit-Code; Zeiten, in denen ein Host nicht erreichbar war (D-78) | A4.1 |
| `queue_pauses`, `waves`, `wave_members` | Zustand der Warteschlange (6.10) | B4 |
| `image_checks` | eine Zeile je geprüfter Referenz (ein Image oder die Basis eines selbst gebauten): der Digest unter dem Tag und seit wann, der höhere Tag und seit wann, letzte Prüfung, Fehlercode, das Baudatum einer Basis mit dem Digest, zu dem es gehört, die lokalen Digests, die die Prüfung kannte, wann ein Container sie zuletzt brauchte; Zeilen, die 30 Tage niemand braucht, werden gelöscht (Migration 7, `docs/updates.de.md`) | A4.4 (D-129) |
| `series` | Zahl-ID pro (Agent) und (Agent, Containername) für Metriken | A5 |
| `metrics_host_YYYYMMDD`, `metrics_container_YYYYMMDD` | eine Tabelle pro Tag, eine Zeile pro Reihe und Zeitpunkt, Werte als Spalten (6.22) | A5 |
| `repo_state` | nicht nötig: Stände und ausstehende Pushs sind Refs des Repos, letzter Abruf und sein Ergebnis stehen im Speicher und werden beim Start neu geholt (D-57) | – |
| `findings` | Agent, Code, Art und Name des Objekts, Stufe, Parameter (JSON, nie geheim), zuerst gesehen, zuletzt gesehen (D-120) | A4.3.2 |
| `kv` | kleine Zustände des Servers, z. B. „age-Schlüssel gesichert“ bestätigt | A3 |

Fehlversuche und Sperren bei der Anmeldung, der Nonce-Speicher und die Zeitgeber für Schwellen-Funde liegen **im Arbeitsspeicher**.

### 6.5 Datenordner des Servers (`ROSDOCK_CORE_DATA_DIR`)

| Pfad | Inhalt | Modus |
|---|---|---|
| `rosdock.db` (+ `-wal`, `-shm`) | Datenbank | 0600 |
| `keys/server.key` | Seed des Servers (bis B3 die einzige Kopie) | 0600, Startabbruch, wenn Gruppe oder andere irgendeinen Zugriff haben |
| `keys/age.key` | age-Schlüssel, falls rosdock ihn erzeugt hat (6.8): eine Post-Quanten-Identität `AGE-SECRET-KEY-PQ-1…` (Abschnitt 8.3) | 0600, gleiche Prüfung |
| `repo/` | das **bare** Repo, ohne Arbeitsverzeichnis (D-56) | 0700 |
| `jobs/<id>.log.gz` | Job-Logs | 0600 |
| `tmp/` | temporäre Dateien, z. B. Stack-Dateien für `docker compose config` | 0700, beim Start geleert |
| `home/` | `HOME` für git und sops: leer bis auf `hooks/`, den leeren Ordner für `core.hooksPath`; alles andere bricht den Start ab, damit keine `.netrc` und keine `.gitconfig` gelesen wird (D-56) | 0700 |
| `admin.sock` | Admin-Socket (Abschnitt 7.6) | 0600 |

### 6.6 Datenordner des Agenten

Der Ordner `/opt/rosdock/data` auf dem Host, eingebunden als `./data:/data` (D-91). **Er darf nicht in `ROSDOCK_DOCKER_STACKS_DIR` liegen, und der Stack-Ordner nicht darin.** Der Agent prüft das beim Start und startet sonst nicht (D-19).

| Pfad | Inhalt | Modus |
|---|---|---|
| `agent.key` | Seed | 0600 |
| `agent.json` | Agentname, festgehaltene(r) Schlüssel-String(s) des Servers, angemeldet am | 0600 |
| `jobs.json` | empfangene Auftrags-IDs mit Ablauf und Zustand | 0600 |
| `manifests/<stack>.json` | von rosdock ausgerollte Dateien: Pfad, SHA-256, Besitzer, Modus | 0600 |
| `metrics/` | Ringpuffer | 0700 |
| `run/` | Arbeitsdateien pro Auftrag, z. B. `DOCKER_CONFIG` mit Zugangsdaten für Registries; nach dem Auftrag gelöscht | 0700 |

### 6.7 Stack-Ordner auf einem Host

`ROSDOCK_DOCKER_STACKS_DIR/<stack>/` ist im Agenten unter **demselben absoluten Pfad** eingebunden wie auf dem Host, weil Compose relative Bind-Mounts auf der Client-Seite auflöst. Er enthält die ausgerollte Kopie und die Daten des Stacks. Der Agent schreibt nur Dateien, die im Repo zum Stack gehören, und löscht nur Dateien aus seinem Manifest, deren Prüfsumme unverändert ist (5.6).

---

## 7. Endpunkte

**Anmeldearten:**

| Art | Bedeutung |
|---|---|
| `public` | ohne Anmeldung; nur `/healthz`, die statische Hülle der Oberfläche, die Anmeldung selbst (`POST /api/auth/login`, mit Grenzen gegen Durchprobieren) und der öffentliche Schlüssel des Servers (`/agent/v1/server-key`) |
| `session` | Anmeldung (Passwort oder Proxy); ändernde Anfragen brauchen zusätzlich das CSRF-Token und einen passenden `Origin` |
| `confirm` | wie `session`, dazu eine gültige erneute Bestätigung (10 Minuten, nur diese Sitzung). Jede Route dieser Art liegt unter `/api/confirm/` (5.2) |
| `token` | Maschinen-Token als `Authorization: Bearer` mit dem genannten Recht; jede Anfrage ins Protokoll |
| `agent` | signierte und verschlüsselte Nachricht eines Agenten (Abschnitt 5) |

Der Router kennt jede Route mit ihrer Art. Eine Route ohne Art verhindert den Start (alles verboten, was nicht erlaubt ist). Ein Test zählt alle Routen auf und prüft die Art. Der Port für Agenten hat einen eigenen Router nur mit den Routen aus Abschnitt 5.5; ein Test prüft, dass dort jede andere Route 404 antwortet (D-28).

### 7.1 Öffentlich

| Methode | Pfad | Zweck | Abschnitt |
|---|---|---|---|
| GET | `/healthz` | `ok`, sonst nichts | A1 |
| GET | `/`, `/assets/*`, `/manifest.webmanifest`, `/sw.js`, `/icons/*` und jeder andere Pfad außerhalb von `/api/`, `/agent/` und `/healthz` (D-42) | statische Hülle der Oberfläche und Anmeldeseite; ohne Daten (D-11) | A2 |
| GET | `/agent/v1/server-key` | öffentlicher Schlüssel-String des Servers für die Anmeldung (Abschnitt 5.6); pro IP gezählt wie andere Agent-Anfragen ohne Anmeldung | A3 |

### 7.2 API der Oberfläche (`session`, sofern nicht als `confirm` markiert)

| Methode | Pfad | Zweck | Abschnitt |
|---|---|---|---|
| GET | `/api/auth/session` | Modus, angemeldet, Name, CSRF-Token, bestätigt bis, Debug aktiv, Versionen | A2 |
| POST | `/api/auth/login` | Passwort (+ TOTP); nur im Modus `password`; Schutz gegen Durchprobieren (`public`) | A2 |
| POST | `/api/auth/logout` | beendet die Sitzung und alle ihre Streams | A2 |
| POST | `/api/confirm/session` | erneute Bestätigung: Passwort und TOTP, wenn gesetzt, nur im Modus `password`; im Modus `proxy` 409, dort gibt es keine erneute Bestätigung (D-111, Bedrohungsmodell R-18) — Pfad unter `confirm`, braucht nur `session` | A2 |
| GET | `/api/events` | Server-Sent Events, Themen der sichtbaren Seite | A2 |
| GET | `/api/audit` | Protokoll mit Filtern | A2 |
| GET | `/api/settings` | wirksame Konfiguration mit Herkunft, Secrets als `***`, Warnungen | A2 |
| GET | `/api/agents`, `/api/agents/{agent}` | Agenten mit Erreichbarkeit | A3 |
| POST | `/api/agents` | Agent anlegen (Name, Standort) und einladen (6.12) | A3 |
| POST | `/api/confirm/agents/{agent}/replace` | ersetzen (`confirm`) | A3 |
| POST | `/api/confirm/agents/{agent}/revoke` | sperren (`confirm`) | A3 |
| PUT, DELETE | `/api/agents/{agent}/mute` | stummschalten bis zu einer Zeit / aufheben (Commit) | A3 |
| POST | `/api/agents/{agent}/security-warning/acknowledge` | Sicherheitswarnung bestätigen | A3 |
| GET | `/api/tokens` | Maschinen-Tokens (ohne Geheimnisse) | A3 |
| POST | `/api/confirm/tokens` | Maschinen-Token anlegen; Geheimnis wird einmal angezeigt (`confirm`) | A3 |
| DELETE | `/api/tokens/{id}` | Maschinen-Token sperren | A3 |
| GET | `/api/trust/pending` | offene Änderungen am Vertrauensstand (Abschnitt 6.3) | A3 |
| POST | `/api/confirm/trust/{id}/accept`, `/reject` | entscheiden (`confirm`) | A3 |
| GET | `/api/repo/status` | Stand des Remotes, letzter Abruf, Konflikte | A3 |
| POST | `/api/repo/fetch` | jetzt vom Remote abrufen statt beim nächsten Takt; übernimmt nichts ohne die üblichen Prüfungen (D-45) | A3 |
| POST | `/api/trust/imported/acknowledge` | bestätigen, dass die Agentschlüssel aus dem Repo übernommen wurden (Abschnitt 6.3, R-16) | A3 |
| GET | `/api/overview`, `/api/search` | Startseite, Suche (Strg+K, D-99, D-100) | A4.2 |
| GET | `/api/sites`, `/api/sites/{site}` | Standorte mit ihren Maschinen und Hosts (D-99); ab A4.4 mit der Zahl der Updates und Upgrades (D-85) | A4.2 |
| GET | `/api/machines`, `/api/machines/{machine}` | Maschinen und Gäste (6.24) | A4.2 |
| PUT, DELETE | `/api/machines/{machine}` | Einstellungen einer Maschine ändern (Commit, D-98) | A4.2 |
| PUT, DELETE | `/api/hosts/{agent}/machine` | die Maschine eines Hosts (Commit, D-98) | A4.2 |
| PUT, DELETE | `/api/hosts/{agent}/site` | der Standort eines Hosts in `sites`, nur auf dem Server gesetzt (Commit, D-93) | A4.2 |
| GET | `/api/hosts`, `/api/hosts/{agent}` | Liste der Hosts (Filtern, Sortieren, Blättern auf dem Server), Übersicht eines Hosts; Agenten und der eigene Host des Servers (D-87). A4.1 baut die einfache Liste als Startseite; die Hostliste von D-61 mit Standorten und Maschinen folgt in A4.2; ab A4.3.2 mit der Zahl gezeigter Fehler und Warnungen unter den Funden; ab A4.4 mit drei Zahlen: die Container mit Update, mit Upgrade und mit gezogenem Image | A4.1 |
| GET | `/api/hosts/{agent}/containers`, `/containers/{container}`, `/volumes`, `/images`, `/networks` | Daten der Host-Ansicht (6.18): Container, Volumes und Images mit den Containern, die sie nutzen, Container mit `group=stack` nach Stack zusammen, mit der Zahl der Container je Stack (D-141, D-142), Netze mit ihren Mitgliedern, auch leere; ab A4.4 der Update-Zustand des Images jedes Containers (D-129) | A4.1 |
| GET | `/api/hosts/{agent}/containers/{container}/history` | Starts, Stopps und Entfernen unter dem Namen des Containers über `ROSDOCK_CORE_METRICS_RETENTION_DAYS`, und die Zeiten, in denen der Host nicht erreichbar war (D-78) | A4.1 |
| GET | `/api/hosts/{agent}/graph` | Netzplan des Hosts: Container und Netze mit Zweck, Hub und Farbe (D-101) | A4.2 |
| GET | `/api/hosts/{agent}/ip-plan` | IP-Plan des Hosts: Hub-Netze nach Nummer, Stack-Raster, Fortschritt, nächste freie Nummern (D-95, D-96); ab A4.3.2 die Container der Reverse Proxys, für den Alias des Planers (D-124) | A4.2 |
| GET | `/api/hosts/{agent}/routes` | Reverse Proxys und Routen des Hosts mit Erreichbarkeit und Schutz, der geltende Internetzugang und die Routen-Einstellungen je Ebene; `?container=` nur die Routen zu und über diesen Container (6.15, D-116, D-123) | A4.3.1 |
| PUT | `/api/hosts/{agent}/route-settings` | `internet`, `vpn_cidrs`, `proxies` und `auth_providers` in der Datei des Hosts (Commit, D-117) | A4.3.1 |
| POST | `/api/hosts/{agent}/containers/{container}/reveal` | verdeckte Werte aufdecken; `no-store`; Eintrag im Protokoll ohne Werte; höchstens 30 pro Minute und Sitzung (6.18, D-31, D-82) | A4.1 |
| GET | `/api/findings` | Funde aller Hosts und der Einstellungen, Fehler zuerst; Filter `host`, `site`, `level`, `code`; ausgeblendete in einer eigenen Liste; Zahlen (`docs/findings.md`, D-118, D-122) | A4.3.2 |
| GET | `/api/hosts/{agent}/findings` | Funde eines Hosts, gezeigte und ausgeblendete (D-122) | A4.3.2 |
| POST | `/api/hosts/{agent}/findings/hide`, `/show` | einen Fund eines Containers oder Netzes mit Grund in `ignore` der Datei des Hosts ausblenden oder wieder zeigen; 409 für einen Fund, der sich nicht ausblenden lässt, einen schon ausgeblendeten und bei `show` einen, den ein Label oder die globale Datei ausblendet (Commit, D-118) | A4.3.2 |
| PUT | `/api/networks/colors` | Farben von Netzen überschreiben (Commit, D-97) | A4.2 |
| GET, PUT | `/api/settings/ip-plan`, `/api/settings/graph` | Einstellungen für IP-Plan und Netzplan (PUT: Commit, D-92) | A4.2 |
| GET, PUT | `/api/settings/routes` | `internet`, `vpn_cidrs` und `auth_providers` der globalen Datei (PUT: Commit, D-117) | A4.3.1 |
| PUT | `/api/sites/{site}/route-settings` | `internet` und `vpn_cidrs` eines Standorts, den die globale Datei nennt (Commit, D-117) | A4.3.1 |
| GET | `/api/updates` | alle Container nach Image und nach Stack gruppiert, was zu tun ist zuerst; der Stand der Prüfungen; je Stack der feste Befehl zum Kopieren, je Container mit Update und je Image und Stack der Befehl für das Image, „lange ohne Update“ (`docs/updates.de.md`, D-129, D-139, D-141, D-142) | A4.4 |
| POST | `/api/updates/check` | jetzt prüfen: 202; 409 `updates.off` oder `updates.running`, 429 `updates.too_soon` (höchstens alle 10 Minuten) | A4.4 |
| POST | `/api/updates/check/refs` | diese Referenzen als Nächstes prüfen (`{"refs": [...]}`, höchstens 64): 202 mit `queued`, 0 wenn alle in der letzten Minute geprüft wurden; 400 `updates.refs_invalid`, 409 `updates.off` (D-141) | A4.4 |
| GET | `/api/images` | alle Images aller Hosts mit Alter und Update-Zustand; Filter `host`, `stale`, `orphaned`; Sortierung `age`, `name`, `size`, `host`; mit der Referenz zum Prüfen von Hand (D-141) | A4.4 |
| GET, PUT | `/api/settings/updates` | GET: Schlüssel `updates` mit Vorgaben, die erlaubten Registries und die feste Tabelle aus D-75; PUT: Schlüssel `updates` der globalen Datei (Commit, D-129) | A4.4 |
| PUT | `/api/settings/registries` | Schlüssel `registries` der globalen Datei; die Standardliste entfernt den Schlüssel (Commit, D-75) | A4.4 |
| PUT | `/api/settings/changelogs` | Schlüssel `changelogs` der globalen Datei; eine leere Liste entfernt den Schlüssel (Commit, D-139) | A4.4 |
| PUT | `/api/settings/update-commands` | Schlüssel `update_commands` der globalen Datei (`{"update_commands": [...]}`); eine leere Liste entfernt den Schlüssel (Commit, D-141) | A4.4 |
| GET | `/api/hosts/{agent}/metrics`, `/api/hosts/{agent}/containers/{container}/metrics` | Metriken aus der Datenbank des Servers | A5 |
| GET | `/api/hosts/{agent}/prometheus/{panel}`, `/api/machines/{machine}/prometheus/{panel}` | Prometheus-Panel nach Name und Zeitraum; nie PromQL vom Browser | A5 |
| POST | `/api/export` | Export-Datensatz `rosdock-export/2` (Umfang, Hosts, Format, anonymisiert, Stacknamen, Bilder); `no-store`; vorher ein Eintrag im Protokoll; 400 `export.invalid`, 404 `host.not_found` (`docs/export.md`, D-140) | A5 |
| GET | `/api/hosts/{agent}/stacks`, `/api/stacks/{agent}/{stack}` | Stacks und Status (6.3) | B1 |
| GET, POST | `/api/stacks/{agent}/{stack}/adopt` | Vorschlag zum Übernehmen / übernehmen (Commit) | B1 |
| POST | `/api/hosts/{agent}/adopt-all` | alle Stacks eines Hosts übernehmen | B1 |
| POST | `/api/stacks/{agent}/{stack}/ignore` | in `.rosdockignore` eintragen (Commit) | B1 |
| GET | `/api/stacks/{agent}/{stack}/files`, `/files/{path}` | Dateien eines Stacks | B2 |
| PUT | `/api/stacks/{agent}/{stack}/files` | mehrere Dateien speichern, ein Commit, wahlweise ausrollen | B2 |
| POST | `/api/stacks/{agent}/{stack}/files/restore` | gelöschte Datei zurückholen | B2 |
| GET | `/api/stacks/{agent}/{stack}/history`, `/commits/{sha}` | Historie und Diff, nur lesen | B2 |
| POST | `/api/stacks/{agent}` | neuer Stack | B2 |
| GET | `/api/templates` | Vorlagen | B2 |
| POST | `/api/stacks/{agent}/{stack}/deploy` | ausrollen | B2 |
| POST | `/api/confirm/stacks/{agent}/{stack}/remove` | entfernen, Name eingetippt (`confirm`) | B2 |
| PUT | `/api/stacks/{agent}/{stack}/services/{service}/auth-mode` | Label `rosdock.auth` (Commit) | B2 |
| GET | `/api/queue`, `/api/jobs/{id}`, `/api/jobs/{id}/log` | Warteschlange, Auftrag, Job-Log | B2 |
| POST | `/api/jobs/{id}/cancel`, `/api/jobs/{id}/run-now` | abbrechen, jetzt ausführen | B2 |
| GET | `/api/secrets`, `/api/secrets/status` | Namen, Ebenen und Verwendung der Secrets, Zustand des Schlüssels — keine Werte | B3 |
| GET, PUT, DELETE | `/api/confirm/secrets/{level}/{scope}/{name}` | Wert ansehen, ändern, löschen (`confirm`) | B3 |
| POST | `/api/confirm/secrets/key-backed-up`, `/api/confirm/secrets/recipients` | „Schlüssel gesichert“, Empfänger ergänzen (`confirm`) | B3 |
| GET | `/api/registries` | erlaubte Registries, Zugangsdaten vorhanden ja/nein | B3 |
| PUT, DELETE | `/api/confirm/registries/{host}/credentials` | Zugangsdaten für Registries (`confirm`) | B3 |
| POST | `/api/queue/pause`, `/api/queue/resume` | pausieren, global oder pro Standort | B4 |
| POST | `/api/waves/{id}/continue`, `/abort` | Wellen | B4 |
| GET | `/api/policies/effective` | wirksame Richtlinie mit Herkunft | B4 |
| GET, PUT | `/api/shared-stacks`, `/api/shared-stacks/{name}/assignments` | gemeinsame Stacks (Commit) | B4 |
| POST | `/api/stacks/{agent}/{stack}/fork` | gemeinsamen Stack für diesen Host abspalten | B4 |
| PUT | `/api/stacks/{agent}/{stack}/services/{service}/auto-update` | Label `rosdock.update.auto` (Commit) | B5 |
| POST | `/api/hosts/{agent}/containers/{container}/start`, `/stop`, `/restart` | Container bedienen | B6 |
| POST | `/api/hosts/{agent}/containers/{container}/remove` | Container löschen, Name eingetippt | B6 |
| POST | `/api/hosts/{agent}/containers/{container}/logs`, `/exec` | Log- oder Shell-Sitzung öffnen → Ticket | B6 |
| GET | `/api/streams/{session}` | WebSocket Browser ↔ Server; `Origin`-Prüfung, Ticket als erste Nachricht | B6 |
| POST | `/api/hosts/{agent}/volumes/{volume}/remove`, `/images/{image}/remove`, `/networks/{network}/remove` | löschen | B6 |
| POST | `/api/hosts/{agent}/prune/preview`, `/prune` | aufräumen | B6 |
| GET, PUT | `/api/agents/{agent}/settings` | Einstellungen des Agenten (6.13) | B7 |
| POST | `/api/agents/{agent}/update` | Selbst-Update | B7 |
| POST | `/api/agents/{agent}/server-key-change/acknowledge` | Wechsel des Serverschlüssels bestätigen | B7 |
| POST | `/api/confirm/server-key/rotate` | Serverschlüssel wechseln (`confirm`) | B7 |

Die genaue Form jeder Anfrage und Antwort legt der Abschnitt fest, der sie baut. Änderungen an dieser Liste stehen im Review dieses Abschnitts.

**Listen** (ab A4.1, Auftrag 9): `?q=` (Text im Namen, ohne Rücksicht auf Groß- und Kleinschreibung), `?sort=` (ein Schlüssel der Liste, mit `-` davor absteigend), `?offset=`, `?limit=` (1 bis 500, Standard 100) und die Filter der Liste, etwa `?orphaned=true`. Jeder andere Parameter wird mit `list.invalid` abgelehnt. Die Antwort ist `{"items": […], "total": n}`; `total` zählt die passenden Einträge aller Seiten. Ein Container wird über seine volle ID oder seinen Namen angesprochen.

### 7.3 API für Automatisierung (`token`)

| Methode | Pfad | Recht | Antwort | Abschnitt |
|---|---|---|---|---|
| GET | `/api/v1/agents?status=` | `agent:read` | Agenten im Rahmen, z. B. `status=unreachable` | A3 |
| GET | `/api/v1/agents/{agent}` | `agent:read` | 200 / 404 | A3 |
| POST | `/api/v1/agents/{agent}/invite` | `agent:invite` | 201 mit Einladungs-Token (enthält den Fingerabdruck des Serverschlüssels) und Serveradressen / 409, wenn vorhanden | A3 |
| POST | `/api/v1/agents/{agent}/replace` | `agent:replace` | 201 mit Einladungs-Token (enthält den Fingerabdruck des Serverschlüssels) und Serveradressen; alter Schlüssel sofort ungültig | A3 |
| GET | `/api/v1/health/agents` | `agent:read` | Zahl der Agenten je Erreichbarkeit | A3 |

- Ohne gültiges Token liefert jeder Pfad unter `/api/v1/`, ob es ihn gibt oder nicht, dieselbe 401 (5.8).
- Ein Agent außerhalb des Rahmens des Tokens wird wie ein fehlender beantwortet (404); eine Einladung für einen Namen oder Standort außerhalb des Rahmens mit 403. Einen Standort, den der Agent noch nicht hat, muss der Rahmen des Tokens nennen (oder das Token gilt für alle Agenten): Ein Token nur für Namensmuster kann keinen Agenten in einen Standort legen (getrennte Prüfung von A3).
- Das Einladungs-Token ist das einzige Schlüsselmaterial, das die API liefert. Man braucht es, um einen Agenten zu starten (6.12), und es trägt den Fingerabdruck des öffentlichen Serverschlüssels. Nie einen privaten Schlüssel und nie ein anderes Secret (D-14).

### 7.4 Endpunkte der Agenten (`agent`)

Siehe Abschnitt 5.5. Sie antworten auf dem Port für die Oberfläche und auf dem Port für Agenten, unter jedem Namen (Abschnitt 5.15). Im Modus `proxy` werden diese Pfade, `/api/v1/` und `/healthz` von jeder Client-Adresse angenommen; die Beschränkung auf `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` gilt für alle Pfade, die eine Anmeldung brauchen (D-13).

### 7.5 Server-Sent Events

Eine SSE-Verbindung pro Browser-Tab. Die Themen folgen der sichtbaren Seite; der Browser wechselt sie, indem er sich mit neuen Themen neu verbindet. Tabs im Hintergrund pausieren die Verbindung (9). Ereignisse enthalten nur Änderungen, nie Secrets.

Themen: `nav` (Zahlen der Navigation), `audit` (neue Einträge), `agents` (ein Agent hat sich geändert), `repo` (Repository und Vertrauensänderungen), `hosts` (ab A4.1: Zustand oder Erreichbarkeit eines Hosts hat sich geändert), `findings` (ab A4.3.2: die Funde eines Hosts haben sich geändert; der Name ist leer für die Einstellungen aller Hosts), `updates` (ab A4.4: Ergebnisse der Image-Prüfung haben sich geändert, oder eine Prüfung hat begonnen oder geendet; das Ereignis trägt nichts). Die Ereignisse von `agents`, `hosts` und `findings` tragen nur den Namen; die Seite holt sich, was sie zeigt. Ab A4.3.2 zählt `nav` auch die gezeigten Fehler unter den Funden, ab A4.4 die Container mit Update oder gezogenem Image (nicht die mit nur einem Upgrade, das eine Änderung der Compose-Datei braucht).

### 7.6 Lokaler Admin-Socket

`ROSDOCK_CORE_DATA_DIR/admin.sock`, Unix-Socket, Modus 0600, Besitzer ist der Server-Prozess. Er dient nur `rosdock-server agent invite` (dieselben Prüfungen und dasselbe Protokoll wie in der Oberfläche, Auslöser `rosdock-cli`). Wer den Socket öffnen kann, kann im selben Ordner schon die Schlüssel des Servers lesen; er gewinnt also kein neues Recht (D-16).

---

## 8. Externe Programme und Docker-API

### 8.1 Regeln für jeden Programmaufruf

Nur über `internal/execx`: `exec.Command` mit einzelnen Argumenten, nie eine Shell; `--` vor Pfaden und Namen, wo das Programm es kennt; **ausdrücklich gesetzte Umgebung** (nichts geerbt); Zeitlimit für jeden Aufruf; begrenzte Ausgabe; Befehl und Dauer auf `debug` geloggt, ohne Werte von Secrets (5.5, 6.16).

### 8.2 git (Server)

- **Ein bare Repo** (D-56): Es gibt kein Arbeitsverzeichnis, also folgt nie ein Checkout einem Symlink, einem Attribut oder einem Hook aus dem Repo. Inhalte werden aus Git-Objekten gelesen (`ls-tree`, `cat-file`); ein Commit entsteht über eine eigene Index-Datei (`read-tree`, `update-index --index-info`, `write-tree`, `commit-tree`), und der Branch bewegt sich mit `update-ref` nur vom alten Stand aus. Ein Rebase spielt jeden lokalen Commit mit `git merge-tree --write-tree` neu ein.
- Umgebung: `HOME=<daten>/home`, `GIT_DIR`, `GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_TERMINAL_PROMPT=0`, `GIT_ASKPASS=`, `GIT_LITERAL_PATHSPECS=1`, `GIT_NO_REPLACE_OBJECTS=1`, `GIT_ATTR_NOSYSTEM=1`, `LC_ALL=C`, `TZ=UTC`; bei Aufrufen ans Remote zusätzlich `HTTPS_PROXY` und `NO_PROXY` aus der Umgebung von rosdock.
- Von rosdock bei jedem Aufruf über `GIT_CONFIG_COUNT` gesetzte Einstellungen, die Vorrang vor der eigenen Konfiguration des Repos haben (D-56): `core.hooksPath` auf einen leeren Ordner, `core.fsmonitor=false`, `core.symlinks=false`, `protocol.allow=never` mit `protocol.https.allow=always`, `submodule.recurse=false`, `transfer.fsckObjects=true`, `http.followRedirects=false`, `http.sslVerify=true`, `credential.helper=` (keiner), `user.useConfigOnly=true`, `attr.tree` auf den leeren Baum (Attribute aus dem Inhalt wählen nie einen Treiber), keine Diff-, Merge- oder Filter-Treiber. Diffs mit `--no-textconv --no-ext-diff`.
- Abgerufen wird nur `ROSDOCK_REPO_BRANCH`. Eine Änderung, die kein Vorspulen ist (Force-Push, der lokale Commits verwerfen würde), wird nicht übernommen, sondern gemeldet (5.7).
- Nur HTTPS-Remotes mit Token (D-32). Das TLS-Zertifikat des Remotes wird immer geprüft, gegen die System-CAs und eine optionale `ROSDOCK_REPO_REMOTE_CA_FILE`. Das Token erreicht git nur als `http.<remote>.extraHeader: Authorization: Basic …` (Benutzer `ROSDOCK_REPO_REMOTE_USER`) in der Umgebung des einen Aufrufs: nie in Argumenten, in einer Konfigurationsdatei, in der Adresse oder in Logs; Umleitungen sind aus, es geht also nie an einen anderen Host (D-46).
- **Vor jedem Commit** holt und rebaset der Server (6.1), begrenzt auf 30 Sekunden; nach einem Fehlschlag committet er eine Minute lang lokal, ohne es erneut zu versuchen. Ohne erreichbares Remote bleibt der Commit lokal, und das Push folgt; die Antwort auf eine Aktion wartet nie auf das Push (D-47).

### 8.3 sops (Server)

- Nur age. Vor jedem Entschlüsseln liest rosdock die sops-Metadaten der Datei und lehnt Dateien ab, die etwas anderes als age-Empfänger nennen (kein KMS, GCP, Azure, Vault, PGP). So lässt sich sops nie dazu bringen, irgendwohin zu verbinden (D-18).
- Beim Verschlüsseln bekommt sops ausdrücklich die **angenommenen** Empfänger und eine neutrale Konfiguration, nie direkt die `.sops.yaml` aus dem Repo (Abschnitt 6.3).
- Umgebung: nur `SOPS_AGE_KEY_FILE`, `HOME`, `TMPDIR`. Keine Zugangsdaten für Clouds, keine Proxy-Variablen.
- **Nur Post-Quanten-Empfänger für age** (D-27): rosdock verschlüsselt nur an `age1pq1…`-Empfänger (Hybrid aus ML-KEM-768 und X25519). sops verschlüsselt den Datenschlüssel einer Datei für jeden Empfänger einzeln. Ein einziger klassischer Empfänger (`age1…` ohne `pq`, `ssh-…`) machte deshalb jedes Secret dieser Datei lesbar, sobald X25519 fällt. rosdock lehnt so einen Empfänger beim Verschlüsseln ab, und eine offene Änderung, die einen hinzufügt, lässt sich nicht annehmen (Abschnitt 6.3).
- **Schlüsseldatei:** Ein Schlüssel, den rosdock erzeugt (6.8), ist eine Post-Quanten-Identität (`AGE-SECRET-KEY-PQ-1…`). Eine klassische Identität in der Schlüsseldatei dient nur zum Entschlüsseln vorhandener Dateien. Die Oberfläche zeigt dann eine Warnung mit dem Weg zur Umstellung: Post-Quanten-Identität ergänzen, jede Datei neu verschlüsseln (`sops updatekeys`), dann die Secrets **ändern**, weil die alten verschlüsselten Kopien im Git-Verlauf bleiben (Bedrohungsmodell R-19).
- Auch der Notfallschlüssel (zweiter Empfänger, 6.8) muss post-quanten-sicher sein. `age-keygen` erzeugt solche Schlüssel ab age 1.4.0 von selbst, davor mit `-pq`.
- **Version:** sops 3.12.0 oder neuer, die erste Version mit Post-Quanten-Schlüsseln für age. Das Image startet mit 3.13.3; ein Test in der CI prüft die Untergrenze (Bedrohungsmodell M-SUP-07).

### 8.4 Docker-API (erlaubte Aufrufe in `internal/dockerapi`)

| erlaubt | Aufrufe |
|---|---|
| lesen | `GET /_ping` (auch `HEAD`, das der Client zuerst versucht), `/version`, `/info`, `/system/df`, `/events`, `/containers/json`, `/containers/{id}/json`, `/containers/{id}/stats?stream=false`, `/containers/{id}/logs`, `/networks`, `/networks/{id}`, `/volumes`, `/volumes/{name}`, `/images/json`, `/images/{name}/json`, `/exec/{id}/json` |
| bedienen | `POST /containers/{id}/start`, `/stop`, `/restart`; `DELETE /containers/{id}`; `POST /containers/{id}/exec`, `/exec/{id}/start`, `/exec/{id}/resize`; `DELETE /volumes/{name}`, `/images/{name}`, `/networks/{id}`; `POST /containers/prune`, `/images/prune`, `/volumes/prune`, `/networks/prune`, `/build/prune` |
| **verboten** | alles andere, insbesondere `archive`, `export`, `commit`, `plugins`, `swarm`, `services`, `nodes`, `secrets`, `configs`, `containers/create`, `images/create`, `build`, `containers/{id}/update`, `auth` |

Ein Test schickt jeden verbotenen Aufruf durch den Client und erwartet eine Ablehnung, bevor eine Anfrage hinausgeht. Neue Aufrufe nur nach Rückfrage (5.5).

Die Liste gilt für rosdocks eigenen Docker-Code. Die Compose-CLI, die rosdock zum Ausrollen aufruft, hat vollen Zugriff auf den Socket.

### 8.5 Docker Compose

- Immer mit `--project-name <stack>`, `--project-directory <ordner>` und `--file` für jede Datei, damit eine `.env` das Projekt nicht umlenken kann (`COMPOSE_PROJECT_NAME`, `COMPOSE_FILE`).
- Ausrollen: Dateien schreiben → `pull --ignore-buildable` → `build --pull` → `up -d` (6.9). Nie `--remove-orphans`, nie `-v`.
- `DOCKER_CONFIG` zeigt auf einen Ordner pro Auftrag mit nur den nötigen Zugangsdaten für Registries (6.8).
- **Auf dem Server** (`docker compose config -q` vor dem Speichern, 6.5): rosdock prüft zuerst mit `compose-go`, dass jede Datei, die Compose beim Laden liest (`include`, `extends.file`, `env_file`), im Stack liegt. Dann läuft Compose in einem leeren temporären Ordner mit den Dateien des Stacks. Secrets bekommt Compose als Umgebungsvariablen des Prozesses, nie als Datei (D-17).

---

## 9. Aufbau der Container

| | Server | Agent |
|---|---|---|
| Basis | `scratch` ohne Shell; git und seine Bibliotheken aus Alpine-Paketen (D-36) | `scratch` ohne Shell, so klein wie möglich |
| Programme | Docker-CLI, Compose, git, sops ≥ 3.12.0 (feste Versionen, geprüfte Prüfsummen, Lizenzen unter `/usr/share/licenses/`) | Docker-CLI, Compose |
| Benutzer | root (UID 0) | root (UID 0) |
| Capabilities | `cap_drop: [ALL]`, `cap_add: [CHOWN, DAC_OVERRIDE, FOWNER]` | ebenso |
| sonst | `read_only: true`, `no-new-privileges`, `tmpfs` für `/tmp`, Healthcheck `rosdock-server healthcheck` (D-33) | ebenso, Healthcheck `rosdock-agent healthcheck` |
| Einbindungen | Docker-Socket, Datenordner, Stack-Ordner (gleicher Pfad wie auf dem Host) | ebenso |
| Ports | Port für die Oberfläche und freiwilliger Port für Agenten, reines HTTP, nur für den Reverse-Proxy erreichbar, der TLS macht (Abschnitt 5.15) | keine: der Agent baut jede Verbindung selbst auf |

**Warum drei Capabilities** (D-3): Der Agent schreibt in Stack-Ordner, die anderen Benutzern gehören, und gibt neuen Dateien den Besitzer der Compose-Datei (5.6). Ohne `DAC_OVERRIDE` dürfte er dort nicht schreiben, ohne `CHOWN` den Besitzer nicht setzen, ohne `FOWNER` die Rechte fremder Dateien nicht setzen. Alles andere bleibt abgeschaltet. Über den Docker-Socket ist der Prozess ohnehin root-gleich auf dem Host; diese Capabilities geben keinen Zugriff über die eingebundenen Ordner hinaus.

---

## 10. Übergreifende Regeln

- **Konfiguration** (4.4): eine Quelle in `internal/config`; unbekannte `ROSDOCK_*`-Variablen und ungültige Werte brechen den Start ab, mit Vorschlag des ähnlichsten gültigen Namens; jedes Geheimnis gibt es als `_FILE` und direkt (Warnung); beides gesetzt = Abbruch.
- **Logs** (6.16): `log/slog`, Stufen wie vorgegeben, eine Startzeile, wiederholte Zeilen höchstens alle 10 Minuten mit Zähler, zentrale Schwärzung auch bei `debug`.
- **Fehler:** Fehler der API sind `{"error":{"code":"stack.name.invalid","params":{…}}}` mit passendem HTTP-Status, ohne Pfade und Stacktrace; Details im Log (5.10, 8).
- **Protokoll:** Ereigniscodes mit Parametern, z. B. `agent.enrolled`, `agent.revoked`, `auth.login.failed`, `auth.locked`, `protocol.sender_mismatch`, `trust.change.pending`, `job.finished`.
- **Zeit:** überall UTC in Speicherung und Übertragung (8.1); Umrechnung in eine Anzeige-Zeitzone nur in der Oberfläche: die des Browsers, die des Servers (`TZ`, ohne `TZ` UTC) oder die des Hosts (`timezone` aus `_rosdock.yml`, sonst die UTC-Abweichung aus `SystemTime` von Docker), gewählt in der Kopfleiste und im Browser gemerkt, Standard `ROSDOCK_UI_DEFAULT_TIMEZONE_MODE`. In der Ansicht „Host“ steht eine Zeit, die zu keinem Host gehört (das Protokoll), in der Zone des Servers. Neben einer Zeit steht ihre Zone, wenn es nicht die des Browsers ist; der Tooltip zeigt UTC.
- **IDs:** 128 Bit, zeitlich sortierbar, Zufallsteil aus `crypto/rand`.
- **Go 1.27 oder neuer**, für `crypto/mldsa` und `crypto/hpke` mit MLKEM1024-P384. Die ganze Kryptografie des Protokolls kommt aus der Standardbibliothek.
- **Geplante Abhängigkeiten** (begründet in `docs/dependencies.md` im Abschnitt, der sie einführt): Docker-Client (Apache-2.0), `compose-go` (Apache-2.0), `modernc.org/sqlite` (BSD-3-Clause), `golang.org/x/crypto` für argon2id/bcrypt (BSD-3-Clause), `filippo.io/age` nur zum Erzeugen und Lesen von age-Schlüsseln (BSD-3-Clause, B3), eine YAML-Bibliothek (die von `compose-go`), eine WebSocket-Bibliothek (B6); Oberfläche: Vue, Vue Router, vue-i18n, CodeMirror 6, xterm.js, uPlot (alle MIT), `intl-messageformat` für ICU-Pluralformen (BSD-3-Clause, A2), ein Markdown-Parser für die Aufgaben (A6, D-105), `github.com/sigstore/sigstore-go` für Signaturen nach Identität und Herkunftsnachweise (Apache-2.0, B2, D-131), `github.com/zricethezav/gitleaks/v8` für Klartext-Geheimnisse im Repo (MIT, B1, D-132).

---

## 11. Zuordnung zu den Bauabschnitten

| Abschnitt | Teile dieses Dokuments |
|---|---|
| A1 | 2.2, 8.1, 9, 10 (Konfiguration, Logs), `/healthz` |
| A2 | 7.1, 7.2 (Anmeldung, Protokoll, Einstellungen, Ereignisse), 6.4 (`sessions`, `auth_state`, `audit`) |
| A3 | 5 (ohne Aufträge, Auftragsinhalte, Logs, Streams, D-54), 6.1, 6.2 (`sites`, `mute`), 6.3 (Agentschlüssel), 6.4 (Agenten, Einladungen, Vertrauensänderungen, Tokens, Host-Stände, kv), 7.3, 7.6, 8.2 |
| A4 | in vier Teilen (D-61): A4.1 5.8 und 5.12 (die Aufträge, mit `reveal` als erster Art, D-54), 5.10 (alle Daten), 8.4 (lesen); A4.2 Graph, IP-Plan, Maschinen; A4.3 in zwei Teilen (D-115): A4.3.1 Routen, A4.3.2 Funde; A4.4 nur Image-Updates (D-128, D-129); 6.2 (neue Schlüssel, D-81) |
| G1 | Gestaltung in zwei Teilen (D-106, D-109), nach A4.2 und vor A4.3: G1.1 Variablen, Schriften, Bausteine, Musterseite; G1.2 Umbau aller Seiten und des Rahmens |
| V1 | Veröffentlichung auf GitHub (D-134 bis D-138), vor A5, in fünf Teilen: V1.1 das Repo vorbereiten (Modulpfad, Changelog, Doku ohne Internes); V1.2 die Workflows und Images auf GitHub (D-136, D-137), damit CodeQL ab dem ersten Push den ganzen Code prüft; V1.3 die Organisation `rosdock` mit ihrem Repo `.github` und dem Import (D-138); V1.4 der Export und der erste Push (D-134); V1.5 das Release `v0.1.0` (D-135) |
| A5 | 5.11, Metrik-Tabellen mit dem Puffer der Agenten und den Lücken des Servers (D-126), Prometheus, Export, Lasttest |
| A6 | Aufgaben (D-105) |
| B1–B7 | wie bei den Endpunkten in Abschnitt 7 angegeben; B1 dazu das Basis-Image aus dem Dockerfile (D-130) und Klartext-Geheimnisse beim Übernehmen, B2 und B3 deren Erweiterung (D-132); B3.1 (direkt nach B3) Benachrichtigungen (D-104) |

---

## 12. Entscheidungen

Getroffen in Bauabschnitt 0. D-1 bis D-4 wurden am 2026-12-11 gefragt und beantwortet. D-23 und D-28 bis D-30 wurden am selben Tag gewünscht, D-9, D-25 bis D-27 (Post-Quanten) und D-31 am selben Tag entschieden. D-32 bis D-37 wurden in Bauabschnitt A1 am 2026-12-11 entschieden. D-38 wurde in Bauabschnitt A1 vorgeschlagen und vom Auftraggeber am 2026-12-12 bestätigt; D-39 hat er am selben Tag entschieden. D-40 bis D-44 hat der Auftraggeber in Bauabschnitt A2 am 2026-12-12 entschieden. D-45 bis D-55 wurden in Bauabschnitt A3 am 2026-12-12 vorgeschlagen und vom Auftraggeber bestätigt (D-45 auf dessen Wunsch); D-56 bis D-60 sind eigene Festlegungen von A3, vom Auftraggeber am 2026-12-14 bestätigt. D-61 bis D-86 wurden für Bauabschnitt A4 vorgeschlagen und vom Auftraggeber am 2026-12-12 bestätigt; D-75 und D-76 gehen auf seinen Wunsch über den Vorschlag hinaus. D-87 ist eine eigene Festlegung von A4.1, vom Auftraggeber am 2026-12-13 bestätigt. D-88 bis D-91 hat der Auftraggeber am selben Tag entschieden. D-92 und D-93 hat der Auftraggeber für Bauabschnitt A4.2 am 2026-12-13 entschieden; D-94 bis D-101 wurden dafür vorgeschlagen und am selben Tag bestätigt. D-102 (Nachbeobachtung), D-103 (Renovate und Doku in der CI), D-104 (Benachrichtigungen) und D-105 (Aufgaben) hat der Auftraggeber am selben Tag entschieden, D-106 (Designsystem) am 2026-12-14. D-107 bis D-110 wurden für Bauabschnitt G1 am selben Tag vorgeschlagen und bestätigt. D-111 (Modus `proxy`, nach A2) hat der Auftraggeber am selben Tag entschieden, D-112 (nichts aus dem Internet) am selben Tag gewünscht. Die übrigen folgen aus dem Auftrag und stehen hier, damit man sie prüfen kann.

| ID | Entscheidung | Grund |
|---|---|---|
| D-1 | Jede Nachricht zwischen Agent und Server wird zusätzlich Ende-zu-Ende verschlüsselt (HPKE, RFC 9180, KEM MLKEM1024-P384, ChaCha20-Poly1305) | wer ein gültiges TLS-Zertifikat hat, etwa ein Firmen-Proxy, der TLS aufbricht, würde sonst entschlüsselte Secrets, aufgedeckte Werte, Shells und Logs mitlesen (beantwortet; KEM nach D-25) |
| D-2 | Sicherheitsrelevante Änderungen aus dem Remote wirken erst nach Bestätigung (Abschnitt 6.3) | wer ins Remote schreiben darf, könnte sonst einen Agent-Schlüssel tauschen und ohne Ausrollen die Secrets dieses Hosts bekommen, einen age-Empfänger ergänzen oder das Ausrollen auf `immediate` stellen (beantwortet) |
| D-3 | Server und Agent laufen als root (uid 0) mit `cap_drop: [ALL]` plus `CHOWN`, `DAC_OVERRIDE`, `FOWNER` | 5.12 gegen 5.6; Abschnitt 9 (beantwortet; root vom Auftraggeber am 2026-12-12 in Bauabschnitt A1 bestätigt) |
| D-4 | Zwei Klassen von Aufträgen: `queued` und `direct` (Abschnitt 5.8) | Bedienen darf nicht auf Zeitfenster oder Wellen warten (beantwortet) |
| D-5 | Funde berechnet der Server, nicht der Agent | Regeln, Schwellen und Ausnahmen liegen auf dem Server; der Agent bleibt klein; die Bindung aller gelieferten Daten an den Absender (5.3) bleibt unverändert |
| D-6 | Jeder Frame eines Streams ist verschlüsselt und authentisiert, nicht nur der Handshake | 5.3 verlangt, dass jede Nachricht geschützt ist; 6.20 nennt nur den signierten Handshake |
| D-7 | Antworten sind an die Nonce der Anfrage gebunden; Aufträge werden ausdrücklich quittiert | Wiederabspielen bleibt auch nach einem Neustart wirkungslos; eine verlorene Antwort verliert keinen Auftrag |
| D-8 | Das Einladungs-Token reist nur im verschlüsselten, signierten `enroll` | niemand dazwischen kann es lesen oder an einen anderen Schlüssel binden |
| D-9 | Kein `ROSDOCK_AGENT_SERVER_PUBLIC_KEY`: Die Einladung trägt den Fingerabdruck des Serverschlüssels; der Agent holt den Schlüssel, prüft ihn und hält ihn fest (Abschnitt 5.6) | entschieden am 2026-12-11: eins weniger zu kopieren; die Variable wurde nur beim ersten Kontakt gebraucht, war nach einem Schlüsselwechsel veraltet, ließ sich über den eigenen Stack des Agenten im Repo ändern und wäre etwa 5800 Zeichen lang. Abweichung von 5.3/5.4, die die Variable nennen; die Regel dahinter (der Agent kennt den Serverschlüssel und führt nur damit signierte Aufträge aus) bleibt |
| D-10 | Ein Seed pro Seite; alle Schlüssel per HKDF-SHA-384 mit eigenen Labels abgeleitet | ein Geheimnis pro Seite; `_server/signing.key` bleibt eine Datei |
| D-11 | Statische Hülle der Oberfläche und Anmeldeseite sind ohne Anmeldung erreichbar | der Browser muss die Anmeldeseite laden; die Dateien enthalten keine Daten |
| D-12 | `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` entscheidet auch im Modus `password`, ob `X-Forwarded-For` als Adresse des Clients gilt | hinter einem Reverse-Proxy würden die Sperren pro IP sonst alle gleichzeitig aussperren |
| D-13 | Im Modus `proxy` gilt die Beschränkung der Adressen für Pfade mit Anmeldung; Pfade der Agenten, `/api/v1/` und `/healthz` werden von jeder Adresse angenommen | diese Pfade haben eigene Prüfungen; Agenten kommen nicht über den Login-Proxy |
| D-14 | Die API für Automatisierung liefert das Einladungs-Token, das den Fingerabdruck des Serverschlüssels trägt | verlangt von 6.12; dokumentierte Ausnahme von „die API liefert nie einen Schlüssel und nie ein Secret“ (5.8) |
| D-15 | Direkte Aufträge laufen nach 2 Minuten ab, Aufträge der Warteschlange am Ende ihres Zeitfensters oder 24 Stunden, nachdem sie bereit wurden | 5.3 verlangt eine Ablaufzeit; die Werte können sich ändern (O-3) |
| D-16 | `rosdock-server agent invite` nutzt einen lokalen Unix-Socket (Abschnitt 7.6) | nur der laufende Server schreibt Datenbank und Repo |
| D-17 | `docker compose config` auf dem Server erst nach Pfadprüfung, Secrets über die Umgebung des Prozesses | Inhalte des Repos dürfen die Schlüssel des Servers nicht lesen (Bedrohungsmodell, A8) |
| D-18 | sops: nur age, Metadaten vor jedem Aufruf geprüft, Empfänger ausdrücklich | eine bösartige `.sops.yaml` oder Datei könnte sops sonst zu beliebigen Adressen verbinden lassen (SSRF) |
| D-19 | Datenordner des Agenten und Stack-Ordner dürfen sich nicht überschneiden | sonst könnten Übernehmen oder Ausrollen den Schlüssel des Agenten lesen oder überschreiben |
| D-20 | Auftragsinhalte mit Secrets werden auf Anfrage erzeugt und nie gespeichert | 5.11: kein Secret in der Datenbank oder in Job-Logs |
| D-21 | Komprimiert werden nur `state` und `metrics` | mit Kompression hinge die Länge eines Chiffretexts vom Inhalt der Secrets ab (Seitenkanal wie bei CRIME oder BREACH); die bloße Länge bleibt sichtbar |
| D-22 | Der Agent fasst Container-Metriken vor dem Puffern zu 5-Minuten-Werten zusammen | kleinerer Puffer, weniger Verkehr; prüfen kann der Server Daten des Agenten ohnehin nicht |
| D-23 | Der Server kann unter mehreren Adressen erreichbar sein; jeder Agent hat eine geordnete Liste und weicht aus (Abschnitt 5.15) | gewünscht am 2026-12-11: Oberfläche unter einem Namen, Agenten auch über VPN-Namen oder LAN-Adressen, wenn verfügbar |
| D-24 | `ROSDOCK_AGENT_SERVER_URL` (5.4) wird `ROSDOCK_AGENT_SERVER_URLS` | es ist eine Liste; 4.4 Regel 4 verlangt den Plural |
| D-25 | Post-Quanten ab Protokollversion 1: hybrides KEM MLKEM1024-P384 zum Verschlüsseln; zwei Signaturen, ML-DSA-87 und ECDSA P-384, beide Pflicht; kein Ed25519, kein X25519 (Abschnitt 5.2) | entschieden am 2026-12-11 nach der Warnung der NSA vom 2. Dezember 2026 (EdDSA und alle Kurven außer P-384 und P-521 erfassen) und wegen „jetzt mitschneiden, später entschlüsseln“; jede Hälfte schützt, wenn die andere fällt; Abweichung von 4.1, das `crypto/ed25519` nennt; alles aus der Standardbibliothek von Go |
| D-26 | Einladung und Festhalten nutzen den ganzen Fingerabdruck (SHA-384), nicht die Schlüssel-ID mit 16 Byte | der Fingerabdruck vertritt den Schlüssel; ein zweiter Schlüssel mit demselben Wert darf sich nicht finden lassen, auch nicht mit einem Quantencomputer |
| D-27 | sops: nur Post-Quanten-Empfänger für age; klassische Identitäten nur zum Entschlüsseln alter Dateien; sops 3.12.0 oder neuer (Abschnitt 8.3) | sops verschlüsselt den Datenschlüssel pro Empfänger; ein klassischer Empfänger höbe den Schutz jedes Secrets einer Datei auf |
| D-28 | Zwei Ports: Der Port für die Oberfläche bedient alles, auch die Endpunkte der Agenten; der freiwillige Port für Agenten bedient nur `/agent/v1/` mit eigenem Router (Abschnitt 5.15) | gewünscht am 2026-12-11: Agenten liefern über die Adresse der Oberfläche und über mehrere reine Agenten-Adressen, auf denen sonst nichts geht; eine Trennung nur nach Namen schützt nicht, weil der Aufrufer die Kopfzeile `Host` selbst wählt |
| D-29 | `ROSDOCK_HTTP_UI_URL` ist Pflicht; der Port für die Oberfläche nimmt nur diesen Namen an, außer bei `/healthz` und `/agent/v1/`; `Origin` muss ihm gleichen | trennt die Adresse der Oberfläche von den Agenten-Adressen; schützt gegen DNS-Rebinding; die `Origin`-Prüfung vergleicht mit einer festen Adresse statt mit der Adresse der Anfrage |
| D-30 | `ROSDOCK_AGENT_INSECURE_TLS_ENABLED=true` schaltet die Zertifikatsprüfung des Agenten ab, mit lauten Warnungen | gewünscht am 2026-12-11 für Adressen ohne öffentliches Zertifikat; kein Schutz hängt an TLS (D-1, D-25); sicherer als reines `http://`, das 5.4 mit einem Schalter schon erlaubt |
| D-31 | Jedes Aufdecken schreibt einen Eintrag ins Protokoll: wer, wann, bei welchem Agenten und Container; nie die Werte | vom Auftraggeber am 2026-12-11 entschieden (Fund 17 des KI-Reviews): Nach einem gestohlenen Cookie (R-3) ist das die einzige Spur. Weicht von 6.14 ab, wo Aufdecken nicht ins Protokoll kommt |
| D-32 | Der Server spricht mit dem Git-Remote nur über HTTPS mit Token; im Server-Image gibt es keinen ssh-Client | vom Auftraggeber am 2026-12-11 entschieden, beantwortet O-1 anders als empfohlen: ein Programm samt Bibliotheken weniger im Image. Das Token, wie es zu git kommt, ohne in Argumenten, in der Konfiguration des Repos oder in Logs zu stehen, und eine optionale CA für das Remote legt A3 fest |
| D-33 | Zwei weitere Befehle: `rosdock-server healthcheck` (`GET /healthz` über `127.0.0.1`) und `rosdock-agent healthcheck` (liest den Stand, den die Hauptschleife des Agenten in einen eigenen Ordner unter `/tmp` schreibt); die Compose-Beispiele nutzen sie | vom Auftraggeber am 2026-12-11 gewünscht: Beide Container bekommen in Compose einen Healthcheck, und die Images haben weder Shell noch curl. Der Agent gilt als gesund, solange seine Hauptschleife läuft und Docker antwortet. Die Verbindung zum Server zählt nicht, damit ein Ausfall des Servers nicht alle Agenten ungesund macht (am selben Tag entschieden) |
| D-34 | `ROSDOCK_CORE_MODE` (alt `ROSDOCK_MODE`) entfällt | Server und Agent sind zwei Programme (3); am 2026-12-11 entschieden |
| D-35 | Eine Variable kommt in dem Bauabschnitt in die zentrale Liste (4.4 Regel 13), der sie nutzt | am 2026-12-11 entschieden: Eine Variable eines späteren Abschnitts bricht den Start als unbekannt ab, statt angenommen zu werden und nichts zu bewirken |
| D-36 | Beide Images werden `FROM scratch` gebaut, ohne Shell. git kommt aus Alpine-Paketen: feste Alpine-Version (per Digest) und feste git-Version, Signaturen und Prüfsummen prüft apk, installiert für die Zielplattform in einen leeren Ordner auf dem Build-Rechner, ohne Emulation. Seine Bibliotheken folgen den Sicherheits-Updates der Alpine-Version; das Image listet sie mit Version und Lizenz | vom Auftraggeber am 2026-12-11 entschieden: Es gibt kein statisches git mit veröffentlichter Prüfsumme, und es aus dem Quellcode zu bauen, bräuchte für arm Emulation (4.1) |
| D-37 | Renovate hält die Abhängigkeiten aktuell (`renovate.json`); wie es läuft, ist ein interner Ablauf | |
| D-38 | `ROSDOCK_LOG_LEVEL` und `ROSDOCK_LOG_FORMAT` behalten ihre Namen aus 6.16, obwohl 4.4 Regel 5 für Auswahlvariablen die Endung `_MODE` verlangt. Der Namenstest führt sie als einzige Ausnahmen | in Bauabschnitt A1 vorgeschlagen, vom Auftraggeber am 2026-12-12 bestätigt: 6.16 nennt sie ausdrücklich, und „Level“ und „Format“ sind die üblichen Begriffe; `ROSDOCK_LOG_LEVEL_MODE` wäre nur schwerer zu finden |
| D-39 | sops wird für alle vier Plattformen aus dem Quellcode seiner festen Version gebaut, mit der Go-Version des Image-Builds, statt der fertigen Binaries für amd64 und arm64. Funde, die in sops' eigenen Abhängigkeiten bleiben, stehen einzeln in `.trivyignore.yaml`, je Programm, mit Begründung und Ablaufdatum | vom Auftraggeber am 2026-12-12 entschieden: Das fertige sops 3.13.3 ist mit Go 1.26.5 gebaut und enthält 13 behobene Go-Schwachstellen; weicht von 4.1 ab |
| D-40 | Icons der PWA, Favicon und Logo auf der Anmeldeseite kommen aus dem Logo der alten Version (`rosdock_python/web/logo`). Übernommen wird nur das Bild, kein Code | vom Auftraggeber am 2026-12-12 entschieden: Es ist das vorhandene Logo des Projekts; 2.1 verbietet, Code und Logik zu übernehmen, nicht Bilder |
| D-41 | Umfasst ein Bereich in `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` mehr als eine Adresse, gibt es beim Start eine Zeile mit Stufe `warn` und einen dauerhaften Hinweis unter „Einstellungen“; rosdock startet trotzdem | beantwortet O-8, vom Auftraggeber am 2026-12-12 entschieden: Jeder Container in so einem Bereich kann die Kopfzeile mit dem Namen setzen (Bedrohungsmodell R-8); ein Abbruch würde Proxys in Docker-Netzen eine feste Adresse aufzwingen |
| D-42 | Jedes `GET` außerhalb von `/api/`, `/agent/` und `/healthz` bekommt die Hülle der Oberfläche (`index.html`), damit die Oberfläche normale Pfade wie `/audit` nutzen kann. Fehlende Dateien unter `/assets/` und `/icons/` und unbekannte Pfade unter `/api/` und `/agent/` bleiben 404 | vom Auftraggeber am 2026-12-12 entschieden: Die Hülle enthält keine Daten (D-11); Lesezeichen und Neuladen funktionieren ohne eine Liste der Seiten, die doppelt in Go und Vue gepflegt werden müsste; erweitert die öffentliche Liste in Abschnitt 7.1 |
| D-43 | Die globale Grenze gegen Durchprobieren (5.2) ist eine Rate: über alle Clients höchstens 60 Anmelde- und Bestätigungsversuche pro Minute, Puffer 30; darüber 429 mit `Retry-After`. Die Grenzen pro IP (wachsende Wartezeit ab 5 Fehlversuchen, 15 Minuten Sperre ab 10) bleiben | vom Auftraggeber am 2026-12-12 entschieden: bremst verteiltes Durchprobieren und begrenzt Rechenzeit und Speicher für argon2id, ohne den Admin 15 Minuten auszusperren (Bedrohungsmodell R-5); 5.2 nennt keine Zahl |
| D-44 | Die Oberfläche nutzt `vue-router` 5, die aktuelle Hauptversion, obwohl sie ein Build-Plugin für Routen aus Dateinamen mit etwa 50 Paketen mitbringt, die rosdock nicht nutzt und die nicht in der Oberfläche landen. Sie zählen als ausgelieferte Pakete (Lizenzliste, Lizenztexte im Image) | vom Auftraggeber am 2026-12-12 entschieden; vorgeschlagen war Version 4 mit einer Abhängigkeit |
| D-45 | `ROSDOCK_REPO_POLL_INTERVAL_MINUTES` (Standard 15, `0` = nur auf Anforderung) statt `ROSDOCK_REPO_POLL_INTERVAL_SECONDS` (Standard 60), dazu ein Knopf „Jetzt abrufen“ (`POST /api/repo/fetch`) | vom Auftraggeber am 2026-12-12 gewünscht: Nur der Server holt ab, ein Aufruf pro Takt, aber Änderungen aus dem Remote (auch Sperren durch Löschen einer Schlüsseldatei dort) kommen bis zu 15 Minuten später an; weicht von 6.1 ab |
| D-46 | Das Token des Git-Remotes geht als Basic-Kopfzeile `http.<remote>.extraHeader` über `GIT_CONFIG_COUNT` an git, nur in der Umgebung des einen Aufrufs; Benutzer `ROSDOCK_REPO_REMOTE_USER` (Standard `rosdock`); Umleitungen aus; optional `ROSDOCK_REPO_REMOTE_CA_FILE` | beantwortet den offenen Teil von D-32; kein Hilfsprogramm und keine Shell nötig; vom Auftraggeber am 2026-12-12 bestätigt |
| D-47 | Ohne erreichbares Remote bleiben Commits lokal und werden später geschoben („Push ausstehend“); der Abruf vor einem Commit ist begrenzt; die Antwort auf eine Aktion wartet nicht auf das Push. Ein Konflikt lokaler Commits beim Rebase wird gemeldet, nichts übernommen, lokale Commits gehen weiter | Sperren muss sofort wirken (5.3) und darf nie daran scheitern, dass der Git-Host weg ist; vom Auftraggeber am 2026-12-12 bestätigt |
| D-48 | Standorte schon in A3: Ein Agent mit Standort kommt mit dem Commit, der ihn anlegt, in `sites.<site>.agents` von `/_rosdock.yml`. Der Leser von `_rosdock.yml` kennt nur die Schlüssel der bisher gebauten Abschnitte und lehnt andere mit ihrer Zeile ab; ebenso abgelehnt: Schlüssel, die keine schlichten Namen sind, Anker und Aliase, Steuerzeichen. Für eine ungültige Datei gilt weiter ihr letzter gültiger Inhalt, mit Warnung in der Oberfläche und Eintrag im Protokoll. rosdock bearbeitet die Dateien als YAML-Knotenbaum: Kommentare und Reihenfolge bleiben, die Einrückung wird 2 Leerzeichen | 6.12 und 5.8 brauchen Standorte; wie D-35 für Variablen; die Fälle des zweiten Satzes hat das Fuzzing gefunden (Review A3); vom Auftraggeber am 2026-12-12 bestätigt |
| D-49 | Stummschalten ist `mute: {until: <RFC 3339>, reason: <Text, optional>}` in `<agent>/_rosdock.yml`, höchstens 366 Tage voraus; der Knopf schreibt es, „Aufheben“ entfernt es; ein abgelaufener Eintrag wirkt nicht mehr und wird nicht automatisch gelöscht | 6.23 nennt keinen Schlüssel (Abschnitt 6.2); nichts wird ohne einen Menschen gelöscht (1.2); vom Auftraggeber am 2026-12-12 bestätigt |
| D-50 | `invite` für einen Agenten, der angelegt, aber nie angemeldet wurde, gibt ein neues Token und beendet die älteren; 409 nur für einen angemeldeten Agenten; ein gesperrter Agent braucht `replace` | ein zweiter Lauf von Ansible nach 15 Minuten gelingt; Sperren bleibt bewusst; vom Auftraggeber am 2026-12-12 bestätigt (die Regel für gesperrte Agenten ist eine eigene Ergänzung) |
| D-51 | Die Einladung zeigt einen Block zum Einfügen: Er schreibt `/opt/rosdock/compose.yaml` (bis D-91 `/opt/docker/rosdock`) (gehärtet wie `examples/agent`, Adressen eingetragen) und `secrets/invite-token` mit `umask 077` und startet den Agenten; `./secrets` wird als Ordner eingehängt, damit sich die Token-Datei nach der Anmeldung löschen lässt | 6.12 verlangt einen Befehl zum Kopieren; vom Auftraggeber am 2026-12-12 bestätigt |
| D-52 | Maschinen-Tokens: `rdt1.<id>.<geheimnis>`, nur SHA-256 gespeichert; Ablauf Pflicht, höchstens 365 Tage (vorgeschlagen 90; seit D-113 auch „läuft nie ab“, nur mit Absicht); Rahmen: Standorte und/oder Namensmuster mit `*` und `?`, oder ausdrücklich „alle Agenten“; optional Bereiche für Clients; 60 Anfragen pro Minute und Token, Spitze 30; jede Anfrage im Protokoll; Widerrufen ohne erneute Bestätigung; höchstens 200 aktive Tokens | 5.8 nennt Rechte, Rahmen, Ablauf und Bereiche ohne Zahlen; vom Auftraggeber am 2026-12-12 bestätigt (die Höchstzahl 200 ist eine eigene Ergänzung) |
| D-53 | Commit-Nachrichten nutzen die Schlüssel `commit.*` der Sprachdateien der Oberfläche, nur mit einfachen Platzhaltern (kein `plural`, kein `select`), formatiert von einer kleinen Funktion im Server; `npm run check:i18n` erzwingt das; der Server bettet jede Sprachdatei ein | 6.2 verlangt dieselben Dateien wie die Oberfläche; keine MessageFormat-Bibliothek in Go; vom Auftraggeber am 2026-12-12 bestätigt |
| D-54 | Die Aufträge (Beschreibungen in `poll.ok`, `acks`, `jobs.json`, Ablauf, `job.result`, Tabelle `jobs`, Bedrohungsmodell M-PROTO-06/07, O-3) kommen in A4 mit `reveal` als erster Art | A3 hat keine Art von Auftrag; Code ohne Nutzer ließe sich nur mit einer erfundenen Art testen (1.8); vom Auftraggeber am 2026-12-12 bestätigt |
| D-55 | `ROSDOCK_CORE_HOST_NAME` ist ab A3 Pflicht. Reservierte Agentnamen: der Hostname des Servers und `server`, der Name des Servers im Protokoll | der Name ist reserviert, bevor ein Agent ihn bekommen kann (Abschnitt 6.1); vom Auftraggeber am 2026-12-12 bestätigt |
| D-56 | Das Repo des Servers ist bare: kein Arbeitsverzeichnis, jedes Lesen aus Git-Objekten, Commits über eine eigene Index-Datei, Rebase mit `git merge-tree`. Die Härtung von git läuft über `GIT_CONFIG_COUNT` mit `GIT_CONFIG_GLOBAL=/dev/null` statt über eine Konfigurationsdatei in `home/` | eigene Festlegung von A3: Nichts im Repo erreicht über einen Checkout das Dateisystem des Servers; Einstellungen in der Umgebung haben Vorrang vor der eigenen Konfiguration des Repos; weicht von den Abschnitten 6.5 und 8.2 aus Bauabschnitt 0 ab |
| D-57 | Die angenommenen Agentschlüssel sind die Spalten `key_id` und `public_key` von `agents`; es gibt keine Tabelle `trusted_agent_keys` und kein `repo_state`. Jeder Commit zu einem Agenten schreibt dessen angenommenen Schlüssel aus der Datenbank zum Zeitpunkt des Commits nach `_agents/<agent>.pub` oder entfernt die Datei, gleich welche Aktion ihn auslöst | eigene Festlegung von A3: eine Stelle für den Vertrauensstand; Repo und Datenbank stimmen in jeder Reihenfolge von Commits überein; die Refs des Repos halten seinen Stand schon |
| D-58 | In A3 trägt `state` nur das Objekt `host` (Docker `info` und `version`); `enroll` hat ein leeres `from`, und Antworten an einen noch nicht angemeldeten Agenten gehen an seine Schlüssel-ID. Das Agent-Image enthält die CA-Zertifikate (die Datei aus `ca-certificates-bundle`) | eigene Festlegung von A3: der Rest des Zustands kommt in A4; der Agent erfährt seinen Namen aus `enroll.ok`; der Agent prüft jetzt das öffentliche Zertifikat des Servers |
| D-59 | Grenzen aus Abschnitt 5.16 für Anfragen ohne gültige Signatur: 2 Fehlschläge pro Sekunde je IPv4-Adresse oder IPv6-/64 (Spitze 120), 50 pro Sekunde insgesamt (Spitze 2000), dann 429 vor der Entschlüsselung; Protokolleinträge für Ablehnungen höchstens einmal pro Minute je Ereignis, Agent und Adresse, mit ihrer Anzahl. Pro Agent 10 Anfragen pro Sekunde (Spitze 30), der Long-Poll eingeschlossen | eigene Zahlen von A3; großzügig pro Adresse wegen Carrier-Grade-NAT; der Lasttest (A5) prüft sie |
| D-60 | Zwei weitere Endpunkte der Oberfläche: `POST /api/repo/fetch` (D-45) und `POST /api/trust/imported/acknowledge`; die Navigation zählt nicht erreichbare Agenten und offene Vertrauensänderungen; der Admin-Socket beantwortet nur `POST /invite` | eigene Festlegungen von A3 |
| D-61 | Bauabschnitt A4 entsteht in vier Teilen mit je eigenem Pull Request und Sicherheits-Review (`docs/security/reviews/A4.1.md` …): **A4.1** Aufträge mit `reveal`, alle Docker-Daten (6.18), der eigene Host des Servers, Seiten für Host, Container, Volumes, Images und Netze, Start/Stopp-Verlauf, Zeitzonen (8.1); **A4.2** Graph, Netzfarben (6.21), IP-Plan, Maschinen (6.24), Übersicht, Standorte, Hostliste, Suche; **A4.3** Reverse-Proxys und Login-Dienste (6.15), Prüfregeln (6.19), Internetzugang (11.1); **A4.4** Image-Updates und Host-Pakete (D-88; durch D-128 auf die Image-Updates beschränkt) | A4 ist etwa dreimal so groß wie A3; kleinere Reviews finden mehr. Weicht von 11 ab (ein Abschnitt, ein Pull Request) |
| D-62 | Nginx Proxy Manager wandert nach B3 (beantwortet O-5). Bis dahin erkennt rosdock NPM am Image und zeigt seine Routen als „nicht ausgewertet“ | der Agent bräuchte Zugangsdaten nur zum Lesen als Secret, die es erst ab B3 gibt, und eine lokale Verbindung zu NPM |
| D-63 | Proxy-Konfiguration aus Dateien (dynamische Dateien von Traefik, Caddyfile, `config.yml` von cloudflared, Konfigurationen von SWAG) wird aus dem Repo zu einem festen Commit gelesen und wirkt, sobald die Dateien dort liegen (B1 oder von Hand eingetragen). Welche Datei zu welchem Proxy gehört, folgt aus den Mounts des Proxy-Containers unter `ROSDOCK_DOCKER_STACKS_DIR` (Standard `/opt/docker`, A4.3); ein Mount anderswo bleibt „nicht ausgewertet“ | 6.15 nennt das Repo als Quelle; der Agent liest keine Dateien außerhalb des Stack-Ordners (6.18) |
| D-64 | Die Erkennung von Image-Updates ist Teil A4.4 (beantwortet O-7). Private Registries brauchen Zugangsdaten, die als Secrets in B3 kommen. Registries, die auf private Adressen auflösen, bleiben abgelehnt; eine Ausnahmeliste gibt es vorerst nicht (beantwortet O-6) | 2.1 zählt Image-Updates zum Ansehen; 5.9 |
| D-65 | A4 zeigt von einem Container nur die Grenzen der Ressourcen; gemessene Werte (CPU, Speicher) kommen mit den Metriken in A5 | 6.22: Die Oberfläche fragt nie live beim Agenten; die alte Version zeigte sie bei jedem Sammeln |
| D-66 | Der Internetzugang (beantwortet 11.1) sind zwei Einstellungen pro Host in `_rosdock.yml` (global, Standort, Agent): `internet: {inbound: public\|forwarded\|none, outbound: direct\|proxy\|none}`, Standard `public` und `direct`. `inbound` bestimmt die Internet-Wolke und ob eine Route als `internet` gilt. Ein Container ohne Netz hat kein Internet; einer nur in `internal`-Netzen hat Internet nur über einen Container mit `rosdock.role: egress`, der selbst hinauskommt; einer mit normalem Netz oder `network_mode: host` erbt `outbound`. Gesetzte Variablen `HTTP_PROXY`/`HTTPS_PROXY` werden mit Namen gezeigt, nie mit Wert. `ROSDOCK_VIEW_INTERNET_MODE` entfällt | die alte Version vermischte beide Richtungen: `ROSDOCK_INTERNET` hieß „aus dem Internet erreichbar“, die Weltkugel am Container „Netz nicht internal“; so stand beim Host „kein Internet“ und bei jedem Container „direkt“. Weicht von der Zuordnung in 4.4 ab |
| D-67 | Netzzwecke und Hubs folgen der alten Version (`purpose_of`, `role_of`, `hubOf`): Ein Netz hat einen Zweck, wenn sein Bereich im Bereich des Zwecks liegt; ein Namensmuster zählt nur, wenn es gesetzt ist; Platzhalter `{service}` und `{hub}` (`{hub}` = `ROSDOCK_NET_PURPOSE_<ZWECK>_NAME`); eine Farbe nur aus `_COLOR`, sonst automatisch (6.21); kein geratener Hub: ohne Hub wird das Netz als Linie zwischen den Stacks gezeichnet | 2.1 verlangt Nachfragen vor dem Übernehmen; die alte Version riet das alphabetisch erste Mitglied und hatte eine feste Palette |
| D-68 | Die Prüfungen des IP-Plans (alt `ipAnalysis`) werden Funde mit Code: nur bei gesetzter Einstellung, ein Fund pro Objekt und Ursache mit der höchsten Stufe, Namensregel aus 6.19, Überschneidungen auch für IPv6. Der Planer bleibt wie bisher | die alte Version prüfte ohne Einstellung gegen `172.16.0.0/16`, hatte eine falsche Namensregel und mehrere Warnungen pro Ursache (6.19) |
| D-69 | Routen folgen dem Modell aus 6.15. Traefik: Eine Weiterleitung wird an der Art der Middleware erkannt (`redirectscheme`, `redirectregex`), Middlewares werden aus den Labels aller Container aufgelöst, auch gestoppter; die Prüfung der Health-Pfade (`rosdock.health`, mit der Falle bei `PathPrefix`) wird unverändert übernommen; VPN-Entrypoints kommen aus `_rosdock.yml` (D-81) statt aus dem festen Namen `wg_signage` | die alte Version erkannte Weiterleitungen am Namen, sah nur laufende Container und kannte nur Authentik |
| D-70 | Sablier wird am Label `sablier.enable=true` oder an der Traefik-Plugin-Middleware `sablier` erkannt | alt `sablier_of`, unverändert |
| D-71 | Verdeckte Argumente (6.18): Jedes Element von `Cmd` und `Entrypoint` wird einzeln und in sich geprüft (für `sh -c "…"`), in den Formen `--name=wert`, `name=wert`, `--name wert` und `-name wert`; Passwörter in URLs (`user:pw@`) werden immer verdeckt; Namensmuster gelten ohne Rücksicht auf Groß- und Kleinschreibung. `ROSDOCK_COMMAND_MASK` und das Label `rosdock.command` entfallen | das alte `mask_command` arbeitete auf einer Zeichenkette und ließ sich abschalten, was 5.5 nicht mehr erlaubt; zu viel zu verdecken schadet nicht, ein Klick deckt auf |
| D-72 | Ein Container hat den Docker-Socket, wenn die Quelle eines Bind-Mounts auf `docker.sock` oder `containerd.sock` endet oder ein übergeordneter Ordner der üblichen Sockets ist (`/`, `/run`, `/var/run`, `/run/docker`, `/var/run/docker`, `/run/containerd`) | das alte `isSock` übersah Mounts eines übergeordneten Ordners |
| D-73 | Der Eingang eines Hosts ist ein erkannter Reverse-Proxy (6.15) oder ein Container mit dem Label `rosdock.role: entry`. Das Raten „veröffentlicht 80 und 443“ und `ROSDOCK_VIEW_ENTRY_CONTAINERS` entfallen | 6.15 erkennt Proxys am Image oder über `_rosdock.yml`; Raten machte jeden Webserver zum Eingang. Weicht von der Zuordnung in 4.4 ab |
| D-74 | Der Egress-Proxy (`rosdock.role: egress`) funktioniert wie in der alten Version (`egressVia`, `inetAccess`: erreichbar über ein `internal`-Netz, Hilfsdienste aus dem eigenen Stack des Proxys ausgenommen, Umgehen gemeldet), zusammen mit D-66 | alte Logik, keine Schwäche gefunden |
| D-75 | Image-Updates folgen der alten Logik (`parse_ref`, `newer_tag`, `version_key`, `stable_newer` mit Kanal-Tags, `base_status`). **Erlaubte Registries werden nur in der Oberfläche gepflegt**: `registries` in `/_rosdock.yml`, jede Änderung ein Commit und ein Eintrag im Protokoll, Hinzufügen ohne erneute Bestätigung; ohne den Schlüssel gelten die neun öffentlichen Registries der alten Version. Token- und CDN-Hosts kommen aus einer festen, dokumentierten Tabelle und nur für Registries der Liste; nach der DNS-Auflösung keine private, Loopback- oder Link-Local-Adresse; nur HTTPS. Tag-Muster nutzen `regexp` von Go ohne Hilfsprozess. `ROSDOCK_REGISTRY_ALLOWED_HOSTS` entfällt; die Seite „Registries“ (Liste) kommt in A4.4, die Zugangsdaten in B3 | vom Auftraggeber am 2026-12-12 entschieden. Die Regel aus 5.9 bleibt, nur die Herkunft der Liste ändert sich; wer eine Registry hinzufügt, kann nur Anfragen ohne Zugangsdaten an öffentliche Adressen auslösen. Weicht von 4.4 und von der in 5.9 genannten Variable ab |
| D-76 | `ROSDOCK_UPDATE_COMMAND_TEMPLATE` und die SSH-Einstellungen der alten Version entfallen. Updates werden ab B2 (Ausrollen) und B5 (automatisch) in der Oberfläche angestoßen; bis dahin zeigt die Update-Seite, was neu ist, ohne Befehl | vom Auftraggeber am 2026-12-12 entschieden. Weicht von der Zuordnung in 4.4 ab |
| D-77 | Link zum Changelog: Label `rosdock.changelog`, sonst die Release-Seite aus `org.opencontainers.image.source` (GitHub, Codeberg, GitLab); nur Links mit `http(s)` | alt `changelog_url`; das Label steht nicht in der Liste von 2.1 |
| D-78 | Start- und Stoppzeiten leitet der Server aus `StartedAt` und `FinishedAt` des gelieferten Zustands ab, die Docker auf die genauen Zeiten setzt, und hält sie in `container_history` für `ROSDOCK_CORE_METRICS_RETENTION_DAYS` (Standard 7, ab A4.1); ein verschwundener Container wird zur Zeit des Zustands als entfernt vermerkt. Zeiten, in denen der Agent nicht erreichbar war, gelten als unbekannt (`host_gaps`). Mehrere Starts innerhalb einer Lieferung (wenige Sekunden) zeigen nur den letzten; die Zahl der Neustarts zeigt die anderen | alt `hist_*` (7 Tage, Datei); genaue Zeiten ohne Änderung an Protokoll oder Agent, nichts geht bei einer fehlgeschlagenen Lieferung verloren. Am 2026-12-12 vom Auftraggeber geändert, vorher „Docker-Events auf dem Agenten“ |
| D-79 | Der Graph ist ein eigenes TypeScript-Modul (reine Funktionen, Vitest), als SVG über Vue-Templates gezeichnet, ohne Graph-Bibliothek, mit dem Modell der alten Version (Stack-Rahmen, Hub-Kästen und Ringe, eine Spur pro Zweck, Spalte „ohne Mitglieder“, Gruppe „ohne Compose“, Internet-Wolke). Übernommene alte Tests: keine Überlappung, leere Hub-Netze, gemeinsamer Abstieg, keine Linien durch fremde Kästen, Egress-Fälle, geteilter Netz-Namensraum, Hub-Netz eines anderen Stacks, Suche, Kontrast der Chips, Filter, Beschriftung der Netze; angepasst: Schraffuren (neue Schutzarten), IP-Plan, Host-Auswahl als DNS-Baum; weggelassen: `wg_signage`, SSH-Befehl, alte Sprachdateien, JSON-Export (neu in A5) | 2.1 erlaubt das alte Layout als Vorlage; Grundsatz 1.5 |
| D-80 | Umgebungsvariablen gelten global (IP-Plan, Zwecke, Oberfläche); was pro Host verschieden ist, steht in `_rosdock.yml`. `ROSDOCK_CORE_COLLECT_INTERVAL_SECONDS` (Standard 30) und `ROSDOCK_CORE_DISK_USAGE_INTERVAL_SECONDS` (Standard 3600) werden am Server gesetzt und gehen in `poll.ok` (`settings`) an die Agenten, zusammen mit `redact_patterns`; am Host bleiben nur die Variablen für die Verbindung (5.4). Pro Agent einstellbar werden sie in B7 (6.13) | in der alten Version hatte jeder Host seine eigene Umgebung |
| D-81 | Neue Schlüssel in `_rosdock.yml`: `internet` (D-66; global, Standort, Agent), `vpn_cidrs` (WireGuard-Bereiche, 6.19; global, Standort, Agent), `proxies` (pro Containername: `kind`, Erreichbarkeit pro Entrypoint wie `{wg_signage: vpn}`; Agent), `ignore.networks` (`<netz>: {codes, reason}`; global, Agent), `registries` (D-75; global). Die Oberfläche schreibt Maschinen in die globale Datei; gelesen werden sie auch unter `sites.<site>`; eine Maschine an beiden Stellen ist ein Fund mit Stufe `error` | 6.2 benennt diese Schlüssel erst nach Rückfrage |
| D-82 | Aufdecken: ein direkter Auftrag pro Klick, für einen Wert oder für alle eines Containers; der Agent liest den Container neu und prüft dessen ID; ohne offenen Long-Poll des Agenten kommt sofort `agent.unreachable`, sonst wartet die Anfrage höchstens bis zum Ablauf des Auftrags (2 Minuten); höchstens 30 Mal pro Minute und Sitzung. Die Ablaufzeiten der Aufträge bleiben fest (beantwortet O-3) | R-3 nimmt Aufdecken ohne erneute Bestätigung hin; die Grenze begrenzt Last und massenhaftes Auslesen |
| D-83 | Netzfarben (6.21): 8 Farbfamilien mit je 3 Tönen; die Familie folgt aus einem Hash des Compose-Projekts (sonst des Netznamens), der Ton aus dem Netznamen; kein Grün, Gelb oder Rot; Tests prüfen den Kontrast nach AA und den Abstand der Farben bei simulierter Rot-Grün-Schwäche. Der Farbwähler fragt „alle Hosts“ oder „dieser Host“ | 6.21 verlangt stabile Farben, Familien pro Stack und Lesbarkeit |
| D-84 | Zeitzonen (8.1): `ROSDOCK_UI_DEFAULT_TIMEZONE_MODE` hat den Standard `browser`; `timezone` in `_rosdock.yml` muss ein IANA-Name sein; eine Abweichung der Uhr über 5 Minuten ist zusätzlich ein Fund | 8.1 |
| D-85 | Übersicht (9): Die Zahl der Updates kommt mit A4.4; wartende Aufträge bleiben bis B2 ausgeblendet; die Suche (Strg+K) läuft auf dem Server über Hosts, Container, Netze, IP-Adressen, Standorte und Maschinen | 9 |
| D-86 | Die Codes der Funde stehen in `docs/findings.md` (en/de). Für bekannte Images mit eigener Anmeldung schlägt rosdock `app-login` nur vor und setzt es nie; den Schalter, der das Label schreibt, gibt es ab B2 | 6.15: nie „geschützt“ melden, wenn es nicht sicher ist |
| D-87 | Der eigene Host des Servers (`ROSDOCK_CORE_HOST_NAME`): Sammler und Aufträge des Agenten liegen in `internal/hostrun`; der Agent liefert über seine Verbindung, der Server gibt den Zustand im Prozess an seine Registry und führt die Aufträge seines Hosts dort aus, höchstens 4 gleichzeitig. Zustand und Aufträge werden gespeichert wie bei einem Agenten (`host_snapshots`, `jobs`, Einträge im Audit-Log nennen den Host). Der Host hat keinen Schlüssel, keine Einladung und kein Long Poll; die Aktionen für Agenten (sperren, ersetzen, stummschalten, Vertrauen) gelten nicht für ihn, und die Liste der Agenten zeigt ihn nicht. Er gilt als erreichbar, solange der Server läuft; ob Docker antwortet, ist sein eigener Status. Der Server liest sein Docker über `ROSDOCK_DOCKER_HOST_URL` (Standard `/var/run/docker.sock`) und startet auch ohne. Er lädt die Einstellungen des Repositorys, bevor er Anfragen annimmt und bevor er sammelt, damit schon der erste Zustand seines Hosts und die ersten Einstellungen eines Agenten von `redact_patterns` verdeckt werden | vom Auftraggeber am 2026-12-13 bestätigt. „Derselbe Code wie im Agenten, ohne Netz“ (3); ein Agenten-Schlüssel für den eigenen Host legte einen Schlüssel in `_agents/`, den niemand ersetzen oder sperren kann |
| D-88 | **Host-Pakete, optional.** Ein kleines POSIX-sh-Skript `rosdock-host-check` kommt mit dem Agenten-Image (ausgegeben von `rosdock-agent host-script`); der Admin installiert es auf dem Host mit einem systemd-Timer (alle 6 Stunden), sodass ein Image-Update nie Code austauscht, den root ausführt. Es läuft als root: `apt-get update` (wartet auf die apt-Sperre), die aktualisierbaren Pakete mit installierter und neuer Version und ob sie aus einer Sicherheitsquelle kommen, und ob ein Neustart nötig ist (`/var/run/reboot-required`; außerhalb von Containern wie LXC zusätzlich der laufende gegen den neuesten installierten Kernel). Es schreibt ein einfaches Zeilenformat, kein JSON, in einen Ordner, **Standard `/opt/rosdock/host-check/`** (D-91), neben die `compose.yaml` des Agenten; ein anderer Ordner ist eine Option des Skripts, atomar per Umbenennen. Der Agent, und der Server für seinen eigenen Host (D-87), liest den Ordner **nur lesend** unter dem festen Containerpfad `/host-check`; welcher Host-Ordner das ist, entscheidet die Einbindung. **Ohne Einbindung ist die Funktion aus**, ohne Warnung und ohne Variable; ein eingebundener Ordner ohne Datei oder mit einer, die älter als zwei Tage ist, erscheint als veraltet, ein Skript, das älter als das Image ist, als nicht aktuell. Der Agent prüft den Inhalt streng und mit Größengrenzen und schickt ihn mit dem Zustand. rosdock zeigt die Updates (davon Sicherheit) und „Neustart nötig“ auf der Hostseite und in der Hostliste, wo beides als Problem sortiert; es installiert nichts. Zuerst apt, andere Paketverwaltungen später. Ohne Bauabschnitt zurückgestellt (D-128) | vom Auftraggeber am 2026-12-13 entschieden. Eine Datei statt eines Ports auf 127.0.0.1: Der Agent behält keinen lauschenden Port (2), niemand sonst auf dem Host kann etwas melden, und das Ergebnis wartet, während der Agent nicht läuft. Ein eigener Ordner statt des Datenordners des Agenten: Der enthält den privaten Schlüssel des Agenten (Rechte 0700) und gehört allein dem Agenten |
| D-89 | Jeder Stand wird intern als Image gebaut und getestet, bevor er veröffentlicht wird (D-134); die öffentlichen Images: D-136 | interner Ablauf |
| D-90 | Interner Ablauf der CI; die Prüfungen auf GitHub: D-137 | |
| D-91 | **Der eigene Ordner und die Netze von rosdock.** Auf jedem Host liegt rosdock in **`/opt/rosdock`**, außerhalb des Stack-Ordners `/opt/docker`: `compose.yaml`, `secrets/` und der Datenordner **`./data`**, eingebunden als `./data:/data` statt eines benannten Volumes, sodass er neben der Compose-Datei liegt und mit ihr gesichert wird (Server: Schlüssel, Datenbank, Repo; Agent: sein Schlüssel). Das Compose-Projekt heißt `rosdock` (`name: rosdock`). Der Server hängt nur im Netz **`rosdock`** (`172.30.0.0/28`, dynamische Adressen nur aus `172.30.0.8/29`), das er mit niemandem außer dem Reverse-Proxy teilt; der Proxy tritt mit der festen Adresse `172.30.0.2` bei, der einzigen in `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS`, und rosdock veröffentlicht keinen Port. Der Agent hängt in seinem eigenen Netz **`rosdock-agent`** (`172.30.0.16/28`) und veröffentlicht keinen Port. Das gilt für `examples/`, den Kopierblock der Einladung (D-51) und das Ansible-Beispiel, das auch einen Ordner in `/opt/docker` ablehnt; `examples/examples_test.go` prüft es | vom Auftraggeber am 2026-12-13 entschieden. `./data` in `/opt/docker/rosdock` bräche D-19: Übernahme oder Ausrollen eines Stacks könnten den Schlüssel des Agenten lesen oder ins Repo bringen. Ein Netz, das andere Container mitbenutzen, ließe jeden von ihnen am Proxy vorbei an rosdock und im Modus `proxy` den Benutzer-Header selbst schicken. Ein fester Bereich hält die Beispiele von rosdock an seine eigenen Regeln (6.19) |
| D-92 | **Umgebungsvariablen nur, wo sie nötig sind.** Eine Variable gibt es nur für das, was feststehen muss, bevor der Server sein Repo liest, oder was über die Sicherheit entscheidet: Datenordner, Ports, Anmeldung, vertrauenswürdige Proxys, Git-Remote, Logs und die Verbindung der Agenten; die Variablen aus A1 bis A4.1 bleiben. Alles andere wird in der Oberfläche gepflegt und in `/_rosdock.yml` gespeichert, jede Änderung ein Commit und ein Eintrag im Protokoll, wirksam ohne Neustart; eine Datei, die sich nicht lesen lässt, behält ihren letzten gültigen Inhalt (D-48). Für A4.2 ersetzt der Schlüssel `ip_plan` die Variablen `ROSDOCK_NET_*` (Zwecke als Liste, deren Reihenfolge `ROSDOCK_NET_PURPOSE_ORDER` ersetzt) und der Schlüssel `graph` die Variablen `ROSDOCK_UI_COLLAPSE_NETWORKS_AT_COUNT` und `ROSDOCK_UI_LINES_MAX_MEMBERS`; beide werden auf der Seite „IP-Plan und Graph“ der Einstellungen bearbeitet. Die Einstellungen späterer Abschnitte aus 4.4 (`ROSDOCK_UPDATE_*`, `ROSDOCK_QUEUE_MAX_PARALLEL`) werden in ihrem Abschnitt an dieser Regel gemessen | vom Auftraggeber am 2026-12-13 entschieden. Wer ins Remote pushen kann, kann auch diese Einstellungen ändern; das ist nur für Einstellungen tragbar, die keine Sicherheitsregel schwächen können, deshalb bleiben Anmeldung, Proxys und Remote Variablen. Standorte (seit A3) und Maschinen sind die hingenommene Ausnahme: Sie bestimmen den Rahmen der Maschinen-Tokens (R-22). Weicht von der Zuordnung in 4.4 ab |
| D-93 | **Der Standort wird nur am Server gepflegt.** Standort und Maschine eines Agenten stehen im Repo des Servers: gesetzt in der Oberfläche, über die API (eine Einladung nimmt einen Standort nur mit einem Token an, dessen Rahmen ihn nennt, 5.8) oder durch Bearbeiten des Repos. Der Agent hat dafür keine Variable, kennt ihn nicht und schickt nichts, was ihn ändert; ein kompromittierter Agent kann sich also nicht in einen anderen Standort und damit in den Rahmen anderer Tokens verschieben | vom Auftraggeber am 2026-12-13 entschieden. So schon seit A3; festgehalten, weil der Standort den Rahmen der Maschinen-Tokens bestimmt |
| D-94 | Zuschnitt von A4.2 (D-61): der Graph ohne Internet-Wolke, Globen und Egress (D-66, D-74) und ohne den Schutz der Routen, die an Proxys und Internetzugang hängen (A4.3); bis dahin ist nur ein Container mit `rosdock.role: entry` ein Eingang. Der IP-Plan mit Matrix, Stack-Raster, Fortschritt und Planer; seine Prüfungen (D-68) und die Farben der Zellen nach Fund kommen mit den Funden in A4.3. Maschinen ohne Prometheus-Werte und ohne Gäste aus dem pve-exporter (A5); widersprüchliche Standorte und eine Maschine an zwei Stellen erscheinen bis A4.3 als Hinweis, danach als Fund `error`. Die Übersicht bekommt die Spalten Fehler (A4.3), Updates (A4.4) und wartende Aufträge (B2) mit ihren Abschnitten | vom Auftraggeber am 2026-12-13 bestätigt |
| D-95 | **Dienstnummern und Planer.** Die Nummer eines Hub-Netzes zählt in /24-Schritten vom Anfang des Bereichs seines Zwecks, ab 1. Der `cidr` eines Zwecks ist IPv4 von /16 bis /23. Der Planer wird übernommen: Compose-Blöcke zum Kopieren, ein Stack-Netz mit dem nächsten freien /24 aus `stack_cidr` (ab dem kleinsten belegten weitergezählt) und einem zufälligen IPv6-ULA-/64, Hub-Netze `internal: true` mit einer Nummer für alle gewählten Zwecke und den Befehlen `docker network connect`; er bietet keine Nummer jenseits des kleinsten Zweckbereichs an. Der Hinweis `traefik.docker.network` kommt in A4.3 zurück, wenn der Hub als Traefik erkannt ist; ins Repo schreiben kommt mit dem Editor (B2). Ohne `stack_cidr` gibt es weder Stack-Raster noch Stack-Planer | vom Auftraggeber am 2026-12-13 bestätigt. Die alte Version (`numbering`, `planHub`) nahm das dritte Oktett als Nummer und addierte sie zum Anfang des Bereichs, was nur bei /16 stimmt; Planer aus `ipPlanner`, `planCommands`, `nextStackNet` |
| D-96 | **Fortschritt aus dem alten flachen Netz** (`ip_plan.legacy_network`): erledigt ist ein Container außerhalb des alten Netzes, der in mindestens einem Hub-Netz hängt; offen ist ein Container im alten Netz; Eingänge und Hubs zählen nicht | vom Auftraggeber am 2026-12-13 bestätigt. Das alte `renderIp` zählte `traefik.enable=true` und kannte damit nur Traefik |
| D-97 | **Farbwähler** (6.21, D-83): einer der 24 Töne der Palette oder ein beliebiges `#rrggbb`; die dunkle Schrift `#1b1f27` oder weiße wählt rosdock selbst, je nachdem, was stärker absetzt: Bei der Palette reicht das mindestens für WCAG AA, bei einer freien Farbe mittlerer Helligkeit (etwa `#808080`: 4,2:1 und 4,0:1) für keine der beiden; eine freie Farbe nahe an Grün, Gelb oder Rot gibt eine Warnung und wird trotzdem gespeichert. Jede Änderung ist ein Commit und ein Eintrag im Protokoll, ohne erneute Bestätigung; „dieser Host“ schreibt `<host>/_rosdock.yml`, auch für den eigenen Host des Servers | vom Auftraggeber am 2026-12-13 bestätigt |
| D-98 | **Maschinen in der Oberfläche** (6.24, D-81): Formulare für eine Maschine (Name, Standort, Gäste ohne rosdock mit Art und VMID) und für die Maschine eines Agenten (Name, Art, VMID), jede Änderung ein Commit und ein Eintrag im Protokoll, ohne erneute Bestätigung. Neue Maschinen kommen in die globale Datei, vorhandene werden dort geändert, wo sie stehen. Eine Maschine, auf die Agenten zeigen, lässt sich nicht löschen; die Antwort nennt sie. Namen von Maschinen folgen der Regel für Standortnamen. Widerspricht der Standort eines Agenten in `sites` dem Standort seiner Maschine, erscheint der Agent beim Standort der Maschine und zählt für den Rahmen keines Maschinen-Tokens. `/api/v1` bekommt in A4.2 keine Endpunkte für Maschinen | vom Auftraggeber am 2026-12-13 bestätigt, zusammen mit D-93. Die sichere Richtung: Ein Widerspruch darf den Rahmen eines Tokens nicht erweitern |
| D-99 | **Startseite, Standorte, Hostliste** (9, 1.9): Mit Standorten zeigt die Startseite je Standort eine Karte mit Hosts, nicht erreichbaren Agenten und Containern (laufend von allen), Probleme zuerst, und eine Karte „ohne Standort“; ohne Standorte ist sie die Hostliste. Die Seite eines Standorts listet seine Maschinen (mit Zahl und Zustand ihrer Gäste) und seine Hosts, beides sortier- und filterbar. Die Hostliste zeigt die Spalten Standort und Maschine nur, wenn es welche gibt, sortiert standardmäßig Probleme zuerst und nach Namen wie ein DNS-Baum (Teile von rechts); die eigene Host-Klappliste der alten Version entfällt. Stummgeschaltete Agenten sind kein Problem und erscheinen grau als „stumm“ | vom Auftraggeber am 2026-12-13 bestätigt. Angepasst aus dem alten Test „Host-Auswahl … DNS-Baum“ (D-79) |
| D-100 | **Suche** (Strg+K, erweitert D-85): auf dem Server über Hosts, Container, Netze, IP-Adressen (die Adresse eines Containers oder das Subnetz, das sie enthält), Standorte, Maschinen, Stacks (Compose-Projekte) und Gäste; ab 2 Zeichen, höchstens 8 Treffer je Gruppe | vom Auftraggeber am 2026-12-13 bestätigt |
| D-101 | **Modell des Graphen auf dem Server, Layout im Browser.** Der Server bestimmt Zweck, Hub und Farbe jedes Netzes in Go (`GET /api/hosts/{agent}/graph`); das TypeScript-Modul aus D-79 ordnet an und zeichnet. Unter 640 px ist der Graph eine Liste (Stack, Container, Netze); ein Knopf öffnet ihn im Vollbild mit Ziehen und Zoom mit zwei Fingern | vom Auftraggeber am 2026-12-13 bestätigt. Funde, Suche und Übersicht brauchen ab A4.3 dieselbe Einordnung auf dem Server |
| D-102 | **Nachbeobachtung nach einem Update**. Nach `up -d` beim Ausrollen (6.9), in einer Welle (6.10) und bei automatischen Image-Updates (6.11) beobachtet rosdock die Container eine Zeit lang, **Standard 2 Minuten**. Es gibt einen Wert für alle, in `_rosdock.yml` und in der Oberfläche einstellbar; keine Umgebungsvariable und kein Label pro Container (D-92). Beobachtet werden Neustarts, Exit-Code und Healthcheck sowie Logzeilen mit Warnung oder Fehler (`WARN`, `ERROR`, `FATAL`, `panic`, `Traceback`, `level=warn`, `level=error`; weitere Muster in `_rosdock.yml`). Das Ergebnis steht am Auftrag und am Container: „sauber“, „mit Warnungen (n)“ oder „Fehler“, dazu höchstens 20 auffällige Zeilen, vorher geschwärzt mit den Regeln aus A4.1 (Logs können Geheimnisse enthalten). rosdock meldet nur: Es gibt kein automatisches Zurück (das bleibt beim Selbst-Update, 6.9); in einer Welle halten Fehler und Neustarts die Welle an, Warnungen nur, wenn das eingestellt ist. Zeilen, die schon vor dem Update kamen, zählen vorerst mit. Namen der Schlüssel legt B2 fest; gebaut in B2 | vom Auftraggeber am 2026-12-13 entschieden. Ergänzt 6.9 bis 6.11: Dort endete ein Auftrag mit `up -d`, und „stabil“ in 6.10 war nicht bestimmt. Nur ein Wert statt eines Labels pro Container, weil der Auftraggeber möglichst wenige Stellschrauben will |
| D-103 | Renovate schreibt erzeugte Dateien wie `THIRD_PARTY_LICENSES` selbst; interner Ablauf | |
| D-104 | **Benachrichtigungen** (6.25). Der Server schickt Ereignisse über ausgehende Kanäle, aufgebaut wie bei Uptime Kuma (ein Adapter je Dienst mit `send`), aber mit wenigen eigenen Adaptern: `webhook` (festes JSON oder ein eigener Body aus einer `text/template`-Vorlage über dieselben Felder, Zusatz-Header), `ntfy`, `gotify`, `email` (SMTP) und `apprise` (eine Apprise-API), über die die übrigen Dienste gehen (Telegram, Discord, Matrix, Teams, Signal, SMS …). Ereignisse kommen in Gruppen (Agenten, Container, Ausrollen, Host, Funde, Repo, Sicherheit; später Wellen, Updates, Agenten pflegen, Aufgaben), jedes mit einer Schwere (Info, Warnung, Fehler). Regeln je Kanal: Gruppen, niedrigste Schwere, wahlweise nur bestimmte Standorte oder Hosts; keine Regeln pro Container oder pro Ereignis. Je Ursache eine Meldung, bis sie behoben ist, dann eine „wieder gut“; höchstens 30 je Kanal und Stunde, darüber eine Sammelmeldung; ein stummgeschalteter Agent (6.23) meldet nichts. Kanäle und Regeln in `_rosdock.yml` und in der Oberfläche, keine Umgebungsvariable (D-92); die geheimen Teile mit sops/age verschlüsselt im Repo (6.8), nie in der Datenbank (5.11). Ein im Remote angelegter oder geänderter Kanal sendet erst nach einer Bestätigung in der Oberfläche (R-22). Nur der Server sendet; Ziele im internen Netz sind erlaubt, keine Umleitungen zu einem anderen Host, Zeitlimit 10 s, drei Versuche, von der Antwort zählt nur der Status. Gebaut in einem eigenen Bauabschnitt B3.1 direkt nach B3; spätere Abschnitte ergänzen ihre Ereignisse | vom Auftraggeber am 2026-12-13 entschieden. Der Plan hatte keine Benachrichtigungen. Rund 100 Adapter wie bei Uptime Kuma wären Code, Secrets und Tests für Dienste, die hier niemand prüfen kann; Apprise deckt sie ab. Nicht vor B3, weil es ohne sops/age keinen Ort für die Secrets gibt |
| D-105 | **Aufgaben** (6.26). Eine schlanke Aufgabenliste in rosdock, in der Datei `_tasks.yml` des Repos, nicht in der Datenbank; jede Änderung in der Oberfläche ist ein Commit mit dem Namen der angemeldeten Person (D-92), so steht der Verlauf in Git. Eine Aufgabe hat einen Titel (reiner Text, höchstens 200 Zeichen), einen Text in Markdown (höchstens 10 KB), offen oder erledigt mit Zeitpunkt und Person, Priorität niedrig, normal oder hoch, freie Tags, wahlweise ein Fälligkeitsdatum (ein Tag; überfällig ab dem Folgetag in der Zeitzone des Servers) und Verknüpfungen zu Hosts, Stacks, Containern (über Host und Namen), Standorten und Maschinen; höchstens 2 000 Aufgaben. Markdown wird in Bausteine zerlegt und direkt als Vue-Elemente aufgebaut, nie als HTML-String und nie mit `v-html` (5.10); HTML im Text erscheint als Text, Links nur `http`, `https` und `mailto`, keine Bilder. Eine Seite mit Filtern, ein Kasten „Offene Aufgaben“ auf der Startseite, Zahl und „Aufgabe anlegen“ an Host, Stack und Container, die Suche (D-100); später eine Gruppe „Aufgaben“ in den Benachrichtigungen (D-104) und die Aufgaben im JSON-Export, nicht im anonymisierten. Nicht in der ersten Stufe: Zuweisung, Kommentare, Anhänge, Abgleich mit Issues in Gitea oder GitHub. Gebaut in einem eigenen Bauabschnitt A6 nach A5 | vom Auftraggeber am 2026-12-13 entschieden (Repo, A6 nach A5, Fälligkeitsdatum). Markdown auf Wunsch des Auftraggebers. Im Repo statt in der Datenbank: Verlauf, Pflege im Editor und ein neuer Server kosten nichts; der Preis ist ein Commit je Änderung. A6 braucht nur Hosts, Standorte und Maschinen, die es seit A4.2 gibt |
| D-106 | **Gestaltung: eigenes Designsystem** (Bauabschnitt G1, nach A4.2 und vor A4.3). Die Oberfläche bekommt ein eigenes kleines Designsystem, kein CSS-Framework (4.2): Farben, Abstände, Schriftgrößen, Radien und Höhen als CSS-Variablen an einer Stelle, dazu Vue-Bausteine, die jede Seite nutzt (Seitenkopf mit Aktionen, Kasten mit Kopfzeile, Liste von Angaben, Knopf in vier Arten, Zustandsplakette, Hinweis, Formularfeld, leerer Zustand, Tabelle, Tabs). Der Stil mischt zwei Entwürfe: von B die dichte, ruhige Darstellung für viele Daten (kleine Schrift, Kästen mit Kopfzeile, technische Werte in Festbreitenschrift), von C die Zusammenfassung in normaler Sprache im Seitenkopf und Hinweise zu Problemen als eigener Kasten mit einem nächsten Schritt. Bedienelemente auf Touch-Geräten mindestens 44 × 44 px, mit Maus mindestens 24 × 24 px (9, WCAG 2.5.8). Texte nach `docs/i18n/glossary.de.md` („Für wen wir schreiben“), ohne direkte Anrede. Ablauf: Bildschirmfotos aller Seiten und Mängelliste; Variablen, Bausteine und eine Musterseite, die nur im Entwicklungsmodus erreichbar ist; Freigabe des Aussehens durch den Auftraggeber an der Musterseite; Umbau aller Seiten mit den E2E-Tests in allen sechs Projekten. Ab A4.3 nutzen neue Seiten nur diese Bausteine. Wiederkehrende Elemente und Abläufe werden nie pro Seite nachgebaut (9, „Bausteine statt Einzelanfertigung“). Farben aus dem Signet, je mit Zeichen, Text (mindestens 4,5:1 auf Weiß und auf der Tönung) und Tönung: Navy `#1B4F72` als Hauptfarbe (weiße Schrift 8,7:1); Blau `#2E86AB`, Text `#186F91`, Tönung `#E3F0F8` für Links und Hinweise; Rot `#E4572E`, Text `#BA3607`, Tönung `#FBE4DE` für Fehler; Amber `#F2A541` nur als Fläche mit Schrift im dunklen Navy des Logos `#12344B` (6,3:1; das normale Navy erreicht dort nur 4,25:1), Zeichen und Text `#9A5700`, Tönung `#FDF0D9` für Warnungen; Grün (nicht im Logo, Helligkeit und Sättigung des Logo-Blaus) `#539261`, Text `#3A7548`, Tönung `#E6F4E9` für „in Ordnung“; Grau aus Navy `#65747F`, Text `#5C6A74`, Tönung `#EEF1F5` für Ruhiges. Ein Zustand zeigt immer Symbol und Wort. | Vom Auftraggeber am 2026-12-14 entschieden, nachdem die Hostseite „wie hingeschmissen“ aussah: Design ist der nächste Bauabschnitt; Entwurf B geht in die richtige Richtung, gewünscht ist eine Mischung aus B und C; eigenes System statt daisyUI; 44 px nur bei Touch; unpersönliche Texte. Am selben Tag den Entwurf der Hostseite als Mischung aus B und C für gut befunden und gewünscht, dass sich Rot, Gelb und die anderen Farben am Logo orientieren und wiederkehrende Elemente als Bausteine gebaut werden, damit nicht jede Seite das Rad neu erfindet. Ein eigenes System, weil Tailwind und daisyUI 4.2 widersprechen, ein Build-Werkzeug mit nativen Binärdateien mitbrächten und ihr Standardlook für die dichte Darstellung stark umgebogen werden müsste |
| D-107 | **Schriften selbst ausgeliefert** (G1). Die Oberfläche nutzt die Schriften des Entwurfs: Inter für Text, Space Grotesk für Überschriften und große Zahlen, IBM Plex Mono für technische Werte. rosdock liefert sie selbst als woff2 aus, aus den npm-Paketen von Fontsource, nur den lateinischen Zeichensatz; nie von einem fremden Server (5.10). Fehlt ein Zeichen, springt die Systemschrift ein. Die Schriften stehen unter der SIL Open Font License 1.1, die nur die Schrift selbst betrifft; sie ist deshalb für Schriften zusätzlich erlaubt (4.3), für Pakete unter `@fontsource/` und `@fontsource-variable/` | Vom Auftraggeber am 2026-12-14 bestätigt. Google Fonts verbietet die CSP, und jeder Seitenaufruf ginge an Google; Systemschriften sähen je nach Rechner anders aus als der freigegebene Entwurf |
| D-108 | **Rahmen der Oberfläche** (G1). Kopfzeile wie im Entwurf: Signet und Name, ein Suchfeld mit dem Hinweis Strg+K, ein kleiner Knopf mit der gewählten Zeitzone, der ein Menü mit Zeitzone und Sprache öffnet, und Abmelden. Unterseiten heben ihren Bereich in der Navigation hervor (ein Host den Punkt „Hosts“). Unter 640 px stehen unten fünf Punkte: Übersicht, Hosts, Agenten, Protokoll und „Mehr“ mit Maschinen, Repo, API-Tokens und Einstellungen; eine Zahl an einem Punkt unter „Mehr“ steht auch an „Mehr“. Seiten unterhalb eines Bereichs zeigen einen Pfad (Hosts / web-01) statt eigener Zurück-Links | Vom Auftraggeber am 2026-12-14 bestätigt. Acht Punkte passten unten nicht nebeneinander, zwei große Auswahlfelder für Zeitzone und Sprache drängten die Suche in eine Lupe, und es gab drei Arten von Zurück-Links |
| D-109 | **Musterseite und Zuschnitt von G1**. Die Musterseite ist ein eigener Einstieg `web/patterns.html`, den nur der Entwicklungsserver (`npm run dev`) ausliefert; sie kommt nicht nach `dist/` und nicht ins Image. Zur Freigabe wird sie zusätzlich als private Seite veröffentlicht. G1 hat zwei Teile: G1.1 Variablen, Schriften, Bausteine und Musterseite, Merge nach der Freigabe; G1.2 Umbau aller Seiten und des Rahmens mit dem Review `docs/security/reviews/G1.md`. Es gibt eine Dichte; den Schalter kompakt/bequem aus dem Entwurf gibt es nicht, Touch-Geräte bekommen über `pointer: coarse` 44 px. Der Fokusrahmen ist Blau aus dem Logo, nicht Rot, und Ränder von Eingabefeldern erreichen mindestens 3:1 (WCAG 1.4.11) | Vom Auftraggeber am 2026-12-14 bestätigt. Die Freigabe soll ohne laufenden Server und auf jedem Rechner möglich sein; ein Schalter wäre eine Stellschraube mehr. Der rote Fokusrahmen ließ ein leeres Feld wie einen Fehler aussehen |
| D-110 | **Agent, der nie verbunden war**. Ein angelegter Agent, der sich noch nie gemeldet hat, ist kein Problem: Die Standortkarte zeigt ihn in einer eigenen ruhigen Zeile („1 Agent wartet auf Einrichtung“), die Hostliste einen Strich statt „0 von 0 laufen“, die Seite des Agenten nur die Angaben, die es schon gibt. Umgesetzt in G1.2 | Vom Auftraggeber am 2026-12-14 bestätigt. Bei der Bestandsaufnahme von G1 meldete ein Standort „Alles in Ordnung“, ohne den wartenden Agenten zu nennen |
| D-111 | **Modus `proxy` ohne erneute Bestätigung; Abmelden über den Login-Proxy** (nach A2, abweichend von 5.2). Im Modus `proxy` schützt allein der Login-Proxy rosdock: Routen unter `/api/confirm/` brauchen nur die Sitzung, `Origin` und das CSRF-Token, `POST /api/confirm/session` antwortet 409 `auth.reconfirm.unneeded`, und das Eintippen des eigenen Benutzernamens entfällt. `ROSDOCK_AUTH_PASSWORD*` und `ROSDOCK_AUTH_TOTP_SECRET*` sind im Modus `proxy` beim Start ein Fehler. Vor dem Sperren oder Ersetzen eines Agenten fragt die Oberfläche selbst „Wirklich …?“. Neue optionale Variable `ROSDOCK_AUTH_PROXY_LOGOUT_URL` (nur Modus `proxy`, `https://`, `http://` nur für localhost): Mit ihr zeigt die Oberfläche einen Knopf zum Abmelden, der die Sitzung in rosdock beendet und danach diese Adresse öffnet; ohne sie gibt es keinen Knopf. Dazu: Abgelaufene Maschinen-Tokens zählen nicht mehr gegen die Grenze von 200. Im Modus `password` dürfen `ROSDOCK_AUTH_PASSWORD` und `ROSDOCK_AUTH_TOTP_SECRET` weiter direkt gesetzt werden, neben den Formen mit `…_FILE`; dass ein Angemeldeter sie dann am eigenen Container des Servers aufdecken kann, ist angenommen (Bedrohungsmodell R-3) | Vom Auftraggeber am 2026-12-14 beim Bestätigen der eigenen Festlegungen von A2 entschieden. Ab B2 kann eine Sitzung einen Container ausrollen, der jede Datei auf dem Host liest, auch ein Passwort oder TOTP-Geheimnis von rosdock; eine eigene Bestätigung schützte also nicht gegen eine gestohlene Sitzung beim Login-Proxy, das Eintippen des Benutzernamens tat es nie. Eine Abmelde-Adresse im Repo könnte jeder mit Schreibrecht auf eine gefälschte Anmeldeseite umbiegen, deshalb ist sie eine Umgebungsvariable |
| D-112 | **Nichts aus dem Internet** (nach G1, zu 5.10). Die Oberfläche lädt nichts von einem fremden Server: keine Schriften, keine Skripte oder Stylesheets von CDNs, keine Bilder, Icons, Karten, Zählpixel oder Statistikdienste; alles liefert rosdock selbst aus. Ein Link, den jemand selbst anklickt, ist erlaubt. Drei Prüfungen: Die CSP nennt in jeder Direktive nur `'self'` oder `'none'` (`TestPolicy`, auch ohne Schema wie `fonts.googleapis.com`); `watch()` in den Ende-zu-Ende-Tests schlägt bei jeder Anfrage an einen anderen Host als `localhost` fehl, auch wenn die CSP sie zuließe; die CI ruft nach dem Job `web` den gemeinsamen Workflow `fremdquellen` der internen CI auf, der den Quelltext und die gebaute Oberfläche (Artefakt `oberflaeche`) durchsucht | Vom Auftraggeber am 2026-12-14 gewünscht. Jeder Seitenaufruf bei einem fremden Server verriete dem Dritten die Adresse des Admins und wann er rosdock benutzt, ohne Internet fehlte die Datei, und ein fremder Server könnte Code in die Oberfläche bringen. Die CSP verbietet es schon, aber nur der Browser merkt es und nur auf Seiten, die ein Test öffnet; der Workflow findet es vorher, auch in Paketen, und lässt sich in anderen Repos nutzen |
| D-113 | **Maschinen-Tokens ohne Ablauf** (abweichend von 5.8 und D-52). Beim Anlegen gibt es „Läuft nie ab“ als eigene Wahl neben einem Ablauf in Tagen (weiter höchstens 365, vorgeschlagen 90). Die API will das ausdrücklich: `never_expires: true` ohne `expires_days`; fehlende Tage bleiben ein Fehler, damit ein Client, der sie vergisst, kein Token ohne Ende bekommt. Der Dialog warnt (Adressbereiche beschränken, nicht mehr gebrauchte Tokens widerrufen) und zeigt beim Tippen der Tage den Tag des Ablaufs; die Liste markiert ein Token ohne Ablauf und jedes, das seit über 90 Tagen nicht benutzt wurde (aus `last_used`, oder seit dem Anlegen, wenn es nie benutzt wurde). `api_tokens.expires` darf NULL sein (Migration 5); der Protokolleintrag sagt `expires: never`; solche Tokens zählen gegen die Grenze von 200 | Vom Auftraggeber am 2026-12-14 gewünscht. Ein Playbook oder ein Monitoring, das jahrelang läuft, fiele sonst alle 90 Tage ohne Vorwarnung aus. Das Risiko, dass so ein Token nach außen gerät und wirkt, bis es jemand widerruft, ist als R-23 angenommen; Warnung, Markierungen in der Liste, Adressbereiche und das Protokoll jeder Anfrage halten es klein |
| D-114 | **Dichtere Tabellen, Hinweistexte und feste Begriffe** (nach G1; erweitert die Regel „Symbol und Wort“ aus D-106 für dichte Tabellen). Neue Bausteine: `UiTip` (Hinweistext beim Darüberfahren, beim Fokus und beim Antippen; Screenreader lesen den Text an Ort und Stelle, Auftrag 9 „nichts nur per Hover“), `UiRing` (wie sich ein Ganzes auf wenige Teile verteilt, das Ganze als Zahl in der Mitte; Farben der Zustände, was nicht läuft als helle Spur `--color-grey-track`), `UiCodeField` (ein Eingabefeld für den Einmalcode, das wie eine Reihe Kästchen aussieht, damit Einfügen und Passwortmanager weiter funktionieren). Hostliste: die Container als Ring aus laufend, ungesund und läuft nicht (schlafend mit Sablier folgt in A4.3), die Teile in Worten im Hinweistext und auf dem Handy; Docker-Version und System nur auf der Seite des Hosts; der eigene Host des Servers als Pille mit Hinweistext; Datum über der Uhrzeit. Container eines Hosts: Zustand und Gesundheit als zwei Kacheln mit eigenen Symbolen, die Wörter im Hinweistext und auf dem Handy; der Stack unter dem Namen; Ports kurz (alle Adressen ohne Adresse, IPv4 und IPv6 einmal). Der Graph heißt auf Deutsch „Netzplan“; unter 640 px stehen statt der Liste der Container, die der Reiter „Container“ schon hat, ein Hinweis zum Querhalten und ein Knopf für das Vollbild (abweichend von Auftrag 9, dort geändert). Deutsch „Physischer Rechner“ (kurz „physisch“) statt „Direkt (Bare Metal)“. Der Abschnitt „Nicht verwenden“ in `docs/i18n/glossary.de.md` nennt Wörter, die die deutsche Oberfläche nicht verwendet; `TestGermanAvoidedWords` schlägt fehl, wenn eines zurückkommt. Anmeldung: Sprache oben rechts in der Ecke. Abmelden als Symbol mit seinem Namen als Tooltip, wie auf dem Handy | Vom Auftraggeber am 2026-12-14 gewünscht: Tabellen zu breit (die Container eines Hosts brauchten bei 1160 px seitliches Scrollen), die Sprache unter der Anmeldung wirkte hingeworfen, manche Wörter waren für Einsteiger unklar. Ein einmal entschiedener Begriff soll in späteren Änderungen gleich bleiben, deshalb der Test |
| D-115 | **Zuschnitt von A4.3** (verfeinert D-61): zwei Teile, jeder mit eigenem Pull Request und Sicherheits-Review. **A4.3.1 Routen:** das Modell aus 6.15 mit Adaptern für Traefik (Labels und dynamische Dateien), caddy-docker-proxy, Caddyfile, nginx-proxy, SWAG (Labels und Konfigurationen) und cloudflared (`config.yml`); Nginx Proxy Manager nur erkannt (D-62); Login-Dienste; Internetzugang (D-66), Egress (D-74) und Sablier (D-70); der Graph mit Internet-Wolke, Globen und dem Schutz der Routen; Routen an Host und Container; die Formulare aus D-117. **A4.3.2 Funde:** die Regeln aus 6.19, die Prüfungen des IP-Plans (D-68), Abweichung der Uhr (D-84), widersprüchliche Standorte und eine Maschine an zwei Stellen als `error` (D-94), Warnungen zu offenen Routen, Ausblenden (D-118), die Tabelle `findings` (D-120), die Seiten aus D-122 | vom Auftraggeber am 2026-12-15 bestätigt. A4.3 in einem Teil wäre so groß wie A4.1; Funde brauchen die Routen, nicht umgekehrt |
| D-116 | **Welche Dateien im Repo zu einem Proxy gehören** (verfeinert D-63). Der Stack-Ordner eines Proxys folgt aus dem Compose-Label `com.docker.compose.project.working_dir` des Proxy-Containers: Der übergeordnete Ordner ist der Stack-Ordner des Hosts, der letzte Teil der Stack. Ein Bind-Mount, dessen Quelle unter diesem übergeordneten Ordner liegt, entspricht demselben relativen Pfad unter `<agent>/` im Repo (`/opt/docker/traefik/dynamic` wird zu `<agent>/traefik/dynamic`). Der Pfad wird vorher bereinigt; ein Pfad mit `..`, außerhalb des übergeordneten Ordners oder ohne das Label (`docker run`) bleibt „nicht ausgewertet“. Der Server liest nur Git-Objekte eines festen Commits im Ordner dieses Agenten (6.1). Die in D-63 genannte Variable `ROSDOCK_DOCKER_STACKS_DIR` kommt mit B1, wo der Agent sie zum Lesen und Schreiben der Stacks braucht | vom Auftraggeber am 2026-12-15 bestätigt. Keine neue Variable (D-92); ein manipulierter Agent kann den Server nur auf Dateien seines eigenen Ordners lenken |
| D-117 | **Einstellungen aus A4.3 in der Oberfläche** (D-92): Formulare für `internet` (global, Standort, Agent), `vpn_cidrs` (global, Standort, Agent), `proxies` (Agent) und `auth_providers` (global, Agent). Jede Änderung ist ein Commit und ein Eintrag im Protokoll, ohne erneute Bestätigung; eine Änderung aus dem Remote wirkt sofort | vom Auftraggeber am 2026-12-15 bestätigt. Diese Schlüssel ändern nur, wie Routen bewertet und gezeigt werden. Wer über das Remote eine Warnung ausblenden kann, kann auch die Stacks ändern (R-2) |
| D-118 | **Einen Fund ausblenden** (6.19): neben dem Label `rosdock.ignore` mit `rosdock.ignore.reason` am Container `ignore.containers` in `<agent>/_rosdock.yml` (`<container>: {codes, reason}`), neben `ignore.networks` (D-81). Ein Fund hat einen Knopf „Ausblenden“ mit Pflicht-Grund, der diesen Eintrag schreibt (ein Commit und ein Eintrag im Protokoll); „Wieder zeigen“ entfernt ihn. Das wirkt ohne Ausrollen. Ausgeblendete Funde bleiben in einer eigenen Liste sichtbar | vom Auftraggeber am 2026-12-15 bestätigt. Ein Label wirkt erst nach dem Ausrollen, das es ab B2 gibt |
| D-119 | **Offene Routen aus dem Internet:** Eine Route ohne Schutz mit `exposure: internet` ist nur dann ein `error`, wenn `internet.inbound: public` auf einer Ebene des Hosts (global, Standort oder Agent) ausdrücklich gesetzt ist; mit dem Standard ist sie eine `warning`. Die Internet-Wolke folgt dem Standard wie in D-66 | vom Auftraggeber am 2026-12-15 bestätigt. Die meisten Hosts haben noch nichts eingestellt; die Standard-Warnung ist eine bewusste Abweichung von 6.19, der für Standardwerte keine Funde erzeugt |
| D-120 | **Funde in der Datenbank:** Tabelle `findings` (Migration 6) mit Agent, Code, Art und Name des Objekts, Stufe, Parametern (JSON, nie geheim), zuerst und zuletzt gesehen. Der Server berechnet die Funde eines Hosts nach jeder Lieferung des Zustands und jeder Änderung einer Einstellung; ein verschwundener Fund wird gelöscht. Die Tabelle hält nur die aktuellen Funde; ihr Verlauf kommt mit den Benachrichtigungen (B3.1, D-104) | vom Auftraggeber am 2026-12-15 bestätigt. „Seit wann“ und eine Meldung je Ursache, bis sie behoben ist, brauchen die Zeit, zu der ein Fund zuerst auftrat |
| D-121 | **Bekannte Images mit eigener Anmeldung** (D-86): eine feste Liste im Code, dokumentiert in `docs/findings.md`, keine Einstellung. Eine offene Route zu so einem Image schlägt vor, sie als „eigene Anmeldung“ zu markieren (Label `rosdock.auth: app`) | vom Auftraggeber am 2026-12-15 bestätigt. Eine Liste im Repo wäre eine Einstellung mehr; der Vorschlag markiert nie selbst etwas |
| D-122 | **Seiten für Funde:** eine Seite „Funde“ für alle Hosts mit Filtern nach Host, Standort, Stufe und Code, Fehler zuerst, und den ausgeblendeten Funden als eigener Liste; erreichbar über „Mehr“ und über die Zahlen. Ein Reiter „Funde“ auf der Seite des Hosts; die Übersicht bekommt die Spalte Fehler (D-94); der IP-Plan färbt seine Zellen nach Fund | vom Auftraggeber am 2026-12-15 bestätigt |
| D-123 | **Routen in der Oberfläche:** ein Reiter „Routen“ auf der Seite des Hosts mit Adresse (Host und Pfad), Ziel (Container und Port), Erreichbarkeit, Schutz (Farbe, Symbol und Wort, 6.15) und Quelle (Label, Datei); die Seite eines Containers zeigt seine Routen; die Hostliste zählt je Host offene Routen getrennt von „eigene Anmeldung“ und „öffentlich“ (6.15); der Ring der Hostliste bekommt „schläft (Sablier)“ (D-114) | vom Auftraggeber am 2026-12-15 bestätigt |
| D-124 | **Namen in internen Netzen: Aliase und `extra_hosts`** (gebaut in A4.3.2). Ein Container, der nur in Netzen mit `internal: true` hängt, erreicht einen anderen Dienst nur über einen Container in einem gemeinsamen Netz: über einen Alias an diesem Container (der bessere Weg) oder über `extra_hosts` mit fester Adresse. Der Agent liest `extra_hosts` (`HostConfig.ExtraHosts`); die Seite eines Containers zeigt sie neben den Aliasen. Die Angaben eines Netzes im Netzplan nennen „Namen in diesem Netz“: die Aliase seiner Mitglieder (ohne Container- und Dienstnamen, die Docker selbst vergibt) und die Einträge in `extra_hosts` von Mitgliedern, die auf eine Adresse in diesem Netz zeigen, jeweils mit dem Container, zu dem sie führen; ist der Name eine Route dieses Containers als Reverse-Proxy, steht der Schutz der Route dabei (6.15). Zwei Funde (6.19): Ein Eintrag, der ins Leere führt, ist eine `warning` (die Adresse liegt in keinem Netz des Containers, und alle seine Netze sind intern, oder sie liegt in einem Netz des Containers, aber kein Container dort hat sie, gestoppte mit fester Adresse eingeschlossen); ein Eintrag, der zu einem Container führt, dessen Adresse in diesem Netz nicht fest ist (kein `ipv4_address` oder `ipv6_address`), ist `info`, mit dem Vorschlag eines Alias am Ziel. `host-gateway` gilt als erreichbar, außer alle Netze des Containers sind intern; bei `network_mode: container:…` zählen die Netze jenes Containers, bei `network_mode: host` entfällt die Prüfung. Der Planer im IP-Plan nimmt für einen neuen Dienst an einem Netz, dessen Hub ein Reverse-Proxy ist, wahlweise einen Namen auf und schreibt dann zusätzlich den Block für den Stack des Proxys mit diesem Alias, so wie heute das Label `traefik.docker.network`. Einen Alias per Klick setzen und ausrollen kommt mit B2 | vom Auftraggeber am 2026-12-15 bestätigt. Ein Container in einem internen Netz erreicht keine Adresse im LAN; ein Alias folgt dem Proxy, wenn sich dessen Adresse ändert, ein Eintrag in `extra_hosts` nicht |
| D-125 | **Signaturen anderer Images** (gebaut in B2; private Registries gehen, sobald B3 ihre Zugangsdaten bringt). Freiwillig und je Image-Muster: `image_signatures` in `/_rosdock.yml`, jede Regel mit einem Muster (`registry.example/meins/*`) und einer Liste öffentlicher Schlüssel (PEM, wie `cosign generate-key-pair` sie schreibt); ein passender Schlüssel genügt, so lässt sich ein Schlüssel mit einer Übergangszeit wechseln, und mehrere Stellen können dieselben Images signieren. Vor jedem Ausrollen (6.9, 6.11) eines Images, das zu einer Regel passt, löst der Server, nie der Agent, den Tag zum Digest auf, holt die Signatur dieses Digests aus derselben Registry mit den Zugangsdaten des Ziehens, prüft sie mit der Go-Standardbibliothek gegen die Schlüssel (wie bei den eigenen Images, 6.9), prüft, dass der signierte Inhalt genau diesen Digest nennt, und lässt den Agenten `image@sha256:…` über den signierten Auftrag ziehen. Keine Verbindung zu Rekor oder Sigstore; Identitäten (Signieren ohne Schlüssel) und Herkunftsnachweise ergänzt D-131. Bei einer Regel mit Schlüsseln ist ein Rekor-Nachweis in der Signatur nicht nötig. Schlägt ein Schritt fehl, wird nichts ausgerollt, und es gibt einen Fund (`error`) und einen Eintrag im Protokoll. Images, die zu keiner Regel passen, werden nicht geprüft. Die Regeln gehören zum Vertrauensstand (6.3): Eine Änderung in der Oberfläche verlangt die erneute Bestätigung (5.2) und steht im Protokoll; aus dem Remote wirken eine neue Regel oder ein entfernter Schlüssel sofort (sichere Richtung), jede andere Änderung erst nach Bestätigung | vom Auftraggeber am 2026-12-15 bestätigt. Wer einen Schlüssel hinzufügt, kann jedes Image durchlassen, deshalb der Vertrauensstand. Öffentliche Schlüssel sind nicht geheim; im Repo hat jede Änderung einen Verlauf mit Namen, ist im Export dabei und überlebt einen neuen Server (D-92) |
| D-126 | **Puffer der Metriken bei einem Ausfall des Servers** (gebaut in A5). Gepuffert werden nur die Metriken: Der Zustand geht nicht verloren (der Agent schickt beim Wiederverbinden den aktuellen Stand, Start- und Stoppzeiten kommen aus Docker, D-78), Ergebnisse von Aufträgen hält der Agent im Speicher bis zum Ablauf des Auftrags, und neue Aufträge entstehen nur am Server. (1) Die Dauer stellt der Server ein: `ROSDOCK_CORE_METRICS_BUFFER_HOURS`, Standard 24, erlaubt 1 bis zur Aufbewahrung (`ROSDOCK_CORE_METRICS_RETENTION_DAYS` × 24); sie geht wie D-80 in `poll.ok` an die Agenten; `ROSDOCK_AGENT_METRICS_BUFFER_HOURS` am Host entfällt. (2) Der Agent hat eine feste, nicht einstellbare Obergrenze in MB; ist der Puffer voll, fallen die ältesten Werte weg. (3) Der Agent merkt sich die zuletzt erhaltenen Einstellungen in seinem Datenordner und sammelt nach einem Neustart damit, auch wenn der Server noch nicht erreichbar ist. (4) Kein eigener Wert je Host; Abweichungen je Agent kommen mit den Agent-Einstellungen in B7 (6.13). (5) Der Server schreibt regelmäßig einen Zeitstempel und trägt beim Start die Zeit vom letzten Stempel bis zum Start als Lücke für alle Hosts in `host_gaps` ein, damit seine eigene Ausfallzeit im Verlauf als „unbekannt“ steht | vom Auftraggeber am 2026-12-15 bestätigt. Der Puffer muss im Agenten liegen, weil dort die Daten entstehen; eingestellt wird er an einem Ort für alle Hosts, und der Server kennt die Aufbewahrung. Vor einem übernommenen Agenten schützt kein Ort der Einstellung, nur die Annahme-Grenzen des Servers: Werte nur innerhalb der Aufbewahrung und nicht aus der Zukunft, eine Zeile je Host bzw. Container und Zeitpunkt, Drosselung mit 429 (Auftrag 7, M-AVAIL-02); falsche Werte über sich selbst kann er immer liefern (R-4). Ein übernommener Server kann mit einem großen Puffer nichts, was er nicht schon kann (R-1); die feste Grenze schützt die Platte des Hosts |
| D-127 | Kleine Updates (Digest, Patch) übernimmt Renovate nach grüner CI ohne Menschen, Minor- und Major-Updates nur ein Mensch; interner Ablauf | |
| D-128 | **A4.4 baut nur die Image-Updates.** Host-Pakete (D-88) und Backup-Ergebnisse von Skripten auf dem Host (O-19) sind ohne Bauabschnitt zurückgestellt; sie werden neu eingeplant, wenn der Auftraggeber sie will. D-88 bleibt, wie es dasteht, ebenso der Vorschlag zu den Backup-Ergebnissen. Die Benachrichtigung zu „Neustart nötig“ und Paket-Updates (6.25) kommt mit D-88 | vom Auftraggeber am 2026-12-16 entschieden. Schränkt D-61 ein |
| D-129 | **Zuschnitt von A4.4** (D-61, D-64, D-75). Nur der Server fragt Registries (5.9). Der Agent schickt schon alles Nötige (Image-ID, Tags, Digests, Labels, Baudatum, Architektur), das Protokoll ändert sich nicht. Erkannt wird wie in der alten Version: *Update* (gleicher Tag, neues Image), *Upgrade* (höherer Versions-Tag; Vorabversionen werden an Kanal-Tags wie `beta` oder `next` erkannt und übersprungen, außer der Container läuft selbst auf dieser Reihe), *gezogen* (ein neueres Image liegt auf dem Host, der Container läuft noch mit dem alten), selbst gebaute Images über das Label `rosdock.update.base`. Die Labels `rosdock.update` (`off`, `digest`) und `rosdock.update.tags` behalten ihre Bedeutung. Seiten „Updates“ (nach Image gruppiert), „Alle Images“ (mit Alter) und „Registries“ (Liste, Hinzufügen, Entfernen; D-75), die Zahl der Updates in der Übersicht (D-85) und der Zustand auf der Container- und der Hostseite. Einstellungen unter dem Schlüssel `updates` in `/_rosdock.yml`, gepflegt in der Oberfläche (D-92), ohne Umgebungsvariablen: Prüfabstand (24 h, mindestens 1 h, 0 = aus), Pause zwischen Anfragen (10 s), „lange kein Update“ ab 180 Tagen, Plattform für das Baudatum einer Basis (leer = die des Hosts). Die Ergebnisse liegen in SQLite, damit ein Neustart nicht alle Registries erneut fragt. Keine neuen Funde: Ein Update ist kein Fehler. Jeder Stack zeigt einen festen Befehl zum Kopieren (`cd <ordner> && docker compose pull --ignore-buildable && docker compose build --pull && docker compose up -d`), ohne einstellbare Vorlage; er entfällt, sobald rosdock selbst aktualisiert. Nicht in A4.4: das Aktualisieren (6.11, B5), `rosdock.update.git` (B5), Zugangsdaten für private Registries (B3). Ein Pull Request | vorgeschlagen und vom Auftraggeber am 2026-12-16 bestätigt. Weicht von 4.4 ab, das Variablen `ROSDOCK_UPDATE_*` nennt |
| D-130 | **Basis-Image aus dem Dockerfile** (B1). Sobald die Stacks im Repo liegen (6.4), liest der Server das Dockerfile jedes Dienstes mit `build:` (`context` und `dockerfile` in der Compose-Datei) und baut nichts. Es zählt das `FROM` der letzten Stufe; einem Verweis auf eine frühere Stufe wird gefolgt. `ARG`-Vorgaben und die `args` der Compose-Datei werden aufgelöst; bleibt etwas offen, gibt es keine Prüfung, und statt zu raten wird der Grund angezeigt. `FROM scratch` hat keine Basis; `FROM image@sha256:…` gilt als fest, wie das Label mit Digest. Das Label `rosdock.update.base` funktioniert weiter und hat Vorrang vor dem Dockerfile; `rosdock.update: off` schaltet die Prüfung ab. Die Update-Seite zeigt, woher die Basis kommt (Label oder Dockerfile mit Pfad). Das Dockerfile wird nur gelesen, mit Größengrenze, und nur innerhalb des Stack-Ordners im Repo: `context` und `dockerfile` werden unterhalb dieses Ordners aufgelöst, und ein absoluter Pfad, `..` darüber hinaus, ein symbolischer Link oder ein Kontext als URL bedeutet keine Prüfung (`os.Root`, wie bei O-17); der Image-Name daraus geht wie jeder andere durch die erlaubten Registries (5.9, D-75). A4.4 baut die Prüfung einer Basis so, dass sie nicht davon abhängt, woher die Basis kommt | vom Auftraggeber am 2026-12-16 gewünscht: Das Label muss nicht mehr an jedes selbst gebaute Image |
| D-131 | **Signaturen nach Identität und Herkunftsnachweis** (erweitert D-125, gebaut in B2). Neben `keys` kann eine Regel in `image_signatures` `identities` nennen: je einen Aussteller, exakt verglichen (`https://token.actions.githubusercontent.com`), und ein Muster für die Identität im Zertifikat, das am Anfang und am Ende verankert sein muss (`^https://github\.com/owner/repo/\.github/workflows/.+@refs/tags/.+$`), damit nicht jedes Repo des Ausstellers durchgeht (Signieren ohne Schlüssel, wie `cosign verify --certificate-identity-regexp … --certificate-oidc-issuer …`). Wahlweise `attestation: slsa`: Dann muss zusätzlich ein SLSA-Herkunftsnachweis derselben Identität für genau diesen Digest vorliegen (wie `gh attestation verify`). Signaturen und Nachweise kommen nur aus derselben Registry (OCI-Referrer oder die Tags `sha256-<digest>.sig` und `.att`), nie über die GitHub-API; Images, deren Nachweise nur bei GitHub liegen, lassen sich nicht prüfen, das sagt die Doku. Die Vertrauensanker der öffentlichen Sigstore-Instanz (Fulcio-CA, Schlüssel von Rekor und CT-Log) sind im Server-Image eingebaut und werden mit Updates erneuert; es gibt keine Verbindung zu Sigstore, Rekor oder einem TUF-Repo, der Rekor-Eintrag wird offline über den Nachweis in der Signatur geprüft, der bei Identitäten Pflicht ist. Die Anker von GitHubs eigener Instanz (private Repos) kommen dazu, wenn sie gebraucht werden. Signaturen nach Identität und Herkunftsnachweise prüft `github.com/sigstore/sigstore-go`; Signaturen mit Schlüsseln prüft weiter die Go-Standardbibliothek wie in D-125. Wirkung, Vertrauensstand und Funde wie D-125 | vom Auftraggeber am 2026-12-16 entschieden: Die meisten Images auf GitHub werden ohne Schlüssel aus GitHub Actions signiert und ließen sich mit Schlüsseln allein nicht prüfen. Weicht von D-125 ab (nur Schlüssel, nur Standardbibliothek); die Netzregel aus 5.12 bleibt |
| D-132 | **Klartext-Geheimnisse im Repo finden, mit den Regeln von gitleaks** (gebaut in B1, erweitert in B2 und B3). Was 6.4 „Werte, die wie Secrets aussehen“ und M-REPO-06 „bekannte Muster“ nennt, prüft der Server mit den Regeln von gitleaks: Tokens von GitHub, GitLab, Cloud-Anbietern und anderen Diensten, private Schlüssel, Passwörter in URLs, mit den Entropie- und Ausnahmeregeln von gitleaks. Geprüft wird jede Datei, bevor rosdock sie committet (Übernehmen in B1; Editor, neuer Stack und Ausrollen in B2), und jeder Commit, der aus dem Remote kommt. Mit sops verschlüsselte Dateien werden nicht geprüft; eine Datei, die laut `.sops.yaml` verschlüsselt sein müsste, fällt unter M-REPO-08. **Wirkung:** Beim Übernehmen zeigt rosdock einen Fund mit Datei, Zeile und Regel; die Datei kommt erst nach einer Entscheidung ins Repo: ausschließen (`.rosdockignore`) oder bewusst übernehmen mit Grund. Ab B3 kommt „Als Secret übernehmen“ dazu: Der Wert geht verschlüsselt in die `.env` der passenden Ebene (6.8), in der Datei steht `${NAME}`, ein Commit. Vor einem Commit aus dem Editor warnt rosdock (M-REPO-06). Was im Repo liegt, steht als Fund `repo.secret` (Stufe Fehler) mit Datei, Zeile und Regel bei den Funden (6.19) und lässt sich wie jeder Fund nur mit Grund ausblenden (D-118). Der Hinweis sagt, dass ein einmal committeter oder gepushter Wert im Git-Verlauf bleibt und deshalb **geändert** werden muss, nicht nur entfernt. **Der Wert selbst**, auch kein Teil davon, steht nie in einer Antwort, einem Log, dem Protokoll oder einem Fund. **Umsetzung:** gitleaks als Go-Bibliothek (`github.com/zricethezav/gitleaks/v8`, MIT) im Server, nur auf Inhalten, die rosdock übergibt: kein Aufruf von git, kein Netz; die Regeln kommen mit der Version von rosdock und werden über Renovate aktuell gehalten. Ist der Abhängigkeitsbaum in B1 zu groß, übernimmt rosdock die Regeldatei von gitleaks (MIT) und prüft sie selbst mit `regexp`. Den früheren Git-Verlauf eines übernommenen Repos prüft rosdock nicht; dafür nennt die Doku `gitleaks git` | vom Auftraggeber am 2026-12-16 gewünscht. Präzisiert 6.4 und M-REPO-06 (dort bisher eigene Muster in B2) und zieht die Prüfung nach B1 vor, weil beim Übernehmen die meisten Klartext-Werte ins Repo kämen |
| D-133 | Interner Ablauf von Renovate (beschleunigt D-127) | |
| D-134 | **Veröffentlichung auf GitHub** (Abschnitt V1). Die Organisation `rosdock` hält `rosdock/rosdock` (den Code), `rosdock/.github` (die Seite der Organisation in `profile/README.md`; `CONTRIBUTING.md`, `SECURITY.md` und die Vorlagen für Issues und Pull Requests) und später `rosdock/docs` (die Doku für Nutzer). rosdock wird intern entwickelt und getestet; ein getesteter Stand geht von Hand nach `main`, mit seinem Verlauf und unveränderten Daten. Vor jedem Push prüft der Export, dass nichts Internes und kein Geheimnis im ganzen Verlauf steht, dass der neueste Stand genau der getestete ist und dass er nur anhängt; er schreibt mit einem Deploy-Key je Repo. Commit-Texte und Titel von Pull Requests sind englisch. Der Modulpfad ist `github.com/rosdock/rosdock` | vom Auftraggeber am 2026-12-17 entschieden: ein Verlauf, der von Anfang an sichtbar ist |
| D-135 | **Versionen und Releases.** Semantic Versioning mit drei Zahlen: eine neue Minor-Version für neue Funktionen (`v0.2.0`), eine neue Patch-Version für Korrekturen von Sicherheitslücken und schweren Fehlern, gesammelt (`v0.1.1`); solange die erste Zahl 0 ist, darf sich noch alles ändern; `v1.0.0` erst, wenn rosdock komplett ist. Eine Version ist ein Tag auf einem Commit in `dev`, der schon veröffentlicht ist (auf `main`); Entwicklungsstände bleiben `dev` und `dev-JJJJMMTT` (D-89). Die erste Version `v0.1.0` kommt mit dem Start auf GitHub, als Vorschau gekennzeichnet („Überblick; verwaltet noch keine Stacks“). Bis 1.0 wird nur die neueste 0.x-Version gepflegt. Ein Pflege-Branch `release/vX.Y` entsteht erst, wenn eine Korrektur in eine Version muss, während `dev` schon weiter ist: Dort bringt Renovate nur Sicherheitsupdates, Korrekturen am eigenen Code werden von Hand übernommen. `CHANGELOG.md` (englisch, nach „Keep a Changelog“) liegt im Repo; jeder Pull Request, der ändert, was Nutzer bekommen, fügt unter „Unreleased“ eine Zeile an; Updates von Abhängigkeiten durch Renovate fügen keine an und werden bei der Version in einer Zeile zusammengefasst; bei einer Version bekommt der Abschnitt ihre Nummer und wird der Text des GitHub-Releases (angelegt vom Image-Workflow, D-136). Ersetzt „Releases, Versionsnummern und `main` kommen später“ (11) | vom Auftraggeber am 2026-12-17 entschieden. Vier Zahlen (`v0.1.2.3`) verstehen Go, Renovate und die Update-Erkennung aus A4.4 nicht. Ein Pflege-Branch kostet jede Korrektur doppelt und hilft erst, wenn eine Version genutzt wird |
| D-136 | **Öffentliche Images auf ghcr.io, gebaut auf GitHub.** Ein Workflow in `rosdock/rosdock` (`images.yml`) lässt zuerst die ganze CI (`ci.yml`) auf demselben Commit laufen und baut nur, wenn sie besteht, beide Images für alle vier Plattformen aus dem exportierten Quelltext: bei einem Tag `vX.Y.Z` (auf einem Commit, der schon auf `main` liegt, sonst scheitert der Lauf) als `ghcr.io/rosdock/rosdock-server` und `ghcr.io/rosdock/rosdock-agent` mit den Tags `X.Y.Z`, `X.Y` und, wenn es keine höhere Version gibt, `latest`, bei jedem Push auf `main` mit dem Tag `dev`. Eine Version nennt in ihren Einladungen das Agent-Image derselben Version, `dev` nennt `:dev`. Jeder Index wird per Digest gepusht, mit cosign ohne Schlüssel signiert (die Identität des Workflows über GitHubs OIDC, Eintrag in Rekor) und bekommt einen SLSA-Herkunftsnachweis (`actions/attest`), beide auch in der Registry abgelegt; derselbe Job prüft beides (`cosign verify` mit der genauen Identität des Laufs, `gh attestation verify`); erst dann wird er getaggt. Bei einem Tag legt ein eigener Job danach das GitHub-Release an: Text aus dem Abschnitt der Version in `CHANGELOG.md` (D-135) und die Digests beider Images, als neuestes Release nur, wenn es keine höhere Version gibt. Nur dieser Workflow hat `packages: write`, `id-token: write` und `attestations: write`, dazu `contents: write` nur im Job des Releases, und nur bei einem Push auf `main` oder einem Tag `v*`, nie für einen Pull Request. Das README auf GitHub nennt diese Images und wie man sie nach Identität prüft (`cosign verify --certificate-oidc-issuer https://token.actions.githubusercontent.com --certificate-identity-regexp '^https://github\.com/rosdock/rosdock/\.github/workflows/images\.yml@refs/(heads/main\|tags/v[0-9]+\.[0-9]+\.[0-9]+)$'`). Die Images in der internen Registry (D-89) bleiben für das eigene Netz. Das Selbst-Update (B7) prüft die Images von GitHub nach Identität (D-131) statt mit `cosign-dev.pub`; entschieden in B7 mit O-14 | vom Auftraggeber am 2026-12-17 entschieden: Die interne Registry ist von außen nicht erreichbar. Auf GitHub gebaut, damit Signatur und Herkunftsnachweis die öffentliche Quelle nennen und jeder prüfen kann, woher ein Image kommt |
| D-137 | **Prüfungen und Beiträge auf GitHub.** `ci.yml` läuft bei jedem Pull Request und über `images.yml` bei jedem Push auf `main` und jedem Tag: Go (gofmt, vet, staticcheck, gosec, govulncheck, Tests mit Race, die auch die Fuzz-Startwerte abspielen, Bauen für alle Plattformen, Lizenzen; kein Fuzzing nach neuen Eingaben, weil Log und Artefakte eines öffentlichen Repos eine Absturz-Eingabe vor der Behebung zeigen würden, es läuft nur intern), die Oberfläche (Audit, Lint, Typen, Texte, Tests, Lizenzen, Build), E2E mit Playwright und beide Images für amd64 mit ihren Prüfungen und einem gehärteten Kurztest; `codeql.yml` (Go, JavaScript/TypeScript und die Workflows, Abfragen `security-extended` ohne `go/log-injection`: Die slog-Handler maskieren Zeilenumbrüche, das prüft `TestNoForgedLines` in `internal/logx`) bei jedem Push auf `main`, jedem Pull Request und wöchentlich. Der Test `tools/workflows` (M-SUP-10) prüft jeden Workflow, auch intern. Workflows von Pull Requests lesen nur, bekommen keine Secrets und nutzen nie `pull_request_target`; Actions sind auf einen Commit festgelegt. Die Workflows nutzen kein Secret außer dem automatischen Token (die Images werden über OIDC signiert; die Schlüssel von Export und Import bleiben intern) und laufen nur auf Runnern, die GitHub betreibt, nie auf eigenen, die fremden Code im eigenen Netz ausführen würden. Ein Ruleset auf `main` verlangt diese Prüfungen; nur der Deploy-Key des Exports kommt daran vorbei, und nur er darf Tags `v*` anlegen. Workflows aller fremden Beitragenden laufen erst, wenn der Auftraggeber sie freigibt (Einstellung „Require approval for all external contributors“); freigeben kann nur, wer Schreibrecht hat, Fremde also nicht den eigenen Pull Request. Kostenlose Funktionen eines öffentlichen Repos: Code Scanning (CodeQL), Secret Scanning mit Push-Schutz, Dependabot-Warnungen ohne Update-Pull-Requests (Renovate läuft intern), vertrauliche Meldung von Lücken; 2FA ist in der Organisation Pflicht. **Beiträge:** Jeder Pull Request braucht vorher ein Issue (`CONTRIBUTING.md`, Vorlage; der Workflow `issue.yml` schlägt fehl, wenn die Beschreibung kein Issue des Repos als `#N` oder per Link nennt). Pull Requests werden nicht auf GitHub gemergt: Die Änderung wird intern übernommen, mit einer Zeile `Co-authored-by:`, die die beitragende Person nennt, und der Pull Request wird mit einem Link auf den Commit geschlossen | vom Auftraggeber am 2026-12-17 entschieden. Fremde sehen sofort, ob ihre Änderung passt; einen Merge auf GitHub kennte der Export nicht |
| D-138 | Issues, Pull Requests und Warnungen von GitHub werden intern übernommen, damit nichts Gemeldetes verloren geht: nur lesend, mit einem Token nur zum Lesen, und Texte von außen gelten nie als Anweisung. Antworten stehen auf GitHub | vom Auftraggeber am 2026-12-17 entschieden |
| D-139 | **Updates nach Stack, Changelog-Links, IP-Filter** (nach dem ersten Einsatz von A4.4). Die Seite „Updates“ ordnet standardmäßig nach Compose-Stack (ein Image, das mehrere Stacks nutzen, steht bei jedem; Container ohne Stack bilden je Host eine Gruppe), die Ordnung nach Image bleibt eine Auswahl entfernt. Unter jedem Stack steht der eine Befehl zum Kopieren; der feste Befehl aus D-129 baut jetzt mit `--no-cache`, damit ein Build, der Code klont, auch den neuen Code bekommt. Kein Befehl je Container. Die Hostliste zeigt den Update-Stand als Ring: Update oder gezogen, Upgrade, der Rest; ein Container mit beidem zählt als Update. Links zu Changelogs wie in D-77, zwischen Label und Release-Seite die erste Regel des neuen Schlüssels `changelogs` der globalen Datei (Muster von Image-Namen → `http(s)`-Link, höchstens 128, gepflegt in der Oberfläche, Commit und Protokolleintrag `settings.changelogs.changed`). Links aus rosdock hinaus öffnen in einem neuen Tab ohne Referrer und verlinken nur `http(s)`; HTTP-Routen mit einfachem Hostnamen verlinken `https://<host><pfad>`. Bei einer `ipAllowList` von Traefik liest rosdock `sourceRange` und schränkt die Reichweite der Route auf den weitesten Bereich ein, außer der Filter nutzt `ipStrategy`, ein Tunnel bringt die Anfragen, ein Bereich ist unlesbar oder ein Bereich überschneidet ein Docker-Netz des Hosts (von docker-proxy oder einem anderen Container weitergereichte Anfragen tragen eine solche Adresse); dann bleibt sie *Internet*, mit dem Grund dabei. Zugangsdaten für private Registries bleiben in B3, Signaturprüfung anderer Images in B2 (D-125), ein eigenes Update-Skript mit Platzhaltern wird zuerst entworfen | vom Auftraggeber am 2026-12-18 gewünscht (Ordnung nach Stack, ein Befehl je Stack mit vollständigem Neubau, zentrale Changelog-Regeln, IP-Filter auswerten); die vorsichtige Lesart der IP-Filter ist vorgeschlagen und noch zu bestätigen: Sie verhindert, dass ein Filter, den Docker umgehen lässt, sicher aussieht |
| D-140 | **Export (6.17), Ablauf und Abweichung.** Der Server baut für `POST /api/export` den Datensatz `rosdock-export/2` (bei „anonymisiert“ schon mit Ersatznamen) und schreibt den Export ins Protokoll (Umfang, Format, anonymisiert, Stacknamen gezeigt ja/nein); der Browser zeichnet SVG und PNG (doppelte Auflösung) daraus mit demselben Layout (`web/src/graph.ts`) wie auf dem Bildschirm, beim anonymen Export erreicht kein echter Name den Browser außer den Stacknamen, wenn sie bleiben, und den öffentlichen Images (docs/export.de.md). Knopf „Exportieren“ beim Netzplan eines Hosts und in der Hostliste (einige oder alle); der Dialog wählt Format, Umfang, „anonymisiert“ (vorausgewählt), bei SVG/PNG „ein Bild“ (Hosts untereinander, je mit Überschrift) oder „je Host ein Bild“ (eine ZIP-Datei), und bei anonymisiert das Häkchen „Stacknamen zeigen“ (vorausgewählt). Dateiname mit dem Namen des Servers, anonymisiert nur `rosdock`. Die Schrift der Oberfläche ist ins SVG eingebettet. Pseudonyme werden je Export in zufälliger Reihenfolge nummeriert, damit sich zwei Exporte nicht über Namen oder Adressen verbinden lassen; die Form des Aufbaus bleibt (docs/export.de.md). IP-Adressen: jedes Netz auf ein zufälliges gleich großes Netz derselben Art (privat bleibt privat, Tailscale bleibt Tailscale, öffentlich wird zu Dokumentationsbereichen), die Stelle im Netz bleibt. `docs/export.schema.json` von Hand; ein Test prüft jeden erzeugten Export dagegen (Go-Bibliothek nur für diesen Test). Weicht von 6.17 ab: Stacknamen dürfen auch im anonymen Export echt bleiben. Für das PNG zeichnet der Browser das SVG als Bild auf eine Fläche; dafür erlaubt die CSP Bilder aus `blob:`, Adressen, die nur die Seite selbst erzeugen kann (M-UI-01). Beschrieben in `docs/export.de.md`. A5 baut zuerst Export und Lasttest, die Metriken (6.22) sind zurückgestellt | vom Auftraggeber am 2026-12-18 entschieden: Wo die Images ohnehin zu sehen sind, verraten Stacknamen meist nichts Neues, und mit ihnen ist ein Export viel lesbarer; wer Namen wie Kunden oder Domains im Stack hat, nimmt das Häkchen heraus. Bei den Metriken ist der Auftraggeber noch unschlüssig |
| D-141 | **Update-Seite nach dem Einsatz: Filter, Befehle je Container, Prüfen von Hand, „lange ohne Update“** (ändert D-139 in einem Punkt: Befehle je Container). Der Filter der Seite *Updates* bietet Updates und Upgrades (Vorgabe), nur Updates, nur Upgrades, „lange ohne Update“ und alle; die Zahlenkacheln führen zu ihrem Filter. Die Stackansicht ist ein Häkchen, standardmäßig an (aus: nach Image); die Containerliste eines Hosts hat dasselbe Häkchen und die Sortierung *Stack*, bedient durch `group=stack` (ein Stack bleibt zusammen, Container ohne Stack zuletzt) und gezeichnet von `UiTable` mit Gruppenüberschriften. *Stack aktualisieren* zeigt den Befehl nicht mehr unter jedem Stack, sondern öffnet ein Fenster (`UiCommandDialog`), das ihn sofort kopiert; jeder Container mit Update oder gezogenem Image in einem Stack bekommt einen kleinen Knopf mit dem Befehl für seinen Dienst (`pull`/`build` des Dienstes, `up -d --no-deps`), nur bei einem Dienstnamen, den Compose annimmt. *Jetzt prüfen* an einem Stack und an einem Image stellt diese Referenzen vor die Warteschlange (`POST /api/updates/check/refs`, höchstens 64 wartend, nicht erneut binnen einer Minute, Pause zwischen Anfragen bleibt). „Lange ohne Update“ (Wort statt „alt“): aktuell (`ok`) und die neueste Version, bei einem selbst gebauten Image die Basis, älter als `stale_after_days`; `0` schaltet es ab; unter *Alle Images* wird ein Image mit wartendem Update, gezogenem Image oder höherem Tag nicht markiert. Hinweistexte stehen am Fenster ausgerichtet, eine Tabelle schneidet sie nicht mehr ab; die Update-Spalte der Hostliste zeigt außerhalb von Handys nur den Ring; ein Link nach draußen zeigt beim Darüberfahren seine Adresse; Release-Seiten auch von gitea.com; eigene Update-Befehle (Schlüssel `update_commands` und Label `rosdock.update.command`): eine Regel für den Container, dann für sein Image, dann das Label, dann der Compose-Befehl, eine Regel für den Host vor einer für alle Hosts, ein Stack mit Regel nur als Ganzes; eine Regel wiegt mehr als das Label, das jeder setzen kann, der auf dem Host Container startet; rosdock zeigt und kopiert sie, das Fenster sagt, woher einer stammt, und bittet, einen aus einem Label vorher zu lesen; „Update da“ wird „Update verfügbar“, „Basis-Image neuer – neu bauen“ wird „Basis-Image neuer“ | vom Auftraggeber am 2026-12-18 nach dem Einsatz von D-139 gewünscht; im Fenster sollen später das Aktualisieren durch rosdock (live oder per Skript), das Löschen alter Images und das Überwachen des Starts angeboten werden |
| D-142 | **Stacks als Blöcke, dieselben zwei Symbole je Stack und Image** (ändert D-141 in zwei Punkten: aus dem Befehl je Container wird einer je Image, und die Knöpfe zeigen nur ein Symbol). Wo Container nach Stack stehen (*Updates* und die Container eines Hosts), ist jeder Stack ein Block: ein Rahmen, ein getönter Kopf, Abstand zum nächsten, einklappbar mit einem Knopf, am Anfang alle offen; die Spalten stehen unter einem gemeinsamen Tabellenkopf in einer Linie. `UiTable` zeichnet die Blöcke, `StackHead` den Kopf, auf beiden Seiten gleich. Auf der Seite eines Hosts nennt der Kopf, wie viele Container der Stack hat und wie viele laufen; die Liste kommt seitenweise, deshalb zählt der Server (`stacks` in der Antwort mit `group=stack`, alle Container des Stacks, auch die, die der Filter weglässt). Ein Stack und jedes Image haben dieselben zwei Symbole, genau untereinander: den Befehl, nur mit Update oder gezogenem Image, und das Prüfen, dessen Hinweis die letzte Prüfung nennt. Der Text eines Symbols erscheint beim Darüberfahren und mit der Tastatur. Der Befehl für ein Image umfasst alle Container des Stacks, die es nutzen und das Update brauchen (`pull`/`build` ihrer Dienste, `up -d --no-deps`), damit keiner auf dem alten bleibt; die Ansicht nach Image hat einen je Stack (`commands` einer Gruppe), neben dem Image oder, bei mehreren, neben jedem Stack. Er ersetzt den Kasten mit den Befehlen der Stacks und `commands` in der Antwort von `GET /api/updates` | vom Auftraggeber am 2026-12-18 gewünscht, zuerst als Entwurf gezeigt; würde bei einem gemeinsamen Image nur einer der Container aktualisiert, bliebe der andere auf der alten Version |

## 13. Offene Punkte

Zu entscheiden im genannten Abschnitt, bevor er gebaut wird. Jeder Punkt hat eine Empfehlung.

| ID | Abschnitt | Frage | Empfehlung |
|---|---|---|---|
| O-1 | – | Wie prüft der Server den SSH-Host-Schlüssel des Git-Remotes? Braucht es auch HTTPS-Remotes mit Token? | **erledigt** am 2026-12-11 durch D-32: nur HTTPS mit Token |
| O-2 | – | Zertifikate einer eigenen CA und Adressen, für die keine öffentliche CA Zertifikate ausstellt (`192.168.88.1`, `*.fritz.box`, Abschnitt 5.15) | **erledigt** in A3 (am 2026-12-12 bestätigt): `ROSDOCK_AGENT_SERVER_CA_FILE`, gilt für jede Adresse der Liste zusätzlich zu den System-CAs; der Schalter `ROSDOCK_AGENT_INSECURE_TLS_ENABLED` (D-30) bleibt |
| O-3 | – | Soll die Ablaufzeit der Aufträge (D-15) einstellbar sein? | **erledigt** in A4 (bestätigt am 2026-12-12, D-82): nein, feste Werte; nach dem Lasttest neu bewerten |
| O-4 | A5 | Metrik-Tabellen speichern Unix-Sekunden statt ISO-8601-Text (8.1) | ja: rund 60 Millionen Zeilen pro Woche bei 1000 Agenten; die API liefert ISO 8601 |
| O-5 | B3 | Nginx Proxy Manager lässt sich nur auf seinem eigenen Host abfragen. Der Agent bräuchte eine lokale Verbindung zu NPM, über „nur ausgehend HTTPS zum Server“ (3) hinaus | Agent fragt NPM mit Zugangsdaten nur zum Lesen ab, die er als Secret bekommt, nur unter der für diesen Host eingestellten Adresse; als Ausnahme dokumentiert. Mit den Secrets nach B3 verschoben (D-62) |
| O-6 | – | Registries im LAN lösen auf private Adressen auf, die 5.9 verbietet | **erledigt** in A4 (bestätigt am 2026-12-12, D-64): Regel beibehalten, vorerst keine Ausnahmeliste |
| O-7 | – | Welcher Abschnitt baut die Erkennung von Image-Updates und die Seiten „Updates“ und „Alle Images“ (2.1)? | **erledigt** in A4 (bestätigt am 2026-12-12, D-64): Teil A4.4 |
| O-8 | – | Beim Start warnen, wenn ein Bereich in `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` mehr als eine Adresse umfasst? Jeder Container in diesem Bereich kann die Kopfzeile mit dem Namen setzen | **erledigt** am 2026-12-12 durch D-41: `warn` beim Start und ein Hinweis in den Einstellungen |
| O-9 | – | *Ablehnen* einer offenen Änderung am Vertrauensstand: Commit, der sie zurücknimmt, oder nur den alten Stand behalten und weiter warnen? | **erledigt** in A3 (am 2026-12-12 bestätigt): Ein Commit schreibt den angenommenen Stand zurück, damit Repo und angenommener Stand wieder übereinstimmen |
| O-10 | B7 | Der Hilfscontainer für das Selbst-Update: über die Compose-CLI starten oder `containers/create` in die erlaubten API-Aufrufe aufnehmen? | Compose-CLI mit einer erzeugten Datei; Liste unverändert |
| O-11 | – | Post-Quanten-Hybrid-KEM | **erledigt** am 2026-12-11 durch D-25 |
| O-12 | – | Sollen Standorte verschiedene Standardlisten für Adressen bekommen (z. B. Agenten am Standort zingst versuchen zuerst `rosdock.vpn2.fritz.box`)? | **erledigt** in A3 (am 2026-12-12 bestätigt): nein; die Liste pro Agent im Dialog der Einladung und später in den Einstellungen des Agenten (6.13) |
| O-13 | – | Wer hebt feste Versionen an (Go, Go-Module, npm-Pakete, Basis-Images, Docker-CLI, Compose, git, sops), wenn neue erscheinen? | **erledigt** am 2026-12-11 durch D-37: Renovate, nie automatisch mergen |
| O-14 | B7 | Die Image-Signatur (cosign, 5.12) nutzt standardmäßig ECDSA P-256, das die Warnung der NSA vom 2. Dezember 2026 ebenfalls trifft | in B7 prüfen, welche Verfahren cosign dann kann (P-384, ML-DSA), und vor der Wahl fragen |
| O-15 | B3 | Konfigurationsdateien eines Stacks enthalten manchmal Geheimnisse direkt (ein API-Schlüssel in `litellm_config.yaml`), und manche Programme können sie nicht aus der Umgebung lesen. 6.5 nimmt Secret-Dateien aus dem Editor heraus; 6.8 kennt nur `.env` und ganze Secret-Dateien. Wie bleiben solche Dateien verschlüsselt und trotzdem in der Oberfläche bearbeitbar? (vom Auftraggeber am 2026-12-12 eingebracht) | zuerst ein Verweis statt des Werts (`${VAR}`, `os.environ/VAR`, `*_FILE`); für Dateien, die das nicht können: teilweise verschlüsseltes YAML oder JSON mit sops (`encrypted_regex` je Datei in `.sops.yaml`, Aufbau und übrige Werte bleiben lesbar, auch in Diffs); der Editor öffnet so eine Datei nach erneuter Bestätigung entschlüsselt, verschlüsselt sie beim Speichern wieder, der Agent schreibt sie mit `0600`; die Commit-Warnung aus M-REPO-06 nennt diese Wege. Geheimnisse in einem Dockerfile nur als Build-Secrets (`RUN --mount=type=secret`, Compose `build.secrets`), nie `ARG`/`ENV`, die im Image landen |
| O-16 | B2 | Besitzer und Rechte ausgerollter Dateien: 5.6 gibt neuen Dateien den Besitzer der Compose-Datei, der Auftrag trägt `0644`, `0755` oder `0600`. Was geschieht mit einer bestehenden Datei, deren Besitzer oder Rechte auf dem Host geändert wurden (`chown 472:472 grafana.ini`), und wie legt ein Stack fest, dass eine Datei einen bestimmten Besitzer oder bestimmte Rechte braucht (`acme.json` `0600`, Zertifikate für uid 999)? (vom Auftraggeber am 2026-12-12 eingebracht) | beim Überschreiben bleiben Besitzer und Rechte einer bestehenden Datei; freiwillig je Stack in `_rosdock.yml`: `files: {<pfad>: {mode: "0600", owner: "1000:1000"}}`, bei jedem Ausrollen gesetzt und in der Oberfläche angezeigt; Besitzer nur als Zahlen (uid:gid), keine Bits setuid, setgid oder sticky, nur Dateien im Stack-Ordner (`os.Root`); das Manifest hält fest, was gesetzt wurde |
| O-17 | B1, B2 | Konfigurationsdateien, die im Repo gesichert werden sollen, aber in einem eingebundenen Datenordner liegen (`./data:/data` mit `./data/config.yaml`), den 6.4 nicht durchsucht; und Programme, die ihre Konfiguration selbst umschreiben, sodass ein Ausrollen ihre Änderungen überschreiben würde. (vom Auftraggeber am 2026-12-12 eingebracht) | empfehlen, so eine Datei einzeln einzubinden (`./config.yaml:/data/config.yaml`), was 6.4 ohnehin anbietet; zusätzlich einzelne kleine Textdateien in einem Datenordner von Hand wählen („Ins Repo“ mit Pfad, über `os.Root`, nie ein ganzer Ordner, dieselben Grenzen wie 6.4); für eine Datei im Zustand `changed on host` (6.3) zwei Aktionen: „Vom Host übernehmen“ (ein Commit mit dem Inhalt des Hosts) oder „Mit dem Repo überschreiben“; ein Ausrollen überschreibt so eine Datei nie ohne eine der beiden |
| O-18 | B2 | Ausrollen gehört nicht zu den Aktionen mit erneuter Bestätigung (5.2), kann aber einen Container mit dem Docker-Socket oder mit jeder Datei des Hosts starten. Eine gestohlene Sitzung kann so jede Geheimnis-Datei von rosdock lesen und an jeder Bestätigung vorbei, auch im Modus `password`. Soll Ausrollen (oder Ausrollen mit Socket, `privileged` oder Bind-Mounts außerhalb des Stack-Ordners) eine erneute Bestätigung brauchen? (am 2026-12-14 zu D-111 gefunden) | bei der Planung von B2 entscheiden; bis dahin schützt die Bestätigung gegen Fehlklicks, gegen eine gestohlene Sitzung nur, solange rosdock nicht ausrollen kann |
| O-19 | – | Backup-Ergebnisse von Skripten auf dem Host: Ein Backup-Skript (Proxmox Backup Server, restic, …) stoppt nachts Stacks, sichert sie und startet sie wieder; rosdock sieht nur die Stopps und Starts, nicht ob das Backup klappte, wann es lief und wie lange. Wie bei den Host-Paketen (D-88) schreibt das Skript sein Ergebnis in einen Ordner, den der Agent nur lesend einbindet. Offen: Ordner, Format und Schlüssel, Grenzen, Zuordnung zu Stacks, wann ein Backup überfällig ist, nur Backups oder Meldungen vom Host allgemein, wie viel Verlauf (die sieben Punkte des Wunschs) | **zurückgestellt** mit den Host-Paketen (D-128, 2026-12-16). Frühere Empfehlung: in A4.4 mit den Host-Paketen bauen, weil beide denselben Weg nehmen (eingebundener Ordner, Zeilenformat, strenge Prüfung im Agenten, „veraltet“, mit dem Zustand); die Funde (A4.3.2) und den Start/Stopp-Verlauf (A4.1) gibt es dann schon. Der Wunsch schlägt vor: ein eigener Ordner `/opt/rosdock/backup/` unter einem festen Containerpfad, eine Datei je Backup-Auftrag mit festen Schlüsseln, kein Erkennen einzelner Werkzeuge, nur Backups, `every_hours` aus der Datei (sonst 26 h), die letzten 30 Ergebnisse je Auftrag. Zu Beginn von A4.4 als Entscheidung festhalten; wird A4.4 zu groß, dort teilen (wie D-115). Dazu die Doku, wie man den Server selbst richtig sichert (SQLite: anhalten oder ein eigener Export) |
| O-20 | B2 | Prüfen, woher ein Image stammt, bevor es aktualisiert wird. Der Digest beweist nur, dass der Inhalt unverändert ist, nicht wer ihn veröffentlicht hat. Wege zur Prüfung: Signaturen in der Registry (cosign mit Schlüssel oder ohne Schlüssel mit einer Identität wie dem Release-Workflow eines Repos, Notation; zu finden unter dem Tag `sha256-<digest>.sig` oder über die OCI-Referrers-Schnittstelle), signierte Herkunftsnachweise (GitHub Artifact Attestations, über die GitHub-API) und Digests in den Release-Notizen eines Projekts (über die Release-API von GitHub, Gitea oder GitLab; schwächer, da ein Angreifer Registry und Release-Seite zugleich übernehmen müsste). Viele Images sind gar nicht signiert (`gitea/runner`, geprüft am 2026-12-18). Prüfen bringt nur etwas mit einer Regel, wer signiert haben muss (vom Eigentümer am 2026-12-18 aufgebracht) | drei Stufen beim Update zeigen: „signiert und geprüft“, „Signatur vorhanden, aber keine Regel“, „nicht signiert“. Regeln je Image-Muster wie die Changelog-Regeln (D-139): Schlüssel oder Identität (Aussteller und Workflow). Signaturen mit denselben Registry-Abfragen suchen wie die Update-Prüfung, kein neues Ziel. Abgleich mit Digests aus Release-Notizen als Zusatz, wo ein Projekt sie veröffentlicht. Zu Beginn von B2 entscheiden, ob eine verletzte Regel das Update sperrt oder nur warnt |
