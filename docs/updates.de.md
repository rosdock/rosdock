# Image-Updates

English version: [updates.md](updates.md).

rosdock zeigt, für welche Container es ein neueres Image gibt (Bauabschnitt A4.4, D-129). Nur der Server fragt die Registries. Die Agenten schicken, was sie über die Images ohnehin wissen: Image-ID, Tags, Digests, Labels, Baudatum und Architektur. Selbst aktualisiert rosdock noch nichts. Stattdessen zeigt es für jeden Stack einen Befehl zum Kopieren. Das Aktualisieren durch rosdock kommt mit 6.11 im Bauabschnitt B5.

## Was rosdock findet

| Zustand | Angezeigt als | Bedeutung |
|---|---|---|
| `update` | *Update da* | In der Registry liegt unter dem Tag, den der Container nutzt, ein neueres Image (gleicher Tag, neuer Digest). Bei einem selbst gebauten Image ist seine Basis neuer: *neu bauen* |
| `moved` | *Geladen, nicht neu gestartet* | Ein neueres Image liegt schon auf dem Host (gezogen oder gebaut), der Container läuft aber noch mit dem alten |
| `newer` | *Upgrade auf 1.28* | Es gibt einen höheren Versions-Tag. Dafür muss sich der Tag in der Compose-Datei ändern |
| `error` | *Prüfung fehlgeschlagen* | Die Prüfung ist fehlgeschlagen, und es ist noch kein Digest aus der Registry bekannt; der Grund steht dabei (Codes unten). Kannte rosdock schon einen Digest, behält eine fehlgeschlagene Prüfung ihn: Der Zustand bleibt dann, was dieser Digest ergibt (zum Beispiel *Update da*), und der Grund des Fehlers steht dabei. So verdeckt ein kurzer Ausfall kein bekanntes Update |
| `ok` | *Aktuell* | In der Registry gibt es nichts Neueres |
| `pending` | *Noch nicht geprüft* | Die Prüfung kommt in der nächsten Runde |
| `local` | *Selbst gebaut* | Auf dem Host gebaut, aus keiner Registry, und ohne bekannte Basis (siehe unten) |
| `pinned` | *Fest auf eine Version* | Die Referenz nennt einen Digest (`image@sha256:…`) |
| `skip` | *Registry nicht erlaubt* | Die Registry steht nicht in der Liste der erlaubten Registries |
| `nocheck` | *Prüfung aus* | Die Prüfung ist ausgeschaltet (`check_interval_hours: 0`) |
| `off` | *Per Label abgeschaltet* | Der Container hat das Label `rosdock.update: off` |
| `unknown` | *Unbekannt* | Die Image-Liste des Hosts ist noch nicht bekannt |
| `none` | *Keine Angaben* | Der Container nennt kein Image, das rosdock prüfen könnte |

Die Reihenfolge der Tabelle ist die der Seiten: was zu tun ist, zuerst. *Update*, *gezogen* und *Upgrade* werden in der Navigation, der Übersicht, der Hostliste und auf der Hostseite gezählt. Ein Update ist kein Fund und kein Fehler. `moved` braucht keine Registry und erscheint auch bei ausgeschalteter Prüfung.

**Upgrades.** Verglichen wird nur ein Tag, der eine Version ist: `1.27`, `v2.3.1` oder `2025.12.0-rc1`, nicht aber `latest`, `stable` oder ein Commit-Hash. Ohne Muster muss ein höherer Tag gleich aufgebaut sein: gleicher Text vor, zwischen und nach den Zahlen und gleich viele Zahlen. Auf `1.27-alpine` folgt also `1.28-alpine`, nicht `1.28`.

Vorabversionen werden übersprungen. Hat das Repository Kanal-Tags wie `beta`, `next`, `rc`, `canary`, `preview`, `edge`, `unstable` oder `testing` und zeigt einer davon auf den gefundenen Tag, gilt dessen ganze Reihe (`3.5.x`) als Vorabversion. Das gilt nicht, wenn der Container selbst auf dieser Reihe läuft. Ein Tag mit nur zwei Zahlen wie `1.28` hat keine Reihe: Dann fällt nur dieser eine Tag weg, und ein Container auf `1.27` bekommt die Beta nicht angeboten. Kanal-Tags werden nur über ihren Digest verglichen, mit HEAD-Anfragen, die Docker Hub nicht als Pulls zählt. Lässt sich ein Kanal-Tag nicht lesen (außer er fehlt), meldet die Prüfung den Fehler und behält den letzten höheren Tag, statt einen anzubieten, der eine Vorabversion sein kann.

