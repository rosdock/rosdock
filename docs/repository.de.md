# Das Repo und das Git-Remote

*English: [repository.md](repository.md)*

rosdock hält seine Konfiguration in einem Git-Repo auf dem Server, im Daten-Volume unter `repo/`. Jede Aktion in der Oberfläche oder der API, die die Konfiguration ändert, ist ein Commit. Nur der Server arbeitet mit Git; Agenten lesen und schreiben weder das Repo noch das Remote.

Ein Git-Remote ist freiwillig. Ohne Remote liegt das Repo nur im Daten-Volume; das Volume sichern. Mit Remote holt der Server Änderungen von dort und schiebt seine eigenen Commits dorthin: Das Remote hat eine Kopie, und die Konfiguration lässt sich auch dort ändern.

## Inhalt

rosdock schreibt und liest diese Dateien (Architektur 6.1, 6.2).

| Pfad | Inhalt | Geschrieben von |
|---|---|---|
| `_tasks/<kennung>.md` | eine Aufgabe: ein YAML-Kopf und der Text in Markdown, siehe [tasks.de.md](tasks.de.md) | rosdock, wenn eine Aufgabe angelegt, geändert, erledigt, wieder geöffnet oder gelöscht oder ein Schritt abgehakt wird; oder von Hand |
| `_agents/<agent>.pub` | der öffentliche Schlüssel eines angemeldeten Agenten (`rosdock1:…`, eine Zeile) | rosdock, beim Anmelden, Ersetzen und Sperren |
| `_rosdock.yml` | globale Einstellungen: `sites:` mit den Agenten, der `timezone` und den Maschinen jedes Standorts, `redact_patterns:` für alle Hosts, `machines:`, `ip_plan:`, `graph:`, `network_colors:`, `internet:`, `vpn_cidrs:`, `auth_providers:`, `ignore:` (Netze und Dateien), `registries:`, `updates:`, `changelogs:`, `update_commands:` | rosdock, wenn ein Agent mit Standort angelegt wird und wenn Standorte, Maschinen, der IP-Plan, der Netzplan, eine Farbe, die Routen-Einstellungen für alle Hosts oder einen Standort, die erlaubten Registries, die Update-Einstellungen, die Update-Befehle oder die Links zu Changelogs in der Oberfläche geändert werden; oder von Hand |
| `<agent>/_rosdock.yml` | Einstellungen eines Hosts: `mute:`, `redact_patterns:`, `timezone:`, `machine:`, `network_colors:`, `internet:`, `vpn_cidrs:`, `proxies:`, `auth_providers:`, `ignore:`, `access:`. Auch der eigene Host des Servers (`ROSDOCK_CORE_HOST_NAME`) hat so eine Datei, ohne `mute:` | rosdock, wenn ein Agent in der Oberfläche stummgeschaltet wird, eine Maschine, eine Farbe oder Routen-Einstellungen für diesen Host bekommt oder ein Fund dieses Hosts ausgeblendet oder wieder gezeigt wird oder sein Zugang geändert wird; oder von Hand |

```yaml
# _rosdock.yml
sites:
  home:
    agents: [nas, pi]
    timezone: Europe/Berlin     # IANA-Name; die Hosts des Standorts zeigen ihre Zeiten darin
redact_patterns: ['*apikey*']   # verdeckt auf allen Hosts weitere Werte, zusätzlich zu den eingebauten
```

```yaml
# nas/_rosdock.yml
mute:
  until: 2027-01-15T18:00:00Z   # RFC 3339, höchstens ein Jahr voraus
  reason: Rack wird umgebaut
redact_patterns: [dsn]          # zusätzlich zu den globalen, für diesen Host
timezone: Europe/Lisbon         # gilt vor der des Standorts
```

`redact_patterns` sind Namen von Umgebungsvariablen, Labels oder Argumenten, mit `*` und `?`, ohne Rücksicht auf Groß- und Kleinschreibung (höchstens 64 pro Datei). Sie können die eingebauten Muster (`*password*`, `*secret*`, `*token*`, `*key*`, `*auth*users*`) nur ergänzen; Werte von Umgebungsvariablen sind immer verdeckt. Ein Host bekommt neue Muster sofort und schickt alles noch einmal, von ihnen verdeckt.

`timezone` bestimmt die Zone der Ansicht „Host“ in der Oberfläche (Auftrag 8.1). Ohne sie nimmt die Oberfläche die UTC-Abweichung, die Docker für den Host meldet, angezeigt als `UTC+01:00`.

### Standorte und Maschinen (A4.2)

```yaml
# _rosdock.yml
sites:
  home:
    agents: [pi]                # Hosts ohne Maschine
    machines:
      pve1:                     # eine Maschine des Standorts
        guests:                 # Gäste ohne rosdock (höchstens 200)
          - {name: opnsense, kind: vm, vmid: 100}
machines:
  nuc:
    site: office                # eine Maschine außerhalb von sites nennt ihren Standort oder keinen
```

```yaml
# nas/_rosdock.yml
machine: {name: pve1, kind: lxc, vmid: 105}   # kind: vm, lxc oder bare-metal; VMID 100 bis 999999999
```

Der Standort eines Hosts kommt von seiner Maschine; ein Host ohne Maschine bekommt ihn aus `sites.<standort>.agents`. Beides wird in den Einstellungen des Hosts (Zahnrad auf seiner Seite, *Standort und Maschine ändern*), über die API oder hier gesetzt, nie vom Agenten: Er hat dafür keine Variable und schickt nichts, was ihn ändert; ein kompromittierter Agent kann sich also nicht in den Rahmen anderer Maschinen-Tokens verschieben (D-93). Ein Host, der an einem anderen Standort steht als seine Maschine, erscheint mit einem Hinweis am Standort der Maschine und zählt für den Rahmen keines Maschinen-Tokens (D-98). Eine Maschine kommt nach `machines:`, wenn sie in der Oberfläche angelegt wird, und bleibt beim Ändern, wo sie steht; eine Maschine, die Hosts noch nennen, lässt sich nicht löschen. Namen von Maschinen und Standorten folgen der Regel `a-z`, `0-9`, `_`, `-`, höchstens 63 Zeichen, am Anfang ein Buchstabe oder eine Ziffer; höchstens 500 Maschinen.

