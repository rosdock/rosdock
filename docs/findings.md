# Findings

*Deutsch: [findings.de.md](findings.de.md)*

A finding is something rosdock noticed on a host or in the settings that may need a look: a port past the reverse proxy, a network in a forbidden range, a route open to the internet. Each finding has a **code** that never changes its meaning, a **level**, the **object** it is about (a container, network, volume, route, host or machine) and a few values for its text. The UI explains every finding in plain words and says what to do (texts in `web/src/locales/*.json`, `findings.codes.<code>`).

The server derives the findings from what the host reports, its routes and the settings in the repository, again whenever one of them changes. The rules only read; they never change anything. A rule checks only what is set: without a stack range there is no "outside the stack range", without forbidden ranges no "forbidden range" (D-68). One object has one finding per cause, the one with the highest level: a network in a forbidden range is not also "outside the stack range". rosdock judges no container by its image: the same rules hold for Portainer, rosdock itself and the reverse proxy, which rosdock knows by its routes, not by its image; only `port.bypass` spares a reverse proxy, as its ports are meant to be open (prompt 6.19). The only list of images is the one of applications with a login of their own, which only changes the advice (see below).

## Where they show

- The page **Findings** (under *More*, or from any count of findings) lists all findings of all hosts, errors first, with filters for host, site, level and code; the filters stand in the address, so a filtered view can be bookmarked. Hidden findings follow in a list of their own.
- The tab **Findings** of a host, the box *Findings for this container* on the page of a container.
- The number of errors in the navigation, the column *Findings* of the host list, the errors on the cards of the sites.
- Findings are the one place for what can be improved (D-159): the page of a host shows such things only as a number or a short notice that leads to the filtered findings, such as the card *with the Docker socket* (`code=socket.*`) and the notice on volumes without a name in the tab *Volumes* (`code=volume.*`).
- The IP plan marks networks with an error or a warning in red or amber.

