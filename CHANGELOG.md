# Changelog

All notable changes to rosdock are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/) with three numbers (architecture D-135). Updates of dependencies are summed up in one line per version.

## [Unreleased]

### Added

- Compose files that only `docker compose -f` uses: a file named like a password, such as `credentials.yaml`, which rosdock never opens, can be named as a Compose file on the page of a stack that does not run, or with a box when the stack is taken over. rosdock writes it into `compose_files` in the new `_rosdock.yml` of the stack, which also has a JSON schema, and treats the file as a Compose file. A file of the list missing on the host, and a stack that runs with other files, are findings.
- Help while typing `_rosdock.yml` in VS Code and other editors: JSON schemas for the global file and the file of a host name every key, what it does and which values fit, and mark keys that rosdock refuses. New files written by rosdock name their schema in their second line; for files you have, `docs/repository.md` shows the line to add.
- Image updates at a fixed time of day: under *Settings → Registries and updates* the check can start at a time such as 03:00, daily or every few hours from then on.
- Tasks use the space of the page: the list shows the steps done, the creation date and what runs at the linked hosts, stacks and containers; the page of a task has its details and links on the right; editing uses the whole width, with buttons for bold, checklists, bullet lists and links and a preview of the text, suggested tags in a list that filters while you type, and the stacks, containers, networks and volumes of the host suggested for a new link.
- DNS check: rosdock asks a DNS server whether the names that dnsweaver should make records for exist, and where they lead. Off by default, as the names go to that DNS server; switched on under *Settings → Integrations*, with how often (every hour by default) and which DNS server: the system's, or an address of your own. Each host can follow that switch or have its own. The page of a container shows what the DNS server answered; a name that is missing or leads elsewhere twice in a row becomes a finding. *Check now* asks again at once.
- DNS check with up to five DNS servers: each by its address, over TLS (`tls://`) or over HTTPS (`https://…/dns-query`), with an expected target of its own and a switch whether its answers make findings or only show. *Test* asks one DNS server at once, before saving. A host can leave single DNS servers out. The page of a container shows which DNS server only shows its answers, which target it expects, and when the DNS servers answer a name differently (split DNS). Own certificate authorities for DNS over TLS or HTTPS come from `ROSDOCK_NET_DNS_CHECK_CA_FILE`.
- Images that you build yourself and start without Compose, for example with Ansible: the page of the container says how to name the base, best once in the Dockerfile as `LABEL rosdock.update.base=…`, which Docker passes on to every container of the image. A Compose file that only the host has is named as the reason instead of saying nothing.
- Image updates: a filter for updates, upgrades or images without an update for a long time, with the numbers as links to it; a stack and each image have the same two buttons, one opens a window that copies the command to update it, the other checks it at once; the command for an image covers all containers of the stack that use it.
- The containers of a host can be grouped and sorted by stack; grouping is on by default. Each stack is a block of its own that can be folded, with how many of its containers run.
- Update commands of your own for stacks and containers that are not updated with `docker compose`, such as by a script or Ansible: as a rule under *Settings → Registries and updates*, for a stack, a container or an image, or as the label `rosdock.update.command` on the container. A rule comes before the label; rosdock only copies the command.
- Export: the network map of one host, some hosts or all hosts as SVG, PNG or JSON, from the map of a host or from the host list. Anonymised by default on the server, so no real name reaches the browser but the stack names when you keep them: names, domains, paths and free values get pseudonyms in a new random order each time, every IP network moves to a random one of the same size and kind, and what can be reached from where stays the same; stack names can stay. No secret is in any export, and every export is in the audit log. The format is described in `docs/export.schema.json`.
- Export of the findings from their page, as a report (Markdown) or a table (CSV), with what each finding means and what to do. It takes the filters of the page and is anonymised by default like every export.
- Integrations with Sablier and dnsweaver, by the labels of your containers and without access to the services: on the page of a container, when Sablier keeps it awake, through which routes it wakes, and which DNS records dnsweaver should create; new findings when a sleeping container cannot wake up. Each can be switched off under *Settings → Integrations*.
- The audit log shows whether an entry was made by a person, through the API or by rosdock itself and why, with a filter; the page *Updates* says the same about its last check.
- Access per host: with an SSH address the update commands start with `ssh` and can be pasted on your own computer; the update window opens SSH or a web page such as MeshCentral; a command of your own can replace the usual one for all stacks of the host.
- The page of a host counts the containers with the Docker socket and lists them; volumes without a name are marked, with the reason why a name is better.
- Findings are the one place for what can be improved: new findings for volumes without a name, volumes without a container, volumes of a Compose project that is gone (often after renaming a stack), a stacks folder that is not mounted, labels of Sablier that it cannot read and labels of dnsweaver on a host without dnsweaver. A volume finding can be hidden with `ignore.volumes` in the file of the host. The number of containers with the Docker socket and the notice on volumes without a name lead to the filtered findings; the filter of the findings takes several codes and a group such as `socket.*`.
- The stacks of a host: a new tab lists every Compose stack with what runs of it, and whether its files are the same as in rosdock's Git repository; a page for each stack shows its files. rosdock reads the folder of the stacks read-only and sends names, sizes and checksums, never the contents; files with passwords such as `.env` are named, but not opened. **To use it on hosts that run rosdock already,** add `- /opt/docker:/opt/docker:ro` under `volumes` in rosdock's `compose.yaml`, or your own folder together with the new variable `ROSDOCK_DOCKER_STACKS_DIR`. rosdock does not start if `ROSDOCK_CORE_DATA_DIR` and that folder lie in each other.
- Encryption for `.env` files in the repository, with sops and age and safe against future quantum computers: names such as `DB_PASSWORD` stay readable, the values do not. Set up under *Settings → Encryption*: create the key, save a copy of it, done. You can add an emergency key, encrypt `.env` files that are readable in the repository, and decide about changed keys that come from the Git remote. New variables `ROSDOCK_SECRETS_REPO_MODE` and `ROSDOCK_SECRETS_AGE_KEY`; new commands `rosdock-server age-key show` and `age-key new`.
- Each host has a settings page behind the gear on its page, with where it runs (site and machine) and how to reach it by hand; the head of the host page names site and machine as links.
- The host list can be sorted by *Most findings* and exported as a *Table of the hosts (CSV)* with what the list shows; it is the first choice in the export window and anonymised by default like every export.
- Integrations per host: in the settings of a host, Sablier and dnsweaver can each follow the setting for all hosts, or be on or off for this host alone. *Settings → Integrations* says how many hosts have a setting of their own.
- Tasks: a short to-do list for the homelab, one file per task in the repository, every change a commit. Priority, tags, a due date, a weekly, monthly or yearly repeat, links to hosts, stacks, containers, sites, machines and findings, and a text in Markdown with steps to check off. *Add task* at hosts, stacks, containers and findings; open tasks on the start page and the host list; in the search and in the export with real names. See `docs/tasks.md`.
- Taking stacks over into the Git repository: choose the files of a stack, or take over all stacks of a host at once; nothing changes on the host. `.env` files go in only encrypted. Before anything goes in, gitleaks checks the files for passwords and keys; with a finding you leave the file out or take it over with a reason. Later, single files follow with *Into the repo*, *Ignore* (a `.rosdockignore` in the folder of the stack) or *Take the host’s version*. The new finding `repo.secret` names files in the repository that hold a readable password. Hosts need this version of rosdock for their `.env` files. See `docs/repository.md`.
- Take over as a secret: when gitleaks finds a password in a Compose file of a stack you take over, the password can go encrypted into the `.env` of the stack, and the Compose file in the repository gets `${NAME}` in its place. rosdock proposes the name; nothing changes on the host, and the page of the stack shows the file as the same, with a hint. Compose files that `COMPOSE_FILE` in the `.env` of the stack names count as well. See `docs/repository.md`.
- Take over as a secret also later: a password in a Compose file that is in the repository already has the button *Take over as a secret* at its finding. The old password stays in the history of the repository; the dialog says so.
- Updates of images that you build yourself: once the stack is in the repository, rosdock reads the base image from the Dockerfile and says when it is newer; the label `rosdock.update.base` is no longer needed, but still wins. Where the base cannot be told for certain, the page of the container says why.