**Selbst gebaute Images.** Ein Container, dessen Image auf dem Host gebaut wurde, wird über seine Basis geprüft. rosdock liest sie aus dem Label `rosdock.update.base` am Container, sonst aus dem Dockerfile, sobald der Stack im Repo liegt, sonst aus dem Label `rosdock.update.base`, das das Image trägt (D-164). Nennt die Basis einen festen Digest (`python:3.13-slim@sha256:…`), heißt Update: Der Tag zeigt jetzt auf einen anderen Digest. Ohne Digest vergleicht rosdock das Baudatum der Basis in der Registry mit dem Baudatum des laufenden Images. Ist die Basis jünger, heißt das *neu bauen*. Das Baudatum wird für die Plattform des Hosts gelesen oder für `updates.platform`.

**Die Basis aus dem Dockerfile** (D-130). rosdock liest die Compose-Dateien, mit denen der Container gestartet wurde, und das Dockerfile des Dienstes aus dem Repo. Es baut nichts und führt nichts aus. Es zählt das `FROM` der letzten Stufe oder der Stufe in `target`; Verweisen auf frühere Stufen folgt es. `ARG` vor dem ersten `FROM` und `args` aus der Compose-Datei setzt es ein. Auch `dockerfile_inline` liest es. Hat der Dienst neben `build:` auch `image:` und kommt das laufende Image aus einer Registry, wird es wie jedes andere geprüft. Die Seite des Containers nennt das Dockerfile. Bleibt etwas offen, rät rosdock nicht, sondern nennt den Grund:

| Grund | Bedeutung |
|---|---|
| `variable` | eine Variable, die nur der Host kennt (`${VERSION}` in der Compose-Datei, ein `ARG` ohne Wert) |
| `outside` | der Kontext ist eine Adresse oder liegt außerhalb des Stack-Ordners |
| `missing` | das Dockerfile oder eine Compose-Datei liegt nicht im Repo; auch eine Compose-Datei, die nur der Host hat, etwa ein Override, das Ansible dort schreibt, wenn die Dateien im Repo den Dienst nicht bauen |
| `dockerfile` | das Dockerfile lässt sich nicht lesen, oder die Stufe in `target` gibt es nicht |
| `compose` | die Compose-Datei lässt sich nicht lesen, oder der Dienst nutzt `extends` oder ersetzt die Basis mit `additional_contexts` |
| `scratch` | `FROM scratch`: es gibt keine Basis |
| `fixed` | die Basis hat nur einen Digest und keinen Tag |
| `image` | hinter `FROM` steht kein Image-Name, den rosdock kennt |
| `nocompose` | der Container wurde nicht mit Docker Compose gestartet, zum Beispiel mit Ansible, deshalb gehört kein Dockerfile zu ihm |

**Ohne Compose** (D-164). Ein Container, der ohne Compose gestartet wurde, etwa mit `docker run` oder mit `docker_container` aus Ansible, hat kein Dockerfile, das rosdock finden könnte. Schreib seine Basis einmal als Label ins Dockerfile; Docker gibt die Labels eines Images an jeden Container daraus weiter, egal wie er gestartet wird:

```dockerfile
ARG BASE=python:3.13-slim
FROM ${BASE}
ARG BASE
LABEL rosdock.update.base=${BASE}
```

