# Glossar und Stil der Texte der Oberfläche

*English: [glossary.md](glossary.md)*

Die Texte der Oberfläche stehen in `web/src/locales/<sprache>.json` (Auftrag 8). Englisch ist die Quelle; jede andere Sprache hat dieselben Schlüssel. Die deutsche Übersetzung ist eine Übersetzung, nicht Wort für Wort. Diese Seite hält Begriffe und Stil überall gleich. Eine neue Sprache: ihre Datei ergänzen, die Tabelle unten um eine eigene Spalte erweitern, sonst ändert sich nichts.

## Begriffe

| English | Deutsch | Hinweis |
|---|---|---|
| stack | Stack | ein Compose-Projekt; nicht übersetzt |
| agent | Agent | das Programm auf jedem Docker-Host |
| host | Host | ein Docker-Host |
| site | Standort | |
| machine | Maschine | eine physische oder virtuelle Maschine mit Gästen (6.24) |
| bare metal | physischer Rechner, in Tabellen „physisch“ | Docker läuft ohne VM oder LXC direkt auf dem Gerät (6.24) |
| guest | Gast | |
| wave | Welle | ein Schritt beim Ausrollen |
| deploy | ausrollen | |
| job | Auftrag | |
| queue | Warteschlange | |
| secret | Secret | nicht übersetzt |
| token | Token | |
| audit log | Protokoll | rosdocks Aufzeichnung der Ereignisse (6.14); nicht das Konsolen-Log |
| console log | Konsolen-Log | was die Programme auf stdout schreiben |
| event | Ereignis | ein Eintrag im Protokoll |
| level | Stufe | Info, Warnung, Fehler |
| triggered by (actor) | ausgelöst von | der Name im Protokoll: `rosdock-user`, der Name vom Login-Proxy, `api:<token>`, `rosdock-bot` |
| sign in, sign-in | anmelden, Anmeldung | nicht „einloggen“ |
| sign out | abmelden | |
| session | Sitzung | |
| login proxy | Login-Proxy | |
| one-time code | Einmalcode | der TOTP-Code |
| TOTP secret | TOTP-Geheimnis | |
| confirm, confirmation | bestätigen, Bestätigung | die Bestätigung vor gefährlichen Aktionen |
| settings | Einstellungen | |
| notice | Hinweis | Hinweise zur Konfiguration |
| environment variable | Umgebungsvariable | |
| user interface | Oberfläche | |
| enroll, enrollment | anmelden, Anmeldung | der erste Kontakt eines Agenten mit seiner Einladung; der Zusammenhang unterscheidet es vom Anmelden in der Oberfläche |
| invite, invite token | Einladung, Einladungs-Token | einmal gültig, 15 Minuten, an einen Namen gebunden |
| revoke | sperren | der Agent verliert sofort seinen Schlüssel |
| replace | ersetzen | neue Einladung und neuer Schlüssel unter demselben Namen |
| mute, unmute | stummschalten, Stummschaltung aufheben | ein stummgeschalteter Agent bleibt grau statt rot |
| connected, delayed, not reachable, never connected | verbunden, verzögert, nicht erreichbar, nie verbunden | Erreichbarkeit eines Agenten (6.23) |
| key ID | Schlüssel-ID | die Kurzform eines Agent-Schlüssels |
| server key, fingerprint | Server-Schlüssel, Fingerabdruck | der Fingerabdruck ist Teil jeder Einladung |
| API token | API-Token | ein Maschinen-Token (5.8); „Maschinen-Token“ nur in der Dokumentation |
| right, scope, address range | Recht, Rahmen, Adressbereich | was ein Token darf, für welche Agenten, von wo |
| repository | Repo | die deutsche Oberfläche verwendet die Kurzform |
| Git remote | Git-Remote | nicht übersetzt |
| fetch | abrufen | |
| commit, branch, push, force push | Commit, Branch, Push, Force-Push | nicht übersetzt; „das Push“ |
| change from the remote | Änderung aus dem Remote | ein geänderter Agent-Schlüssel, der auf eine Entscheidung wartet |
| accept, reject | annehmen, ablehnen | |
| graph | Netzplan | das Bild der Container und Netze eines Hosts und seine Einstellungen (2.1) |
| hint (tooltip) | Hinweistext | der kurze Text zu einem Symbol beim Darüberfahren oder Antippen |
| route | Route | ein Weg von außen über einen Reverse Proxy zu einem Container (6.15) |
| reverse proxy | Reverse Proxy | nicht übersetzt; Traefik, Caddy, nginx-proxy, SWAG, Cloudflare Tunnel |
| entry point | Eingang | ein Port, auf dem ein Proxy Anfragen annimmt; bei Traefik heißt er Entrypoint |
| protected, own login, public, open, not evaluated | geschützt, eigene Anmeldung, öffentlich, offen, nicht ausgewertet | der Zustand einer Route (6.15), immer mit Farbe und Symbol |
| login service | Login-Dienst | Authentik, Authelia, oauth2-proxy und ähnliche; „eigene Login-Dienste“ sind die unter `auth_providers` eingetragenen |
| sleeping (Sablier) | schläft (Sablier) | ein gestoppter Container, den Sablier bei Bedarf startet; kein Fehler |
| integration | Integration | ein anderer Dienst, dessen Labels rosdock versteht, etwa Sablier; nicht „Erweiterung“, in rosdock wird nichts installiert |
| wake | wecken | Sablier startet einen schlafenden Container, weil jemand seine Seite aufruft |
| internet access | Internetzugang | aus dem Internet erreichbar und ins Internet (D-66) |
| port forwarding | Portweiterleitung | der Router leitet Ports aus dem Internet an einen Host weiter |
| egress proxy | Ausgangs-Proxy | ein Proxy, über den Container ins Internet gehen (`HTTP_PROXY`) |
| finding, hide, show again | Fund, ausblenden, wieder zeigen | etwas, das rosdock auf einem Host oder in den Einstellungen bemerkt hat (6.19), mit der Stufe Fehler, Warnung oder Hinweis; Ausblenden braucht einen Grund, ein ausgeblendeter Fund bleibt in einer eigenen Liste (D-118) |
| update, upgrade, pulled | Update, Upgrade, gezogen („geladen, nicht neu gestartet“) | Update: neueres Image unter demselben Tag; Upgrade: höherer Versions-Tag; gezogen: das neuere Image liegt auf dem Host, der Container läuft noch mit dem alten (D-129). Keins davon heißt „Fehler“ |
| registry | Registry, Mehrzahl Registries | der Server, von dem Docker Images lädt; nicht übersetzt. In Texten für Einsteiger einmal sagen, was das ist (Docker Hub, ghcr.io) |
| self-built, base image, rebuild | selbst gebaut, Basis-Image, neu bauen | ein auf dem Host gebautes Image und das Image, auf dem es aufbaut (Label `rosdock.update.base`) |
| alias, `extra_hosts` | Alias, `extra_hosts` | nicht übersetzt; Namen eines Containers in einem Netz (D-124). Im Netzplan „Namen in diesem Netz“ |

