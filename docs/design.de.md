# Designsystem der Oberfläche

*[English](design.md)*

rosdock hat ein eigenes kleines Designsystem statt eines CSS-Frameworks (Architektur D-106 bis D-109). Es soll Leuten am Anfang ihres Homelabs eine ruhige, dichte Oberfläche geben, die überall gleich aussieht. Jede Seite setzt sich aus denselben Bausteinen zusammen, keine baut einen Kasten, eine Tabelle oder einen Knopf selbst nach (Auftrag 9, „Bausteine statt Einzelanfertigung“).

## Wo was liegt

| Datei | Inhalt |
|---|---|
| `web/src/design/tokens.css` | jeder Wert: Farben, Schrift, Abstände, Radien, Höhen. Seiten und Bausteine nutzen nur diese Variablen |
| `web/src/design/tokens.test.ts` | rechnet jede Paarung nach, auf der Text steht (mindestens 4,5:1), dazu Feldränder und Fokusrahmen (mindestens 3:1) |
| `web/src/design/fonts.css` | Inter, Space Grotesk und IBM Plex Mono, von rosdock selbst ausgeliefert (D-107) |
| `web/src/design/base.css` | Grundlage: Seite, Überschriften, Links, Fokus, native Felder; `.quiet` für Text, der einen Wert nur ergänzt, `.lines` für einen Eintrag je Zeile |
| `web/src/components/ui/` | die Bausteine, getestet in `ui.test.ts` |
| `web/patterns.html` | die Musterseite (unten) |

## Farben

Alle Farben kommen aus dem Signet. Jede hat drei Stufen: das Zeichen (Symbole, Flächen), den Text (mindestens 4,5:1 auf Weiß und auf ihrer Tönung) und die Tönung (Hintergründe).

| Farbe | Wofür | Zeichen | Text | Tönung |
|---|---|---|---|---|
| Navy | Hauptfarbe, Hauptknopf, aktuelle Auswahl | `#1B4F72` | `#1B4F72`, auf Amber `#12344B` | `#E6EEF6` |
| Blau | Links, Hinweise, Fokusrahmen | `#2E86AB` | `#186F91` | `#E3F0F8` |
| Rot | Fehler | `#E4572E` | `#BA3607` | `#FBE4DE` |
| Amber | Warnungen, als Fläche nur mit Schrift `#12344B` | `#F2A541` | `#9A5700` | `#FDF0D9` |
| Grün | „in Ordnung“ | `#539261` | `#3A7548` | `#E6F4E9` |
| Grau | Ruhiges, Seitenhintergrund | `#65747F` | `#5C6A74` | `#EEF1F5` |

Dazu `--color-grey-track` (`#AAB4BE`): was im Ring (`UiRing`) nicht läuft. Es ist bewusst heller als die anderen Zeichen und hebt sich so auch für normale Augen deutlich von Grün ab; weil es unter 3:1 bleibt, steht neben jedem Ring der Text mit den Zahlen (D-114).

**Diagramme** (D-174) haben für ihre Linien eigene Farben, `--chart-1` bis `--chart-4`, in dieser Reihenfolge vergeben und nie im Kreis: Blau `#2B99BF` (der Farbton des Logo-Blaus, das selbst für Linien zu blass und zu dunkel ist), Violett `#6F3CBC`, Orange `#C95C03`, Magenta `#99095C`. Jede erreicht 3:1 auf Weiß, und jedes Paar bleibt auch für farbenblinde Augen unterscheidbar (über alle Paare geprüft mit dem Prüfprogramm der Datenvisualisierungs-Methode). Eine fünfte Reihe ist ein eigenes Diagramm. Die Zustände der Container haben die Farben der Zustände, wie in `UiRing`. Rasterlinien sind `--chart-grid` (die Farbe der Rahmen), Achsen, Grenzen und ihre Namen `--chart-axis` (der gedämpfte Text). Ein Diagramm hat ab zwei Reihen immer eine Legende, einen Tooltip für Maus, Tippen und Tastatur und seine Werte als Tabelle, die ein Knopf im Kopf an seiner Stelle zeigt, damit kein Wert an der Farbe allein hängt.

Ein Zustand zeigt immer Symbol und Wort (`UiBadge`), nie Farbe allein. In dichten Tabellen ab 640 px darf das Wort in den Hinweistext (`UiTip`) wandern, wenn jeder Zustand ein eigenes Symbol hat, etwa Zustand und Gesundheit eines Containers als zwei Kacheln; auf dem Handy steht das Wort immer da (D-114).

