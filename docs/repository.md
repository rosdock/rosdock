# The repository and the Git remote

*Deutsch: [repository.de.md](repository.de.md)*

rosdock keeps its configuration in a Git repository on the server, in the data volume under `repo/`. Every action in the UI or the API that changes the configuration is one commit. Only the server works with Git; agents never read from or write to the repository or the remote.

A Git remote is optional. Without one, the repository lives only in the data volume; back the volume up. With one, the server fetches changes from it and pushes its own commits to it, so the remote holds a copy and the configuration can also be changed there.

## Content

Stages A3 and A4.1 write and read these files. Later stages add stacks, secrets and more settings (architecture 6.1, 6.2).

| Path | Content | Written by |
|---|---|---|
| `_agents/<agent>.pub` | the public key of an enrolled agent (`rosdock1:…`, one line) | rosdock, at enrolment, replacement and revocation |
| `_rosdock.yml` | global settings: `sites:` with the agents and the `timezone` of each site, `redact_patterns:` for every host | rosdock when an agent is created with a site, or by hand |
| `<agent>/_rosdock.yml` | settings of one host: `mute:`, `redact_patterns:`, `timezone:`. The server's own host (`ROSDOCK_CORE_HOST_NAME`) has such a file too, without `mute:` | rosdock when an agent is muted in the UI, or by hand |

```yaml
# _rosdock.yml
sites:
  home:
    agents: [nas, pi]
    timezone: Europe/Berlin     # IANA name; the hosts of the site show their times in it
redact_patterns: ['*apikey*']   # hides more values on every host, in addition to the built-in ones
```

```yaml
# nas/_rosdock.yml
mute:
  until: 2027-01-15T18:00:00Z   # RFC 3339, at most one year ahead
  reason: Rack is being moved
redact_patterns: [dsn]          # in addition to the global ones, for this host
timezone: Europe/Lisbon         # wins over the site's
```

`redact_patterns` are names of environment variables, labels or arguments, with `*` and `?`, case ignored (at most 64 per file). They can only add to the built-in patterns (`*password*`, `*secret*`, `*token*`, `*key*`, `*auth*users*`); values of environment variables are always hidden. A host gets new patterns at once and sends everything again, hidden by them.

`timezone` decides the zone of the view "host" in the UI (prompt 8.1). Without it, the UI uses the UTC offset that Docker reports for the host, shown as `UTC+01:00`.

A key that the running version does not know yet is refused with its line. A settings file that cannot be read keeps its last valid content in effect; the problem is shown in the UI and written to the audit log. rosdock keeps comments and the order of keys when it edits a file; the indentation becomes 2 spaces.

Every commit names who triggered it: the author is the user from the UI (`<name>@rosdock.invalid`) or `api:<name of the token>` (the name, never the token); the committer is `rosdock-bot`. The message is written in the language of `ROSDOCK_REPO_COMMIT_LANGUAGE` and ends with the trailers `Rosdock-Action` and `Rosdock-Trigger`.

## Connecting a remote

1. Create an empty repository on the Git host, or use one that already holds rosdock's repository (see *Recovery*).
2. Create an access token that may read and write this one repository and nothing else. Most Git hosts ignore the user name for access tokens; for a GitLab deploy token, set its user name in `ROSDOCK_REPO_REMOTE_USER`.
3. Put the token into a file next to the server's compose file and pass it as a secret:

   ```sh
   mkdir -p secrets && (umask 077 && printf '%s\n' 'the-token' > secrets/repo-token)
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

4. Restart the server. The page *Repository* shows the state of the remote.

Only `https://` remotes are allowed, and their certificate is always checked; for a private CA, give its certificates in `ROSDOCK_REPO_REMOTE_CA_FILE`. rosdock follows no redirects. The token reaches git only as a header of each call; it is never part of a URL, a file or a log line. All variables are described in [configuration.md](configuration.md).

## How rosdock stays in step with the remote

- **Fetching.** Every `ROSDOCK_REPO_POLL_INTERVAL_MINUTES` minutes (15 by default; `0` turns it off), when someone presses *Fetch now* on the page *Repository*, and before every commit, rosdock asks the remote for the head of `ROSDOCK_REPO_BRANCH`. The fetch before a commit waits at most 30 seconds and is skipped for a minute after the remote failed, so an action never hangs on an unreachable remote.
- **Adopting.** New commits on the remote are adopted only as a fast-forward. Commits of rosdock that the remote does not have yet are replayed on top of them; authors, dates and messages stay. A replayed commit gets a new commit ID, so an ID in the audit log can be outdated; the message is the same.
- **Pushing.** An action makes its commit at once and answers; the push follows. While the remote cannot be reached, the commits wait (the page *Repository* counts them) and are pushed later.
- **No webhook.** Changes on the remote take effect only after the next fetch. Actions in the UI and the API take effect at once.

## Changes on the remote

The repository can be changed on the remote like any other. rosdock checks every change before it adopts it:

- **A deleted `_agents/<agent>.pub`** revokes the agent at once.
- **A new or changed agent key** does not take effect. It waits under *Changes from the remote* on the page *Repository* until someone accepts it (with reconfirmation) or rejects it. Until then the accepted key stays the only valid one. Rejecting writes the accepted state back with a commit.
- **`_rosdock.yml` files** take effect as soon as they are adopted.

Whoever can write to the remote can, once a change is deployed, take over the hosts (threat model R-2). Keep the number of writers small, use two-factor authentication, and protect the branch against force pushes.

## Problems

The page *Repository* and the navigation show a problem with the remote; the console log of the server has the details.

| State | Meaning | What to do |
|---|---|---|
| not reachable | the remote did not answer | nothing; rosdock works with its own repository and pushes later |
| token refused | the remote refused the access token | create a new token, replace the file, restart the server |
| certificate | the certificate of the remote is not trusted | set `ROSDOCK_REPO_REMOTE_CA_FILE` |
| force push | the remote dropped commits that rosdock had; nothing is adopted or pushed | restore the old head of the branch on the remote; the console log names it (`known`) |
| own history | the remote holds a different repository | use an empty remote or one with rosdock's repository |
| conflict | rosdock's commits do not apply on top of the changes on the remote; nothing is adopted or pushed | undo or adjust the conflicting change on the remote; the console log names both heads |
| push refused | the remote got new commits in the meantime | nothing; rosdock fetches and tries again |
| error | the remote answered with another error | see the console log of the server |

## Recovery

Back up the server's data volume. It holds the server key (`keys/server.key`), the database and the repository.

If the volume is lost, a new server with the same remote takes over the repository and, once, the agent keys in `_agents/`, and warns until someone acknowledges it (threat model R-16). Check `_agents/` on the remote before the start. The agents still trust the key of the old server: each of them needs a replacement (a new invite with *Replace* and an empty data volume on the host). A later stage keeps the server key encrypted in the repository, so that a recovery keeps it (architecture 6.1).
