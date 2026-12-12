# Recording of a Docker daemon in an LXC without lxcfs

Like `../lxc` (see its README.md), but from a second Proxmox LXC whose lxcfs is switched
off (`lxc.hook.mount:` with no value in its configuration): Docker 29.10.2 (API 1.57) on
Debian 13, cgroup v2, 1 of the machine's 4 CPUs, recorded on 2026-12-12 with the same
stack (`../lxc/compose.yaml`) and the same commands.

What is different without lxcfs:

- `info.json`: `MemTotal` is the memory of the machine (33022394368 bytes, 30.75 GiB), not
  that of the LXC. `NCPU` is still 1: Docker counts the CPUs of its cpuset.
- `stats-*.json`: `cpu_stats.online_cpus` is 4, the CPUs of the machine, and
  `system_cpu_usage` counts all of them. `memory_stats.limit` of `worker-1`, which has no
  limit of its own, is the memory of the machine; `web-1` has its own (128 MiB).

Changed after the recording, as in `../lxc`: `info.json` has the `Name` `lxc-sample-nolxcfs`
and a fixed `ID`; MAC addresses are `02:42:ac:11:00:0x`; the made-up secret is `@CANARY@`;
the JSON is indented.
