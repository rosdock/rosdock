# Sign-in through a login proxy (mode `proxy`)

*Deutsch: [login-proxy.de.md](login-proxy.de.md)*

In mode `proxy` rosdock has no sign-in of its own. A login proxy in front of it (for example Authelia, authentik or oauth2-proxy) signs people in and passes the user name in a request header. rosdock knows no particular product, only that header (prompt 5.2).

## What rosdock checks

| Variable | Meaning |
|---|---|
| `ROSDOCK_AUTH_MODE=proxy` | sign-in by the login proxy |
| `ROSDOCK_AUTH_PROXY_USER_HEADER` | the header with the user name, required, no default |
| `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` | the address of the login proxy, required. Name exactly that address: rosdock warns at start and in the settings if a range holds more than one address, because everything in it could pose as any user (D-41) |
| `ROSDOCK_AUTH_PROXY_LOGOUT_URL` | optional: the sign-out address of the login proxy. With it the UI shows a sign-out button (D-111) |
| `ROSDOCK_AUTH_PASSWORD*`, `ROSDOCK_AUTH_TOTP_SECRET*` | not allowed in mode `proxy`: rosdock does not start with them (D-111, see below) |

For every request, except `/healthz`, `/agent/v1/…` and `/api/v1/…`, which have their own checks and ignore the header:

- from an address outside `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS`: 403 `auth.proxy.untrusted`, the header is not read;
- without the header: 403 `auth.proxy.header_missing`. A login proxy that is set up wrongly shows at once instead of letting everything through;
- with the header more than once, empty, longer than 128 bytes, with characters that are not printable (control characters, also invisible ones such as U+200B; the ASCII space is allowed), or with a name of rosdock itself (`rosdock-user`, `rosdock-bot`, `rosdock-cli`, `api:…`): 403 `auth.proxy.user_invalid`.

The name from the header is the actor in the audit log. The UI shows "signed in through the login proxy". A sign-out button appears only with `ROSDOCK_AUTH_PROXY_LOGOUT_URL`: it ends the session in rosdock and then opens that address, so that the login proxy ends its session too; otherwise the proxy would start a new session in rosdock at once. Without the variable, sign out at the login proxy.

## What the login proxy has to do

1. **Be the only way to rosdock.** Do not publish rosdock's port on the host; the login proxy reaches it through the Docker network `rosdock`, which only the two share (architecture D-91; a network other containers use would let them past the proxy). Give the proxy a fixed address in that network and put exactly that address into `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS`.
2. **Set the header on every request it lets through**, with the name of the signed-in person.
3. **Never pass on a header the client sent itself.** Otherwise anyone could send `Remote-User: admin`. Traefik replaces the headers listed in `authResponseHeaders` with those of the login service. In a test with Traefik 3.8.2 it also removed a listed header that the client sent when the login service returned none (for example on a path the login service lets through without sign-in). Traefik's documentation does not promise this, so the examples below remove the header explicitly first. A router to rosdock without the login middleware passes a client's header on unchanged: every route to rosdock goes through the login service.
4. Let `/healthz`, `/agent/v1/` and `/api/v1/` through without sign-in once agents and API tokens exist (later stages); rosdock checks those itself.

## Confirming dangerous actions

In mode `password`, rosdock asks once more for the password and the one-time code before dangerous actions (creating machine tokens, revoking or replacing agents, trust changes; later also secrets and removing stacks). **Mode `proxy` has no such reconfirmation** (D-111). Before revoking or replacing an agent the UI only asks "Really …?", against a slip of the mouse.

The reason: from deploying (stage B2) on, whoever is signed in to rosdock can start a container that reads any file on the host, also a password or TOTP secret of rosdock. A confirmation of rosdock's own would therefore not protect against a stolen session in mode `proxy`. The protection lies with the login proxy:

- require a second factor for all of rosdock;
- end idle sessions early, at the login proxy and with `ROSDOCK_AUTH_SESSION_IDLE_HOURS`.

A stolen session at the login proxy means full access to rosdock (threat model R-18). `ROSDOCK_AUTH_PASSWORD*` and `ROSDOCK_AUTH_TOTP_SECRET*` are refused in mode `proxy`, so that nobody relies on them.

All actions that need a confirmation in mode `password` are under `/api/confirm/`. Prompt 5.2 asks this guide to show how Authelia and authentik demand a fresh sign-in for that path. Neither offers that (their documentation as of December 2026): there is no option for a maximum age of the sign-in for one path. What they offer instead is named in the examples.

## Traefik with Authelia

