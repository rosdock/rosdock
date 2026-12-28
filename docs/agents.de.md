# Agenten

*English: [agents.md](agents.md)*

Auf jedem Docker-Host, den rosdock verwaltet, läuft ein Agent. Er baut jede Verbindung selbst auf, per HTTPS zum Server; einen offenen Port braucht er nicht. Er hat den vollen Docker-Socket und ist damit root auf seinem Host (Bedrohungsmodell R-1). Jeder Agent hat einen eigenen Schlüssel, den er beim ersten Start selbst erzeugt; der Server kennt ihn nur über diesen Schlüssel.

## Vor dem ersten Agenten

- **Adressen des Servers.** Die Agenten erreichen den Server unter den Adressen in `ROSDOCK_AGENT_SERVER_URLS` des Servers, die bevorzugte zuerst; ohne die Variable unter `ROSDOCK_HTTP_UI_URL`. Der Reverse-Proxy leitet `/agent/v1/` weiter wie die Oberfläche. Adressen, die nur Agenten bedienen sollen (ein VPN-Name, eine LAN-Adresse), auf den Agent-Port `ROSDOCK_HTTP_AGENT_PORT` zeigen lassen; er bedient nur `/agent/v1/`.
- **Zertifikate.** Ein Zertifikat einer öffentlichen CA geht ohne weiteres. Für eine eigene CA deren Zertifikate dem Agenten in `ROSDOCK_AGENT_SERVER_CA_FILE` geben. `ROSDOCK_AGENT_INSECURE_TLS_ENABLED` und `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED` gibt es für Tests; der Agent warnt jede Stunde, solange sie gesetzt sind. Kein Schutz hängt an TLS: Jede Nachricht ist mit den Schlüsseln beider Seiten signiert und verschlüsselt (Architektur 5).
- **Der Fingerabdruck des Servers.** Die Seite *Agenten* zeigt den Fingerabdruck des Server-Schlüssels. Er ist Teil jeder Einladung; ein Agent nimmt nur einen Server an, dessen Schlüssel dazu passt, und schreibt den Fingerabdruck beim Start ins Log.

Alle Variablen beschreibt [configuration.de.md](configuration.de.md).

## Einen Agenten in der Oberfläche anlegen

1. Auf der Seite *Agenten* *Agent anlegen* wählen: ein Name (ein DNS-Name in Kleinbuchstaben wie `nas.example.org`; er lässt sich später nicht ändern), wahlweise ein Standort, und die Server-Adressen für diesen Agenten.
2. rosdock zeigt die Einladung: das Token (nur jetzt sichtbar, einmal gültig, 15 Minuten), den Fingerabdruck des Server-Schlüssels und einen Shell-Block für den neuen Host. Der Shell-Block schreibt `/opt/rosdock/compose.yaml` und `/opt/rosdock/secrets/invite-token` und startet den Agenten, der seinen Schlüssel in `/opt/rosdock/data` ablegt. `/opt/rosdock` ist der eigene Ordner von rosdock, außerhalb des Stack-Ordners `/opt/docker` (Architektur D-19, D-91).
3. Den Shell-Block in eine root-Shell auf dem neuen Host einfügen. Der Agent erzeugt seinen Schlüssel, prüft den Schlüssel des Servers gegen den Fingerabdruck und meldet sich an. Die Seite des Agenten zeigt ihn als *verbunden*, mit seiner Schlüssel-ID.
4. `secrets/invite-token` und die Zeile `ROSDOCK_AGENT_INVITE_TOKEN_FILE` aus `compose.yaml` löschen, dann `docker compose up -d`. Solange die Variable gesetzt ist, warnt der Agent bei jedem Start.

Der Shell-Block enthält das Token; es landet also in der Shell-Historie des Hosts. Es ist wertlos, sobald der Agent angemeldet ist oder die 15 Minuten um sind. Eine nicht benutzte Einladung lässt sich auf der Seite des Agenten durch eine neue ersetzen; die alte wird ungültig.

## Auf der Kommandozeile des Servers

