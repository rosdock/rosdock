# Anmeldung über einen Login-Proxy (Modus `proxy`)

*English: [login-proxy.md](login-proxy.md)*

Im Modus `proxy` hat rosdock keine eigene Anmeldung. Ein vorgeschalteter Login-Proxy (zum Beispiel Authelia, authentik oder oauth2-proxy) meldet die Leute an und gibt den Benutzernamen in einer Kopfzeile der Anfrage weiter. rosdock kennt kein bestimmtes Produkt, nur diese Kopfzeile (Auftrag 5.2).

## Was rosdock prüft

| Variable | Bedeutung |
|---|---|
| `ROSDOCK_AUTH_MODE=proxy` | Anmeldung durch den Login-Proxy |
| `ROSDOCK_AUTH_PROXY_USER_HEADER` | die Kopfzeile mit dem Benutzernamen, Pflicht, kein Standardwert |
| `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` | die Adresse des Login-Proxys, Pflicht. Genau diese Adresse eintragen: rosdock warnt beim Start und in den Einstellungen, wenn ein Bereich mehr als eine Adresse enthält, weil sich alles darin als beliebiger Benutzer ausgeben könnte (D-41) |
| `ROSDOCK_AUTH_PROXY_LOGOUT_URL` | optional: die Abmelde-Adresse des Login-Proxys. Mit ihr zeigt die Oberfläche einen Knopf zum Abmelden (D-111) |
| `ROSDOCK_AUTH_PASSWORD*`, `ROSDOCK_AUTH_TOTP_SECRET*` | im Modus `proxy` nicht erlaubt: rosdock startet mit ihnen nicht (D-111, siehe unten) |

Für jede Anfrage, außer `/healthz`, `/agent/v1/…` und `/api/v1/…`, die eigene Prüfungen haben und die Kopfzeile nicht beachten:

- von einer Adresse außerhalb von `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS`: 403 `auth.proxy.untrusted`, die Kopfzeile wird nicht gelesen;
- ohne die Kopfzeile: 403 `auth.proxy.header_missing`. Ein falsch eingerichteter Login-Proxy fällt so sofort auf, statt still alles durchzulassen;
- mit der Kopfzeile mehr als einmal, leer, länger als 128 Byte, mit nicht druckbaren Zeichen (Steuerzeichen, auch unsichtbare wie U+200B; das ASCII-Leerzeichen ist erlaubt) oder mit einem Namen von rosdock selbst (`rosdock-user`, `rosdock-bot`, `rosdock-cli`, `api:…`): 403 `auth.proxy.user_invalid`.

Der Name aus der Kopfzeile ist der Actor im Protokoll. Die Oberfläche zeigt „Angemeldet über den Login-Proxy“. Einen Knopf zum Abmelden gibt es nur mit `ROSDOCK_AUTH_PROXY_LOGOUT_URL`: Er beendet die Sitzung in rosdock und öffnet danach diese Adresse, damit auch der Login-Proxy seine Sitzung beendet; sonst startete der Proxy in rosdock sofort eine neue. Ohne die Variable wird beim Login-Proxy abgemeldet.

## Was der Login-Proxy tun muss

1. **Der einzige Weg zu rosdock sein.** rosdocks Port nicht auf dem Host veröffentlichen; der Login-Proxy erreicht rosdock über das Docker-Netz `rosdock`, das nur die beiden teilen (Architektur D-91; ein Netz, das andere Container mitbenutzen, ließe sie am Proxy vorbei). Dem Proxy dort eine feste Adresse geben und genau diese in `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` eintragen.
2. **Die Kopfzeile bei jeder Anfrage setzen, die er durchlässt**, mit dem Namen der angemeldeten Person.
3. **Nie eine Kopfzeile weitergeben, die der Client selbst geschickt hat.** Sonst könnte jeder `Remote-User: admin` schicken. Traefik ersetzt die in `authResponseHeaders` genannten Kopfzeilen durch die des Login-Dienstes. In einem Test mit Traefik 3.8.2 entfernte es eine genannte Kopfzeile des Clients auch dann, wenn der Login-Dienst keine lieferte (zum Beispiel auf einem Pfad, den der Login-Dienst ohne Anmeldung durchlässt). Die Dokumentation von Traefik sagt das nicht zu, deshalb entfernen die Beispiele unten die Kopfzeile vorher ausdrücklich. Ein Router zu rosdock ohne die Login-Middleware gibt die Kopfzeile eines Clients unverändert weiter: Jeder Weg zu rosdock führt über den Login-Dienst.
4. `/healthz`, `/agent/v1/` und `/api/v1/` ohne Anmeldung durchlassen, sobald es Agenten und API-Tokens gibt (spätere Bauabschnitte); diese prüft rosdock selbst.

