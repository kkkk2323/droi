# Workstreams: catching up with droid 1.36.1, autoresearch and Ledger

Status: proposal, 2026-12-18. Nothing here is built. Evidence and line references are in
`outputs/droid-1.36-workstreams-autoresearch-sync.md` (not in the repository); droid's sources
were read from the 1.36.1 build, and nothing of Factory's was run.

## Scope

In, in this order:

1. **Alignment, words**: eight rules Factory's prompts have and Droi's lack.
2. **Alignment, code**: six small changes to tasks, hand-overs and tools.
3. **Autoresearch**: Experiments, the skill, the view (ADR 0043).
4. **Tasks a person can change** in the window and on the phone.
5. **Links in the chat** to an agent, a Shared Folder file and a task.
6. **Outcome evidence**: screenshots an agent captures, shown in the report.
7. **Ledger**: the promise workflow and the Ledger tab. It gets a design pass of its own before it starts.

Out, decided 2026-12-18: PR auto-fix, the one-hour prompt cache, Listeners, more than one
person on a Workstream. Still out by ADR 0036: agents on other computers, Factory's budgets,
`MessageUser` threads.

Deliberately different from Factory and kept: an agent owns an area and keeps getting that
area's work (Factory 1.36.1 starts a fresh agent for unrelated work); every agent has a Worktree;
the Wake Gate is rules only.

## Pull requests

Each is its own branch and PR, with a CHANGELOG entry, and ships alone.

| # | PR | Touches | Size |
|---|----|---------|------|
| 0 | ADR 0043 and this plan | `docs/` | docs |
| 1 | Alignment, words | `internal/workstream/prompts.go`, `tools.go` descriptions | small |
| 2 | Alignment, code | `internal/workstream/tasks.go`, `tools.go`, `internal/automationwork/scheduler.go`, `packages/daemon-layer` | small |
| 3 | Experiments: data | `internal/workstream`, `pkg/gateway`, `packages/daemon-layer` | small |
| 4 | Autoresearch skill and starter | `pkg/host/overlay.go`, `internal/workstream`, `internal/app`, `pkg/l10n` | medium |
| 5 | Experiments in the Tasks tab | `internal/app/workstream_panel.go` | medium |
| 6 | Tasks a person can change | `pkg/gateway`, `internal/workstream/tasks.go`, `internal/app`, `apps/mobile` | medium |
| 7 | Links in the chat | `pkg/sessionview`, `internal/app`, prompts | medium |
| 8 | Outcome evidence | prompts, `pkg/sessionview`, `internal/app` | medium |
| 9 | Ledger | own design first | large |

## 1. Alignment, words

Added to the Orchestrator's and the agent's prompt, in Droi's words. The source column is where
Factory says it (droid 1.36.1).

| Rule | For | Factory's source |
|------|-----|------------------|
| Agents share this computer's CPU, memory and ports: bound how many build, test or run containers at once | Orchestrator | `src/services/mission/constants.ts:49-50` |
| One heavy command at a time; free ports and container names of your own; never stop a process you did not start | Agent | `constants.ts:57-58` |
| Report a pull request with its URL when you open it, and again when it is ready | Agent | `src/services/mission/prompts.ts:1008` |
| A deliverable is done when it is in the Shared Folder; check the folder before telling the user it is done | Both | `prompts.ts:848,858,1008` |
| One task for each deliverable the user will see; a check belongs to the task it checks; titles name the outcome; bring tasks up to date before ending a turn | Orchestrator | `src/services/mission-v2/messages.ts:149-205` |
| Find out what the user wants and how they will judge it before agents build; say which choices you made for them | Orchestrator | `prompts.ts:860` |
| A report includes what the user decided in the agent's own Session | Agent | `prompts.ts:1008` |
| Changes and untracked files you did not make are someone else's work | Agent | `src/hooks/constants.ts:16-17` |

The agent's prompt keeps its shared static part first, so sibling agents still share a cached
prefix. Tests: the prompt tests assert each rule's key phrase; a live Workstream run confirms
nothing else moved.

## 2. Alignment, code

- **Task records are read as the Shared Folder's files are.** `readTaskFile` uses `os.ReadFile`
  (`tasks.go:198-211`) and follows a symbolic link; it will refuse what is not a regular file or is
  larger than a Shared Folder file may be, as droid does (`localTasks.ts:107-118`).
- **Deleting a task removes its record last** (`tasks.go:532` removes the folder at once), so a
  delete cut short leaves a task `read_task` still finds.
- **A hand-over to an agent the task already links is one line** (`Task TASK-3: title (status)`,
  read the rest with `read_task`), and a task's links in a hand-over stop at ten
  (`tasks.ts:491-517,639-686`). Today every hand-over repeats the whole task (`tasks.go:539-565`).
- **The hidden Factory tools gain `ListOrganizationSessions` and `ViewOrganizationSession`**
  (`scheduler.go:45-52`).
- **A Workstream Agent gets `write_shared_file`** (ADR 0043).
- **The Phone App's Archive workstream.** `workstreams-client.ts:118` posts the id in the body and
  the Gateway reads it from the query (`workstreams.go:412`). A test comes first; the fix follows
  what it shows.

