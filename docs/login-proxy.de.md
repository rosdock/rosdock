# Anmeldung über einen Login-Proxy (Modus `proxy`)

*English: [login-proxy.md](login-proxy.md)*

Im Modus `proxy` hat rosdock keine eigene Anmeldung. Ein vorgeschalteter Login-Proxy (zum Beispiel Authelia, authentik oder oauth2-proxy) meldet die Leute an und gibt den Benutzernamen in einer Kopfzeile der Anfrage weiter. rosdock kennt kein bestimmtes Produkt, nur diese Kopfzeile (Auftrag 5.2).

## Was rosdock prüft

| Variable | Bedeutung |
|---|---|
| `ROSDOCK_AUTH_MODE=proxy` | Anmeldung durch den Login-Proxy |
| `ROSDOCK_AUTH_PROXY_USER_HEADER` | die Kopfzeile mit dem Benutzernamen, Pflicht, kein Standardwert |
| `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` | die Adresse des Login-Proxys, Pflicht. Genau diese Adresse eintragen: rosdock warnt beim Start und in den Einstellungen, wenn ein Bereich mehr als eine Adresse enthält, weil sich alles darin als beliebiger Benutzer ausgeben könnte (D-41) |
| `ROSDOCK_AUTH_TOTP_SECRET_FILE`, `ROSDOCK_AUTH_PASSWORD_FILE` | optional, nur zum Bestätigen gefährlicher Aktionen, nie zum Anmelden. Dringend empfohlen, siehe unten |

Für jede Anfrage, außer `/healthz`, `/agent/v1/…` und `/api/v1/…`, die eigene Prüfungen haben und die Kopfzeile nicht beachten:

- von einer Adresse außerhalb von `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS`: 403 `auth.proxy.untrusted`, die Kopfzeile wird nicht gelesen;
- ohne die Kopfzeile: 403 `auth.proxy.header_missing`. Ein falsch eingerichteter Login-Proxy fällt so sofort auf, statt still alles durchzulassen;
- mit der Kopfzeile mehr als einmal, leer, länger als 128 Byte, mit nicht druckbaren Zeichen (Steuerzeichen, auch unsichtbare wie U+200B; das ASCII-Leerzeichen ist erlaubt) oder mit einem Namen von rosdock selbst (`rosdock-user`, `rosdock-bot`, `rosdock-cli`, `api:…`): 403 `auth.proxy.user_invalid`.

Der Name aus der Kopfzeile ist der Actor im Protokoll. Die Oberfläche zeigt „Angemeldet über den Login-Proxy“ und hat keinen Abmelde-Knopf: Abgemeldet wird beim Login-Proxy.

## Was der Login-Proxy tun muss

1. **Der einzige Weg zu rosdock sein.** rosdocks Port nicht auf dem Host veröffentlichen; der Login-Proxy erreicht rosdock über das Docker-Netz `rosdock`, das nur die beiden teilen (Architektur D-91; ein Netz, das andere Container mitbenutzen, ließe sie am Proxy vorbei). Dem Proxy dort eine feste Adresse geben und genau diese in `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` eintragen.
2. **Die Kopfzeile bei jeder Anfrage setzen, die er durchlässt**, mit dem Namen der angemeldeten Person.
3. **Nie eine Kopfzeile weitergeben, die der Client selbst geschickt hat.** Sonst könnte jeder `Remote-User: admin` schicken. Traefik ersetzt die in `authResponseHeaders` genannten Kopfzeilen durch die des Login-Dienstes. In einem Test mit Traefik 3.8.2 entfernte es eine genannte Kopfzeile des Clients auch dann, wenn der Login-Dienst keine lieferte (zum Beispiel auf einem Pfad, den der Login-Dienst ohne Anmeldung durchlässt). Die Dokumentation von Traefik sagt das nicht zu, deshalb entfernen die Beispiele unten die Kopfzeile vorher ausdrücklich. Ein Router zu rosdock ohne die Login-Middleware gibt die Kopfzeile eines Clients unverändert weiter: Jeder Weg zu rosdock führt über den Login-Dienst.
4. `/healthz`, `/agent/v1/` und `/api/v1/` ohne Anmeldung durchlassen, sobald es Agenten und API-Tokens gibt (spätere Bauabschnitte); diese prüft rosdock selbst.

## Gefährliche Aktionen bestätigen

Gefährliche Aktionen (Secrets, Stacks entfernen, Tokens, Agenten ersetzen; ab späteren Bauabschnitten) brauchen eine Bestätigung, die 10 Minuten gilt. Im Modus `proxy` fragt rosdock dafür den TOTP-Code und/oder das Passwort aus `ROSDOCK_AUTH_TOTP_SECRET_FILE` und `ROSDOCK_AUTH_PASSWORD_FILE` ab, wenn sie gesetzt sind. Ohne sie bleibt nur das Eintippen des eigenen Benutzernamens; dann zeigen die Einstellungen einen dauerhaften Hinweis und das Startlog eine Warnung. **Mindestens `ROSDOCK_AUTH_TOTP_SECRET_FILE` setzen** (`rosdock-server totp-secret` erzeugt eins): Dann reicht eine gestohlene Sitzung am Login-Proxy für gefährliche Aktionen nicht.

Alle Aktionen mit Bestätigung liegen unter `/api/confirm/`. Auftrag 5.2 verlangt, dass diese Anleitung zeigt, wie Authelia und authentik für diesen Pfad eine frische Anmeldung verlangen. Das bietet keins von beiden (ihre Dokumentation, Stand Dezember 2026): Es gibt keine Einstellung für ein Höchstalter der Anmeldung auf einem Pfad. Was sie stattdessen bieten, steht bei den Beispielen. rosdock verlässt sich auf nichts davon; der Schutz ist die eigene Bestätigung, der Login-Proxy höchstens eine zusätzliche Schicht.