Gäste mit rosdock erscheinen von selbst bei ihrer Maschine; die anderen werden von Hand eingetragen. rosdock zählt die Last der Gäste nicht zusammen: Ein LXC-Container ohne lxcfs meldet Speicher und Prozessoren der ganzen Maschine, eine Summe würde sie mehrfach zählen.

### IP-Plan, Netzplan und Farben (A4.2)

```yaml
# _rosdock.yml
ip_plan:
  purposes:                     # höchstens 16; mit pattern zuerst, dann die Reihenfolge
    - name: web
      label: Web (Traefik)      # höchstens 40 Zeichen
      cidr: 10.20.0.0/16        # IPv4, /16 bis /23; Nummer n ist das n-te /24 des Bereichs
      pattern: '{service}_web'  # Netznamen, {service} genau einmal; ohne Angabe {service}_<name>
      hub: traefik              # der Container, der in jedem Netz des Zwecks hängt
      color: '#2E86AB'          # ohne Angabe eine Farbe der Palette
  stack_cidr: 172.30.0.0/16     # /14 bis /24; Stack-Netze bekommen das nächste freie /24
  stack_reserved_cidrs: [172.30.0.0/24]
  forbidden_cidrs: [192.168.0.0/16]
  legacy_network: proxy         # das alte flache Netz, das Container für Hub-Netze verlassen
graph:
  collapse_networks_at: 10      # ein Container mit mehr Netzen faltet seine Chips
  lines_max_members: 0          # Netze mit mehr Mitgliedern zeichnen ihre Linien nur bei Auswahl; 0: immer
network_colors:
  backup_net: '#7B4FA0'         # für alle Hosts
```

```yaml
# nas/_rosdock.yml
network_colors:
  monitoring_default: '#117864' # nur für diesen Host; gilt vor der globalen
```

Ein Netz gehört zu einem Zweck, wenn eines seiner IPv4-Subnetze im Bereich des Zwecks liegt; hat der Zweck ein `pattern`, muss auch der Name passen. Passen mehrere, gehen Zwecke mit `pattern` denen ohne vor, und innerhalb jeder Gruppe entscheidet die Reihenfolge der Liste. Die Nummer eines Hub-Netzes zählt in /24-Schritten ab dem Anfang des Bereichs, ab 1 (D-95). Listen von Bereichen haben höchstens 64 Einträge, `network_colors` höchstens 1 000 je Datei. Die Farbe eines Netzes kommt der Reihe nach aus `network_colors` des Hosts, den globalen `network_colors`, dem Label `rosdock.color` des Netzes, seinem Zweck und der Palette.

Diese Einstellungen ersetzen die Umgebungsvariablen `ROSDOCK_NET_*`, `ROSDOCK_UI_COLLAPSE_NETWORKS_AT_COUNT` und `ROSDOCK_UI_LINES_MAX_MEMBERS` der alten Version (D-92). Sie werden unter *Einstellungen → IP-Plan und Netzplan* bearbeitet, die Farben im Netzplan; jede Änderung ist ein Commit und ein Eintrag im Protokoll und wirkt sofort.

### Routen und Internet (A4.3.1)

```yaml
# _rosdock.yml
internet:
  outbound: proxy             # direct, proxy (nur über HTTP_PROXY) oder none
vpn_cidrs: [10.8.0.0/24]      # Bereiche eines VPN neben Tailscale
auth_providers:               # eigene Login-Dienste, die rosdock nicht kennt
  my-sso:
    kind: login               # login, basic, ip-allowlist, mtls oder custom
    match:                    # mindestens eine der drei Listen
      traefik_middlewares: [sso@file]
      forward_auth_urls: ['http://sso:9000/verify']
      images: [example/sso]
sites:
  home:
    agents: [nas]
    internet:
      inbound: forwarded      # public, forwarded (Portweiterleitung im Router) oder none
```

```yaml
# nas/_rosdock.yml
internet: {inbound: none}
proxies:                      # nur, wenn das Image es nicht verrät
  traefik:
    kind: traefik             # traefik, caddy, nginx-proxy, swag, cloudflared, npm oder none: kein Proxy
    entrypoints: {websecure: internet, wg: vpn}   # internet, lan, vpn oder local
```

`internet` sagt, wie ein Host aus dem Internet erreichbar ist und wie seine Container ins Internet kommen (D-66). Je Richtung gewinnt die Datei des Hosts vor seinem Standort und der Standort vor der globalen Datei; ohne Angabe nimmt rosdock vorsichtig `public` und `direct` an: Eine offene Route gilt dann als aus dem Internet erreichbar. Die `vpn_cidrs` aller Ebenen gelten zusammen (höchstens 64 je Datei). Ein Eintrag in `auth_providers` in der Datei eines Hosts ersetzt den globalen mit gleichem Namen. Namen von Login-Diensten folgen der Regel für Standortnamen.

Diese Einstellungen ändern nur, wie Routen bewertet und gezeigt werden, nie eine Regel von rosdock (D-92). Sie werden unter *Einstellungen → Routen und Internet*, auf der Seite eines Standorts und im Reiter *Routen* eines Hosts geändert; jede Änderung ist ein Commit und ein Eintrag im Protokoll (`settings.routes.changed`) und gilt sofort.

