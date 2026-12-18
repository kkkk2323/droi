---
status: accepted
---

# Workstream skills ride the Runtime Overlay, and their records are files in the Shared Folder

Factory's Workstreams gained two ways of working that are mostly words: autoresearch (improve a measured metric by experiments against a baseline) and Ledger (agree an outcome with the user, deliver it, prove it). In droid 1.36.1 each is a skill's text, a file format in the workstream's shared folder, and a tab that reads those files; there is no engine. The orchestrator reads the skill and does the loop with the tools it already has. droid offers these skills only to a Session with its `mission-v2` tag (`src/skills/builtin/index.ts:386-393`), which a Droi Workstream's Sessions do not carry (ADR 0036), so Droi's Orchestrator never sees them. droid's `--settings` file, which is Droi's Runtime Overlay, takes a `skills` section, a record of name to `SKILL.md` text (`packages/runtime/settings/src/RuntimeSettingsOverlay.ts:77-89`, `:765-835`; droid 1.32.3 has it too), and droid lists such a skill ahead of its built-in ones, for the Skill tool and as a slash command (`src/skills/builtin/index.ts:566-575`).

We decided:

- **Droi carries its Workstream skills in the Runtime Overlay.** The Host adds each as markdown under `skills`, beside the MCP servers it already adds there. The first is `autoresearch`; the Ledger's follow. A skill of the overlay reaches every Session of the Daemon, so its text says what to do in a Session that leads no Workstream: tell the user to start one.
- **The words are Droi's own**, as ADR 0036 decided for the prompts. Factory's skill text is closed source and is read, not copied. Droi's text names Droi's tools (`spawn_agent`, `update_task`, `report`) and what differs here: every Workstream Agent has a Worktree of its own, and all of them share one computer.
- **The Host adds no loop.** What a skill needs from code is a tool, a file the Host can read for Clients, or a view. Whether to run another experiment, what to keep and when to stop is the Orchestrator's to decide from the skill.
- **A skill's records are files in the Shared Folder, in Factory's layout and field names.** An Experiment is `experiments/<task id>/<id>.json` with Factory's fields (`status`, `metrics` with `baseline`, `value`, `delta`, `noise`, `goal`, `limit`, `key`, and `cost_usd`, `rank`); a run's contract is `autoresearch/playbook.md`. Droi's own task record keeps its shape. The Host reads these files leniently, as droid does: unknown keys pass, and a file that is no JSON object, or whose `id` is not its file name, is left out and named as unreadable.
- **A task links its Experiments.** `create_task` and `update_task` take a link of type `experiment` whose value is such a path, and a Client shows the Experiments a task links, not every file under `experiments/`.
- **A Workstream Agent writes the Shared Folder with `write_shared_file`**, as its Orchestrator does. This answers ADR 0036's open question: no link is put in a Worktree.
- **A run starts from the skill's command or from a starter.** `/autoresearch` is the skill's own command. New Workstream offers a Research starter, which sends the Orchestrator one hidden first message telling it to load the skill before it answers, as Factory's starters do.

## Considered Options

- **A tool that returns the guide's text.** Works with any droid, but it is no skill: no slash command, no place in the Skills list, and the model must be told to call it. Kept as the fallback for a droid whose overlay takes no `skills`.
- **The text in the Orchestrator's system prompt.** Rejected: every Workstream would pay for a guide most never use, and a Workstream Agent would need it too.
- **A plugin** (`enabledPlugins`, `extraKnownMarketplaces`). Rejected: a marketplace folder to keep on disk and in step, for what the overlay does in one key.
- **Give Droi's Sessions the `mission-v2` tag so droid offers its own skills.** Rejected: the tag also turns on Factory's roster, tools and sync, which ADR 0036 left out.
- **Field names of Droi's own** (camelCase, as in `task.json`). Rejected for these files: the model writes them from the skill's text, and Factory's skill and formats will change; keeping its names lets Droi follow those changes by reading them.

## Consequences

- A skill of the overlay with the name of a built-in skill replaces it in every Session. droid offers `/deliver` (and its earlier name `/migrate`) to ordinary Sessions (`src/skills/builtin/index.ts:423-426`), so Droi's Ledger skills must not take those names without deciding what an ordinary Session then gets. `autoresearch` and `ledger` are offered by droid only under `mission-v2`, so they collide with nothing today; each droid release is checked for this.
- Factory's release notes do not mention Workstreams, so following its skills means reading each droid's sources (`builtin-skills/`, `packages/common/src/session/tasks/`).
- An autoresearch run keeps several agents measuring for a long time; its cost is far above an ordinary Workstream's. The skill has the user agree a cap first.
- The files are written by a model. A Client shows what parses and says how many files it left out; it never repairs one.
- `CONTEXT.md` gains Experiment and Autoresearch Run when the first of them ships.

## Resolved

- **Live overlay check**: Verified with `TestLiveOverlaySkills` (`DROI_LIVE_USE_CLI_LOGIN=1`, no model call) on both Droi's `droid` 1.32.4 and `droid` 1.36.1: `overlay.skills` is listed by `daemon.list_skills` (`location: personal`, `userInvocable: true`, no frontmatter issues), and the hidden starter brief (`AddUserMessage` with `skipAgentLoop: true` and `visibility: "llm_only"`) is stored without triggering a turn.
- **Older droid compatibility**: `overlaySkillsDroid = "1.32.3"` omits `overlay.skills` when running an older droid down to `MinDroid`.
- **Compaction and skill names**: Both `autoresearch` and `ledger` avoid built-in ordinary-session skill names (we do not override `/deliver`) and instruct the orchestrator to record reload reminders in task notes / ledger state.