Set up Authelia with Traefik as described in [Authelia's Traefik guide](https://www.authelia.com/integration/proxies/traefik/); it defines the middleware `authelia@docker` with the header `Remote-User` in `authResponseHeaders`. For rosdock:

```yaml
services:
  rosdock-server:
    image: ghcr.io/rosdock/rosdock-server:0.1
    # hardening, ./data, the network rosdock and the health check as in
    # examples/server/compose.yaml; no ports
    environment:
      TZ: Europe/Berlin   # the server's time zone, as in examples/server/compose.yaml
      ROSDOCK_HTTP_UI_URL: https://rosdock.example.com
      ROSDOCK_AUTH_MODE: proxy
      ROSDOCK_AUTH_PROXY_USER_HEADER: Remote-User
      ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS: 172.30.0.2   # Traefik's fixed address in this network
      ROSDOCK_AUTH_PROXY_LOGOUT_URL: https://auth.example.com/logout   # Authelia's sign-out
    labels:
      traefik.enable: "true"
      traefik.docker.network: rosdock
      traefik.http.routers.rosdock.rule: Host(`rosdock.example.com`)
      traefik.http.routers.rosdock.tls: "true"
      # In this order: first remove what the client sent, then sign in.
      traefik.http.routers.rosdock.middlewares: rosdock-no-user@docker,authelia@docker
      traefik.http.middlewares.rosdock-no-user.headers.customrequestheaders.Remote-User: ""
      traefik.http.services.rosdock.loadbalancer.server.port: "8080"
```

Authelia's `access_control` can demand the second factor for one path (`policy: two_factor` with `resources`), but that is no fresh sign-in: a session that has passed the second factor once is let through. A rule only for `/api/confirm/` also does not fit the UI: the confirmation is a request in the background, which would end at Authelia's sign-in page. Demand the second factor for all of rosdock instead, and end idle sessions early with a short `session.inactivity`:

```yaml
access_control:
  default_policy: deny
  rules:
    - domain: 'rosdock.example.com'
      policy: 'two_factor'
```

## Traefik with authentik

Set up the proxy provider in forward-auth mode and the outpost as in [authentik's Traefik guide](https://docs.goauthentik.io/add-secure-apps/providers/proxy/server_traefik/); it defines the middleware (here `authentik@docker`) with `X-authentik-username` in `authResponseHeaders`. The header carries the user name, not the e-mail address. For rosdock, as above with:

```yaml
      ROSDOCK_AUTH_PROXY_USER_HEADER: X-authentik-username
      # The outpost answers this path on rosdock's own host name, as set up in authentik's guide.
      ROSDOCK_AUTH_PROXY_LOGOUT_URL: https://rosdock.example.com/outpost.goauthentik.io/sign_out
    labels:
      traefik.http.routers.rosdock.middlewares: rosdock-no-user@docker,authentik@docker
      traefik.http.middlewares.rosdock-no-user.headers.customrequestheaders.X-authentik-username: ""
```

authentik's documentation names no way to demand a fresh sign-in for one path. The closest mechanisms apply to the whole application: an authorization flow of the provider with further steps, or a short "Last validation threshold" in the authenticator validation stage of the authentication flow.

## oauth2-proxy

oauth2-proxy can stand in front of rosdock as a reverse proxy (`--upstream=http://rosdock-server:8080/`). With `--pass-user-headers` (default on) it passes the user to rosdock as `X-Forwarded-User` and `X-Forwarded-Preferred-Username`; `--skip-auth-strip-headers` (default on) removes these headers if a client sent them ([its documentation](https://oauth2-proxy.github.io/oauth2-proxy/configuration/overview)). Which value each header carries depends on the identity provider, and the documentation does not define it: choose one, for example `ROSDOCK_AUTH_PROXY_USER_HEADER=X-Forwarded-Preferred-Username`, sign in once and look at the actor of the event "Session started through the login proxy" in rosdock's audit log. If oauth2-proxy runs behind another proxy, that one must reach rosdock only through oauth2-proxy, and `ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS` names oauth2-proxy.

oauth2-proxy has no option for a fresh sign-in on one path either. Its sign-out address is `/oauth2/sign_out` on rosdock's host name: `ROSDOCK_AUTH_PROXY_LOGOUT_URL=https://rosdock.example.com/oauth2/sign_out`. That ends only oauth2-proxy's own session; while the identity provider still knows the person, the next visit signs in again without asking. To end that session too, set oauth2-proxy's `--backend-logout-url` to the sign-out endpoint of the identity provider.

## Check the setup

1. Without signing in, `curl -H 'Remote-User: admin' https://rosdock.example.com/api/auth/session` (with your header name) must end at the login proxy (redirect or 401), never with an answer from rosdock.
2. From another machine, rosdock's port must not be reachable at all. If it is, rosdock answers 403 `auth.proxy.untrusted` and logs a warning for every such request.
3. After signing in, the audit log shows "Session started through the login proxy" with your name and the address of your computer, which rosdock takes from `X-Forwarded-For` of the login proxy.
4. With `ROSDOCK_AUTH_PROXY_LOGOUT_URL`: the sign-out button leads to the sign-out page of the login proxy, and the next visit to rosdock asks for a new sign-in there. If it signs in again without asking, the login proxy ended only its own session, not the one at its identity provider (see oauth2-proxy).
