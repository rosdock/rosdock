# The repository and the Git remote

*Deutsch: [repository.de.md](repository.de.md)*

rosdock keeps its configuration in a Git repository on the server, in the data volume under `repo/`. Every action in the UI or the API that changes the configuration is one commit. Only the server works with Git; agents never read from or write to the repository or the remote.

A Git remote is optional. Without one, the repository lives only in the data volume; back the volume up. With one, the server fetches changes from it and pushes its own commits to it, so the remote holds a copy and the configuration can also be changed there.

## Content

rosdock writes and reads these files (architecture 6.1, 6.2).

| Path | Content | Written by |
|---|---|---|
| `_tasks/<id>.md` | one task: a YAML head and the text in Markdown, see [tasks.md](tasks.md) | rosdock when a task is added, changed, done, opened again or deleted, or a step is checked off; or by hand |
| `_agents/<agent>.pub` | the public key of an enrolled agent (`rosdock1:…`, one line) | rosdock, at enrolment, replacement and revocation |
| `_rosdock.yml` | global settings: `sites:` with the agents, the `timezone` and the machines of each site, `redact_patterns:` for every host, `machines:`, `ip_plan:`, `graph:`, `network_colors:`, `internet:`, `vpn_cidrs:`, `auth_providers:`, `ignore:` (networks and files), `registries:`, `updates:`, `changelogs:`, `update_commands:` | rosdock when an agent is created with a site, and when sites, machines, the IP plan, the graph, a colour, the route settings for all hosts or a site, the allowed registries, the update settings, the links to changelogs or the update commands are changed in the UI; or by hand |
| `<agent>/_rosdock.yml` | settings of one host: `mute:`, `redact_patterns:`, `timezone:`, `machine:`, `network_colors:`, `internet:`, `vpn_cidrs:`, `proxies:`, `auth_providers:`, `ignore:`, `access:`. The server's own host (`ROSDOCK_CORE_HOST_NAME`) has such a file too, without `mute:` | rosdock when an agent is muted, gets a machine, a colour or route settings for this host in the UI, or a finding of this host is hidden or shown again, or its access is changed; or by hand |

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

### Sites and machines (A4.2)

```yaml
# _rosdock.yml
sites:
  home:
    agents: [pi]                # hosts without a machine
    machines:
      pve1:                     # a machine of the site
        guests:                 # guests without rosdock (at most 200)
          - {name: opnsense, kind: vm, vmid: 100}
machines:
  nuc:
    site: office                # a machine outside sites names its site, or none
```

```yaml
# nas/_rosdock.yml
machine: {name: pve1, kind: lxc, vmid: 105}   # kind: vm, lxc or bare-metal; VMID 100 to 999999999
```

The site of a host comes from its machine; a host without a machine gets it from `sites.<site>.agents`. Both are set in the settings of the host (the gear on its page, *Change site and machine*), through the API or here, never by the agent: it has no variable for it and sends nothing that changes it, so a compromised agent cannot move itself into the scope of other machine tokens (D-93). A host listed at another site than its machine is shown at the machine's site with a note and counts for the scope of no machine token (D-98). A machine is written into `machines:` when it is created in the UI and stays where it is when it is changed; a machine that hosts still name cannot be deleted. Machine and site names follow the rule `a-z`, `0-9`, `_`, `-`, at most 63 characters, starting with a letter or digit; at most 500 machines.

Guests with rosdock appear on their machine by themselves; the others are entered by hand. rosdock does not add up the load of the guests: an LXC container without lxcfs reports the memory and processors of the whole machine, so a sum would count them several times.

### IP plan, graph and colours (A4.2)

