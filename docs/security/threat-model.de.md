# Bedrohungsmodell von rosdock

Stand: **vom Auftraggeber am 2026-12-11 bestätigt, Bauabschnitt 0; in den Bauabschnitten A1, A2, A3, A4.1, A4.2, G1, A4.3.1, A4.3.2, A4.4, A5, B1 (Teile 1 bis 3) und A6 selbst geprüft** (A1: M-DOCKER-01, M-REPO-05, M-SUP-02 präzisiert; Review A1, getrennte Prüfung am 2026-12-12 ohne Funde. A2: M-AUTH-05, M-UI-01, M-SUP-03, R-5, R-8, R-18, A10 angepasst; Review A2, getrennte Prüfung am 2026-12-12 ohne Funde. A3: AS-7, R-9, R-14, R-20 angepasst, R-21 und A14 neu, M-PROTO-06, M-PROTO-07 und der Auftragsteil von M-PROTO-10 mit den Aufträgen nach A4 verschoben (D-54); Review A3, getrennte Prüfung am 2026-12-12 ohne Funde. A4.1: TB6, M-DOCKER-02, M-DOCKER-03 und M-PROTO-12 für den eigenen Host des Servers, die Grenze beim Aufdecken und den Verlauf angepasst; Review A4.1, getrennte Prüfung am 2026-12-13 ohne Funde. A4.2: R-4, M-AVAIL-01 und M-UI-02 angepasst, R-22 neu; Review A4.2, getrennte Prüfung am 2026-12-13 ohne Funde. G1: unverändert; Review G1, getrennte Prüfung am 2026-12-14 ohne Funde. D-111 am 2026-12-14: R-3, R-18, A2, A10 und M-AUTH-07 angepasst, Modus `proxy` ohne erneute Bestätigung. D-112 am selben Tag: M-UI-01 um die Prüfungen auf fremde Quellen ergänzt. D-113: R-23 neu, M-API-01 angepasst, Tokens ohne Ablauf. A4.3.1: unverändert; Review A4.3.1, getrennte Prüfung am 2026-12-15 ohne hohe oder mittlere Funde. A4.3.2: R-7 und R-22 für ausgeblendete Funde angepasst (`ignore`, D-118); Review A4.3.2, getrennte Prüfung am 2026-12-15 ohne Fund mit einer Sicherheit ab 8/10. A4.4: M-NET-01 für die Liste in `_rosdock.yml`, die feste Tabelle der Token- und CDN-Hosts und die Verbindung an die geprüfte Adresse angepasst (D-75, D-129); Review A4.4, getrennte Prüfung am 2026-12-16 ohne Fund mit einer Sicherheit ab 8/10. D-132: M-REPO-06 für Klartext-Geheimnisse im Repository ergänzt, gebaut ab B1. A5: M-UI-01 erlaubt Bilder aus `blob:` für den PNG-Export, M-UI-04 um das PNG und den anonymen Export erweitert (D-140); Review A5. B1: M-FS-05 präzisiert, was ein Scan anbietet (D-150, D-151); Review B1. A6: M-UI-02 auf das Markdown der Aufgaben erweitert (D-160); Review A6. B1, Teil 2: M-REPO-06 präzisiert, gitleaks ist ein Programm des Server-Images und prüft das ganze Repo beim Commit der geltenden Einstellungen; Namen mit eigener Bedeutung kommen nie von einem Host (D-161); Review B1). Code darf geschrieben werden (5.1). Jeder spätere Abschnitt prüft es in seinem Sicherheits-Review (`docs/security/reviews/<abschnitt>.md`) und passt es an, wenn sich der Entwurf ändert.

Englische Fassung: [threat-model.md](threat-model.md). Architektur: [../architecture.de.md](../architecture.de.md); dieses Dokument verweist auf ihre Abschnitte als „Arch. 5.4“ und auf ihre Entscheidungen und offenen Punkte als D-… und O-….

Nummern in Klammern wie (5.2) verweisen auf den Auftrag des Projekts, der nicht veröffentlicht ist.

---

## 1. Zusammenfassung

rosdock verwaltet Docker-Hosts. Jeder Agent hat den vollen Docker-Socket und ist damit root auf seinem Host. Der Server kann jedem Agenten jeden Auftrag geben. **Eine Lücke in rosdock ist eine Lücke in der ganzen Infrastruktur, die es verwaltet.** Sicherheit hat Vorrang vor Bequemlichkeit und Geschwindigkeit.

Der Entwurf ruht auf diesen Säulen:

1. **Kein Zugriff ohne Anmeldung.** Jede Route hat eine Anmeldeart; eine Route ohne startet nicht (Arch. 7).
2. **Der Agent vertraut nur dem Schlüssel des Servers, nicht dem Netz.** Jede Nachricht in beide Richtungen ist doppelt signiert (ML-DSA-87 und ECDSA P-384) und Ende-zu-Ende verschlüsselt (HPKE mit dem hybriden Post-Quanten-KEM MLKEM1024-P384). TLS ist Pflicht, aber kein Schutz hängt davon ab (Arch. 5, D-1, D-25).
3. **Identität kommt nur aus Schlüsseln.** Ein Agent kann nur Daten über sich selbst liefern (5.3).
4. **Änderungen am Vertrauen brauchen einen Menschen.** Neue Agent-Schlüssel, age-Empfänger und gelockerte Richtlinien fürs Ausrollen aus dem Git-Remote wirken erst nach Bestätigung (Arch. 6.3, D-2).
5. **Nichts Geheimes wird gespeichert oder gezeigt, wo es nicht hingehört.** Secrets erreichen nie Datenbank, Logs, Protokoll, Commits, Exporte oder API-Antworten; verdeckte Werte ersetzt der Agent, bevor sie den Host verlassen (5.11, 6.18).
6. **Jede Eingabe von außen ist feindlich.** Docker-Daten, Inhalte des Repos, Nachrichten von Agenten, Antworten von Registries und Prometheus werden mit Grenzen eingelesen und nie ausgeführt oder als HTML dargestellt.

Einige Risiken bleiben bewusst bestehen. Abschnitt 4 nennt sie offen.

---

## 2. System und Vertrauensgrenzen

```
                    TB2 (andere Webseiten im selben Browser)
                         │
 ┌─────────┐  TB1   ┌────▼──────────────────────────────────────────┐  TB3   ┌─────────┐  TB6   ┌───────────────┐
 │ Browser ├───────▶│                 rosdock-server                │◀───────┤  Agent  ├───────▶│ Docker-Socket │
 │ Ansible │ HTTPS  │ UI, /api, /api/confirm, /api/v1, /agent/v1    │ HTTPS  │         │        │ Container     │
 └─────────┘        │ Repo (git) · sops/age · SQLite · eigener Host │ +Sig.  └────┬────┘        └───────────────┘
                    └───┬──────────────┬──────────────┬─────────────┘ +HPKE       │ TB8
                    TB4 │          TB5 │          TB7 │                            ▼
                  Git-Remote     Registries,    Inhalt des Repos,          Stack-Ordner
                                 Prometheus     auf dem Server verarbeitet auf dem Host
```

| ID | Grenze | Nicht vertrauenswürdige Seite |
|---|---|---|
| TB1 | Netz → HTTP des Servers | jeder, der den Server unter einer seiner Adressen erreicht |
| TB2 | andere Webseiten → Sitzung des Admins im Browser | jede Seite, die der Admin besucht |
| TB3 | Agent ↔ Server, mit allem dazwischen (Proxys, Proxys mit TLS-Aufbruch, DNS, Ausweichadressen) | Netzweg; ein übernommener Agent |
| TB4 | Server ↔ Git-Remote | das Remote und jeder mit Schreibrecht darauf |
| TB5 | Server → Registries und Prometheus | Antworten, Umleitungen, Token-Adressen der Registries; Antworten von Prometheus |
| TB6 | Docker-Daemon und Container → Agent, und → Server für seinen eigenen Host (D-87) | Namen, Labels, Umgebung, Kommandos, Dateinamen: jeder, der auf dem Host einen Container starten kann |
| TB7 | Inhalt des Repos → Verarbeitung auf dem Server (git, sops, YAML, `docker compose config`) | jeder mit Schreibrecht im Remote |
| TB8 | Aufträge → Dateien und Befehle auf dem Host | Inhalt des Auftrags (stammt aus dem Repo) |
| TB9 | Quellcode und CI → Images | Mitwirkende, CI, Abhängigkeiten beim Bauen |
| TB10 | lokale Benutzer und andere Container → Datenordner, Admin-Socket, vertrauenswürdiger Proxy-Bereich | andere Prozesse auf dem Host des Servers oder einem verwalteten Host |

---

## 3. Schutzgüter

