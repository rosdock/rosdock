# Metrics

German version: [metrics.de.md](metrics.de.md).

rosdock measures how much CPU, memory, network and disk your containers use, and keeps it for the last few days (stage M1, D-174). It is for a quick look: what was busy last night, which container grows, why a host was slow. **rosdock is not a replacement for Prometheus.** Long histories and alarms are what Prometheus and similar tools are for.

> **State of the work:** the values show in the host list and on the page of a host, of a container and of an agent; thresholds make findings and are set in a form or in `_rosdock.yml`.

## Where you see the values

- **Host list:** the columns *CPU by containers* and *Memory by containers* show what the containers of each host use of all its CPUs and of its memory, now and as a small line of the last 24 hours. Sort by them to see the busiest hosts first, or choose *Usage* to see only hosts above 50 or 80 %. Where a host does not report its CPUs or its memory, or has sent no new values for a while (three intervals of measuring, at least 15 minutes), it shows a dash instead of the share, and the hint says why.
- **Host:** tab *Usage*. It shows CPU, memory, reads and writes and network of the containers, the space Docker takes, and how many containers were in which state (running, unhealthy, restarting, paused, sleeping, stopped, exited with an error). Folded below: what rosdock itself uses on the host.
- **Container:** box *Usage* on the page of the container: CPU, memory with its limit, reads and writes, network and the number of processes. The line is the mean of each step, the area above it reaches the peak. A step is 5 minutes long, longer in a long range (10 minutes in 7 days), so that a chart has at most 1500 of them.
- **Agent:** the page of an agent shows its own CPU and memory, how long a round of measuring takes and how much space its buffer takes.

Choose the range at the top: 1 hour, 24 hours, 7 days or your own. The arrows go one range earlier or later. On a phone, swipe across a chart; with a mouse, drag across a part of it. While the range reaches up to now, the page fetches the new values every minute.

Where nothing was measured there is a gap, with a mark below the axis, for example while the host was not reachable or the server did not run. rosdock shows the states for ranges up to 31 days, as they are counted for every minute. A range is at most one year long; of a longer one you see the last year.

## Thresholds

A threshold turns a value that stays high into a finding, for example a container close to its memory limit. Without thresholds there are none. You set them under *Settings → Thresholds of the metrics* for all hosts, on the page of a site for its hosts, or in the settings of a host (the gear at the top right of its page) under *Thresholds of the metrics*. For each threshold you choose what the level above sets (*As for all hosts*, *As at site …*, or *Not set* where nothing is set), *Limits of its own* with a warning, an error or both, or *Off*. Saving makes a commit in `_rosdock.yml`, where you can also write them by hand:

```yaml
metrics:
  threshold_minutes: 5        # how long a value must stay above, 5 minutes by default
  thresholds:
    container_memory_percent_of_limit: { warning: 90, error: 98 }
    containers_memory_percent_of_host: { warning: 80, error: 90 }
    host_cpu_percent: { warning: 85, error: 95 }
    docker_disk_bytes: { warning: 200GB }
    docker_disk_growth_per_day_bytes: { warning: 20GB }
```

- **Container memory of its limit:** the mean of each 5 minutes, as a share of the limit of the container. A container without a limit of its own is not checked.
- **Memory and CPU by containers:** what all containers of the host use together, of its memory and of all its CPUs. As Docker does not tell the CPU of the whole host, `host_cpu_percent` is the CPU by containers too.
- **Space of Docker:** images, containers, volumes and build cache together, such as 200GB, always with the unit (GB are powers of 1000, as Docker shows them; GiB are powers of 1024).
- **Growth of a day:** how much that space grew against 24 hours before. As rosdock does not know the free space of the disk, this is the best warning before a disk fills up. It needs a value of a day before, so it starts a day after a host was added.

