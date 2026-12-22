# Image updates

German version: [updates.de.md](updates.de.md).

rosdock tells you which containers have a newer image (stage A4.4, D-129). Only the server asks the registries; the agents send what they already know about the images (image ID, tags, digests, labels, build date, architecture). rosdock does not update anything yet. Each stack shows a command to copy instead; updating by rosdock itself comes with 6.11 in stage B5.

## What rosdock finds

| State | Shown as | Meaning |
|---|---|---|
| `update` | *Update available* | The registry has a newer image under the tag the container uses (same tag, new digest). For a self-built image: its base is newer, *rebuild* |
| `moved` | *Pulled, not restarted* | A newer image is already on the host (pulled or built), but the container still runs the old one |
| `newer` | *Upgrade to 1.28* | There is a higher version tag. The tag in the Compose file has to change for it |
| `error` | *Check failed* | The check failed and no digest from the registry is known yet; the reason is shown (codes below). If rosdock already knew a digest, a failed check keeps it: the state stays what that digest gives (for example *Update available*), with the reason of the failure beside it. So a short outage hides no known update |
| `ok` | *Up to date* | The registry has nothing newer |
| `pending` | *Not checked yet* | The check comes in the next round |
| `local` | *Self-built* | Built on the host, from no registry, and without a known base (see below) |
| `pinned` | *Fixed to one version* | The reference names a digest (`image@sha256:…`) |
| `skip` | *Registry not allowed* | The registry is not in the list of allowed registries |
| `nocheck` | *Check off* | The checks are switched off (`check_interval_hours: 0`) |
| `off` | *Switched off by label* | The container has the label `rosdock.update: off` |
| `unknown` | *Unknown* | The image list of the host is not known yet |
| `none` | *No information* | The container names no image rosdock could check |

The order of the table is the order of the pages: what needs an action first. *Update*, *pulled* and *upgrade* are counted in the navigation, the overview, the host list and the host page; an update is no finding and no error. `moved` needs no registry and shows even with the checks switched off.

**Upgrades.** Only a tag that is a version is compared (`1.27`, `v2.3.1`, `2025.12.0-rc1`; not `latest`, `stable` or a commit hash). Without a pattern, a higher tag must be built the same way: the same text before, between and after the numbers and as many numbers, so `1.27-alpine` is followed by `1.28-alpine`, not by `1.28`. Pre-releases are skipped: if the repository has channel tags such as `beta`, `next`, `rc`, `canary`, `preview`, `edge`, `unstable` or `testing` and one of them points to the tag found, its whole line (`3.5.x`) counts as a pre-release, unless the container itself runs on that line. A tag with only two numbers such as `1.28` has no line: only that tag is dropped, and a container on `1.27` is not offered the beta. These are compared by digest only (HEAD requests, which Docker Hub does not count as pulls). If a channel tag cannot be read (other than missing), the check reports the error and keeps the last higher tag rather than offer one that may be a pre-release.

**Self-built images.** A container whose image was built on the host is checked by its base. rosdock reads it from the label `rosdock.update.base` set on the container, else from the Dockerfile once the stack is in the repository, else from the label `rosdock.update.base` that the image carries (D-164). With a fixed digest in the base (`python:3.13-slim@sha256:…`) an update means the tag now points to another digest. Without one, rosdock compares the build date of the base in the registry with the build date of the running image: a younger base means *rebuild*. The build date is read for the platform of the host, or for `updates.platform`.

**The base from the Dockerfile** (D-130). rosdock reads the Compose files that started the container and the Dockerfile of the service from the repository. It builds and runs nothing. The `FROM` of the last stage counts, or of the stage in `target`; references to earlier stages are followed. `ARG` before the first `FROM` and `args` of the Compose file are filled in. `dockerfile_inline` is read too. If the service has `image:` next to `build:` and the running image comes from a registry, it is checked like any other. The page of the container names the Dockerfile. Where something stays open, rosdock does not guess but names the reason:

| Reason | Meaning |
|---|---|
| `variable` | a variable that only the host knows (`${VERSION}` in the Compose file, an `ARG` without a value) |
| `outside` | the context is an address or lies outside the folder of the stack |
| `missing` | the Dockerfile or a Compose file is not in the repository; also a Compose file that only the host has, such as an override written there by Ansible, when the files in the repository do not build the service |
| `dockerfile` | the Dockerfile cannot be read, or the stage in `target` does not exist |
| `compose` | the Compose file cannot be read, or the service uses `extends` or replaces the base with `additional_contexts` |
| `scratch` | `FROM scratch`: there is no base |
| `fixed` | the base has only a digest and no tag |
| `image` | after `FROM` stands no image name that rosdock knows |
| `nocompose` | the container was not started with Docker Compose, for example by Ansible, so no Dockerfile belongs to it |

**Without Compose** (D-164). A container started without Compose, such as with `docker run` or Ansible's `docker_container`, has no Dockerfile that rosdock could find. Write its base once into the Dockerfile as a label; Docker passes the labels of an image on to every container of it, however it is started:

```dockerfile
ARG BASE=python:3.13-slim
FROM ${BASE}
ARG BASE
LABEL rosdock.update.base=${BASE}
```

(`ARG BASE` stands a second time after `FROM`, because Docker forgets a variable from before `FROM` after it.) Put the `LABEL` into the last stage of a multi-stage build, or into a stage that it is built `FROM`; other stages do not reach the image. A label under `build: labels:` in the Compose file does not count as the image's own: write it into the Dockerfile. Only do this for an image that is built on the host where it runs: an image that carries the label is checked by its base, not at its registry, so for an image that you push to a registry and pull from there, leave the label out, or rosdock misses its updates. Labels are inherited: if you build on an image of your own that carries the label, set it again in every Dockerfile built on it. For that reason a readable Dockerfile in the repository goes before a label that only the image carries, unless that Dockerfile sets the label itself; a container with the same value as its image counts as one without. If the service also has `image:` and its image has a digest of a registry, the Dockerfile is not read and the label stays. The label can also be set on the container itself, where it goes first. rosdock does not read the standard label `org.opencontainers.image.base.name`: an image inherits the labels of the one it is built from, and official images set this one for their own base, `alpine` for example to `scratch`, so a self-built image would carry a base that is not its own. Third-party images do not set `rosdock.update.base`.

## Labels

| Label | Values | Effect |
|---|---|---|
| `rosdock.update` | `off` | no check for this container |
| | `digest` | only the tag itself is watched, no higher tags |
| `rosdock.update.tags` | a regular expression (Go syntax, at most 128 characters) | which tags count for an upgrade; the pattern must match the whole tag, and the tags are then compared by all their numbers. Example: `^\d+\.\d+-alpine$`. An invalid pattern finds nothing (error `pattern`) rather than falling back |
| `rosdock.update.base` | `image:tag` or `image:tag@sha256:…` | the base of a self-built image, on the container or as `LABEL` in the Dockerfile (see above); on the container it goes before the Dockerfile in the repository, on the image after it; without a tag `latest` counts; a value with only a digest is an error (`unknown_label`) |
| `rosdock.update.command` | one line, at most 1024 characters | an update command of your own for this container (see below) |

Each reference is checked once for all containers that use it, on every host. If they carry different patterns in `rosdock.update.tags`, the first one rosdock comes across counts for all of them. A container with `rosdock.update: digest` never shows an upgrade, even when another container of the same reference looks for higher tags.

## The update command

Each stack with an update or a pulled image has the button *Update stack* on the page *Updates*, a symbol with a prompt (D-129, D-139, D-141). It opens a small window with one fixed command, built from the Compose label `com.docker.compose.project.working_dir`, and copies it to the clipboard:

```sh
cd '/opt/stacks/nextcloud' && docker compose pull --ignore-buildable && docker compose build --pull --no-cache && docker compose up -d
```

