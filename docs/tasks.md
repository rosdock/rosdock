# Tasks

German version: [tasks.de.md](tasks.de.md).

A short list of what is still to do in the homelab: maintenance, a planned update, a fault that can wait. rosdock keeps it in its Git repository, one file per task (D-105, D-160). Every change in the UI is a commit with the name of the person signed in, so the history of each task is in Git, and a task can also be edited in an editor or on the Git remote.

## In the UI

- **Tasks** in the navigation (on phones under *More*): all tasks as cards, with a tab for each tag and filters for status, priority, due date, site and host, sorted by importance, due date or age. Overdue tasks come first. Each card has the buttons *Mark done* (or *Open again*) and *Open* (D-173).
- **Open tasks** on the start page: the five most important ones. The host list shows no tasks; the page of a host links to its own. Without sites the start page is usually the host list; while a task is open it stays, with the tasks and a card of the hosts.
- **Hosts, stacks and containers** show how many open tasks are linked to them and have a button *Add task* that links the new task to them.
- **Findings** have a button *Add task*: the task starts with the title of the finding and links to the finding and its object. If an open task for the finding exists, the finding links to it instead.
- **The search** (Ctrl+K) finds tasks by title and tag.

Each card shows how many of its steps are done and when it was created, and for its links what runs there now: for a host whether it is reachable, how many containers run and its findings and updates; for a stack how many of its containers run and how many updates it has; for a container its state. As many cards stand side by side as fit, one on phones.

The page of a task shows its text on the left and a box *Details* on the right, with status, priority, due date, repeat, tags and who created it and when, and below it the links with the same live information as the list. On phones the details come first.

When writing a task, the text has small buttons for **bold**, a checklist (steps to check off), a bullet list and a link; they work on the selected text. *Preview* shows the text as the page of the task will, *Write* goes back to the Markdown. Tags are suggested in a list below the field from the other tasks and from a few common ones (Wartung, Bug, Update, Idee): typing filters the list, so `war` finds *Wartung*, the arrow keys and Enter or a click pick one, and any other word can be typed as well; a comma or a space ends a tag. A new link suggests the stacks, containers, networks or volumes of the chosen host, but any name can be typed, for example for a stack that does not exist yet.

A task has a title, a priority (low, normal, high), tags, an optional due date, an optional repeat, links and a text. From the day after its due date a task counts as overdue; the day is counted in the time zone of the server (`TZ`, UTC without it).

### Text and steps

The text is Markdown: **bold**, *italic*, lists, tables, code, links. Lines like `- [ ] Check the backups` are steps with a check box. Clicking a box changes only that line in the file, as one commit.

For safety the text is never turned into HTML: HTML in it shows as text, links work only with `http`, `https` and `mailto`, and images show only their description. Do not write passwords into tasks: they are readable to everyone who can read the repository.

### Repeat

A task with a due date can repeat every week, month or year. When you mark it done in the UI, rosdock adds the next task in the same commit: the same title, links and text, every step unchecked, and the due date moved on until it lies after today. A task due on the 31st moves to the last day of a shorter month. The done task keeps no repeat, so it is not repeated twice.

If a repeating task is marked done in an editor or on the remote, rosdock adds nothing by itself; the page of the task offers *Add next task*.

### Links

A task can be linked to a site, a machine, a host, or a stack, container, network or volume on a host, and to a finding. Objects are named, not identified by an ID, so a link survives a container that is created anew. A link whose object is gone shows as *no longer there*, a finding that is gone as *no longer found*; the task stays.

## The file

Each task is a file `_tasks/<id>.md` in the repository. The id is the file name without `.md`: lower-case letters, digits and `-`, at most 64 characters, starting with a letter or digit. rosdock picks a random one; a file you add by hand can have any name that follows these rules.

```markdown
---
title: Renew the certificate of the NAS
status: open
priority: high
tags: [Maintenance, nas]
due: 2027-01-15
repeat: yearly
links:
  - host: nas
    container: traefik
  - finding:
      host: nas
      code: route.open
      kind: route
      object: status.example.org
created:
  at: 2026-12-20T10:00:00Z
  by: admin
---

Steps:

- [x] Order the certificate
- [ ] Copy it to `/opt/docker/traefik/certs`
```

| Key | Content |
|---|---|
| `title` | required, one line, at most 200 characters |
| `status` | `open` (default) or `done` |
| `priority` | `low`, `normal` (default) or `high` |
| `tags` | at most 8, each at most 32 letters, digits or `-`; the same tag twice in another case is refused |
| `due` | a day `YYYY-MM-DD` |
| `repeat` | `weekly`, `monthly` or `yearly`; needs `due` |
| `links` | at most 20. Each has exactly one of `site`, `machine`, `finding` or `host`; with `host` at most one of `stack`, `container`, `network`, `volume`. `finding` has `host` (empty for a finding of the settings), `code`, `kind` and `object` |
| `created` | `at` (time) and `by` (person); set by rosdock |
| `done` | `at` and `by`, only for a done task |

Below the head, after an empty line, comes the text: at most 10 KB, the whole file at most 16 KB. At most 2,000 tasks. Files in subfolders of `_tasks/` are ignored.

A file that breaks a rule is not lost: the page *Tasks* names it with the reason, and the other tasks work as before. Correct it in an editor or on the remote.

### Changes at the same time

Every change sends the state of the file it was based on. If the file changed in the meantime, in another browser or on the remote, rosdock refuses the change instead of overwriting it, and the page shows the new state. A click on a step also sends the line and its state; if the text moved, the click is refused in the same way.

## API

All endpoints need a session and, when they write, the CSRF token (architecture 7.2). Errors: `task.not_found` (404), `task.conflict` (409, the file changed), `task.too_many` (409, 2,000 tasks), `task.no_repeat` (409), `task.invalid` (400, with the reason in English).

| Method | Path | |
|---|---|---|
| GET | `/api/tasks` | all tasks without their texts, with `steps` (`done`, `total`) when the text has steps, the files with problems, today's day in the server's zone |
| POST | `/api/tasks` | add a task: the fields, `body` and optionally `from: "finding"`; answers `{"id": …}` |
| GET | `/api/tasks/{id}` | a task with its text and `version` |
| PUT | `/api/tasks/{id}` | change the fields and the text; with `version` |
| POST | `/api/tasks/{id}/done` | `{"version", "done": true\|false}`; answers `{"next": id}` for a repeating task |
| POST | `/api/tasks/{id}/next` | the next task of a repeating task done outside rosdock |
| POST | `/api/tasks/{id}/check` | `{"version", "line", "want", "checked"}`: one step |
| POST | `/api/tasks/{id}/delete` | `{"version"}`; the file stays in the history of the repository |

Every change is in the audit log: `task.created`, `task.changed`, `task.done`, `task.reopened`, `task.deleted`, with the id and the title, never the text.

## Export

The JSON export with real names (*Export* without *anonymised*) contains the tasks: with scope *all* every task, otherwise the tasks linked to an exported host. The anonymised export contains no tasks, because titles and texts are free text ([export.md](export.md)).