## Gefährliche Aktionen bestätigen

Im Modus `password` fragt rosdock vor gefährlichen Aktionen (Maschinen-Tokens anlegen, Agenten sperren oder ersetzen, Vertrauensänderungen; später auch Secrets und Stacks entfernen) noch einmal nach Passwort und Einmalcode. **Im Modus `proxy` gibt es diese erneute Bestätigung nicht** (D-111). Vor dem Sperren oder Ersetzen eines Agenten fragt die Oberfläche nur „Wirklich …?“, als Schutz gegen Fehlklicks.

Der Grund: Ab dem Ausrollen (Bauabschnitt B2) kann jeder, der in rosdock angemeldet ist, einen Container starten, der jede Datei auf dem Host liest, auch ein Passwort oder TOTP-Geheimnis von rosdock. Eine eigene Bestätigung schützte im Modus `proxy` also nicht gegen eine gestohlene Sitzung. Der Schutz liegt deshalb beim Login-Proxy:

- einen zweiten Faktor für ganz rosdock verlangen;
- untätige Sitzungen früh beenden, beim Login-Proxy und mit `ROSDOCK_AUTH_SESSION_IDLE_HOURS`.

Eine gestohlene Sitzung beim Login-Proxy bedeutet vollen Zugriff auf rosdock (Bedrohungsmodell R-18). `ROSDOCK_AUTH_PASSWORD*` und `ROSDOCK_AUTH_TOTP_SECRET*` lehnt rosdock im Modus `proxy` ab, damit sich niemand auf sie verlässt.

Alle Aktionen, die im Modus `password` eine Bestätigung brauchen, liegen unter `/api/confirm/`. Auftrag 5.2 verlangt, dass diese Anleitung zeigt, wie Authelia und authentik für diesen Pfad eine frische Anmeldung verlangen. Das bietet keins von beiden (ihre Dokumentation, Stand Dezember 2026): Es gibt keine Einstellung für ein Höchstalter der Anmeldung auf einem Pfad. Was sie stattdessen bieten, steht bei den Beispielen.

## Traefik mit Authelia