It pulls what can be pulled, builds what is built from scratch with its base pulled (without the build cache, so that a build that clones code gets the new code as well), then recreates the containers whose image changed. In a stack without `build:` the build step does nothing. A folder that is not absolute, is longer than 512 characters or holds a quote or a control character gets no command. An upgrade needs a change of the tag in the Compose file; the command does not do that.

Each container of such a stack with an update or a pulled image has the same button for its image (D-141, D-142). Its command updates only this image and the services of the stack that use it and need the update, from the label `com.docker.compose.service`; the window names the containers it restarts, the others stay as they are. Here the services `app` and `cron` share one image:

```sh
cd '/opt/stacks/nextcloud' && docker compose pull --ignore-buildable app cron && docker compose build --pull --no-cache app cron && docker compose up -d --no-deps app cron
```

A service name that Compose would not accept (letters, digits, `.`, `_`, `-`, at most 128, starting with a letter or digit) gets no command. In the view by image the button stands beside the image, or beside each stack when several use it. rosdock does not run the commands itself yet; the window is where that choice will be offered later.

### Access to the host (SSH, web page, command of your own)

Without more, you paste the command on the host itself. In the settings of the host (the gear on its page), in the box *Access*, you can make that easier (key `access`, D-145). All parts are optional. The SSH address and the web page share one field, one per line: a line that starts with `https://` or `http://` is the web page, any other the SSH address. In the repository they stay two keys:

```yaml
# nas/_rosdock.yml
access:
  ssh: root@192.168.1.5               # with a port of its own: root@192.168.1.5:2222
  url: https://mesh.example.org/      # a page that gets you to the host
  command: ./update.sh {stack}        # instead of the Compose command, for each stack of this host
```

- **SSH address:** the command starts with `ssh`, and you can paste it on your own computer:

  ```sh
  ssh root@192.168.1.5 "cd '/opt/stacks/nextcloud' && docker compose pull --ignore-buildable && docker compose build --pull --no-cache && docker compose up -d"
  ```

  Without a user and a port your `ssh` decides, so a name from `~/.ssh/config` works too. The user must be allowed to run `docker` without `sudo`. If the folder of a stack has a special character in its name, such as `$`, `%` or `!`, the command stays without `ssh`: your own computer could run a part of the name. Paste it into a terminal on the host then.
- **Web page:** for example MeshCentral. Only links with `http` and `https`, without a user and a password. The link is kept in the Git repository, so do not enter one with a login token in it.
- **Command of your own:** replaces the Compose command for all stacks of the host. rosdock puts the name of the stack in for `{stack}`; otherwise the command stays as you write it, also without `ssh` in front. A rule for a single stack (see below) comes first. Do not write a password or a token into it: the command is kept in the Git repository as well, and everyone with a login to rosdock sees it.

The update window then has the buttons *Open SSH* and *Open web page*. *Open SSH* starts the program that your computer has registered for links with `ssh://`, for example PuTTY. A link cannot carry a command: rosdock therefore copies it first, without `ssh` in front, and you paste it there, in PuTTY with a right click. rosdock never connects itself and knows neither password nor key.

### Commands of your own

Not every stack is updated with `docker compose`: some by a script or Ansible, some containers were started without Compose. For these you can give rosdock a command of your own (D-141), in two ways:

- **A rule on the server**, under *Settings → Registries and updates → Update commands of your own*: for a stack, a container or every container of an image (a pattern as for changelogs), on one host or on all.
- **The label `rosdock.update.command`** on the container, for example in the Compose file:

```yaml
services:
  app:
    labels:
      rosdock.update.command: ssh admin@192.168.1.5 "cd /opt/ansible && ansible-playbook -i inventory.ini app.yml"
```

The order for a container: a rule for the container, then a rule for its image, then the label, last the fixed Compose command; a rule for one host comes before one for all hosts. A rule weighs more than the label, because anyone who may start containers on the host can set a label, while only someone signed in to rosdock can change a rule. A stack with a rule of its own is updated as a whole: *Update stack* shows that rule, and its containers get no command of their own beyond rules for them; in the view by image the button gives the command of the stack. A command is one line of at most 1024 characters without control characters; one with a part the agent hid (`***`, such as a password in an address) is left out.

