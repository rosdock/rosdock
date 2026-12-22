# Export

German version: [export.de.md](export.de.md).

rosdock exports what it knows about your hosts as a picture or as data (stage A5, D-140). Use it to put the network map into your own notes, to show your setup to someone who helps you, or to ask a question in a forum without telling the world the names of your servers.

## Where to start

- **Network map of a host:** the button *Export* above the map exports this host, or all hosts.
- **Host list:** tick the hosts you want, then the button with the arrow (*Export*). With nothing ticked it exports all hosts. Here it starts with *Table (CSV)*: one line per host with what the list shows.
- **Findings:** the button *Export* on the page *Findings* saves the findings as a report or a table, see [below](#the-findings-as-a-report-or-a-table).

## The choices

| Choice | What it means |
|---|---|
| Format | *SVG* (a picture that stays sharp at any size), *PNG* (a picture at double resolution), *JSON* (the data, for scripts and for questions where a picture is not enough) or, on the host list, *Table (CSV)*: one line per host with its name, state, kind (server or agent), site, machine, how it runs there (physical, VM or LXC with its VMID), containers running and in all, open routes, errors and warnings among the findings, containers with an update or a newer version, and the time of its data. For Excel or LibreOffice; no cell can start a formula |
| Scope | this host, the ticked hosts, or all hosts |
| Pictures | for several hosts in SVG or PNG: *one picture* with the hosts one below the other, each with its name as a heading, or *one picture per host*, saved together in one ZIP file |
| Anonymise | chosen at first. Replaces names, domains, paths, addresses and free values (below) |
| Show stack names | only when anonymising, chosen at first. Keeps the real names of the stacks, which makes an export much easier to read. Untick it if your stacks are named after customers, people or domains |

The file is named after the server and the day, for example `myserver-web1-2026-12-18.svg` or `myserver-hosts-2026-12-18.zip`. An anonymised file is named only `rosdock-…-anon`, without the name of the server.

Every export is written into the audit log with its scope, format, whether it was anonymised and whether the stack names were shown.

## The findings as a report or a table

*Export* on the page *Findings* saves what the page shows at that moment: set the filters first if you want only one host, one site or one kind of finding. The dialog says which filters apply.

| Format | Good for |
|---|---|
| *Report (Markdown)* | reading, notes, forums, tickets and AI chats. Sorted by host; each finding with what it is about, what it means and what to do |
| *Table (CSV)* | sorting and ticking off in Excel or LibreOffice, one line per finding |

Hidden findings are left out unless you tick them. *Anonymise* and *Show stack names* work as for the other exports. The file is named for example `myserver-findings-2026-12-19.md`, anonymised `rosdock-findings-2026-12-19-anon.md`.

Want a PDF? Open the report in a program that shows Markdown and print it into a PDF. For scripts there is *JSON* on the host list: the findings are in it, too.

## What is never in an export

- No secrets: no environment variables, no commands, no tokens, no passwords, no keys. Values rosdock hides on the host page are not in the data at all.
- Nothing from the internet: the SVG contains its font and no script and no link to anything else. A PNG holds only the picture, no text fields.

## Anonymising

The server replaces the values before they leave it, so with *Anonymise* no real name even reaches your browser, apart from the stack names if you keep them and public images (below). It works by allow-list: what rosdock does not know to be harmless is replaced or left out.

| Real value | In the export |
|---|---|
| hosts, sites | `host-3`, `site-1` |
| stacks | `stack-2`, or the real name with *Show stack names* |
| containers, services, volumes, networks | `container-7`, `service-4`, `volume-1`, `network-5`; Docker's own networks `bridge`, `host` and `none` stay |
| domains | `svc-2.zone-1.example`: each zone (the last two parts) gets one name, so names in the same zone stay in the same zone; `*.` and `localhost` stay |
| paths | `/path-6`; `/` and the socket of Docker or Podman stay |
| images | public images (Docker Hub, `ghcr.io`, `quay.io` and the other public registries rosdock knows) stay as they are; others become `registry-1.example/image-2:tag-1`. A tag stays if it is a version or a channel such as `latest`, perhaps with known words after it (`1.27-alpine`, `2025.12.0-rc1`); any other word after a version could be a name, so `1.4-customer` is replaced |
| labels | the names of labels keep their known words (`com.docker.compose.project`, `traefik.http.routers.….rule`); values are replaced unless they are a number, a duration (`30m`), a state or a known word such as `true`, `websecure` or `letsencrypt`. Labels of Sablier stay readable the same way: `sablier.group` gets the same pseudonym in the label of the container and in the middleware |
| rules of a proxy | `Host(…)`, `PathPrefix(…)` and `ClientIP(…)` are rewritten with the replaced domains, paths and addresses |
| findings | their code and level stay, names in them are replaced, and so is the name of a machine (`machine-1`); free text such as the reason for hiding a finding is left out |
| machine of a host | its name becomes `machine-1`, its kind (VM, LXC, physical) stays, its VMID is left out |
| DNS check | in its findings the DNS servers become `dns-server-1`, the answers are replaced like addresses and host names |
| colours of networks | a colour you chose stays; a colour from the palette is computed from the pseudonyms, as the real names would give the same colour in every export |
| IDs, first and last seen, build dates of images | left out |
| tasks | left out: titles and texts are free text |

Each export numbers the pseudonyms in a new random order, so `host-1` in one export is not `host-1` in the next, and two exports cannot be joined through their names or addresses. Their shape stays, though (below): who knows the setup well can still tell two exports of it apart from others. The lists in an anonymised export are sorted by the pseudonyms, so their order tells nothing about the real names.

### IP addresses

Each network moves to a random network of the same size and the same kind; an address keeps its place in its network, so `.1` stays `.1` and two containers in the same network stay in the same network.

| Kind | Moves to |
|---|---|
| private (`10/8`, `172.16/12`, `192.168/16`) | a network in the same block |
| Tailscale (`100.64/10`, `fd7a:115c:a1e0::/48`) | a network in the same range |
| unique local IPv6 (`fc00::/7`) | a network in `fd00::/8` |
| public IPv4 | the documentation networks `192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`; after those three, and for public ranges wider than `/24`, the test range `198.18.0.0/15` |
| public IPv6 | the documentation range `2001:db8::/32` |
| unspecified, loopback, link-local, multicast, `0.0.0.0/0` | stay as they are: they name nobody's network |

So whether a port or a route can be reached from the internet, the VPN, the local network or only the host is the same before and after anonymising. A test checks this for every export.

### What anonymising cannot hide

- **The shape stays.** How many hosts, stacks, containers and networks there are, which container is in which network, the ports and the sizes of the networks are in the export: that is what a picture of the network is for.
- **Public images stay.** An image such as `ghcr.io/someone/app` names its owner. If that is you, it says who runs this setup.
- **Stack names** stay with *Show stack names*.

Look at an export before you share it.

## The JSON format

The data set has the format `rosdock-export/2`, described in [export.schema.json](export.schema.json) (JSON Schema 2020-12). Times are in UTC (ISO 8601). A test checks every export it makes against the schema.

At the top: `format`, `anonymized`, `stack_names`, `instance` (the server, `rosdock` when anonymised), `created`, `scope`, the settings of the network map (`graph`), the purposes of the hub networks (`purposes`), and `hosts`. Each host has its `name`, `site`, the time of its state (`collected`), what the host list shows besides (the state of the connection `reach`, `muted`, `own` for the server's own host, its `machine` with kind and VMID, the number of containers with `updates`), its access to the internet, its `networks`, `containers`, `volumes`, `images`, reverse `proxies`, `routes` and `findings`. An export of all hosts also has `findings` at the top if there are findings about the settings, which belong to no single host. An export with real names has `tasks` at the top: with scope *all* every task, otherwise those linked to an exported host, each with its fields, text and stamps ([tasks.md](tasks.md)). A host whose agent has sent no state yet has only its name and site.