(`ARG BASE` steht nach `FROM` ein zweites Mal, weil Docker eine Variable von vor dem `FROM` danach vergisst.) Bei einem mehrstufigen Build gehört das `LABEL` in die letzte Stufe oder in eine Stufe, auf der sie mit `FROM` aufbaut; andere Stufen kommen nicht im Image an. Ein Label unter `build: labels:` in der Compose-Datei zählt nicht als eigenes Label des Images: Schreib es ins Dockerfile. Das gilt nur für ein Image, das auf dem Host gebaut wird, auf dem es läuft: Ein Image mit dem Label wird über seine Basis geprüft, nicht in seiner Registry. Bei einem Image, das du in eine Registry schiebst und von dort ziehst, lass das Label weg, sonst übersieht rosdock seine Updates. Labels werden vererbt: Baust du auf einem eigenen Image auf, das das Label trägt, setz es in jedem Dockerfile darauf neu. Deshalb geht ein lesbares Dockerfile im Repo vor einem Label, das nur das Image trägt, außer dieses Dockerfile setzt das Label selbst; ein Container mit demselben Wert wie sein Image zählt wie einer ohne. Hat der Dienst auch `image:` und sein Image einen Digest einer Registry, wird das Dockerfile nicht gelesen, und das Label bleibt. Das Label lässt sich auch direkt am Container setzen und geht dann vor. Das Standard-Label `org.opencontainers.image.base.name` liest rosdock nicht: Ein Image erbt die Labels des Images, aus dem es gebaut wird, und offizielle Images setzen dieses für ihre eigene Basis, `alpine` zum Beispiel auf `scratch`; ein selbst gebautes Image trüge dann eine Basis, die nicht seine ist. Fremde Images setzen `rosdock.update.base` nicht.

## Labels

| Label | Werte | Wirkung |
|---|---|---|
| `rosdock.update` | `off` | keine Prüfung für diesen Container |
| | `digest` | nur der Tag selbst wird beobachtet, keine höheren Tags |
| `rosdock.update.tags` | ein regulärer Ausdruck (Syntax von Go, höchstens 128 Zeichen) | welche Tags für ein Upgrade zählen. Das Muster muss den ganzen Tag treffen; die Tags werden dann nach allen ihren Zahlen verglichen. Beispiel: `^\d+\.\d+-alpine$`. Ein ungültiges Muster findet nichts (Fehler `pattern`), statt auf die Regel ohne Muster zurückzufallen |
| `rosdock.update.base` | `image:tag` oder `image:tag@sha256:…` | die Basis eines selbst gebauten Images, am Container oder als `LABEL` im Dockerfile (siehe oben); am Container geht es vor dem Dockerfile im Repo, am Image danach; ohne Tag gilt `latest`; ein Wert nur mit Digest ist ein Fehler (`unknown_label`) |
| `rosdock.update.command` | eine Zeile, höchstens 1024 Zeichen | ein eigener Update-Befehl für diesen Container (siehe unten) |

Jede Referenz wird einmal geprüft, für alle Container auf allen Hosts, die sie nutzen. Tragen diese verschiedene Muster in `rosdock.update.tags`, gilt für alle das erste, auf das rosdock stößt. Ein Container mit `rosdock.update: digest` zeigt nie ein Upgrade, auch wenn ein anderer Container derselben Referenz nach höheren Tags suchen lässt.

## Der Befehl zum Aktualisieren

Jeder Stack mit Update oder gezogenem Image hat auf der Seite *Updates* den Knopf *Stack aktualisieren*, ein Symbol mit einer Eingabezeile (D-129, D-139, D-141). Er öffnet ein kleines Fenster mit einem festen Befehl und kopiert ihn in die Zwischenablage. Der Befehl entsteht aus dem Compose-Label `com.docker.compose.project.working_dir`:

```sh
cd '/opt/stacks/nextcloud' && docker compose pull --ignore-buildable && docker compose build --pull --no-cache && docker compose up -d
```

Er zieht, was sich ziehen lässt, baut ganz neu, was gebaut wird, und zieht dabei die Basis (ohne Build-Cache, damit ein Build, der Code klont, auch den neuen Code bekommt). Dann erstellt er die Container neu, deren Image sich geändert hat. In einem Stack ohne `build:` tut der Bauschritt nichts. Ein Ordner, der nicht absolut ist, länger als 512 Zeichen ist oder ein Anführungszeichen oder Steuerzeichen enthält, bekommt keinen Befehl. Für ein Upgrade muss sich der Tag in der Compose-Datei ändern; das tut der Befehl nicht.

Jeder Container eines solchen Stacks mit Update oder gezogenem Image hat denselben Knopf für sein Image (D-141, D-142). Sein Befehl aktualisiert nur dieses Image und die Dienste des Stacks, die es nutzen und das Update brauchen, aus dem Label `com.docker.compose.service`; das Fenster nennt die Container, die neu starten, die anderen bleiben, wie sie sind. Hier teilen sich die Dienste `app` und `cron` ein Image:

```sh
cd '/opt/stacks/nextcloud' && docker compose pull --ignore-buildable app cron && docker compose build --pull --no-cache app cron && docker compose up -d --no-deps app cron
```