rosdock only shows and copies a command of your own, it never runs it. The window says where the command comes from; for one from a label it asks you to read it first.

## Changelogs

Each container gets a link to its changelog where rosdock knows one (D-77, D-139), in this order:

1. the label `rosdock.changelog` of the container (Docker gives a container the labels of its image too);
2. the first rule of the key `changelogs` in `/_rosdock.yml` whose pattern matches the name of the image (see [repository.md](repository.md)), kept under *Settings → Registries and updates*;
3. the release page of the repository in the label `org.opencontainers.image.source`, for GitHub, Codeberg and gitea.com (`/releases`) and GitLab (`/-/releases`); not for a self-built image, whose label is that of its base.

Only `http` and `https` links without user data are shown, each opened in a new tab without a referrer. rosdock never fetches them.

## When rosdock checks

- Every `check_interval_hours` (default 24, at most 720; `0` switches the checks off), counted from the start of the last run, also over a restart. With `check_at`, a time of day such as `03:00` in the server's time zone (`TZ`), the runs start at that time instead, and for fewer than 24 hours again each interval from then on: with 6 hours at 03:00, 09:00, 15:00 and 21:00. With a time only 1, 2, 3, 4, 6, 8 or 12 hours or whole days fit. A run by hand does not move these times and passes over only one within the hour after it; if the server was off at one, the run starts as soon as it is up again (D-166). At the very first start, the run begins after 20 seconds. A run that a restart cut off goes on with the references it had left (D-143).
- Each reference is checked once per run, however many containers on however many hosts use it.
- Between two references of the same registry rosdock waits `request_pause_seconds` (default 10); one of another registry does not wait for it (D-172).
- A reference that appears between two runs is checked in the same way, without waiting for the next run. One that a host runs in a version the last check did not know (for example it was updated just after the check) is checked again at once, at most every 5 seconds.
- *Check now* starts a run at once, at most every 10 minutes; while one runs, it is refused. The run leaves out what was checked in the last minute. The button says when the last check was and, during a run, how far it is.
- The page shows whether the last run was started by hand or automatically. In the console log every run and every check has a `trigger`: `manual` (started by a person), `schedule` (the interval has passed), `new` (a new reference) or `updated` (the host has just updated).
- The check symbol at a stack and at an image (on the page *Updates* and under *All images*), checks only those references; its hint says when they were checked last. They go before the queue and are also checked outside a run (D-141, D-142). A reference checked less than a minute ago is not asked again; at most 64 wait. The pause between requests to the same registry still holds. The symbol turns from the click until the check is done.
- The results are kept in the database (table `image_checks`), so a restart does not ask every registry again. Results that no container has used for 30 days are deleted.

## Registries

rosdock asks only registries from the list `registries` in `/_rosdock.yml` (D-75), edited under *Settings → Registries and updates*. Without the key, the nine public registries of the old version apply: `docker.io`, `gcr.io`, `ghcr.io`, `lscr.io`, `mcr.microsoft.com`, `public.ecr.aws`, `quay.io`, `registry.gitlab.com`, `registry.k8s.io`. Adding a registry needs no reconfirmation: rosdock can only send anonymous requests to public addresses.

Some registries answer through another host, want a token from a login service or redirect to a CDN. rosdock follows only the hosts of this fixed table, and only for registries in the list:

| Registry | API | Token from | May redirect to |
|---|---|---|---|
| `docker.io` | `registry-1.docker.io` | `auth.docker.io` | `production.cloudflare.docker.com`, `production.cloudfront.docker.com` |
| `gcr.io` | – | – | – |
| `ghcr.io` | – | – | `pkg-containers.githubusercontent.com` |
| `lscr.io` | – | `ghcr.io` | `pkg-containers.githubusercontent.com` |
| `mcr.microsoft.com` | – | – | `*.data.mcr.microsoft.com` |
| `public.ecr.aws` | – | – | `*.cloudfront.net` |
| `quay.io` | – | – | `*.quay.io` |
| `registry.gitlab.com` | – | `gitlab.com` | `cdn.registry.gitlab-static.net` |
| `registry.k8s.io` | – | – | `*-docker.pkg.dev` |