### Changed

- "Old" images are now "no update for a long time": only an up-to-date image whose newest version is older than the setting, which `0` switches off.
- Hints no longer hide below a table; the update column of the hosts list shows only its ring on wider screens; a link to a changelog shows its address on hover, and release pages on gitea.com count as changelogs too.
- The Content-Security-Policy of the UI allows images from `blob:` URLs, which only the page itself can make, so the export can turn its SVG into a PNG.
- *Check now* says when the last check was and how far a running one is; its symbol turns meanwhile, as on every busy button.
- On phones the bar at the bottom has *Updates* instead of *Agents*, which moved to *More*; long image and volume names break.
- The networks that Docker makes itself (`none`, `host`, `bridge`) say what they are for, and that it is normal when they have no members.
- Lighter heads and lists: the tab *Findings* and the findings column of the host list show the bare number with its symbol; the state of a host and *Server* in its head, and how a host runs (physical, VM, LXC) in the host list, are symbols alone with the words on hover.
- The clock beside a time lines up with it wherever it stands.
- *Access* of a host has one field for the SSH address and the web page, one per line; rosdock tells them apart by `https://` or `http://`.
- The images of a host say *Built* instead of *Created*: the day on which the maker built the image.
- Times of the last 24 hours read as "3 minutes ago" with a clock, the exact time and UTC in the hint; English dates use the British order (19 Dec 2026, 18:39:59).
- The host list is calmer: state, server and the kind of machine are symbols or small pills with the words in a hint. *Problems first* is now *Connection problems first*.
- The page of a host: an image with an update and a higher version shows both, one below the other; *Add task* is a small button with a symbol, and the number of findings in its tab looks like the other numbers.
- *Settings → Registries and updates* uses the whole width for the fields of the update check.
- Copying a command and the buttons of the network map are symbols; the integrations are switched on and off with switches that say what a click does.