Ein Dienstname, den Compose nicht annehmen würde (Buchstaben, Ziffern, `.`, `_`, `-`, höchstens 128, vorne Buchstabe oder Ziffer), bekommt keinen Befehl. In der Ansicht nach Image steht der Knopf neben dem Image, oder neben jedem Stack, wenn mehrere es nutzen. rosdock führt die Befehle noch nicht selbst aus; das Fenster ist der Ort, an dem diese Wahl später angeboten wird.

### Zugang zum Host (SSH, Webseite, eigener Befehl)

Ohne weitere Angabe fügst du den Befehl direkt auf dem Host ein. In den Einstellungen des Hosts (Zahnrad auf seiner Seite), in der Box *Zugang*, kannst du das bequemer machen (Schlüssel `access`, D-145). Alle Angaben sind freiwillig. SSH-Adresse und Webseite teilen sich ein Feld, je Zeile eine: Eine Zeile, die mit `https://` oder `http://` beginnt, ist die Webseite, jede andere die SSH-Adresse. Im Repo bleiben es zwei Schlüssel:

```yaml
# nas/_rosdock.yml
access:
  ssh: root@192.168.1.5               # mit eigenem Port: root@192.168.1.5:2222
  url: https://mesh.example.org/      # eine Seite, über die du auf den Host kommst
  command: ./update.sh {stack}        # statt des Compose-Befehls, für jeden Stack dieses Hosts
```

- **SSH-Adresse:** Der Befehl beginnt gleich mit `ssh`, und du kannst ihn auf deinem eigenen Rechner einfügen:

  ```sh
  ssh root@192.168.1.5 "cd '/opt/stacks/nextcloud' && docker compose pull --ignore-buildable && docker compose build --pull --no-cache && docker compose up -d"
  ```

  Ohne Benutzer und Port entscheidet dein `ssh`, also auch ein Name aus `~/.ssh/config`. Der Benutzer muss `docker` ohne `sudo` ausführen dürfen. Hat der Ordner eines Stacks ein Sonderzeichen im Namen, zum Beispiel `$`, `%` oder `!`, bleibt der Befehl ohne `ssh`: Dein eigener Rechner könnte sonst einen Teil des Namens ausführen. Füge ihn dann in einem Terminal auf dem Host ein.
- **Webseite:** zum Beispiel MeshCentral. Nur Links mit `http` und `https` ohne Benutzer und Passwort. Der Link steht im Git-Repo, trag deshalb keinen ein, der ein Login-Token enthält.
- **Eigener Befehl:** ersetzt den Compose-Befehl für alle Stacks des Hosts. Für `{stack}` setzt rosdock den Namen des Stacks ein, sonst bleibt der Befehl, wie du ihn schreibst, auch ohne `ssh` davor. Eine Regel für einen einzelnen Stack (siehe unten) gilt zuerst. Schreib kein Passwort und kein Token hinein: Auch der Befehl steht im Git-Repo, und jeder mit Login bei rosdock sieht ihn.

Im Update-Fenster erscheinen dann die Knöpfe *SSH öffnen* und *Webseite öffnen*. *SSH öffnen* startet das Programm, das auf deinem Rechner für Links mit `ssh://` eingetragen ist, zum Beispiel PuTTY. Ein Link kann keinen Befehl mitgeben: rosdock kopiert ihn deshalb vorher in die Zwischenablage, ohne `ssh` davor, und du fügst ihn dort ein, in PuTTY mit einem Rechtsklick. rosdock verbindet sich nie selbst und kennt weder Passwort noch Schlüssel.

### Eigene Befehle

Nicht jeder Stack wird mit `docker compose` aktualisiert: manche mit einem Skript oder mit Ansible, manche Container wurden ohne Compose gestartet. Für sie kannst du rosdock einen eigenen Befehl geben (D-141), auf zwei Wegen:

- **Eine Regel auf dem Server**, unter *Einstellungen → Registries und Updates → Eigene Update-Befehle*: für einen Stack, einen Container oder jeden Container eines Images (ein Muster wie bei den Changelogs), auf einem Host oder auf allen.
- **Das Label `rosdock.update.command`** am Container, zum Beispiel in der Compose-Datei:

```yaml
services:
  app:
    labels:
      rosdock.update.command: ssh admin@192.168.1.5 "cd /opt/ansible && ansible-playbook -i inventory.ini app.yml"
```