A finding comes only when **every** value of the last minutes is above the limit, without a gap (no value for more than one and a half intervals of measuring and 10 seconds; for a container the interval is its window of 5 minutes), so that a short peak does not count; the growth compares two values and needs no minutes. A finding that is there already stays after a gap, as when the host was offline for a moment, while the values since then are above the limit; a value not known yet, as the space of Docker in the first minutes after a restart of the agent, counts as a gap there. The finding goes when a value is below again, or when the host has sent no new known values for a while (three intervals of measuring, at least 15 minutes). The error comes before the warning. Each threshold comes from the most specific place that writes it: the host, then its site, then the file for all hosts; `{}` there turns it off. The keys in detail are in [repository.md](repository.md#thresholds-of-the-metrics-m1), the findings in [findings.md](findings.md#thresholds-of-the-metrics). Alarms that wake you at night are for Prometheus and Alertmanager, not for rosdock.

## Where the values come from

Only from the Docker API, which rosdock reads anyway. No access to `/proc` or `/sys`, no extra mounts, no `privileged`, no programs on the host.

Once per interval (every 60 seconds by default) the agent asks Docker for the counters of every running container (`stats`, once, not as a stream). From two rounds it works out what happened in between, so a value is the mean over the whole minute, not a snapshot of one second.

### What is measured

| For | Value | How |
|---|---|---|
| Container | CPU | in thousandths of one CPU: 1500 means one and a half CPUs busy |
| Container | Memory, with its limit | without the page cache, the same number as `docker stats`; a container without a limit of its own shows none |
| Container | Network received and sent | over all its networks, per second |
| Container | Disk read and written | per second, summed as `docker stats` does |
| Container | Processes | the most seen |
| Host | CPU by containers | the sum of the containers, as a share of all CPUs |
| Host | Memory by containers | the sum of the containers, as a share of the host's memory |
| Host | Network and disk by containers | the sums of the containers |
| Host | Space Docker takes | images, containers, volumes, build cache, from Docker's `system/df` |
| Agent | Its own CPU and memory, how long a round took, the size of its buffer | from its own process |
| Host | How many containers are in each state: running, unhealthy, restarting, paused, sleeping (Sablier starts them on demand), stopped, exited with an error | counted by the server every minute from what the host last reported; while the host cannot be reached it stays a gap |

The values of a container are kept as the **mean and maximum of each 5 minutes**; the host's values are kept every minute.

### What is not measured

The Docker API does not tell these, so rosdock does not show them and does not guess them:

- **The CPU of the whole host.** Docker only tells the CPU time of the containers. What else runs on the host (the system, a backup, a VM) is not in it. That is why the label always says *CPU by containers*.
- Free memory, swap and load of the host.
- **Free disk space.** rosdock cannot warn before a disk is full. The growth of the space Docker takes is the best hint it has.
- Network per interface of the host, temperatures, time since the last reboot.

For these, run a tool such as [node_exporter](https://github.com/prometheus/node_exporter) next to rosdock. rosdock does not ask such tools itself.

## When the server cannot be reached

The agent keeps measuring and keeps the values on its disk, in `metrics/` of its data folder. When the server answers again, it sends the newest values at once, so that the charts are current again, and the backlog throttled behind them, oldest first, about 1 MiB at a time: with few hosts every two seconds, when many hosts send their backlog at once less often, at least once a minute each. What the server has already it passes over; values older than its retention it does not keep. Gaps stay gaps in the charts: rosdock never draws a line over a time it does not know.

- **How long:** as long as the server says (`ROSDOCK_CORE_METRICS_BUFFER_HOURS`, 24 hours by default, at most the retention). The agent remembers the last value and uses it after a restart, even before it reaches the server.
- **How much:** at most **64 MiB**, a fixed bound that protects the disk of the host. When it is full, the oldest values go first.

How far 64 MiB go:

| Containers on the host | Buffer per day | 64 MiB last |
|---|---|---|
| 30 | about 3.4 MiB | about 19 days |
| 100 | about 10 MiB | about 6 days |
| 400 | about 38 MiB | about 1.7 days |

So with the default of 24 hours the bound only matters on hosts with several hundred containers.

## Space on the server

The server keeps the values for `ROSDOCK_CORE_METRICS_RETENTION_DAYS` days (7 by default), in its database, one table per day for the hosts and one for the containers (`metrics_host_YYYYMMDD`, `metrics_container_YYYYMMDD`, days in UTC). Every hour it drops the days past the retention as whole tables; that is quick, however much they hold. It measures its own host like an agent, without a buffer. An estimate for **1000 agents with 30 containers each** (the load test will measure it and correct this):

| | Rows | Space |
|---|---|---|
| Host values, one row a minute | 1.44 million a day | about 190 MB a day |
| Container values, one row per 5 minutes | 8.6 million a day | about 860 MB a day |
| Together, 7 days | | **about 7 GB** |

That is about 17 host rows and 100 container rows a second, written in batches.