| ID | Schutzgut | Wo | Folge bei Verlust |
|---|---|---|---|
| AS-1 | root auf jedem verwalteten Host | über Agenten und den Docker-Socket | alles |
| AS-2 | Seed des Servers (signiert Aufträge, entschlüsselt Nachrichten der Agenten) | Datenordner des Servers, später `_server/signing.key` (sops) | Kontrolle über jeden Agenten |
| AS-3 | privater age-Schlüssel | Datenordner des Servers | alle Secrets im Repo |
| AS-4 | Werte von Secrets (`.env` der Stacks, globale, Standort- und Agent-Secrets, Zugangsdaten für Registries und NPM) | Repo (verschlüsselt), Auftragsinhalte unterwegs, Stack-Ordner auf den Hosts (0600) | je nach Secret |
| AS-5 | Seeds der Agenten | Datenordner jedes Agenten | als dieser Agent auftreten, seine Secrets bekommen |
| AS-6 | Zugangsdaten der Oberfläche: Passwort, TOTP-Geheimnis, Sitzungen, CSRF-Tokens, erneute Bestätigung | Umgebung und Dateien des Servers, Datenbank (Hashes) | Zugriff auf die Oberfläche |
| AS-7 | Maschinen-Tokens, Einladungs-Tokens, das Token für das Git-Remote | Datenbank (Hashes); das Git-Token in der Umgebung oder einer Datei des Servers | Zugriff auf die API; Anmeldung als Agent; Schreibzugriff auf das Remote (Angreifer A5) |
| AS-8 | Unversehrtheit des Repos (was ausgerollt wird) | Repo auf dem Server, Git-Remote | Codeausführung auf den Hosts |
| AS-9 | Vertrauensstand: angenommene Agent-Schlüssel, age-Empfänger, Richtlinien fürs Ausrollen | Datenbank, gespiegelt im Repo | siehe AS-4, AS-5, AS-8 |
| AS-10 | Protokoll | Datenbank | Spuren verwischen |
| AS-11 | Bestand: Aufbau, Adressen, Routen und ihr Schutz | Datenbank, Exporte | Auskundschaften |
| AS-12 | Verfügbarkeit von Server und Agenten | – | keine Verwaltung, keine Warnungen |

---

## 4. Offen gesagt: Risiken, die bewusst bleiben