## 3. Autoresearch

### 3a. Experiments: data (PR 3)

- `validateTaskLinks` takes `experiment`; its value must be `experiments/<id>.json` or
  `experiments/<task id>/<id>.json`, ids matching the task id pattern, as droid's
  `getExperimentIdFromPath`. The tools' link schema names the type and says what it is for.
- `internal/workstream/experiments.go` reads the Experiments a task links, through the same checks
  as `ReadSharedFile` (no link, inside the folder, a size bound). It keeps Factory's fields:

  ```
  id, title, status, hypothesis, change, cost_usd, rank, notes, links, created_at
  metrics: name -> label, unit, direction, baseline, value, delta, noise, goal, limit, decimals, key
  ```

  `status` and `direction` are read as strings (a value a newer skill adds still reads). A number
  that is not finite, a file that is no JSON object, and an `id` that is not the file's name make
  the file unreadable; it is returned by path with the reason, not dropped silently.
- Gateway: `GET /workstreams/experiments?id=<workstream>&task=<task id>` answers
  `{experiments, unreadable}`; a Host without it answers 404, as the tasks route does. Clients get
  camelCase (`costUsd`, `createdAt`); the file on disk stays as written.
- An agent fills an Experiment's values with its own file tools or `write_shared_file`, which
  tells the Host nothing. Clients therefore read again when the tab opens, on the Workstream's
  change notice, and when an agent's turn ends.
- Tests: link validation (flat path, task path, a path outside, `..`); the reader (good file,
  unknown keys, id mismatch, bad JSON, a symbolic link, too large); the route (200, 400 without a
  task, 404 on an older Host).

### 3b. The skill and the starter (PR 4)

- `OverlayOptions` gains `Skills map[string]string`; `BuildRuntimeOverlayWith` writes them under
  `skills`. The Workstream service adds `autoresearch`.
- The skill is one `SKILL.md`. The overlay takes no files beside it, so the two playbooks Factory
  keeps as references (performance, evals) are sections of it or skills of their own that only
  the model can call; decided when the text is written.
- The text covers: who measures (agents, never the Orchestrator, which has no shell); the
  contract agreed with the user before any run; the baseline `E-00`; one lever per Experiment;
  keeping only what clears measured noise and holds every limit; a joint cap on time and spend;
  serial timing runs, since every agent shares this computer; reports; and that shipping is the
  user's call.
- New Workstream gets a starter choice, None or Research. Research sends the hidden first message.
- The slash menu offers `/autoresearch` only in an Orchestrator's composer.
- Checked live, with a key the user gives: the skill is listed, the command runs, and one small
  run (a slow script made faster) writes a playbook, `E-00`, two Experiments and their links.

### 3c. The view (PR 5)

A task that links Experiments opens to a table: id, title, status, rank, each key metric's value
and change, cost. `kept` and `baseline` read first; a row opens the Experiment's file. Unreadable
files are counted under the table. Phone App later.

## 4. Tasks a person can change (PR 6)

`POST /workstreams/task` changes title, notes, status or stage of one task and takes the version
the Client read; a stale version answers 409. The status history records `by: "user"`. The
Orchestrator is not sent a message: its task tools read the latest record, and its prompt tells
it a person may change a task. Desktop: the task's detail. Phone App: status only.

## 5. Links in the chat (PR 7)

The Orchestrator's prompt names three forms, as Factory's does: `[title](agent://<session id>)`,
`[title](document://<path in the Shared Folder>)`, and a task id in backticks. The window opens
the agent's tab, the file, or the task. Open: whether MyGo's markdown view lets the app take a
link's click, or the transcript must rewrite such links before drawing.

## 6. Outcome evidence (PR 8)

An agent saves a screenshot it is asked for under `evidence/` in the Shared Folder and embeds it
in its report as an image whose address is a `document://` path; the report card and the
Orchestrator's message draw it. Factory keeps evidence on the agent's machine and names the
Session in the tag; Droi's agents share the Host's Shared Folder, which the phone already reads
through the Gateway. Video is a link at first. The Orchestrator asks for evidence once per
finished piece of work a person can see, not per step.

## 7. Ledger (PR 9, after its own design)

What it is in droid 1.36.1: `/deliver` has the Orchestrator agree a promise with the user
(`promises/<id>/promise.md`, `plan.md`), get one approval, run to completion, and prove the
outcome (`validation-strategy.md`, `evidence/`, a review by a fresh agent); `/ledger` opens a
ledger, `ledgers/<id>.json`, with a title, a state, a progress estimate, the current efforts and
a history, which a Ledger tab draws. Droi's Goal tab already reads `promise.md`.

Open before it starts: the skills' names (an overlay skill named `deliver` would replace
droid's own `/deliver` in every Session, ADR 0043); who does the independent review, since an
Orchestrator has no Task tool; and whether the per-message reminder to update the ledger is a
line the Host adds to an agent's report or part of the skill.

## Open questions

- An overlay skill on the pinned droid and on `MinDroid` (ADR 0043).
- MyGo's markdown link hook (section 5).
- Whether an Experiment's cost can come from the Request Log (ADR 0039) instead of the model's
  own estimate; not planned, noted for the view.
