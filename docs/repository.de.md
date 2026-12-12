# Das Repo und das Git-Remote

*English: [repository.md](repository.md)*

rosdock hält seine Konfiguration in einem Git-Repo auf dem Server, im Daten-Volume unter `repo/`. Jede Aktion in der Oberfläche oder der API, die die Konfiguration ändert, ist ein Commit. Nur der Server arbeitet mit Git; Agenten lesen und schreiben weder das Repo noch das Remote.

Ein Git-Remote ist freiwillig. Ohne Remote liegt das Repo nur im Daten-Volume; das Volume sichern. Mit Remote holt der Server Änderungen von dort und schiebt seine eigenen Commits dorthin: Das Remote hat eine Kopie, und die Konfiguration lässt sich auch dort ändern.

## Inhalt

Die Bauabschnitte A3 und A4.1 schreiben und lesen diese Dateien. Spätere Abschnitte bringen Stacks, Secrets und weitere Einstellungen dazu (Architektur 6.1, 6.2).

| Pfad | Inhalt | Geschrieben von |
|---|---|---|
| `_agents/<agent>.pub` | der öffentliche Schlüssel eines angemeldeten Agenten (`rosdock1:…`, eine Zeile) | rosdock, beim Anmelden, Ersetzen und Sperren |
| `_rosdock.yml` | globale Einstellungen: `sites:` mit den Agenten und der `timezone` jedes Standorts, `redact_patterns:` für alle Hosts | rosdock, wenn ein Agent mit Standort angelegt wird, oder von Hand |
| `<agent>/_rosdock.yml` | Einstellungen eines Hosts: `mute:`, `redact_patterns:`, `timezone:`. Auch der eigene Host des Servers (`ROSDOCK_CORE_HOST_NAME`) hat so eine Datei, ohne `mute:` | rosdock, wenn ein Agent in der Oberfläche stummgeschaltet wird, oder von Hand |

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

Ein Schlüssel, den die laufende Version noch nicht kennt, wird mit seiner Zeile abgelehnt. Eine Einstellungsdatei, die sich nicht lesen lässt, behält ihren letzten gültigen Inhalt; das Problem steht in der Oberfläche und im Protokoll. Beim Ändern einer Datei behält rosdock Kommentare und die Reihenfolge der Schlüssel; die Einrückung wird zu 2 Leerzeichen.

Jeder Commit nennt, wer ihn ausgelöst hat: Autor ist der Benutzer aus der Oberfläche (`<name>@rosdock.invalid`) oder `api:<name des tokens>` (der Name, nie das Token), Committer ist `rosdock-bot`. Die Nachricht steht in der Sprache von `ROSDOCK_REPO_COMMIT_LANGUAGE` und endet mit den Trailern `Rosdock-Action` und `Rosdock-Trigger`.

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
- **Ein neuer oder geänderter Agent-Schlüssel** wirkt nicht. Er wartet unter *Änderungen aus dem Remote* auf der Seite *Repo*, bis jemand ihn annimmt (mit erneuter Bestätigung) oder ablehnt. Bis dahin bleibt der angenommene Schlüssel der einzig gültige. Ablehnen schreibt den angenommenen Stand mit einem Commit zurück.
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

Das Daten-Volume des Servers sichern. Es enthält den Server-Schlüssel (`keys/server.key`), die Datenbank und das Repo.

Geht das Volume verloren, übernimmt ein neuer Server mit demselben Remote das Repo und einmalig die Agent-Schlüssel aus `_agents/`, und er warnt, bis jemand das bestätigt (Bedrohungsmodell R-16). `_agents/` im Remote vor dem Start prüfen. Die Agenten vertrauen weiter dem Schlüssel des alten Servers: Jeder braucht eine Ersetzung (eine neue Einladung mit *Ersetzen* und ein leeres Daten-Volume auf dem Host). Ein späterer Bauabschnitt legt den Server-Schlüssel verschlüsselt ins Repo, damit eine Wiederherstellung ihn behält (Architektur 6.1).