| ID | Risiko | Warum es bleibt | Was es mindert |
|---|---|---|---|
| R-1 | **Ein übernommener Server ist root auf allen Hosts.** | Der Server darf auf jedem Agenten alles. Freigaben am Agenten wären wirkungslos, denn wer ausrollen darf, kann einen Container mit dem Docker-Socket starten (5.1). | Anmeldung (5.2), TOTP dringend empfohlen, nie ohne Login-Proxy oder VPN ins Internet, Schlüsseldateien nur mit 0600, kleines Server-Image, dieses Bedrohungsmodell |
| R-2 | **Schreibrecht im Git-Remote ist root auf den Hosts, sobald eine Änderung ausgerollt wird.** Ein Stack kann den Docker-Socket einbinden, `privileged` laufen oder `/` einbinden. | Inhalte des Repos auszurollen ist der Zweck von rosdock. | Änderungen am Vertrauen und gelockerte Richtlinien brauchen eine Bestätigung (D-2); Änderungen aus dem Remote lösen nie `remove` aus (5.7); wenige Schreibberechtigte, 2FA und Branch-Schutz am Remote |
| R-3 | **Mit einem gestohlenen Sitzungs-Cookie lassen sich verdeckte Werte aufdecken (6.18) und eine Shell im Container öffnen (6.20), ohne erneute Bestätigung.** Das gilt in jedem Anmeldemodus: Aufdecken und Shell gehören nicht zu den Aktionen mit erneuter Bestätigung (5.1). Die meisten Secrets landen als Umgebungsvariablen in Containern; die erneute Bestätigung für „Secrets ansehen“ schützt also die zentrale Ablage, nicht die ausgerollten Werte. Eine Shell in einem Container mit Docker-Socket oder `privileged` ist root auf diesem Host. Auch ein Geheimnis von rosdock selbst, das direkt in der Umgebung steht (`ROSDOCK_REPO_REMOTE_TOKEN`; im Modus `password` auch `ROSDOCK_AUTH_PASSWORD` und `ROSDOCK_AUTH_TOTP_SECRET`, die der Modus `proxy` ablehnt), lässt sich aufdecken, auf der Seite des eigenen Containers des Servers (D-87). | bewusste Entscheidung in 5.1; die direkten Variablen bleiben, vom Auftraggeber am 2026-12-14 angenommen | `HttpOnly; Secure; SameSite=Strict`, Ablauf ohne Aktivität (Standard 12 h, kürzer ist besser), Abmelden beendet alle Streams, aufgedeckte Werte nur im Speicher der Seite, jedes Aufdecken im Protokoll (D-31); bei einem direkt gesetzten Geheimnis empfiehlt ein Hinweis unter „Einstellungen“ und beim Start `…_FILE` (`config.secret_direct`), das nur den Pfad zeigt |
| R-4 | Ein übernommener Agent kann **über sich selbst** falsche Daten liefern: Zustand, Metriken, Erreichbarkeit und die daraus abgeleiteten Funde. Er sieht alles, was seine eigenen Stacks bekommen, auch ihre Secrets. | Der Server kann nicht prüfen, was ein Host über sich meldet. | Daten sind an den Schlüssel des Agenten gebunden; nichts über andere Agenten (5.3, 5.4); der Standort eines Agenten, der den Rahmen von Maschinen-Tokens bestimmt, wird nur auf dem Server gepflegt, ein Agent kann sich also nicht selbst verschieben (D-93); Ansichten, die aus seinen Daten berechnet werden, sind begrenzt (M-AVAIL-01) |
| R-5 | Der Schutz gegen Durchprobieren erlaubt es jemandem, der die Anmeldung erreicht, den Admin auszusperren (pro IP hinter demselben NAT; die globale Grenze für alle). | Unbegrenzte Versuche wären schlimmer. | Anmeldung nicht offen ins Netz stellen; Modus `proxy`; Sperren enden nach 15 Minuten; die globale Grenze ist eine Rate, keine Sperre (D-43) |
| R-6 | Anmeldeseite und statische Dateien der Oberfläche sind ohne Anmeldung erreichbar; ihre Dateinamen verraten den Build. | Der Browser muss die Anmeldeseite laden (D-11). | die Dateien enthalten keine Daten; `/healthz` liefert nur `ok` |
| R-7 | Wer auf einem Host Container starten kann (dort ohnehin root), bestimmt Namen und Labels und damit die Anzeige: `rosdock.ignore`, `rosdock.auth: app`/`public` und `rosdock.hostports` können Warnungen ausblenden. | Labels sind der vorgesehene Weg, Absicht zu kennzeichnen (6.15, 6.19). | ausgeblendete Funde bleiben in einer eigenen Liste sichtbar, mit Grund und dem Ort, an dem sie ausgeblendet sind; ein Label ohne Grund blendet nichts aus; `public` braucht einen Grund; die Oberfläche zeigt jedes Label; die Funde der Einstellungen und die Uhr eines Hosts lassen sich nicht ausblenden (D-118) |
| R-8 | Im Modus `proxy` kann alles, was Anfragen von einer Adresse aus `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` schicken kann, einen beliebigen Benutzernamen behaupten. | rosdock kann einen Proxy nicht von einem anderen Prozess an derselben Adresse unterscheiden. | enger Bereich (am besten die einzelne Adresse des Proxys), Port von rosdock für andere Container in diesem Netz nicht erreichbar, Warnung bei weiten Bereichen (D-41), erneute Bestätigung mit TOTP; der Login-Proxy entfernt eine Kopfzeile mit dem Namen, die der Client geschickt hat (`docs/login-proxy.de.md`, mit Traefik 3.8.2 nachgeprüft), und eine Kopfzeile mit zwei Werten wird abgelehnt |
| R-9 | Zwischen Agent und Server bleiben Metadaten sichtbar (Zeit, Größe, Adressen), und die Verbindung lässt sich blockieren. Eine gekaperte Ausweichadresse des Servers (etwa ein gefälschter Name im Heimnetz) kann einen Agenten aufhalten. Was heute mitgeschnitten wird, bleibt nur geheim, solange ML-KEM-1024 oder P-384 hält; Signaturen halten, solange ML-DSA-87 oder ECDSA P-384 hält. Wer eine mitgeschnittene Nachricht eines Agenten nach mehr als 5 Minuten erneut schickt, löst beim Server eine Warnung wegen abweichender Uhr für diesen Agenten aus. | Verschlüsselung verbirgt Inhalt, nicht Verkehr; kein Verfahren ist für immer bewiesen sicher. | HPKE Ende-zu-Ende mit hybridem Post-Quanten-KEM und zwei Signaturen (D-25); Wechsel zur nächsten Adresse; eine erneut geschickte Nachricht ändert sonst nichts, und die Uhr-Warnung verschwindet mit der nächsten gültigen Nachricht des Agenten |
| R-10 | Die Liste erlaubter Docker-API-Aufrufe begrenzt nur rosdocks eigenen Docker-Code. Die Compose-CLI und jeder ausgerollte Container mit Socket haben vollen Zugriff. | Ausrollen braucht den vollen Socket (5.5). | Test der Liste; keine Shell; Argumente werden nie zu einer Befehlszeile zusammengesetzt |
| R-11 | Die Signatur eines Images beweist, dass es aus unserer CI stammt, nicht, dass der Code gut ist (5.12). | – | 2FA, Branch-Schutz (nichts ohne Pull Request nach `dev`), getrenntes Sicherheits-Review pro Abschnitt (11) |
| R-12 | Das Protokoll liegt in der Datenbank des Servers. Wer den Server kontrolliert, kann es ändern. | Eine Kopie außerhalb gehört nicht zum Auftrag. | – (ließe sich später vorschlagen) |
| R-13 | In der Oberfläche angezeigte Container-Logs können Secrets enthalten. | Logs sind, wie sie sind. | nicht auf dem Server gespeichert, nicht im Protokoll, in Konsolen-Logs oder Exporten (6.20) |
| R-14 | Wer ein Einladungs-Token innerhalb seiner 15 Minuten hat, kann sich als dieser Agent anmelden und bekommt, was dieser Agent bekommen wird. Wer die Einladung auf dem Weg zum Host ändern kann, kann auch den Fingerabdruck eines eigenen Servers eintragen; der neue Agent spricht dann nur mit diesem Server. Der Shell-Block, den die Oberfläche für einen neuen Host zeigt, enthält das Token; es landet also in der Shell-Historie dieses Hosts. | Das Token muss irgendwie auf den neuen Host kommen; für die Variable mit dem Serverschlüssel, die es ersetzt, galt dasselbe (D-9). | einmal gültig, 15 Minuten, an einen Namen gebunden, im Protokoll, Schlüssel-ID des angemeldeten Agenten in der Oberfläche; der Agent schreibt beim Start den Fingerabdruck des festgehaltenen Serverschlüssels ins Log, die Oberfläche zeigt den Fingerabdruck des Servers; wie ein Passwort behandeln (Ansible: `no_log`); nach der Anmeldung oder nach 15 Minuten ist das Token wertlos, und der Agent braucht die Token-Datei nicht mehr |
| R-15 | Server und Agent laufen als root mit `CHOWN`, `DAC_OVERRIDE`, `FOWNER` (D-3). | Sie müssen in Stack-Ordner anderer Benutzer schreiben und Dateien deren Besitzer geben (5.6). | alles andere abgeschaltet, `read_only`, `no-new-privileges`; mit dem Docker-Socket sind sie ohnehin root-gleich |
| R-16 | Eine Wiederherstellung aus dem Repo übernimmt dessen Vertrauensstand einmal (`trust.imported`). Ein manipuliertes Repo bringt dann manipulierte Schlüssel mit. | Ohne die alte Datenbank gibt es nichts zum Vergleichen. | Warnung in der Oberfläche; die Anleitung zur Wiederherstellung sagt, vorher `_agents/` und `.sops.yaml` zu prüfen; die Schlüssel in `.sops.yaml` gelten erst, wenn ein Mensch sie gesehen und bestätigt hat (D-153) |
| R-17 | Registries wird beim Inhalt der Images vertraut. Mit `rosdock.update.auto` zieht rosdock, worauf ein Tag zeigt. | rosdock ändert nie einen Tag, kann aber kein Image beurteilen. | automatische Updates sind aus, solange sie nicht pro Container eingeschaltet sind; Warnung bei `latest`, `stable`, `main` und reiner Hauptversion (6.11) |
| R-18 | Der Modus `proxy` hat keine erneute Bestätigung (D-111). Eine gestohlene Sitzung beim Login-Proxy, oder alles, was Anfragen aus dem vertrauten Proxy-Bereich schicken kann (R-8), erreicht jede Aktion unter `/api/confirm/`: Im Modus `proxy` bedeutet eine solche Sitzung vollen Zugriff auf rosdock. | Eine eigene Bestätigung hielte nicht: Ab B2 kann eine Sitzung einen Container ausrollen, der die Datei eines Passworts oder TOTP-Geheimnisses liest (O-18). Vom Auftraggeber am 2026-12-14 entschieden, abweichend von 5.2. | `docs/login-proxy.de.md`: einen zweiten Faktor für ganz rosdock beim Login-Proxy und kurze Sitzungen dort und mit `ROSDOCK_AUTH_SESSION_IDLE_HOURS`; Passwort und TOTP-Geheimnis lehnt rosdock im Modus `proxy` ab, damit sich niemand auf sie verlässt; ein Knopf zum Abmelden mit `ROSDOCK_AUTH_PROXY_LOGOUT_URL` |
| R-19 | Secrets, die früher an einen klassischen age-Empfänger verschlüsselt wurden (etwa in einem vorhandenen Repo, das rosdock übernimmt), bleiben im Git-Verlauf. Wer eine Kopie des Remotes hat, kann sie entschlüsseln, sobald X25519 fällt. | Der Git-Verlauf lässt sich nachträglich nicht sicher umschreiben. | rosdock verschlüsselt nur an Post-Quanten-Empfänger (D-27); bei einer klassischen Schlüsseldatei zeigt die Oberfläche den Weg zur Umstellung, einschließlich Ändern der Secrets (Arch. 8.3) |
| R-20 | Mit `ROSDOCK_AGENT_INSECURE_TLS_ENABLED=true` kann jeder zwischen Agent und Reverse-Proxy ein beliebiges Zertifikat vorzeigen. Pfade, Größen und Zeiten der Anfragen des Agenten sind dann sichtbar und lassen sich blockieren; gelesen oder geändert wird nichts. | Gewünscht für Adressen ohne öffentliches Zertifikat (D-30). | jede Nachricht mit dem festgehaltenen Schlüssel signiert und verschlüsselt (M-PROTO-03), Fingerabdruck bei der Anmeldung (M-PROTO-02); laute Warnungen; eine eigene CA wird empfohlen und lässt sich mit `ROSDOCK_AGENT_SERVER_CA_FILE` angeben (O-2) |
| R-21 | Ein Maschinen-Token mit dem Recht `agent:replace` kann jeden Agenten in seinem Rahmen ersetzen: Wer es hat, meldet einen eigenen Schlüssel unter einem vorhandenen Namen an und bekommt dann, was dieser Agent bekommt. | Das Neuinstallieren eines Hosts mit Ansible braucht es (6.12); dieselbe Aktion im Browser verlangt eine erneute Bestätigung (5.2), die ein Token nicht geben kann. | vorausgewählt ist nur `agent:read`; Rahmen, Ablauf und Adressbereiche je Token; ein Token anzulegen verlangt eine erneute Bestätigung; jede Nutzung im Protokoll; jedes Ersetzen ist ein Commit nach `_agents/` mit der neuen Schlüssel-ID; der ersetzte Agent ist sofort ausgesperrt und schreibt ins Log, dass sein Schlüssel nicht mehr angenommen wird |
| R-22 | **Wer in den Git-Remote schreiben kann, kann die Einstellungen in `_rosdock.yml` ändern** (D-92): IP-Plan, Netzplan, Farben der Netze, Maschinen und Standorte, die Routen-Einstellungen und die ausgeblendeten Funde (`ignore`, D-118). Sie wirken, sobald sie übernommen sind, ohne Bestätigung. Wer einen Host an einen anderen Standort verschiebt, verschiebt ihn in den Rahmen der Maschinen-Tokens dieses Standorts (5.8). | Einstellungen der Oberfläche liegen im Repository, damit sie versioniert sind und auch dort geändert werden können (D-92); R-2 gibt einem Schreibenden am Remote ohnehin mehr. | Anmeldung, Proxys, der Remote und die Verbindung der Agenten bleiben Umgebungsvariablen (D-92); von den Einstellungen dort berühren Standorte und Maschinen eine Sicherheitsregel, den Rahmen der Maschinen-Tokens, und ausgeblendete Funde können eine Warnung verbergen, jeder bleibt aber mit seinem Grund in der Liste der ausgeblendeten Funde; das ist dieses Risiko; jede Änderung aus der Oberfläche ist ein Commit mit Urheber und ein Eintrag im Audit-Log; ein Standort, der dem Standort der Maschine widerspricht, erweitert keinen Token-Rahmen (D-98); wenige Schreibende, 2FA und Branch-Schutz am Remote |
| R-23 | **Ein Maschinen-Token darf nie ablaufen** (D-113). Gerät es nach außen, wirkt es, bis jemand es widerruft, nicht nur bis zu seinem Ablauf. | Ein Playbook oder ein Monitoring, das jahrelang läuft, fiele sonst alle 90 Tage ohne Vorwarnung aus; der Auftraggeber hat es so gewählt. | nur mit Absicht: in der Oberfläche eine eigene Wahl mit Warnung, in der API `never_expires` ohne Tage (fehlende Tage bleiben ein Fehler); solche Tokens sind in der Liste markiert, jedes seit über 90 Tagen ungenutzte Token ebenso; Adressbereiche, Rechte und Rahmen wie bei jedem Token; jede Anfrage im Protokoll; Widerrufen mit einem Klick ohne erneute Bestätigung |
| R-24 | **Die öffentlichen Images werden auf GitHub gebaut und signiert** (D-136). Wer die Organisation `rosdock`, den Deploy-Key des Exports oder `dev` im internen Haupt-Repo übernimmt, kann Images veröffentlichen, die die Prüfung nach Identität bestehen. | Erst das Bauen dort, wo der Quelltext öffentlich ist, lässt jeden die Herkunft prüfen; ein eigener Schlüssel müsste ebenfalls auf GitHub liegen. | 2FA in der Organisation Pflicht, das Ruleset auf `main` und auf Tags `v*` (M-SUP-10), die Prüfungen des Exports (M-SUP-09); der Herkunftsnachweis nennt den Commit und jede Signatur steht in Rekor, so lässt sich ein fremdes Image zurückverfolgen |

