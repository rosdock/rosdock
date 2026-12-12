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
