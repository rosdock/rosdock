# Funde

*English: [findings.md](findings.md)*

Ein Fund ist etwas, das rosdock auf einem Host oder in den Einstellungen bemerkt hat und das einen Blick braucht: ein Port am Reverse Proxy vorbei, ein Netz in einem verbotenen Bereich, eine aus dem Internet offene Route. Jeder Fund hat einen **Code**, der seine Bedeutung nie ändert, eine **Stufe**, das **Objekt**, um das es geht (ein Container, Netz, Volume, eine Route, ein Host oder eine Maschine), und einige Werte für seinen Text. Die Oberfläche erklärt jeden Fund in einfachen Worten und sagt, was zu tun ist (Texte in `web/src/locales/*.json`, `findings.codes.<code>`).

Der Server leitet die Funde aus dem ab, was der Host meldet, aus seinen Routen und den Einstellungen im Repo, und zwar neu, sobald sich eines davon ändert. Die Regeln lesen nur; sie ändern nie etwas. Eine Regel prüft nur, was eingestellt ist: ohne Stack-Bereich kein „außerhalb des Stack-Bereichs“, ohne verbotene Bereiche kein „verbotener Bereich“ (D-68). Ein Objekt hat je Ursache einen Fund, den mit der höchsten Stufe: Ein Netz in einem verbotenen Bereich ist nicht zusätzlich „außerhalb des Stack-Bereichs“. rosdock beurteilt keinen Container nach seinem Image: Für Portainer, rosdock selbst und den Reverse Proxy gelten dieselben Regeln; den Reverse Proxy erkennt rosdock an seinen Routen, nicht am Image, und nur `port.bypass` verschont ihn, weil seine Ports offen sein sollen (Auftrag 6.19). Die einzige Liste von Images ist die der Anwendungen mit eigener Anmeldung, und sie ändert nur den Rat (siehe unten).

## Wo sie stehen

- Die Seite **Funde** (unter *Mehr* oder über jede Zahl von Funden) listet alle Funde aller Hosts, Fehler zuerst, mit Filtern für Host, Standort, Stufe und Art des Fundes; die Filter stehen in der Adresse, eine gefilterte Ansicht lässt sich also als Lesezeichen speichern. Ausgeblendete Funde folgen in einer eigenen Liste.
- Der Reiter **Funde** eines Hosts, der Kasten *Funde zu diesem Container* auf der Seite eines Containers.
- Die Zahl der Fehler in der Navigation, die Spalte *Funde* der Host-Liste, die Fehler auf den Karten der Standorte.
- Funde sind die eine Stelle für das, was sich verbessern lässt (D-159): Die Seite eines Hosts zeigt so etwas nur als Zahl oder kurzen Hinweis, der zu den gefilterten Funden führt, etwa die Kachel *mit Docker-Socket* (`code=socket.*`) und der Hinweis auf Volumes ohne Namen im Reiter *Volumes* (`code=volume.*`).
- Der IP-Plan markiert Netze mit Fehler oder Warnung rot oder orange.