---

## 5. Angreifer und was sie nicht erreichen dürfen

Die Zeilen A1–A7 sind das Minimum aus 5.1. A8–A15 folgen aus der Architektur.

| ID | Angreifer | Darf nicht erreichen | Maßnahmen | Bleibt |
|---|---|---|---|---|
| A1 | jemand im Netz ohne Zugang | irgendeine Seite mit Daten, irgendwelche Daten, irgendeine Aktion | M-AUTH-01…13, M-API-02, M-PROTO-03, M-PROTO-11, M-PROTO-15, M-UI-01, M-AVAIL-01 | R-5, R-6 |
| A2 | jemand mit gestohlenem Sitzungs-Cookie | gefährliche Aktionen ohne erneute Bestätigung: Secrets in der zentralen Ablage (6.8) ansehen oder ändern, Stack entfernen, Maschinen-Tokens anlegen, Agenten ersetzen oder sperren (5.2); dazu Änderungen am Vertrauen annehmen, Zugangsdaten für Registries ändern, den Serverschlüssel wechseln | M-AUTH-05, M-AUTH-06, M-AUTH-07, M-AUTH-11 | **R-3**: Aufdecken und Shell gehen ohne erneute Bestätigung; R-18: der Modus `proxy` hat keine erneute Bestätigung (D-111); O-18 |
| A3 | ein übernommener Agent | Daten oder Aufträge anderer Agenten, Daten im Namen anderer einliefern, Secrets anderer Hosts, den Server | M-PROTO-05, M-PROTO-06, M-PROTO-09, M-PROTO-12, M-PROTO-13, M-SEC-04, Fuzzing (10) | R-4 |
| A4 | jemand zwischen Agent und Server, auch mit gültigem TLS-Zertifikat, auch hinter einer Ausweichadresse des Servers | Aufträge unterschieben oder abspielen (5.1); **Inhalte lesen** (D-1); das Einladungs-Token erfahren | M-PROTO-02, M-PROTO-03, M-PROTO-04, M-PROTO-07, M-PROTO-11, M-PROTO-14, M-PROTO-16, M-SEC-07 | R-9, R-20 |
| A5 | jemand mit Schreibrecht im Git-Remote | den öffentlichen Schlüssel des Servers auf einem Agenten tauschen; Dateien außerhalb eines Stack-Ordners schreiben; unverschlüsselte Secrets ausrollen (5.1); ohne Bestätigung: Agent-Schlüssel tauschen oder ergänzen, age-Empfänger ändern, Richtlinien fürs Ausrollen lockern (D-2); den Server übernehmen (A8) | M-PROTO-02, M-FS-01…04, M-REPO-04, M-REPO-07, M-REPO-08, M-REPO-09 | **R-2**: root auf den Hosts, sobald eine Änderung ausgerollt wird |
| A6 | ein bösartiger Container-Name, Label, Dateiname oder Compose-Inhalt | Code ausführen, Pfade verlassen, die Oberfläche manipulieren (XSS) | M-DOCKER-04, M-DOCKER-05, M-FS-01…08, M-REPO-05, M-UI-02 | R-7 |
| A7 | eine bösartige Registry oder Umleitung | Anfragen ins interne Netz (SSRF) | M-NET-01, M-NET-03 | – |
| A8 | bösartiger Inhalt im Repo, der auf dem Server verarbeitet wird | Dateien außerhalb des Repos lesen (age-Schlüssel, Seed des Servers), Code auf dem Server ausführen, den Server irgendwohin verbinden lassen | M-FS-03, M-FS-06, M-FS-08, M-REPO-05, M-REPO-07 | – |
| A9 | eine bösartige Webseite, die im Browser des Admins offen ist | Aktionen im Namen des Admins (CSRF), ein WebSocket von fremder Seite zu einer Shell, Clickjacking, DNS-Rebinding | M-AUTH-06, M-AUTH-11, M-AUTH-12, M-UI-01 | – |
| A10 | ein anderer Container oder Prozess im vertrauenswürdigen Proxy-Bereich (Modus `proxy`) | sich anmelden, indem er die Kopfzeile mit dem Namen setzt | Dokumentation, D-41 | **R-8**, R-18 |
| A11 | ein lokaler Benutzer oder Container auf einem verwalteten Host ohne Docker-Zugriff | den Seed des Agenten oder ausgerollte Secrets lesen | M-SEC-06, M-FS-07 | Benutzer mit Docker-Zugriff sind root (außerhalb des Modells) |
| A12 | eine übernommene CI oder ein übernommenes Quell-Repo | Images, die die Signaturprüfung bestehen | M-SUP-03, M-SUP-05, M-SUP-06, M-SUP-08, M-SUP-09, M-SUP-10 | R-11, R-24 |
| A13 | bösartige Antworten von Prometheus, Nginx Proxy Manager (O-5), einem DNS-Server der DNS-Prüfung oder einem Docker-Daemon | XSS, Erschöpfen von Speicher oder Zeit, Einfluss auf andere Hosts | M-NET-02, M-NET-03, M-UI-02, M-AVAIL-01, M-PROTO-12 | – |
| A14 | jemand mit einem gestohlenen Maschinen-Token | mehr, als Rechte und Rahmen erlauben: andere Agenten, die Oberfläche, andere API-Pfade; Nutzung von außerhalb der Adressbereiche | M-API-01…05, M-AUTH-09 | **R-21**, R-23 |
| A15 | jemand von außen auf GitHub (Issue, Pull Request, Fork) | Code mit Secrets oder Schreibrechten ausführen, eine Änderung nach `main` oder in ein Image bringen, einer Person oder einer KI über einen importierten Text Anweisungen geben | M-SUP-10, M-SUP-11 | R-24 |

---

## 6. Maßnahmen

Jede Maßnahme bekommt mindestens einen Test, der versucht, sie zu brechen (1.6, 10). Die Spalte „Test“ beschreibt, was der Test tut; die Spalte „Abschnitt“ sagt, wann er gebaut wird. Das Review jedes Abschnitts nennt die tatsächlichen Testnamen.

### 6.1 Anmeldung und Sitzungen (5.2)

