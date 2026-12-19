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
| bare metal | physischer Rechner, in tables „physisch“ | Docker runs directly on the device, without a VM or LXC (6.24) |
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
| enroll, enrollment | anmelden, Anmeldung | an agent’s first connection with its invite; the context tells it apart from signing in |
| invite, invite token | Einladung, Einladungs-Token | one-time, 15 minutes, bound to one name |
| revoke | sperren | the agent loses its key at once |
| replace | ersetzen | a new invite and a new key under the same name |
| mute, unmute | stummschalten, Stummschaltung aufheben | a muted agent stays grey instead of red |
| connected, delayed, not reachable, never connected | verbunden, verzögert, nicht erreichbar, nie verbunden | reachability of an agent (6.23) |
| key ID | Schlüssel-ID | the short form of an agent key |
| server key, fingerprint | Server-Schlüssel, Fingerabdruck | the fingerprint is part of every invite |
| API token | API-Token | a machine token (5.8); “machine token” only in the documentation |
| right, scope, address range | Recht, Rahmen, Adressbereich | what a token may do, for which agents, from where |
| repository | Repo | the German UI uses the short form |
| Git remote | Git-Remote | not translated |
| fetch | abrufen | |
| commit, branch, push, force push | Commit, Branch, Push, Force-Push | not translated; „das Push“ |
| change from the remote | Änderung aus dem Remote | a changed agent key that waits for a decision |
| accept, reject | annehmen, ablehnen | |
| graph | Netzplan | the picture of the containers and networks of a host and its settings (2.1) |
| hint (tooltip) | Hinweistext | the short text of a symbol on hover or tap |
| route | Route | a way from outside through a reverse proxy to a container (6.15) |
| reverse proxy | Reverse Proxy | not translated; Traefik, Caddy, nginx-proxy, SWAG, Cloudflare Tunnel |
| entry point | Eingang | a port on which a proxy accepts requests; Traefik calls it entrypoint |
| protected, own login, public, open, not evaluated | geschützt, eigene Anmeldung, öffentlich, offen, nicht ausgewertet | the state of a route (6.15), always with colour and symbol |
| login service | Login-Dienst | Authentik, Authelia, oauth2-proxy and the like; "login services of your own" are those entered under `auth_providers` |
| sleeping (Sablier) | schläft (Sablier) | a stopped container that Sablier starts on demand; no error |
| integration | Integration | another service whose labels rosdock understands, such as Sablier; not "extension", nothing is installed into rosdock |
| wake | wecken | Sablier starts a sleeping container because someone opens its page |
| internet access | Internetzugang | reachable from the internet and reaching it (D-66) |
| port forwarding | Portweiterleitung | the router forwards ports from the internet to a host |
| egress proxy | Ausgangs-Proxy | a proxy through which containers reach the internet (`HTTP_PROXY`) |
| finding, hide, show again | Fund, ausblenden, wieder zeigen | something rosdock noticed on a host or in the settings (6.19), with the level error, warning or hint; hiding needs a reason, and a hidden finding stays in a list of its own (D-118) |
| update, upgrade, pulled | Update, Upgrade, gezogen („geladen, nicht neu gestartet“) | update: a newer image under the same tag; upgrade: a higher version tag; pulled: the newer image is on the host, the container still runs the old one (D-129). Never "error" for any of them |
| registry | Registry, Mehrzahl Registries | the server Docker pulls images from; not translated. In texts for beginners say what it is once (Docker Hub, ghcr.io) |
| self-built, base image, rebuild | selbst gebaut, Basis-Image, neu bauen | an image built on the host, and the image it builds on (label `rosdock.update.base`) |
| alias, `extra_hosts` | Alias, `extra_hosts` | not translated; names of a container in a network (D-124). "Names in this network" in the graph |

## Not used

Some words never appear in the German UI, in any form: a term once decided stays, in later changes too. The list is the section „Nicht verwenden“ of [glossary.de.md](glossary.de.md); the test `TestGermanAvoidedWords` in `web/locales_test.go` reads it and fails as soon as one of the words is back in `web/src/locales/de.json`.

## Who we write for

rosdock is meant to help people who are starting out with a homelab. Every text in the UI must make sense to someone who opens rosdock for the first time and has only just started with Docker. This applies to introductions, hints, empty pages and error messages, in every language.

- **Purpose first, then how.** An introduction first says what the page is for, then what can be done there.
- **Concrete, not abstract.** An example from a homelab (a Proxmox server, a Raspberry Pi, a NAS) explains more than a definition.
- **Explain technical terms or avoid them.** Terms from the list above (host, machine, guest, stack, agent) get a short explanation in plain words where they first appear on a page, for example as a hint next to the heading.
- **Short sentences, one idea each.** No chains joined by colons, no parentheses in the middle of a sentence.
- **Name the way, do not hint at it.** Not "on its own page", but say exactly where, or add a link.
- **Empty pages help people on.** An empty list says what will show up here and how to start.
- **Error messages say three things:** what happened, why (if known) and what to do now.
- **Check before committing:** read the text aloud. If it sounds like someone explaining it to a friend, it fits. If it sounds like a manual or a standard, rewrite it.

Example, the introduction of the Machines page:

| Before | After |
|---|---|
| A machine is the computer the hosts run on: a Proxmox server with its VMs and LXC containers, or a single computer. Hosts get their machine in their settings. | These are the devices the Docker hosts run on, for example a Proxmox server or a Raspberry Pi. This shows at a glance which services go down when a device is off. To say which device a host runs on, open the host and then its settings: the gear at the top right. |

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
- Commit messages (`commit.*`) are written by the server in the language of `ROSDOCK_REPO_COMMIT_LANGUAGE` and use only plain arguments `{name}`, no plural or select forms.