Der Knopf *Exportieren* auf der Seite *Funde* speichert sie als Bericht oder Tabelle, anonymisiert, wenn du in einem Forum um Hilfe fragen willst: [export.de.md](export.de.md#die-funde-als-bericht-oder-tabelle).

## Stufen

| Stufe | Bedeutung |
|---|---|
| Fehler | Sehr wahrscheinlich ein echtes Problem: Etwas ist erreichbar, das es nicht sein sollte, oder die Einstellungen widersprechen sich. |
| Warnung | Oft ein Problem, manchmal Absicht. Prüfen, dann beheben oder mit Grund ausblenden. |
| Hinweis | Gut zu wissen, selten dringend. |

Eine aus dem Internet offene Route ist nur dann ein Fehler, wenn `internet.inbound: public` auf einer Ebene des Hosts steht (globale Datei, Standort oder Host); ohne das weiß rosdock nicht, ob der Host überhaupt erreichbar ist, und meldet eine Warnung (D-119).

## Einen Fund ausblenden

Ein Fund, der so gewollt ist, lässt sich ausblenden, immer mit Grund (D-118). Ein ausgeblendeter Fund ist nicht weg: Er steht mit seinem Grund in der Liste *Ausgeblendete Funde* und zählt nicht als Fehler oder Warnung.

- **In der Oberfläche:** *Ausblenden* am Fund, mit Grund (Pflicht, höchstens 500 Zeichen in einer Zeile). rosdock schreibt den Code in `ignore.containers`, `ignore.networks`, `ignore.volumes` oder `ignore.files` in der Datei des Hosts, als Commit und Eintrag im Protokoll (`finding.hidden`). *Wieder zeigen* nimmt den Code wieder heraus (`finding.shown`). Ein Eintrag hat einen Grund für alle seine Codes: Beim Ausblenden eines weiteren Fundes desselben Containers steht der frühere Grund schon im Feld, und Speichern ersetzt ihn für alle.
- **In der Datei eines Hosts** (`<agent>/_rosdock.yml`), von Hand:

  ```yaml
  ignore:
    containers:
      pihole:
        codes: [port.bypass]
        reason: DNS für das Heimnetz auf Port 53
    networks:
      backup_net:
        codes: [network.empty]
        reason: Nur während der nächtlichen Sicherung in Gebrauch
    volumes:
      alte_fotos:
        codes: [volume.orphaned]
        reason: Bleibt, bis die neue Foto-App einen Monat läuft
    files:
      wiki/config.example.yml:
        codes: [repo.secret]
        reason: Beispielwerte aus der Anleitung, kein echtes Passwort
  ```

  Eine Datei steht mit ihrem Pfad im Ordner des Hosts im Repo (höchstens 512 Zeichen). Übernehmen einer Datei mit Grund trotz Fund von gitleaks schreibt diesen Eintrag (D-161).

- **In der globalen Datei** (`_rosdock.yml`): `ignore.networks`, für ein Netz dieses Namens auf jedem Host, und `ignore.files`, mit dem Pfad ab der Wurzel des Repos, etwa `nas/wiki/config.example.yml` oder `notizen/alt.txt` für eine Datei außerhalb der Ordner der Hosts. Die Datei des Hosts geht vor. `ignore.volumes` ist dort nicht erlaubt: Ein Netz gleichen Namens, etwa `proxy`, wird oft absichtlich auf jedem Host angelegt, ein Volume aber hält die Daten eines Hosts, also wird je Host entschieden, ob es weg kann.
- **Am Container**, mit Labels in der Compose-Datei:

  ```yaml
  labels:
    rosdock.ignore: socket.mounted, container.privileged
    rosdock.ignore.reason: Sicherungsprogramm, braucht den Socket und alle Rechte
  ```

  Ein Label ohne `rosdock.ignore.reason` oder mit leerem Grund blendet nichts aus; der Fund sagt dann, dass der Grund fehlt (Parameter `ignore_reason_missing`, den jeder Fund eines Containers oder einer Route zu ihm haben kann). *Wieder zeigen* in der Oberfläche hebt kein Label auf; dafür das Label aus der Compose-Datei entfernen.

Was sich ausblenden lässt: die Funde von Containern, Netzen, Volumes und Dateien des Repos, und die von Routen über den Container, zu dem die Route führt (oder ihren Proxy, wenn das Ziel kein Container des Hosts ist). Die Funde der Einstellungen aller Hosts und die eines Hosts selbst (seine Uhr, der Stack-Ordner) lassen sich nicht ausblenden: Sie verschwinden erst, wenn die Ursache behoben ist.

Grenzen: höchstens 1 000 Einträge je Liste und Datei, höchstens 64 Codes je Eintrag. Ein Code besteht aus `a-z`, `0-9`, `.`, `_`, `-`, beginnt mit einem Buchstaben und hat höchstens 64 Zeichen; einen Code, den diese Version nicht kennt, nimmt rosdock an, damit eine Datei lesbar bleibt, wenn eine spätere Version einen Code streicht.

## Erwartete Ports: `rosdock.hostports`

Ein Container, der einen Port auf allen Adressen oder einer öffentlichen veröffentlicht, geht am Reverse Proxy vorbei (`port.bypass`) und auch an Firewalls wie ufw und firewalld, die Docker überspringt. Ist das gewollt, nennt das Label die Ports mit Grund; der Fund wird dann ein Hinweis:

```yaml
labels:
  rosdock.hostports: 53/udp, 53/tcp
  rosdock.hostports.reason: DNS für das Heimnetz
```

Einträge sind `port`, `port/proto`, `adresse:port` oder `adresse:port/proto` (ohne Protokoll `tcp`; `tcp`, `udp` oder `sctp`), durch Kommas getrennt. Ein Eintrag mit Adresse gilt nur für einen Port, der auf dieser Adresse veröffentlicht ist: `127.0.0.1:8080` deckt 8080 auf allen Adressen nicht ab. Ohne Grund zählt das Label nicht. Für einen Container im Netz des Hosts (`network_mode: host`) kennt Docker keine Ports: Dort erfährt rosdock nur aus dem Label, welche Ports er öffnet, und meldet einen Port, der für alle Adressen oder eine öffentliche eingetragen ist.

## Codes

Jede Tabelle nennt die Stufe, wann der Fund kommt, und die Parameter seines Textes; jeder Fund hat außerdem `object` und `host`.

### Container

| Code | Stufe | Wann | Parameter |
|---|---|---|---|
| `port.bypass` | Warnung, Hinweis, wenn jeder Port mit Grund in `rosdock.hostports` steht | Ein Container, der kein Reverse Proxy ist, veröffentlicht einen Port auf allen Adressen oder einer öffentlichen (nicht auf 127.0.0.1, einer LAN- oder VPN-Adresse). | `ports`, `expected`, `routed` (er hat auch eine Route), `reason` |
| `socket.public` | Fehler | Ein Container mit eingebundenem Docker-Socket veröffentlicht einen Port auf allen Adressen oder einer öffentlichen. | `ports` |
| `socket.host-network` | Warnung | Ein Container mit Docker-Socket läuft im Netz des Hosts. | – |
| `socket.mounted` | Warnung | Ein Container hat den Docker-Socket eingebunden (und keiner der beiden Fälle oben trifft zu). | `source` |
| `container.privileged` | Warnung | `privileged: true`. | – |
| `container.pid-host` | Warnung | `pid: host`. | – |
| `container.sys-admin` | Warnung | `cap_add` enthält `SYS_ADMIN` oder `ALL`. | `capability` |
| `container.stopped` | Warnung | Läuft nicht (exited, dead oder created), obwohl `restart` auf `always` oder `unless-stopped` steht, oder auf `on-failure` und der Exit-Code nicht 0 ist. Nicht für einen Container, den Sablier schlafen lässt. | `state`, `restart`, `exit_code` |
| `container.no-compose` | Hinweis | Mit `docker run` gestartet, nicht mit Docker Compose. | – |
| `egress.bypass` | Warnung | Der Container erreicht einen Ausgangs-Proxy, kommt aber auch direkt ins Internet (D-74). | `proxies` |
| `egress.offline` | Warnung | Ein Ausgangs-Proxy erreicht selbst das Internet nicht, obwohl der Host hinaus darf. | – |
| `extra-host.nowhere` | Warnung | Ein Eintrag in `extra_hosts` führt ins Leere: zu einer Adresse in einem Netz des Containers, unter der kein Container steht, oder, bei einem Container nur in internen Netzen, zu einer Adresse außerhalb davon oder zu `host-gateway` (D-124). Mit `network_mode: host` keine Prüfung. | `entries` |
| `extra-host.not-fixed` | Hinweis | Ein Eintrag in `extra_hosts` führt zu einem Container ohne feste Adresse; nach einem Neustart kann es eine andere sein. Ein Alias ist der bessere Weg (D-124). | `entries`, `targets` |
| `volume.unnamed` | Hinweis | Der Container speichert Daten in einem Volume, das Docker ohne Namen angelegt hat (64 Hexadezimalziffern), weil die Compose-Datei keines dafür nennt. Nach `docker compose down` startet der Container mit einem neuen, leeren Volume (D-159). | `count`, `destinations` (die Pfade im Container) |

### Volumes

| Code | Stufe | Wann | Parameter |
|---|---|---|---|
| `volume.orphaned` | Hinweis | Kein Container benutzt das Volume, weder ein laufender noch ein gestoppter (D-159). | – |
| `volume.project-gone` | Hinweis | Kein Container benutzt das Volume, und es gehört zu einem Compose-Projekt (Label `com.docker.compose.project`), von dem kein Container mehr da ist, oft nach dem Umbenennen des Stacks. Statt `volume.orphaned` (D-159). | `project` |

### Routen und Hosts

| Code | Stufe | Wann | Parameter |
|---|---|---|---|
| `route.open` | Fehler mit `internet.inbound: public`, sonst Warnung | Eine Route zu einem Dienst ist aus dem Internet ohne jeden Schutz erreichbar (D-119). Das Objekt ist der erste Hostname der Route mit ihrem ersten Pfad. | `proxy`, `container`, `target`, `port`, `hosts`, `paths`, `app_login` |
| `route.entrypoint-missing` | Warnung | Ein Router von Traefik nennt einen Entrypoint, den sein Proxy nicht genau so geschrieben hat (D-190). Traefik vergleicht die Namen genau: Hat der Router keinen seiner Entrypoints, schaltet Traefik ihn ab (404), sonst nutzt es ihn nur über die anderen. Nur, wenn rosdock alle Entrypoints des Proxys gelesen hat: aus seinen Flags oder seiner statischen Datei, keinen aus Variablen des Containers. Die Router einer Adresse ergeben einen Befund, abgeschaltet nur, wenn keiner von ihnen dort geht. Ein Host mit mehr als einem Traefik: Ein Entrypoint, den ein anderer hat, ist kein Befund, und ein Router, den einer abschaltet und ein anderer bedient, fällt beim ersten weg. Den eigenen Entrypoint `traefik` (:8080) zählt rosdock, wenn die API oder der REST-Provider ohne TLS laufen, oder Ping oder die Prometheus-Metriken auf ihrem Standard-Entrypoint. Das Objekt ist der erste Hostname der Route mit ihrem ersten Pfad. | `proxy` und `container` (des ersten Routers), `router` (einer oder mehrere), `entrypoints`, `like` (derselbe Name in anderer Schreibweise), `active`, `off`, `spelling` |
| `host.clock-skew` | Fehler | Die Uhr des Hosts geht mehr als 5 Minuten anders als die des Servers; der Server lehnt seine Nachrichten ab (D-84). | `seconds` |
| `stack.compose-file-missing` | Warnung | `compose_files` in der `_rosdock.yml` eines Stacks nennt eine Datei, die sein Ordner auf dem Host nicht hat (D-169); docker compose würde mit der Liste abbrechen. Objekt: diese `_rosdock.yml`. Nicht, solange die Liste der Dateien des Stacks abgeschnitten ist, und nicht für eine Datei in einem Ordner, den ein Container einbindet. | `stack`, `files` |
| `stack.compose-files-differ` | Hinweis | Der Stack läuft laut den Labels seiner Container mit anderen Compose-Dateien, als `compose_files` nennt, oder in anderer Reihenfolge (D-169). Objekt: die `_rosdock.yml` des Stacks. | `stack`, `files`, `listed` |
| `stack.files-entry-missing` | Warnung | `files` in der `_rosdock.yml` eines Stacks nennt eine Datei, die das Repo für den Stack nicht hat (D-177); ein Ausrollen übergeht den Eintrag. Objekt: diese `_rosdock.yml`. Nur, solange die Datei eines Stacks `files` nennt. | `stack`, `files` |
| `stacks.no-dir` | Hinweis | Der Stack-Ordner ist auf dem Host nicht in den Container von rosdock eingebunden, rosdock kann die Dateien der Stacks deshalb nicht lesen (D-150, D-159). Der Reiter *Stacks* zeigt die Zeilen zum Kopieren für die `compose.yaml` von rosdock. | `dir` |

### Sablier

Nur, solange die Integration an ist (*Einstellungen → Integrationen*), siehe [integrations.de.md](integrations.de.md).

| Code | Stufe | Wann | Parameter |
|---|---|---|---|
| `sablier.group-empty` | Warnung | Eine Route weckt über die Middleware von Sablier eine Gruppe, aber auf dem Host gehört kein Container mit `sablier.enable=true` dazu (D-148). Nur, wenn dieses Sablier auf demselben Host läuft. | `proxy`, `container`, `group` |
| `sablier.route-lost` | Warnung | Eine Route, die einen Container weckt, steht in den Labels dieses Containers, und `traefik.docker.allownonrunning=true` fehlt: Traefik vergisst die Route, solange der Container gestoppt ist (D-148). | `proxy`, `route` |
| `sablier.never-woken` | Hinweis | Ein Container hat `sablier.enable=true`, aber keine Route weckt ihn und keine Wachzeit startet ihn (D-148). Nur, wenn Sablier und Traefik auf dem Host laufen, kein anderer Proxy, und rosdock jede Middleware und Datei lesen konnte. | – |
| `sablier.label-invalid` | Warnung | Sablier kann ein Label des Containers nicht lesen, etwa `sablier.running-days`, und lässt es weg (D-159). | `labels` |

### dnsweaver

Nur, solange die Integration an ist.

| Code | Stufe | Wann | Parameter |
|---|---|---|---|
| `dnsweaver.no-reader` | Hinweis | Der Container hat Labels für dnsweaver, aber auf dem Host läuft kein dnsweaver (D-159). | `names` |
| `dns.missing` | Warnung | Der DNS-Server hat zweimal hintereinander geantwortet, dass es einen Namen nicht gibt: aus den Labels von dnsweaver oder aus einer Route eines Reverse Proxys (D-162, D-185). | `names`, `servers` |
| `dns.other-target` | Warnung | Der DNS-Server hat zweimal hintereinander geantwortet, dass so ein Name woanders hinführt als zum Ziel aus seinen Labels oder zur Zieladresse des Hosts (D-162, D-185). | `names`, `servers`, `answers` |
| `dns.missing-at-agent` | Warnung | Der DNS-Server des Systems eines Agenten hat zweimal hintereinander geantwortet, dass es so einen Namen nicht gibt; nur mit eingeschalteten Funden der Agenten (D-171). | `names`, `agents` |
| `dns.other-target-at-agent` | Warnung | Der DNS-Server des Systems eines Agenten hat zweimal hintereinander geantwortet, dass so ein Name woanders hinführt; nur mit eingeschalteten Funden der Agenten (D-171). | `names`, `agents`, `answers` |

### Netze und IP-Plan

Die Bereiche, Zwecke und das Altnetz kommen aus den Einstellungen `ip_plan.forbidden_cidrs`, `ip_plan.stack_cidr`, `ip_plan.purposes` und `ip_plan.legacy_network` (siehe [repository.de.md](repository.de.md)); eine Regel ohne ihre Einstellung schweigt. `network.empty`, `network.name` und `network.overlap` brauchen keine Einstellung. Das Netz des Hosts und Dockers eigene Netze (`bridge`, `host`, `none`) werden nie geprüft.

| Code | Stufe | Wann | Parameter |
|---|---|---|---|
| `network.empty` | Hinweis | Kein Container ist im Netz. | – |
| `network.name` | Warnung | Das Netz gehört zu einem Stack, heißt aber nicht `<stack>`, `<stack>_…` oder `<stack>-…`. Nicht für Hub-Netze und das alte gemeinsame Netz. | `project` |
| `network.forbidden` | Fehler | Ein Bereich des Netzes überschneidet einen verbotenen Bereich. | `subnet`, `forbidden`, `suggest` (nächstes freies /24 des Stack-Bereichs) |
| `network.outside-stack` | Warnung | Ein Stack-Netz liegt außerhalb des Stack-Bereichs und in keinem Zweck. | `subnet`, `stack_cidr`, `suggest` |
| `network.size` | Warnung | Ein Hub-Netz oder ein Stack-Netz im Stack-Bereich ist kein /24. | `subnet` |
| `network.overlap` | Fehler | Bereiche zweier Netze des Hosts überschneiden sich, IPv4 oder IPv6. | `subnet` (jeder Bereich des Netzes, der sich überschneidet), `networks` |
| `hub.pattern` | Warnung | Das Netz liegt im Bereich eines Zwecks mit `pattern`, sein Name passt aber nicht dazu. | `purpose`, `pattern` |
| `hub.not-internal` | Warnung | Ein Hub-Netz ist nicht `internal: true`. | `purpose` |
| `hub.missing` | Warnung | Der Hub-Container des Zwecks ist nicht in seinem Hub-Netz. | `purpose`, `hub` |
| `hub.stacks` | Warnung | Neben dem Hub ist mehr als ein Stack in einem Hub-Netz (mehr als zwei, wenn der Zweck keinen Hub hat). Reverse Proxys, Ausgangs-Proxys und Helfer aus dem Stack des Hubs zählen nicht. | `purpose`, `stacks` |
| `hub.number-twice` | Fehler | Zwei Netze eines Zwecks haben dieselbe Nummer. | `number`, `purpose`, `networks` |
| `hub.number-shared` | Fehler | Eine Nummer gehört zu mehreren Diensten. | `number`, `services` |
| `hub.service-numbers` | Warnung | Ein Dienst hat Hub-Netze mit verschiedenen Nummern. | `service`, `numbers` |

### Das Repo

gitleaks prüft jede Datei des Repos beim Commit der geltenden Einstellungen, also auch, was ein Commit vom Remote bringt, und jede Datei vor dem Übernehmen (D-132, D-161). Nur `.env`-Dateien, die ganz verschlüsselt sind, prüft es nicht. Keine Datei bleibt wegen ihres Namens oder ihrer Art aus. rosdock zeigt nie den Wert, nur Datei, Zeile und Regel. `gitleaks:allow` in einer Datei und eine `.gitleaksignore` blenden nichts aus: Stattdessen den Fund mit Grund ausblenden.

| Code | Stufe | Wann | Parameter |
|---|---|---|---|
| `repo.secret` | Fehler | Eine Datei im Repo enthält etwas, das wie ein Passwort, ein Token oder ein Schlüssel aussieht. Ein Fund je Datei; das Objekt ist der Pfad im Ordner des Hosts oder, für eine Datei außerhalb der Ordner der Hosts, ab der Wurzel des Repos. | `file`, `line`, `rule`, `more` (weitere Stellen in der Datei; 20 heißt mindestens 20) |
| `repo.unchecked` | Warnung | Eine Datei ließ sich nicht prüfen: Sie ist größer als 1 MB, ihr Name enthält Zeichen, die rosdock nicht annimmt, oder gitleaks scheitert an ihr, braucht zu lange oder zu viel Speicher. rosdock versucht es nach fünf Minuten noch einmal, danach erst, wenn sich ihr Inhalt ändert. Die anderen Dateien werden trotzdem geprüft. | `file` |

Ein Grund gilt für die ganze Datei, auch für ein Passwort, das später über den Remote hineinkommt. Erneutes Übernehmen der Datei fragt wieder.

### Schwellen der Metriken

Nur mit Schwellen unter `metrics` in der `_rosdock.yml` ([repository.de.md](repository.de.md#schwellen-der-metriken-m1)); ohne sie gibt es keine (D-174). Ein Fund kommt, wenn jeder Wert der letzten `threshold_minutes` (standardmäßig 5) über der Grenze liegt, ohne Lücke (länger als eineinhalb Messtakte und 10 Sekunden kein Wert; bei einem Container ist der Takt sein Fenster von 5 Minuten), bis zu einem Wert, der noch aktuell ist; einer, der schon da ist, bleibt nach einer Lücke, solange die Werte seitdem über der Grenze liegen, und ein unbekannter Wert, etwa der Platz von Docker nach einem Neustart des Agenten oder der Anteil eines Containers, dessen Speichergrenze entfernt wurde, zählt dabei als Lücke; er geht, wenn ein Wert wieder darunter liegt oder der Host drei Messtakte lang, mindestens 15 Minuten, keine neuen bekannten Werte geschickt hat. Über dem Fehler ist es ein Fehler, sonst über der Warnung eine Warnung. Der Fund nennt die Grenze, wie sie geschrieben ist, und die Minuten (das Wachstum nur die Grenze), nicht den Wert jetzt, der sich mit jeder Lieferung ändert: den zeigt der Reiter *Auslastung* des Hosts. Ein Fund eines Containers lässt sich wie jeder andere ausblenden; einer des Hosts nicht, dafür die Schwelle ändern, in den Einstellungen des Hosts unter *Schwellen der Metriken*.

| Code | Stufe | Wann | Parameter |
|---|---|---|---|
| `metrics.host-cpu` | Warnung oder Fehler, nach der Grenze | Die Container des Hosts nutzen zusammen mehr als `host_cpu_percent` aller CPUs. | `limit`, `minutes` |
| `metrics.host-memory` | Warnung oder Fehler, nach der Grenze | Die Container des Hosts nutzen zusammen mehr als `containers_memory_percent_of_host` seines Speichers. | `limit`, `minutes` |
| `metrics.container-memory` | Warnung oder Fehler, nach der Grenze | Das Mittel je 5 Minuten eines Containers liegt über `container_memory_percent_of_limit` seiner eigenen Speichergrenze. Nicht für einen Container ohne Grenze. Objekt ist der Container. | `limit`, `minutes` |
| `metrics.docker-disk` | Warnung oder Fehler, nach der Grenze | Images, Container, Volumes und Build-Cache belegen zusammen mehr als `docker_disk_bytes`. | `limit`, `minutes` |
| `metrics.docker-growth` | Warnung oder Fehler, nach der Grenze | Der Platz, den Docker belegt, ist gegenüber seinem Wert einen Tag davor (bis zu einer Stunde früher) um mehr als `docker_disk_growth_per_day_bytes` gewachsen; ohne einen solchen Wert, wie am ersten Tag eines Hosts, keiner. | `limit` |

### Einstellungen aller Hosts

Widersprüche zwischen den Dateien des Repos (D-94). Sie gehören zu keinem Host und lassen sich nicht ausblenden.

| Code | Stufe | Wann | Parameter |
|---|---|---|---|
| `machine.duplicate` | Fehler | Eine Maschine steht zweimal in `_rosdock.yml`; der erste Eintrag zählt. | `machine`, `first`, `second` |
| `machine.vmid_duplicate` | Warnung | Zwei Gäste einer Maschine haben dieselbe VMID. | `machine`, `vmid`, `first`, `second` |
| `machine.unknown` | Warnung | Ein Host nennt eine Maschine, die es nicht gibt. | `agent`, `machine` |
| `site.conflict` | Fehler | Ein Host steht bei einem anderen Standort als seine Maschine; der Standort der Maschine zählt. | `agent`, `site`, `machine`, `machine_site` |

## Anwendungen mit eigener Anmeldung

Eine offene Route zu einem dieser Images wird nicht „geschützt“: rosdock kann von außen nicht sehen, ob die Anmeldung eingeschaltet ist. Der Fund `route.open` schlägt dann vor, den Dienst mit dem Label `rosdock.auth: app` als *eigene Anmeldung* zu markieren; rosdock setzt es nie selbst (D-86, D-121). Die Liste steht fest im Code (`internal/server/routes/images.go`) und vergleicht das Repository des Images, ohne Registry bei Docker Hub und ohne Tag:

Vaultwarden (`vaultwarden/server`, `ghcr.io/dani-garcia/vaultwarden`), Nextcloud (`nextcloud`, `lscr.io/linuxserver/nextcloud`, `linuxserver/nextcloud`, `nextcloud/all-in-one`), Gitea (`gitea/gitea`), Forgejo (`codeberg.org/forgejo/forgejo`), GitLab (`gitlab/gitlab-ce`, `gitlab/gitlab-ee`), Synapse (`matrixdotorg/synapse`, `ghcr.io/element-hq/synapse`), authentik (`ghcr.io/goauthentik/server`), Authelia (`authelia/authelia`, `ghcr.io/authelia/authelia`), Keycloak (`quay.io/keycloak/keycloak`), Pocket ID (`ghcr.io/pocket-id/pocket-id`), ZITADEL (`ghcr.io/zitadel/zitadel`), Kanidm (`kanidm/server`), Immich (`ghcr.io/immich-app/immich-server`), Paperless-ngx (`ghcr.io/paperless-ngx/paperless-ngx`), Home Assistant (`homeassistant/home-assistant`, `ghcr.io/home-assistant/home-assistant`), Jellyfin (`jellyfin/jellyfin`, `lscr.io/linuxserver/jellyfin`), Plex (`plexinc/pms-docker`, `lscr.io/linuxserver/plex`), Grafana (`grafana/grafana`, `grafana/grafana-oss`), Portainer (`portainer/portainer-ce`, `portainer/portainer-ee`), Nginx Proxy Manager (`jc21/nginx-proxy-manager`), Uptime Kuma (`louislam/uptime-kuma`), Pi-hole (`pihole/pihole`), AdGuard Home (`adguard/adguardhome`), Linkwarden (`ghcr.io/linkwarden/linkwarden`), Mealie (`ghcr.io/mealie-recipes/mealie`), FreshRSS (`freshrss/freshrss`), Sonarr, Radarr, Prowlarr (`lscr.io/linuxserver/…`), Firefly III (`fireflyiii/core`), Hoarder und Karakeep (`ghcr.io/hoarder-app/hoarder`, `ghcr.io/karakeep-app/karakeep`), Open WebUI (`ghcr.io/open-webui/open-webui`), n8n (`n8nio/n8n`, `docker.n8n.io/n8nio/n8n`).

Eine Seite, die absichtlich öffentlich ist, wird mit `rosdock.auth: public` und einem Grund in `rosdock.auth.reason` markiert.

## Speicherung und Grenzen

Der Server hält die Funde in seiner Datenbank (Tabelle `findings`, D-120), mit der Zeit, zu der sie zuerst und zuletzt gesehen wurden; ein Fund, der bleibt, behält sein *zuerst gesehen*. *Zuletzt gesehen* eines unveränderten Fundes wird höchstens alle 15 Minuten neu geschrieben. Ein Host hat höchstens 5 000 Funde, die schlimmsten bleiben. Die Seite *Funde* listet höchstens 2 000 aktuelle und 2 000 ausgeblendete Funde; passen mehr, sagt sie es, und die Filter grenzen sie ein. Listen in Parametern nennen höchstens 12 Einträge und sagen, wie viele es mehr sind. Parameter enthalten nie ein Geheimnis: nur Namen, Adressen, Ports, Zahlen und Gründe, die für Menschen geschrieben sind.

Die API: `GET /api/findings` (alle Hosts, mit den Filtern `host`, `site`, `level`, `code`; `code` nimmt mehrere Codes mit Komma und eine Gruppe wie `socket.*`), `GET /api/hosts/{agent}/findings`, `POST /api/hosts/{agent}/findings/hide` und `/show` (siehe [architecture.de.md](architecture.de.md), 7.2).