| ID | Maßnahme | Test | Abschnitt |
|---|---|---|---|
| M-AUTH-01 | Kein Start ohne Zugangsdaten. Modus `password`: genau eine Quelle für das Passwort, mindestens 16 Zeichen, nie von rosdock erzeugt. Modus `proxy`: vertrauter Proxy-Bereich und Kopfzeile mit dem Benutzer Pflicht; Passwort und TOTP freiwillig, nur für die erneute Bestätigung (5.2, R-18). Beide Modi: `_FILE` und direkte Variante zugleich → Abbruch; direkte Variante → Warnung | Start in beiden Modi mit jeder fehlenden, zu kurzen und doppelten Kombination → Abbruch mit einer Zeile, die die Variable nennt | A2 |
| M-AUTH-02 | Passwort gegen einen argon2id/bcrypt-Hash in gleichbleibender Laufzeit geprüft; ein Klartext-Passwort aus der Umgebung wird beim Start gehasht und verworfen | falsche Passwörter abgelehnt; der Vergleich nutzt nur Funktionen mit gleichbleibender Laufzeit | A2 |
| M-AUTH-03 | TOTP: Base32, mindestens 160 Bit (sonst Abbruch), ±1 Zeitschritt, jeder Code nur einmal; der zuletzt genutzte Schritt wird gespeichert und übersteht einen Neustart | Wiederverwendung abgelehnt, auch nach Neustart; Schritt ±2 abgelehnt | A2 |
| M-AUTH-04 | Pro IP wachsende Wartezeit ab 5 Fehlversuchen, Sperre 15 Minuten ab 10, dazu eine globale Grenze; Adresse des Clients aus `X-Forwarded-For` nur, wenn die Gegenstelle in `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` liegt (D-12); alles ins Protokoll | 10 Fehlversuche → Sperre; gefälschtes `X-Forwarded-For` von einer anderen Gegenstelle übergangen; globale Grenze greift | A2 |
| M-AUTH-05 | Sitzung: 32 zufällige Byte, Cookie `HttpOnly; Secure; SameSite=Strict; Path=/`, nur SHA-256 gespeichert, Ablauf ohne Aktivität, Abmelden beendet sofort; ein Fingerabdruck der Anmeldeeinstellungen (`auth_state`) beendet alle Sitzungen, wenn sich Passwort oder TOTP-Geheimnis ändern; im Modus `proxy` an den Namen aus der Kopfzeile gebunden | Datenbank enthält keine Sitzungs-ID; nach Passwortwechsel bekommt das alte Cookie 401; anderer Name in der Kopfzeile → Sitzung ungültig | A2 |
| M-AUTH-06 | CSRF-Token bei jeder ändernden Anfrage einer Sitzung (Arten `session` und `confirm`), und `Origin` muss der Adresse der Oberfläche gleichen (`ROSDOCK_HTTP_UI_URL`, D-29). Nachrichten von Agenten (`/agent/v1/`) und Maschinen-Tokens tragen kein Cookie; ihre Signatur bzw. ihr Token ersetzt das CSRF-Token | jede ändernde Route einer Sitzung (aufgezählt) ohne Token, mit falschem Token oder fremdem `Origin` → 403 | A2 |
| M-AUTH-07 | Erneute Bestätigung auf dem Server geprüft, im Modus `password`: 10 Minuten, nur diese Sitzung, nötig für jede Route unter `/api/confirm/` außer `/api/confirm/session`, die sie erteilt. Der Modus `proxy` hat keine (D-111) | jede Bestätigungs-Route ohne erneute Bestätigung → 403; Bestätigung aus Sitzung A gilt nicht für B; nach 10 Minuten abgelaufen; im Modus `proxy` geht eine Bestätigungs-Route mit Sitzung, Origin und CSRF-Token, und `/api/confirm/session` antwortet 409 (`TestProxy`) | A2 |
| M-AUTH-08 | Modus `proxy`: vertrauenswürdige Bereiche Pflicht (sonst Abbruch); Pfade mit Anmeldung von anderen Adressen → 403; Kopfzeile mit dem Namen Pflicht (403, wenn sie fehlt); von anderen Adressen wird die Kopfzeile verworfen | ein Test pro Fall | A2 |
| M-AUTH-09 | Alles verboten, was nicht erlaubt ist: Jede Route nennt ihre Anmeldeart; eine Route ohne verhindert den Start | Test zählt alle Routen auf und ruft jede ohne Zugangsdaten auf → 401/403, außer der öffentlichen Liste | A2 |
| M-AUTH-10 | Öffentliche Antworten enthalten keine Daten: `/healthz` liefert nur `ok` | Inhalt und Kopfzeilen von `/healthz` geprüft | A1 |
| M-AUTH-11 | WebSocket aus dem Browser: `Origin`-Prüfung, Sitzung, einmal gültiges Ticket als erste Nachricht, an die Sitzung gebunden; Abmelden schließt ihn | fremder `Origin` → abgelehnt; wiederverwendetes Ticket → abgelehnt; Abmelden schließt den Stream | B6 |
| M-AUTH-12 | Der Port für die Oberfläche nimmt im `Host` nur den Namen aus `ROSDOCK_HTTP_UI_URL` an, außer bei `/healthz` und `/agent/v1/` (D-29); `X-Forwarded-Host` wird nie benutzt | Anfrage mit fremdem `Host` → 421, auch mit passendem `X-Forwarded-Host`; nachgestelltes DNS-Rebinding (fremder Name und `Origin`) → nichts ausgeliefert; `/healthz` mit `localhost` → `ok` | A2 |
| M-AUTH-13 | Der Port für Agenten hat einen eigenen Router nur mit den Routen der Agenten (D-28) | jeder Pfad der Oberfläche, der API und der Anmeldung auf dem Port für Agenten → 404, auch mit dem Namen der Oberfläche in `Host` | A3 |

### 6.2 API für Automatisierung (5.8)

| ID | Maßnahme | Test | Abschnitt |
|---|---|---|---|
| M-API-01 | Tokens zufällig, einmal angezeigt, nur SHA-256 gespeichert; Rechte, Rahmen, Ablauf (oder keiner, nur mit Absicht: D-113, R-23), optional erlaubte Bereiche | abgelaufen, falscher Bereich, fehlendes Recht → abgelehnt; kein Ablauf nur mit `never_expires` und ohne Tage, so ein Token wirkt auch nach 100 Jahren (`TestNeverExpires`); Datenbank enthält kein Token | A3 |
| M-API-02 | Ohne gültiges Token dieselbe 401 für jeden Pfad unter `/api/v1/`, ob es ihn gibt oder nicht | Antworten für vorhandene und fehlende Agenten und Pfade sind bytegleich | A3 |
| M-API-03 | Agenten außerhalb des Rahmens wie fehlende beantwortet (404); Einladungen außerhalb des Rahmens 403 | ein Test pro Fall | A3 |
| M-API-04 | Begrenzung pro Token; jede Anfrage ins Protokoll | Grenze → 429; Einträge im Protokoll vorhanden | A3 |
| M-API-05 | Antworten enthalten nie einen privaten Schlüssel oder ein Secret; nur das Einladungs-Token, das den Fingerabdruck des Serverschlüssels trägt (D-14) | Kanarien-Test M-SEC-01 | A3 |

### 6.3 Agent ↔ Server (5.3, 5.4, Arch. 5)

| ID | Maßnahme | Test | Abschnitt |
|---|---|---|---|
| M-PROTO-01 | Der Agent erzeugt seinen Seed selbst; kein Nachrichtentyp hat ein Feld für einen privaten Schlüssel | ein bekannter Seed taucht in keiner Nachricht des Agenten auf | A3 |
| M-PROTO-02 | Der Agent führt nur Nachrichten aus, die mit dem festgehaltenen Serverschlüssel geprüft sind. Er hält den Schlüssel bei der Anmeldung nur fest, wenn er zum Fingerabdruck in der Einladung passt; danach wechselt er nur über einen Auftrag, der mit dem alten signiert ist. Keine Variable und keine Datei im Repo kann ihn ändern (D-9) | Auftrag mit anderem Schlüssel signiert → abgelehnt, nichts ausgeführt; Serverschlüssel passt nicht zum Fingerabdruck → nicht festgehalten, nächste Adresse | A3 (Wechsel B7) |
| M-PROTO-03 | Jede Nachricht doppelt signiert (ML-DSA-87 und ECDSA P-384, beide Pflicht) und verschlüsselt; Prüfungen in der festen Reihenfolge aus Arch. 5.4 | ein gekipptes Bit in jedem Teil → abgelehnt; nur eine der beiden Signaturen gültig → abgelehnt; eine Nachricht, die an einen anderen Empfänger verschlüsselt ist → abgelehnt | A3 |
| M-PROTO-04 | Zeit ±5 Minuten, Nonce-Speicher, Prüfung des Empfängers; Antworten an die Nonce der Anfrage gebunden | wiederabgespielt → abgelehnt; alte Zeit → abgelehnt und Abweichung der Uhr vermerkt; alte Antwort auf eine neue Anfrage → abgelehnt | A3 |
| M-PROTO-05 | Identität nur aus dem Schlüssel; passt ein Name im Inhalt nicht → ganze Nachricht verworfen, Protokoll `error`, Sicherheitswarnung am Agenten | Agent B schickt Daten mit dem Namen von C → abgelehnt, bei C ändert sich nichts (5.3) | A3 |
| M-PROTO-06 | Ergebnisse nur für Aufträge, die genau diesem Agenten zugestellt wurden, nur einmal; Streams an Agent, Auftrag und Sitzung gebunden | B schickt ein Ergebnis für einen Auftrag von C und öffnet einen Stream zu einem Auftrag von C → abgelehnt, bei C ändert sich nichts (5.3) | A4, B6 |
| M-PROTO-07 | Aufträge laufen ab; der Agent lehnt abgelaufene ab; Auftrags-IDs werden auch über Neustarts entdoppelt; unterbrochene Aufträge werden nicht wiederholt | abgelaufener Auftrag nicht ausgeführt; derselbe Auftrag zweimal → einmal ausgeführt, auch über einen Neustart | A4 |
| M-PROTO-08 | HTTPS Pflicht; `http://` nur mit `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED=true`, Zertifikatsprüfung aus nur mit `ROSDOCK_AGENT_INSECURE_TLS_ENABLED=true` (D-30); beides mit lauten Warnungen | `http://` ohne die Variable → Startabbruch; selbst signiertes Zertifikat ohne den Schalter → abgelehnt, mit dem Schalter → angenommen und gewarnt | A3 |
| M-PROTO-09 | Größengrenzen vor jeder Verarbeitung; strenges JSON (unbekannte Felder, doppelte Schlüssel, Daten dahinter); Grenze beim Entpacken | Tests an jeder Grenze; Fuzzing des Umschlags und jedes Nachrichteninhalts (10) | A3 |
| M-PROTO-10 | Sperren wirkt sofort: offener Poll beantwortet, Streams geschlossen, Aufträge abgebrochen, Schlüssel unbekannt | sperren während eines offenen Polls und eines offenen Streams | A3 (Poll, Schlüssel), A4 (Aufträge), B6 (Streams) |
| M-PROTO-11 | Einladung: einmal gültig, 15 Minuten, an einen Namen gebunden, nur ein Hash gespeichert, Token nur im verschlüsselten und signierten `enroll`; eine Wiederholung gelingt nur mit demselben Schlüssel | Wiederverwendung, Ablauf, anderer Name, benutztes Token mit anderem Schlüssel → abgelehnt | A3 |
| M-PROTO-12 | Der Server setzt und prüft jede Grenze pro Agent (Anfragen, Größen, Sitzungen, Rate beim Nachliefern). Der Verlauf der Starts und Stopps (D-78) nimmt aus einer Lieferung höchstens 2.000 Einträge, nur mit Zeiten im gehaltenen Zeitraum und nicht vor der Uhr des Servers, und hält sie für `ROSDOCK_CORE_METRICS_RETENTION_DAYS` | ein Agent über seinen Grenzen bekommt 429/413; andere Agenten sind nicht betroffen; ein Zustand mit Zeiten außerhalb des Zeitraums fügt dem Verlauf nichts hinzu | A3, A4.1, A5 |
| M-PROTO-13 | Lieferungen des Zustands nur, wenn neuer als der gespeicherte (Epoche, Folgenummer, Zeit); Metriken ohne Doppelte | wiederabgespielter alter voller Stand → keine Änderung | A3, A5 |
| M-PROTO-14 | Mehrere Serveradressen: Der Agent erkennt den Server nur an seinem fest eingetragenen Schlüssel, nie an Adresse oder Zertifikat; der Wechsel ändert keine Prüfung | ein Server mit gültigem Zertifikat, aber anderem Schlüssel → der Agent lehnt ab und nimmt die nächste Adresse | A3 |
| M-PROTO-15 | Fehlschläge ohne gültige Signatur pro IP und insgesamt gezählt; mit Begrenzung auf `warn` geloggt | Flut ungültiger Nachrichten → 429, die Konsole läuft nicht über | A3 |
| M-PROTO-16 | Feste Testvektoren für Schlüsselableitung, HPKE mit MLKEM1024-P384, ML-DSA-87, ECDSA P-384, Fingerabdruck und Umschlag (D-25) | eine Go-Version, die irgendeine Ausgabe ändert, lässt die CI vor einem Release scheitern | A3 |

