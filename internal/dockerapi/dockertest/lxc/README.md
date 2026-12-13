# Recording of a Docker daemon in an LXC

Real answers of Docker 29.10.2 (API 1.57) on Debian 13 in a Proxmox LXC (1 CPU, 1 GiB),
recorded on 2026-12-12 for the tests of prompt 6.18, 6.22 and 6.24. Package dockertest
replays them.

- The LXC has lxcfs: `/info` tells the limits of the LXC (`NCPU` 1, `MemTotal` 1 GiB),
  not those of the machine. `../lxc-nolxcfs` is the same without lxcfs.
- cgroup v2 (`CgroupVersion` 2): the memory fields of `stats-*.json` are those of v2.
- The stack is `compose.yaml`, started with `docker compose up -d`; besides it an exited
  container (`docker run --name rosdock-sample-exited alpine:3.23 sh -c "exit 3"`) and a
  volume no container uses (`docker volume create rosdock-sample-orphan`).
- Renovate keeps the images in `compose.yaml` up to date for the next recording, in a PR of
  its own (group „Testaufnahme“) that the CI checks without tests and image builds: nothing is
  built from the file, and the tests read only the recorded files. The recording itself was
  made with `nginx:1.29-alpine` and `alpine:3.23`, as its JSON files say.

Recorded with `curl --unix-socket /var/run/docker.sock http://d/v1.57/<path>` for
`version`, `info`, `containers/json?all=1`, `containers/<id>/json`,
`containers/<id>/stats?stream=false` (and `&one-shot=true`), `networks`, `volumes`,
`images/json`, `system/df` and `events` of the last 10 minutes.

Changed after the recording, nothing else:

- `info.json`: `Name` (the host name) is `lxc-sample`, `ID` is a fixed UUID.
- MAC addresses are `02:42:ac:11:00:0x`.
- The made-up secret of the stack is `@CANARY@`; dockertest puts `dockertest.Canary` in
  when it serves the files.
- The JSON is indented.