`*.quay.io` matches one more label in front (`cdn01.quay.io`), `*-docker.pkg.dev` one label that ends in `-docker` (`europe-west3-docker.pkg.dev`). A registry added in the UI is asked under its own name only, with no other token or redirect host.

**Rules for every request** (5.9):

- HTTPS only, no credentials. Private registries come with credentials in stage B3.
- Every name is resolved before the connection. An address that is private, loopback, link-local or otherwise not public is refused (error `refused`), and the connection goes to exactly the address checked, so a second DNS answer cannot switch it. The same holds for every redirect.
- Answers are at most 4 MiB. A tag list follows at most 30 pages and reads at most 10,000 tags; a next page is followed only as a relative link to the tag list of the same repository.
- A check of one reference takes at most 2 minutes.

## Error codes

| Code | Meaning |
|---|---|
| `not_allowed` | the registry is not allowed |
| `unauthorized` | 401 or 403: the image is private or needs a login |
| `not_found` | 404: the image or the tag is gone |
| `rate_limited` | 429: too many requests; the next run tries again |
| `status` | another HTTP status |
| `unreachable` | network error or timeout |
| `refused` | the destination breaks the rules above |
| `auth_refused` | the token service is neither the registry itself nor one of the table |
| `no_digest` | the answer had no digest |
| `bad_response` | the answer was too big or unreadable |
| `no_platform` | the image has no variant for the platform |
| `no_created` | the build date of a base or of the running image is not known |
| `pattern` | the pattern in `rosdock.update.tags` is invalid |
| `unknown_label` | the value of `rosdock.update.base` is invalid |

## Settings

```yaml
# _rosdock.yml
updates:
  check_interval_hours: 24    # 0 = off, at most 720
  request_pause_seconds: 10   # 1 to 300
  stale_after_days: 180       # "no update for a long time", 0 = off, at most 3650
  platform: ""                # e.g. linux/arm64; empty: that of the host
  check_at: "03:00"           # optional: start the runs at this time of day (D-166)
update_commands:              # commands of your own (see above)
  - stack: immich
    command: ssh admin@192.168.1.5 ./update-immich.sh
  - host: henry.example.org
    container: gitea-runner
    command: docker pull gitea/runner:latest
```

There are no environment variables for this (D-129 replaces the `ROSDOCK_UPDATE_*` of 4.4). See [repository.md](repository.md) for the file.

## Pages

- **Updates:** every container grouped by its stack (the *Group by stack* box, on by default; off, by its image; an image used in several stacks shows in each), those that need an action first, with the link to the changelog (its address shows on hover). The *Filter* shows updates and upgrades (the default), only updates, only upgrades, the containers without an update for a long time, or all. The numbers above link to their filter. Each stack is a block of its own that folds away. Stacks and images have the same two symbols, one below the other: the command, only with an update or a pulled image, and the check (D-142); the state of the checks with *Check now*; an explanation of the states.
- **No update for a long time:** an image that is up to date, but whose newest version (for a self-built image: its base) is older than `stale_after_days`. Nobody may maintain it any more. An image with an update or a higher tag waiting is not marked: it is old because it was not pulled.
- **All images:** every image of every host with its build date, the oldest first. An image older than `stale_after_days` with no update, pull or higher tag waiting is marked: an image built long ago with nothing newer may no longer be maintained.
- **Settings → Registries and updates:** the settings above, the allowed registries with *Add* and *Remove*, the rules for changelog links and the fixed table.
- **Hosts:** a ring per host with the containers with an update or a pulled image, with an upgrade, and the rest. A container with both an update and a higher tag counts once, as an update.
- The page of a container shows its state with the build dates, the base, the labels and the changelog link; the list of containers marks an update below the image and makes a block of each stack, with how many containers it has and how many run (the *Group by stack* box, on by default), or sorts by stack.
