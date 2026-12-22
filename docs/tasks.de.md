# Aufgaben

English version: [tasks.md](tasks.md).

Eine kurze Liste dessen, was im Homelab noch zu tun ist: Wartung, ein geplantes Update, ein Fehler, der warten kann. rosdock hält sie in seinem Git-Repository, je Aufgabe eine Datei (D-105, D-160). Jede Änderung in der Oberfläche ist ein Commit mit dem Namen der angemeldeten Person; die Geschichte jeder Aufgabe steht also in Git, und eine Aufgabe lässt sich auch im Editor oder auf dem Git-Remote bearbeiten.

## In der Oberfläche

- **Aufgaben** in der Navigation (auf dem Handy unter *Mehr*): alle Aufgaben als Karten, mit einem Reiter für jedes Schlagwort und Filtern für Status, Priorität, Fälligkeit, Standort und Host, sortiert nach Wichtigkeit, Fälligkeit oder Alter. Überfällige stehen oben. Jede Karte hat die Knöpfe *Erledigen* (oder *Wieder öffnen*) und *Öffnen* (D-173).
- **Offene Aufgaben** auf der Startseite: die fünf wichtigsten. Die Hostliste zeigt keine Aufgaben; die Seite eines Hosts führt zu seinen eigenen. Ohne Standorte ist die Startseite sonst die Hostliste; solange eine Aufgabe offen ist, bleibt sie stehen, mit den Aufgaben und einer Karte der Hosts.
- **Hosts, Stacks und Container** zeigen, wie viele offene Aufgaben mit ihnen verknüpft sind, und haben einen Knopf *Aufgabe anlegen*, der die neue Aufgabe mit ihnen verknüpft.
- **Funde** haben einen Knopf *Aufgabe anlegen*: Die Aufgabe beginnt mit dem Titel des Fundes und ist mit dem Fund und seinem Objekt verknüpft. Gibt es schon eine offene Aufgabe zum Fund, führt der Fund stattdessen zu ihr.
- **Die Suche** (Strg+K) findet Aufgaben über Titel und Schlagwörter.

Jede Karte zeigt, wie viele ihrer Schritte erledigt sind und wann sie angelegt wurde, und zu ihren Verknüpfungen, was dort gerade läuft: bei einem Host, ob er erreichbar ist, wie viele Container laufen und seine Funde und Updates; bei einem Stack, wie viele seiner Container laufen und wie viele Updates er hat; bei einem Container seinen Zustand. Es stehen so viele Karten nebeneinander, wie Platz haben, auf dem Handy eine.

Die Seite einer Aufgabe zeigt links ihren Text und rechts einen Kasten *Details* mit Status, Priorität, Fälligkeit, Wiederholung, Schlagwörtern und wer sie wann angelegt hat, darunter die Verknüpfungen mit denselben aktuellen Angaben wie in der Liste. Auf dem Handy stehen die Details zuerst.

Beim Schreiben hat der Text kleine Knöpfe für **fett**, eine Liste zum Abhaken (Schritte), eine Aufzählung und einen Link; sie wirken auf den markierten Text. *Vorschau* zeigt den Text so, wie ihn die Seite der Aufgabe zeigt, *Schreiben* geht zurück zum Markdown. Schlagwörter werden in einer Liste unter dem Feld aus den anderen Aufgaben und ein paar üblichen (Wartung, Bug, Update, Idee) vorgeschlagen: Tippen filtert die Liste, `war` findet also *Wartung*, die Pfeiltasten und Enter oder ein Klick wählen eines, und jedes andere Wort lässt sich ebenso eintippen; ein Komma oder Leerzeichen beendet ein Schlagwort. Eine neue Verknüpfung schlägt die Stacks, Container, Netze oder Volumes des gewählten Hosts vor, aber jeder Name lässt sich eintippen, etwa für einen Stack, den es noch nicht gibt.

Eine Aufgabe hat einen Titel, eine Priorität (niedrig, normal, hoch), Schlagwörter, ein Fälligkeitsdatum und eine Wiederholung (beide freiwillig), Verknüpfungen und einen Text. Ab dem Tag nach dem Fälligkeitsdatum gilt sie als überfällig; der Tag zählt in der Zeitzone des Servers (`TZ`, ohne sie UTC).

### Text und Schritte

Der Text ist Markdown: **fett**, *kursiv*, Listen, Tabellen, Code, Links. Zeilen wie `- [ ] Backups prüfen` sind Schritte mit einem Kästchen. Ein Klick auf das Kästchen ändert nur diese Zeile in der Datei, als ein Commit.

Zur Sicherheit wird der Text nie zu HTML: HTML darin erscheint als Text, Links gehen nur mit `http`, `https` und `mailto`, und Bilder zeigen nur ihre Beschreibung. Schreiben Sie keine Passwörter in Aufgaben: Jeder, der das Repository lesen kann, kann sie lesen.

### Wiederholen

Eine Aufgabe mit Fälligkeitsdatum kann sich jede Woche, jeden Monat oder jedes Jahr wiederholen. Wird sie in der Oberfläche erledigt, legt rosdock im selben Commit die nächste an: derselbe Titel, dieselben Verknüpfungen und derselbe Text, alle Schritte offen, und das Fälligkeitsdatum so weit verschoben, bis es nach heute liegt. Eine Aufgabe, die am 31. fällig ist, rückt in einem kürzeren Monat auf dessen letzten Tag. Die erledigte Aufgabe verliert ihre Wiederholung, damit sie nicht doppelt wiederholt wird.

Wird eine sich wiederholende Aufgabe im Editor oder auf dem Remote erledigt, legt rosdock von sich aus nichts an; die Seite der Aufgabe bietet *Nächste Aufgabe anlegen* an.