Die Reihenfolge für einen Container: eine Regel für den Container, dann eine Regel für sein Image, dann das Label, zuletzt der feste Compose-Befehl; eine Regel für einen Host geht einer Regel für alle Hosts vor. Eine Regel wiegt mehr als das Label, denn ein Label kann jeder setzen, der auf dem Host Container starten darf, eine Regel nur, wer in rosdock angemeldet ist. Ein Stack mit eigener Regel wird als Ganzes aktualisiert: *Stack aktualisieren* zeigt diese Regel, und seine Container bekommen keinen eigenen Befehl außer durch Regeln für sie; in der Ansicht nach Image gibt der Knopf den Befehl des Stacks. Ein Befehl ist eine Zeile mit höchstens 1024 Zeichen ohne Steuerzeichen; einer mit einem Teil, den der Agent verborgen hat (`***`, etwa ein Passwort in einer Adresse), entfällt.

rosdock zeigt und kopiert einen eigenen Befehl nur, ausgeführt wird er nie von rosdock. Das Fenster sagt, woher der Befehl stammt; bei einem aus einem Label bittet es, ihn vorher zu lesen.

## Changelogs

Jeder Container bekommt einen Link zu seinem Changelog, wenn rosdock einen kennt (D-77, D-139), in dieser Reihenfolge:

1. das Label `rosdock.changelog` des Containers (Docker gibt einem Container auch die Labels seines Images);
2. die erste Regel des Schlüssels `changelogs` in `/_rosdock.yml`, deren Muster den Namen des Images trifft (siehe [repository.de.md](repository.de.md)), gepflegt unter *Einstellungen → Registries und Updates*;
3. die Release-Seite des Repositorys aus dem Label `org.opencontainers.image.source`, für GitHub, Codeberg und gitea.com (`/releases`) und GitLab (`/-/releases`); nicht für ein selbst gebautes Image, dessen Label das seiner Basis ist.

Gezeigt werden nur Links mit `http` und `https` ohne Zugangsdaten, jeweils in einem neuen Tab ohne Referrer geöffnet. rosdock ruft sie nie selbst ab.

## Wann rosdock prüft

- Alle `check_interval_hours` Stunden (Vorgabe 24, höchstens 720; `0` schaltet die Prüfung ab), gezählt ab dem Beginn der letzten Runde, auch über einen Neustart hinweg. Mit `check_at`, einer Uhrzeit wie `03:00` in der Zeitzone des Servers (`TZ`), beginnen die Runden stattdessen zu dieser Zeit, und bei weniger als 24 Stunden von da an wieder im eingestellten Abstand: bei 6 Stunden um 03:00, 09:00, 15:00 und 21:00 Uhr. Mit Uhrzeit passen nur 1, 2, 3, 4, 6, 8 oder 12 Stunden oder ganze Tage. Eine Runde von Hand verschiebt diese Zeiten nicht und lässt höchstens eine in der Stunde nach ihr aus; war der Server zu einer davon aus, beginnt die Runde, sobald er wieder läuft (D-166). Beim allerersten Start beginnt die Runde nach 20 Sekunden. Hat ein Neustart eine Runde unterbrochen, geht sie mit den übrigen Referenzen weiter (D-143).
- Jede Referenz wird in einer Runde einmal geprüft, egal wie viele Container auf wie vielen Hosts sie nutzen.
- Zwischen zwei Referenzen derselben Registry wartet rosdock `request_pause_seconds` Sekunden (Vorgabe 10); eine Referenz einer anderen Registry wartet darauf nicht (D-172).
- Eine Referenz, die zwischen zwei Runden neu dazukommt, wird ebenso geprüft, ohne auf die nächste Runde zu warten.
- Läuft auf einem Host eine Version, die die letzte Prüfung nicht kannte, wird die Referenz sofort noch einmal geprüft, höchstens alle 5 Sekunden. Das passiert zum Beispiel, wenn der Host kurz nach der Prüfung aktualisiert wurde.
- *Jetzt prüfen* startet sofort eine Runde, höchstens alle 10 Minuten. Solange eine Runde läuft, wird es abgelehnt. Was in der letzten Minute geprüft wurde, lässt die Runde aus. Der Knopf sagt, wann zuletzt geprüft wurde, und während einer Runde, wie weit sie ist.
- Die Seite zeigt, ob die letzte Runde manuell oder automatisch begann. Im Konsolen-Log steht an jeder Runde und jeder Prüfung `trigger`: `manual` (von einer Person angestoßen), `schedule` (Prüfabstand erreicht), `new` (neue Referenz) oder `updated` (der Host hat gerade aktualisiert).
- Das Prüfsymbol an einem Stack und an einem Image (auf der Seite *Updates* und unter *Alle Images*) prüft nur diese Referenzen; sein Hinweis sagt, wann sie zuletzt geprüft wurden. Sie kommen vor die Warteschlange und auch außerhalb einer Runde dran (D-141, D-142). Eine Referenz, die vor weniger als einer Minute geprüft wurde, wird nicht noch einmal gefragt; höchstens 64 warten. Die Pause zwischen Anfragen an dieselbe Registry gilt weiter. Das Symbol dreht sich vom Klick, bis die Prüfung fertig ist.
- Die Ergebnisse liegen in der Datenbank (Tabelle `image_checks`). Ein Neustart fragt deshalb nicht alle Registries erneut. Ergebnisse, die 30 Tage kein Container gebraucht hat, werden gelöscht.