## Größen

Grundschrift 14 px, Tabellen und Felder ebenso; Beschriftungen 13 px, Seitentitel 24 px. Abstände in Schritten von 4 px. Bedienelemente sind mit Maus 32 px hoch (mindestens 24 px, WCAG 2.5.8) und auf Touch-Geräten 44 px: Das regelt `pointer: coarse` in `tokens.css`, keine Seite muss daran denken. Es gibt eine Dichte, keinen Schalter.

Seiten nutzen die volle Breite neben der Navigation, damit Tabellen, Kennzahlen und der Netzplan den Platz eines breiten Bildschirms bekommen. Felder, Formulare und die Zusammenfassung im Seitenkopf behalten eine lesbare Breite von höchstens 48 rem (`--layout-form-max`); dafür sorgt `UiField` bei jedem Feld.

## Bausteine

| Baustein | Wofür |
|---|---|
| `UiPageHeader` | Kopf jeder Seite. `detail` (ein Host, ein Agent): Kasten mit Symbol, Zustand neben dem Titel und einer Zusammenfassung in normaler Sprache. `list` (Hosts, Agenten): Titel, kurze Einleitung, Aktionen |
| `UiPath` | Pfad über dem Titel einer Unterseite („Hosts / web-01“) statt eigener Zurück-Links (D-108); `UiPageHeader` zeigt ihn über `path` |
| `UiBox` | Kasten mit Kopfzeile: Titel, ruhige Angabe daneben, Aktionen rechts, Erklärung darunter; `flush` für Tabellen und Reiter; `part` für einen Teil eines größeren Kastens, ohne eigenen Rahmen, mit einer Linie zum Teil davor (der IP-Plan unter den Reitern); der Slot `title` nimmt einen Titel, der mehr als Text ist (ein Link, ein Chip) |
| `UiFacts` | Liste von Angaben; eine Angabe ohne Wert entfällt (D-110) |
| `UiStat` | Zahlenkachel mit Symbol, Zahl („14 / 15“) und was sie zählt; mit `to` ein Link zur Liste dahinter |
| `UiNotice` | Hinweis zu einer Sache: was los ist (fett), Erklärung, nächster Schritt als Aktion |
| `UiBadge` | Zustand mit Symbol und Wort; `pill` im Kopf, `plain` in Tabellen |
| `UiButton` | vier Arten: `primary` (die eine Hauptaktion einer Ansicht), `secondary`, `quiet` (neben anderen, in Tabellen), `danger` (zerstört oder sperrt aus); mit `to` ein Link; ohne Text mit `label`. Beschäftigt (`busy`) zeigt ein Knopf mit Symbol den drehenden Pfeil, der bei reduzierter Bewegung stillsteht (D-143) |
| `UiIconButton` | Knopf nur mit Symbol neben einer Zeile oder im Kopf eines Stacks: Sein Text ist sein Name und erscheint als `UiTip` beim Darüberfahren und mit der Tastatur (D-142) |
| `UiTable` | Tabelle: Spalten nach Inhalt, Zahlen rechts, technische Werte in Festbreitenschrift, Umbruch nur zwischen Wörtern (`wrap`), markierte Zeilen; mit `fixed` feste Spaltenbreiten, damit Tabellen untereinander gleich aussehen; mit `group` je Gruppe ein Block mit getöntem Kopf, Abstand zum nächsten und einem Knopf zum Einklappen, unter einem gemeinsamen Tabellenkopf (D-142); unter 640 px Karten mit dem Namen als Titel, eine Spalte mit `action` daneben |
| `UiTabs` | Reiter zwischen den Ansichten einer Sache, mit Zahl oder statt der Zahl mit einem Zustand (Symbol und Wort, etwa „1 offen“); rechts Platz für einen Filter |
| `UiFilterBar` | Filter über einer Liste, kompakt nebeneinander, „Zurücksetzen“ am Ende |
| `UiTextField`, `UiSelectField`, `UiField` | Felder mit Beschriftung, Hinweis und Fehler, für Screenreader verbunden |
| `UiEmpty` | leerer Zustand: was hier stünde, warum es leer ist, der erste Schritt; mit `level` 1 als ganze Seite („Nicht gefunden“) |
| `UiCheck`, `UiCheckGroup` | Ankreuzfeld oder Optionsfeld mit Beschriftung und Hinweis; mit `value` eine Liste, ohne einen Ja-Nein-Wert. Das Kästchen ist gezeichnet und so groß wie ein Ziel sein muss. Die Gruppe ist ein `fieldset`, dessen Legende wie die Beschriftung eines Felds aussieht, mit `inline` nebeneinander |
| `UiChip` | Name eines Netzes in seiner Farbe, wie im Netzplan und im IP-Plan; `planned` für ein Netz, das es noch nicht gibt (gestrichelt), `button` zum Auswählen |
| `UiCode` | Codeblock zum Kopieren (Compose-Ausschnitt, Befehle) mit eigenem Rollbalken und einem Knopf, der „Kopiert“ sagt, auch dem Screenreader |
| `UiLegend` | Legende eines Bilds: Muster und Wort je Eintrag; das Muster zeichnet die Seite mit denselben Klassen wie das Bild |
| `UiDetails` | Aufklappbereich für das, was die meisten nicht jedes Mal brauchen (technische Angaben, lange Listen) |
| `UiTextArea` | Feld für mehrere Zeilen, etwa eine Adresse je Zeile; mit `mono` in Festbreitenschrift |
| `UiTip` | Hinweistext zu einem Symbol, einer Pille oder einem Knopf ohne Wort: erscheint beim Darüberfahren, beim Antippen und mit der Tastatur; Screenreader lesen den Text an Ort und Stelle. Mit `focusable` aus bleibt der Fokus beim Knopf darin (D-114) |
| `UiRing` | kleiner Ring: wie sich ein Ganzes auf wenige Teile verteilt, das Ganze als Zahl in der Mitte, Lücken zwischen den Teilen, ein kleiner Teil bleibt sichtbar. Für Screenreader verborgen: Er steht immer in einem `UiTip` oder neben Text mit den Zahlen (D-114) |
| `UiTimeChart` | Diagramm über die Zeit (D-174), gezeichnet von uPlot in unserem Design: bis zu vier Linien von 2 px in den Diagrammfarben, eine Linie allein mit heller Fläche darunter, ein Band bis zu den Spitzen bei 5-Minuten-Mitteln, Grenzen als gestrichelte Linien mit Name und Zahl. Die Achse beginnt bei 0; was nicht gemessen ist, bleibt eine Lücke mit einer Marke unter der Achse, ein einzelner Wert zeigt sich als Punkt. Tooltip mit der Zeit und allen Werten für Maus, Tippen und Pfeiltasten, Legende ab zwei Reihen, ein Knopf im Kopf zeigt die Werte als Tabelle an seiner Stelle. Ein mit der Maus gezogener Bereich ist `select`, Wischen auf dem Handy ist `shift` |
| `UiStateChart` | die sieben Zustände der Container über die Zeit (D-174): eine Säule je Abschnitt, die Zustände in ihren Farben gestapelt mit Lücken der Fläche. Eine Säule zeigt die Minute mit den meisten Problemen, nie ein Mittel; eine Marke unter der Achse zeigt Minuten ohne Messung, auch wenn die Lücke kürzer als eine Säule ist. Eigenes SVG, Tooltip, Legende und Tabelle wie bei `UiTimeChart` |
| `UiSparkline` | kleine Linie der letzten Werte für Listen (Host-Liste, Übersicht): eigenes SVG ohne Achsen, an Lücken unterbrochen, ein Punkt auf dem neuesten Wert; mit `area` unter der Linie leicht gefüllt (in der Host-Liste so hoch, wie die Zeile erlaubt). Ein Bild mit Namen (`label`); die Zahl daneben sagt den Wert |
| `UiRangePicker` | der Zeitraum der Diagramme einer Seite: 1 Stunde, 24 Stunden, 7 Tage oder frei in der gewählten Zeitzone, Pfeile für früher und später; ein Zeitraum bis jetzt geht mit der Zeit mit |
| `UiChartTip` | der Tooltip der Diagramme: die Zeit, darunter Muster, Name und Wert jeder Reihe, der Wert fett |
| `UiCodeField` | Feld für einen Einmalcode: eine Reihe Kästchen, eine Ziffer je Kästchen, so breit wie die anderen Felder; darunter ein einziges Eingabefeld, damit Einfügen und Passwortmanager funktionieren (D-114) |
| `StackHead`, `RowActions` | der Kopf eines Compose-Stacks in einer Tabelle nach Stacks: Name, Angaben, Aktionen am Ende; und die zwei Symbole eines Stacks oder Images auf der Seite *Updates*, jedes an seinem Platz, damit sie untereinander stehen (D-142) |
| `ContainerState` | Zustand und Gesundheit eines Containers in einer Tabelle: ab 640 px zwei Kacheln mit je eigenem Symbol, die Worte im `UiTip`; auf dem Handy ein `UiBadge` mit den Worten. Aus `UiTip` und `UiBadge` gebaut, liegt bei den Seiten in `components/` (D-114) |
| `FindingList` | Liste von Funden: die Stufe mit Symbol und Wort, Titel, Code, wo, seit wann, was es bedeutet und was zu tun ist, links eine Linie in der Farbe der Stufe; *Ausblenden* fragt in einem `UiDialog` nach dem Grund, ein ausgeblendeter Fund zeigt, wo und warum er ausgeblendet ist. Auf der Seite *Funde*, im Reiter eines Hosts und auf der Seite eines Containers; liegt neben den Seiten in `components/` (D-122) |
| `UpdateState` | Update-Zustand eines Images: ein `UiBadge` mit Symbol und Wort (*Update da*, *Upgrade auf 1.28*, *Geladen, nicht neu gestartet*, …), mit `reason` darunter der Grund einer fehlgeschlagenen Prüfung. In den Tabellen der Updates und aller Images, in der Containerliste und auf der Seite eines Containers; liegt neben den Seiten in `components/` (D-129) |
| `TriggerMark` | wer etwas ausgelöst hat: Symbol und Wort für *manuell*, *über die API* oder *automatisch*; im Protokoll und auf der Seite *Updates* (D-143). Liegt in `components/` |
| `UiDialog` | Dialog über der Seite: Titel und Schließen oben, Inhalt, Knöpfe unten mit dem wichtigsten rechts. Escape und Schließen melden `close`, die Seite entscheidet. Ein Formular nennt seine `id` im Attribut `form` des Knopfs unten |