The button *Export* on the page *Findings* saves them as a report or a table, anonymised if you want to ask for help in a forum: [export.md](export.md#the-findings-as-a-report-or-a-table).

## Levels

| Level | Meaning |
|---|---|
| error | Very likely a real problem: something is reachable that should not be, or the settings contradict each other. |
| warning | Often a problem, sometimes on purpose. Check it, then fix it or hide it with a reason. |
| hint | Worth knowing, rarely urgent. |

A route open to the internet is an error only when `internet.inbound: public` is written at a level of the host (the global file, the site or the host); without it rosdock does not know that the host is reachable at all and reports a warning (D-119).

## Hiding a finding

A finding that is meant to be so can be hidden, always with a reason (D-118). A hidden finding is not gone: it stays in the list *Hidden findings* with its reason and does not count as an error or warning.

- **In the UI:** *Hide* at the finding, with a reason (required, at most 500 characters on one line). rosdock writes the code into `ignore.containers`, `ignore.networks`, `ignore.volumes` or `ignore.files` in the file of the host, as a commit and an audit entry (`finding.hidden`). *Show again* takes the code out again (`finding.shown`). One entry has one reason for all its codes: hiding another finding of the same container takes the earlier reason into the field, and saving replaces it for all of them.
- **In the file of a host** (`<agent>/_rosdock.yml`), by hand:

  ```yaml
  ignore:
    containers:
      pihole:
        codes: [port.bypass]
        reason: DNS for the home network on port 53
    networks:
      backup_net:
        codes: [network.empty]
        reason: Used only during the nightly backup
    volumes:
      old_photos:
        codes: [volume.orphaned]
        reason: Kept until the new photo app has been running for a month
    files:
      wiki/config.example.yml:
        codes: [repo.secret]
        reason: Example values from the manual, no real password
  ```

  A file is named by its path in the folder of the host in the repository (at most 512 characters). Taking a file over with a reason despite a finding of gitleaks writes this entry (D-161).

- **In the global file** (`_rosdock.yml`): `ignore.networks`, for a network of this name on every host, and `ignore.files`, with the path from the top of the repository, such as `nas/wiki/config.example.yml` or `notes/old.txt` for a file outside the folders of the hosts. The file of the host comes first. `ignore.volumes` is not allowed there: a network of the same name, such as `proxy`, is often set up on purpose on every host, but a volume holds the data of one host, so whether it can go is decided per host.
- **At the container**, with labels in the compose file:

  ```yaml
  labels:
    rosdock.ignore: socket.mounted, container.privileged
    rosdock.ignore.reason: Backup tool, needs the socket and all rights
  ```

  A label without `rosdock.ignore.reason`, or with an empty one, hides nothing; the finding then says that the reason is missing (parameter `ignore_reason_missing`, which every finding of a container or of a route to it can have). *Show again* in the UI cannot undo a label; remove it from the compose file.

What can be hidden: the findings of containers, networks, volumes and files of the repository, and of routes, through the container the route leads to (or its proxy, if the target is no container of the host). The findings of the settings of all hosts and those of a host itself (its clock, the stacks folder) cannot be hidden: they go away only when the cause is fixed.

Limits: at most 1,000 entries per list and file, at most 64 codes per entry. A code has the form `a-z`, `0-9`, `.`, `_`, `-`, starting with a letter, at most 64 characters; a code that this version does not know is accepted, so that a file stays readable when a later version drops one.

## Expected ports: `rosdock.hostports`

A container that publishes a port on every address or a public one goes past the reverse proxy (`port.bypass`), and past firewalls such as ufw and firewalld, which Docker skips. When that is wanted, the label names the ports with a reason; the finding then becomes a hint:

```yaml
labels:
  rosdock.hostports: 53/udp, 53/tcp
  rosdock.hostports.reason: DNS for the home network
```

Entries are `port`, `port/proto`, `address:port` or `address:port/proto` (`tcp` when no protocol is given; `tcp`, `udp` or `sctp`), separated by commas. An entry with an address counts only for a port published on that address: `127.0.0.1:8080` does not cover 8080 on every address. Without a reason the label counts for nothing. For a container in the network of the host (`network_mode: host`), Docker knows no ports: there the label is the only way rosdock learns which ports it opens, and a port listed for every address or a public one is reported.

## Codes

Each table lists the level, the object and when the finding comes. The values in braces are the parameters of the text; every finding also has `object` and `host`.

### Containers

| Code | Level | When | Parameters |
|---|---|---|---|
| `port.bypass` | warning, hint if every port is listed in `rosdock.hostports` with a reason | A container that is no reverse proxy publishes a port on every address or a public one (not on 127.0.0.1, a LAN or VPN address). | `ports`, `expected`, `routed` (it also has a route), `reason` |
| `socket.public` | error | A container with the Docker socket mounted publishes a port on every address or a public one. | `ports` |
| `socket.host-network` | warning | A container with the Docker socket runs in the network of the host. | – |
| `socket.mounted` | warning | A container has the Docker socket mounted (and none of the two above). | `source` |
| `container.privileged` | warning | `privileged: true`. | – |
| `container.pid-host` | warning | `pid: host`. | – |
| `container.sys-admin` | warning | `cap_add` has `SYS_ADMIN` or `ALL`. | `capability` |
| `container.stopped` | warning | Not running (exited, dead or created), although `restart` is `always`, `unless-stopped`, or `on-failure` and the exit code is not 0. Not for a container that Sablier keeps asleep. | `state`, `restart`, `exit_code` |
| `container.no-compose` | hint | Started with `docker run`, not with Docker Compose. | – |
| `egress.bypass` | warning | The container reaches an egress proxy but also the internet directly (D-74). | `proxies` |
| `egress.offline` | warning | An egress proxy does not reach the internet itself, although the host may go out. | – |
| `extra-host.nowhere` | warning | An entry of `extra_hosts` leads nowhere: to an address in a network of the container where no container is, or, for a container only in internal networks, to an address outside them or to `host-gateway` (D-124). Not checked with `network_mode: host`. | `entries` |
| `extra-host.not-fixed` | hint | An entry of `extra_hosts` leads to a container whose address is not fixed; after a restart it may be another one. An alias is the better way (D-124). | `entries`, `targets` |
| `volume.unnamed` | hint | The container keeps data in a volume that Docker made without a name (64 hexadecimal digits), because the Compose file names none for it. After `docker compose down` the container starts with a new, empty volume (D-159). | `count`, `destinations` (the paths in the container) |

### Volumes

| Code | Level | When | Parameters |
|---|---|---|---|
| `volume.orphaned` | hint | No container uses the volume, running or stopped (D-159). | – |
| `volume.project-gone` | hint | No container uses the volume, and it belongs to a Compose project (label `com.docker.compose.project`) of which no container is left, often after the stack was renamed. Instead of `volume.orphaned` (D-159). | `project` |

### Routes and hosts

| Code | Level | When | Parameters |
|---|---|---|---|
| `route.open` | error with `internet.inbound: public`, else warning | A route to a service is reachable from the internet without any protection (D-119). The object is the first host name of the route with its first path. | `proxy`, `container`, `target`, `port`, `hosts`, `paths`, `app_login` |
| `route.entrypoint-missing` | warning | A Traefik router names an entry point that its proxy does not have spelled exactly so (D-190). Traefik compares the names exactly: with none of its entry points it turns the router off (404), else it uses the router on the others only. Only when rosdock read every entry point of the proxy: from its flags or its static file, none set by variables of the container. The routers of one address make one finding, off only if none of them works there. A host with more than one Traefik: an entry point that another one has is no finding, and a router turned off at one and served by another is left out at the first. Traefik's own entry point `traefik` (:8080) counts when the API or the REST provider runs without TLS, or ping or the Prometheus metrics on their default entry point. The object is the first host name of the route with its first path. | `proxy` and `container` (of the first router), `router` (one or more), `entrypoints`, `like` (the same name in another case), `active`, `off`, `spelling` |
| `host.clock-skew` | error | The clock of the host is more than 5 minutes off from the server's; the server refuses its messages (D-84). | `seconds` |
| `stack.compose-file-missing` | warning | `compose_files` in the `_rosdock.yml` of a stack names a file that its folder on the host does not have (D-169); docker compose would fail with the list. Object: that `_rosdock.yml`. Not while the list of files of the stack is cut short, nor for a file in a folder that a container mounts. | `stack`, `files` |
| `stack.compose-files-differ` | hint | The stack runs with other Compose files, by the labels of its containers, than `compose_files` names, or in another order (D-169). Object: the `_rosdock.yml` of the stack. | `stack`, `files`, `listed` |
| `stack.files-entry-missing` | warning | `files` in the `_rosdock.yml` of a stack names a file that the repository does not hold for the stack (D-177); a deploy passes the entry over. Object: that `_rosdock.yml`. Only while a file of a stack names `files`. | `stack`, `files` |
| `stacks.no-dir` | hint | The stacks folder is not mounted into the container of rosdock on the host, so rosdock cannot read the files of the stacks (D-150, D-159). The tab *Stacks* shows the lines to copy into rosdock's `compose.yaml`. | `dir` |

### Sablier

Only while the integration is on (*Settings → Integrations*), see [integrations.md](integrations.md).

| Code | Level | When | Parameters |
|---|---|---|---|
| `sablier.group-empty` | warning | A route wakes a group through the middleware of Sablier, but no container with `sablier.enable=true` on the host is in it (D-148). Only if that Sablier runs on the same host. | `proxy`, `container`, `group` |
| `sablier.route-lost` | warning | A route that wakes a container is in the labels of this container, and `traefik.docker.allownonrunning=true` is missing: Traefik forgets the route while the container is stopped (D-148). | `proxy`, `route` |
| `sablier.never-woken` | hint | A container has `sablier.enable=true`, but no route wakes it and no running hours start it (D-148). Only if Sablier and Traefik run on the host, no other proxy does, and rosdock could read every middleware and file. | – |
| `sablier.label-invalid` | warning | Sablier cannot read a label of the container, such as `sablier.running-days`, and ignores it (D-159). | `labels` |

### dnsweaver

Only while the integration is on.

| Code | Level | When | Parameters |
|---|---|---|---|
| `dnsweaver.no-reader` | hint | The container has labels for dnsweaver, but no dnsweaver runs on the host (D-159). | `names` |
| `dns.missing` | warning | The DNS server answered twice in a row that a name does not exist: from the labels of dnsweaver or from a route of a reverse proxy (D-162, D-185). | `names`, `servers` |
| `dns.other-target` | warning | The DNS server answered twice in a row that such a name leads elsewhere than the target of its labels or the target address of the host (D-162, D-185). | `names`, `servers`, `answers` |
| `dns.missing-at-agent` | warning | The DNS server of the system of an agent answered twice in a row that such a name does not exist; only with the findings of the agents switched on (D-171). | `names`, `agents` |
| `dns.other-target-at-agent` | warning | The DNS server of the system of an agent answered twice in a row that such a name leads elsewhere; only with the findings of the agents switched on (D-171). | `names`, `agents`, `answers` |

### Networks and the IP plan

The ranges, purposes and the legacy network come from the settings `ip_plan.forbidden_cidrs`, `ip_plan.stack_cidr`, `ip_plan.purposes` and `ip_plan.legacy_network` (see [repository.md](repository.md)); a rule whose setting is missing stays silent. `network.empty`, `network.name` and `network.overlap` need no setting. The network of the host and Docker's own networks (`bridge`, `host`, `none`) are never checked.

| Code | Level | When | Parameters |
|---|---|---|---|
| `network.empty` | hint | No container is in the network. | – |
| `network.name` | warning | The network belongs to a stack, but its name is not `<stack>`, `<stack>_…` or `<stack>-…`. Not for hub networks and the legacy network. | `project` |
| `network.forbidden` | error | A range of the network overlaps a forbidden range. | `subnet`, `forbidden`, `suggest` (next free /24 of the stack range) |
| `network.outside-stack` | warning | A stack network lies outside the stack range and in no purpose. | `subnet`, `stack_cidr`, `suggest` |
| `network.size` | warning | A hub network, or a stack network in the stack range, is not a /24. | `subnet` |
| `network.overlap` | error | Ranges of two networks of the host overlap, IPv4 or IPv6. | `subnet` (every range of the network that overlaps), `networks` |
| `hub.pattern` | warning | The network lies in the range of a purpose with a `pattern`, but its name does not fit it. | `purpose`, `pattern` |
| `hub.not-internal` | warning | A hub network is not `internal: true`. | `purpose` |
| `hub.missing` | warning | The hub container of the purpose is not in its hub network. | `purpose`, `hub` |
| `hub.stacks` | warning | More than one stack besides the hub is in a hub network (more than two when the purpose has no hub). Reverse and egress proxies and helpers from the hub's own stack do not count. | `purpose`, `stacks` |
| `hub.number-twice` | error | Two networks of one purpose have the same number. | `number`, `purpose`, `networks` |
| `hub.number-shared` | error | One number belongs to several services. | `number`, `services` |
| `hub.service-numbers` | warning | One service has hub networks with different numbers. | `service`, `numbers` |

### The repository

gitleaks checks every file of the repository at the commit of the settings in effect, also what a commit from the remote brings, and every file before a takeover (D-132, D-161). Only `.env` files that are encrypted as a whole are not checked. No file is skipped for its name or kind. rosdock never shows the value, only file, line and rule. `gitleaks:allow` in a file and a `.gitleaksignore` do not hide anything: hide the finding with a reason instead.

| Code | Level | When | Parameters |
|---|---|---|---|
| `repo.secret` | error | A file in the repository holds something that looks like a password, a token or a key. One finding per file; the object is the path in the folder of the host, or from the top of the repository for a file outside the folders of the hosts. | `file`, `line`, `rule`, `more` (further places in the file; 20 means at least 20) |
| `repo.unchecked` | warning | A file could not be checked: it is larger than 1 MB, its name holds characters that rosdock does not take, or gitleaks fails on it, takes too long or needs too much memory. It is tried once more after five minutes, then when its content changes. The other files are checked all the same. | `file` |

A reason counts for the whole file, also for a password that gets into it later through the remote. Taking the file over again asks again.

### Thresholds of the metrics

Only with thresholds under `metrics` in `_rosdock.yml` ([repository.md](repository.md#thresholds-of-the-metrics-m1)); without them there are none (D-174). A finding comes when every value of the last `threshold_minutes` (5 by default) is above the limit, without a gap (no value for more than one and a half intervals of measuring and 10 seconds; for a container the interval is its window of 5 minutes), up to a value that is still now; one that is there already stays after a gap while the values since then are above the limit, and an unknown value, as the space of Docker after a restart of the agent or the share of a container whose memory limit was taken away, counts as a gap there; it goes when a value is below again, or when the host has sent no new known values for three intervals of measuring, at least 15 minutes. Above the error it is an error, else above the warning a warning. The finding names the limit as written and the minutes (the growth only the limit), not the value now, which changes with every delivery: the tab *Usage* of the host shows it. A finding of a container can be hidden like any other; one of the host is not hidden, change its threshold instead, in the settings of the host under *Thresholds of the metrics*.

| Code | Level | When | Parameters |
|---|---|---|---|
| `metrics.host-cpu` | warning or error, by the limit | The containers of the host together use more than `host_cpu_percent` of all its CPUs. | `limit`, `minutes` |
| `metrics.host-memory` | warning or error, by the limit | The containers of the host together use more than `containers_memory_percent_of_host` of its memory. | `limit`, `minutes` |
| `metrics.container-memory` | warning or error, by the limit | The mean of each 5 minutes of a container is above `container_memory_percent_of_limit` of its own memory limit. Not for a container without a limit. The object is the container. | `limit`, `minutes` |
| `metrics.docker-disk` | warning or error, by the limit | Images, containers, volumes and build cache together take more than `docker_disk_bytes`. | `limit`, `minutes` |
| `metrics.docker-growth` | warning or error, by the limit | The space Docker takes grew by more than `docker_disk_growth_per_day_bytes` against its value a day before (up to an hour earlier); without such a value, as on the first day of a host, none. | `limit` |

### Settings of all hosts

Contradictions between the files of the repository (D-94). They belong to no host and cannot be hidden.

| Code | Level | When | Parameters |
|---|---|---|---|
| `machine.duplicate` | error | A machine is written twice in `_rosdock.yml`; the first entry counts. | `machine`, `first`, `second` |
| `machine.vmid_duplicate` | warning | Two guests of one machine have the same VMID. | `machine`, `vmid`, `first`, `second` |
| `machine.unknown` | warning | A host names a machine that does not exist. | `agent`, `machine` |
| `site.conflict` | error | A host is listed at another site than its machine; the site of the machine counts. | `agent`, `site`, `machine`, `machine_site` |

## Applications with a login of their own

An open route to one of these images does not become "protected": rosdock cannot tell from outside whether the login is on. The finding `route.open` then suggests marking the service as *own login* with the label `rosdock.auth: app`; rosdock never sets it itself (D-86, D-121). The list is fixed in the code (`internal/server/routes/images.go`) and matches the repository of the image, without registry for Docker Hub and without tag:

Vaultwarden (`vaultwarden/server`, `ghcr.io/dani-garcia/vaultwarden`), Nextcloud (`nextcloud`, `lscr.io/linuxserver/nextcloud`, `linuxserver/nextcloud`, `nextcloud/all-in-one`), Gitea (`gitea/gitea`), Forgejo (`codeberg.org/forgejo/forgejo`), GitLab (`gitlab/gitlab-ce`, `gitlab/gitlab-ee`), Synapse (`matrixdotorg/synapse`, `ghcr.io/element-hq/synapse`), authentik (`ghcr.io/goauthentik/server`), Authelia (`authelia/authelia`, `ghcr.io/authelia/authelia`), Keycloak (`quay.io/keycloak/keycloak`), Pocket ID (`ghcr.io/pocket-id/pocket-id`), ZITADEL (`ghcr.io/zitadel/zitadel`), Kanidm (`kanidm/server`), Immich (`ghcr.io/immich-app/immich-server`), Paperless-ngx (`ghcr.io/paperless-ngx/paperless-ngx`), Home Assistant (`homeassistant/home-assistant`, `ghcr.io/home-assistant/home-assistant`), Jellyfin (`jellyfin/jellyfin`, `lscr.io/linuxserver/jellyfin`), Plex (`plexinc/pms-docker`, `lscr.io/linuxserver/plex`), Grafana (`grafana/grafana`, `grafana/grafana-oss`), Portainer (`portainer/portainer-ce`, `portainer/portainer-ee`), Nginx Proxy Manager (`jc21/nginx-proxy-manager`), Uptime Kuma (`louislam/uptime-kuma`), Pi-hole (`pihole/pihole`), AdGuard Home (`adguard/adguardhome`), Linkwarden (`ghcr.io/linkwarden/linkwarden`), Mealie (`ghcr.io/mealie-recipes/mealie`), FreshRSS (`freshrss/freshrss`), Sonarr, Radarr, Prowlarr (`lscr.io/linuxserver/…`), Firefly III (`fireflyiii/core`), Hoarder and Karakeep (`ghcr.io/hoarder-app/hoarder`, `ghcr.io/karakeep-app/karakeep`), Open WebUI (`ghcr.io/open-webui/open-webui`), n8n (`n8nio/n8n`, `docker.n8n.io/n8nio/n8n`).

A page that is public on purpose is marked with `rosdock.auth: public` and a reason in `rosdock.auth.reason`.

## Storage and limits

The server keeps the findings in its database (table `findings`, D-120) with the time they were first and last seen; a finding that stays keeps its *first seen*. *Last seen* of an unchanged finding is written at most every 15 minutes. A host has at most 5,000 findings, the worst kept. The page *Findings* lists at most 2,000 shown and 2,000 hidden findings; when more match, it says so, and the filters narrow them. Lists in parameters name at most 12 items and say how many more there are. Parameters never hold a secret: only names, addresses, ports, numbers and reasons written for people.

The API: `GET /api/findings` (all hosts, with the filters `host`, `site`, `level`, `code`; `code` takes several codes separated by commas and a group such as `socket.*`), `GET /api/hosts/{agent}/findings`, `POST /api/hosts/{agent}/findings/hide` and `/show` (see [architecture.md](architecture.md), 7.2).