### Fixed

- Files with passwords that another stack uses stay unread: a file that a Compose file names as `env_file` or secret in the folder of another stack (`../db/db.conf`) counts as a secret there too, also through a file it includes or extends from another folder, and a file named with a variable for its folder counts by its name in every stack. A file given to `docker compose --env-file` counts as a secret, read from the label Docker keeps. When one stack points where rosdock cannot follow (a variable for the whole path, a link, a file that cannot be read or lies outside the stacks directory), rosdock reads only Compose files and Dockerfiles on that host, and the page of each stack names the stack that is the reason.
- Taking a password over as a secret: a stack whose `COMPOSE_FILE` rosdock cannot read for sure (a `.env` that is a link, a `.env` with `COMPOSE_FILE` that is not written in the plain form `NAME=value` in every line, a space other than blank or tab, a separator or an entry with a variable, an entry with a space at its edge, outside the folder or one that does not exist, an entry below `.git` or not named like YAML, more than 64 entries), and one whose running project started a Compose file outside its folder, not named like YAML or gone since, now counts as unclear, so its files are named but not read. A secret file that is also a Compose file in the repository is checked for the name like the other Compose files.
- The dialog to take a password over as a secret no longer shows the answer for a password chosen before, when that answer comes late.
- Suggestions while typing: each shows once, and the mark of the typed text stays in place after letters such as İ.
- The host settings no longer block saving the other switches when the file of the host already leaves out every DNS server; a `dns_check.skip` list in a file is checked like the other keys.
- The task list loads the state of the hosts and containers it links only when the links change or once a minute, not on every change in the repository.
- *Settings → Registries and updates*: typing a number into one of the fields of the update check made the whole box disappear.
- Editing a task: *Cancel* while the task was still loading led to the list instead of back to the task.
- An agent revoked at the moment it asked for work is refused at once, instead of after up to 30 seconds.
- A request that the browser ends early, for example by leaving the page, is no longer logged as an error.
- The button that checks a stack or an image for updates at once showed an error, although the check had started.
- A fault in a page says so in plain words instead of a code.
- A restart of the server no longer starts a whole new round of update checks: one round per check interval is enough, and a round that was cut off goes on.
- On a very busy host, a Git command stopped at its time limit could leave the server unable to save any change until a restart.

## [0.1.0] - 2026-12-18

The first version of rosdock rebuilt in Go, a preview: it shows what runs on your Docker hosts, but does not manage stacks yet.

### Added

- Two images, `rosdock-server` and `rosdock-agent`, on `ghcr.io`: built on GitHub from this repository, signed with cosign without a key and with a SLSA provenance, so anyone can check where an image comes from. Both are built `FROM scratch` without a shell, for `linux/amd64`, `linux/arm64`, `linux/arm/v7` and `linux/arm/v6`; configuration through environment variables and logs with clear levels.
- Sign-in with a password, optionally with a one-time code, or through a login proxy; sessions, protection against cross-site requests, an audit log and settings. The UI speaks English and German and can be installed as an app.
- The server keeps its settings in a Git repository, optionally with a remote.
- Agents are invited in the UI, on the server's command line or through the API. Each enrols with its own key, uses post-quantum cryptography, and connects to the server on its own; the server shows whether each one is reachable. Machine tokens for Ansible and monitoring.
- Every host shows what Docker reports about its containers, volumes, images and networks, with secrets hidden and revealed by a click, and the history of starts and stops in the time zone of your choice.
- The networks of a host as a graph with an IP plan; sites group the hosts, machines hold the hosts that run on them; Ctrl+K searches everything.
- Reverse proxies and their routes, with where each can be reached from and what protects it; a route open to the internet stands out. An IP filter of Traefik narrows how far a route reaches, unless Docker can bypass it; the address of a route opens with a click.
- Findings: what may need a look on each host, each with what to do; one meant to be so is hidden with a reason.
- Image updates: rosdock asks the registries which containers have a newer image or a higher version and shows, stack by stack, the command to update it, with a link to the changelog of each image (from a label, a rule of your own or the release page of its repository) and a ring per host.
- Its own design, with the colours of the logo, on every page.

[Unreleased]: https://github.com/rosdock/rosdock/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/rosdock/rosdock/releases/tag/v0.1.0