## Traefik mit Authelia

Authelia mit Traefik einrichten wie in [Authelias Anleitung für Traefik](https://www.authelia.com/integration/proxies/traefik/); dort entsteht die Middleware `authelia@docker` mit der Kopfzeile `Remote-User` in `authResponseHeaders`. Für rosdock:

```yaml
services:
  rosdock-server:
    image: ghcr.io/rosdock/rosdock-server:dev
    # Härtung, ./data, das Netz rosdock und der Healthcheck wie in
    # examples/server/compose.yaml; keine Ports
    environment:
      TZ: Europe/Berlin   # Zeitzone des Servers, wie in examples/server/compose.yaml
      ROSDOCK_HTTP_UI_URL: https://rosdock.example.com
      ROSDOCK_AUTH_MODE: proxy
      ROSDOCK_AUTH_PROXY_USER_HEADER: Remote-User
      ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS: 172.30.0.2   # feste Adresse von Traefik in diesem Netz
      ROSDOCK_AUTH_TOTP_SECRET_FILE: /run/secrets/rosdock_totp
    labels:
      traefik.enable: "true"
      traefik.docker.network: rosdock
      traefik.http.routers.rosdock.rule: Host(`rosdock.example.com`)
      traefik.http.routers.rosdock.tls: "true"
      # In dieser Reihenfolge: erst entfernen, was der Client geschickt hat, dann anmelden.
      traefik.http.routers.rosdock.middlewares: rosdock-no-user@docker,authelia@docker
      traefik.http.middlewares.rosdock-no-user.headers.customrequestheaders.Remote-User: ""
      traefik.http.services.rosdock.loadbalancer.server.port: "8080"
```

Authelias `access_control` kann für einen Pfad den zweiten Faktor verlangen (`policy: two_factor` mit `resources`), aber das ist keine frische Anmeldung: Eine Sitzung, die den zweiten Faktor einmal bestanden hat, kommt durch. Eine Regel nur für `/api/confirm/` passt auch nicht zur Oberfläche: Die Bestätigung ist eine Anfrage im Hintergrund, die auf Authelias Anmeldeseite enden würde. Stattdessen den zweiten Faktor für ganz rosdock verlangen und untätige Sitzungen mit einem kurzen `session.inactivity` früh beenden:

```yaml
access_control:
  default_policy: deny
  rules:
    - domain: 'rosdock.example.com'
      policy: 'two_factor'
```

## Traefik mit authentik

Den Proxy-Provider im Modus Forward-Auth und den Outpost einrichten wie in [authentiks Anleitung für Traefik](https://docs.goauthentik.io/add-secure-apps/providers/proxy/server_traefik/); dort entsteht die Middleware (hier `authentik@docker`) mit `X-authentik-username` in `authResponseHeaders`. Die Kopfzeile enthält den Benutzernamen, nicht die E-Mail-Adresse. Für rosdock wie oben, mit:

```yaml
      ROSDOCK_AUTH_PROXY_USER_HEADER: X-authentik-username
    labels:
      traefik.http.routers.rosdock.middlewares: rosdock-no-user@docker,authentik@docker
      traefik.http.middlewares.rosdock-no-user.headers.customrequestheaders.X-authentik-username: ""
```

authentiks Dokumentation nennt keinen Weg, für einen Pfad eine frische Anmeldung zu verlangen. Was am nächsten kommt, gilt für die ganze Anwendung: ein Autorisierungs-Flow des Providers mit weiteren Schritten oder eine kurze „Last validation threshold“ in der Authenticator-Validation-Stage des Anmelde-Flows.

## oauth2-proxy

oauth2-proxy kann als Reverse-Proxy vor rosdock stehen (`--upstream=http://rosdock-server:8080/`). Mit `--pass-user-headers` (standardmäßig an) gibt es den Benutzer als `X-Forwarded-User` und `X-Forwarded-Preferred-Username` an rosdock weiter; `--skip-auth-strip-headers` (standardmäßig an) entfernt diese Kopfzeilen, wenn ein Client sie geschickt hat ([seine Dokumentation](https://oauth2-proxy.github.io/oauth2-proxy/configuration/overview)). Welchen Wert welche Kopfzeile trägt, hängt vom Identity-Provider ab, und die Dokumentation legt es nicht fest: eine wählen, zum Beispiel `ROSDOCK_AUTH_PROXY_USER_HEADER=X-Forwarded-Preferred-Username`, einmal anmelden und im Protokoll von rosdock den Actor des Ereignisses „Sitzung über den Login-Proxy gestartet“ ansehen. Läuft oauth2-proxy hinter einem weiteren Proxy, darf dieser rosdock nur über oauth2-proxy erreichen, und `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` nennt oauth2-proxy.

Auch oauth2-proxy hat keine Einstellung für eine frische Anmeldung auf einem Pfad.

## Einrichtung prüfen

1. Ohne Anmeldung muss `curl -H 'Remote-User: admin' https://rosdock.example.com/api/auth/session` (mit dem eigenen Namen der Kopfzeile) beim Login-Proxy enden (Weiterleitung oder 401), nie mit einer Antwort von rosdock.
2. Von einer anderen Maschine darf rosdocks Port gar nicht erreichbar sein. Ist er es doch, antwortet rosdock mit 403 `auth.proxy.untrusted` und schreibt für jede solche Anfrage eine Warnung ins Log.
3. Nach der Anmeldung zeigt das Protokoll „Sitzung über den Login-Proxy gestartet“ mit dem eigenen Namen und der Adresse des eigenen Rechners, die rosdock aus `X-Forwarded-For` des Login-Proxys nimmt.
