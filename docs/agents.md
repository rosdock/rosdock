# Agents

*Deutsch: [agents.de.md](agents.de.md)*

An agent runs on every Docker host that rosdock manages. It opens every connection itself, over HTTPS to the server; it needs no open port. It has the full Docker socket and is therefore root on its host (threat model R-1). Each agent has its own key, which it creates at its first start; the server knows it only by that key.

## Before the first agent

- **Addresses of the server.** The agents reach the server under the addresses in `ROSDOCK_AGENT_SERVER_URLS` of the server, the preferred one first; without it, under `ROSDOCK_HTTP_UI_URL`. The reverse proxy forwards `/agent/v1/` like the UI. For addresses that should serve only agents (a VPN name, a LAN address), point them to the agent port `ROSDOCK_HTTP_AGENT_PORT`, which serves nothing but `/agent/v1/`.
- **Certificates.** A certificate of a public CA works without anything else. For a private CA, give its certificates to the agent in `ROSDOCK_AGENT_SERVER_CA_FILE`. `ROSDOCK_AGENT_INSECURE_TLS_ENABLED` and `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED` exist for tests; the agent warns every hour while they are set. No protection depends on TLS: every message is signed and encrypted with the keys of both sides (architecture 5).
- **The server's fingerprint.** The page *Agents* shows the fingerprint of the server key. It is part of every invite; an agent accepts only a server whose key matches it and logs the fingerprint at start.

All variables are described in [configuration.md](configuration.md).

## Creating an agent in the UI

1. On the page *Agents*, choose *Create agent*: a name (a lowercase DNS name such as `nas.example.org`; it cannot be changed later), optionally a site, and the server addresses for this agent.
2. rosdock shows the invite: the token (shown only now, valid once, for 15 minutes), the fingerprint of the server key, and a shell block for the new host. The shell block writes `/opt/rosdock/compose.yaml` and `/opt/rosdock/secrets/invite-token` and starts the agent, which keeps its key in `/opt/rosdock/data`. `/opt/rosdock` is rosdock's own folder, outside the stacks directory `/opt/docker` (architecture D-19, D-91).
3. Paste the shell block into a root shell on the new host. The agent creates its key, checks the server's key against the fingerprint, and enrolls. The page of the agent shows it as *connected*, with its key ID.
4. Delete `secrets/invite-token` and the line `ROSDOCK_AGENT_INVITE_TOKEN_FILE` from `compose.yaml`, then run `docker compose up -d`. The agent warns at every start while the variable is set.

The shell block contains the token, so the token ends up in the shell history of the host. It is worthless once the agent has enrolled or the 15 minutes have passed. An invite that was not used can be replaced by a new one on the page of the agent; the old one becomes invalid.

## On the server's command line

```sh
docker exec rosdock-server rosdock-server agent invite nas.example.org --site home
```

