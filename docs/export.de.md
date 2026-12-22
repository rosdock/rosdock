# Export

English version: [export.md](export.md).

rosdock exportiert, was es über deine Hosts weiß, als Bild oder als Daten (Bauabschnitt A5, D-140). So kommt der Netzplan in deine eigenen Notizen, du kannst deinen Aufbau jemandem zeigen, der dir hilft, oder in einem Forum fragen, ohne aller Welt die Namen deiner Server zu verraten.

## Wo es losgeht

- **Netzplan eines Hosts:** Der Knopf *Exportieren* über dem Plan exportiert diesen Host oder alle Hosts.
- **Hostliste:** Hake die gewünschten Hosts an, dann der Knopf mit dem Pfeil (*Exportieren*). Ist nichts angehakt, werden alle Hosts exportiert. Hier ist *Tabelle (CSV)* vorausgewählt: eine Zeile je Host mit dem, was die Liste zeigt.
- **Funde:** Der Knopf *Exportieren* auf der Seite *Funde* speichert die Funde als Bericht oder Tabelle, siehe [unten](#die-funde-als-bericht-oder-tabelle).

## Die Auswahl

| Auswahl | Bedeutung |
|---|---|
| Format | *SVG* (ein Bild, das in jeder Größe scharf bleibt), *PNG* (ein Bild in doppelter Auflösung), *JSON* (die Daten, für Skripte und für Fragen, bei denen ein Bild nicht reicht) oder in der Hostliste *Tabelle (CSV)*: eine Zeile je Host mit Name, Zustand, Art (Server oder Agent), Standort, Maschine, wie er dort läuft (physisch, VM oder LXC mit VMID), Container laufend und insgesamt, offenen Routen, Fehlern und Warnungen unter den Funden, Containern mit Update oder neuerer Version und dem Stand der Daten. Für Excel oder LibreOffice; keine Zelle kann eine Formel beginnen |
| Umfang | dieser Host, die angehakten Hosts oder alle Hosts |
| Bilder | bei mehreren Hosts als SVG oder PNG: *ein Bild* mit den Hosts untereinander, jeder mit seinem Namen als Überschrift, oder *je Host ein Bild*, zusammen in einer ZIP-Datei |
| Anonymisieren | ist vorausgewählt. Ersetzt Namen, Domains, Pfade, Adressen und freie Werte (siehe unten) |
| Stacknamen zeigen | nur beim Anonymisieren, vorausgewählt. Die echten Namen der Stacks bleiben, so ist ein Export viel leichter zu lesen. Nimm das Häkchen heraus, wenn deine Stacks nach Kunden, Personen oder Domains heißen |

Die Datei heißt nach dem Server und dem Tag, zum Beispiel `meinserver-web1-2026-12-18.svg` oder `meinserver-hosts-2026-12-18.zip`. Eine anonymisierte Datei heißt nur `rosdock-…-anon`, ohne den Namen des Servers.

Jeder Export steht im Protokoll, mit Umfang, Format, ob er anonymisiert war und ob die Stacknamen gezeigt wurden.

## Die Funde als Bericht oder Tabelle

*Exportieren* auf der Seite *Funde* speichert, was die Seite gerade zeigt: Stelle zuerst die Filter ein, wenn du nur einen Host, einen Standort oder eine Art von Fund willst. Das Fenster sagt, welche Filter gelten.

| Format | Gut für |
|---|---|
| *Bericht (Markdown)* | Lesen, Notizen, Foren, Tickets und KI-Chats. Nach Hosts geordnet; bei jedem Fund steht, was er betrifft, was er bedeutet und was zu tun ist |
| *Tabelle (CSV)* | Sortieren und Abhaken in Excel oder LibreOffice, ein Fund je Zeile |

Ausgeblendete Funde fehlen, außer du hakst sie an. *Anonymisieren* und *Stacknamen zeigen* wirken wie bei den anderen Exporten. Die Datei heißt zum Beispiel `meinserver-findings-2026-12-19.md`, anonymisiert `rosdock-findings-2026-12-19-anon.md`.

Du willst ein PDF? Öffne den Bericht in einem Programm, das Markdown anzeigt, und drucke ihn als PDF. Für Skripte gibt es *JSON* in der Hostliste: Auch dort stehen die Funde drin.

## Was nie in einem Export steht

- Keine Secrets: keine Umgebungsvariablen, keine Befehle, keine Tokens, keine Passwörter, keine Schlüssel. Werte, die rosdock auf der Seite des Hosts verdeckt, sind gar nicht in den Daten.
- Nichts aus dem Internet: Das SVG enthält seine Schrift und kein Skript und keinen Verweis auf etwas anderes. Ein PNG enthält nur das Bild, keine Textfelder.

## Anonymisieren

Der Server ersetzt die Werte, bevor sie ihn verlassen. Mit *Anonymisieren* erreicht also kein echter Name auch nur deinen Browser, außer den Stacknamen, wenn du sie zeigst, und öffentlichen Images (unten). Es gilt eine Erlaubnisliste: Was rosdock nicht als harmlos kennt, wird ersetzt oder weggelassen.

| Echter Wert | Im Export |
|---|---|
| Hosts, Standorte | `host-3`, `site-1` |
| Stacks | `stack-2`, mit *Stacknamen zeigen* der echte Name |
| Container, Dienste, Volumes, Netze | `container-7`, `service-4`, `volume-1`, `network-5`; Dockers eigene Netze `bridge`, `host` und `none` bleiben |
| Domains | `svc-2.zone-1.example`: Jede Zone (die letzten zwei Teile) bekommt einen Namen, Namen in derselben Zone bleiben also in derselben Zone; `*.` und `localhost` bleiben |
| Pfade | `/path-6`; `/` und der Socket von Docker oder Podman bleiben |
| Images | öffentliche Images (Docker Hub, `ghcr.io`, `quay.io` und die anderen öffentlichen Registries, die rosdock kennt) bleiben, wie sie sind; andere werden zu `registry-1.example/image-2:tag-1`. Ein Tag bleibt, wenn er eine Version oder ein Kanal wie `latest` ist, auch mit bekannten Wörtern dahinter (`1.27-alpine`, `2025.12.0-rc1`); jedes andere Wort nach einer Version könnte ein Name sein, `1.4-kunde` wird also ersetzt |
| Labels | die Namen der Labels behalten ihre bekannten Wörter (`com.docker.compose.project`, `traefik.http.routers.….rule`); Werte werden ersetzt, außer sie sind eine Zahl, eine Dauer (`30m`), ein Zustand oder ein bekanntes Wort wie `true`, `websecure` oder `letsencrypt`. Labels von Sablier bleiben genauso lesbar: `sablier.group` bekommt im Label des Containers und in der Middleware denselben Ersatznamen |
| Regeln eines Proxys | `Host(…)`, `PathPrefix(…)` und `ClientIP(…)` werden mit den ersetzten Domains, Pfaden und Adressen neu geschrieben |
| Funde | Code und Stufe bleiben, Namen darin werden ersetzt, auch der Name einer Maschine (`machine-1`); freier Text wie der Grund für das Ausblenden fällt weg |
| Maschine eines Hosts | ihr Name wird `machine-1`, ihre Art (VM, LXC, physisch) bleibt, ihre VMID fällt weg |
| DNS-Prüfung | in ihren Funden werden die DNS-Server zu `dns-server-1`, die Antworten werden wie Adressen und Hostnamen ersetzt |
| Farben der Netze | eine gewählte Farbe bleibt; eine Farbe aus der Palette wird aus den Ersatznamen berechnet, weil die echten Namen in jedem Export dieselbe Farbe gäben |
| IDs, zuerst und zuletzt gesehen, Bauzeit der Images | fallen weg |
| Aufgaben | fallen weg: Titel und Texte sind freier Text |

Jeder Export nummeriert die Ersatznamen in einer neuen zufälligen Reihenfolge: `host-1` im einen Export ist nicht `host-1` im nächsten, und zwei Exporte lassen sich nicht über Namen oder Adressen verbinden. Ihre Form bleibt aber (unten): Wer den Aufbau gut kennt, erkennt zwei Exporte davon trotzdem wieder. Die Listen eines anonymisierten Exports sind nach den Ersatznamen sortiert, ihre Reihenfolge verrät also nichts über die echten Namen.

### IP-Adressen

Jedes Netz kommt in ein zufälliges, gleich großes Netz derselben Art; eine Adresse behält ihre Stelle im Netz. `.1` bleibt also `.1`, und zwei Container im selben Netz bleiben im selben Netz.

| Art | wird zu |
|---|---|
| privat (`10/8`, `172.16/12`, `192.168/16`) | einem Netz im selben Block |
| Tailscale (`100.64/10`, `fd7a:115c:a1e0::/48`) | einem Netz im selben Bereich |
| Unique Local IPv6 (`fc00::/7`) | einem Netz in `fd00::/8` |
| öffentliches IPv4 | den Dokumentationsnetzen `192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`; nach diesen dreien, und für öffentliche Bereiche größer als `/24`, dem Testbereich `198.18.0.0/15` |
| öffentliches IPv6 | dem Dokumentationsbereich `2001:db8::/32` |
| unbestimmt, Loopback, Link-Local, Multicast, `0.0.0.0/0` | bleiben, wie sie sind: Sie nennen niemandes Netz |

Ob ein Port oder eine Route aus dem Internet, aus dem VPN, aus dem lokalen Netz oder nur vom Host erreichbar ist, bleibt deshalb vor und nach dem Anonymisieren gleich. Ein Test prüft das bei jedem Export.

### Was das Anonymisieren nicht verbergen kann

- **Die Form bleibt.** Wie viele Hosts, Stacks, Container und Netze es gibt, welcher Container in welchem Netz hängt, die Ports und die Größe der Netze stehen im Export: Dafür ist ein Bild des Netzes da.
- **Öffentliche Images bleiben.** Ein Image wie `ghcr.io/jemand/app` nennt seinen Besitzer. Bist du das, verrät es, wer diesen Aufbau betreibt.
- **Stacknamen** bleiben mit *Stacknamen zeigen*.

Schau dir einen Export an, bevor du ihn weitergibst.

## Das JSON-Format

Der Datensatz hat das Format `rosdock-export/2`, beschrieben in [export.schema.json](export.schema.json) (JSON Schema 2020-12). Zeiten stehen in UTC (ISO 8601). Ein Test prüft jeden Export, den er erzeugt, gegen das Schema.

Oben stehen `format`, `anonymized`, `stack_names`, `instance` (der Server, anonymisiert `rosdock`), `created`, `scope`, die Einstellungen des Netzplans (`graph`), die Zwecke der Hub-Netze (`purposes`) und `hosts`. Jeder Host hat seinen `name`, `site`, den Zeitpunkt seines Zustands (`collected`), was die Hostliste außerdem zeigt (den Zustand der Verbindung `reach`, `muted`, `own` für den eigenen Host des Servers, seine Maschine `machine` mit Art und VMID, die Zahl der Container mit `updates`), seinen Internetzugang, seine `networks`, `containers`, `volumes`, `images`, Reverse-Proxys (`proxies`), `routes` und `findings`. Ein Export aller Hosts hat auch oben `findings`, wenn es Funde zu den Einstellungen gibt, die zu keinem einzelnen Host gehören. Ein Export mit echten Namen hat oben `tasks`: beim Umfang *alle* jede Aufgabe, sonst die mit einem exportierten Host verknüpften, jede mit Feldern, Text und Zeitstempeln ([tasks.de.md](tasks.de.md)). Ein Host, dessen Agent noch keinen Zustand geschickt hat, hat nur Namen und Standort.