### Verknüpfungen

Eine Aufgabe lässt sich mit einem Standort, einer Maschine, einem Host oder einem Stack, Container, Netz oder Volume auf einem Host verknüpfen, und mit einem Fund. Objekte werden über ihren Namen benannt, nicht über eine ID; eine Verknüpfung übersteht also einen neu angelegten Container. Ist das Objekt weg, steht an der Verknüpfung *nicht mehr vorhanden*, bei einem Fund *nicht mehr gefunden*; die Aufgabe bleibt.

## Die Datei

Jede Aufgabe ist eine Datei `_tasks/<kennung>.md` im Repository. Die Kennung ist der Dateiname ohne `.md`: Kleinbuchstaben, Ziffern und `-`, höchstens 64 Zeichen, am Anfang ein Buchstabe oder eine Ziffer. rosdock wählt eine zufällige; eine Datei, die Sie von Hand anlegen, darf jeden Namen nach diesen Regeln haben.

```markdown
---
title: Zertifikat des NAS erneuern
status: open
priority: high
tags: [Wartung, nas]
due: 2027-01-15
repeat: yearly
links:
  - host: nas
    container: traefik
  - finding:
      host: nas
      code: route.open
      kind: route
      object: status.example.org
created:
  at: 2026-12-20T10:00:00Z
  by: admin
---

Schritte:

- [x] Zertifikat bestellen
- [ ] Nach `/opt/docker/traefik/certs` kopieren
```

| Schlüssel | Inhalt |
|---|---|
| `title` | Pflicht, eine Zeile, höchstens 200 Zeichen |
| `status` | `open` (Vorgabe) oder `done` |
| `priority` | `low`, `normal` (Vorgabe) oder `high` |
| `tags` | höchstens 8, je höchstens 32 Buchstaben, Ziffern oder `-`; dasselbe Schlagwort zweimal in anderer Schreibung wird abgelehnt |
| `due` | ein Tag `JJJJ-MM-TT` |
| `repeat` | `weekly`, `monthly` oder `yearly`; braucht `due` |
| `links` | höchstens 20. Jede hat genau eines von `site`, `machine`, `finding` oder `host`; mit `host` höchstens eines von `stack`, `container`, `network`, `volume`. `finding` hat `host` (leer bei einem Fund der Einstellungen), `code`, `kind` und `object` |
| `created` | `at` (Zeit) und `by` (Person); setzt rosdock |
| `done` | `at` und `by`, nur bei einer erledigten Aufgabe |

Unter dem Kopf folgt nach einer Leerzeile der Text: höchstens 10 KB, die ganze Datei höchstens 16 KB. Höchstens 2.000 Aufgaben. Dateien in Unterordnern von `_tasks/` werden übergangen.

Eine Datei, die gegen eine Regel verstößt, geht nicht verloren: Die Seite *Aufgaben* nennt sie mit dem Grund, und die anderen Aufgaben funktionieren wie zuvor. Korrigieren Sie sie im Editor oder auf dem Remote.

### Gleichzeitige Änderungen

Jede Änderung schickt den Stand der Datei mit, von dem sie ausging. Hat sich die Datei inzwischen geändert, in einem anderen Browser oder auf dem Remote, lehnt rosdock die Änderung ab, statt sie zu überschreiben, und die Seite zeigt den neuen Stand. Ein Klick auf einen Schritt schickt auch die Zeile und ihren Zustand mit; ist der Text verrutscht, wird der Klick ebenso abgelehnt.

## API

Alle Endpunkte brauchen eine Sitzung und, wenn sie schreiben, das CSRF-Token (Architektur 7.2). Fehler: `task.not_found` (404), `task.conflict` (409, die Datei hat sich geändert), `task.too_many` (409, 2.000 Aufgaben), `task.no_repeat` (409), `task.invalid` (400, mit dem Grund auf Englisch).

| Methode | Pfad | |
|---|---|---|
| GET | `/api/tasks` | alle Aufgaben ohne ihre Texte, mit `steps` (`done`, `total`), wenn der Text Schritte hat, die Dateien mit Problemen, der heutige Tag in der Zone des Servers |
| POST | `/api/tasks` | Aufgabe anlegen: die Felder, `body` und wahlweise `from: "finding"`; Antwort `{"id": …}` |
| GET | `/api/tasks/{id}` | eine Aufgabe mit Text und `version` |
| PUT | `/api/tasks/{id}` | Felder und Text ändern; mit `version` |
| POST | `/api/tasks/{id}/done` | `{"version", "done": true\|false}`; Antwort `{"next": id}` bei einer sich wiederholenden Aufgabe |
| POST | `/api/tasks/{id}/next` | die nächste Aufgabe einer sich wiederholenden Aufgabe, die außerhalb von rosdock erledigt wurde |
| POST | `/api/tasks/{id}/check` | `{"version", "line", "want", "checked"}`: ein Schritt |
| POST | `/api/tasks/{id}/delete` | `{"version"}`; die Datei bleibt in der Geschichte des Repositorys |

Jede Änderung steht im Protokoll: `task.created`, `task.changed`, `task.done`, `task.reopened`, `task.deleted`, mit Kennung und Titel, nie mit dem Text.

## Export

Der JSON-Export mit echten Namen (*Exportieren* ohne *anonymisiert*) enthält die Aufgaben: beim Umfang *alle* jede Aufgabe, sonst die mit einem exportierten Host verknüpften. Der anonymisierte Export enthält keine Aufgaben, weil Titel und Texte freier Text sind ([export.de.md](export.de.md)).