## Nicht verwenden

Diese Wörter stehen nicht in der deutschen Oberfläche, in keiner Form. Ein einmal entschiedener Begriff bleibt so, auch in späteren Änderungen; der Test `TestGermanAvoidedWords` in `web/locales_test.go` liest diese Tabelle und schlägt fehl, sobald eines der Wörter wieder in `web/src/locales/de.json` steht. Ein neues Wort: eine Zeile anhängen.

| Nicht | Stattdessen | Grund |
|---|---|---|
| Graph | Netzplan | „Graph“ ist Mathematik; auch „des Graphen“ |
| Netzwerkkarte | Netzplan | im Deutschen die Steckkarte im Rechner |
| Bare Metal | physischer Rechner | Englisch; „dediziert“ hieße „nur für einen Zweck“, auch eine VM kann das sein |
| einloggen | anmelden | siehe oben |

## Für wen wir schreiben

rosdock soll Leuten helfen, die mit dem Homelab anfangen. Jeder Text der Oberfläche muss für jemanden verständlich sein, der rosdock zum ersten Mal öffnet und Docker erst seit Kurzem nutzt. Das gilt für Einleitungen, Hinweise, leere Seiten und Fehlermeldungen in jeder Sprache.

- **Erst der Nutzen, dann die Bedienung.** Eine Einleitung sagt zuerst, wozu die Seite gut ist, danach, was man dort tun kann.
- **Konkret statt abstrakt.** Ein Beispiel aus dem Homelab (Proxmox-Server, Raspberry Pi, NAS) erklärt mehr als eine Definition.
- **Fachwörter erklären oder vermeiden.** Begriffe aus der Liste oben (Host, Maschine, Gast, Stack, Agent) bekommen dort, wo sie auf einer Seite zum ersten Mal stehen, eine kurze Erklärung in einfachen Worten, zum Beispiel als Hinweis neben der Überschrift.
- **Kurze Sätze, ein Gedanke pro Satz.** Keine Ketten mit Doppelpunkt, keine Klammern mitten im Satz.
- **Wege nennen statt andeuten.** Nicht „auf ihrer eigenen Seite“, sondern genau sagen, wo, oder einen Link setzen.
- **Leere Seiten helfen weiter.** Eine leere Liste sagt, was hier später steht und wie man anfängt.
- **Fehlermeldungen sagen drei Dinge:** was passiert ist, warum (wenn bekannt) und was man jetzt tun kann.
- **Probe vor dem Commit:** den Text laut lesen. Klingt er wie eine Erklärung unter Bekannten, passt er. Klingt er wie ein Handbuch oder eine Norm, neu schreiben.