### 6.4 Docker und Befehle (5.5)

| ID | Maßnahme | Test | Abschnitt |
|---|---|---|---|
| M-DOCKER-01 | Liste erlaubter Docker-API-Aufrufe (Arch. 8.4); verbotene Aufrufe werden vor dem Senden abgelehnt. Der offizielle Client öffnet umgestellte Verbindungen (attach, exec start) mit eigenem Dialer, an der Liste vorbei: Nur `internal/dockerapi` darf den Client importieren, und es bietet einen solchen Aufruf nur mit eigener Prüfung an (B6) | jeder verbotene Aufruf → abgelehnt, nichts erreicht den Daemon; kein anderes Paket importiert den Client | A1/A4 |
| M-DOCKER-02 | Der Agent verdeckt, bevor etwas den Host verlässt, der Server für seinen eigenen Host, bevor er den Zustand behält (derselbe Code, `internal/hostrun`): alle Werte von Umgebungsvariablen, Werte von Labels und Argumenten, die auf die Muster passen; eingebaute Muster lassen sich nicht entfernen; nur die festen Namen von nginx-proxy gehen durch (6.15) | Container mit bekanntem Geheimnis in `Env`, einem Label und dem Kommando → der Zustand zeigt nur `***` | A4 |
| M-DOCKER-03 | Aufdecken: ein signierter direkter Auftrag pro Klick; Klartext nur an die anfragende Browser-Anfrage, `no-store`, nicht gespeichert, nicht geloggt; ein Eintrag im Protokoll ohne Werte: wer, wann, Agent, Container (D-31); höchstens 30 pro Minute und Sitzung (D-82); auf dem eigenen Host des Servers läuft der Auftrag im Prozess (D-87) | das Geheimnis taucht nur in der Antwort auf „aufdecken“ auf (6.18); das Protokoll enthält den Eintrag, nie den Wert; das 31. Aufdecken einer Minute wird vor jedem Auftrag abgelehnt | A4 |
| M-DOCKER-04 | Programme ohne Shell, `--` vor Namen und Pfaden, ausdrückliche Umgebung, Zeitlimit, begrenzte Ausgabe | Namen mit Shell-Zeichen und führendem `-` kommen unverändert als ein Argument an; die Umgebung des Aufrufs enthält keine Variablen von rosdock | A1 |
| M-DOCKER-05 | Compose immer mit ausdrücklichem Projektnamen, Projektordner und Dateien; nie `--remove-orphans`, nie `-v` | `.env` mit `COMPOSE_PROJECT_NAME` / `COMPOSE_FILE` hat keine Wirkung | B2 |

### 6.5 Dateien und Pfade (5.6)

| ID | Maßnahme | Test | Abschnitt |
|---|---|---|---|
| M-FS-01 | Jeder Zugriff auf Stack-Ordner und das Arbeitsverzeichnis des Servers über `os.Root`: kein `..`, keine absoluten Pfade, keine Symlinks | Test und Fuzzing mit solchen Pfaden | A1 |
| M-FS-02 | Namen werden überall geprüft, wo sie ankommen (Oberfläche, API, Repo, Agent): Muster für Stacks, Agent als DNS-Name in Kleinbuchstaben, reservierte Namen | Test und Fuzzing an jedem Eingang | A1 |
| M-FS-03 | Inhalte des Repos aus Git-Objekten eines festen Commits; nur reguläre Dateien; Größengrenzen | Symlink, Submodul und zu große Einträge → abgelehnt | A3 |
| M-FS-04 | Der Agent schreibt nur Dateien des Stacks aus dem Repo und löscht nur Dateien aus seinem Manifest mit unveränderter Prüfsumme | fremde Dateien bleiben unberührt; geänderte Dateien werden nicht gelöscht | B2 |
| M-FS-05 | Der Agent durchsucht nie eingebundene Ordner; Übernehmen liest nur im Stack-Ordner über `os.Root`, nur Dateien, die sein eigener Scan anbietet, und nie solche, die nach ihrem Namen oder durch ihren Einsatz als `env_file` oder Secret Geheimnisse enthalten, egal was sie sonst sind, auch wenn ein anderer Stack, eine Compose-Datei ganz oben im Stack-Verzeichnis, `build.ssh` oder `docker compose --env-file` sie nutzt; zeigt ein Stack dorthin, wohin der Agent nicht folgen kann, liest er auf dem ganzen Host keine solche Datei (D-150, D-151); Datenordner und Stack-Ordner dürfen sich nicht überschneiden, geprüft von Agent und Server | Compose-Label, das auf `agent.key`, einen anderen Stack oder nach außen zeigt → nichts gelesen; `.env`, die Datei eines Secrets, das ein Container einbindet, ein Symlink oder eine Datei in einem eingebundenen Ordner → abgelehnt; überschneidende Ordner → Startabbruch | B1 |
| M-FS-06 | YAML mit Grenzen für Größe, Tiefe und Aliase | „Billion Laughs“ abgelehnt; Fuzzing | A1 |
| M-FS-07 | Neue Dateien bekommen den Besitzer der Compose-Datei; Secrets-Dateien `0600` | Besitzer und Rechte nach dem Ausrollen geprüft | B2/B3 |
| M-FS-08 | `docker compose config` auf dem Server erst nach Pfadprüfung (`include`, `extends`, `env_file` im Stack), in einem temporären Ordner, Secrets über die Umgebung des Prozesses (D-17) | Compose-Datei mit `env_file` auf den age-Schlüssel oder `include: ../../` → abgelehnt, bevor Compose läuft | B2 |

### 6.6 Repo und Git-Remote (5.7, 6.1, 6.8)