## Registries

rosdock fragt nur Registries aus der Liste `registries` in `/_rosdock.yml` (D-75). Gepflegt wird sie unter *Einstellungen → Registries und Updates*. Ohne den Schlüssel gelten die neun öffentlichen Registries der alten Version: `docker.io`, `gcr.io`, `ghcr.io`, `lscr.io`, `mcr.microsoft.com`, `public.ecr.aws`, `quay.io`, `registry.gitlab.com`, `registry.k8s.io`. Das Hinzufügen einer Registry braucht keine erneute Bestätigung, denn rosdock kann nur anonyme Anfragen an öffentliche Adressen senden.

Manche Registries antworten über einen anderen Host, verlangen ein Token von einem Anmeldedienst oder leiten an ein CDN weiter. rosdock folgt nur den Hosts dieser festen Tabelle, und nur für Registries aus der Liste:

| Registry | API | Token von | Darf weiterleiten an |
|---|---|---|---|
| `docker.io` | `registry-1.docker.io` | `auth.docker.io` | `production.cloudflare.docker.com`, `production.cloudfront.docker.com` |
| `gcr.io` | – | – | – |
| `ghcr.io` | – | – | `pkg-containers.githubusercontent.com` |
| `lscr.io` | – | `ghcr.io` | `pkg-containers.githubusercontent.com` |
| `mcr.microsoft.com` | – | – | `*.data.mcr.microsoft.com` |
| `public.ecr.aws` | – | – | `*.cloudfront.net` |
| `quay.io` | – | – | `*.quay.io` |
| `registry.gitlab.com` | – | `gitlab.com` | `cdn.registry.gitlab-static.net` |
| `registry.k8s.io` | – | – | `*-docker.pkg.dev` |

`*.quay.io` trifft genau ein weiteres Label davor (`cdn01.quay.io`). `*-docker.pkg.dev` trifft ein Label, das auf `-docker` endet (`europe-west3-docker.pkg.dev`). Eine in der Oberfläche hinzugefügte Registry wird nur unter ihrem eigenen Namen gefragt, ohne weitere Token- oder Weiterleitungs-Hosts.

**Regeln für jede Anfrage** (5.9):

- Nur HTTPS, keine Zugangsdaten. Private Registries kommen mit Zugangsdaten in Bauabschnitt B3.
- Jeder Name wird vor der Verbindung aufgelöst. Eine Adresse, die privat, Loopback, Link-Local oder sonst nicht öffentlich ist, wird abgelehnt (Fehler `refused`). Die Verbindung geht genau an die geprüfte Adresse, damit eine zweite DNS-Antwort sie nicht umlenken kann. Dasselbe gilt für jede Weiterleitung.
- Antworten sind höchstens 4 MiB groß. Eine Tag-Liste folgt höchstens 30 Seiten und liest höchstens 10.000 Tags. Einer nächsten Seite folgt rosdock nur als relativem Link auf die Tag-Liste desselben Repositorys.
- Die Prüfung einer Referenz dauert höchstens 2 Minuten.

## Fehlercodes