Beispiel, Einleitung der Seite Maschinen:

| Vorher | Nachher |
|---|---|
| Eine Maschine ist der Rechner, auf dem die Hosts laufen: ein Proxmox-Server mit seinen VMs und LXC-Containern oder ein einzelner Rechner. Hosts bekommen ihre Maschine in ihren Einstellungen. | Hier stehen die Geräte, auf denen die Docker-Hosts laufen, zum Beispiel ein Proxmox-Server oder ein Raspberry Pi. So ist sofort zu sehen, welche Dienste ausfallen, wenn ein Gerät aus ist. Auf welchem Gerät ein Host läuft, wird in den Einstellungen des Hosts festgelegt: auf der Seite des Hosts das Zahnrad oben rechts. |

## Stil

- **English:** schlicht und kurz. Knöpfe und Anweisungen im Imperativ („Sign in“, „Try again“); „you“ nur, wo es sich nicht vermeiden lässt.
- **Deutsch:** keine direkte Anrede, weder „du“ noch „Sie“. Anweisungen im Infinitiv („Anmelden“, „In 30 Sekunden erneut versuchen.“), Beschreibungen im Passiv oder unpersönlich („Abmelden geht nur beim Login-Proxy.“).
- Anführungszeichen: “…” im Englischen, „…“ im Deutschen. Apostroph: ’, nie `'` (siehe unten).
- Namen von Variablen, Pfaden und Codes bleiben, wie sie sind, und werden nicht übersetzt.

## Syntax

Die Texte sind ICU MessageFormat und werden von `intl-messageformat` gelesen (`web/src/i18n.ts`). `npm run check:i18n` und `go test ./web` prüfen die Regeln.

- Argumente: `{name}`. Jede Sprache verwendet dieselben Argumente mit demselben Typ wie Englisch.
- Pluralformen: `{count, plural, one {# Eintrag} other {# Einträge}}`. `#` ist die Zahl, passend zur Sprache formatiert. `other` ist Pflicht; erlaubt sind nur die Formen, die die Sprache hat (Englisch und Deutsch: `one`, `other`; genaue Werte wie `=0` immer). Pluralformen nie durch Zusammensetzen von Texten bilden.
- Zahlen mit Einheit (Sekunden, Minuten, Tage) kommen schon über `Intl` formatiert aus dem Code und sind einfache Argumente.
- Kein `'`: ICU liest es als Maskierung (`'{name}'` würde `{name}` ausgeben). ’ schreiben.
- Kein HTML. Tags in einem Text bleiben Text.
- Commit-Nachrichten (`commit.*`) schreibt der Server in der Sprache von `ROSDOCK_REPO_COMMIT_LANGUAGE`; sie verwenden nur einfache Argumente `{name}`, keine Plural- oder Auswahlformen.