**Dateien von Proxys.** rosdock liest die Konfiguration eines Proxys (dynamische Dateien von Traefik, Caddyfile, `config.yml` von cloudflared, Dateien von nginx-proxy und SWAG) aus dem Repo, zum Commit der geltenden Einstellungen (D-63, D-116). Der Stack-Ordner eines Proxys kommt aus seinem Compose-Label `com.docker.compose.project.working_dir`; ein Bind-Mount unterhalb des übergeordneten Ordners entspricht demselben Pfad unter `<agent>/` im Repo. Beispiel: `/opt/docker/traefik/dynamic` auf dem Host ist `nas/traefik/dynamic` im Repo. rosdock liest nie eine Datei, in deren Pfad ein Teil mit `_` beginnt (rosdocks eigene Dateien und Secrets), und nie eine Datei, deren Name mit `.env` beginnt oder darauf endet (`.env`, `.env.local`, `x.env`, `.envrc`); höchstens 64 Dateien je Proxy, jede höchstens 1 MiB. Ein Mount außerhalb des Stack-Verzeichnisses bleibt *nicht ausgewertet*.

**IP-Filter.** Bei einer Middleware `ipAllowList` (oder `ipWhiteList`) von Traefik, aus Labels oder einer dynamischen Datei, liest rosdock `sourceRange` und schränkt ein, wie weit die Route reicht: auf den weitesten ihrer Bereiche. Nur LAN-Bereiche machen sie zu *LAN*, VPN-Bereiche (Tailscale und `vpn_cidrs`) zu *VPN* (D-139). Der Einstiegspunkt bleibt daneben sichtbar. rosdock schränkt nur ein, wo der Filter die Adresse des Besuchers prüft, und bleibt mit einem Hinweis bei *Internet*, wenn der Filter `ipStrategy` nutzt (die Adresse aus `X-Forwarded-For`), wenn ein Tunnel die Anfragen bringt, wenn sich ein Bereich nicht lesen lässt oder wenn ein Bereich ein Docker-Netz des Hosts überschneidet oder rosdock diese Netze nicht kennt: Anfragen, die Docker weiterreicht (etwa von einem IPv6-Besucher über docker-proxy) oder die über einen anderen Container kommen, tragen eine solche Adresse. Erlaube nur die Bereiche deines Heimnetzes, etwa `192.168.1.0/24`, nicht ganz `172.16.0.0/12`. Eine Weiterleitung außerhalb von Docker, die Anfragen aus dem Internet mit einer privaten Absenderadresse abliefert (frp, rathole, ein VPS, der über WireGuard weiterleitet, Tailscale Funnel, rootless Docker), sieht rosdock nicht: Bei so einem Aufbau stimmt *LAN* nicht, und die Route ist weiter aus dem Internet erreichbar. IP-Filter von Caddy und nginx werden erkannt, ihre Bereiche noch nicht gelesen.

### Ausgeblendete Funde (A4.3.2)

```yaml
# _rosdock.yml
ignore:
  networks:                   # für ein Netz dieses Namens auf jedem Host
    backup_net:
      codes: [network.empty]
      reason: Nur während der nächtlichen Sicherung in Gebrauch
```

```yaml
# nas/_rosdock.yml
ignore:
  containers:
    pihole:
      codes: [port.bypass]    # Codes von Funden, siehe findings.de.md
      reason: DNS für das Heimnetz auf Port 53
  networks:
    iot_net:
      codes: [network.forbidden]
      reason: Die Kameras erwarten diesen Bereich
```

`ignore` blendet Funde absichtlich aus, jeder Eintrag mit seinen Codes und einem Grund, der Pflicht ist (höchstens 500 Zeichen in einer Zeile; D-118). `containers` und `volumes` gibt es nur in der Datei eines Hosts; `files` nennt Dateien mit einem Fund von gitleaks; für ein Netz geht der Eintrag des Hosts dem globalen vor. Ein ausgeblendeter Fund bleibt in einer eigenen Liste sichtbar. *Ausblenden* und *Wieder zeigen* an einem Fund in der Oberfläche schreiben diese Einträge, jedes Mal als Commit und Eintrag im Protokoll (`finding.hidden`, `finding.shown`). Die Codes, die Labels `rosdock.ignore` und `rosdock.hostports` an einem Container und die Grenzen stehen in [findings.de.md](findings.de.md).

### Image-Updates (A4.4)

```yaml
# _rosdock.yml
registries:                   # die Registries, die rosdock fragen darf; ohne den Schlüssel die neun der Standardliste
  - docker.io
  - ghcr.io
  - registry.example.com:5000
updates:
  check_interval_hours: 12    # 0 schaltet die Prüfung ab; höchstens 720 (Vorgabe 24)
  request_pause_seconds: 10   # Pause zwischen zwei Anfragen an dieselbe Registry, 1 bis 300 (Vorgabe 10)
  stale_after_days: 365       # "lange ohne Update", 0 = aus, höchstens 3650 (Vorgabe 180)
  platform: linux/arm64       # für das Baudatum einer Basis; leer: die des Hosts
  check_at: "03:00"           # wahlweise: Runden beginnen zu dieser Uhrzeit, in TZ (D-166)
changelogs:                   # Links zu Changelogs nach Image-Namen; die erste passende Regel gilt
  - image: ghcr.io/immich-app/*
    url: https://github.com/immich-app/immich/releases
  - image: nginx
    url: https://nginx.org/en/CHANGES
update_commands:              # eigene Update-Befehle; eine Regel geht dem Label vor
  - stack: immich
    command: ssh admin@192.168.1.5 ./update-immich.sh
```