```sh
docker exec rosdock-server rosdock-server agent invite nas.example.org --site home
```

Der Befehl fragt den laufenden Server über dessen Admin-Socket, mit denselben Prüfungen und demselben Protokolleintrag wie die Oberfläche (ausgelöst von `rosdock-cli`). Er gibt die Einladung und den Shell-Block aus. Optionen: `--server-urls https://a,https://b` (andere Adressen als die Liste des Servers), `--replace` (siehe unten), `--token-only` (nur das Token, für Skripte).

## Mit Ansible

[`examples/ansible/agent.yml`](../examples/ansible/agent.yml) installiert Agenten und meldet sie über die Maschinen-API an. Es braucht ein Maschinen-Token mit den Rechten `agent:read` und `agent:invite`:

1. Auf der Seite *API-Tokens* ein Token anlegen (im Modus `password` verlangt das eine erneute Bestätigung). Seinen Rahmen auf die Standorte oder Namensmuster der Hosts begrenzen; um neue Agenten in einen Standort zu legen, muss der Rahmen diesen Standort nennen. Wenn möglich, auch seine Adressbereiche auf den Ansible-Controller begrenzen. Ein Token läuft nach 90 Tagen ab, wenn nichts anderes gewählt wird; für ein Playbook, das jahrelang läuft, darf es nie ablaufen (Architektur D-113): dann die Adressbereiche begrenzen und das Token widerrufen, sobald es nicht mehr gebraucht wird.
2. Das Playbook mit dem Token in der Umgebung starten. Das Token erscheint nie in der Ausgabe (`no_log`).

   ```sh
   export ROSDOCK_API_TOKEN='rdt1.…'
   ansible-playbook -i inventory.ini agent.yml -e rosdock_url=https://rosdock.example.com
   ```

Das Playbook ist idempotent. Für jeden Host schlägt es den Agenten nach; ein neuer Agent, oder einer, der sich nie angemeldet hat, bekommt eine Einladung, seine Compose-Dateien unter `/opt/rosdock` und sein Token. Ist der Agent angemeldet, löscht das Playbook das Token und startet den Agenten ohne es. Ein angemeldeter Agent mit seinem Schlüssel in `/opt/rosdock/data` wird nur gestartet. Ist der Agent gesperrt oder fehlt sein Schlüssel (ein neu installierter Host), bricht das Playbook mit einer Meldung ab; siehe *Ersetzen*. Die Kommentare am Anfang des Playbooks nennen seine Einstellungen.

## Maschinen-API

Jede Anfrage braucht `Authorization: Bearer <token>`. Ohne gültiges Token antwortet jeder Pfad unter `/api/v1/` mit demselben `401`. Agenten außerhalb des Rahmens des Tokens werden wie fehlende beantwortet. Jede Anfrage steht im Protokoll; jedes Token darf 60 Anfragen pro Minute stellen (30 auf einmal).

| Anfrage | Recht | Antwort |
|---|---|---|
| `GET /api/v1/agents` | `agent:read` | alle Agenten im Rahmen, nicht erreichbare zuerst; `?status=` filtert nach `never`, `connected`, `delayed`, `unreachable`, `docker_missing`, `revoked` oder `muted` |
| `GET /api/v1/agents/<name>` | `agent:read` | `200` mit dem Agenten, `404` |
| `POST /api/v1/agents/<name>/invite` | `agent:invite` | `201` mit `invite_token`, `expires`, `server_urls`, `server_fingerprint`; `409`, wenn der Agent angemeldet (`agent.exists`) oder gesperrt ist (`agent.revoked`); freiwilliger Inhalt `{"site": "…", "server_urls": ["…"]}`; einen Standort, den der Agent noch nicht hat, muss der Rahmen des Tokens nennen (oder alle Agenten), sonst `403` |
| `POST /api/v1/agents/<name>/replace` | `agent:replace` | `201` wie oben; der alte Schlüssel ist sofort ungültig; `404`, wenn es den Agenten nicht gibt |
| `GET /api/v1/health/agents` | `agent:read` | die Zahl der Agenten im Rahmen je Zustand, für die Überwachung |

