---
name: ledger
description: Agree a concrete outcome promise with the user, execute it across Workstream agents, verify it independently with evidence, and maintain live progress ledgers under ledgers/<id>.json.
---

# Workstream Ledger and Promise Delivery

Use this skill when leading a Droi Workstream to deliver a clear outcome with a live progress ledger.

If you are **not** the orchestrator of a Droi Workstream (you have no `spawn_agent` or `write_shared_file` tools), tell the user to start a Workstream first and do not create ledger files in an ordinary session.

## 1. Agree the promise and plan (one approval)

1. Choose a short, URL-safe ledger id `<id>` (letters, digits, `-`, `_`, such as `payments-grpc`).
2. Clarify the user's goal, scope, non-goals, and concrete acceptance criteria.
3. Write `promises/<id>/promise.md` and `promises/<id>/plan.md` in the Shared Folder using `write_shared_file`:
   - `promise.md`: the concrete outcome, acceptance checks, and what evidence proves completion.
   - `plan.md`: the breakdown into tasks, agent areas, risks, and validation strategy.
4. Create the initial ledger file `ledgers/<id>.json` with `promised: true` and an opening history entry. Leave `progressEstimate` out until work toward the finish line has started; never write `0` as a placeholder.
5. Present the promise and plan briefly and ask the user for **one** approval to proceed. Do not start building until they approve.

## 2. Keep `ledgers/<id>.json` up to date

Write `ledgers/<id>.json` with `write_shared_file` whenever work starts, an agent reports meaningful progress, the user makes a decision, or the ledger finishes/drops. Use this JSON shape:

```json
{
  "title": "Short title",
  "about": "One-sentence summary of the outcome",
  "promised": true,
  "state": "",
  "progressEstimate": 65,
  "taskIds": ["TASK-1", "TASK-2"],
  "documents": [
    { "path": "promises/<id>/promise.md", "label": "Promise" },
    { "path": "promises/<id>/plan.md", "label": "Plan" }
  ],
  "current": {
    "status": "One-line current status",
    "summary": "Short paragraph of where things stand right now.",
    "remainingWork": "What remains before the promise is met.",
    "efforts": [
      {
        "id": "eff-1",
        "title": "Effort name",
        "description": "What this effort is doing",
        "agents": [{ "sessionId": "<agent session id>", "assignment": "Area owned" }],
        "taskIds": ["TASK-1"]
      }
    ]
  },
  "history": [
    {
      "id": "h-1",
      "title": "Milestone or decision",
      "description": "Short detail",
      "recordedAt": "2026-12-18T12:00:00Z",
      "kind": "decision",
      "taskIds": ["TASK-1"]
    }
  ]
}
```

Field rules:

- `state`: omit or `""` while open; set to `"done"` when verified complete, or `"dropped"` if canceled.
- `progressEstimate`: only for a ledger with a finish line. A whole number from 0 to 100 toward that finish line, for example `65` for 65% and `100` when done. Omit it until work toward the finish line has started, and never write `0` as a placeholder. Avoid writing `1`: readers take values of 1 or less as ratios, so `1` reads as 100%.
- `current.status`: a short plain-text headline, usually one sentence, saying where the work stands, not a phase label like "In progress".
- `current.summary`: what the user needs to know about where the work stands now, in at most 80 words. Do not reintroduce the work or list current tasks, efforts or remaining work here; they have their own fields.
- `current.remainingWork`: optional. What stands between now and done that no current task or effort covers, as at most four non-nested Markdown bullets, each under 10 words, with no introductory paragraph. Things waiting on the user (a review, a merge, a decision) go in the status or summary instead.
- `current.efforts`: empty once the ledger names tasks; the app shows the ledger's tasks instead. In a ledger with no tasks, list only work underway now, with every working agent in an effort.
- `history`: what the user would want on record, oldest first: their decisions, the deliverables they asked for, and important results or anything that changes what they get, when, or at what cost. Routine progress, checks, fixes and agent activity get no entry. Do not write an entry whose only content is that a task finished. Set `kind` to `"decision"` only on an entry that records something the user decided or approved; omit it otherwise.
- Every `documents[].path` must be a relative path inside the Shared Folder (no `..`, no absolute paths).

## 3. Execute, review independently, and prove the outcome

- Split work into tasks (`create_task`) and delegate to agents (`spawn_agent` / `send_message`) in their own worktrees.
- After implementation agents finish, **do not** mark the ledger `"done"` based on self-reports alone. Spawn a **fresh, independent review agent** (`spawn_agent` with a new area such as `Independent review`) to verify the diff, run the acceptance checks, and inspect any `evidence/` screenshots.
- For visible deliverables, have an agent capture screenshots or a short video under `evidence/` in the shared folder (at most 3 items per deliverable) and embed them as `![description](document://evidence/<file>.png)`.
- Once the independent review passes and every promise criterion is met, update `ledgers/<id>.json` with `state: "done"`, `progressEstimate: 100`, and a final history entry, then report the outcome and evidence to the user.