| ID | Maßnahme | Test | Abschnitt |
|---|---|---|---|
| M-REPO-01 | Kein Webhook; der Server holt nur `ROSDOCK_REPO_BRANCH` | – (es gibt keinen Endpunkt; Routentest M-AUTH-09) | A3 |
| M-REPO-02 | Eine Änderung aus dem Remote, die kein Vorspulen ist, wird nicht übernommen, sondern gemeldet | Force-Push im Remote → nichts übernommen, Meldung im Protokoll und in der Oberfläche | A3 |
| M-REPO-03 | Änderungen aus dem Remote lösen nie `remove` aus | Stack im Remote gelöscht → kein Auftrag zum Entfernen | B5 |
| M-REPO-04 | Änderungen am Vertrauen aus dem Remote brauchen eine Bestätigung; Sperren wirkt sofort; Verschlüsseln und Warteschlange nutzen nur den angenommenen Stand (Arch. 6.3) | getauschte `.pub` → alter Schlüssel bleibt der einzig gültige; neuer Empfänger → nicht genutzt; `deploy: immediate` → wirkt erst nach Annahme | A3, B3, B4 |
| M-REPO-05 | Gehärtetes git: keine Hooks, keine Submodule, keine Diff-, Merge- oder Filter-Treiber, nur HTTPS-Remotes, TLS-Zertifikat des Remotes geprüft (Arch. 8.2, D-32) | Repo mit Treibern in `.gitattributes`, `.gitmodules` und Hook-Dateien → nichts ausgeführt | A3 |
| M-REPO-06 | Klartext-Geheimnisse sucht gitleaks vor jedem Commit (Übernehmen, Editor, Ausrollen) und im ganzen Repo beim Commit der geltenden Einstellungen, also auch in dem, was vom Remote kommt; kann gitleaks nicht prüfen, wird nichts übernommen; eine übernommene Datei mit Fund kommt erst nach einer Entscheidung ins Repo, der Editor warnt, was im Repo liegt, ist der Fund `repo.secret`; der Wert, auch kein Teil davon, steht nie in einer Antwort, einem Log oder im Protokoll (D-132) | Compose-Datei mit GitHub-Token übernommen → angezeigt, ohne Entscheidung nicht committet; das Token in keiner Antwort, keinem Log, keinem Protokolleintrag; mit sops verschlüsselte Datei → nicht geprüft; `gitleaks:allow` oder eine `.gitleaksignore` in den Dateien → trotzdem gefunden | B1, erweitert in B2 und B3 (D-132) |
| M-REPO-07 | sops: nur age, Metadaten vor jedem Aufruf geprüft, ausdrücklich die angenommenen Empfänger, minimale Umgebung (D-18); nur Post-Quanten-Empfänger für age (D-27) | Datei, die einen Vault- oder KMS-Schlüssel nennt → abgelehnt, bevor sops läuft; klassischer Empfänger `age1…` oder `ssh-` → beim Verschlüsseln abgelehnt, offene Änderung nicht annehmbar; Schlüssel und Werte in keinem Argument, keiner Umgebung und keiner Datei auf einer Platte, Meldungen von sops nie weitergegeben (D-154) | B3 |
| M-REPO-08 | Eine Datei, die laut `.sops.yaml` verschlüsselt sein muss, es aber nicht ist → Protokoll und Hinweis „Passwörter ändern“ (B3), nicht ausrollen (B2) | unverschlüsselte Datei aus dem Remote → gelistet, Protokoll; Ausrollen blockiert | B3, B2 |
| M-REPO-09 | Der eigene Stack des Agenten (`<agent>/rosdock/`) wird nur mit einem Image-Digest ausgerollt, den der Server geprüft hat | geändertes Image in `<agent>/rosdock/` aus dem Remote → kein Ausrollen | B7 |

### 6.7 Verbindungen nach außen (5.9, 5.12)

| ID | Maßnahme | Test | Abschnitt |
|---|---|---|---|
| M-NET-01 | Registries nur aus der Liste `registries` in `/_rosdock.yml` (D-75; ohne den Schlüssel die neun öffentlichen der alten Version), nur HTTPS, ohne Zugangsdaten; Token-Dienste und Umleitungen nur zur Registry selbst und zu den Hosts der festen Tabelle in `docs/updates.de.md`, nur für Registries der Liste; jeder Name wird zuerst aufgelöst, jede nicht öffentliche Adresse abgelehnt (privat, Loopback, Link-Local, CGNAT, Dokumentation und andere Sonderbereiche, auch IPv4 in IPv6 und NAT64), und die Verbindung geht genau an die geprüfte Adresse; über `HTTPS_PROXY` wird der Name geprüft, bevor der Proxy ihn erneut auflöst (Review A4.4); Antworten höchstens 4 MiB, höchstens 30 Seiten und 10.000 Tags, 2 Minuten je Referenz | Umleitung auf `169.254.169.254`, Token-Adresse auf anderem Host, DNS-Antwort mit privater Adresse, eine zweite DNS-Antwort nach der Prüfung, ein Link auf einen anderen Host → abgelehnt (Tests von `netx` und `imageupd`) | A4.4 (D-75, D-129) |
| M-NET-02 | Prometheus: nur `ROSDOCK_PROMETHEUS_URL`, nur Abfragepfade, Umleitungen nur zur selben Adresse, Grenzen; `{host}` maskiert; der Browser schickt nur den Namen eines Panels und einen Zeitraum | Agentname mit Regex-Zeichen verändert keine Abfrage; unbekanntes Panel → 404 | A5 |
| M-NET-03 | Keine Verbindungen außer zu Registries, dem Git-Remote, Prometheus und (Agent) dem Server, dazu (Agent) einem eingerichteten Nginx Proxy Manager, sobald O-5 entschieden ist, und (Server) den DNS-Servern der DNS-Prüfung, die der Admin einträgt (D-162: höchstens fünf, einfach, über TLS oder über HTTPS; HTTPS ohne Proxy und ohne Weiterleitungen, TLS gegen die Wurzeln des Systems plus `ROSDOCK_NET_DNS_CHECK_CA_FILE`); Docker nur über seinen lokalen Socket; keine Telemetrie | jeder HTTP-Client und jeder Dialer entsteht an einer Stelle (`internal/netx`), die das Ziel prüft; ein Test des Syntaxbaums findet jede andere | A1 |

### 6.8 Oberfläche (5.10)

| ID | Maßnahme | Test | Abschnitt |
|---|---|---|---|
| M-UI-01 | CSP ohne `unsafe-inline` und `unsafe-eval`, nur eigene Quellen (Nonces nur, wo eine Bibliothek sie braucht; bisher keine; Bilder auch aus `blob:`-Adressen, die nur die Seite selbst erzeugen kann, für den PNG-Export, D-140), Trusted Types (`require-trusted-types-for 'script'`, nur die Policies `vue` und `rosdock-sw`); `nosniff`, `Referrer-Policy: same-origin`, `frame-ancestors 'none'`, `Permissions-Policy`, HSTS, wenn rosdock TLS selbst macht | Kopfzeilen bei jeder Art von Antwort geprüft; keine Direktive der CSP nennt eine fremde Quelle, und `blob:` steht nur in `img-src` (`TestPolicy`); die Ende-zu-Ende-Tests schlagen bei jeder Verletzung von CSP oder Trusted Types und bei jeder Anfrage an einen anderen Server fehl; die CI durchsucht Quelltext und Build nach fremden Quellen (D-112) | A2 |
| M-UI-02 | Kein `v-html` und kein `innerHTML` mit Daten; eine Lint-Regel in CI; der Netzplan zeichnet Namen als SVG-Text; das Markdown der Aufgaben wird aus seinen Tokens zu Vue-Elementen, HTML darin bleibt Text, Links nur `http`, `https` und `mailto`, keine Bilder (D-160) | XSS-Nutzlasten in Containernamen, Labels, Dateinamen, Hosts von Routen, Labels aus Prometheus und im Text von Aufgaben erscheinen als Text (Playwright, `markdown.test.ts`) | A2, A4, A6 |
| M-UI-03 | Fehlermeldungen ohne interne Details | provozierter interner Fehler → nur ein Code | A2 |
| M-UI-04 | SVG-Export ohne Skripte und ohne Verweise nach außen, die Schrift eingebettet; PNG ohne Text-Chunks; ein anonymer Export wird auf dem Server anonymisiert, kein echter Name erreicht den Browser außer den Stacknamen, wenn sie bleiben, und öffentlichen Images (D-140) | Export mit feindlichen Namen enthält kein `<script>`, kein `href`, kein `<image>` und kein `<foreignObject>`; das PNG behält nur die Chunks des Bildes; bekannte Werte eines Test-Hosts stehen in keinem anonymen Export, Netzplan und Erreichbarkeit sind davor und danach gleich (`internal/server/export`) | A5 |

### 6.9 Secrets im Betrieb (5.11)

