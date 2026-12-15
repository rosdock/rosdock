# Recording of a Docker daemon in an LXC, with a reverse proxy

Real answers of Docker 29.10.2 (API 1.57) on Debian 13 in the same Proxmox LXC as `../lxc`
(1 CPU, 1 GiB, lxcfs, cgroup v2), recorded on 2026-12-15 for the routes of prompt 6.15 and
the internet access in the graph (A4.3.1). Package dockertest replays them as `Proxy`; the
end-to-end tests and the screenshots of the UI use this recording (`web/e2e/docker-replay.mjs`).

- The stack is `compose.yaml`: the stack of `../lxc` with newer images (nginx 1.31, alpine
  3.25) and a Traefik v3.8.2 in front of web, with the Docker provider and the ports 80 and
  443 on all addresses. Three routes from labels: `web.example.org` and the dashboard
  `traefik.example.org` with basic auth, `status.example.org` open. Traefik answered 401,
  401 and 200 for them when the recording was made.
- The exited container (`alpine:3.23`) and the unused volume are those of `../lxc`, from
  2026-12-12.
- The ten minutes of events hold the update of the stack: pulls, the old containers stopped
  and removed, the new ones created and started, and the health checks of web.

Recorded with the same requests as `../lxc` (its README), for every container
(`docker ps -a`) and the stats of the running ones.

Changed after the recording, nothing else:

- `info.json`: `Name` (the host name) is `lxc-sample`, `ID` is a fixed UUID.
- MAC addresses are `02:42:ac:11:00:0x`.
- The made-up secret of the stack is `@CANARY@`; dockertest puts `dockertest.Canary` in
  when it serves the files.
- The JSON is indented.