Die vier Schlüssel gibt es nur in der globalen Datei. `registries` nennt die Registries, die rosdock nach neueren Images fragen darf, mit Namen und vielleicht einem Port, kleingeschrieben, höchstens 64 (D-75). Ohne den Schlüssel gilt die Standardliste der alten Version; eine leere Liste erlaubt keine. rosdock schreibt die Liste sortiert; wer in der Oberfläche die Standardliste speichert, nimmt den Schlüssel wieder heraus, ebenso beim Speichern der Vorgaben von `updates`. `changelogs` gibt Images ohne eigenes Label `rosdock.changelog` den Link zu ihrem Changelog; eine Regel geht der Release-Seite aus `org.opencontainers.image.source` vor (D-139): `image` ist ein Name ohne Tag in Kleinbuchstaben, `*` steht für beliebige Zeichen außer `/`, `?` für eines, `nginx` meint `docker.io/library/nginx`; `url` ist eine Adresse mit `http` oder `https` ohne Zugangsdaten, höchstens 512 Zeichen; höchstens 128 Regeln, kein Muster doppelt; eine leere Liste nimmt den Schlüssel heraus. `update_commands` gibt einem Stack, einem Container oder den Containern eines Images einen eigenen Befehl statt des Compose-Befehls (D-141): genau eines von `stack`, `container` und `image` (ein Muster wie bei `changelogs`), dazu wahlweise `host`; `command` ist eine Zeile mit höchstens 1024 Zeichen; höchstens 128 Regeln, kein Ziel doppelt auf demselben Host; rosdock zeigt und kopiert den Befehl, ausgeführt wird er nie von rosdock. Alle vier werden unter *Einstellungen → Registries und Updates* gepflegt, jedes Mal als Commit und Eintrag im Protokoll (`settings.registries.changed`, `settings.updates.changed`, `settings.changelogs.changed`, `settings.update_commands.changed`). Was rosdock prüft, die Labels und die Regeln für die Anfragen stehen in [updates.de.md](updates.de.md).

Ein Schlüssel, den die laufende Version noch nicht kennt, wird mit seiner Zeile abgelehnt. Eine Einstellungsdatei, die sich nicht lesen lässt, behält ihren letzten gültigen Inhalt; das Problem steht in der Oberfläche und im Protokoll. Beim Ändern einer Datei behält rosdock Kommentare und die Reihenfolge der Schlüssel; die Einrückung wird zu 2 Leerzeichen.

Jeder Commit nennt, wer ihn ausgelöst hat: Autor ist der Benutzer aus der Oberfläche (`<name>@rosdock.invalid`) oder `api:<name des tokens>` (der Name, nie das Token), Committer ist `rosdock-bot`. Die Nachricht steht in der Sprache von `ROSDOCK_REPO_COMMIT_LANGUAGE` und endet mit den Trailern `Rosdock-Action` und `Rosdock-Trigger`.

### Schwellen der Metriken (M1)

```yaml
# _rosdock.yml
metrics:
  threshold_minutes: 5        # 1 bis 1440 Minuten (standardmäßig 5)
  thresholds:
    container_memory_percent_of_limit: { warning: 90, error: 98 }
    containers_memory_percent_of_host: { warning: 80, error: 90 }
    host_cpu_percent: { warning: 85, error: 95 }
    docker_disk_bytes: { warning: 200GB }
    docker_disk_growth_per_day_bytes: { warning: 20GB, error: 50GiB }
sites:
  home:
    agents: [nas]
    metrics:
      thresholds:
        host_cpu_percent: { warning: 95 }   # für die Hosts des Standorts: nur eine Warnung
```

```yaml
# nas/_rosdock.yml
metrics:
  threshold_minutes: 15
  thresholds:
    docker_disk_bytes: {}     # für diesen Host aus
```

