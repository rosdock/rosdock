# Glossary and style of the UI texts

*Deutsch: [glossary.de.md](glossary.de.md)*

The texts of the UI are in `web/src/locales/<language>.json` (prompt 8). English is the source; every other language has the same keys. The German translation is a translation, not word for word. This page keeps terms and style the same everywhere. A new language: add its file, copy the table below into its own column, nothing else changes.

## Terms

| English | Deutsch | Note |
|---|---|---|
| stack | Stack | a Compose project; not translated |
| agent | Agent | the program on each Docker host |
| host | Host | a Docker host |
| site | Standort | |
| machine | Maschine | a physical or virtual machine with guests (6.24) |
| guest | Gast | |
| wave | Welle | a step of a rollout |
| deploy | ausrollen | |
| job | Auftrag | |
| queue | Warteschlange | |
| secret | Secret | not translated |
| token | Token | |
| audit log | Protokoll | rosdock's record of events (6.14); not the console log |
| console log | Konsolen-Log | what the programs write to stdout |
| event | Ereignis | an entry of the audit log |
| level | Stufe | info, warning, error |
| triggered by (actor) | ausgelöst von | the name in the audit log: `rosdock-user`, the name from the login proxy, `api:<token>`, `rosdock-bot` |
| sign in, sign-in | anmelden, Anmeldung | not "log in" |
| sign out | abmelden | |
| session | Sitzung | |
| login proxy | Login-Proxy | |
| one-time code | Einmalcode | the TOTP code |
| TOTP secret | TOTP-Geheimnis | |
| confirm, confirmation | bestätigen, Bestätigung | the confirmation before dangerous actions |
| settings | Einstellungen | |
| notice | Hinweis | notes on the configuration |
| environment variable | Umgebungsvariable | |
| user interface | Oberfläche | |

## Style

- **English:** plain and short. Buttons and instructions in the imperative ("Sign in", "Try again"); "you" only where it cannot be avoided.
- **Deutsch:** no direct address, neither "du" nor "Sie". Instructions in the infinitive ("Anmelden", "In 30 Sekunden erneut versuchen."), descriptions in the passive or impersonal ("Abmelden geht nur beim Login-Proxy.").
- Quotation marks: “…” in English, „…“ in German. Apostrophe: ’, never `'` (see below).
- Names of variables, paths and codes stay as they are and are not translated.

## Syntax

Messages are ICU MessageFormat, read by `intl-messageformat` (`web/src/i18n.ts`). `npm run check:i18n` and `go test ./web` check the rules.

- Arguments: `{name}`. Every language uses the same arguments with the same type as English.
- Plural forms: `{count, plural, one {# entry} other {# entries}}`. `#` is the number, formatted for the language. `other` is required; only the forms the language has are allowed (English and German: `one`, `other`; exact values such as `=0` always). Never build plural forms by joining strings.
- Numbers with a unit (seconds, minutes, days) come already formatted from the code through `Intl` and are plain arguments.
- No `'`: ICU reads it as quoting (`'{name}'` would print `{name}`). Write ’.
- No HTML. Tags in a message stay text.