Authelia mit Traefik einrichten wie in [Authelias Anleitung für Traefik](https://www.authelia.com/integration/proxies/traefik/); dort entsteht die Middleware `authelia@docker` mit der Kopfzeile `Remote-User` in `authResponseHeaders`. Für rosdock:

```yaml
services:
  rosdock-server:
    image: ghcr.io/rosdock/rosdock-server:0.1
    # Härtung, ./data, das Netz rosdock und der Healthcheck wie in
    # examples/server/compose.yaml; keine Ports
    environment:
      TZ: Europe/Berlin   # Zeitzone des Servers, wie in examples/server/compose.yaml
      ROSDOCK_HTTP_UI_URL: https://rosdock.example.com
      ROSDOCK_AUTH_MODE: proxy
      ROSDOCK_AUTH_PROXY_USER_HEADER: Remote-User
      ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS: 172.30.0.2   # feste Adresse von Traefik in diesem Netz
      ROSDOCK_AUTH_PROXY_LOGOUT_URL: https://auth.example.com/logout   # Abmelden bei Authelia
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
      # Den Pfad beantwortet der Outpost auf rosdocks eigenem Hostnamen, eingerichtet wie in authentiks Anleitung.
      ROSDOCK_AUTH_PROXY_LOGOUT_URL: https://rosdock.example.com/outpost.goauthentik.io/sign_out
    labels:
      traefik.http.routers.rosdock.middlewares: rosdock-no-user@docker,authentik@docker
      traefik.http.middlewares.rosdock-no-user.headers.customrequestheaders.X-authentik-username: ""
```

authentiks Dokumentation nennt keinen Weg, für einen Pfad eine frische Anmeldung zu verlangen. Was am nächsten kommt, gilt für die ganze Anwendung: ein Autorisierungs-Flow des Providers mit weiteren Schritten oder eine kurze „Last validation threshold“ in der Authenticator-Validation-Stage des Anmelde-Flows.

## oauth2-proxy

oauth2-proxy kann als Reverse-Proxy vor rosdock stehen (`--upstream=http://rosdock-server:8080/`). Mit `--pass-user-headers` (standardmäßig an) gibt es den Benutzer als `X-Forwarded-User` und `X-Forwarded-Preferred-Username` an rosdock weiter; `--skip-auth-strip-headers` (standardmäßig an) entfernt diese Kopfzeilen, wenn ein Client sie geschickt hat ([seine Dokumentation](https://oauth2-proxy.github.io/oauth2-proxy/configuration/overview)). Welchen Wert welche Kopfzeile trägt, hängt vom Identity-Provider ab, und die Dokumentation legt es nicht fest: eine wählen, zum Beispiel `ROSDOCK_AUTH_PROXY_USER_HEADER=X-Forwarded-Preferred-Username`, einmal anmelden und im Protokoll von rosdock den Actor des Ereignisses „Sitzung über den Login-Proxy gestartet“ ansehen. Läuft oauth2-proxy hinter einem weiteren Proxy, darf dieser rosdock nur über oauth2-proxy erreichen, und `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` nennt oauth2-proxy.

Auch oauth2-proxy hat keine Einstellung für eine frische Anmeldung auf einem Pfad. Seine Abmelde-Adresse ist `/oauth2/sign_out` auf rosdocks Hostnamen: `ROSDOCK_AUTH_PROXY_LOGOUT_URL=https://rosdock.example.com/oauth2/sign_out`. Das beendet nur die eigene Sitzung von oauth2-proxy; solange der Identity-Provider die Person noch kennt, meldet der nächste Aufruf sie ohne Nachfrage wieder an. Um auch diese Sitzung zu beenden, `--backend-logout-url` von oauth2-proxy auf die Abmelde-Adresse des Identity-Providers setzen.

## Einrichtung prüfen

1. Ohne Anmeldung muss `curl -H 'Remote-User: admin' https://rosdock.example.com/api/auth/session` (mit dem eigenen Namen der Kopfzeile) beim Login-Proxy enden (Weiterleitung oder 401), nie mit einer Antwort von rosdock.
2. Von einer anderen Maschine darf rosdocks Port gar nicht erreichbar sein. Ist er es doch, antwortet rosdock mit 403 `auth.proxy.untrusted` und schreibt für jede solche Anfrage eine Warnung ins Log.
3. Nach der Anmeldung zeigt das Protokoll „Sitzung über den Login-Proxy gestartet“ mit dem eigenen Namen und der Adresse des eigenen Rechners, die rosdock aus `X-Forwarded-For` des Login-Proxys nimmt.
4. Mit `ROSDOCK_AUTH_PROXY_LOGOUT_URL`: Der Knopf zum Abmelden führt auf die Abmeldeseite des Login-Proxys, und beim nächsten Aufruf von rosdock verlangt der Proxy eine neue Anmeldung. Meldet er ohne Nachfrage wieder an, hat der Login-Proxy nur seine eigene Sitzung beendet, nicht die bei seinem Identity-Provider (siehe oauth2-proxy).