| Code | Bedeutung |
|---|---|
| `not_allowed` | die Registry ist nicht erlaubt |
| `unauthorized` | 401 oder 403: Das Image ist privat oder braucht eine Anmeldung |
| `not_found` | 404: Das Image oder der Tag ist weg |
| `rate_limited` | 429: zu viele Anfragen; die nächste Runde versucht es wieder |
| `status` | ein anderer HTTP-Status |
| `unreachable` | Netzwerkfehler oder Zeitüberschreitung |
| `refused` | das Ziel verstößt gegen die Regeln oben |
| `auth_refused` | der Token-Dienst ist weder die Registry selbst noch einer aus der Tabelle |
| `no_digest` | die Antwort enthielt keinen Digest |
| `bad_response` | die Antwort war zu groß oder nicht lesbar |
| `no_platform` | das Image hat keine Variante für die Plattform |
| `no_created` | das Baudatum einer Basis oder des laufenden Images ist nicht bekannt |
| `pattern` | das Muster in `rosdock.update.tags` ist ungültig |
| `unknown_label` | der Wert von `rosdock.update.base` ist ungültig |

## Einstellungen

```yaml
# _rosdock.yml
updates:
  check_interval_hours: 24    # 0 = aus, höchstens 720
  request_pause_seconds: 10   # 1 bis 300
  stale_after_days: 180       # "lange ohne Update", 0 = aus, höchstens 3650
  platform: ""                # z. B. linux/arm64; leer: die des Hosts
  check_at: "03:00"           # wahlweise: Runden zu dieser Uhrzeit beginnen (D-166)
update_commands:              # eigene Befehle (siehe oben)
  - stack: immich
    command: ssh admin@192.168.1.5 ./update-immich.sh
  - host: henry.example.org
    container: gitea-runner
    command: docker pull gitea/runner:latest
```

Umgebungsvariablen gibt es dafür nicht; D-129 ersetzt die `ROSDOCK_UPDATE_*` aus 4.4. Zur Datei siehe [repository.de.md](repository.de.md).

## Seiten

- **Updates:** alle Container nach Stack gruppiert (Häkchen *Stackansicht*, standardmäßig an; aus: nach Image; ein Image, das mehrere Stacks nutzen, steht bei jedem), was zu tun ist, zuerst, mit dem Link zum Changelog (seine Adresse zeigt sich beim Darüberfahren). Der *Filter* zeigt Updates und Upgrades (Vorgabe), nur Updates, nur Upgrades, die Container lange ohne Update oder alle. Die Zahlen oben führen zu ihrem Filter. Jeder Stack ist ein eigener Block und lässt sich einklappen. Stacks und Images haben dieselben zwei Symbole, genau untereinander: den Befehl, nur mit Update oder gezogenem Image, und das Prüfen (D-142). Dazu der Stand der Prüfung mit *Jetzt prüfen* und eine Erklärung der Zustände.
- **Lange ohne Update:** ein Image, das aktuell ist, dessen neueste Version (bei einem selbst gebauten Image: seine Basis) aber älter als `stale_after_days` ist. Vielleicht pflegt es niemand mehr. Ein Image, für das ein Update oder ein höherer Tag wartet, wird nicht markiert: Es ist alt, weil es nicht gezogen wurde.
- **Alle Images:** jedes Image jedes Hosts mit seinem Baudatum, die ältesten zuerst. Ein Image, das älter als `stale_after_days` ist und für das kein Update, kein gezogenes Image und kein höherer Tag wartet, wird markiert. Ein Image, das vor langer Zeit gebaut wurde und für das es nichts Neueres gibt, wird vielleicht nicht mehr gepflegt.
- **Einstellungen → Registries und Updates:** die Einstellungen oben, die erlaubten Registries mit *Hinzufügen* und *Entfernen*, die Regeln für Changelog-Links und die feste Tabelle.
- **Hosts:** je Host ein Ring mit den Containern mit Update oder gezogenem Image, mit Upgrade und dem Rest. Ein Container mit Update und zugleich höherem Tag zählt einmal, als Update.
- Die Seite eines Containers zeigt seinen Zustand mit den Baudaten, der Basis, den Labels und dem Changelog-Link. Die Containerliste markiert ein Update unter dem Image und macht aus jedem Stack einen Block, mit der Zahl seiner Container und wie viele laufen (Häkchen *Stackansicht*, standardmäßig an) oder sortiert nach Stack.