Fehlt ein Baustein, wird er hier angelegt, mit Test und auf der Musterseite gezeigt, nicht in einer Seite gebaut. Braucht eine Seite eine Abweichung, bekommt der Baustein eine Eigenschaft dafür.

## Musterseite

Die Musterseite zeigt die Hostseite des freigegebenen Entwurfs aus den Bausteinen, eine Listenseite und jeden Baustein einzeln. Sie kommt nicht ins Image (D-109):

```sh
cd web
npm run dev            # dann http://localhost:5173/patterns.html
npm run build:patterns # baut sie allein nach dist-patterns/
```

## Prüfungen von HTML, CSS und den Aktionen

Neben ESLint und den Tests prüfen zwei Werkzeuge die Oberfläche, html-validate und stylelint, und eine Prüfung stellt sicher, dass die Tests jeden Knopf drücken. Ein Fund macht die CI rot, wie einer von ESLint, und steht im Kommentar „CI-Befunde“ des Pull Requests (Job `web-befunde`). Beide laufen ohne Internet (D-112).

| Prüfung | Was | Lokal, in `web/` |
|---|---|---|
| html-validate, Vorlagen | jede `.vue`-Datei (mit `html-validate-vue`) und die beiden HTML-Einstiege; die Regeln in `web/.htmlvalidate.mjs` | `npm run check:html` |
| html-validate, gerendert | das HTML jedes Zustands, den ein Ende-zu-Ende-Test erreicht, geprüft jedes Mal, wenn die Seite sich nicht mehr ändert (`watch` in `e2e/helpers.ts`, `e2e/html.ts`): Ein Fund macht den Test rot. `check.state()` prüft einen Zustand sofort, den ein Test schnell wieder verlässt, damit eine schnelle Maschine ihn nicht überspringt. Dazu jede Seite und jeder Dialog des Rundgangs in `e2e/screens.spec.ts`, auf einem Desktop und einem Handy. Im Bericht zählt ein Fund einmal, auf der ersten Seite, die ihn zeigt | die Ende-zu-Ende-Tests; der Bericht mit `E2E_HTML_REPORT=reports/html-validate.json` |
| stylelint | CSS-Dateien und die `<style>`-Blöcke der `.vue`-Dateien: die Standardregeln mit den Ausnahmen in `web/stylelint.config.js` | `npm run check:css` |
| jede Aktion getestet | jeden Knopf der Oberfläche drückt ein Ende-zu-Ende-Test, so werden auch seine Zustände geprüft (prompt 10); ein Knopf, dessen Text von der aufrufenden Komponente kommt, und eine bewusste Ausnahme stehen mit Grund in `web/e2e/action-exceptions.json` | `npm run check:actions` |