## Erreichbarkeit

| Zustand | Bedeutung |
|---|---|
| nie verbunden | angelegt, aber die Einladung wurde noch nicht benutzt |
| verbunden | Kontakt innerhalb von `ROSDOCK_AGENT_STALE_AFTER_SECONDS` (Vorgabe 120) |
| verzögert | länger kein Kontakt |
| nicht erreichbar | kein Kontakt seit mehr als `ROSDOCK_AGENT_DEAD_AFTER_SECONDS` (Vorgabe 300): rot, oben in der Liste und in der Navigation gezählt |
| Docker fehlt | verbunden, aber der Docker-Socket auf dem Host antwortet nicht |
| gesperrt | sein Schlüssel ist ungültig; er braucht eine Ersetzung |

Nach einem Start des Servers wird innerhalb von `ROSDOCK_AGENT_DEAD_AFTER_SECONDS` kein Agent rot. Um einen Host ohne Warnungen zu warten, seinen Agenten auf dessen Seite bis zu einem Zeitpunkt stummschalten; er bleibt dann grau und wird nicht gezählt. Die Stummschaltung ist ein Commit in `<agent>/_rosdock.yml` ([repository.de.md](repository.de.md)). Geht die Uhr eines Hosts um mehr als 5 Minuten falsch, lehnt der Server seine Nachrichten ab, und die Seite des Agenten sagt das; auf dem Host NTP einrichten.

## Ersetzen und sperren

- **Sperren** (Seite des Agenten, im Modus `password` mit erneuter Bestätigung): Der Schlüssel ist sofort ungültig, eine offene Verbindung endet. Ein gesperrter Agent verbindet sich nur über eine Ersetzung wieder.
- **Ersetzen** (Seite des Agenten, im Modus `password` mit erneuter Bestätigung, `--replace` auf der Kommandozeile oder die API mit `agent:replace`): Der alte Schlüssel wird gesperrt und eine neue Einladung für denselben Namen erstellt. Den Agenten auf dem Host mit **leerem Datenordner** starten, denn der alte enthält den alten Schlüssel:

  ```sh
  cd /opt/rosdock && docker compose down && rm -rf data
  ```

  danach das neue Token schreiben und den Agenten starten wie einen neuen. Mit Ansible: `-e rosdock_agent_replace=true` und ein Token, das auch `agent:replace` hat; das Playbook löscht den Datenordner selbst.

Ein Agent, dessen Datenordner verloren ist, braucht immer eine Ersetzung. Jede Ersetzung und jede Sperre ist ein Commit nach `_agents/<agent>.pub` und ein Eintrag im Protokoll.

## Der eigene Host des Servers

Der Host des Servers braucht keinen Agenten. Der Server liest ihn selbst, mit dem Code des Agenten und ohne Netz, unter dem Namen `ROSDOCK_CORE_HOST_NAME`; kein Agent kann diesen Namen bekommen. Binde den Docker-Socket in den Server ein, wie in [examples/server](../examples/server/compose.yaml); bei einem anderen Pfad setze `ROSDOCK_DOCKER_HOST_URL`. Über den Socket ist der Server root auf seinem Host, wie jeder Agent auf seinem.

Der Host hat keinen Schlüssel und keine Einladung. Man kann ihn darum nicht sperren, ersetzen oder stummschalten, und die Liste der Agenten zeigt ihn nicht. Werte werden von denselben `redact_patterns` verdeckt wie bei einem Agenten (`<host>/_rosdock.yml`), und einen aufzudecken ist ein Auftrag wie bei einem Agenten, mit einem Eintrag im Audit-Log. Ohne Socket startet der Server trotzdem und schreibt einmal ins Log, dass er Docker nicht lesen kann.

## Die Stacks eines Hosts