```yaml
# _rosdock.yml
ip_plan:
  purposes:                     # at most 16; with a pattern first, then the order
    - name: web
      label: Web (Traefik)      # at most 40 characters
      cidr: 10.20.0.0/16        # IPv4, /16 to /23; number n is the n-th /24 of the range
      pattern: '{service}_web'  # network names, {service} exactly once; without it {service}_<name>
      hub: traefik              # the container that joins every network of the purpose
      color: '#2E86AB'          # without it, a colour of the palette
  stack_cidr: 172.30.0.0/16     # /14 to /24; stack networks take the next free /24
  stack_reserved_cidrs: [172.30.0.0/24]
  forbidden_cidrs: [192.168.0.0/16]
  legacy_network: proxy         # the old flat network that containers leave for hub networks
graph:
  collapse_networks_at: 10      # a container with more networks folds its chips
  lines_max_members: 0          # networks with more members draw their lines only when selected; 0: always
network_colors:
  backup_net: '#7B4FA0'         # for every host
```

```yaml
# nas/_rosdock.yml
network_colors:
  monitoring_default: '#117864' # for this host only; wins over the global one
```

A network belongs to a purpose when one of its IPv4 subnets lies in the purpose's range; when the purpose has a `pattern`, its name must match it too. When several fit, the purposes with a `pattern` win over those without, and among each the order of the list decides. The number of a hub network counts in /24 steps from the start of the range, from 1 (D-95). Lists of ranges hold at most 64 entries, `network_colors` at most 1,000 per file. The colour of a network comes, in this order, from `network_colors` of the host, the global `network_colors`, the label `rosdock.color` of the network, its purpose, and the palette.

These settings replace the environment variables `ROSDOCK_NET_*`, `ROSDOCK_UI_COLLAPSE_NETWORKS_AT_COUNT` and `ROSDOCK_UI_LINES_MAX_MEMBERS` of the old version (D-92). They are edited under *Settings → IP plan and graph*, the colours in the graph; every change is a commit and an audit entry and takes effect at once.

### Routes and internet (A4.3.1)

```yaml
# _rosdock.yml
internet:
  outbound: proxy             # direct, proxy (only through HTTP_PROXY) or none
vpn_cidrs: [10.8.0.0/24]      # ranges of a VPN besides Tailscale
auth_providers:               # login services of your own that rosdock does not know
  my-sso:
    kind: login               # login, basic, ip-allowlist, mtls or custom
    match:                    # at least one of the three lists
      traefik_middlewares: [sso@file]
      forward_auth_urls: ['http://sso:9000/verify']
      images: [example/sso]
sites:
  home:
    agents: [nas]
    internet:
      inbound: forwarded      # public, forwarded (port forwarding in the router) or none
```

```yaml
# nas/_rosdock.yml
internet: {inbound: none}
proxies:                      # only when the image does not tell
  traefik:
    kind: traefik             # traefik, caddy, nginx-proxy, swag, cloudflared, npm, or none: no proxy
    entrypoints: {websecure: internet, wg: vpn}   # internet, lan, vpn or local
```

`internet` says how a host is reached from the internet and how its containers reach it (D-66). For each direction the file of the host wins over its site and the site over the global file; without any, rosdock assumes `public` and `direct`, the careful way: an open route then counts as reachable from the internet. `vpn_cidrs` of all levels apply together (at most 64 per file). An entry of `auth_providers` in the file of a host replaces the global one of the same name. Names of login services follow the rule of site names.

These settings change only how routes are judged and shown, never a rule of rosdock (D-92). They are edited under *Settings → Routes and internet*, on the page of a site and in the tab *Routes* of a host; every change is a commit and an audit entry (`settings.routes.changed`) and takes effect at once.