`metrics` gibt es auf jeder Ebene: in der globalen Datei, bei einem Standort unter `sites` und in der Datei eines Hosts (D-174). Jede Schwelle und `threshold_minutes` kommen von der genauesten Ebene, die sie schreibt, dem Host, dann seinem Standort, dann der globalen Datei; ein Eintrag ersetzt den darüber als Ganzes, der Standort oben hat also keinen Fehler für die CPU, und `{}` schaltet eine Schwelle ab; ein leerer Eintrag (`host_cpu_percent:` ohne etwas danach) zählt wie überall in der Datei als fehlend, die Schwelle darüber bleibt also. Anteile sind Zahlen über 0 und unter 100; Größen sind eine Zahl immer mit ihrer Einheit, `B`, `kB`, `MB`, `GB`, `TB` (Potenzen von 1000, wie Docker sie zeigt) oder `KiB`, `MiB`, `GiB`, `TiB` (Potenzen von 1024), höchstens ein Leerzeichen vor der Einheit; `warning` muss unter `error` liegen. Ohne den Schlüssel gibt es keine Schwellen. Sie werden unter *Einstellungen → Schwellen der Metriken* (alle Hosts), auf der Seite eines Standorts und in den Einstellungen eines Hosts (*Schwellen der Metriken*) geändert; jede Änderung ist ein Commit und ein Eintrag im Protokoll (`settings.thresholds.changed`) und gilt sofort. Das Formular schreibt Anteile als Zahl und Größen als Text mit Einheit; was es nicht setzt, lässt es weg, ein leeres Feld ist dort also keine Stufe, und eine Schwelle von oben hat keinen Eintrag. Was jede Schwelle misst, steht in [metrics.de.md](metrics.de.md#schwellen), die Funde, die sie ergibt, in [findings.de.md](findings.de.md#schwellen-der-metriken).

### Stacks (B1)

| Pfad | Inhalt | Geschrieben von |
|---|---|---|
| `<host>/<stack>/…` | die Dateien eines Stacks, mit denselben Pfaden wie in seinem Ordner auf dem Host | rosdock, wenn du den Stack oder eine Datei davon übernimmst; oder von Hand |
| `<host>/<stack>/.rosdockignore` | Dateien des Hosts, die absichtlich draußen bleiben | rosdock, mit *Ignorieren*; oder von Hand |
| `<host>/<stack>/_rosdock.yml` | Einstellungen des Stacks: `compose_files` | rosdock, wenn du eine Compose-Datei benennst; oder von Hand |
| `_archive/<host>/<stack>/…` | ein entfernter Stack, mit seinen Dateien so aufbewahrt, wie sie waren (die `.env` weiter verschlüsselt); mit angehängtem Datum, wenn das Archiv den Namen schon hat. Er zählt für keinen Host | rosdock, wenn du einen Stack ins Archiv entfernst und wenn du einen Archiveintrag endgültig löschst |

**Übernehmen** kopiert Dateien vom Host ins Repository; auf dem Host ändert sich nichts. Auf der Seite eines Stacks listet *Ins Repo übernehmen* seine Dateien auf. Compose-Dateien, Dockerfiles, einzeln eingebundene Dateien und `.env`-Dateien sind schon gewählt, andere kleine Textdateien werden angeboten. Jedes Übernehmen ist ein Commit mit deinem Namen und ein Eintrag im Protokoll (`stack.adopted`). *Alle Stacks ins Repo übernehmen* im Reiter *Stacks* eines Hosts macht das für jeden Stack, der nicht im Repository ist, mit je einem Commit.

- **`.env`-Dateien** kommen nur verschlüsselt hinein ([unten](#verschlüsselte-env-dateien-b3)): `.env`, Namen, die auf `.env` enden, wie `db.env`, und Varianten wie `.env.production` oder `.env.local`. Vorlagen wie `.env.example` kommen lesbar hinein, sie enthalten keine Passwörter; alte Kopien wie `.env.bak` bleiben auf dem Host. Ohne Schlüssel bleiben sie draußen, und rosdock sagt es. `ROSDOCK_SECRETS_REPO_MODE` ändert das: `off` lässt sie immer weg, `plaintext` legt sie lesbar ab, nur für Tests.
- **Andere Dateien mit Passwörtern**, etwa private Schlüssel, bleiben auf dem Host. Ebenso Dateien über 256 KB und Dateien, deren Name im Repository eine eigene Bedeutung hat: `.sops.yaml`, `.sops.yml`, `.gitattributes`, `.gitmodules`, `.rosdockignore` und `_rosdock.yml`.
- **Passwörter in anderen Dateien:** Bevor etwas hineinkommt, prüft [gitleaks](https://github.com/gitleaks/gitleaks) jede Datei, die lesbar wäre. Findet es etwas, wird noch nichts übernommen, und du entscheidest je Datei: das Passwort als Secret übernehmen, die Datei weglassen oder sie mit Grund übernehmen. Der Grund blendet den Fund `repo.secret` aus ([findings.de.md](findings.de.md)). *Alle Stacks ins Repo übernehmen* überspringt so einen Stack und nennt ihn.
- **Als Secret:** In einer Compose-Datei neben der `.env` des Stacks kann das Passwort verschlüsselt in diese `.env` wandern. In der Compose-Datei im Repository steht an seiner Stelle dann `${DB_PASSWORD}`, und Docker Compose setzt beim Start den Wert aus der `.env` ein. Den Namen wählst du; rosdock schlägt einen aus dem Schlüssel vor, etwa `POSTGRES_PASSWORD`. Das braucht den Schlüssel der Verschlüsselung; eine `.env`, die auf dem Host liegt, kommt mit. rosdock lehnt ab, wenn dasselbe Passwort noch an einer anderen Stelle steht, etwa in einem Healthcheck oder in einer anderen Datei des Stacks, oder wenn ein Dienst die `.env` einliest, zum Beispiel mit `env_file`, weil das Passwort dann in seinen Container käme; das gilt auch für Dateien, die du später übernimmst. Jede Compose-Datei des Stacks auf dem Host muss mit, weil Compose auch sie liest. Auf dem Host ändert sich bis zum Ausrollen nichts: Dort steht das Passwort weiter in der Datei, und die Seite des Stacks zeigt die Datei als gleich, mit einem Hinweis. `<host>/_rosdock.yml` nennt unter `moved_secrets` die verschobenen Namen, nie ihre Werte. Übernimmst du später die `.env` des Hosts noch einmal, bleiben die verschobenen Passwörter darin, auf die eine Datei des Stacks noch verweist. Solange die `.env` ein verschobenes Passwort hält, lehnt rosdock jede Compose-Datei ab, die die `.env` einliest, auch bei späteren Übernahmen.
- **In Konfigurationsdateien:** Dasselbe geht in einer YAML-Datei (`.yml`, `.yaml`), die ein Dienst des Stacks als Volume einbindet, etwa `./config/app.yml:/etc/app.yml:ro`, auch in einem Unterordner. In der Datei im Repository steht dann `${DB_PASSWORD}`. Docker Compose setzt in so einer Datei nichts ein: Das macht rosdock, wenn es den Stack ausrollt, und zwar nur für die Namen, die es selbst verschoben hat. Kopierst du die Datei selbst aus dem Repository auf einen Host, steht darin nur `${DB_PASSWORD}`. Andere Formate wie JSON oder TOML gehen noch nicht: Lass so eine Datei weg oder übernimm sie mit Grund.
- **Später, am Fund:** Eine Compose- oder Konfigurationsdatei, die schon mit einem Passwort im Repository liegt, etwa mit Grund übernommen, hat an ihrem Fund `repo.secret` unter *Funde* den Knopf *Als Secret übernehmen*. Es gelten dieselben Prüfungen, an den Dateien des Stacks im Repository; die Datei muss eine sein, die der letzte Scan des Hosts als Compose-Datei direkt im Ordner des Stacks nennt oder als YAML-Datei, die ein Dienst einbindet, und eine `.env`, die auf dem Host liegt, muss schon im Repository sein. Konnte dieser Scan nicht alle Dateien des Stacks auflisten, weil in seinem Ordner oder im Stack-Ordner des Hosts zu viel liegt, wird nichts verschoben: Dann weiß rosdock nicht, welche Dateien Docker Compose und die Dienste lesen. Dasselbe gilt beim Übernehmen eines Stacks. Der Commit ändert nur das Repository und schreibt `stack.secret.moved` ins Protokoll. Das alte Passwort bleibt im Verlauf des Repositorys lesbar: Ändere es danach.

Später vergleicht die Seite des Stacks beide Seiten. Eine Datei, die es nur auf dem Host gibt, hat die Knöpfe *Ins Repo* und *Ignorieren*; eine Datei, die abweicht, hat *Fassung vom Host nehmen*.

**Compose-Dateien eines Stacks.** rosdock kennt die Compose-Dateien eines Stacks aus den Labels seiner Container, aus `COMPOSE_FILE` in seiner `.env` und aus den Namen, nach denen Compose selbst sucht, etwa `compose.yaml`. Eine Compose-Datei, die du nur mit `docker compose -f` benutzt und deren Name nach Passwörtern klingt (etwa `credentials.yaml`), erkennt rosdock nicht, solange der Stack nicht läuft, denn eine solche Datei öffnet es nie. Die Seite des Stacks fragt dann nach, und *credentials.yaml ist eine Compose-Datei* schreibt `compose_files` in die `_rosdock.yml` des Stacks; beim Übernehmen macht ein Häkchen dasselbe im selben Commit. Die Liste beginnt mit den Dateien, mit denen Compose den Stack jetzt startet, die neue kommt ans Ende; prüfe die Reihenfolge, sie ist die von `-f`. Steht der Schlüssel da, sind die Dateien der Liste die Compose-Dateien des Stacks; die Prüfungen, bevor ein Passwort verschoben wird (oben), zählen weiter auch jede Datei, die der Host als Compose-Datei nennt. Eine Datei der Liste, die auf dem Host fehlt, ist ein Fund (`stack.compose-file-missing`), ebenso ein Stack, der mit anderen Dateien läuft (`stack.compose-files-differ`). Das Protokoll schreibt `stack.compose_files`.

```yaml
# nas/app/_rosdock.yml
compose_files:
  - compose.yaml
  - credentials.yaml
```

```
# nas/wiki/.rosdockignore: je Zeile ein Pfad oder Muster
notizen.txt
*.log
backup/
```

Ein Muster wird mit dem Pfad im Ordner des Stacks verglichen. `*` steht für beliebige Zeichen außer `/`, `?` für eines; ein Ordner steht für alles darin. Zeilen, die mit `#` beginnen, sind Kommentare. Es zählen höchstens 500 Zeilen. Eine Datei, die im Repository liegt, wird auch dann verglichen, wenn eine Zeile sie nennt.

**Der Verlauf eines Repositorys.** rosdock prüft die Dateien, wie sie jetzt sind, nicht frühere Commits. Verbindest du ein Repository, das es schon vorher gab, prüfe seinen Verlauf einmal auf deinem eigenen Rechner, in einem Klon davon:

```sh
gitleaks git --redact .
```

Ein Passwort, das dort auftaucht, kennt jeder, der das Repository lesen kann: Ändere es.

### Verschlüsselte `.env`-Dateien (B3)

| Pfad | Inhalt | Geschrieben von |
|---|---|---|
| `*.env` und Varianten wie `.env.production` oder `db.env.local`, in jedem Ordner; keine Vorlagen wie `.env.example` | Variablen und Passwörter, verschlüsselt mit [sops](https://getsops.io) und [age](https://age-encryption.org): Die Namen bleiben lesbar, die Werte nicht | rosdock, oder du mit `sops` |
| `.sops.yaml` | die öffentlichen Schlüssel aller, die entschlüsseln können | rosdock, beim Einrichten der Verschlüsselung und wenn ein Schlüssel dazukommt oder wegfällt |
| `.gitattributes` | `*.env diff=sopsdiffer`, für lesbare Unterschiede auf dem eigenen Computer | rosdock, beim Einrichten der Verschlüsselung |

**Einmal einrichten,** unter *Einstellungen → Verschlüsselung*:

1. *Schlüssel erzeugen*. rosdock legt ihn als `keys/age.key` ins Daten-Volume.
2. Eine Kopie sichern. Dieser Befehl auf dem Server zeigt den Schlüssel; die Zeile, die mit `AGE-SECRET-KEY-PQ-1` beginnt, kommt in deinen Passwort-Manager:

   ```sh
   docker exec rosdock-server rosdock-server age-key show
   ```

3. *Ich habe den Schlüssel gesichert*. Erst jetzt verschlüsselt rosdock. Ohne Kopie hieße ein kaputter Server, dass niemand die Passwörter je wieder lesen kann.

**Ein Notfallschlüssel** ist ein zweiter Schlüssel, der alles entschlüsseln kann, zum Beispiel wenn der Server weg ist. `docker exec rosdock-server rosdock-server age-key new` gibt ein Paar aus: Die private Hälfte kommt in deinen Passwort-Manager, die öffentliche (`age1pq1…`) auf die Seite. rosdock verschlüsselt jede Datei neu, auch für ihn. Schlüssel der älteren Art (`age1…` ohne `pq`, `ssh-…`) lehnt rosdock ab, weil künftige Quantencomputer sie knacken könnten.

**Wird ein Schlüssel entfernt,** verschlüsselt rosdock jede Datei neu, ohne ihn und mit einem neuen Datenschlüssel. Wer den Schlüssel hatte, hat die alten Passwörter vielleicht gelesen und kann alte Fassungen im Verlauf weiter lesen: Ändere die wichtigen. Dateien, die rosdock nicht lesen kann, nennt es danach; wer sie vorher öffnen konnte, kann es weiterhin.

**Dateien, die im Repo lesbar sind,** stehen auf derselben Seite, mit einem Knopf, der sie verschlüsselt. Die lesbare Fassung bleibt im Verlauf des Repos, deshalb danach die Passwörter darin ändern. Vorlagen wie `.env.example` oder `.env.local.sample`, Kopien wie `.env.bak` und Dateien in einem anderen Format wie `.env.json` werden nie verschlüsselt.

**Auf dem eigenen Computer** brauchst du sops 3.12 oder neuer und einen privaten Schlüssel, den rosdock kennt, in `~/.config/sops/age/keys.txt` (Windows: `%AppData%\sops\age\keys.txt`, macOS: `~/Library/Application Support/sops/age/keys.txt`). `sops edit nas/shop/.env` öffnet die Datei in deinem Editor und verschlüsselt sie beim Speichern wieder. sops erkennt das Format am Ende des Namens, bei einer Variante wie `.env.production` sag es deshalb dazu: `sops edit --input-type dotenv --output-type dotenv nas/shop/.env.production`, ebenso bei `sops encrypt`. Ohne das schreibt sops eine Datei in einem anderen Format, die rosdock als lesbar zählt. Für lesbare Unterschiede in `git diff`, einmal je Klon:

```sh
git config diff.sopsdiffer.textconv "sops decrypt --input-type dotenv --output-type dotenv"
```

`.gitattributes` nennt nur `*.env`, weil eine Vorlage wie `.env.example` nicht verschlüsselt ist. Für eine Variante füge eine eigene Zeile hinzu, etwa `.env.production diff=sopsdiffer`.

**Repositories aus früheren Testversionen** haben in `.sops.yaml` die Regel `\.env$`, die für `.env.production` nicht gilt. rosdock setzt die neue Regel an ihre Stelle, wenn es `.sops.yaml` das nächste Mal schreibt, zum Beispiel wenn ein Schlüssel dazukommt oder wegfällt. Eigene Regeln bleiben.

Einiges lehnt rosdock ab, weil sops es lesbar ließe oder ändern würde: Namen, die mit `sops_` beginnen oder auf `_unencrypted` enden, und Werte über mehrere Zeilen. Es nennt die Zeile. Ebenso lehnt es Regeln ab, die Werte lesbar lassen (`unencrypted_regex` und ähnliche), in `.sops.yaml` und in verschlüsselten Dateien. `.sops.yaml` muss schlichtes YAML sein: ohne Anker (`&name`), Aliase (`*name`), Merge-Schlüssel (`<<`) und Tags (`!!binary`, `!x`), weil sops eine solche Datei anders lesen könnte, als rosdock sie prüft.

Rufe `sops` nur im obersten Ordner des Repos auf. sops nimmt die nächste `.sops.yaml` in oder über dem Ordner, in dem es läuft; eine `.sops.yaml` an einer anderen Stelle würde also die Datei ersetzen, die rosdock prüft. rosdock nennt solche Dateien, zur Sicherheit auch `.sops.yml`, auf der Seite *Einstellungen → Verschlüsselung* und trägt sie ins Audit-Protokoll ein, wenn sie aus dem Git-Remote kommen (`secrets.config.stray`); lösche sie.

**Ändert jemand `.sops.yaml` im Remote,** passiert zunächst nichts: rosdock verschlüsselt weiter für die Schlüssel, die es kennt, und fragt auf der Seite *Verschlüsselung*, ob die Änderung stimmt.

### In VS Code bearbeiten

Die Einstellungsdateien haben je ein JSON-Schema, in `docs/schemas` des öffentlichen Repos: `rosdock-global.schema.json` für `/_rosdock.yml`, `rosdock-agent.schema.json` für `<agent>/_rosdock.yml` und `rosdock-stack.schema.json` für `<agent>/<stack>/_rosdock.yml`. Mit der Erweiterung *YAML* (Red Hat) und dieser Zeile oben in einer Datei schlägt VS Code beim Tippen die Schlüssel vor, zeigt, was jeder bewirkt, und markiert einen Fehler sofort, nicht erst, wenn rosdock den Commit holt und ablehnt:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/rosdock/rosdock/main/docs/schemas/rosdock-global.schema.json
sites:
  home:
    agents: [nas]
updates:
  check_at: "03:00"
```

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/rosdock/rosdock/main/docs/schemas/rosdock-agent.schema.json
timezone: Europe/Berlin
access:
  ssh: admin@nas.example.org
```

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/rosdock/rosdock/main/docs/schemas/rosdock-stack.schema.json
compose_files: [compose.yaml, credentials.yaml]
```

Statt `main` passt das Tag deiner Version (etwa `v0.2.0`) genau zu ihren Schlüsseln. Das Schema kennt die Schlüssel und manche erlaubten Werte; ob es einen Standort gibt oder eine Adresse gültig ist, prüft nur rosdock. Eine Datei, die rosdock anlegt, hat die Zeile schon, als zweite Zeile; in eine bestehende Datei setzt rosdock sie nie. VS Code lädt das Schema von GitHub, rosdock selbst nicht.

## Ein Remote anbinden

1. Auf dem Git-Host ein leeres Repo anlegen, oder eines nehmen, das schon das Repo von rosdock enthält (siehe *Wiederherstellen*).
2. Ein Zugangs-Token anlegen, das genau dieses eine Repo lesen und schreiben darf und sonst nichts. Die meisten Git-Hosts ignorieren den Benutzernamen bei Zugangs-Tokens; für ein Deploy-Token von GitLab dessen Benutzernamen in `ROSDOCK_REPO_REMOTE_USER` eintragen.
3. Das Token in eine Datei neben der Compose-Datei des Servers legen und als Secret übergeben:

   ```sh
   mkdir -p secrets && (umask 077 && printf '%s\n' 'das-token' > secrets/repo-token)
   ```

   ```yaml
   services:
     rosdock-server:
       environment:
         ROSDOCK_REPO_REMOTE_URL: https://git.example.org/ops/rosdock.git
         ROSDOCK_REPO_REMOTE_TOKEN_FILE: /run/secrets/rosdock_repo_token
         # Optional:
         # ROSDOCK_REPO_BRANCH: main
         # ROSDOCK_REPO_POLL_INTERVAL_MINUTES: 15
         # ROSDOCK_REPO_COMMIT_LANGUAGE: de
         # ROSDOCK_REPO_REMOTE_CA_FILE: /run/secrets/rosdock_repo_ca
       secrets: [rosdock_password, rosdock_repo_token]
   secrets:
     rosdock_repo_token:
       file: ./secrets/repo-token
   ```

4. Den Server neu starten. Die Seite *Repo* zeigt den Zustand des Remotes.

Erlaubt sind nur `https://`-Remotes, und ihr Zertifikat wird immer geprüft; für eine eigene CA deren Zertifikate in `ROSDOCK_REPO_REMOTE_CA_FILE` angeben. rosdock folgt keinen Weiterleitungen. Das Token erreicht git nur als Header des jeweiligen Aufrufs; es steht nie in einer URL, einer Datei oder einer Log-Zeile. Alle Variablen beschreibt [configuration.de.md](configuration.de.md).

## Wie rosdock mit dem Remote Schritt hält

- **Abrufen.** Alle `ROSDOCK_REPO_POLL_INTERVAL_MINUTES` Minuten (Vorgabe 15; `0` schaltet es ab), wenn jemand auf der Seite *Repo* *Jetzt abrufen* drückt, und vor jedem Commit fragt rosdock das Remote nach dem Stand von `ROSDOCK_REPO_BRANCH`. Der Abruf vor einem Commit wartet höchstens 30 Sekunden und entfällt für eine Minute, nachdem das Remote versagt hat; so hängt keine Aktion an einem nicht erreichbaren Remote.
- **Übernehmen.** Neue Commits im Remote werden nur als Fast-Forward übernommen. Commits von rosdock, die das Remote noch nicht hat, werden darauf neu angewendet; Autoren, Zeiten und Nachrichten bleiben. Ein neu angewendeter Commit bekommt eine neue Commit-ID; eine ID im Protokoll kann also veraltet sein, die Nachricht ist dieselbe.
- **Schieben.** Eine Aktion macht ihren Commit sofort und antwortet; das Push folgt. Solange das Remote nicht erreichbar ist, warten die Commits (die Seite *Repo* zählt sie) und werden später geschoben.
- **Kein Webhook.** Änderungen im Remote wirken erst nach dem nächsten Abruf. Aktionen in der Oberfläche und der API wirken sofort.

## Änderungen im Remote

Das Repo lässt sich im Remote ändern wie jedes andere. rosdock prüft jede Änderung, bevor es sie übernimmt:

- **Ein gelöschtes `_agents/<agent>.pub`** sperrt den Agenten sofort.
- **Ein neuer oder geänderter Agent-Schlüssel** wirkt nicht. Er wartet unter *Änderungen aus dem Remote* auf der Seite *Repo*, bis jemand ihn annimmt (im Modus `password` mit erneuter Bestätigung) oder ablehnt. Bis dahin bleibt der angenommene Schlüssel der einzig gültige. Ablehnen schreibt den angenommenen Stand mit einem Commit zurück.
- **`_rosdock.yml`-Dateien** wirken, sobald sie übernommen sind.

Wer in das Remote schreiben kann, kann die Hosts übernehmen, sobald eine Änderung ausgerollt ist (Bedrohungsmodell R-2). Den Kreis der Schreibberechtigten klein halten, Zwei-Faktor-Anmeldung nutzen und den Branch gegen Force-Push schützen.

## Probleme

Die Seite *Repo* und die Navigation zeigen ein Problem mit dem Remote; Einzelheiten stehen im Konsolen-Log des Servers.

| Zustand | Bedeutung | Was tun |
|---|---|---|
| nicht erreichbar | das Remote hat nicht geantwortet | nichts; rosdock arbeitet mit seinem eigenen Repo und schiebt später |
| Token abgelehnt | das Remote hat das Zugangs-Token abgelehnt | neues Token anlegen, Datei ersetzen, Server neu starten |
| Zertifikat | dem Zertifikat des Remotes wird nicht vertraut | `ROSDOCK_REPO_REMOTE_CA_FILE` setzen |
| Force-Push | das Remote hat Commits verworfen, die rosdock hatte; nichts wird übernommen oder geschoben | den alten Stand des Branches im Remote wiederherstellen; das Konsolen-Log nennt ihn (`known`) |
| eigene Historie | das Remote enthält ein anderes Repo | ein leeres Remote nehmen oder eines mit dem Repo von rosdock |
| Konflikt | die Commits von rosdock passen nicht auf die Änderungen im Remote; nichts wird übernommen oder geschoben | die widersprechende Änderung im Remote zurücknehmen oder anpassen; das Konsolen-Log nennt beide Stände |
| Push abgelehnt | das Remote hat inzwischen neue Commits | nichts; rosdock ruft ab und versucht es erneut |
| Fehler | das Remote hat mit einem anderen Fehler geantwortet | siehe Konsolen-Log des Servers |

## Wiederherstellen

Das Daten-Volume des Servers sichern. Es enthält den Server-Schlüssel (`keys/server.key`), den Schlüssel für die `.env`-Dateien (`keys/age.key`), die Datenbank und das Repo.

Geht das Volume verloren, übernimmt ein neuer Server mit demselben Remote das Repo und einmalig die Agent-Schlüssel aus `_agents/`, und er warnt, bis jemand das bestätigt (Bedrohungsmodell R-16). `_agents/` im Remote vor dem Start prüfen. Die Agenten vertrauen weiter dem Schlüssel des alten Servers: Jeder braucht eine Ersetzung (eine neue Einladung mit *Ersetzen* und ein leeres Daten-Volume auf dem Host). Ein späterer Bauabschnitt legt den Server-Schlüssel verschlüsselt ins Repo, damit eine Wiederherstellung ihn behält (Architektur 6.1).

**Der Schlüssel für die `.env`-Dateien** (`keys/age.key`): Liegen verschlüsselte Dateien im Repo, aber kein Schlüssel ist da, startet rosdock nicht. Lege deine Kopie des Schlüssels als `keys/age.key` zurück in den Datenordner; die Datei gehört dem Benutzer, unter dem rosdock läuft, und hat den Modus `0600`. Oder gib sie als `ROSDOCK_SECRETS_AGE_KEY_FILE` an. Prüfe auch `.sops.yaml` im Remote; *Einstellungen → Verschlüsselung* zeigt die Schlüssel darin und lässt sie erst gelten, wenn du bestätigt hast. Ist nur noch ein Notfallschlüssel da, nimm ihn als Schlüssel des neuen Servers.