Der Reiter *Stacks* eines Hosts zeigt seine Compose-Stacks und vergleicht ihre Dateien mit dem Repo von rosdock. Für die Dateien muss rosdock den Ordner mit deinen Stacks sehen, je Stack ein Ordner: `/opt/docker/<stack>/compose.yaml`. Die Compose-Datei der Einladung und die [Beispiele](../examples) binden `/opt/docker` beschreibbar ein, damit rosdock dort auch ausrollen kann. Wurde rosdock schon früher installiert, in seiner `compose.yaml` auf dem Host unter `volumes` diese Zeile ergänzen oder `:ro` an ihrem Ende entfernen und `docker compose up -d` ausführen:

```yaml
      - /opt/docker:/opt/docker
```

Mit `:ro` am Ende zeigt rosdock die Dateien weiter, vergleicht sie und übernimmt Stacks, rollt auf diesem Host aber nicht aus; die Seite des Hosts sagt das. Beschreibbar eingebunden kann der Agent, und der Server für seinen eigenen Host, jede Datei in diesem Ordner ändern; über den Docker-Socket können beide auf dem Host ohnehin weit mehr.

Liegt dein Ordner woanders? Dann beide Teile der Zeile ändern und `ROSDOCK_DOCKER_STACKS_DIR` auf denselben Pfad setzen. Den eigenen Ordner von rosdock, `/opt/rosdock`, außerhalb lassen: In seinem Datenordner liegt der Schlüssel.

rosdock liest den Ordner nach seinem Start, jede Stunde und kurz nachdem sich Container geändert haben; *Neu lesen* macht es sofort. Es sendet nur Namen, Größen und Prüfsummen. `.env`, private Schlüssel, Dateien unter `env_file` und `secrets` einer Compose-Datei und andere Dateien, die nach ihrem Namen Passwörter enthalten, öffnet es nie, und es lässt Ordner weg, die ein Container einbindet, dazu Datenbanken, Logs und Symlinks (Architektur D-150, D-151). Ein Agent, der dafür zu alt ist, wird auf der Seite genannt; aktualisiere ihn.

## Ein neuer Stack

*Neuer Stack* im Reiter *Stacks* eines Hosts beginnt einen Stack, den der Host noch nicht hat. Zuerst gibst du ihm einen Namen, mit den Regeln eines Compose-Projekts: Kleinbuchstaben, Ziffern, `-` und `_`, am Anfang ein Buchstabe oder eine Ziffer. Schon beim Tippen sagt rosdock, ob der Host einen Stack dieses Namens schon hat, im Repository oder als Ordner mit einer Compose-Datei. Dann wählst du, womit er beginnt:

- **Einer einfachen Compose-Datei**: ein Dienst mit einem Image, den du an das anpasst, was der Stack braucht.
- **Einer Vorlage**: ein Ordner unter `_templates/` im Repository, etwa `_templates/web/compose.yaml`, mit allen seinen Dateien. rosdock bringt keine Vorlagen mit; du legst sie selbst ins Repository.
- **Einer Kopie eines Stacks**: die Dateien eines Stacks im Repository, von diesem Host oder einem anderen. Seine `.env` und Dateien mit Passwörtern bleiben zurück; die Werte, die seine Compose-Dateien brauchen, werden neu abgefragt, und Dateien mit Passwörtern, etwa eine unter `env_file`, legst du im Editor neu an. Hat rosdock ein Passwort aus einer Konfigurationsdatei der Quelle in deren `.env` verschoben, liest die Kopie es ebenfalls dort: Sein Wert wird beim Speichern mit den anderen abgefragt, und der Name kommt für den neuen Stack in die Datei des Hosts. Das gilt für eine Datei, die Namen und Ordner behält; umbenannt liest sie den Wert nicht mehr.
- **Einem Eintrag im Archiv**: Ein entfernter Stack kommt mit seinen Dateien und seiner `.env` zurück; du stellst ihn auf der Seite des Eintrags wieder her (siehe [Das Archiv](#das-archiv)).

Hat der Host einen IP-Plan (siehe [IP-Plan, Netzplan und Farben](repository.de.md#ip-plan-netzplan-und-farben-a42)), plant *Netze planen* unter der Quelle die Netze des Stacks, wie es der Planer des IP-Plans tut: Der Stack bekommt ein eigenes Netz mit dem nächsten freien Bereich des Stack-Bereichs, und der Dienst, den du wählst, tritt den Netzen der Zwecke bei, die du anhakst, etwa dem des Reverse-Proxys; Traefik erfährt dann das Netz, über das es ihn erreicht. Eine Kopie bekommt für Subnetze, die der Host schon nutzt, immer freie, auch ohne den Haken. Der Editor zeigt, was sich geändert hat und was zu prüfen ist. Der Reverse-Proxy und andere Hubs treten den neuen Netzen nur mit einem Befehl auf dem Host bei: Die Seite des Stacks zeigt die Befehle nach dem Speichern einmal, kopiere sie dann.

Hat der Host einen Traefik-Proxy, schreibt *Über Traefik erreichbar machen* die Labels dafür in die Compose-Datei: Du gibst die Adresse an, etwa `app.example.org`, den Port, auf dem der Dienst in seinem Container lauscht, und den Login-Dienst. Die Entrypoints, das Zertifikat und die Login-Middleware kommen von dem, was die meisten Routen des Proxys nutzen, damit die neue Route aussieht wie die anderen. Übernommen wird nur die Login-Middleware: Haben deine anderen Routen noch mehr davor, etwa eine IP-Freigabeliste, trage das im Editor ein. Ohne Login hakst du *Ohne Login, absichtlich öffentlich* an und gibst einen Grund an: rosdock schreibt ihn in die Labels `rosdock.auth: public` und `rosdock.auth.reason`, damit die Route nicht als offen zählt. Hat keine Route des Proxys einen Login-Dienst, den rosdock kennt, gibt es nur diesen Haken. Traefik muss ein Netz mit dem Dienst teilen, sonst warnt der Editor (nicht, wenn Traefik im Netz des Hosts läuft): Hake unter *Netze planen* das Netz des Reverse-Proxys an, wenn der Host einen IP-Plan hat, oder füge eins im Editor hinzu. Bekommt die Route ihr Zertifikat von Let's Encrypt, warnt der Editor auch bei einer Adresse, die keins bekommt, etwa einer IP-Adresse oder einem Namen des Heimnetzes wie `app.lan`. Für Caddy und nginx-proxy schreibt rosdock noch keine Labels; trage sie im Editor ein. Die DNS-Prüfung sieht sich die neue Adresse an, sobald der Stack läuft.

Danach öffnen sich die Dateien im Editor. Bis zum Speichern gibt es sie nur auf dieser Seite: Verlässt du sie oder lädst du sie neu, sind die Dateien weg. *Anderer Name* gibt dem Stack einen anderen Namen, ohne dass sie verloren gehen, etwa wenn der Host den Namen inzwischen hat. *Speichern* prüft die Dateien auf dem Host mit `docker compose`, prüft sie wie der Editor eines Stacks mit gitleaks auf Passwörter und legt den Stack in einem Commit im Repository an. Lesen die Compose-Dateien eine Variable ohne Standardwert, fragt die Seite nach ihrem Wert; er kommt verschlüsselt in die `.env` des Stacks, mit denselben Regeln wie beim Wiederherstellen aus dem Archiv. Gestartet wird nichts: Die Seite des Stacks folgt und sagt das. *Speichern und ausrollen* öffnet dort außerdem den Dialog *Ausrollen*.

## Einen Stack ausrollen

Ein Stack, der im Repo von rosdock liegt, hat auf seiner Seite den Knopf *Ausrollen*. rosdock schreibt dann die Dateien des Stacks aus dem Repo in seinen Ordner auf dem Host und startet ihn mit Docker Compose (`pull`, `build`, `up -d`). Dateien, die es nicht selbst geschrieben hat, fasst es nie an; eine früher geschriebene Datei, die das Repo nicht mehr hat, entfernt es.

Bevor sich etwas ändert, prüft der Host die Dateien mit `docker compose config`. Der Dialog zeigt, was dabei herauskam:

- **Was Compose sagt.** Lehnt Compose die Dateien ab, zeigt der Dialog die Meldung, und es gibt nichts auszurollen; die Datei im Repo korrigieren.
- **Zugriff auf den Host.** Dienste, die mehr bekommen als ein gewöhnlicher Container, stehen in einer Liste: `privileged`, zusätzliche Linux-Rechte, Geräte des Hosts, Ordner und Dateien des Hosts außerhalb des Ordners des Stacks, das Netzwerk oder die Prozesse des Hosts, ausgeschalteter Schutz und Volumes, die nicht zum Stack gehören. Was seit dem letzten Ausrollen des Stacks auf diesem Host neu ist, ist mit *neu* markiert; *Jetzt ausrollen* bestätigt das dann, und liegt die letzte Eingabe des Passworts länger zurück, fragt rosdock noch einmal danach. Ein Bind des Stack-Verzeichnisses oder eines Ordners darüber und einer des Docker-Sockets wird mit dem benannt, was er gibt: Zugriff auf alle Stacks oder auf den ganzen Host. Wurde der Stack zwischen Prüfung und Klick anders ausgerollt und bekäme jetzt mehr Zugriff, prüft der Dialog noch einmal und zeigt das Neue, bevor er ausrollt. Beim ersten Ausrollen durch rosdock gilt alles als neu.
- **Gestoppte Dienste.** Ein Dienst, den jemand gestoppt hat (von Hand, durch Sablier oder ein Backup-Skript), bleibt gestoppt, außer *Gestoppte Dienste auch starten* ist angehakt. Ist der ganze Stack gestoppt, schreibt rosdock ohne das Häkchen nur die Dateien und lädt die Images.
- **Übrig gebliebene Container.** Hat ein Dienst noch einen Container auf dem Host, steht aber nicht mehr in den Compose-Dateien (etwa weil du ihn umbenannt oder gelöscht hast), nennt der Dialog ihn. Mit *Übrig gebliebene Container entfernen* stoppt und entfernt das Ausrollen diese Container (`docker compose up --remove-orphans`); ihre Volumes bleiben. Docker Compose entfernt dabei auch beendete Container von `docker compose run`. Ohne das Häkchen laufen sie weiter wie bisher. Startet das Ausrollen gar nichts, weil alle Dienste gestoppt bleiben, bleiben auch diese Container; der Dialog sagt das.

*Jetzt ausrollen* öffnet die Seite des Auftrags. Sie zeigt, ob der Auftrag wartet, läuft oder fertig ist, und das Protokoll von Docker Compose, sobald es kommt. Am Ende steht dort, wie viele Dateien geschrieben und entfernt wurden und welche Dienste neu gestartet wurden, weil sich eine Datei geändert hat, die sie einbinden: rosdock startet einen solchen Dienst selbst neu, da `docker compose up -d` ihn mit dem alten Inhalt der Datei weiterlaufen ließe. Ging etwas schief, steht dort, was, und wo es zu ändern ist.

Eine Datei, die auf dem Host geändert wurde, seit rosdock sie geschrieben hat, wird nicht überschrieben: Das Ausrollen hält an, bevor es etwas schreibt, und die Seite des Auftrags listet die Dateien auf. Hat rosdock die Dateien des Hosts zuletzt vor dem Anhalten gelesen, lässt die Seite den Host sie zuerst neu lesen. Für jede Datei gibt es eine Wahl:

- **Fassung vom Host nehmen** übernimmt, was der Host hat, ins Repo, wie auf der Seite des Stacks. Dateien, die rosdock nicht liest, etwa eine `.env`, die es nicht übernehmen darf, lassen sich nicht übernehmen; sie überschreiben oder auf dem Host von Hand zurückändern.
- **Unterschied ansehen** zeigt Zeile für Zeile, was der Host hat und was das Repo hat. Zeilen mit einem Wert deiner `.env` (ab 6 Zeichen, ab 3 bei einem Wert, den rosdock dorthin verschoben hat) und Zeilen, in denen gitleaks ein Passwort oder einen Schlüssel findet, sind auf beiden Seiten verborgen; die `.env` und Dateien, in die rosdock verschobene Secrets einsetzt, werden nie gezeigt.
- **Überschreiben und ausrollen** rollt den neuesten Stand des Repos noch einmal aus und ersetzt die nicht übernommenen Dateien dadurch. Was auf dem Host darin geändert wurde, geht verloren. rosdock überschreibt eine Datei nur so, wie du ihren Unterschied zuletzt gesehen hast, oder, wenn du nicht nachgesehen hast, so, wie sie beim Anhalten war: Ändert sie sich dazwischen noch einmal, hält das Ausrollen wieder an. Hat das Repo seit dem Vergleich ein neues Commit bekommen, sagt der Dialog es.

Sind alle Dateien übernommen oder stimmen wieder mit dem Repo überein, startet *Jetzt noch einmal ausrollen* das Ausrollen wie sonst. Das Protokoll nennt die Dateien, die ein Ausrollen überschrieben hat.

Auf einem Host, dessen Stack-Verzeichnis mit `:ro` eingebunden ist, und bei einem zu alten Agent gibt es *Ausrollen* nicht; die Seiten des Hosts und des Stacks sagen, was zu ändern ist.

## Einen Stack entfernen

Die Seite eines Stacks hat den Knopf *Entfernen*. Der Dialog zeigt zuerst, was vom Host weggeht:

- **Container und Netze.** Die Container des Stacks werden mit `docker compose down` gestoppt und entfernt, zusammen mit seinen Netzen und mit Containern von Diensten, die nicht mehr in seiner Compose-Datei stehen.
- **Dateien.** Danach löscht rosdock die Dateien, die es in den Ordner des Stacks geschrieben hat. Dateien, die auf dem Host seitdem geändert wurden, und alles andere im Ordner, etwa ein Datenordner `./data`, bleiben. Der Ordner geht nur, wenn nichts mehr darin liegt.
- **Volumes** bleiben, außer du setzt den Haken *Volumes auch löschen*. Der Dialog nennt die Volumes, die Docker Compose für den Stack angelegt hat, mit ihrer Größe; Volumes mit `external` werden nie gelöscht. Ein zweiter Haken, *Mir ist klar, dass diese Daten weg sind*, bestätigt, dass die Daten endgültig weg sind. Gibt es keinen Container des Stacks mehr, auch keinen gestoppten, und hat rosdock ihn dort nie ausgerollt, kann rosdock nicht sagen, wem die Volumes mit seinem Namen gehören. Dann bietet der Dialog den Haken nicht an, und die Volumes bleiben.

Im Repo gibt es zwei Wege:

- **Ins Archiv verschieben** (vorausgewählt): Die Dateien des Stacks ziehen nach `_archive/<host>/<stack>/`, mit angehängtem Datum, wenn das Archiv den Namen schon hat. Die `.env` bleibt verschlüsselt.
- **Endgültig löschen:** Die Dateien werden aus dem Repo gelöscht. Nur der Verlauf von Git hat sie dann noch.

Ein Stack, der nur auf dem Host liegt und nicht im Repo, lässt sich nur vom Host entfernen. Zum Bestätigen den Namen des Stacks eintippen; liegt die Eingabe deines Passworts eine Weile zurück, fragt rosdock noch einmal danach. Die Seite des Auftrags zeigt dann, was du gewählt hast und was der Host getan hat. Konnte der Host den Stack nicht entfernen, ändert sich im Repo nichts. Hat der Host ihn entfernt, rosdock das aber nicht im Repo speichern können, holt ein erneutes Entfernen den Commit nach.

Nach dem Entfernen vergisst rosdock das letzte Ausrollen des Stacks: Ein neuer Stack mit demselben Namen fragt wieder nach all seinen Zugriffen.

## Das Archiv

Die Seite *Archiv* (über die Seite des Repos oder über die Stacks eines Hosts) listet die archivierten Stacks mit Host, Datum und wer sie entfernt hat. Ein Eintrag, der mit seinen Volumes entfernt wurde, trägt den Vermerk *ohne Daten archiviert*. Auf der Seite eines Eintrags lassen sich seine Dateien lesen; eine Datei mit Passwörtern wird genannt, nie gezeigt. *Dateien bearbeiten* öffnet den Editor des Eintrags, etwa für Notizen in einer `README.md` oder für Änderungen, bevor er zurück auf einen Host kommt. Er speichert wie der Editor eines Stacks alles als einen Commit, nennt Änderungen, die inzwischen jemand anderes gespeichert hat, und lässt nichts durch, worin gitleaks ein Passwort findet. Anders als dort prüft kein Host die Dateien, da der Stack nirgends läuft, und ein Fund lässt sich nicht mit Grund speichern: Das Passwort muss aus der Datei. Steht ein Wert aus der `.env` des Eintrags danach öfter lesbar in einer Datei als vorher, speichert rosdock nichts. Dateien, die im Archiv gelöscht wurden, lassen sich dort wiederherstellen, außer gitleaks findet darin etwas, das wie ein Passwort aussieht. Die Seite des Eintrags nennt dann, wann er zuletzt geändert wurde. *Endgültig löschen* löscht einen Eintrag aus dem Repo, nachdem du seinen Namen eingetippt hast; liegt die Eingabe deines Passworts eine Weile zurück, fragt rosdock vorher noch einmal danach. Nur der Verlauf von Git hat ihn dann noch.

*Wiederherstellen* holt einen Eintrag als Stack zurück: auf den Host, auf dem er war, oder einen anderen, unter seinem Namen oder einem anderen; rosdock schlägt den Namen ohne ein Datum am Ende vor, da das Entfernen eines anhängt, wenn das Archiv den Namen schon hat. Die Dateien wandern in einem Commit aus dem Archiv zurück, die `.env` mit, weiter verschlüsselt, und was rosdock für die Dateien des Stacks aufbewahrt hat (in die `.env` verschobene Passwörter, mit Grund verborgene Funde), kommt unter dem neuen Namen in die Datei des Hosts. Lesen die Compose-Dateien eine Variable, die die `.env` nicht setzt, fragt der Dialog nach ihrem Wert; er kommt verschlüsselt in die `.env` und darf nur einfache Buchstaben, Ziffern und Zeichen enthalten, ohne Leerzeichen, Umlaute, Anführungszeichen, `` ` ``, `$`, `\` oder `#`. Vorher prüft der Host die Dateien mit `docker compose`; findet er einen Fehler, wird nichts wiederhergestellt, und du behebst die Dateien mit *Dateien bearbeiten*. Gestartet wird nichts: Es folgt die Seite des Stacks, und erst *Ausrollen* dort startet ihn. Bei einem Eintrag *ohne Daten archiviert* wurden die Volumes gelöscht, was darin lag, ist also weg; Datenordner im Ordner des Stacks, etwa `./data`, sind auf dem alten Host geblieben. Auf einem anderen Host startet der Stack ohne das, was er auf dem alten gelassen hat.

## In einem LXC

Ein Agent läuft in einem LXC (Proxmox) wie auf jedem anderen Host; für Docker braucht der LXC die Funktion *nesting*. rosdock zeigt die CPUs und den Speicher eines Hosts so, wie Docker sie meldet. In einem LXC hängt der Speicher von lxcfs ab, das Proxmox standardmäßig verwendet:

| | mit lxcfs | ohne lxcfs |
|---|---|---|
| CPUs | die des LXC | die des LXC |
| Speicher | der des LXC | der der ganzen Maschine |

Docker zählt die CPUs, die der LXC benutzen darf (seine *Kerne* in Proxmox), daher stimmt diese Zahl in beiden Fällen. Den Speicher liest Docker aus `/proc/meminfo`, und das begrenzt nur lxcfs auf den LXC. rosdock korrigiert den Wert nicht, denn die Docker-API verrät nicht verlässlich, ob sie in einem LXC läuft. `grep -c lxcfs /proc/mounts` im LXC zeigt, ob er lxcfs verwendet (0: nein). Die Tests von rosdock spielen echte Antworten von Docker aus beiden Arten von LXC ab (`internal/dockerapi/dockertest`).