Eine bewusste Ausnahme bekommt direkt vor der Stelle einen Kommentar mit Grund: `<!-- [html-validate-disable-next <regel> -- Grund] -->` in einer Vorlage, `/* stylelint-disable-next-line <regel> -- Grund */` im CSS.

## Stand

G1.1 bringt Variablen, Schriften, Grundstile (`design/base.css`), Bausteine und die Musterseite. G1.2 kommt in mehreren PRs:

- **Rahmen und Dichte** (erledigt): Kopfzeile mit Suchfeld (Strg+K), Knopf für Zeitzone und Sprache (`ZoneMenu.vue`) und Abmelden; die Navigation markiert auch Unterseiten (`src/nav.ts`); am Handy unten Übersicht, Hosts, Updates, Protokoll und „Mehr“. Bedienelemente sind mit Maus 32 px hoch, bei Touch 44 px; `base.css` gilt für alle Seiten.
- **Seiten 1** (erledigt): Übersicht, Standort, Hostliste und Maschinen auf den Bausteinen; die Standortkarte nennt Agenten, die auf Einrichtung warten (D-110).
- **Seiten 2** (erledigt): der Host mit Kopf, Kennzahlen, den Reitern Container, Volumes, Images und Netze über die volle Breite, darunter Speicherplatz, Standort und System.
- **Seiten 3** (erledigt): der Container mit Überblick, Sicherheit, Grenzen, Verlauf, Netzen, Einbindungen und verdeckten Werten.
- **Seiten 4** (erledigt): der IP-Plan eines Hosts als Teile des Kastens unter den Reitern: Hub-Netze nach Nummer, Zwecke, Planer für einen neuen Dienst, Raster der Stack-Netze, Weg aus dem alten Netz, verbotene Bereiche; dazu die Bausteine `UiCheck`, `UiChip`, `UiCode`, `UiLegend` und `UiDetails`.
- **Seiten 5** (erledigt): der Graph mit Werkzeugleiste aus Feldern und Knöpfen, der Liste für schmale Bildschirme als Kästen je Stack, Details und Farbwähler in einem Kasten daneben; die Zeichnung nimmt ihre Farben aus den Variablen.
- **Seiten 6** (erledigt): Agentenliste als Tabelle mit Zählern je Zustand, ein Agent mit seinen Angaben, dem Host und den Aktionen daneben; Anlegen, Einladung, Sperren und Stummschalten in Dialogen; dazu die Bausteine `UiDialog` und `UiTextArea`.
- **Seiten 7** (erledigt): Repo mit Stand und Änderungen aus dem Remote, API-Tokens als Tabelle mit dem Anlegen im Dialog; der Bestätigungsdialog vor gefährlichen Aktionen nutzt `UiDialog`.
- **Seiten 8** (erledigt): Einstellungen mit einer Tabelle je Bereich in gleichen Spalten, IP-Plan und Graph als Formulare in Kästen, das Protokoll mit Filterleiste, Tabelle und Filtern für alle Bereiche der Ereignisse.
- **Seiten 9** (erledigt): Anmeldung und Problemseite im gemeinsamen Rahmen `AuthFrame.vue` mit der Sprache als Auswahlfeld, „Nicht gefunden“ als leerer Zustand, die Suche mit eigenen Stilen aus den Variablen (eigener Dialog, weil das Suchfeld sein Kopf ist).
- **Abschluss** (erledigt): `web/src/styles.css` ist weg, `design/base.css` ist die einzige globale Stildatei; Zeit-Tooltip und Update-Meldung haben eigene Stile. Links sind blau (`--color-blue-text`), der Fokusrahmen ist überall 2 px breit. Review `docs/security/reviews/G1.md`. Nach dem Review: Seiten nutzen die volle Breite statt höchstens 80 rem.