**Files of proxies.** rosdock reads the configuration of a proxy (dynamic files of Traefik, Caddyfile, `config.yml` of cloudflared, files of nginx-proxy and SWAG) from the repository, at the commit of the settings in effect (D-63, D-116). The stack folder of a proxy comes from its Compose label `com.docker.compose.project.working_dir`; a bind mount below the parent of that folder maps to the same path below `<agent>/` in the repository. Example: `/opt/docker/traefik/dynamic` on the host is `nas/traefik/dynamic` in the repository. rosdock never reads a file whose path has a part starting with `_` (rosdock's own files and secrets) or a file whose name starts or ends with `.env` (`.env`, `.env.local`, `x.env`, `.envrc`); at most 64 files a proxy, each at most 1 MiB. A mount outside the stacks directory stays *not evaluated*.

**IP filters.** For an `ipAllowList` (or `ipWhiteList`) middleware of Traefik, from labels or a dynamic file, rosdock reads `sourceRange` and narrows how far the route reaches to the widest of its ranges: only LAN ranges make it *LAN*, VPN ranges (Tailscale and `vpn_cidrs`) *VPN* (D-139). The entry point stays visible next to it. rosdock narrows only where the address the filter checks is the client's, and keeps *internet* with a note when the filter uses `ipStrategy` (the address from `X-Forwarded-For`), when a tunnel delivers the requests, when a range cannot be read, or when a range overlaps a Docker network of the host or rosdock does not know those networks: requests that Docker passes on (an IPv6 client through docker-proxy, for one) or that come through another container carry such an address. Allow only the ranges of your home network, such as `192.168.1.0/24`, not all of `172.16.0.0/12`. rosdock cannot see a forwarding outside Docker that delivers requests from the internet with a private sender address (frp, rathole, a VPS that forwards through WireGuard, Tailscale Funnel, rootless Docker): with such a setup *LAN* is wrong, and the route can still be reached from the internet. IP filters of Caddy and nginx are recognised, their ranges not read yet.

### Hidden findings (A4.3.2)

```yaml
# _rosdock.yml
ignore:
  networks:                   # for a network of this name on every host
    backup_net:
      codes: [network.empty]
      reason: Used only during the nightly backup
```

```yaml
# nas/_rosdock.yml
ignore:
  containers:
    pihole:
      codes: [port.bypass]    # codes of findings, see findings.md
      reason: DNS for the home network on port 53
  networks:
    iot_net:
      codes: [network.forbidden]
      reason: The cameras expect this range
```

`ignore` hides findings on purpose, each entry with its codes and a reason, which is required (at most 500 characters on one line; D-118). `containers` and `volumes` exist only in the file of a host; `files` names files with a finding of gitleaks; for a network, the entry of the host comes before the global one. A hidden finding stays visible in a list of its own. *Hide* and *Show again* at a finding in the UI write these entries, each a commit and an audit entry (`finding.hidden`, `finding.shown`). The codes, the labels `rosdock.ignore` and `rosdock.hostports` at a container and the limits are in [findings.md](findings.md).

### Image updates (A4.4)

```yaml
# _rosdock.yml
registries:                   # the registries rosdock may ask; without the key the nine of the default list
  - docker.io
  - ghcr.io
  - registry.example.com:5000
updates:
  check_interval_hours: 12    # 0 switches the checks off; at most 720 (default 24)
  request_pause_seconds: 10   # pause between two requests to the same registry, 1 to 300 (default 10)
  stale_after_days: 365       # "no update for a long time", 0 = off, at most 3650 (default 180)
  platform: linux/arm64       # for the build date of a base; empty: that of the host
  check_at: "03:00"           # optional: runs start at this time of day, in TZ (D-166)
changelogs:                   # links to changelogs by image name; the first that matches counts
  - image: ghcr.io/immich-app/*
    url: https://github.com/immich-app/immich/releases
  - image: nginx
    url: https://nginx.org/en/CHANGES
update_commands:              # update commands of your own; a rule comes before the label
  - stack: immich
    command: ssh admin@192.168.1.5 ./update-immich.sh
```

The four keys exist only in the global file. `registries` lists the registries rosdock may ask for newer images, by name and perhaps a port, in lowercase, at most 64 (D-75). Without the key the default list of the old version applies; an empty list allows none. rosdock writes the list sorted; saving the default list in the UI takes the key out again, and so does saving the defaults of `updates`. `changelogs` gives images without their own label `rosdock.changelog` the link to their changelog; a rule comes before the release page from `org.opencontainers.image.source` (D-139): `image` is a name without a tag in lowercase, where `*` stands for any characters but `/` and `?` for one, `nginx` meaning `docker.io/library/nginx`; `url` is an `http` or `https` address without user data, at most 512 characters; at most 128 rules, no pattern twice; an empty list takes the key out. `update_commands` gives a stack, a container or the containers of an image a command of one's own instead of the Compose command (D-141): exactly one of `stack`, `container` and `image` (a pattern as in `changelogs`), optionally `host`; `command` is one line of at most 1024 characters; at most 128 rules, no target twice on the same host; rosdock shows and copies the command, it never runs it. All four are edited under *Settings → Registries and updates*; every change is a commit and an audit entry (`settings.registries.changed`, `settings.updates.changed`, `settings.changelogs.changed`, `settings.update_commands.changed`). What rosdock checks, the labels and the rules for the requests are in [updates.md](updates.md).

A key that the running version does not know yet is refused with its line. A settings file that cannot be read keeps its last valid content in effect; the problem is shown in the UI and written to the audit log. rosdock keeps comments and the order of keys when it edits a file; the indentation becomes 2 spaces.

Every commit names who triggered it: the author is the user from the UI (`<name>@rosdock.invalid`) or `api:<name of the token>` (the name, never the token); the committer is `rosdock-bot`. The message is written in the language of `ROSDOCK_REPO_COMMIT_LANGUAGE` and ends with the trailers `Rosdock-Action` and `Rosdock-Trigger`.

### Thresholds of the metrics (M1)

```yaml
# _rosdock.yml
metrics:
  threshold_minutes: 5        # 1 to 1440 minutes (default 5)
  thresholds:
    container_memory_percent_of_limit: { warning: 90, error: 98 }
    containers_memory_percent_of_host: { warning: 80, error: 90 }
    host_cpu_percent: { warning: 85, error: 95 }
    docker_disk_bytes: { warning: 200GB }
    docker_disk_growth_per_day_bytes: { warning: 20GB, error: 50GiB }
sites:
  home:
    agents: [nas]
    metrics:
      thresholds:
        host_cpu_percent: { warning: 95 }   # for the hosts of the site: a warning only
```

```yaml
# nas/_rosdock.yml
metrics:
  threshold_minutes: 15
  thresholds:
    docker_disk_bytes: {}     # off for this host
```

`metrics` exists at every level: the global file, a site under `sites` and the file of a host (D-174). Each threshold and `threshold_minutes` come from the most specific level that writes them, the host, then its site, then the global file; an entry takes the place of the one above as a whole, so the site above has no error for the CPU, and `{}` turns a threshold off; an empty entry (`host_cpu_percent:` with nothing after it) counts as missing, as everywhere in the file, so the one above stays. Shares are numbers above 0 and below 100; sizes are a number always with its unit, `B`, `kB`, `MB`, `GB`, `TB` (powers of 1000, as Docker shows them) or `KiB`, `MiB`, `GiB`, `TiB` (powers of 1024), at most one space before the unit; `warning` must be below `error`. Without the key there are no thresholds. They are edited under *Settings → Thresholds of the metrics* (all hosts), on the page of a site and in the settings of a host (*Thresholds of the metrics*); every change is a commit and an audit entry (`settings.thresholds.changed`) and takes effect at once. The form writes numbers for shares and a text with its unit for sizes; it leaves out what it does not set, so a field left empty there is no level, and a threshold taken from above has no entry. What each threshold measures is in [metrics.md](metrics.md#thresholds), the findings it makes in [findings.md](findings.md#thresholds-of-the-metrics).

### Stacks (B1)

| Path | Content | Written by |
|---|---|---|
| `<host>/<stack>/…` | the files of a stack, with the same paths as in its folder on the host | rosdock, when you take the stack or a file of it over; or by hand |
| `<host>/<stack>/.rosdockignore` | files of the host that are left out on purpose | rosdock, with *Ignore*; or by hand |
| `<host>/<stack>/_rosdock.yml` | settings of the stack: `compose_files` | rosdock, when you name a Compose file; or by hand |
| `_archive/<host>/<stack>/…` | a removed stack, kept with its files as they were (the `.env` still encrypted); with the date appended when the archive has the name already. It counts for no host | rosdock, when you remove a stack into the archive, and when you delete an entry of the archive for good |

**Taking over** copies files from the host into the repository; nothing changes on the host. On the page of a stack, *Take over into the repo* lists its files. Compose files, Dockerfiles, single mounted files and `.env` files are chosen already, other small text files are offered. Every takeover is one commit with your name and an entry in the audit log (`stack.adopted`). *Take over all stacks* on the tab *Stacks* of a host does this for every stack that is not in the repository, with one commit each.

- **`.env` files** go in only encrypted ([below](#encrypted-env-files-b3)): `.env`, names that end with `.env` such as `db.env`, and variants such as `.env.production` or `.env.local`. Templates such as `.env.example` go in readable, as they hold no passwords; old copies such as `.env.bak` stay on the host. Without a key they are left out, and rosdock says so. `ROSDOCK_SECRETS_REPO_MODE` changes that: `off` always leaves them out, `plaintext` puts them in readable, for tests only.
- **Other files with passwords**, such as private keys, stay on the host. So do files over 256 KB, and files whose name has a meaning of its own in the repository: `.sops.yaml`, `.sops.yml`, `.gitattributes`, `.gitmodules`, `.rosdockignore` and `_rosdock.yml`.
- **Passwords in other files:** before anything goes in, [gitleaks](https://github.com/gitleaks/gitleaks) checks every file that would be readable. If it finds something, nothing is taken over yet, and you decide for each file: take the password over as a secret, leave the file out, or take it over with a reason. The reason hides the finding `repo.secret` ([findings.md](findings.md)). *Take over all stacks* skips such a stack and names it.
- **As a secret:** in a Compose file next to the `.env` of the stack, the password can go encrypted into that `.env`. The Compose file in the repository then says `${DB_PASSWORD}` in its place, which Docker Compose fills in from the `.env` when it starts. You choose the name; rosdock proposes one from the key, such as `POSTGRES_PASSWORD`. This needs the key of the encryption; a `.env` that is on the host comes along. rosdock refuses when the same password stands at another place too, such as in a healthcheck or in another file of the stack, or when a service reads the `.env`, for example with `env_file`, as the password would then go into its container; this also holds for files taken over later. Every Compose file of the stack on the host must be taken over too, as Compose reads it as well. On the host nothing changes until you deploy: the password still stands in the file there, and the page of the stack shows the file as the same, with a hint. `<host>/_rosdock.yml` names the moved names under `moved_secrets`, never their values. When you take the `.env` of the host over again later, the moved passwords that a file of the stack still refers to stay in it. As long as the `.env` holds a moved password, rosdock refuses every Compose file that reads the `.env`, also in later takeovers.
- **In configuration files:** the same works in a YAML file (`.yml`, `.yaml`) that a service of the stack binds as a volume, such as `./config/app.yml:/etc/app.yml:ro`, also in a subfolder. The file in the repository then says `${DB_PASSWORD}`. Docker Compose fills in nothing in such a file: rosdock does that when it deploys the stack, and only for the names it moved itself. If you copy the file straight from the repository to a host, it holds only `${DB_PASSWORD}`. Other formats such as JSON or TOML do not work yet: leave such a file out or take it over with a reason.
- **Later, at the finding:** a Compose or configuration file that is in the repository already with a password, for example taken over with a reason, has the button *Take over as a secret* at its finding `repo.secret` under *Findings*. The same checks hold, on the files of the stack in the repository; the file must be one that the last scan of the host names as a Compose file right in the folder of the stack or as a YAML file that a service binds, and a `.env` that is on the host must be in the repository already. When that scan could not list all files of the stack, because there is too much in its folder or in the stacks folder of the host, nothing moves: rosdock cannot tell then which files Docker Compose and the services read. The same holds when a stack is taken over. The commit changes only the repository and writes `stack.secret.moved` in the audit log. The old password stays readable in the history of the repository: change it afterwards.

Later, the page of the stack compares both sides. A file that is only on the host has the buttons *Into the repo* and *Ignore*; a file that differs has *Take the host’s version*.

**Compose files of a stack.** rosdock knows the Compose files of a stack from the labels of its containers, from `COMPOSE_FILE` in its `.env` and from the names Compose looks for itself, such as `compose.yaml`. A Compose file that you only use with `docker compose -f`, whose name sounds like passwords (such as `credentials.yaml`), rosdock cannot tell while the stack does not run, as it never opens such a file. The page of the stack then asks, and *credentials.yaml is a Compose file* writes `compose_files` into the `_rosdock.yml` of the stack; at the takeover a box does the same in the same commit. The list starts with the files Compose starts the stack with now, the new one at the end; check the order, which is the order of `-f`. Once the key is there, the files of the list are the Compose files of the stack; the checks before a password moves (above) still count every file the host names as a Compose file too. A file of the list missing on the host is a finding (`stack.compose-file-missing`), and so is a stack that runs with other files (`stack.compose-files-differ`). The audit log says `stack.compose_files`.

```yaml
# nas/app/_rosdock.yml
compose_files:
  - compose.yaml
  - credentials.yaml
```

```
# nas/wiki/.rosdockignore: one path or pattern per line
notes.txt
*.log
backup/
```

A pattern is compared with the path in the folder of the stack. `*` stands for any characters but `/`, `?` for one; a folder stands for everything in it. Lines that start with `#` are comments. At most 500 lines count. A file that is in the repository is compared even if a line names it.

**The history of a repository.** rosdock checks the files as they are now, not older commits. If you connect a repository that existed before, check its history once on your own computer, in a clone of it:

```sh
gitleaks git --redact .
```

A password that shows up there is known to everybody who can read the repository: change it.

### Encrypted `.env` files (B3)

| Path | Content | Written by |
|---|---|---|
| `*.env` and variants such as `.env.production` or `db.env.local`, in every folder; not templates such as `.env.example` | variables and passwords, encrypted with [sops](https://getsops.io) and [age](https://age-encryption.org): the names stay readable, the values do not | rosdock, or you with `sops` |
| `.sops.yaml` | the public keys of everybody who can decrypt | rosdock, when encryption is set up and when a key is added or removed |
| `.gitattributes` | `*.env diff=sopsdiffer`, for readable differences on your own computer | rosdock, when encryption is set up |

**Set up once,** under *Settings → Encryption*:

1. *Create key*. rosdock keeps it as `keys/age.key` in the data volume.
2. Save a copy. This command on the server shows the key; put the line that starts with `AGE-SECRET-KEY-PQ-1` into your password manager:

   ```sh
   docker exec rosdock-server rosdock-server age-key show
   ```

3. *I have saved the key*. Only now does rosdock encrypt. Without a copy, a broken server would mean that nobody can ever read the passwords again.

**An emergency key** is a second key that can decrypt everything, for example when the server is gone. `docker exec rosdock-server rosdock-server age-key new` prints a pair: the private half goes into your password manager, the public half (`age1pq1…`) into the page. rosdock encrypts every file again for it. Keys of the older kind (`age1…` without `pq`, `ssh-…`) are refused, because future quantum computers could break them.

**Removing a key** encrypts every file again without it, with a new data key. Whoever had the key may have read the old passwords and can still read old versions in the history: change the important ones. Files that rosdock cannot read are named afterwards; whoever could open them before still can.

**Files that are readable in the repository** are listed on the same page, with a button that encrypts them. The readable version stays in the history of the repository, so change the passwords in them afterwards. Templates such as `.env.example` or `.env.local.sample`, copies such as `.env.bak` and files of another format such as `.env.json` are never encrypted.

**On your own computer** you need sops 3.12 or later and a private key that rosdock knows, in `~/.config/sops/age/keys.txt` (Windows: `%AppData%\sops\age\keys.txt`, macOS: `~/Library/Application Support/sops/age/keys.txt`). `sops edit nas/shop/.env` opens the file in your editor and encrypts it again when you save. sops tells the format by the end of the name, so for a variant such as `.env.production` say it: `sops edit --input-type dotenv --output-type dotenv nas/shop/.env.production`, and the same with `sops encrypt`. Without it sops writes a file of another format, which rosdock counts as readable. For readable differences in `git diff`, once per clone:

```sh
git config diff.sopsdiffer.textconv "sops decrypt --input-type dotenv --output-type dotenv"
```

`.gitattributes` names only `*.env`, as a template such as `.env.example` is not encrypted. For a variant, add its own line, such as `.env.production diff=sopsdiffer`.

**Repositories from earlier test versions** have the rule `\.env$` in `.sops.yaml`, which does not hold for `.env.production`. rosdock puts the new rule in its place the next time it writes `.sops.yaml`, for example when a key is added or removed. Rules of your own stay.

rosdock refuses a few things that sops would leave readable or change: names that start with `sops_` or end with `_unencrypted`, and values over several lines. It names the line. It also refuses rules that leave values readable (`unencrypted_regex` and the like), in `.sops.yaml` and in encrypted files. `.sops.yaml` has to be plain YAML: no anchors (`&name`), aliases (`*name`), merge keys (`<<`) or tags (`!!binary`, `!x`), as sops could read such a file otherwise than rosdock checks it.

Run `sops` only in the top folder of the repository. sops takes the nearest `.sops.yaml` at or above the folder it runs in, so a `.sops.yaml` anywhere else would replace the file that rosdock checks. rosdock names such files, and `.sops.yml` files to be safe, on the page *Settings → Encryption* and records them in the audit log when they come from the Git remote (`secrets.config.stray`); delete them.

**If someone changes `.sops.yaml` on the remote,** nothing happens at first: rosdock goes on encrypting for the keys it knows and asks you on the page *Encryption* whether the change is right.

### Editing in VS Code

The settings files have a JSON Schema each, in `docs/schemas` of the public repository: `rosdock-global.schema.json` for `/_rosdock.yml`, `rosdock-agent.schema.json` for `<agent>/_rosdock.yml` and `rosdock-stack.schema.json` for `<agent>/<stack>/_rosdock.yml`. With the extension *YAML* (Red Hat) and this line at the top of a file, VS Code suggests the keys while you type, shows what each one does and marks a mistake at once, not only when rosdock fetches the commit and refuses it:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/rosdock/rosdock/main/docs/schemas/rosdock-global.schema.json
sites:
  home:
    agents: [nas]
updates:
  check_at: "03:00"
```

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/rosdock/rosdock/main/docs/schemas/rosdock-agent.schema.json
timezone: Europe/Berlin
access:
  ssh: admin@nas.example.org
```

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/rosdock/rosdock/main/docs/schemas/rosdock-stack.schema.json
compose_files: [compose.yaml, credentials.yaml]
```

Instead of `main`, the tag of your version (such as `v0.2.0`) gives exactly its keys. The schema knows the keys and some allowed values; whether a site exists or an address is valid only rosdock checks. A file that rosdock creates has the line already, in its second line; to a file that exists rosdock never adds it. VS Code loads the schema from GitHub; rosdock itself does not.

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
- **A new or changed agent key** does not take effect. It waits under *Changes from the remote* on the page *Repository* until someone accepts it (with reconfirmation in mode `password`) or rejects it. Until then the accepted key stays the only valid one. Rejecting writes the accepted state back with a commit.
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

Back up the server's data volume. It holds the server key (`keys/server.key`), the key for the `.env` files (`keys/age.key`), the database and the repository.

If the volume is lost, a new server with the same remote takes over the repository and, once, the agent keys in `_agents/`, and warns until someone acknowledges it (threat model R-16). Check `_agents/` on the remote before the start. The agents still trust the key of the old server: each of them needs a replacement (a new invite with *Replace* and an empty data volume on the host). A later stage keeps the server key encrypted in the repository, so that a recovery keeps it (architecture 6.1).

**The key for the `.env` files** (`keys/age.key`): with encrypted files in the repository and no key, rosdock does not start. Put your copy of the key back as `keys/age.key` in the data directory, owned by the user rosdock runs as and with mode `0600`, or give it as `ROSDOCK_SECRETS_AGE_KEY_FILE`. Check `.sops.yaml` on the remote as well; *Settings → Encryption* shows its keys and counts them only after you have confirmed. If only an emergency key is left, use it as the key of the new server.