The command asks the running server through its admin socket, with the same checks and the same audit entry as the UI (actor `rosdock-cli`). It prints the invite and the shell block. Options: `--server-urls https://a,https://b` (other addresses than the server's list), `--replace` (see below), `--token-only` (print only the token, for scripts).

## With Ansible

[`examples/ansible/agent.yml`](../examples/ansible/agent.yml) installs and enrolls agents through the machine API. It needs a machine token with the rights `agent:read` and `agent:invite`:

1. On the page *API tokens*, create a token (in mode `password` this needs a reconfirmation). Limit its scope to the sites or name patterns of the hosts; to put new agents into a site, the scope must name that site. If possible, also limit its address ranges to the Ansible controller. A token expires after 90 days unless chosen otherwise; for a playbook that runs for years it may never expire (architecture D-113): then limit its address ranges and revoke it when it is no longer needed.
2. Run the playbook with the token in the environment. The token never appears in the output (`no_log`).

   ```sh
   export ROSDOCK_API_TOKEN='rdt1.…'
   ansible-playbook -i inventory.ini agent.yml -e rosdock_url=https://rosdock.example.com
   ```

The playbook is idempotent. For each host it looks up the agent; a new agent, or one that never enrolled, gets an invite, its Compose files under `/opt/rosdock` and its token. Once the agent is enrolled, the playbook deletes the token and starts the agent without it. An enrolled agent with its key in `/opt/rosdock/data` is only started. If the agent is revoked, or its key is missing (a reinstalled host), the playbook stops with a message; see *Replacing*. The comments at the top of the playbook list its settings.

## Machine API

Every request needs `Authorization: Bearer <token>`. Without a valid token, every path under `/api/v1/` answers with the same `401`. Agents outside the token's scope are answered like missing ones. Every request is in the audit log; each token may make 60 requests a minute (30 at once).

| Request | Right | Answer |
|---|---|---|
| `GET /api/v1/agents` | `agent:read` | all agents in scope, those not reachable first; `?status=` filters by `never`, `connected`, `delayed`, `unreachable`, `docker_missing`, `revoked` or `muted` |
| `GET /api/v1/agents/<name>` | `agent:read` | `200` with the agent, `404` |
| `POST /api/v1/agents/<name>/invite` | `agent:invite` | `201` with `invite_token`, `expires`, `server_urls`, `server_fingerprint`; `409` if the agent is enrolled (`agent.exists`) or revoked (`agent.revoked`); optional body `{"site": "…", "server_urls": ["…"]}`; a site the agent does not have yet needs a token whose scope names it (or all agents), otherwise `403` |
| `POST /api/v1/agents/<name>/replace` | `agent:replace` | `201` as above; the old key is invalid at once; `404` if the agent does not exist |
| `GET /api/v1/health/agents` | `agent:read` | the number of agents in scope per state, for monitoring |

## Reachability

| State | Meaning |
|---|---|
| never connected | created, but the invite was not used yet |
| connected | contact within `ROSDOCK_AGENT_STALE_AFTER_SECONDS` (120 by default) |
| delayed | no contact for longer than that |
| not reachable | no contact for longer than `ROSDOCK_AGENT_DEAD_AFTER_SECONDS` (300 by default): red, at the top of the list and counted in the navigation |
| Docker missing | connected, but the Docker socket on the host does not answer |
| revoked | its key is invalid; it needs a replacement |

After a start of the server, no agent turns red within `ROSDOCK_AGENT_DEAD_AFTER_SECONDS`. To maintain a host without warnings, mute its agent on its page until a time; it then stays grey and is not counted. The mute is a commit in `<agent>/_rosdock.yml` ([repository.md](repository.md)). If the clock of a host is off by more than 5 minutes, the server refuses its messages and the page of the agent says so; set up NTP on the host.

## Replacing and revoking

- **Revoke** (page of the agent, with reconfirmation in mode `password`): the key is invalid at once and an open connection ends. A revoked agent connects again only through a replacement.
- **Replace** (page of the agent with reconfirmation in mode `password`, `--replace` on the command line, or the API with `agent:replace`): the old key is revoked and a new invite is created for the same name. Start the agent on the host with an **empty data folder**, because the old one holds the old key:

  ```sh
  cd /opt/rosdock && docker compose down && rm -rf data
  ```

  then write the new token and start it as for a new agent. With Ansible: `-e rosdock_agent_replace=true` and a token that also has `agent:replace`; the playbook deletes the data folder itself.

An agent whose data folder is lost always needs a replacement. Every replacement and revocation is a commit to `_agents/<agent>.pub` and an entry in the audit log.

## The server's own host

The server's host needs no agent. The server reads it itself, with the code of the agent and without network, under the name `ROSDOCK_CORE_HOST_NAME`; no agent can take that name. Mount the Docker socket into the server, as in [examples/server](../examples/server/compose.yaml); with another path, set `ROSDOCK_DOCKER_HOST_URL`. Through the socket the server is root on its host, like every agent on its own.

The host has no key and no invite, so it cannot be revoked, replaced or muted, and the list of agents does not show it. Values are hidden by the same `redact_patterns` as on an agent (`<host>/_rosdock.yml`), and revealing one is a job like on an agent, with an entry in the audit log. Without the socket the server starts anyway and logs once that it cannot read Docker.

## The stacks of a host

The tab *Stacks* of a host lists its Compose stacks and compares their files with rosdock's repository. For the files, rosdock needs to see the folder that holds your stacks, one folder for each: `/opt/docker/<stack>/compose.yaml`. The Compose file of the invite and the [examples](../examples) mount `/opt/docker` writable, so that rosdock can also deploy there. If rosdock was installed before, add the line under `volumes` in its `compose.yaml` on the host, or take `:ro` off its end, and run `docker compose up -d`:

```yaml
      - /opt/docker:/opt/docker
```

With `:ro` at the end rosdock still shows and compares the files and takes stacks over, but it does not deploy on that host; the page of the host says so. Mounted writable, the agent, and the server for its own host, can change every file in that folder; through the Docker socket both can do far more on the host already.

Is your folder somewhere else? Change both parts of the line and set `ROSDOCK_DOCKER_STACKS_DIR` to the same path. Keep rosdock's own folder `/opt/rosdock` outside of it: its data folder holds the key.

rosdock reads the folder after its start, every hour and shortly after containers change; *Read again* does it at once. It sends only names, sizes and checksums. It never opens `.env`, private keys, files under `env_file` and `secrets` of a Compose file and other files that hold passwords by their name, and it leaves out folders that a container mounts, databases, logs and symlinks (architecture D-150, D-151). An agent that is too old for this says so on the page; update it.

## A new stack

*New stack* on the tab *Stacks* of a host starts a stack that the host does not have yet. First you give it a name, with the rules of a Compose project: lowercase letters, digits, `-` and `_`, starting with a letter or a digit. While you type, rosdock says whether the host has a stack of that name already, in the repository or as a folder with a Compose file. Then you choose what it starts with:

- **A simple Compose file**: one service with an image, to change to what the stack needs.
- **A template**: a folder under `_templates/` in the repository, such as `_templates/web/compose.yaml`, with all its files. rosdock ships no templates; you put them into the repository yourself.
- **A copy of a stack**: the files of a stack in the repository, from this host or another. Its `.env` and files with passwords stay behind; the values its Compose files need are asked for again, and files with passwords, such as one under `env_file`, you make anew in the editor. If rosdock moved a password of a configuration file of the source into its `.env`, the copy reads it there too: its value is asked for with the others when you save, and the name goes into the file of the host for the new stack. This holds for a file that keeps its name and folder; renamed, it no longer reads the value.
- **An entry of the archive**: a removed stack comes back with its files and its `.env`; you restore it on the page of the entry (see [The archive](#the-archive)).

If the host has an IP plan (see [IP plan, graph and colours](repository.md#ip-plan-graph-and-colours-a42)), *Plan the networks* below the source plans the networks of the stack, as the planner of the IP plan does: the stack gets a network of its own with the next free range of the stack range, and the service you choose joins the networks of the purposes you tick, such as that of the reverse proxy; Traefik then learns the network to reach it through. A copy always gets free subnets for those the host uses already, also without the box. The editor shows what changed and what to check. The reverse proxy and other hubs join the new networks only by a command on the host: the page of the stack shows the commands once after saving, so copy them then.

If the host has a Traefik proxy, *Reach it through Traefik* writes the labels for it into the Compose file: you give the address, such as `app.example.org`, the port on which the service listens in its container and the login service. The entry points, the certificate and the login middleware come from what most routes of the proxy use, so the new route looks like the others. Only the login middleware is taken over: if your other routes have more in front of it, such as an IP allow list, add those in the editor. Without a login, tick *Without a login, public on purpose* and give a reason: rosdock writes it into the labels `rosdock.auth: public` and `rosdock.auth.reason`, so the route does not count as open. When no route of the proxy has a login service rosdock knows, only that box is offered. Traefik must share a network with the service, or the editor warns (not when Traefik runs in the network of the host): tick the network of the reverse proxy under *Plan the networks* when the host has an IP plan, or add one in the editor. When the route gets its certificate from Let's Encrypt, the editor also warns of an address that gets none, such as an IP address or a name of the home network like `app.lan`. For Caddy and nginx-proxy rosdock writes no labels yet; add them in the editor. The DNS check looks at the new address once the stack runs.

The files then open in the editor. Until you save, they are only on that page: leaving it or loading it again loses them. *Another name* gives the stack a different name without losing them, such as when the host has the name meanwhile. *Save* checks the files on the host with `docker compose`, checks them for passwords with gitleaks like the editor of a stack, and creates the stack in the repository in one commit. If the Compose files read a variable without a default, the page asks for its value; it goes into the `.env` of the stack, encrypted, with the same rules as when restoring from the archive. Nothing starts: the page of the stack follows and says so. *Save and deploy* opens the dialog *Deploy* there as well.

## Deploying a stack

A stack that is in rosdock's repository has the button *Deploy* on its page. rosdock then writes the files of the stack from the repository into its folder on the host and starts it with Docker Compose (`pull`, `build`, `up -d`). Files it did not write itself it never touches; a file it wrote earlier that the repository no longer has, it removes.

Before anything changes, the host checks the files with `docker compose config`. The dialog shows what it found:

- **What Compose says.** If Compose refuses the files, the dialog shows its message and there is nothing to deploy; fix the file in the repository.
- **Access to the host.** Services that get more than an ordinary container are listed: `privileged`, extra Linux rights, devices of the host, folders and files of the host outside the folder of the stack, the network or processes of the host, switched-off protection, and volumes that do not belong to the stack. What is new since the last deploy of the stack on this host is marked *new*; *Deploy now* then confirms it, and if you last entered your password a while ago, rosdock asks for it once more. A bind of the stacks directory or of a folder above it, and one of the Docker socket, is named for what it gives: access to every stack, or to the whole host. If the stack was deployed otherwise between the check and the click and now gains access, the dialog checks again and shows what is new before it deploys. The first deploy by rosdock counts everything as new.
- **Stopped services.** A service that someone stopped (by hand, by Sablier or by a backup script) stays stopped, unless you tick *Start stopped services too*. If the whole stack is stopped, rosdock without the box only writes the files and pulls the images.
- **Leftover containers.** If a service still has a container on the host but is no longer in the Compose files (say you renamed or deleted it), the dialog names it. With *Remove leftover containers* the deploy stops and removes these containers (`docker compose up --remove-orphans`); their volumes stay. Docker Compose also removes finished containers of `docker compose run` then. Without the box they keep running as they are. If the deploy starts nothing, as every service stays stopped, these containers stay as well; the dialog says so.

*Deploy now* opens the page of the job. It shows whether the job waits, runs or is done, and the log of Docker Compose as it comes. At the end it says how many files were written and removed, and which services restarted because a file they mount changed: rosdock restarts such a service itself, as `docker compose up -d` would leave it running with the old content of the file. If something went wrong, it says what and where to change it.

A file that changed on the host since rosdock wrote it is not overwritten: the deploy stops before it writes anything, and the page of the job lists the files. If rosdock last read the files of the host before the deploy stopped, the page lets the host read them again first. For each file there is a choice:

- **Take the host's version** puts what the host has into the repository, as on the page of the stack. Files that rosdock does not read, such as a `.env` it may not take, cannot be taken; overwrite them, or change them back by hand on the host.
- **Show the difference** shows, line by line, what the host has and what the repository has. Lines with a value of your `.env` (of 6 characters or more, of 3 for a value rosdock moved there), and lines in which gitleaks finds a password or a key, are hidden on both sides; the `.env` and files into which rosdock fills moved secrets are never shown.
- **Overwrite and deploy** deploys the latest state of the repository again and replaces the files not taken with it. What was changed on the host in them is lost. rosdock overwrites a file only as you last saw its difference, or, if you did not look, as it was when the deploy stopped: if it changes again in between, the deploy stops once more. If the repository got a new commit since you compared, the dialog says so.

Once every file is taken, or matches the repository again, *Deploy again now* starts the deploy as usual. The audit log names the files a deploy overwrote.

On a host whose stacks directory is mounted with `:ro`, and on an agent that is too old, *Deploy* is not offered; the pages of the host and of the stack say what to change.

## Removing a stack

The page of a stack has the button *Remove*. The dialog first shows what goes from the host:

- **Containers and networks.** The containers of the stack are stopped and removed with `docker compose down`, together with its networks and with containers of services that are no longer in its Compose file.
- **Files.** rosdock then deletes the files it wrote into the folder of the stack. Files changed on the host since, and everything else in the folder, such as a data folder `./data`, stay. The folder goes only when nothing is left in it.
- **Volumes** stay, unless you tick *Delete the volumes too*. The dialog lists the volumes Docker Compose made for the stack, with their size; volumes marked `external` are never deleted. A second box, *I know that these data are gone*, confirms that the data are lost for good. If no container of the stack is left, not even a stopped one, and rosdock never deployed it there, rosdock cannot tell whose volumes carry its name. Then the dialog does not offer the box, and the volumes stay.

In the repository there are two ways:

- **Move into the archive** (the default): the files of the stack move to `_archive/<host>/<stack>/`, with the date appended if the archive has that name already. The `.env` stays encrypted.
- **Delete for good:** the files are deleted from the repository. Only the history of Git still has them.

A stack that is only on the host, not in the repository, can only be removed from the host. To confirm, type the name of the stack; if you entered your password a while ago, rosdock asks for it again. The page of the job then shows what you chose and what the host did. If the host could not remove the stack, nothing changes in the repository. If the host removed it but rosdock could not save that in the repository, removing it once more makes up for the commit.

After a remove, rosdock forgets the last deploy of the stack: a new stack of the same name asks for all of its access again.

## The archive

The page *Archive* (from the page of the repository, or from the stacks of a host) lists the archived stacks with host, date and who removed them. An entry removed with its volumes is marked *archived without data*. On the page of an entry its files can be read; a file with passwords is listed, never shown. *Edit files* opens the editor of the entry, for notes in a `README.md` or for changes before it goes back to a host. Like the editor of a stack it saves everything as one commit, names changes someone else saved meanwhile, and lets nothing through in which gitleaks finds a password. Unlike there, no host checks the files, as the stack runs nowhere, and a finding cannot be saved with a reason: the password has to go from the file. If a value of the `.env` of the entry would then stand readable in a file more often than before, rosdock saves nothing. Files deleted in the archive can be restored there, unless gitleaks finds something in them that looks like a password. The page of the entry then names when it was last changed. *Delete for good* deletes an entry from the repository, after you typed its name; if you entered your password a while ago, rosdock asks for it again first. Only the history of Git still has it then.

*Restore* brings an entry back as a stack: on the host it was on or another, under its name or another; rosdock offers the name without a date at its end, as removing appends one when the archive has the name already. The files move back out of the archive in one commit, the `.env` with them, still encrypted, and what rosdock kept for the files of the stack (passwords moved into the `.env`, findings hidden with a reason) goes into the file of the host under the new name. If the Compose files read a variable that the `.env` does not set, the dialog asks for its value; it goes into the `.env`, encrypted, and must be plain letters, digits and signs, without spaces, umlauts, quotes, `` ` ``, `$`, `\` or `#`. First the host checks the files with `docker compose`; if it finds an error, nothing is restored, and you fix the files with *Edit files*. Nothing starts: the page of the stack follows, and *Deploy* there starts it. For an entry *archived without data* the volumes were deleted, so what they held is gone; data folders in the folder of the stack, such as `./data`, stayed on the old host. On another host the stack starts without what it left on the old one.

## In an LXC

An agent runs in an LXC (Proxmox) like on any other host; for Docker, the LXC needs the feature *nesting*. rosdock shows the CPUs and the memory of a host as Docker reports them. In an LXC, the memory depends on lxcfs, which Proxmox uses by default:

| | with lxcfs | without lxcfs |
|---|---|---|
| CPUs | those of the LXC | those of the LXC |
| Memory | that of the LXC | that of the whole machine |

Docker counts the CPUs the LXC may use (its *cores* in Proxmox), so this number is right either way. The memory Docker reads from `/proc/meminfo`, which only lxcfs limits to the LXC. rosdock does not correct the value, because the Docker API does not reliably tell whether it runs in an LXC. `grep -c lxcfs /proc/mounts` in the LXC tells whether it uses lxcfs (0: it does not). The tests of rosdock replay real answers of Docker from both kinds of LXC (`internal/dockerapi/dockertest`).