| ID | Maßnahme | Test | Abschnitt |
|---|---|---|---|
| M-SEC-01 | **Kanarien-Test:** Bekannte Geheimnisse (Passwort, TOTP-Geheimnis, Tokens, Einladungs-Tokens, age-Schlüssel, Seeds, Werte von Umgebungsvariablen) gehen durch jeden Weg; durchsucht werden Logs (auch bei `debug`), Protokoll, Datenbankdatei, Commits, Exporte, API-Antworten und Fehlermeldungen | keine Kanarie gefunden, außer in der Antwort auf „aufdecken“ und in den einmaligen Antworten, die ein Maschinen-Token oder eine Einladung anlegen (M-API-01, M-API-05) | A2, in jedem Abschnitt erweitert |
| M-SEC-02 | Zentrale Schwärzung aller Log-Ausgaben: bekannte Geheimnisse und Felder mit verdächtigen Namen → `***` | wie M-SEC-01 mit `ROSDOCK_LOG_LEVEL=debug` | A1 |
| M-SEC-03 | Inhalte von Shells und Container-Logs werden nie aufgezeichnet oder geloggt | in eine Shell getippte Kanarie → nirgends gefunden | B6 |
| M-SEC-04 | Agenten bekommen nur die Variablen ihrer eigenen Stacks; nie den age-Schlüssel; `DOCKER_CONFIG` pro Auftrag wird danach gelöscht | Auftragsinhalt für Agent B enthält kein Secret von Agent A | B3 |
| M-SEC-05 | Auftragsinhalte mit Secrets auf Anfrage erzeugt, nie gespeichert (D-20) | nach dem Ausrollen enthalten Datenbank und Job-Logs keine Kanarie | B2/B3 |
| M-SEC-06 | Schlüsseldateien (Seed des Servers, age-Schlüssel) mit `0600` angelegt; Zugriff für Gruppe oder andere → Startabbruch | Datei mit `0644` → Startabbruch | A3, B3 |
| M-SEC-07 | Nachrichten mit Secrets werden nicht komprimiert (D-21) | Flag an einer Nachricht mit Auftragsinhalt gesetzt → abgelehnt | B2 |

### 6.10 Container und Lieferkette (5.12)

| ID | Maßnahme | Test | Abschnitt |
|---|---|---|---|
| M-SUP-01 | Images ohne Shell, wo möglich; `read_only`, `cap_drop: [ALL]` plus `CHOWN`, `DAC_OVERRIDE`, `FOWNER` (D-3), `no-new-privileges` | CI prüft die Einstellungen der Images und jedes Beispiel in `examples/` | A1 |
| M-SUP-02 | Programme in den Images mit fester Version und geprüfter Prüfsumme (`build/checksums.txt`, für gitleaks `build/gitleaks/go.sum`; gegen die Prüfsummen-Datei des Releases oder die Go-Prüfsummen-Datenbank, wo es sie gibt; die Docker-CLI hat keine, ihre Prüfsumme wird beim ersten Download festgehalten). git mit fester Version aus Alpine-Paketen, deren Signaturen apk prüft; seine Bibliotheken folgen den Sicherheits-Updates von Alpine 3.25 und stehen mit Version im Image (D-36) | CI-Build scheitert bei falscher oder fehlender Prüfsumme | A1 |
| M-SUP-03 | CI: `govulncheck`, `go vet`, `staticcheck`, `gosec`, `npm audit` und `npm audit signatures`, Semgrep, Lizenz-Check (Go und npm), SBOM | CI | A1, A2 |
| M-SUP-04 | Build-Test: Das Agent-Programm enthält keine Pakete der Oberfläche, von SQLite, git oder sops | Build-Test | A1 |
| M-SUP-05 | Selbst-Update: Der Server prüft die cosign-Signatur (ECDSA, Standardbibliothek, Schlüssel eingebaut; Verfahren nach O-14); Agenten ziehen nur per Digest aus einem signierten Auftrag | unsigniertes Image, falsche Signatur → kein Update | B7 |
| M-SUP-06 | 2FA, Branch-Schutz mit den Prüfungen der CI als Pflicht vor jedem Merge (D-133), jede Änderung über einen Pull Request nach `dev`, getrenntes Sicherheits-Review pro Abschnitt | organisatorisch, in jedem Review geprüft | alle |
| M-SUP-07 | sops im Server-Image hat Version 3.12.0 oder neuer (Post-Quanten-Schlüssel für age, D-27) | die CI liest die Version aus dem gebauten Image und scheitert unter 3.12.0 | A1 |
| M-SUP-08 | Interne Test-Images (D-89): nur aus einem Stand nach allen Prüfungen, signiert | interner Ablauf | CI (D-89) |
| M-SUP-09 | Export nach GitHub (D-134): nur von Hand und nur ein intern getesteter Stand; der Job bricht ab, wenn ein interner Pfad oder Name, ein Geheimnis (gitleaks) oder eine fremde Identität im ganzen exportierten Verlauf steht, wenn der neueste Stand nicht der getestete ist oder wenn der Push kein reines Anhängen wäre; ein veröffentlichter Tag wird nie verschoben; jeder Deploy-Key schreibt nur in sein eines Repo und liegt nicht auf GitHub | eigener Test des Exports vor jedem Lauf; gitleaks muss einen erfundenen Schlüssel finden, sonst bricht der Export ab | V1.4 |
| M-SUP-10 | Workflows auf GitHub (D-136, D-137): Pull Requests lesen nur, bekommen keine Secrets, kein `pull_request_target`, Actions auf einen Commit festgelegt; kein Secret außer dem automatischen Token; nur Runner, die GitHub betreibt; Workflows aller fremden Beitragenden nur nach Freigabe durch den Auftraggeber; Schreibrechte nur je Job (`packages`, `id-token`, `attestations` zum Veröffentlichen der Images, `contents` nur zum Anlegen des Releases eines Tags) im Image-Workflow bei einem Push auf `main` oder einem Tag `v*`, dazu `security-events` für die Ergebnisse von CodeQL; ein Ruleset auf `main` und auf Tags `v*`, an dem nur der Deploy-Key des Exports vorbeikommt; 2FA in der Organisation Pflicht; Images per Digest gepusht, ohne Schlüssel signiert und mit SLSA-Herkunftsnachweis versehen, bevor sie getaggt werden | der Test `tools/workflows` (in der CI auf GitHub und intern) liest jeden Workflow und schlägt fehl bei `pull_request_target` oder `workflow_run`, bei einem Workflow ohne eigene `permissions`, bei einer Action ohne Commit-Hash oder einem Image ohne Digest bei einem Schreibrecht für einen ganzen Workflow oder in einem Job, der nicht dafür da ist (`packages`, `id-token`, `attestations` nur im Job der Images, `contents` nur im Job des Releases, der nur bei einem Tag `v*` laufen darf, `security-events` nur im Job von CodeQL), und bei jedem Schreibrecht in einem Workflow, den ein Pull Request startet, außer `security-events` von CodeQL, bei einem Runner, den nicht GitHub betreibt, und bei jedem Secret außer dem automatischen Token; er hat für jede Regel einen Fall, der fehlschlagen muss; `cosign verify` nach Identität und `gh attestation verify` im selben Job nach dem Signieren | V1.2 |
| M-SUP-11 | Übernahme von GitHub (D-138): nur lesend, mit einem fein abgestuften Token nur zum Lesen; Texte von Fremden werden nie gerendert und nie als Anweisung behandelt; Werte aus dem Secret Scanning werden nie übernommen | eigene Tests | V1.3 |

### 6.11 Logs und Verfügbarkeit (6.16, 7)

| ID | Maßnahme | Test | Abschnitt |
|---|---|---|---|
| M-LOG-01 | Gleiche Meldung höchstens einmal in 10 Minuten mit Zähler | 1000 gleiche Warnungen → eine Zeile mit Zähler | A1 |
| M-AVAIL-01 | Grenzen und Zeitlimits überall: Zeitlimit für Kopfzeilen, Größe von Anfragen, SSE-Verbindungen pro Sitzung, Streams, Warteschlange. Ansichten, die aus den Daten eines Hosts berechnet werden, kosten so viel, wie ihr Ergebnis enthält, nicht so viel, wie der Host schickt: Das Stack-Raster des IP-Plans besucht nur die Blöcke seines Bereichs (höchstens 1 024, je Block höchstens 8 Netze genannt), der Graph führt höchstens 4 000 Linien | langsame Kopfzeilen laufen ab; zu große Anfragen → 413; 2 000 Netze mit 64 Subnetzen bis `0.0.0.0/1` → Raster weit unter einer Sekunde (`TestStackGridHostile`); 4 800 Linien → Graph ohne Linien (`graph.test.ts`) | A1–A3, A4.2 |
| M-AVAIL-02 | Der Server drosselt das Nachliefern von Metriken (7) | Lasttest: 1000 Agenten liefern nach einer Stunde Ausfall des Servers nach | A5 |
| M-AVAIL-03 | Schonfrist nach einem Neustart des Servers, bevor Agenten als nicht erreichbar gelten (6.23) | Neustart → kein Agent rot innerhalb der Schonfrist | A3 |

---

## 7. Dieses Dokument aktuell halten

- Jedes Review (`docs/security/reviews/<abschnitt>.md`) sagt, ob dieses Modell noch stimmt, und passt es sonst an.
- Ein neuer Endpunkt, Nachrichtentyp, Befehl, eine neue Datei oder ein neues Recht ohne Eintrag hier ist ein Fund im Review.
- Bewusst akzeptierte Risiken (Abschnitt 4) kommen nur mit Begründung dazu, nie still.
