# Stats of cgroup v1

`stats-cgroup1.json` is the example answer of `GET /containers/{id}/stats` from Docker's API
description (`api/swagger.yaml` of moby v20.10.0, operation `ContainerStats`), turned from
YAML into JSON, nothing else changed. It has the memory fields of cgroup v1
(`total_inactive_file`, `rss`, `cache` …), which current hosts with cgroup v2 no longer give.
The answers of cgroup v2 are real recordings in `internal/dockerapi/dockertest/lxc*`.

A recording from a real host with cgroup v1 replaces this file when one is at hand
(prompt 6.22 asks for real answers of both).
