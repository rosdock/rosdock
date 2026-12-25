# Integrations

German version: [integrations.de.md](integrations.de.md).

Some services are controlled by labels on your containers. rosdock reads the labels of two of them and shows what they do (D-147):

- **[Sablier](https://sablierapp.dev/)** stops containers nobody uses and starts them at the next request.
- **[dnsweaver](https://maxfield-allison.github.io/dnsweaver/)** creates DNS records for your services.

rosdock only reads labels. It does not talk to these services, needs no credentials and changes nothing about them.

## Switching off

Both are on from the start and show something only where their labels are. *Settings → Integrations* switches them off, for all hosts. The setting is in `/_rosdock.yml`:

```yaml
integrations:
  sablier: false
```

With Sablier off, a container that Sablier stopped counts as stopped, also in the findings.

### For a single host

In the settings of a host (the gear on its page), each integration has three positions: *As global* follows the setting for all hosts, *On* and *Off* hold for this host alone. An integration can so stay on for all and be off on one host, or the other way round. The setting is in the file of the host, such as `nas/_rosdock.yml`:

```yaml
integrations:
  dnsweaver: false   # off on this host only
```

What is missing there follows the setting for all hosts. *Settings → Integrations* shows how many hosts have a setting of their own. If you want an integration off everywhere, check that number too: a host set to *On* still reads its labels.

## Sablier

A container belongs to Sablier if it has the label `sablier.enable=true`, or if a route with the middleware of Sablier in front leads to it or names it. While it is stopped, rosdock shows it as *sleeping*, which is no error.

The page of the container has a box *Sablier*:

| Shown | From |
|---|---|
| Group | `sablier.group`; several with commas, `default` without the label |
| Stays awake | `sablier.running-hours` (such as `22:00-06:00`) and `sablier.running-days` (such as `Mon,Tue`). Sablier starts the container at the beginning and keeps it running until the end. The time is that of Sablier, UTC unless you set `TZ` there |
| Awake after a request | `sessionDuration` of the Traefik middleware |
| Woken through | the routes with a middleware of Sablier whose `group` or `names` hold the container |

rosdock reads the middleware of Traefik, from labels and from files. It does not read the plugins for Caddy and nginx.

### When a container does not wake up

Three findings tell you before someone stands in front of an error page ([findings.md](findings.md#sablier)):

- **Route is gone while asleep:** Traefik forgets the routes in the labels of a stopped container. With `traefik.docker.allownonrunning=true` on the container it keeps them (Traefik 3.6 or newer).
- **Sablier wakes nobody:** the group of the middleware and the group of the container do not match, often because of a typing error.
- **Container is never woken:** Sablier may stop it, but nothing starts it again.

### An example

```yaml
services:
  wiki:
    image: example/wiki
    labels:
      sablier.enable: "true"
      sablier.group: wiki
      traefik.enable: "true"
      traefik.docker.allownonrunning: "true"
      traefik.http.routers.wiki.rule: Host(`wiki.example.org`)
      traefik.http.routers.wiki.middlewares: wiki-sablier
      traefik.http.middlewares.wiki-sablier.plugin.sablier.group: wiki
      traefik.http.middlewares.wiki-sablier.plugin.sablier.sessionDuration: 30m
```

## dnsweaver

If dnsweaver runs on a host (image `maxamill/dnsweaver` or `ghcr.io/maxfield-allison/dnsweaver`), the routes of Traefik from labels are marked *DNS through dnsweaver*: it creates a DNS record for their host names. `dnsweaver.enabled=false` on a container leaves it out.

Records from the labels of dnsweaver itself are on the page of the container:

| Label | Meaning |
|---|---|
| `dnsweaver.hostname`, `dnsweaver.hostnames` | one name, or several with commas |
| `dnsweaver.records.<name>.hostname`, `.type`, `.target` | a record with its type and target |
| `dnsweaver.records.<name>.enabled=false` | this record is not created |

dnsweaver reads these labels only if `DNSWEAVER_SOURCES` contains `dnsweaver`.

**Whether the record really exists** is what the DNS check tells you, if you switch it on (below). The settings of dnsweaver are in its environment variables, and rosdock never sees their values.

### DNS check

Under *Settings → Integrations*, *Check DNS records* lets rosdock ask a DNS server about the host names of all routes it finds at your reverse proxies (Traefik, Caddy, nginx-proxy, SWAG, Cloudflare Tunnel; from labels and from files), and about every name of the labels of dnsweaver above. It needs no dnsweaver for that: a name missing in the DNS is broken just as well when you made the record by hand. Each result says where the name comes from (*through dnsweaver* or *route of Caddy*). Host names that are IP addresses need no record and are not asked about. The check is off by default, because the DNS server sees each of these names. rosdock only asks; it never changes a record.

- **Which DNS servers:** without an address of your own, rosdock asks the one of the system it runs on. Docker hands its container the DNS servers of the host, which mostly come from your router. Instead, or as well, you can enter up to five, each with a name for the page, such as *Home* and *Public*:
  - an IP address such as `192.168.1.1` or `192.168.1.1:5353` (port 53 by UDP, and by TCP when the answer is cut short),
  - DNS over TLS as `tls://dns.example.org` or `tls://9.9.9.9` (port 853 unless you name another),
  - DNS over HTTPS as `https://dns.example.org/dns-query` (that path unless you name another).

  The certificate of DNS over TLS and HTTPS is always checked. For a certificate of your own CA, name its certificates (PEM) with `ROSDOCK_NET_DNS_CHECK_CA_FILE`. DNS over HTTPS follows no redirect. *Test* asks one DNS server about a name of your choice at once, before you save. No public service is set in advance: every DNS server you enter sees every name that rosdock checks.
- **Each DNS server** can have a target of its own, which comes before the target of a name: a public DNS server often leads your names to the address of your internet connection, not to the one in your home network. Only the first DNS server makes findings by default; for the others the switch *Findings* is off, so their answers are only shown, and a name that exists only in your home network is not reported as missing by a public one. When the DNS servers give different answers, the page of the container says so (*different answers, split DNS*); that is no finding.
- **How often:** every hour by default, from every 5 minutes to every 24 hours, spread over that time; new names are asked soon. *Check now* asks again at once, at most once a minute.
- **What is compared:** the target of the label, if it has one, otherwise the target address in the settings of the host (such as that of your reverse proxy); without either, only whether there is an answer. Names of Cloudflare Tunnel lead to Cloudflare, not to your host: for them only an answer counts.
- **Results** are on the page of the container: *right*, *missing*, *leads elsewhere*, *no answer* or *not checked* (wildcards such as `*.example.org`, and types other than A, AAAA and CNAME). Only when a DNS server with findings on answers *missing* or *leads elsewhere* twice in a row is there a finding: `dns.missing` or `dns.other-target`. Until then rosdock asks again after 5 minutes, afterwards at the usual interval. A round without an answer does not take a finding back. A DNS server that does not answer ten times in a row is left alone until the next round. The results are kept in memory only.
- **Per host:** in the settings of a host, the check can follow the global switch, or be on or off for this host alone, and the host can leave out some of the DNS servers. Stopped containers are not checked: their routes lead nowhere anyway, and dnsweaver removes their records. Those that Sablier sends to sleep are, as without a record nobody wakes them. A route counts at the container whose labels describe it, a route from a file at its target on the host, otherwise at the proxy.
- **From the agents too:** with *Check from the agents too* in the same box, off by default, each agent asks the DNS server of its own host about the names of all hosts at its site, as often as set above (a host without a site counts as a site of its own; more agents per name are set on the page *Domains*, see below); *Check now* asks them too. This shows whether a name is right where your containers run, for example at a second site with a DNS server of its own. An agent only asks the DNS server that `/etc/resolv.conf` of its container names (in a Docker network of its own that is Docker's DNS, which passes the question on); rosdock never tells it another address. The results stand as *View of* and the host beside those of the DNS servers. They are only shown, unless you also switch on *Findings as the agents see it*: then a name missing at an agent twice in a row, or leading elsewhere, becomes `dns.missing-at-agent` or `dns.other-target-at-agent`. An agent asks at most 500 names per round, 4 at once, 5 seconds each. A host whose rosdock is older says so (*the agent is too old for this check*) until it is updated. In the settings of a host with an agent, *DNS check by the agent* follows this switch or is on or off for the host alone. The host that rosdock itself runs on has no agent of its own: it asks the DNS servers set above.

### All domains at a glance

The page *Domains* (below *Hosts*, a link at the top of the list of hosts) shows every name of all hosts that the DNS check asks about or would ask about: the host names of the routes, the names of the labels of dnsweaver and those entered by hand. Each name shows where it comes from, its container (or *by hand*), host and site, where it should lead, the answer of each DNS server and how many agents say "right", with the hosts of the agents where it is missing or leads elsewhere. You can filter by text, site and host, or show only names with a problem. With the check off the names are there anyway, only without answers. The same list for one host is the tab *Domains* on its page.

With the plus button (*Choose more agents …*) at a name you choose agents that check it too, such as those of another site. This shows what their DNS servers say about the name. The agents at the site of the host check it anyway. The choice stands under `dns_check.also_from` in `/_rosdock.yml`, one commit per change. If no host names a name any more, its choice stands at the bottom of the page under *Settings without a domain*: it counts again when the name comes back, and *Remove* deletes it.

## Both together

By default dnsweaver deletes the DNS record when a container stops. If Sablier puts the container to sleep, its name then leads nowhere, and nobody can wake it. Set `DNSWEAVER_CLEANUP_ON_STOP=false` for dnsweaver, or use a DNS record for the whole domain (`*.example.org`).
