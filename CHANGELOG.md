## 1.111.1 - 2026-12-30

### Changed

- Agents panel: read-only listener agents move into their own `Listeners` group between Working and Idle, keep their status icons, activity, counts, keyboard navigation and Stop all behavior, and stay in Archived when archived (#435).
- Agents panel: each agent row now has one hover and focus-within surface with a fixed 24px trailing automation slot, so automation triggers sit inside the row surface and every timestamp shares the same right edge with or without automations (#435).
- Agents panel: automation triggers show a `webhook` icon for event-driven automations and a `clock` icon for schedule-only automations, while the automation popover still lists every automation and trigger labels name the agent and say when all automations are paused (#435).
- Chinese localization: listener labels in the Agents panel, automation targets, router pickers and listener creation forms now use `Listener` and `Listeners` (#435).

## 1.111.0 - 2026-12-30

### Added

- Workstream PR links: custom PR links from a self-hosted portal remain visible as neutral Link only rows in the Workstream PR panel, and a new `PRLinkParser` extension point lets apps map their portal links for ownership and status with validation, panic recovery and an extraction cap (#430).
- Image viewer: chat Lightbox and Workstream file image previews support zoom and pan with pinch, Cmd/Ctrl wheel, drag or two-finger panning, double-click fit/fit-width toggling, keyboard shortcuts and a floating toolbar (#432).
- Workstream Automations: the side panel keeps the automation list and opens detail, create and edit views in centered scrollable dialogs with pause/resume, Send test event, Edit, Delete, Open in Automations page, target links, Webhook URL and secret copy/rotate, curl copy, filters, limits, prompt and recent events (#434).
- Read-only listeners: create a listener from a new automation's Deliver to field with optional filter instructions and optional model and reasoning effort. The Gateway and Host expose `/workstreams/listener/create`; listeners start idle with no initial model turn, keep an explicitly chosen model or reasoning effort pinned, and appear as `Listener · <name>` targets (#434).
- Webhook wake cards: webhook wakes render as expandable event cards with merged and changed-files summaries, user-only automation notices render as one-line rows, and new git-merge and webhook icons plus Chinese strings are added (#433).

### Changed

- Lightbox: clicking the picture no longer closes it; close with the backdrop, close button or Escape (#432).
- Workstream Automations: saving a new Webhook automation opens its detail dialog so the URL and one-time secret can be copied immediately; leaving the detail, unmounting the panel or switching away from the Workstream route clears one-time secrets from memory (#434).
- Listener settings: the Gateway and Coordinator validate model names and reasoning efforts for length, control characters and supported effort values (#434).
- Repository router coverage cards on narrow windows wrap into two lines and gain a 24px ghost open button with a 4px tab icon gap (#433).

### Fixed

- Webhook lifecycle deduplication: GitHub and Codeup merged and closed actions now include their action in the EventKey, so lifecycle events on the same head SHA as an opened event are not swallowed by seen-events deduplication (#431).
- Webhook wake parsing: comment headings stay inside event comments, non-digit PR numbers are rejected and batched events split when an earlier event has no data block (#433).
- Custom PR links: parser results are ignored unless their repository matches the Workstream's remotes, parser identities without a host or URL slug are rejected, and explicit task `pr_url` links on foreign hosts stay plain Link only rows (#430).
- Workstream Automation secrets: one-time Webhook secrets no longer reappear after switching tabs or routes, and malformed listener model settings are rejected before a Session is created (#434).

## 1.110.0 - 2026-12-29

### Added

- Repository routers: a single webhook URL per repository routes each event to at most one matching Workstream by exact PR ownership, active agent branch ownership, or ordered fallback rules. Automations gains a New repository router entry and compact editor for Host-discovered repositories or pasted repository URLs, merged/closed and missing-owner delivery policies, up to 20 fallback rules targeting active Workstreams or read-only listeners, optional wake instructions, per-Workstream limits, a one-time secret banner with copy and rotate, a route-preview test event, and routed/filtered Events rows (#428, #429).
- Workstream Automations: the tab shows a coverage card when a repository router matches the Workstream's repositories, with active and paused states plus an Open router link, and the webhook creation form notes when a router already covers the repository (#429).
- Webhook ownership filtering: Workstream webhook automations can enable Only this Workstream's PRs and branches to filter events before deduplication and quota, with audit reasons recorded on deliveries. The Host maintains a repository ownership index from tasks, agent reports, replies and worktree branches, shared by ownership filtering and repository routers (#427).
- Webhook events: GitHub and Codeup events now expose lifecycle metadata, labels, changed paths and repository URLs, while ordinary automations keep their existing event set (#427).
- Added `PRINCIPLES.md` documenting Droi's core design principles (#426).

### Changed

- Repository routers isolate per-target hourly and daily quotas and failure cooldowns; a failing target never pauses the whole router, daemon or host-wide outages do not count toward target cooldowns, and only admitted or finally failed events are marked seen. Ambiguous repository identities and cross-host matches are rejected, and numeric native keys require a normalized URL slug (#428, #429).
- Repository router management is available from global Automations and Gateway pairing only; `droi-automations` rejects router creation, updates, pausing and manual runs, while deliveries and Gateway responses include route outcome, reason, target, Workstream and agent session audit fields (#428).
- Workstream agents report the read-only listener flag so router fallback rules can target active listeners (#429).
- Automations list rows identify repository routers by repository instead of schedule text and hide manual runs (#429).

### Fixed

- Router validation rejects bare repository paths, host mismatches and inconsistent native key and URL slug pairs. Paused and duplicate checks run before target cooldown, skipped deliveries do not consume deduplication state, and compiled fallback title-regex caches are bounded (#428, #429).
- Webhook ownership matching rejects cross-host and cross-platform false matches, falls back archived or read-only PR owners to the active Workstream orchestrator, blocks archived PRs from branch fallback, and preserves task-source priority with Windows-safe atomic index writes (#427).

## 1.109.0 - 2026-12-29

### Added

- Workstream events: webhook and scheduled automations can now deliver into existing Workstream sessions, either waking the session or showing a notice only, with ordered busy-time queueing and idle asynchronous delivery. External event fields stay isolated inside `<droi-event-data>`, and webhook secrets are shown only once when created or rotated.
- Automations: payload filters (`payloadRegex`, RE2 over the first 1 MiB), 10-minute content deduplication when no event key exists, hourly and daily run limits (`maxRunsPerHour`, `maxRunsPerDay`), and a compile-time webhook provider registry in `pkg/webhook` and `pkg/extension` with built-in GitHub, Codeup and Generic providers.
- Workstream panel: a new Automations tab lists automations bound to the Workstream's orchestrator or agents, including previous session ids, with a New automation entry that offers only the Workstream's orchestrator and active agents and shows the webhook URL and one-time secret after saving.
- Listener agents: spawn read-only listener agents with `unattended: true`; they work without a worktree or branch, triage events read-only, stay quiet when nothing qualifies, and merge queued wake events while preserving every event boundary.
- Automations safety and controls: one-click Send test event with provider-specific curl examples that never show the real secret, optional daily limits in the editor and automation tools, and an Agents panel Repeat icon with a lightweight popover for associated automations with pause/resume and details.

### Changed

- Automations: automatic pause after repeated run or delivery failures, archiving a session or Workstream, and listener failure pauses; the pause and its reason stay until you explicitly resume. Resume skips missed schedule times instead of catching up.
- Automations tools: `droi-automations` permissions are tightened by caller role, and updates keep configured daily limits unless explicitly changed.
- Webhook ingress and logging: stronger request limits, redacted tokens and secrets in logs, and unknown or failing providers return clear errors without accepting a delivery.

### Fixed

- Agents panel: paused or webhook automations no longer show a next run in the popover, and fully paused automation groups keep the Repeat icon muted.
- Listener and automation notices: failed listeners with nothing to pause no longer claim an automatic pause, and messages to a listener no longer produce missing-report notices.

## 1.108.5 - 2026-12-28

### Added

- Replies and previews: drag pictures out of Droi into Finder or another app, from replies, workspace Markdown images, tool thumbnails and the lightbox (Linux and the phone example stay click-only).
- Diffs: each diff card has an Ignore whitespace toggle.

### Changed

- Workstream: the Agents panel's Stop all control is now an icon button with a solid square.
- Workstream: removed the Worker and Direct badges; only the Lead badge stays on the orchestrator's row.
- Workstream: removed the blue Orchestrator label from the orchestrator's composer.
- Workstream: aligned prompts and tool descriptions with Factory 1.42, including task status and link rules, reusing an agent for related work, at most three visual evidence items per deliverable, and ledger progress written as 0–100.
- Updates: an available release is rechecked hourly and Install verifies the release again before downloading, so a long-running app moves to a newer version, a canceled install stops cleanly, and Skip cancels an install that is waiting or checking.
- Menus: subtler highlights using the theme's accent tokens in every theme.
- Updated the bundled MyGo framework to v1.0.0-beta.17.

### Fixed

- Replies: images on their own line now display even without a blank line separating them from surrounding text, and a message appears when an image fails to load.
- Workstream file preview: opening an image file now shows the image directly; files that cannot be previewed show an explanation, and local files offer Open with Default App. Oversized images are checked before full decoding so they do not use excessive memory.
- Workstream file preview: files larger than the Host's size limit show the unpreviewable state instead of a read error, and PDF content is not shown as text.
- Workstream PR panel: Codeup `/change/<n>` links are recognized, and links whose status is unknown show a neutral Link only state instead of green Open; GitHub and GitLab status queries work on any host, and clicking opens the original URL with its query and fragment.
- Quotes: Quote to Input now quotes only the selected Markdown content.

## 1.108.4 - 2026-12-28

### Changed

- Workstream: the Agents panel's Stop all control is now an icon button with a solid square.

### Fixed

- Replies: images on their own line now display even without a blank line separating them from surrounding text, and a message appears when an image fails to load.
- Workstream file preview: opening an image file now shows the image directly; files that cannot be previewed show an explanation, and local files offer Open with Default App. Oversized images are checked before full decoding so they do not use excessive memory.
- Workstream file preview: files larger than the Host's size limit show the unpreviewable state instead of a read error, and PDF content is not shown as text.
- Quotes: Quote to Input now quotes only the selected Markdown content.

## 1.108.3 - 2026-12-28

### Changed

- Thinking State: background commands now stay inside the Thinking State timeline instead of splitting the process into separate sections, and each background command shows its status and output when the timeline is expanded (#411).

### Fixed

- Thinking State: background command steps now update after the process exits, including when the process exits locally without a new job list, and stop showing as running once the job ends (#411).
- Thinking State: a background command stopped with exit code 143 now shows as terminated instead of failed, while other non-zero exits and failed statuses still count as failures (#411).
- Thinking State: the spacing between the Thinking State header and the row below it is now consistent (#411).

## 1.108.2 - 2026-12-23

### Added

- Thinking State: when a turn produces more pictures than fit in one row, the picture strip folds into a single row with a `+N` summary cell and the newest thumbnails; clicking `+N` expands a bounded, scrollable gallery with Show less and the total picture count (#410).
- Lightbox: multi-picture galleries from a Thinking State now support paging with Previous and Next buttons, left and right arrow keys, Escape to close, a bottom `N / M` counter pill with a keyboard hint, and a failed-to-load placeholder for unreadable pictures while keeping single-picture behavior unchanged (#410).

### Changed

- Thinking State: the picture strip now chooses between two and five cells to fit the available row width, keeping the newest thumbnails fully visible from narrow windows to desktop widths and decoding only the thumbnails currently shown (#410).

## 1.108.1 - 2026-12-23

### Added

- Droid 1.40 compatibility: support the unified `WaitFor` tool across the desktop transcript parser, Thinking State, subagent links, daemon layer, and Phone App, including nested `<runId>_<n>` Script waits, strict Script vs Task/PID target handling, background Script completion, and backward compatibility with `WaitForScript`, `TaskOutput`, and `TaskStop` (#409).

### Changed

- Workstream orchestrator: stop disabling `TaskOutput` and `TaskStop` (while keeping `Task` disabled) so Droid 1.40's `WaitFor` stays available for waiting on background Script runs (#409).

### Fixed

- Thinking State: point the Show less chevron upward, keep short and medium substep summaries intact beside long command previews, and keep summary and command preview metadata inside narrow rows by clipping the left text container before the exit pill, chevron, and duration (#408).

## 1.108.0 - 2026-12-23

### Added

- Native Markdown UI blocks: `plot` (`line`, `area`, `bar`, `pie`) fences render interactive charts from JSON, NDJSON, or CSV/TSV with legend toggles and responsive x-axis ticks; `diff` fences render unified diffs with file stats, unified/split layout, multi-file folding, language inference, and Copy patch; `metrics` and `cards` fences render responsive metric cards with semantic deltas; and `:::tabs` containers render accessible underline tabs with keyboard navigation, recursive content, and selection kept while streaming (#406).
- Added a built-in `generative-ui` skill documenting the native Markdown UI block syntax and examples (#406).

### Changed

- Thinking State: in the expanded timeline, Script steps now show semantic action phrases instead of tool-name labels, and commands plus failed nested calls render as indented, independently expandable substeps with exit codes, live durations, high-signal folding, and a source hint on hover or focus (#407).
- Ordinary Markdown replies keep the existing fast path with zero additional allocations, while existing `<json-render>` and `<droid-visualization>` behavior stays unchanged (#406).
- Contributor docs now record the working agreement and run the full validation workflow before opening a PR (#405).

### Fixed

- Thinking State: keep Script steps with nested failures visible beyond the step limit, extract exit codes from the last explicit process marker or structured JSON, stop counting failed non-command nested calls as successful actions, prune stale substep state on full sync and release, and show completed/failed wording for commands with no input (#407).
- Native Markdown UI blocks: keep nested CommonMark fences literal, preserve tabs in Copy reply, keep diff fold state while streaming, accept malformed plot data without panicking, handle multi-file and simplified diffs reliably, and prevent plot legend key collisions (#406).

## 1.107.4 - 2026-12-22

### Fixed

- Long sessions: when the loaded message window leaves out the latest TodoWrite, recover the latest `todo_state` from the local session transcript as a fallback, while keeping live TodoWrite updates first and clearing the fallback on unload, short reloads, stale in-flight reads, or read errors (#402).
- Thinking State: fold background Script and command wake notices into the Thinking State timeline steps, keeping their output and background calls expandable and counting failed wakes without opening their details by default; settle a reply before a wake as its own TurnEnd and Copy reply, and exclude idle gaps spent waiting for a wake from Thinking State and TurnEnd durations (#404).

## 1.107.3 - 2026-12-21

### Fixed

- TurnRail: keep the active mark in sync with wheel scrolling and jumps, map the lead row to the first transcript message instead of the last, and resolve cached entries by ID when a row still holds a stale pointer (#401).
- Thinking State: center the 3×3 mark in its 16px box so it aligns with Latin and CJK text and the timeline dot, and hide the bottom activity row whenever a Thinking State is running so "Thinking" is not shown twice (#401).

## 1.107.2 - 2026-12-21

### Fixed

- Thinking State: keep failed segments and failed steps collapsed by default instead of opening error output and Script source automatically; the red failure mark, failure count, and failed-step cue stay visible, and opening the segment and step shows the details on demand. A failed turn that was still running collapses when it finishes unless the user opened it manually (#400).

## 1.107.1 - 2026-12-21

### Changed

- Thinking State: tighten the header and spacing around summaries, replies, and wake cards; keep intermediate assistant replies in the transcript and fold each process segment into its own Thinking State; place the chevron next to the summary, show durations directly, and shorten Chinese summary wording; remove the redundant completed row from the expanded timeline; drive the running 3×3 mark's ripple through MyGo live opacities and keep it still under Reduce Motion (#398).

### Fixed

- Thinking State: hide the redundant turn-end footer and Copy reply when a turn has no visible reply outside the shell, and make Copy reply copy only the visible reply text (#398).
- Transcript: load older messages automatically only when the list is not at its end, so a short folded transcript keeps its "Load previous messages" action instead of fetching all older pages on open (#398).

## 1.107.0 - 2026-12-21

### Changed

- Chat transcripts now fold each turn's execution process into one Unified Thinking State: a compact header with a status mark, semantic summary and live elapsed time; an always-visible strip for images the turn produced; and, when open, a flat single-level timeline with merged steps, resource chips deduplicated by target, adjacent thoughts merged, and long turns paged 50 steps at a time while failed, waiting and running steps stay visible; user-only system notices (model changes, compaction records) stay out of the process, the turn's duration and Copy reply, queued AskUser questions no longer mark the turn as waiting on the user, and registered custom tool views keep their open state and icon (#397).

### Fixed

- Holding Command or pressing Cmd+Enter in long sessions no longer rebuilds sidebar shortcut state for every message on each key event, removing the quadratic lag and memory spike (#396).
## 1.106.8 - 2026-12-21

### Changed

- Activity Summary: fold consecutive execution steps (`Execute`, `Edit`, `Create`, MCP calls, exploration `Script` runs, and adjacent `WaitForScript` polls) into one semantic summary line while keeping failures, images, prompts, subagent/spec cards, and write Workstream actions standalone, with full diffs, command output, and script details preserved when expanded; compute per-group wall-clock durations from actual block and tool timestamps, prevent historical `WaitForScript` and background `Script` calls from staying in a running state, keep single Thinking blocks as direct one-click rows, and refine lookup copy and empty Wait detail cards (#394).
- Workstreams: recognize double-underscore MCP tool names and mixed `mcp__` prefixes emitted inside `Script` runs so nested Workstream actions render as compact Workstream rows, and fold read-only Workstream lookups (`list_agents`, `list_tasks`, `read_task`) into the Activity Summary (#394).

### Fixed

- Stabilized session view trim tests by waiting for the asynchronous session load before asserting store state, avoiding nil-pointer panics on slower CI runners (#395).

## 1.106.7 - 2026-12-20

### Changed

- Activity Summary: fold consecutive execution steps (`Execute`, `Edit`, `Create`, MCP calls, exploration `Script` runs, and adjacent `WaitForScript` polls) into one semantic summary line while keeping failures, images, prompts, subagent/spec cards, and write Workstream actions standalone, with full diffs, command output, and script details preserved when expanded; compute per-group wall-clock durations from actual block and tool timestamps and prevent completed turns from staying in a running state (#394).
- Workstreams: recognize double-underscore MCP tool names emitted inside `Script` runs so nested Workstream actions render as compact Workstream rows, and fold read-only Workstream lookups (`list_agents`, `list_tasks`, `read_task`) into the Activity Summary (#394).

## 1.106.6 - 2026-12-20

### Changed

- Activity Summary now folds pure exploration Script runs that emit `text()` output, keeping the full source and output in the Script detail disclosure; `ToolSearch` and `TodoWrite` metadata fold quietly, read-only web search and fetch MCP tools count as exploration, and dotted MCP calls map accurately into commented Script sections (#393).
- Switched the repository license to MIT + NO CLAUDE License (`MITNC-1.0`) (#392).

## 1.106.5 - 2026-12-20

### Changed

- Chat transcripts now fold low-noise exploration (Read, Grep, Glob, LS, and web reads) and pure exploration Scripts into one Activity Summary instead of event counts: the running state shows the current action and elapsed time with completed counts; the completed state shows semantic counts (files read, changed, and created; searches; commands; other actions), duration, and failures; expanding shows Script sections grouped by comments, Thoughts, searches, and other calls, paginates large groups 50 rows at a time, and opens a Script's source, inputs, stats, and log path from its header (#391).
- Trimming now keeps complete user turns, keeps the active turn whole, and retains at least 3 turns and 400 messages when available; opening a Session tops up older messages until the loaded window starts at a user turn, and `Release` and `trimAtEnd` trim only at user turn boundaries (#391).

### Fixed

- Fixed image-only Scripts being hidden and exploration Scripts losing access to their detail view after folding; high-signal calls, failures, and Scripts with output stay on standalone rows (#391).
- Fixed thinking-only Activity Summaries repeating their duration and long exploration Scripts rebuilding their nested rows on every streamed call (#391).

## 1.106.4 - 2026-12-20

### Fixed

- Workstreams: archiving a Workstream now hides it from the sidebar at once, supports archiving several Workstreams at a time, leaves an archived Workstream's open page, and shows archive success or failure in a main-window toast; archived or dropped Workstreams disappear when the Host list changes, and archived Sessions at the page boundary are pruned (#390).
- Chat pictures: after sending multiple pictures, the bitmap cache now checks the picture content and re-decodes changed blocks, fixing a repeated first picture or shifted pictures when the message is confirmed; pictures chosen on the New session page now each get a unique attachment ID, so choosing the same file twice keeps two attachments (#389).

## 1.106.3 - 2026-12-19

### Changed

- The sidebar now keeps live and unread finished Automation runs together as clickable Sessions with Working, Needs input, Succeeded, Failed, Interrupted, and Finished states, unread and busy marks side by side on the Automations row, synchronized Cmd-number shortcuts, and statuses loaded even when Automations was never opened (#388).
- Automations with an unread run now show unread marks in the Automations list and on individual run records, clearing when the run opens (#388).

### Fixed

- Fixed Automations that finish in the background leaving no trace in the outermost sidebar or completion alerts: Host-run Automation turns now record Session Times ends (#388).
- Background Automation completions now notify once with the Automation's name, respect alert preferences, ignore historical runs from the first Session Times snapshot, and avoid duplicating loaded-Session completion alerts (#388).

## 1.106.2 - 2026-12-19

### Added

- Chat Markdown ordinary links now use V3-A styling: local file, folder, and web links render ink-blue Medium text with an optically centered Lucide micro badge (`file-text`, `folder`, or `globe`); Workstream status dots use the same slot and text column, and every link has a compact two-line hover tooltip (#387).
- Local Markdown links now open in the system default app and offer Open, Show in Folder, and Copy path in their context menu: `file://`, `~/`, absolute paths, and existing relative paths under the Session working directory work on macOS, Windows, and Linux, while remote Sessions keep local paths copy-only (#387).

### Fixed

- Fixed dropping or pasting a folder into an existing or new-session composer reporting an error; the folder path is now inserted directly, quoted when it contains spaces (#387).

## 1.106.1 - 2026-12-18

### Fixed

- Fixed Workstreams that open on a saved agent tab (from a route jump or the startup restore) staying on the loading placeholder forever: the active agent Session now loads when its Workstream opens, with each Session loaded once (#386).

### Changed

- Clicking a Workstream row in the sidebar, or pressing its Cmd-number shortcut, now opens the Workstream's orchestrator Session and keeps the open agent tabs, instead of restoring the last active agent tab (#386).

## 1.106.0 - 2026-12-18

### Added

- Added inline Workstream links in chat transcripts: `agent://` and `task://` links paint 6px status dots that follow Agent and Task state, show readable hover tooltips (state, task status, or file name) with raw URIs and IDs hidden, and `TASK-<n>` references become task links (#385).
- Added Workstreams model defaults in Settings → Session defaults: a default orchestrator model (unset follows the Session default) and a default agent model (unset inherits the orchestrator), kept on this device. The New Workstream dialog prefills them, lets you adjust both models and reasoning efforts for that Workstream, and passes them to the Host without changing global defaults (#385).
- Added a manual Expand/Restore button to the Workstream side panel: an expanded panel fills the main area beside the sidebar, hides the chat column and resize edge, widens Goal content, and keeps all panel tabs visible; switching to the Tasks Board never expands the panel automatically (#385).
- Added Tasks V2 with title/ID search, status and agent filters, List and Board views, task cards linking to agents, pull requests and shared documents, and Experiments summaries; added Agents panel state counts, Lead/Worker markers, and Stop all (#385).
- Added search, state/review/checks filters and updated/created sorting to the Workstream PRs panel, plus an explicit no-match state and Reset filters; the New Workstream dialog now offers six templates: Blank, Research, Core Engineering, Migration, Big Project, and Bug & Security Fix (#385).
- Upgraded the Workstream Ledger view: lenient percentage parsing shows both 0.65 and 65 as 65%, Efforts are grouped by Working/Idle/Done/Dropped, History is a Today/Yesterday/Earlier timeline with relative times, a Decision badge and Show more/less, Workstream documents and task summaries are listed, and multiple ledgers get an All ledgers switcher (#385).

### Changed

- Unified Workstream chat tool rows for task tools (`create_task`, `read_task`, `list_tasks`, `update_task`, `delete_task`) with the P0 `list-todo` icon, and aligned the All ledgers switcher chip layout so its status dot and ledger name sit on one line (#385).
- Kept the New Workstream dialog within the 1024×640 window with a scrollable body and a fixed footer while adding the Models section (#385).

### Fixed

- Fixed Workstream Ledger progress reading for percentages on the 0–100 scale, which previously clamped to 100% (#385).

## 1.105.1 - 2026-12-18

### Changed

- Unified the Orchestrator and Agent model controls in Workstream settings onto the shared combined model-and-reasoning picker (`ModelEffortField`), removing the separate reasoning rows (#384).

### Fixed

- Constrained model field triggers (`ModelField`, `ModelFieldOr`, `ModelEffortField`) to stay within their setting row with single-line ellipsis truncation and full-name tooltips so long model names no longer overflow the Workstream settings dialog (#384).
- Made Workstream archiving idempotent when the Host record is already marked archived while Daemon sessions remain open, and checked `ArchiveSessionResult.Success` in `hostsession.Runner.Archive` so failed Daemon archives do not prematurely mark a Workstream archived (#384).
- Removed the hardcoded 300k compaction token limit on Workstream orchestrator sessions so new and handed-off Workstreams respect the user's configured default and per-model compaction limits instead of overwriting `~/.factory/settings.json` (#384).
- Fixed the Workstream PRs panel missing opened pull requests by including task `pr_url` links, falling back to local `gh pr view` when the Daemon cannot resolve status, keeping trusted artifact/task PRs visible on unavailable lookups, and reading the worktree's current branch from `.git/HEAD` (#384).

## 1.105.0 - 2026-12-18

### Added

- Synced Workstreams with droid 1.36.1 workflows (ADR 0043): added the Runtime Overlay `autoresearch` and `ledger` skills, the **Research** starter in Desktop and Phone App, lenient Experiment (`GET /workstreams/experiments`) and Ledger (`GET /workstreams/ledgers`) readers, collapsible Experiments tables in the Tasks view, and the **Ledger** tab on Desktop and Phone App (#383).
- Added user-editable tasks (`POST /workstreams/task` with optimistic version conflict checking and `by: "user"` status history): full task editing dialog on Desktop and quick status switcher on Phone App (#383).
- Added clickable in-chat Workstream links (`[title](agent://<id>)`, `[title](document://<path>)`, and `` `TASK-<n>` ``) and inline enlargeable outcome evidence images (`![alt](document://evidence/<file>.png)`) loaded from the Shared Folder via the Gateway (#383).

### Changed

- Hardened Workstream task file reads (`os.Lstat`, symlink and size guards), ordered task deletion to remove `task.json` last, shortened repeat task hand-offs to linked agents with a 10-link cap, enabled `write_shared_file` for Workstream Agents, hid `ListOrganizationSessions`/`ViewOrganizationSession`, and added eight prompt alignment rules (#383).

### Fixed

- Fixed Phone App's `workstreams.archive(id)` to pass `id` as a query parameter matching the Gateway contract (#383).

## 1.104.2 - 2026-12-18

### Fixed

- The model picker's Magpie tab now names a model by Magpie's own label, so a model two providers serve and its routing group are told apart ("DeepSeek V4.1 Flash 1214 · routing group", "· OpenRouter", "· RedPill") instead of showing up as entries with the same name. A model Magpie sends without a label keeps its display name.

## 1.104.1 - 2026-12-15

### Changed

- Reused the same Session per pull request (`pr-sessions.json`) across follow-up webhook pushes and `@droi` / `/review` comments so subsequent turns hit the model's prompt cache instead of reloading diff and codebase context from scratch, automatically falling back to a fresh Session if the recorded one was deleted or the Automation's model, working directory, or autonomy changed (#374).
- Closed completed Automation Sessions before notifying the Scheduler so queued follow-up webhooks for the same PR do not race `load_session` against `close_session` (#374).

## 1.104.0 - 2026-12-15

### Added

- Added webhook-triggered Automations so a single Droi Host can receive GitHub (`X-Hub-Signature-256`) and Aliyun Codeup (`X-Codeup-Token`) PR/MR webhooks through `droi-relay` on `POST /webhooks/<id>`, with a built-in **PR Auto-Review** preset template, per-Automation `0600` `.webhook-secret` management (reveal, copy, and rotate), and Relay Webhook URL copying in the native Automations view (#373).
- Added concurrent Automation execution (`maxConcurrency`), persistent SHA deduplication (`seen-events.json`), per-PR push coalescing while preserving explicit `@droi` / `/review` comment triggers, bounded queuing with HTTP `429` overflow rejection, pause-safe queue retention, automatic `ErrUnavailable` backoff retries on tick, and webhook event summaries in run history (#373).

## 1.103.1 - 2026-12-14

### Fixed

- Kept an open Session page loading after another connection closes its Session: when the Daemon refuses the reload while the close finishes (`-32006`, `The session is closing`), the page now retries until the Session loads instead of showing the error. This happened every time an Automation run finished while its Session stayed open.

## 1.103.0 - 2026-12-13

### Changed

- Rebuilt Settings → Usage's **Expiring** section on one Deadline Ledger that the Key Pool's routing reads too (ADR 0042). It lists every deadline of the next 7 days, weekly resets included: when, which key, how much the key must spend by then, and the sum over the keys. A key whose month ends later but that must spend part of it before this week's reset is now listed (#371).
- Replaced the start-by countdown, which assumed spending at the 5-hour limit around the clock, with a verdict against what the keys really spent, from the quota log, which counts every computer that uses them: **Normal use is enough**, **Speed up**, or **More than can be used**, with the loss expected at the last 7 days' average. The menu bar icon turns only for **Speed up** (#371).
- Made the **Before the monthly resets** card read the same ledger, so its even pace counts weekly resets and matches the Expiring section, and coloured it only when the keys have been spent that fast before (#371).
- Removed the **Start soon** section and the Expiring section's 24-hour, 3-day and later buckets and per-key chips (#371).

## 1.102.0 - 2026-12-12

### Added

- Rendered `<droid-visualization>` HTML/JS charts inline inside sandboxed WebViews on both the native desktop app (`ui.WebView` with strict CSP, light/dark theme sync, hover tooltips, auto-height, and bundled offline D3 v7.9.0) and the Phone App (`react-native-webview` on iOS and sandboxed `iframe` on web) instead of showing raw markup (#369).

### Changed

- Upgraded the native desktop app and MyGo Phone App example to MyGo `v1.0.0-beta.12`, adopting WebView `Page.Suspend`/`Page.Resume` when the window hides or minimizes, live `Context.TitleBar().Left` traffic-light clearance, cross-block Markdown selection copy (`CopyData`/`CopyMarkdown`), shared decoded image caching (`SetImage`), and `Tester.Remakes()` guards (#369).
- Improved `ApplyPatch` tool call display on desktop and mobile to show file paths, inline `+N −M` line counts, and red/green line-numbered unified diffs matching `Edit` (#369).

## 1.101.0 - 2026-12-11

### Added

- Added a native **Readiness** view (`Agent Readiness`) in the desktop app showing local repository readiness scores from `.factory/readiness-report.json` and completed Droid sessions, with an overview metric strip, 9-category breakdown, repository list, repository detail view (Level 1–5 hero card, level breakdown, discovered applications, status filters, collapsible criteria sections, and criterion detail dialog), and one-click `Analyze`, `Run Report`, `Fix Gaps`, and per-criterion `Fix with Droid` actions (#368).
- Added `/readiness-report` and `/readiness-fix` slash commands to both the Session and New Session composers, passing them natively to `droid daemon` (#368).

## 1.100.3 - 2026-12-09

### Fixed

- Answered `200 OK` to authenticated `GET /api/cli/whoami` requests from the local `droidhook.Verify` receiver so Droid CLI `1.29.0+` proceeds to the `/api/llm/` hook probe instead of aborting early with `droid sent no LLM request`.

## 1.100.2 - 2026-12-09

### Changed

- Upgraded Script mode nested tool rows (and background Script `Wake` details) in the native desktop app with a continuous connected activity rail, status dots (calm blue when done, red with a `Failed` badge on error, and a pulsing dot while running), restrained live entry animations, compact target chips with full-value tooltips, and tabular call counts on Script headers (#367).

## 1.100.1 - 2026-12-08

### Fixed

- Parsed `Withdrawn` and `Superseded` queued `AskUser` transcript records (matching Droid CLI `1.29.0`'s `WithdrawAskUser` tool) across both full and incremental transcript builders and session view cards, preventing withdrawn queued questions from staying stuck in `waiting for your answer` (#366).
- Added `Watch` and `Unwatch` to `FactoryMissionTools` so Factory's built-in Mission watcher tools stay hidden in Droi client, Automation, and Workstream sessions (#366).

## 1.100.0 - 2026-12-08

### Added

- Added structured Workstream tasks (`tasks/TASK-<n>/task.json`), guarded shared file writes with symlink/hardlink checks and SHA-256 conflict detection, a deterministic orchestrator wake gate, and remote Workstream task/goal/file browsing across desktop and mobile (#360, #365).
- Added a Desktop Tasks tab, agent row context actions (interrupt, rename, force-archive), orchestrator-to-agent collapsible message cards, PR panel GitHub metadata badges with query caching, and multi-process Workstream data-dir locking returning HTTP 503 when another instance holds the directory (#360, #365).
- Added a local multi-process sharded runner (`pnpm test:native:app` / `scripts/test-native-app.sh`) for `apps/native/internal/app` view tests in both default and `-cpu 1` modes (#360).

### Changed

- Upgraded the native desktop app (`apps/native`) and MyGo Phone App example (`apps/native/phone`) to MyGo 1.0 (`v1.0.0-beta.6`) with retained UI, reactive signals, and an O(1) incremental transcript builder for long sessions (#360).
- Hardened Workstream lineage, runner, and git worktree recovery with ModTime-cached transcript scanning, atomic `takeOver()` rollback, persisted `AutonomyLevel`, `LastTurnID` recovery, 300k compaction threshold, `git cherry` squash detection, and 409 busy/unmerged archive guards (#360, #365).

### Fixed

- Fixed upstream MyGo 1.0 layer dismissal panics, macOS 30fps frame locking, and mouse-wheel glide regressions via `v1.0.0-beta.6`, and stabilized reactive session-list and permission-card focus/scrolling behavior (#360).

## 1.99.13 - 2026-12-07

### Fixed

- Bounded permission request details (including Script call lists, expanded source, and multi-tool requests) and AskUser option lists inside scrollable containers sized to the window, keeping Allow/Cancel and Answer buttons reachable on desktop and mobile (#363).

## 1.99.12 - 2026-12-07

### Added

- Added a dedicated **Start soon** (`需提前动用`) section above **Expiring** in Settings → Usage (hidden when empty), showing each at-risk or guaranteed-loss key as a full-width row with its real start-by countdown and cutoff time, required spend before the next weekly reset (or minimum drain span), and per-window weekly/tail capacity breakdown.

### Changed

- Replaced the fixed `3d idle loses %s` (`3 天不用作废 %s`) note with exact start-by countdowns computed by `MonthlyOutlookForPlan`, keeping the **Expiring** section focused on monthly expiry dates and updating the menu bar summary to show the earliest start-by countdown and idle risk loss.

### Fixed

- Hardened implicit state machines across host daemon supervision, Key Pool routing, cache warming, gateway/relay, updates, workstreams, automations, memory, and client draft/turn/connection lifecycles with TLA+ verification and concurrency regression tests.

## 1.99.11 - 2026-12-04

### Changed

- Bound Key Pool auto-routing per Session (`X-Session-Id`) via a JSON route table so concurrent Sessions keep stable prompt caches on their own key, unbind after 1 hour of inactivity, and batch-evict together when a key hits its quota limit or rejects requests.
- Clicking "Use this key" in Auto mode now prefers that key for new Sessions without interrupting active Sessions, returning to automatic selection once it is exhausted or preempted.
- Added a 24-hour margin to 7-day expiring-key preemption to avoid same-day oscillation, and removed scheduled opening of waiting months (including the Settings → Usage → Key Pool toggle), 5-hour 90% hot-key spillover, and Core weekly burn concentration.

## 1.99.10 - 2026-12-03

### Fixed

- Persisted each Key Pool key's last known plan in `keys.json` and seeded the rotator on startup, so a transient `/api/organization` failure no longer drops a key's plan badge or falls back to Pro (1x) quota scaling for 10 minutes.
- Retried transient plan lookup failures for keys without a known plan after 30 seconds without re-polling `/api/billing/limits`, cleared failed `whoami` and `/api/organization` backoffs on manual Refresh, logged a `usage.jsonl` snapshot when a key's plan changes, and recorded `plan_lookup_failed` diagnostic events.

## 1.99.9 - 2026-12-02

### Added

- Added `DroidVersion` to `host.Config`, `droiapp.Options`, and `hostrun.Options` so downstream builds can pin Droi's droid to a specific release instead of following `LATEST`, aligning existing installs in the background once no Session is busy and hiding manual droid update controls in Settings → About.

## 1.99.8 - 2026-12-01

### Changed

- Clarified Settings → Usage → Expiring copy so remaining monthly balances at reset read as pending/expiring (`Credits 待消耗` / `到期`) instead of wasted (`作废`), reserving `作废` for unspendable quota.
- Replaced the vague `Start within 3 days` (`3 天内要开始用`) chip note with `3d idle loses %s` (`3 天不用作废 %s`) so key cards immediately show only the capped tail slice at risk.

### Fixed

- Evaluated `minLossPercent` (`1%`) against each key's own monthly quota percentage rather than Pro-scaled percent, preventing sub-1% Max-key slices from raising premature expiring alerts.
## 1.99.7 - 2026-11-30

### Changed

- Settings → Usage and the Key Pool now apply each plan's own 5-hour burst limit per weekly window (about 8.57M credits on Pro, 15M on Plus, and 20M on Max/Ultra, where draining a full week takes about 13 five-hour windows) and factor tail-week 5-hour windows into weekly cliffs.
- Widened the expiring-quota lead warning from 2 days to 3 days so Max keys alert well before 5-hour burst limits prevent spending a week or tail slice in time.
## 1.99.6 - 2026-11-30

### Changed

- Updated Settings → Usage and Key Pool quota calculations from two weekly windows per month to three (about 25.7M credits per Pro weekly window and 8.57M per 5-hour window, keeping 77.1M per Pro monthly window), matching Factory's 2026-11 quota structure.
- Preempting a sticky key now checks each Standard key's next quota-loss deadline (including unstarted-week cliffs at 14 and 7 days before month-end), moving droid onto heavy months before an unused week drops a third of the monthly quota.

### Fixed

- Multi-cliff waste alerts stay active across earlier weekly cliffs: a key that has already lost part of its month still raises the 2-day alert and tooltip warning whenever resting another 2 days would forfeit a second weekly slice.
## 1.99.5 - 2026-11-29

### Changed

- Cache warming now reads each model's cache-read multiplier from droid's own registry instead of a short built-in table (fixing Sonnet 5.5 at 0.05x and tracking new models such as Fable 5.2 automatically), deducts a session's 1-hour system and tools prefix when estimating 5-minute refresh savings, and schedules 5-minute refreshes 20 seconds before expiry (4m40s instead of 4m30s) so 250-second tool chunks trigger fewer premature refreshes.
- Smart cache warming skips unattended Automation, Memory, subagent and exec sessions when learning your return times, and keeps 2-to-4-minute waits so long generation turns do not overestimate refresh value.

### Fixed

- Cache-warming requests now record their Session ID in the request log so Settings → Usage → Observability attributes them to the Session, while Session credit reconciliation still ignores them to match the Daemon's counts.
## 1.99.4 - 2026-11-28

### Added

- The Skills tab marks a skill that droid lists but could not load with "Invalid frontmatter" and names the `SKILL.md` fields it rejected, such as "`allowed-tools` must be a list" (droid 1.23).

### Fixed

- A queued AskUser call in a session written by droid 1.23 (the official CLI or Factory App in `/migrate` or a Missions 2.0 session) shows as waiting, answered or dismissed again instead of as a plain AskUser call: droid 1.23 no longer marks the call's input, so Droi reads its result. Older sessions still read as before.
- A question's explanation, which droid has sent with each question since 1.20, shows under the question in the AskUser card again, and in the row of a queued call.
- Factory's Missions 2.0 session tools (`ListSessions`, `ViewSession`, `MessageSession`, `StartSession`, `StartWorkstream`, `AnswerPrompt`, `MessageUser`, `RequestAttention`) stay hidden from Droi's Sessions with the other Workstreams tools.

### Changed

- Droi moves to droid-sdk-go v0.10.0.
## 1.99.3 - 2026-11-26

### Changed

- The Key Pool now spends each key's quota to 100% before spilling over to another key instead of stopping at 98%, so the last 2% (about 15.4M credits on a Max key) is no longer left unused until reset; when a request hits 402 or 429 at 100%, the proxy switches keys and lets droid retry. Keys at 98%–99% also stay in the Expiring list and Cycle pace until truly spent.
## 1.99.2 - 2026-11-19

### Fixed

- Tightened vertical spacing around wake rows in the Session transcript so background Script notifications and command completion notices sit inline with surrounding tool and reasoning rows instead of leaving a full turn gap above and below.
## 1.99.1 - 2026-11-19

### Fixed

- Picking an older-generation built-in model (such as Gemini 3.8 Flash or GPT-6.1 Sol) in Settings → Session defaults now sticks instead of being silently replaced by a newer generation (such as Gemini 4 Hydrogen or GPT-6.2 Sol). When the Daemon rewrites a newly saved built-in model through its legacy-model-upgrade layer, Droi acknowledges it once with `acknowledgeLegacyModelId` so the Daemon records it in `legacyModelOverrides`.
- Resetting a Subagent task tier in Settings → Session defaults back to Inherit now sends `subagentInheritTiers`, so `droid` 1.15+ clears the tier override instead of keeping the previous model.
## 1.99.0 - 2026-11-19

### Added

- A Session's transcript shows what woke it while no one spoke to it, where it woke: a background Script's notification, or the end of a Script or a command Droid left running, as one quiet row with its time. The row opens to what droid told Droid, and to the tool calls the Script made after its turn ended, which used to sit under the Script's row far up the transcript.
- The header's background tasks count Scripts left running in the background, not only commands, and a Script's row there opens to its last notification. A Script counts while droid counts background work for the Session, so one from before droid restarted does not show as running.

### Changed

- Droi moves to droid-sdk-go v0.9.0, which keeps droid's count of a Session's background work.
## 1.98.1 - 2026-11-19

### Changed

- The Phone App is the Expo app again (ADR 0041): `pnpm install:phone` builds and installs it as in 1.97.1, and it pairs once after an install over the MyGo app. The MyGo Phone App of 1.98.0 stays in `apps/native/phone` as an example until MyGo's mobile support matures, and `pnpm install:phone:mygo` installs it.

### Fixed

- A key added while the Key Pool starts is used and shows its quota. Anlan Droi adds the company's keys as it opens, which is when the pool starts: a key whose check was still under way went only into the pool's file, showed "No quota yet" and took no requests until the app opened again.
- Two view tests of the MyGo Phone App no longer fail now and then on one CPU, where they clicked before the Session's settings came, and nor does the test of unarchiving a Scratch Session, which opened the row's menu before the list showed it archived, or the Workstream test that clicked an agent's row before it showed.
## 1.98.0 - 2026-11-18

### Added

- The Phone App is now the same window as the desktop app, drawn by MyGo on the iPhone (ADR 0040), in place of the Expo app. It pairs with Droi → Settings → Remote Access as before, by scanning the code or pasting the link, and keeps its Paired Computers when it is installed again. An install over the Expo app opens on the pairing page once.
- On the phone, a long press on Queue hands the message to the running turn, as ⌘↩ does on a keyboard.

### Changed

- Droi moves to MyGo 0.10.0, with three fixes for the iPhone of its own until a MyGo release has them (egoist/mygo#2002, #2003, #2004).
- Spinners turn at 30 frames a second, as the pulses do. On an iPhone, a Session with one turning now takes 6.6% of a core while idle, down from 22.9%.
- On the phone, the composer's bar shows its controls as icons in one row, and the model picker is a sheet from the bottom of the screen, with the reasoning effort as chips.

### Fixed

- On the iPhone, scrolling follows the finger: it no longer pauses while the finger keeps moving, or freezes for a second, and a flick that lands while the content still glides keeps it going.
- On the iPhone, the bands under the status bar and the home indicator take the page's colour, and a Session's page has no line along the screen's left edge.
- `pnpm install:phone` installs the app inside the `.ipa`, which `devicectl` takes.
## 1.97.1 - 2026-11-17

### Fixed

- Workstreams' PRs tab and agent PR badges no longer pick up pull request URLs from tool output, chat messages, code blocks, or other repositories. PR candidates now come only from each agent's branch (skipping the repository's default branch), pull request artifacts recorded by the Daemon, and the agent's last report filtered to the workspace's Git remotes, queried in batches of 20 with cache invalidation when an agent reports or archives.
- Agent PR badges in the Agents panel now sit on an aligned sub-row below the agent's title (up to two badges plus a `+N` button that opens the PRs tab) instead of sharing the title line and squeezing long titles out of narrow panels.

## 1.97.0 - 2026-11-17

### Added

- Workstreams' side panel now includes Goal and PRs tabs. Goal renders `plan.md`, `PLAN.md`, or `promise.md` from the workstream's shared folder, and PRs resolves pull request states, titles, and links for each agent branch or reported link while showing clickable `#number` badges on agent rows.
- The Agents tab groups each worker's `Task` subagents in a collapsible tree below its row and lists direct orchestrator subagents in a top-level Orchestrator subagents group, with semantic status icons and colors across every group header and agent row state.
- Orchestrators and the sidebar now support `rename_agent` (preserving titles you set by hand), inline sidebar workstream renaming and symbol picking, and keyboard navigation across the Agents list.
- Orchestrator transcripts fold consecutive tool and thinking turns into collapsible `Activity · N events` (`Working · N events` while running) segments, with dedicated rows and collapsible groups for `rename_agent`.

### Changed

- The Files tab now organizes shared files into a collapsible folder tree instead of a flat list, expanding matching paths automatically while searching.
- Workstream orchestrator and worker prompts, consecutive failure triage (separating retryable transient errors from permanent ones), `list_agents` subagent rollups with `transcript_path`, and hidden tool lists now match Droid 1.12.1, keeping cloud-only `mission-v2` and `automations_*` tools out of local Host sessions.

### Fixed

- Long and overflowing agent tabs in the Workstreams header now scroll inside a clipped strip that keeps the active tab's close button whole and never overlaps the right-side subagent menu or settings buttons.
- Workstream settings now separate `Orchestrator reasoning` and `Agent reasoning` dropdowns (hiding `Orchestrator reasoning` when the orchestrator model only supports `none`), preserve `xhigh` and `max` levels for built-in and custom models, and queue rapid model or effort changes instead of dropping in-flight saves.

## 1.96.0 - 2026-11-16

### Added

- Apps built on Droi can leave droid's own tools out of every Session: `extension.Extension.HiddenTools` names tool ids, llm ids or MCP selectors, and the Host hides them from the Sessions of its Clients, its Automations and its Workstreams alike, read at each Session start (droid 1.2.0 and newer). Anlan Droi uses it to hide droid's WebSearch while its company web search is there. `droi host` takes them too.

## 1.95.4 - 2026-11-15

### Fixed

- Replies no longer show inline math as its TeX. Some models write an arrow between two steps as `$\rightarrow$`, and Droi showed those characters as they are. Math between single dollar signs is now read as math, and math that Unicode can write is drawn in the text: arrows, comparisons, Greek letters, simple superscripts and subscripts such as `O(n²)` and `xᵢ`, and fractions and roots of single terms. Other math still shows as its TeX. Amounts of money such as `$5` stay as they are, and copying a reply still gives the math as it was written.

## 1.95.3 - 2026-11-14

### Fixed

- Usage's "Used today" no longer stays at 0 while you use the Key Pool. It read only the keys' monthly quota, which Factory reports in whole percents, and one percent of a Max key's month is about 7.7M credits, so a morning's work often moved nothing. "Used today", "Usually by now" and "Whole day" now take the larger of that and the Standard calls in the Key Pool's request log, priced as Factory bills them. The quota still counts what other computers spend with the same keys. The daily limit, how long the pool lasts and the earlier days' bars still come from the quota.

### Changed

- Removing a Daemon-managed worktree now waits up to 15 minutes for the Daemon, as Factory's own app does; Droi gave up after 3. The Go SDK is now generated from `@factory/droid-sdk` 0.11.0.

## 1.95.2 - 2026-11-12

### Fixed

- The Session footer's Credits now match what Factory bills. droid's own figure was wrong for some models: for Gemini it counted cached input twice, so a Gemini 4 Carbon Session showed about 5 times its real cost; for Claude it priced cache writes that are kept for an hour at the 5-minute price, so it showed less. The footer now prices each call from the tokens its response reported, as the Observe page does, when the request log holds every call of the Session. Otherwise it shows droid's figure, as before. The popover says which one it shows, and droid's figure when the two differ.
- The Key Pool's request log now records OpenAI's cache writes and Claude's hour-long cache writes, and prices them as Factory does. GPT requests were about 10% under their cost on the Observe page, and Claude requests with hour-long cache writes were under theirs too. Requests recorded before this version keep their old figures.
## 1.95.1 - 2026-11-11

### Fixed

- Some models sometimes write their reasoning into the reply inside `<thinking>…</thinking>` tags instead of sending it as reasoning. The desktop app and the Phone App now show this text as a collapsed Reasoning section, and the rest of the reply stays as usual. Tags that appear later in a reply, or in your own messages, are left as text.

## 1.95.0 - 2026-11-11

### Added

- Droi reads model prices and billing pools from the droid it runs. Once for each droid build, it asks that droid for its model list: each model's credit multipliers, promotions and billing pool. A model that a newer droid adds, such as Gemini 4 Carbon, is priced on the Observe page as soon as Droi runs that droid, without a new Droi release.

### Changed

- Request-log Credits on the Observe page now include the promotion that was running at the time of each request, as droid counts it. A model that droid does not list still uses Droi's own weights, without promotions.
- The Key Pool sends a model to a key's Core pool when droid's model list puts it there. Models that were missing from Droi's own list, such as Kimi K3.1 Pro, MiniMax M3.1 Flash, DeepSeek V4.1 Flash 1017 and Mistral Large 4, can now use Core quota.
- The Session footer shows Credits in a short form, such as 6.13M Credits. Its popover keeps the exact numbers and says that they are already counted at each model's multiplier and promotion, which is how the quota counts them.

### Fixed

- Gemini 4 Carbon requests no longer show as unpriced.
## 1.94.0 - 2026-11-10

### Added

- The Session footer shows Credits reported by the Daemon, with the Session's own total and its total including subagents shown separately. Click to see the most recent completed turn observed in this window, its subagents' Credits and when it was recorded. This works without the Key Pool.

### Changed

- Observability names request-log Credits as estimates and says they use bundled model weights without promotions. These estimates stay separate from the Daemon's lifetime Session totals.

### Fixed

- Fable 5.2 requests no longer show as unpriced. Existing request records can also be estimated, using Droid 1.7.0's input, output and cache weights rather than Fable 5.1's.
- Unknown model versions and Fast variants no longer borrow a base model's price just because their IDs begin the same way.

## 1.93.0 - 2026-11-09

### Added

- Settings → General → Sidebar has a Show Workstreams switch, on by default. Turned off, the sidebar has no Workstreams group, no New Workstream button and no orchestrator rows; the Workstreams themselves keep running.
- Replies show GitHub's alerts (`> [!NOTE]`, `[!TIP]`, `[!IMPORTANT]`, `[!WARNING]`, `[!CAUTION]`) as boxes with their icons and colors, also while the reply streams in.

### Changed

- Droi is built on MyGo 0.8.3. While another window is in front, the controls MyGo draws in the accent color turn gray, as other Mac apps do. Korean text breaks lines between words.

### Fixed

- A long session no longer slows Droi down or keeps its memory. Read back to its start, a session of 27,000 messages took 20 seconds to load and then cost 17 MB of work on every frame, 170 ms for every tool call its agent made, and 220 ms for every step of a scroll; it now loads in 2 seconds, a frame costs well under a millisecond, a tool call about 10 ms, and a scroll step about 12 ms. Once you scroll back to the latest messages or open another session, Droi lets go of the older messages it read: in the same test, 227 MB stayed in use after leaving the session, and now 12 MB does.
- MyGo 0.8.3 frees the GPU memory of animations on macOS: an app that animated for a long time could grow past 1.5 GB. Droi animates while an agent works.
- A session read back to the middle no longer lets go of what you read when you open another one, unless it holds more than 2,000 messages; you come back to where you were.

## 1.92.0 - 2026-11-06

### Added

- Workstreams look and work like Factory's (ADR 0037). A Workstream is its orchestrator's page. The sidebar has a Workstreams group (Beta) above your projects, with a row for each Workstream: its symbol, name, when you last used it, and how many of its agents wait on you or work. The page has a tab bar with the orchestrator first and a tab for each agent you open, which Droi keeps for each Workstream. Beside the page, a panel you can drag wider lists the agents as Waiting on you, Working, Idle and Archived (each group folds, and an agent Droi is still starting has a row of its own) and the files in the Workstream's shared folder. In a narrow window the panel opens over the page.
- Over the message box, the page names the agent that has waited longest with a View Agent button, and counts the agents at work. The orchestrator's message box says who you are talking to.
- New Workstream asks for a symbol, a name and a folder, and shows the folder's branch. You say what to do in the orchestrator's session, which greets you. Workstream settings change the name, the symbol, the orchestrator's model and the agents' model, which says what it inherits.
- The tools of a Workstream read as what they did in the conversation: an agent started, a message sent, the agents listed, an agent's report. Several in a row make a group such as "Started 2 of 3 agents", also when a Script made the calls, and a message from an agent is a card that opens to its report.
- An agent that can use only Direct tools wears a Direct mark when this device would give it Script, which says why. In Workstream settings, a model that is not on the list of models that may use Script says so and offers Allow Script on this computer.

### Changed

- The Workstreams page and the page of each Workstream are gone; the sidebar group and the orchestrator's page take their place. New Workstream no longer asks for a goal or a model.
- Droi's own sessions (orchestrators, agents and automation runs) start in Direct when this device's tool calls are set to Direct. Settings → Tool calls now says that droid gives Script only to the models Factory lists, and that a model added to Script models takes effect within a few minutes, without restarting droid. A session keeps its tool mode until its model changes.
- The message box on a Workstream's page keeps its settings on one row beside the panel, shown as icons.
- For apps built on Droi (ADR 0029): the Gateway answers `GET /script-models` (`Options.ScriptModels`) and `POST /workstreams/edit` (the optional `gateway.WorkstreamEditor`), and a Workstream carries `symbol`, `starting`, `orchestratorToolMode` and `orchestratorScriptCapable`, and each agent `toolMode`, `toolModeModel`, `scriptCapable` and `lastActivityAt`. A new Workstream's `goal` is optional and `symbol` is new. `app.Config.WorkstreamsChanged` and `hostrun.Services.OnWorkstreamsChanged` tell the window when the Host's records change. All new fields are optional, so older clients still work.

### Fixed

- The sidebar showed late that a Workstream agent had started, or that it waited for you: up to 15 seconds for an agent the session list did not have yet, 4 seconds for one already at work when Droi started, and 45 seconds for a question it asked as its turn ended. It now shows each within a couple of seconds.
- A Workstream agent that worked again after reporting "done" kept showing as done. The agents list shows what an agent is doing, not what it last reported.
- Workstream agents did not use Script, and nothing said why: droid gives Script only to models on Factory's list, plus those added in Settings → Script models. An agent now shows a Direct mark that explains this, and Workstream settings offer to add the agents' model.

## 1.91.1 - 2026-11-06

### Fixed

- Droi no longer quits when an automation run ends while its session is open. The Host closes a run's session once its turn ends, and the window then drew the page of a session it no longer had. The page now stays and loads the session again, so it takes the next message.

## 1.91.0 - 2026-11-06

### Added

- Droi runs automations itself (ADR 0035). An automation is kept in Droi's data and the Host runs it on this computer, so Factory's sync no longer pauses one it counts as missed. Schedules are five-field cron expressions or presets in this computer's time, and stay put across a daylight-saving change. Each run is a new session with the automation's model, reasoning effort and permissions: Don't ask, or an autonomy level, where a run that needs approval waits in its session until you answer. Runs missed while Droi was not running make one catch-up run, a second run never starts while one works, and the computer stays awake while a run works. The window of another computer manages its automations through the Gateway.
- The Automations page lists the Factory automations on this computer, with Move to Droi. Moving copies the automation's folder with its files, turns its UTC schedule into this computer's time and deletes it from Factory's automations; its earlier runs stay on its page. One that posts into an existing session, or whose schedule Factory never ran, stays in Factory, and the page says why.
- Droid can list, create, edit, pause and run Droi's automations with tools. One it creates asks before tools above High autonomy, and a tool cannot change the prompt, folder or model of an automation that runs without asking. Sessions no longer get Factory's own automation tools, so Droid does not make an automation that syncs.
- Workstreams (ADR 0036). New workstream starts an orchestrator session in a workspace with a goal. The orchestrator splits the work among agents: each has its own session and its own worktree on a `droid/<name>` branch, and reports back when it is done, blocked, or has news; when an agent's turn ends without a report, Droi tells the orchestrator. The Workstreams page groups a Workstream's agents as Waiting on you, Working, Idle and Archived, with each one's branch and last report. One agent model and reasoning effort serve each Workstream (by default the orchestrator's); a change applies before each agent's next turn, except for an agent whose model you changed in its own session. Archiving a Workstream deletes the worktrees without changes and names the ones it keeps.
- The sidebar has a Workstreams row with the number of agents waiting on you. Agents leave the session list, the orchestrator moves up while one of its agents waits or works, and a Workstream's sessions link to its page from their header. After a `/handoff` in an orchestrator or an agent, the Workstream goes on in the new session.
- The Phone App shows a Workstream on its orchestrator's row ("Workstream · 3 agents · 1 waiting"), lists the agents from the orchestrator's header as Waiting on you, Working and Idle, and links an agent back to its orchestrator.

### Changed

- The Phone App counts a queued question as waiting on you once Droid rests, also in a session the phone has not opened, and stops counting it once it is answered elsewhere.
- Memory skips automation runs and Workstream agents.
- For apps built on Droi (ADR 0029): the Gateway takes `Options.Automations` and `Options.Workstreams` (new interfaces) and hides the tools of `Options.DisabledTools` from Client sessions; `host.FactoryAppRunning` is gone, since the Factory App's Daemon no longer runs Droi's automations.

## 1.90.0 - 2026-11-03

### Added

- Droi works with droid 1.2.0. When droid 1.2 asks with Claude Code's question shape (Anthropic models, as Factory turns it on), each option of the question card says what it means, under the option, on the computer and on the Phone App. Before, the card showed the option names alone.
- An automation run whose outcome someone changed says who changed it ("changed by …") next to the changed outcome, and its tooltip names the recorded outcome and the reason given.

### Changed

- The Go SDK is droid-sdk-go 0.5.0, which reads what droid 1.2 adds: option descriptions, the older messages of a Session started from another one's history, and a run's failure reason and changed outcome.
- Droi's droid accepts a version with build metadata, such as `1.2.0+mirror.1`, which droid 1.2's updater keeps in a release's name. Before, Droi did not offer such a version.

## 1.89.0 - 2026-11-02

### Added

- Settings → Usage and the menu bar panel show how each quota window stands against an even pace. Every Quota row has a tick where an even pace would put it, and the Usage tab says how much more or less of the window the keys in use have spent than that ("6 pts slow"). A key whose window has not started still counts as full in the bar, but it no longer hides how fast the others are spent.
- A "Before the monthly resets" card on the Usage tab reads the Standard pool's running months: how much of their time and quota is gone, the spend a day that uses what they hold before they reset, and how the last 7 days' average compares. When it is slower, the card says how much is lost at the resets and how much faster to go; when it is faster, when the months run out and how much to slow down. The menu bar panel shows the same in one line.

### Fixed

- The Usage tab shows a model request as failed when Factory answered 200 but then ended the stream with a failure, such as OpenAI's `response.failed` or a mid-stream error from Anthropic. It said such a request had succeeded, with no tokens. The request's status now says `stream_failed`, with the code and message the stream gave, when it gave one.

## 1.88.0 - 2026-11-02

### Added

- You can resize the sidebar: drag its right edge, from 180 to 480 px. Droi keeps the width for the next launch, and Settings' list of sections has the same width. A double click on the edge restores the default width. When the edge has the focus, the Left and Right arrow keys move it.
- An app built on Droi can turn on About's "Install updates automatically" for its users (`Presets.AutoUpdate`, ADR 0029). It applies wherever the user has not set the switch, including existing installs; once a user sets the switch, their setting stays. Droi itself still asks before it updates.

## 1.87.1 - 2026-10-31

### Fixed

- The Phone App connects to the computer again. Since 1.85.0 it said "Can't reach" the computer although Remote Access worked: 1.85.0's droid SDK uses a part of the cancel signal that the iPhone's JavaScript engine does not have, so every connection failed before it started. The Phone App now adds that part itself.

## 1.87.0 - 2026-10-31

### Changed

- A table in a reply that is wider than the text grows past the text column, up to the room in the transcript, and stays centered on the text. If it still does not fit, its longest columns wrap sooner. Only a table with many columns in a narrow window still scrolls sideways, and then a fade at its edge shows that more is there. The text keeps its width, so lines stay easy to read.

## 1.86.0 - 2026-10-31

### Added

- An app built on Droi can answer a tool call of its MCP servers with a structured result (MCP's `structuredContent`) next to its text (ADR 0029). A tool that declares an output schema needs one, and a Script then reads the result as an object. Droi itself looks and works as before.

## 1.85.1 - 2026-10-31

### Fixed

- The Phone App no longer quits as soon as it opens. 1.85.0's droid SDK loaded a cryptography library that the iPhone's JavaScript engine cannot run. The Phone App does not need it, so it no longer loads it.

## 1.85.0 - 2026-10-31

### Added

- Droid's queued questions (droid 1.1) sit above the composer, which stays usable: you can keep typing, and Escape still stops the turn. A queued question counts as needing input only once Droid rests, and its answers show in the transcript as one card. You can fold a question or dismiss it.
- The background tasks list has Stop for each command droid runs in the background (droid 1.0 or newer), also for a Session on another computer. The list also shows a command whose start is older than the messages Droi loaded.
- While droid retries a model request, the session's activity row says "Retrying the model request (attempt N)…", so a retry no longer looks like a hang. This happens, for example, when the Key Pool moves to another key.
- A Session started from an approved spec shows the plan as a folded "Approved plan" card instead of the long first message.

### Changed

- Droi's Memory Server is now named `memory`. Sessions from before still show their `droi-memory` calls. A `memory` server in your own `mcp.json` stays yours.
- When Droi stops or restarts the Daemon, it waits up to 12 seconds (before, 3) so that droid can save its work. On Windows Droi asks the Daemon to stop instead of ending it at once.
- A custom model whose id names no company shows the brand of the model it behaves like.
- The Phone App runs on Factory's droid SDK 0.10.0. Opening a Session on the phone no longer cancels a permission request that the phone cannot read: the request waits for a Client that can answer it.

### Fixed

- After the connection to the Daemon drops, a queued message is no longer lost or sent twice. Droi keeps it and checks the Daemon's queue when it connects again. Messages show in the order the Daemon stored them.
- A WaitForScript row says "stopped" when the model stopped a Script and "checked" when it only checked on one. Before, it always said "continued".
- A subagent's card shows that it ended as soon as droid 1.1 says so in the parent Session.
## 1.84.0 - 2026-10-30

### Changed

- The Key Pool runs Factory's own droid, unchanged, instead of a patched one (ADR 0033). Droi downloads Factory's newest droid (or copies yours when it is the same build), checks on this computer that its key hook works in it, and starts the Daemon with the hook. A new droid works the day Factory ships it: there are no recipes to wait for. If you used the Key Pool before, Droi moves to the new droid on its own the first time it starts.
- The Usage tab knows each key's Factory plan. A key shows Pro, Plus, Max or Ultra next to it, and a Plus key's quota counts as 5 Pro keys', a Max key's as 10 and an Ultra key's as 100: in the totals, the averages, the credits, how long the pool lasts and how many waiting keys start a day.

### Fixed

- A model request can no longer be billed to your signed-in account while the Key Pool is on. If the key hook did not load, the Daemon stops and says why, and the Key Pool's proxy refuses any model request that does not carry one of its keys.
- When Factory rejects a Key Pool key, droid no longer says that your login has expired. In Automatic mode Droi moves to another key and the request is retried; in Manual mode the session says which key was rejected.
- On Windows, switching keys while a session runs no longer fails now and then with "Access is denied".

## 1.83.0 - 2026-10-30

### Added

- An app built on Droi can show a shorter name in the sidebar's top row than its full name (ADR 0029). The window title, the menus and the texts keep the full name. Droi itself looks as before.

## 1.82.0 - 2026-10-30

### Added

- An app built on Droi can give single tools of its MCP servers an autonomy level of their own, over the server's (ADR 0029): a server whose tools run without asking can still have a Session ask before each call of one of them, such as a tool that runs a deploy. Droi itself looks and works as before.
## 1.81.1 - 2026-10-30

### Fixed

- Opening an archived Session no longer shows "droid: session not found", including a Memory Session opened from Settings → Memory. droid 1.0 refuses to load an archived Session, so Droi now unarchives it, loads it and archives it again: the Session opens and stays archived.
- A Memory Session no longer runs a skill that its material names. When a Session or the Memory Summary mentioned a skill as `/name`, such as `/retro`, droid 1.0 activated that skill in the Memory Session and told the model to follow it.
## 1.81.0 - 2026-10-30

### Changed

- Droi runs on MyGo 0.7.3. On Windows, a window that is hidden or off screen no longer holds the app up for a second on each frame, and resizing a window no longer shows its content magnified and cut off. On macOS, an update keeps a single Dock icon, Cmd-Q always quits, and a dialog opened by a click shows at once. Spinners and pulses redraw only themselves.
- Droi's own requests follow the proxy set in the system's settings, PAC files included, as a browser does: downloads of droid and the Patched Droid's recipes, the Factory sign-in and usage, the Key Pool's usage reads and the Patched Droid's model requests. Before, only `HTTP_PROXY` and `HTTPS_PROXY` reached them. A proxy set in those variables still wins.
- The Autonomy select and every select in Settings open as menus. Up and Down move through the options, Enter chooses one, Escape closes the menu, and typing a letter jumps to an option. A dot marks the current choice.
- The pulses move 30 times a second. On a Mac with a ProMotion display, the display then refreshes less often while nothing else moves.
- The release's files have new names: `droi-<version>.dmg` for macOS and `droi-setup-<version>-amd64.exe` for Windows. Installed apps update as before.
## 1.80.0 - 2026-10-30

### Changed

- The model picker opens on your favorites when you have starred models the Daemon offers. Click the star in the picker's rail to see every model. A Session on a Magpie model still opens on the Magpie tab.

### Fixed

- The sidebar's search no longer lists Droi's own Memory Sessions, such as "Memory: update the Memory Summary". The Daemon's search found them in their messages.
- The search box's icons sit in the middle of the box at both densities. At Comfortable they were 2 pixels too high.
## 1.79.0 - 2026-10-30

### Added

- An app built on Droi can preset what new Sessions start with: Session Defaults such as the model, the reasoning effort and the compaction limit, and the tool mode (ADR 0029). The window gives them to the computer's Daemon the first time it connects, once for each version of the presets, so what you change in Settings afterwards stays. Droi itself sets none.

### Fixed

- With no Workspace at all, as on a new install or an app built on Droi with a Factory home of its own, the New session page starts without a project instead of waiting for one to be chosen, so you can type at once.

## 1.78.0 - 2026-10-30

### Added

- An app built on Droi can start background work of its own once the Host has started, in the window and in `<app> host` alike, such as keeping the Factory API key it handed the Host current. It can download the Patched Droid's recipes and Factory's droid builds from a mirror of its own, for networks where GitHub or Factory's downloads are slow; the recipes are still checked against Droi's key. An app that puts keys of its own in the Key Pool can find them again by the id the pool gives them (ADR 0029). Droi itself looks and works as before.

## 1.77.0 - 2026-10-29

### Added

- The sidebar can list Sessions by time. Sort → View → By time shows one list: the Sessions that are working or have a result you have not seen under Right now, then Today, Yesterday and Earlier, each row naming its Workspace. By workspace stays the default. The Phone App lists the Sessions the way the computer's window does.

### Changed

- The list dates a Session by the last message you sent it, from the window or the phone, instead of by the time its file last changed. Opening an old Session, a hook run or a step of a turn no longer moves it, Loops and Automation runs do not move it either, and a Session keeps its place after a restart. The first time it starts, Droi reads from each transcript when you last wrote in it, in the background: about 5,000 Sessions take a few seconds (ADR 0032).
- Inside a group, a Session that is working or waits for an answer comes first, then one with a result you have not seen, then the rest by when you last wrote in them. An old Session with news no longer hides behind "Show older" or among the older Workspaces.
- Unread marks are the computer's, so every Client shows the same ones: a Session you read in the window is read on the phone, and the other way round.
- While the pointer is over the sidebar's list, the rows stay where they are, so a row cannot move just before you click it. They take their new places once the pointer leaves the list.

## 1.76.1 - 2026-10-28

### Fixed

- The Key Pool moves droid onto a key whose Standard month ends within 7 days. Before, droid stayed on the key it was using until one of that key's windows was full, so on a light day another key's month could end with quota left. On one computer, 30.1M credits were at risk this way. Droid now changes to the key whose month ends first, as long as that key's 5-hour window is not nearly full. Otherwise it keeps its key as before.
- Settings → Usage → Expiring counts only the keys it lists in "Use at least … a day to lose none". The figure used to cover every running month up to 30 days out. It showed 64.9M a day next to a single key that needed 8.26M a day.
- When updating the Patched Droid restarts the Daemon, the Memory Summary tries again on the next pass instead of waiting an hour, and a Session Summary that was cut off does not count as a failure.

## 1.76.0 - 2026-10-27

### Changed

- Memory looks after itself. Droi now summarizes each Session once it has been left for six hours and folds those summaries into one short Memory Summary, under 10,000 bytes, that every new Session starts with: who you are, how you like to work, and pointers to recent work by project. Droid saves something itself only when you ask it to remember, forget or correct it. There is nothing to consolidate, no size limit that refuses a write, and no corner card asking you to tidy up (ADR 0031).
- The first time it runs, Memory brings in what the earlier Memory kept: your corrections and preferences as notes that stay until you remove them, and everything else as summaries that age out unless a Session reads them. `memory.sqlite` is left as it was, so an older Droi still finds it.
- Settings → Memory has two models, one that summarizes Sessions and one that keeps the Memory Summary. Both default to Claude Haiku 5.5 instead of GLM 5.3 Flash: compared on real Sessions with Gemini 3.8 Flash, DeepSeek V4.1 Flash and GPT-6 Luna, it kept the most of what you said, and it costs less than GLM 5.3 Flash. It shows the Memory Summary's size and when it was updated, how many Sessions wait, and the last failure, and Update now takes the Sessions left for ten minutes. It lists the latest Memory Sessions, and each opens like any other Session.

### Removed

- Project and Global Memory, topics, categories, the consolidate buttons and Memory's corner cards. Droid's `memory_add`, `memory_replace` and `memory_remove` give way to `memory_note`, `memory_read`, `memory_list` and `memory_search`.

### Fixed

- A Session the Daemon cleaned up after it sat idle keeps its speed and context meters under the composer. They went away until the next message.
- Sending a message to a Session the Daemon cleaned up no longer plays the completion sound before the message goes out. Droi now uses droid-sdk-go 0.3.1.
- The AskUser and permission cards, which stand where the composer was, have the composer's white instead of a faint grey.

## 1.75.0 - 2026-10-26

### Added

- An app built on Droi can sign its people in its own way, such as with the company's single sign-on: its own page takes the place of "Sign in with Factory" until it hands the Host a Factory API key. It can also run the Daemon on a Factory home of its own, so a droid CLI signed in on the same computer does not take the place of that key and the app's Sessions and settings stay apart, and it can leave Droi's Settings sections out, such as Account (ADR 0029). Droi itself looks and works as before.

## 1.74.0 - 2026-10-26

### Added

- Global Memory has topics. A fact about one subject outside any project, such as a service you run, a client, a home network or a hobby, is filed under a topic: Droid finds it by search instead of being shown it in every Session, and every Session starts with one line naming the topics. The first time Memory work runs after this update, Droi sorts the Global Memory into topics once, after a backup of the database, without changing or removing an entry, and a corner card says so. Settings → Memory shows the core, its corrections against their budget, and the largest topics.

### Changed

- A Session is shown the corrections of the Global Memory's core within 3,000 characters of their own, and the Project Memory's within their own 2,000, instead of 2,000 shared. On one heavy user's Memory, all 13 corrections of the core now reach a Session, where 8 of 23 did before.
- Consolidating the Global Memory looks at its core with every category together, then at each topic, so the same fact saved as a preference and as a correction becomes one entry. It never moves a correction or a preference to a project, and moves another entry only to a project the entry names.
- A chat without a project can save what it is about, under a topic.
- Memory Sessions ask the model for low reasoning effort, so a model that defaults to high, such as Gemini 3.8 Flash, answers in seconds instead of thinking for minutes.
## 1.73.4 - 2026-10-26

### Changed

- An automation's page shows only the first four lines of a long prompt, so its runs stay in view. Show full prompt opens the rest, and Show less folds it again.
- The Phone App rounds its corners as the desktop app does: the composer's card is 18px again, cards, bubbles and pictures 12, a tool's detail 10 and a control 8, and every border is a full pixel instead of a mix of hairlines. Its text sizes and touch targets are unchanged.

## 1.73.3 - 2026-10-26

### Fixed

- On some Macs, letters drawn next to a small rounded shape lost pieces, as the composer's MCP label beside its status dot did. Droi now uses MyGo 0.6.4, whose Metal renderer fixes this.
- On macOS, Droi no longer starts the AutoFill helper process, which used CPU and could make scrolling stall.
- In Chinese text, each character counts as its own word: deleting a word, moving by words and double-click selection in the composer no longer take a whole clause.
- On Windows, short labels, such as a four-character Chinese button, are no longer cut off with an ellipsis.

## 1.73.2 - 2026-10-26

### Fixed

- Settings → Usage → Observability estimates Credits for every model the requests went to, not only Opus 5.5, Fable 5.1, Sonnet 5.5 and Haiku 4.5: DeepSeek, GLM, GPT-6, Opus 5, Haiku 5.5, Kimi K3, Gemini, Qwen and Muse Spark have Factory's weights now, so the 4813 calls of the last 30 days that showed as Unpriced have a number. Only image models, which have no chat price, stay unpriced.
- Credits count a Sonnet 5.5 cache read at Factory's current price: its cache-read multiplier is 0.05 of an input token, not 0.1, so its credits fall by about 11% and match the CLI's own count.

## 1.73.1 - 2026-10-25

### Changed

- The reasoning effort names stay in English in every language: Off, Low, Medium, High, Extra high and Max. They are the Daemon's own names for the levels, and the Chinese app showed them translated.

## 1.73.0 - 2026-10-24

### Added

- Another app can now be built on Droi: the same window and Host under its own name, port and mark, with MCP servers and hooks of its own for the Daemon, words added to the System Prompt, MCP servers inside its own executable, pages in the sidebar under Automations, Settings sections, and its own way to show a tool's results or a json-render element. It runs Droi's `droiapp.Run` with its brand and extensions, and takes each Droi release with a new tag of the Go module (ADR 0029). Droi itself looks and works as before.

## 1.72.1 - 2026-10-24

### Fixed

- On macOS, Droi keeps Full Disk Access and the other permissions macOS grants it after an update. Every release is now signed with the same certificate, so macOS sees each version as the same app; before, each update was a new app to macOS and lost them. Grant them once more after updating to this version, and they stay from then on.

## 1.72.0 - 2026-10-24
### Added

- Settings → Session defaults → Tool calls has Script models. Factory lists the models whose Sessions may use Script, and a model it does not list yet, such as DeepSeek V4.1 Flash 1017, silently ran in Direct whatever the Session asked for. A model added here can use Script too: with the Key Pool on, Droi adds it to the feature flags droid reads and leaves every other flag as Factory sent it. Restart the Daemon in Advanced to apply it to new Sessions.

## 1.71.0 - 2026-10-24

### Added

- With the Key Pool on, Settings → About has a row for Droi's droid. Check for updates looks for a newer Droi's droid at once, instead of waiting for the hourly check, and says whether it is up to date or why it could not check. Once a newer one is available, the button updates to it; updating restarts the Daemon, which interrupts running sessions.

### Changed

- The Key Pool group in Settings → Advanced no longer has the line under it about which requests use the Key Pool's keys.

## 1.70.1 - 2026-10-23

### Changed

- Settings → Usage → Observability: the trend and the heat map, and the chart of the last 14 days on Keys and quota, have an axis with round values and lines across, and the dates or hours sit under their bars. Pointing at a bar or a cell shows what it holds at once: the trend's card lists each model's part. A line above the trend says what it counts and in what unit; Speed is now Output speed, in token/s.
- The model and type filters above the request list, and the bordered buttons of Settings → Usage, have the same rounded corners and height as the tabs. Chinese text writes Credits with a capital C.

### Fixed

- In the breakdown, a second click on the model or type in force lists every request again. The row in force stays the one the list is filtered by when you switch the period or the grouping; before, it could highlight another model. The page no longer shows the last period's numbers when you switch periods quickly.
- A chosen row of the breakdown or the request list keeps its text readable, and after you close a request's details a click on the same row opens them again.
- The line beside the period says the number of requests in the whole log, not in the period.

## 1.70.0 - 2026-10-23

### Added

- Settings → Usage has an Observability tab in place of Requests. For today, the last 7 or 30 days, or everything, it shows how many model requests the Key Pool sent, how many failed or switched keys, the tokens with the share read from the cache, the credits they cost and the output speed. A chart shows them hour by hour or day by day, split among the five models used most; a heat map shows them by weekday and hour; and a table breaks them down by model, key, type (model request, cache warming, key start) or session. Below, the newest requests can be filtered by model, type or failure, and a click on one shows everything recorded about it. Credits are estimates and count only Opus 5.5, Fable 5.1, Sonnet 5.5 and Haiku 4.5; requests to other models are counted as unpriced. Sessions count only requests that name their session, which older records do not.

## 1.69.0 - 2026-10-23

### Added

- With the Key Pool on, Droi can start waiting keys on a schedule. A key's monthly quota counts from its first request, so a key you add waits until a request uses it. Turn on Settings → Usage → Waiting keys → Start on a schedule, and from 8:00 each day Droi starts up to two waiting keys with a one-token Haiku request, also on days you send none. The section shows how many keys started today and how many still wait, and the event log lists each start. It is off by default; off, a waiting key starts on the next request, as before.

### Changed

- Some Chinese text about the model speed and the Key Pool is shorter and reads more naturally.

## 1.68.1 - 2026-10-23

### Fixed

- With the Key Pool on, the speed under the message box now works for Gemini models too. Before, the Key Pool could not read Gemini's replies: their tokens, time to the first token and speed were missing, and the speed stayed on an old estimate.
- The live speed waits a second after the first token before it shows. Before, the first half second often showed about twice the real speed.

## 1.68.0 - 2026-10-23

### Added

- With the Key Pool on, a ring beside Settings in the sidebar shows how much of the monthly quota the keys have left: green, amber under 30% and red under 10%. Click it to open Settings → Usage.

### Changed

- With the Key Pool on, the speed under the message box shows what the Key Pool measured on each model call, and it updates every half second while the model writes. Click it to see the call under way, the last call and the whole session: the model and key, time to the first token, speed, input tokens with the share read from the prompt cache, output tokens with the reasoning, cache written, and time. An Open Usage link at the bottom opens Settings → Usage. Without the Key Pool, it shows what it showed before.

## 1.67.1 - 2026-10-23

### Fixed

- Clicking the sidebar's search right after you open a session no longer loses the focus to the message box, so what you type goes into the search.

## 1.67.0 - 2026-10-23

### Added

- The Key Pool's quota can show in the menu bar (on Windows, in the notification area): a gauge with the share of quota left, and a click opens a panel with each key's quota, today's use and how long the keys last. Turn it on with Settings → Advanced → Show usage in the menu bar. It is off by default and shows only while the Key Pool is on.

### Changed

- Settings → Usage: the tabs that are not selected are darker, so they read as tabs; the event log names its events in words; and the Today line no longer overlaps its note in a narrow window.

## 1.66.0 - 2026-10-23
### Added

- The Key Pool: model requests can use Factory API keys you add instead of your signed-in account, while every other request keeps using the account. Turn it on with Settings → Advanced → Use the Key Pool. The first time, Droi downloads Droi's droid (about 300 MB), a copy of droid that only it runs; the droid you run yourself is not changed. Turning the Key Pool on or off restarts the background service, which interrupts running sessions. It works on macOS and 64-bit Windows, and not while a Factory API base URL is set.
- While the Key Pool is on, Settings has a Usage tab. It lists the keys with the quota each has left, adds and removes keys, and switches between them, either on its own (when a key runs out, the next request uses another) or by hand. It also shows how much quota the keys use each day, how long they last, and the model requests sent through the pool.
- Droi's droid does not update itself. When a newer one is available, the card in the corner offers to update it.

### Changed

- The update card's buttons are smaller: Update and Details sit side by side, Skip this version is a quiet link below them, and a line under the title says which version is installed.

## 1.65.0 - 2026-10-23

### Changed

- The Phone App's Session list follows the computer it is connected to. It shows the computer's pinned Sessions and Workspaces under Pinned, then the rest of the Workspaces in the order the computer's sidebar shows them (the ones unused for a month behind Show N older workspaces), and Recents last; Automation runs are left out, as on the computer. Pinning or unpinning on the phone pins or unpins on the computer too. Before, the phone kept its own pins and ordered the list on its own, without a Pinned section.
- The Phone App's Session list is on a white page instead of a grey one, with a borderless search box, folder icons on the Workspace headers, and each Session's message count and how long ago it changed on a second line, as in the computer's sidebar.

## 1.64.2 - 2026-10-22

### Changed

- Droi asks before it updates. When it finds a new version, the card in the corner offers Update, Details and Skip this version, and nothing downloads until you choose Update; once the update is installed, Droi waits for you to click Restart now. Before, it downloaded every update on its own and restarted into it while you were away. To have it do that again, turn on Settings → About → Install updates automatically. Versions before this one still install it on their own.

## 1.64.1 - 2026-10-22

### Changed

- The open session in the sidebar is a grey row again, a shade darker than in 1.63, instead of the white row with a shadow 1.64.0 gave it, which stood out too much. A row under the pointer is a lighter grey, so the two read apart.

## 1.64.0 - 2026-10-22

### Added

- The sidebar's search finds workspaces too. Workspaces whose name has the words you type are listed first, with their sessions, as the sidebar shows them; the sessions the search found follow. Before, it found only sessions.

### Changed

- The sidebar is easier to read. Workspace names are dark instead of grey and a little larger, section titles such as "Workspaces" are no longer faded, and the sidebar is a lighter grey. The open session is a white row with a soft shadow instead of a faint grey one.
- The Reasoning and Tools choices in the model picker, and the choices in Automations' schedule, show clearly which one is picked: the picked one is a white face with a shadow on a darker groove. Before, the two were nearly the same colour.

## 1.63.2 - 2026-10-22

### Fixed

- Signing in with a Factory account that has an organization works even when the browser sign-in hands Droi a login without it. Before, Factory and the background service turned such a login down ("User not affiliated with an organization"), Settings said usage was unavailable with status 401, and signing out and in again did not help. Droi now asks Factory for the account's organization and signs in to it, as droid does; adding an account does the same.
- Droi records the account's Factory organization for droid where droid expects it. Before, it recorded the sign-in service's id there, and Factory answered usage requests that carried it with 403.
- When the background service turns the login down, Droi waits before trying again, a second at first and up to half a minute. Before, it tried thousands of times a second, and droid's log grew by about 140 MB a minute.

## 1.63.1 - 2026-10-22

### Changed

- Simplified Chinese and English wording in Settings, Memory, Automations, MCP servers and connection notices is shorter and more direct, and uses consistent terms across the desktop and Phone apps. On the New session page and in Hourly automations, the Chinese lines around the workspace and minute pickers read as one sentence again.

## 1.63.0 - 2026-10-22

### Changed

- Opening another signed-in account's session opens it under the account in use, with no switch. Droi moves the session, with its subagents and the sessions before and after its compactions, to the account in use; opened later under the first account, it moves back. droid opens a session only under the organization it belongs to, so a moved session belongs to the new one, and with cloud session sync on its later turns sync there. When a session cannot be moved, for example because its transcript is not on this computer, Droi says why and offers the switch as before.

### Fixed

- On the New session page, a command or skill picked from the `/` menu shows as a tag in front of the message, as in a session. Before, it stayed plain text in the message.
## 1.62.2 - 2026-10-21

### Changed

- While Droid thinks, the activity row shows five bars rising and falling in a wave. Before, it was an orbit turning around a dot, which looked like the spinners of a running tool.
## 1.62.1 - 2026-10-21

### Changed

- The switch between computers is now the Droi row at the top of the sidebar. It names the computer the window shows; click it to switch or to manage computers. Before, it sat in the title bar beside the sidebar button. It is in the sidebar of a narrow window too.

### Fixed

- Settings' list of sections is as wide as the sidebar, so opening Settings and going back no longer changes its width. Before, the two differed when Text size or zoom was not the default.
- The spinners on screen turn together. Before, each started its turn when it appeared, so a running tool, its group and the activity row pointed different ways.
## 1.62.0 - 2026-10-21

### Changed

- Droi now runs on MyGo 0.6. The window redraws only what changed and lays out again only what moved, so a Session at work costs less to draw, and on a Mac a window that is hidden or covered draws nothing. The mouse wheel scrolls smoothly.
- The activity row under a conversation shows at a glance what Droid is doing: an orbit while it thinks, dots that light up in turn while it answers, a turning arc while a tool runs, a ripple while it waits for your approval and folding arcs while it compacts. The other spinners, and the waits for the Daemon, another computer and the browser sign-in, use MyGo's loading indicators too.

### Fixed

- On Windows, the menu shortcuts work in the window. Before, Ctrl+N, Ctrl+,, Ctrl+B, Ctrl+J and zoom did nothing.
- On Windows, opening Droi while it already runs brings its window to the front.
- Starting a Session from New session no longer opens a second, unused draft Session and Scratch folder just before the Session shows.

## 1.61.1 - 2026-10-21

### Fixed

- The choices on Droid's question card look like controls again. Each option has a border, a radio button or a check box in front, and turns blue once picked; the field for your own answer has a border too. Before, they were white on the white card and read as plain text.
- Other boxes that had blended into the white since 1.60 stand out again: a permission's command, a Script's calls, the question counter, the note field on a Spec, the facts in the worktree dialog and the note on another account's session. "Keep planning" on a Spec is a framed button.

## 1.61.0 - 2026-10-21

### Added

- Settings → General → Density. Comfortable, the default, brings back 1.59's sizes: 14px text, a 15px conversation and 32px rows and buttons. Compact keeps 1.60's smaller ones, to fit more on the screen. Text size still scales either.

### Changed

- Text, borders and fields are easier to read again. Text is darker, borders and the edges of fields, the composer, the todo bar and menus are about as strong as in 1.59, and inline code has its colour back, in Light, Dark and Solarized Light+. On the phone too.

### Fixed

- Holding ⌘ no longer moves the Sessions in the sidebar: the ⌘1…⌘9 numbers take the place of the times without making a row taller.

## 1.60.0 - 2026-10-21

### Changed

- Droi now follows [Synara](https://github.com/Emanuele-web04/synara)'s workbench layout: a grey navigation rail beside a white reading surface, charcoal surfaces in Dark, a compact sidebar with clearer Workspace and Session hierarchy, and an inset composer. New session groups its question and input in the centre. Settings uses flat groups with subtle separators instead of filled cards. The Phone App carries the same surface hierarchy, grouped lists and inset composer while keeping its 15px body text and touch targets.
- The interface is set in the system's own font (San Francisco on a Mac, Segoe UI on Windows) and code in JetBrains Mono, which Droi now bundles. Users who had never picked a font move from Geist to the system face; Settings → Font still offers Geist. On the phone too.
- Solarized Light+ keeps its palette but is drawn in the new material: the cream page, the parchment sidebar, base01 text and Solarized's blue on the switches.
- Magpie's models have a tab of their own in the model picker, between Favorites and the brands. They share their names with the models the Daemon already offers, so the list the picker opens on, the brands' tabs and Favorites now show the Daemon's own models only. The search still reaches both lists, and a starred Magpie model stays in Favorites.

### Fixed

- A picture sent to a Magpie model that takes images now reaches the model. Before, droid dropped it with "this model does not support image inputs", because the Runtime Overlay left `noImageSupport` off and droid reads a custom model without that field as one that cannot take images.

## 1.59.0 - 2026-10-20

### Added

- Magpie models: with [Magpie](https://usemagpie.ai) running on this computer, turn on "Offer Magpie's models" in Settings → Advanced, and its models join the model picker, grouped by the company behind each model. Droi hands them to this computer's Daemon only; the `droid` CLI's settings are not changed, so the CLI and the Factory App keep their own models. The section shows whether the gateway answers and how many models it has. "Refresh" reads the list again and restarts the Daemon only when the models changed. The gateway's address defaults to `http://127.0.0.1:3425`, or `MAGPIE_BASE_URL`.
## 1.58.1 - 2026-10-20

### Fixed

- Background tasks count only the commands Droid left running in the background. A Script that is still going is no longer counted in the top-right corner or the sidebar; its row says "Still running" until it ends.
## 1.58.0 - 2026-10-20

### Added

- Background tasks show while they run. When Droid starts a command in the background, or a Script keeps running after its first answer, the top-right corner of the session counts them. Click the count to see each task and how long it has run. A command opens to the last 20 lines of its output while the Daemon runs on this computer.
- A background task's tool row says it is running in the background, or how it ended ("Finished", or the exit code when it failed) and how long it took. The exit code shows once the session is opened again.
- The sidebar marks a session that is idle but still has background tasks running, such as "1 background task running".
## 1.57.2 - 2026-10-20

### Changed

- Settings shows each account's usage as a small ring per window (5 hours, this week, this month) with the share left; hovering a ring says when it resets. "Details" opens each window's bar, share left and reset time.
- Core usage, once an account draws on it, shows its 5-hour, weekly and monthly windows too, instead of only its fullest one.

### Fixed

- Switching to an account of another organization no longer empties the sidebar of the other account's sessions. droid lists and opens only the sessions of the account in use, so Droi keeps each account's list and shows the others' sessions beside the live ones, muted and marked with their account. Opening one offers to switch to that account (asking first while sessions work) and opens it once the switch is done.

## 1.57.1 - 2026-10-20

### Changed

- Settings shows each account's usage as one line per window (5 hours, this week, this month): a bar of what is left, the share left, and when it resets, such as "Resets in 2h 15m" or "Resets in 3 days (Oct 24)". A window that has not started says "Not started". Core usage shows as a line of its own once the account uses it.
- An account's plan shows as a small badge beside its name. The renewal date is gone; a plan's end shows only within a week of it, or once it has ended.
- The account you share with droid in the terminal no longer says "droid CLI". With more than one account it says "Shared with droid in the terminal", and an organization shows only when two accounts have the same email.
- Settings' sections are grouped: Personal, Sessions, Devices and System. "Added to the system prompt" and "Scratch folder" moved from Advanced to Session defaults.
- In Chinese, Droi says 后台服务 instead of 守护进程 and 压缩上下文 instead of Compact, and several Settings descriptions are shorter and plainer.

### Fixed

- A Session default picked in Settings no longer jumps back to its old value now and then, which made picking that old value again do nothing.

## 1.57.0 - 2026-10-20

### Added

- Spec mode: Droid plans with you before it changes anything. Turn on "Spec" beside the message box, or on the New session page before you start. When the plan is ready, it shows in the conversation, and a review card takes the place of the message box: add a note for Droid, pick the autonomy the work runs at, then "Proceed", or "Keep planning" to send the plan back (your note then goes to Droid as your next message). With "New session" on, the work starts in a new session with the plan, and Droi opens it. Plans in earlier sessions show the same way, with how they were answered.
- Mermaid flowcharts and sequence diagrams in Droid's replies and plans are drawn as diagrams, in the app's colors. "Show source" shows the code, and a wide diagram scrolls sideways. Other diagram types, and a diagram with a mistake in it, stay as code.
- A long paste, of 25 lines or 4,000 characters, waits as a card next to the images instead of going into the message box, and goes out after your message. In the conversation it shows as the same card, which opens on a click. A card can go back into the message box unless one of its lines is over 10,000 characters. Drafts keep the cards, and editing a queued message brings them back.

### Fixed

- Pasting a long log or JSON no longer hangs the window. Before, a paste of 100 KB on one line took almost a second, and so did every key pressed after it.

## 1.56.13 - 2026-10-20

### Added

- Settings shows when each account's plan renews or ends: each account row says "<plan> · Renews <date>" or "Ends <date>". Within a week of the end it also shows the days left, and a plan that has ended is shown in red.

### Changed

- A permission request's answers are now one row of buttons, like a question's: "No, cancel" on the left, and on the right "Yes, and always allow …" and "Yes, allow", the main button. Before, each answer filled a row of its own.

### Fixed

- The "Both" tool mode is gone from the native app and the Phone App, because droid no longer accepts it: a session started with Both failed with "Invalid request params". Direct and Script remain. A saved Both default now reads as "Follow droid settings".
## 1.56.12 - 2026-10-20

### Added

- A permission request can be folded: click the top line of its card to hide the command and the buttons and read the conversation above it, and click it again to show them.

### Fixed

- A permission request with a long command, such as a long shell script, no longer pushes its buttons below the window. The command scrolls in its own box, so "Yes, allow" and "No, cancel" stay in reach.
## 1.56.11 - 2026-10-18

### Fixed

- On the New session page without a project ("Don't work in a project"), "/" now offers your personal and built-in skills, as it does in a project. Before, it offered only /loop. The session you start keeps the new folder the page made for it; if you leave the page without sending, the empty folder is removed.

## 1.56.10 - 2026-10-18

### Added

- An image in Droid's reply, such as a screenshot it took, can be clicked to see it enlarged, as an image attached to a message can. A click or Esc closes it.

## 1.56.9 - 2026-10-17

### Added

- A running subagent's card shows what it is doing: the tool it uses right now, such as "Read src/strings.ts", and how many tools it has used so far. The card also shows the subagent's model and, when Droid asked for one, the task size (light, medium or heavy).
- A running subagent can be stopped from its card, or from the subagents menu at the top of the session, with the small square button. Stopping the session that started it does not stop a subagent that runs in the background, so this is the way to stop one.
- TaskOutput and TaskStop lines in a session name the subagent they are about, and their arrow opens it.

### Fixed

- When Droid gives a subagent more work (resume), the new card reads "Resume Worker" (or the subagent's name), shows the run and opens its session from the start. The card of the earlier run stays done instead of showing it running again.
- Droi works out a session's subagent cards, and the subagents it has heard of before they are listed, only when they change, not on every frame it draws.

## 1.56.8 - 2026-10-16

### Added

- A question from Droid can be folded: click the top line of its card to hide the answers and read the conversation above it, and click it again to show them. What you picked stays picked.
- A session you left with an unsent message shows "Draft" with a pencil in the sidebar, until you send it. The session you are looking at does not, as its message box shows the text.

### Changed

- Every queued message can now be edited, not only one paused after Esc. The pencil takes it out of the queue and puts its text and images back in the message box. If the message went out in the meantime, it stays sent and is not put back, so it is never sent twice.

## 1.56.7 - 2026-10-16

### Changed

- The status colors (working blue, success green, attention orange, error red, and the added and removed lines of a diff) now stay within sRGB. On a Mac's own screen they are a touch less vivid, by less than most eyes can tell, and the window takes about half the graphics memory: about 50 MB less for a large window.

### Fixed

- Droi uses much less memory and some less CPU while a session works. It no longer reads every message of the open session again each time one changes, only the ones that changed. With a long working session open, Droi went from about 18 MB to about 7 MB of new memory a second, and from 57 to 25 memory cleanups a minute.
- With a pinned session, the sidebar no longer goes through every one of your sessions each time it is drawn, and Droi no longer copies the whole session list each time the window is drawn.
- On the Automations page, after Run now, Pause or Resume, the page shows the new state right away. Before, it could keep showing the old one until its next refresh.

## 1.56.6 - 2026-10-16

### Changed

- Droi now runs on MyGo 0.5.5.

### Fixed

- Droi uses about half as much CPU while a session works. Spinners, pulsing dots, the typing cursor and the bouncing dots now only paint the window again as they move, without working out the whole window each time, and they stop asking for frames when they are scrolled out of view. On a Mac with 4751 sessions and a working session open, Droi went from about 33% to about 17% of one core.

## 1.56.5 - 2026-10-16

### Fixed

- Droi uses less CPU while a session works with that session open. Its spinners, pulses and bouncing dots now move together at 24 frames a second, where before they drew about 38. Droi also no longer works out a session's subagents, or reads your sidebar settings, again on every frame. On a Mac with 4751 sessions, Droi went from about 43% to about 33% of one core while a session worked.

## 1.56.4 - 2026-10-16

### Fixed

- Droi uses much less CPU while a session works when you have thousands of sessions. The sidebar no longer reads when each session was first seen, or copies the whole session list, on every frame it draws. On Windows, with 4751 sessions, Droi went from about 15% to about 8% of one core while a session worked.

## 1.56.3 - 2026-10-15

### Fixed

- In Settings, Session defaults, the spec mode model, the summary model and the Subagent task models are picked in the same model picker as the default model, with search, brands and favorites. Its first row keeps the choice of no model of their own: Same as main, Current model or Inherit.

## 1.56.2 - 2026-10-15

### Fixed

- Typing `/` on the New session page offers `/loop`, also without a project. A `/loop` that cannot run stays on the page with the reason, instead of starting an empty session.

## 1.56.1 - 2026-10-15

### Fixed

- A session whose loops were deleted or paused while Droi was not connected to Droid lets its Droid process close again once Droi reconnects. Before, Droi kept it running until Droid restarted.
- While Droi shows another computer, it no longer keeps that computer's sessions running for their loops, because that computer's Droid keeps running after Droi closes. Droi still starts those loops again when it connects. A loop 30 minutes or more apart there waits once its session has been idle for 30 minutes.

## 1.56.0 - 2026-10-15

### Added

- Loops: a prompt Droid sends to the same session again on an interval, as droid's `/loop`. A session's loops show above its composer, with how often each runs and when it runs next; you can pause, resume or delete each one. `/loop 10m check the build` (or `/loop check the build every 10m`) starts one, `/loop stop` deletes them. Loops run while Droi runs: Droi keeps the session ready for them, and starts them again after Droi or Droid restarts.

### Changed

- Global Memory keeps to facts about you that hold in every project. When Droid saves to Global Memory, Droi reminds it to save a project's facts in that project's Memory instead, and in a chat without a project to leave out what the chat is about.
- Consolidating Global Memory moves an entry about one project to that project's Memory and removes entries about a passing topic. Consolidating any Memory also removes one-off details, such as the result of one task.
- Droi's Memory prompts update themselves when you have not edited them. Before, a prompt copied into the Memory folder stayed as it was first copied.

## 1.55.0 - 2026-10-15

### Changed

- Nothing changes in the app. Its Host, Gateway and Session view became public Go packages under `apps/native/pkg`, for another app built on them, and each release now also tags the Go module (`apps/native/v<version>`).
- The Go SDK and the Fake Daemon moved to their own repository, [droid-sdk-go](https://github.com/kkkk2323/droid-sdk-go).

## 1.54.0 - 2026-10-15

### Changed

- Droi runs on MyGo 0.5.1, and its program is about a quarter smaller.
- Replies, reasoning, a subagent's report and the release notes are drawn by MyGo's Markdown view. A reply that is still streaming shows half-written formatting as what it will become, and its words fade in (not with Reduce Motion). Code blocks show their language and a Copy button, without line numbers or a Download button; a table wider than the column scrolls sideways; a picture shows at its own size, at most as wide as the column, and as its description when it cannot be read.
- In Chinese, MyGo's own menus and controls (Undo, Cut, Copy, …) are in Chinese too.
- Enter sends everything typed, even when it comes right after the last key.
- The **Open in** menu takes the apps' icons from the system, and shows them on Windows too.

## 1.53.0 - 2026-10-14

### Removed

- The Chat Bridge for WeCom (企业微信) is gone, with Settings › Chat Bridge, the `chatBridge` block of `droi host`'s settings (now ignored) and the robot mark on Chat Sessions. Sessions it started stay as ordinary Sessions. Remembered computers and switching between them are unchanged.

## 1.52.0 - 2026-10-14

### Changed

- In a WeCom Channel, once a post has a Chat Session, later replies under it reach Droid without an @ of the robot, as in a Slack thread Factory works in; only an @ starts a Chat Session. Droid stays quiet when a reply is not meant for it, and `!new` in a reply starts over. Replies from people not on the allowlist, edits and deletions send nothing.

## 1.51.0 - 2026-10-14

### Added

- Once Droi knows another computer, the top left of the sidebar names the computer the window shows. Click it to switch to this computer or any remembered one, or to open Settings › Computer.

## 1.50.0 - 2026-10-14

### Added

- Droi remembers every computer you followed. Settings › Computer lists this computer and each remembered one; one click switches to it, with no pairing link to paste again. "Use this computer" goes back without forgetting the others, and each one can be forgotten. When a remembered computer cannot be reached, for instance because its Pairing Token was reset, Droi offers to paste a new link, forget it or use this computer.

### Changed

- Switching to another computer, or back to this one, no longer restarts Droi: the window stays open and shows the other computer's Sessions at once. A computer followed with an earlier version is kept.

## 1.49.0 - 2026-10-14

### Added

- `droi host --port N` sets the port its Gateway listens on, 41417 by default, so it can run next to another Droi Host or in a container whose published port differs. The pairing link names that port.

## 1.48.0 - 2026-10-14

### Added

- The Chat Bridge lets your team hand Droid work from WeCom (企业微信). Connect a WeCom smart robot in Settings › Chat Bridge (Bot ID, Secret, Workspace, who may talk to it, Autonomy level and model), or in the `chatBridge` block of `droi host`'s settings file; it needs no public address. @ the robot in a WeCom Channel post, or write to it directly, and Droid works in a Chat Session for that post or conversation: it reads the post and its replies, searches the Channel, opens attachments, reacts with an emoji and replies, with files and @mentions, when it decides to. Permission requests show as a button card in a direct message and as numbered options in a Channel; the first answer wins, in WeCom or in Droi. Chat Sessions carry a mark in the sidebar and the Session header, so you can follow or take over one from the window or the phone. The native README explains how to create the robot and add it to a Channel.

### Fixed

- Opening a Session again no longer moves it to the top of the Session list.

## 1.47.0 - 2026-10-14

### Added

- `droi host` runs Droi without a window on Linux, for a server or a box you reach over the network. It starts the Daemon, the Gateway and Memory, prints the pairing link and a QR code, and signs in with that computer's `droid login` (kept in a file or in the system keyring) or with `FACTORY_API_KEY`. Each Release now has `droi-<version>-linux-amd64.tar.gz` and `-linux-arm64.tar.gz`; the native README explains the download, an example systemd unit and how to reset the Pairing Token.
- The window can follow another computer. In Settings › Computer, paste the pairing link of a computer that runs Droi or `droi host`; Droi checks it and starts again on that computer, showing its Sessions, Session defaults, skills, MCP Servers, Automations and Worktrees. While it follows another computer, this computer's Account, Memory, Remote Access and Advanced settings and the actions that need this computer's disk are hidden, only pictures can be attached, and pins, folded Workspaces and manual order are kept apart for each computer. This computer keeps running for paired phones and Automations. "Use this computer" in the same place switches back.

### Changed

- The window now reaches this computer's Daemon through Droi's own Gateway, as the Phone App does, whether Remote Access is on or off. Nothing needs setting up: paired phones stay paired, the Gateway keeps its port and the System Prompt Addition still applies once.

### Fixed

- Archiving a Session that works in a Scratch Workspace now moves its folder to the Trash, as Settings says, and unarchiving it brings the folder back. A folder still used by another Session that continues the same Scratch Workspace stays until the last of them is archived.

## 1.46.2 - 2026-10-14

### Fixed

- A running Automation now shows under "Running automations" in the sidebar within a few seconds of starting. Before, when the Daemon reported the run before it listed it, the sidebar missed the run until something else made Droi read the Session list again.

## 1.46.1 - 2026-10-13

### Fixed

- A subagent started in the background now shows the same state everywhere: in its Task card, in the header's subagent menu and in the sidebar. Before, the sidebar could list it as a Session of its own, or not count it as running, until the Session list was read again.

## 1.46.0 - 2026-10-13

### Added

- Typing "/" on the New session page now lists the project's skills and commands, as it does in a Session. Pick one with the arrow keys and Tab or Enter, then type the rest of the message.

### Fixed

- A subagent started in the background now counts in its Session's subagent menu at once, instead of only after the Session list was read again.
- In a subagent's Session, clicking the title no longer opens an empty menu when no other subagent of the same Session exists.

## 1.45.3 - 2026-10-13

### Fixed

- Dragging a picture out of an app that keeps its files to itself, such as WeChat, no longer shows a bare "operation not permitted" error. macOS does not let Droi open such a file, so the message box now says so and how to add the picture: save it to a folder such as Downloads first and add it from there, or give Droi Full Disk Access in System Settings › Privacy & Security.

## 1.45.2 - 2026-10-13

### Fixed

- Opening a Session you had not looked at for a while no longer leaves its message box greyed out until you switch to another Session and back. This happened when you had opened several other Sessions in between and the Daemon had stopped the Session while it was idle.

## 1.45.1 - 2026-10-13

### Fixed

- A Session left open for more than 30 minutes, for example while the screen was locked, no longer greys out its message box. The Daemon still stops an idle Session to free memory, but now the next message starts it again before sending, so you no longer need to switch to another Session and back.

## 1.45.0 - 2026-10-12

### Added

- Droi now needs droid 0.233.0 or newer. When the droid on this computer is older, Droi does not start the Daemon from it: the window says which version it needs and which one it found, and **Update droid** updates it and starts the Daemon. If droid cannot update itself (for example an npm install, or updates turned off by your organization), the window shows what droid said.

## 1.44.5 - 2026-10-12

### Fixed

- A subagent resumed for another task no longer shows as running after it finished, in the header's subagent menu and in the sidebar.

## 1.44.4 - 2026-10-12

### Fixed

- The composer keeps the keyboard focus when a pasted image, an error or the queued messages show above the text, when a picked command or skill is removed with Backspace, and after a permission or question is answered, so you can go on typing without clicking it again.
- Enter while an input method composes text, such as Pinyin before a candidate is chosen, no longer risks sending the message.

## 1.44.3 - 2026-10-11

### Fixed

- Picking a command or skill from the composer's suggestions keeps the keyboard focus in the composer, so you can go on typing without clicking it again.

## 1.44.2 - 2026-10-11

### Changed

- The Windows installer is now named `Droi Setup <version> amd64.exe`.
- Droi runs on MyGo 0.4.2. Tooltips show next to what they describe instead of at the pointer, and a notice such as **Copied the reply** goes away on time after a dialog closes.

## 1.44.1 - 2026-10-10

### Fixed

- A file dragged onto the composer from an app that hands macOS file references (`/.file/id=…`) instead of paths, such as a PDF, is added by its path instead of failing with **not a directory**.

## 1.44.0 - 2026-10-10

### Added

- A session whose subagents are running shows it in the sidebar: a spinner and **N subagents running** in place of its message count. A folded group counts it among its working sessions too.

### Fixed

- The sidebar's search finds sessions it missed. A title with the words shows at once, before the Daemon answers. The message text of the last 30 days is searched first, and every session only when that found fewer than 20: with thousands of sessions the Daemon reads only a few hundred of them, so a short query like a two-character Chinese word found nothing.

## 1.43.0 - 2026-10-10

### Added

- The session title has a **…** menu, shown when you point at the title. It renames, pins or unpins, copies the session ID or the session details, and archives the session, as the session's menu in the sidebar does. Rename moved there from the pencil.

## 1.42.0 - 2026-10-10

### Added

- Settings → Session defaults has the settings the Electron app had and the native app was missing:
  - **Limits for specific models**, under Compaction: give a model its own token limit, change it or remove it.
  - **Save folder**, under Spec mode: specs go to your home folder, the project's folder, or a folder you pick.
  - **Task models**, under Subagents: the model and reasoning level for Subagents started with light, medium or heavy complexity.

## 1.41.1 - 2026-10-09

### Changed

- The speed in the footer under the composer is the session's average, in tokens a second, as in DeepSeek Harness. The last model call's speed is in the details its click opens.

## 1.41.0 - 2026-10-09

### Added

- The footer under the composer shows how fast the model answered last, in tokens a second. Click it for the details: that call's wait for the first token and its output tokens, and for the whole session the number of model calls, the average wait and speed, and the time spent in the model and in tools. Droi times what it sees stream, and keeps the figures when you restart it, so a session's numbers start with its next reply.

## 1.40.0 - 2026-10-09

### Added

- The Workspace picker on the New session page shows each Workspace's path under its name. It lists your five most recent Workspaces; **Show N more** lists the rest, and the search looks through all of them.
- Workspaces with no session in the last 30 days wait behind **Show N older workspaces** at the end of the sidebar. Pinned Workspaces, and the one of the session you have open, always show.

### Fixed

- The sidebar and the Workspace picker list every Workspace again. Droi read only your newest 100 sessions, so a project you had not used for a while was missing until you clicked **Load older sessions**. Droi now reads all of them in the background, and that button is gone.
- Two Workspaces with the same folder name read apart: `~/dev/tmp` and `/private/tmp` show as "tmp (dev)" and "tmp (private)", in the sidebar, the picker and the New session question.

## 1.39.2 - 2026-10-08

### Changed

- The native app runs on MyGo 0.3.3. A click or a shortcut that comes right after an edit, before the window draws again, now sees the edit.

### Fixed

- In a reply's numbered list with blank lines between its items, each number sits on its item's first line again. Before, it sat a few pixels above the text; bullets and task boxes in such lists were off the same way.

## 1.39.1 - 2026-10-08

### Changed

- The native app runs on MyGo 0.3.0. A control kept from an earlier frame can no longer stand for another one: development builds and the view tests stop at such a use, and a release build ignores it.

### Fixed

- ⌘1…⌘9 (Ctrl+1…Ctrl+9 on Windows) open the sidebar's first Sessions again. The shortcuts sat on hidden menu items, and neither macOS nor Windows runs the shortcut of a hidden item, so the keys did nothing.

## 1.39.0 - 2026-10-08

### Added

- Settings → Account lists several Factory accounts. Add one with **Add account** (the same browser sign-in), then **Switch** to it; each keeps its own login, and all of them share your skills, droids, MCP servers, settings and sessions, so a Session started under one account goes on under another. Switching restarts the Daemon, and Droi asks first while a Session is working.
- Each account shows its Standard usage for the 5-hour, weekly and monthly windows, and the account in use says when it is close to its limit. Droi asks Factory through the same Factory API base URL as the Daemon.

### Fixed

- A stored Factory API key no longer reaches the Daemon while you are signed in. droid lets the key override the login, so the Daemon ran as the key's account.
- With `FACTORY_HOME_OVERRIDE` set, Droi and Memory read droid's folder where droid keeps it (`<override>/.factory`).

## 1.38.4 - 2026-10-08

### Fixed

- A file copied in the Finder and pasted into the composer goes in as its path, and a picture file is attached as the picture. Before, Droi attached the file's icon instead, so Droid saw an MP4 icon and not the video.
- A file dropped on the New session page that is not a picture goes in as its path. Before, Droi dropped it without a word.

## 1.38.3 - 2026-10-08

### Fixed

- An image Droid writes into its reply as a path on the computer, such as a screenshot it took, shows in the conversation again. Droi reads the file through the Daemon, so it shows on the phone too; while it loads a grey box holds its place, and a file that is not there shows its path. Before, the native app showed every such image as [image].

## 1.38.2 - 2026-10-08

### Fixed

- A Session whose view Droi dropped also leaves the Droid SDK's store, with the subagents it called, once nothing in it works or waits for an answer; opening it again loads it again. Before, every Session opened kept its messages until Droi quit.
- The composer and the Skills panel keep each skill's name and description only, not the whole skill the Daemon sends: with many skills, each open Session held several MB of skill bodies.
- Switching through 12 real Sessions, Droi's Go heap now stays at about 37 MB instead of 66 MB.

### Added

- `DROI_PPROF=127.0.0.1:6061` serves Go's profiles, to see what holds Droi's memory.

## 1.38.1 - 2026-10-08

### Fixed

- Droi no longer keeps every opened Session in memory until it quits: only the last 3 Sessions opened keep their transcript, parsed Markdown and decoded pictures, and a picture not drawn for a while is decoded again when it comes back. In a test, opening 6 Sessions with a screenshot each now stays at about 47 MB instead of growing to 109 MB.

## 1.38.0 - 2026-10-08

### Added

- A click on a picture in a conversation shows it enlarged; a click or Escape closes it.
- The sidebar's Automations row shows a spinner and a count while Automation runs work, and a Running automations group lists those runs' Sessions. The Automations page marks the running Automations and runs too.

### Fixed

- The model picker's rail of providers scrolls, so every provider can be reached.
- A subagent's Session that the Session list does not have yet still leads back to its caller in its header.
- A background Task's card shows Running, then Completed, as the subagent works, without opening its Session first.
- The Delete button of the delete-automation dialog is solid red, as the delete-worktree dialog's, and Reset pairing token's text is red instead of black.

## 1.37.1 - 2026-10-08

### Changed

- The Chinese UI keeps programming terms in English: Subagent, Script, Reasoning, Skill, Autonomy, Token, Prompt, Diff, Compact, and the modes Auto, Direct and Both.

## 1.37.0 - 2026-10-08

### Added

- Simplified Chinese. Droi follows this computer's language; Settings → General → Language picks English or 简体中文 instead.
- A drag selects across a reply's paragraphs, code blocks and lists, and copies them as one text, without list numbers or the code's line numbers.
- A right-click on a reply offers Copy, Select All, Copy as Markdown and Quote in message.
- The composers take images, links and text dropped from other apps, such as a picture dragged from a browser.
- Shortcuts (Ctrl on Windows): ⌘N for a new Session, ⌘, for Settings, ⌘B for the sidebar, ⌘J to scroll to the latest message, and ⌘1 to ⌘9 for the sidebar's first Sessions, which show their numbers while ⌘ is held. The menu bar lists them, and the buttons' tooltips tell them.
- The update shows its release notes in Settings → About, and its card offers Skip this version: the background check then does not install that version.

### Changed

- The Electron app gets no more updates, starting with 1.36.0. Install the native Droi from the Release page instead; it keeps your Sessions and settings.
- The composer grows up to 8 lines before it scrolls.
- A Session working in the background no longer rebuilds the open transcript on each of its events.

### Fixed

- `/compact` on a long Session no longer fails after 30 seconds with "context deadline exceeded": Droi waits 240 seconds, as the Droid SDK does. Cleaning up a worktree, a semantic diff and file transfers wait as long as the SDK too.
- An older read of the Session list no longer replaces a newer one.
- While the Daemon does not come up, the window says why (droid was not found, the Daemon did not start, it did not accept the login, or Droi could not connect) and offers Restart Daemon and Settings, instead of "Starting the Daemon" for ever.
- A Session in a git worktree uses its repository's Project Memory instead of an empty one of its own. Memory saved under a worktree that still exists moves into the repository's.

## 1.36.0 - 2026-10-07

### Added

- An Automations page, under New session in the sidebar, shows the Daemon's local Automations: their state, schedule in local time, last run and next run. You can run one now, pause or resume it, edit it, delete it, and create a new one. A schedule is Hourly, Daily, Weekdays, Weekly or Custom, with a preview of the cron expression the Daemon gets. A run opens its Session.
- While the Factory App runs, the page warns that its Daemon runs the same Automations, so a run can start twice.

### Changed

- Sessions that an Automation ran no longer show in the sidebar or among the recent Workspaces. Open them from the Automation's runs.

## 1.35.0 - 2026-10-07

### Added

- Droi runs on Windows 10 and 11 (x64). Each Release has a `Droi Setup <version>.exe` that installs for your user, with no administrator rights, and updates itself like the Mac app.
- Until Droi can talk to the Daemon, the window is one sign-in page: Sign in with Factory, or paste a Factory API key. Settings stays reachable from the page.
- A Session can start in a Worktree, in the native app and the Phone App. On the New session page, choose Work locally or New worktree, then whether the Worktree is ephemeral or persistent, its base branch and its setup profile. A switch keeps New worktree as the default on this device. The Daemon creates and deletes the Worktree.
- The Session list shows a Session in a Worktree under its repository, with its branch.
- Archiving a Session in an ephemeral Worktree asks first, because the Daemon then deletes the Worktree.
- Settings → Worktrees (native app) sets the Worktree directory and the limit of ephemeral Worktrees, and lists the managed Worktrees, which you can delete (with their local or origin branch, if you choose).

### Changed

- Sign in with Factory now gives the login to the droid CLI on this computer, as Factory's own desktop app does. The Daemon runs as that login, so signing in works without `droid` signed in first. Signing out in Settings signs the CLI out too.
- The browser opens the Factory sign-in page by itself. Before, Droi showed a code and waited.

### Fixed

- After you sign in or add an API key, the window connects to the Daemon. Before, it stayed on “Starting the Daemon” until Droi restarted.
- The Daemon's notices show in the transcript as Droid's reply, for example “You've reached your 5-hour Droid Core usage limit” or a switch to another model. Before, a turn that ended on such a notice showed nothing, and a reopened Session showed the notice as a message from you.
- Two working Sessions no longer swap places in the sidebar. A Session moves up only when a turn starts.
- A background Task that finished shows Completed, with its tools and time. Before, it showed “Started in background”.
- You can select and copy the text of an AskUser question and of a queued message.
- Removing a queued message (×) removes its row at once.
- json-render tables fill the reading column. Before, a long cell came out one character to a line.

## 1.34.6 - 2026-10-07

### Added

- The end of each reply has a Copy button. It copies everything Droid wrote in that turn as Markdown, without the reasoning and the tool calls.

### Changed

- The end of a reply shows the time and how long the turn ran, without the word “took” (for example, 04:28 PM · 28m 56s).

### Fixed

- Typing / in a Session lists its Skills again after Droi starts. Before, the list asked the Daemon too early, got an error, and showed only the built-in commands for a minute.

## 1.34.5 - 2026-10-07

### Changed

- On the new-session page, the Workspace opens a picker with a search box. Type to filter your recent projects, use the arrow keys and Enter to pick one, or choose Other folder… to open any folder.
- The picker has Don't work in a project (before, None). Then the page asks “What should we work on?”, and a Work in a project button under the message box opens the picker again.

### Fixed

- VoiceOver can reach the Workspace button in the new-session question. Before, the question hid it.

## 1.34.4 - 2026-10-07

### Fixed

- You can select text in Droid's replies and copy it with ⌘C or Edit → Copy. Before, dragging over a paragraph looked like it did nothing, and Copy copied nothing. A selection stays inside one paragraph, list item or code block.
- Droi uses MyGo 0.2.16, which fixes a crash when the window enters full screen and uses less memory for pages you have left.

## 1.34.3 - 2026-10-07

### Fixed

- ⌘V pastes an image from the clipboard into the message box, on the new-session page and in a Session. Before, the Edit menu took the key and pasted only text, so an image paste did nothing.
- Hiding or showing the sidebar slides it again, as in the Electron app. Before, the conversation jumped to its new width at once.
- The new-session page shows the logo and the question in the middle of the window again. Before, they sat at the top.

### Changed

- The Session header no longer has the Copy session info button. Right-click a Session in the sidebar to copy its ID or details.

## 1.34.2 - 2026-10-07

### Fixed

- The new-session page's model picker has the Tools row again (Direct, Both, Script), as in the Electron app. Before, 1.34.0 showed the mode only as text, so a Session could start only in the default mode from Settings.

## 1.34.1 - 2026-10-07

### Fixed

- An image you paste or drop on the new-session page shows above the message box, with a button to remove it. Before, 1.34.0 attached it without showing it, so the paste looked like it did nothing.

## 1.34.0 - 2026-10-07

### Changed

- Droi on the Mac is a native app now. It is written in Go instead of running in Electron: on our test Mac it shows the Session list in under a second instead of about three, and uses 103 MB of memory instead of 526 MB when idle. It looks and works as before, and keeps your Sessions, settings, alert sounds, Memory and paired phones, as it uses the same data folder. The Electron app's update shows a card that links to the download; drag the new Droi into Applications to replace the old one.
- Droi updates itself: it checks soon after starting and then every hour, downloads only what changed when it can, checks the update's signature, and restarts once no Session is working and the window is in the background. Settings → About can check, download and restart at once.
- Release downloads have the native app only; the browser Client is gone. The phone keeps working: pair it in Settings → Remote Access as before.

### Fixed

- Memory no longer fails at the first start when its database does not exist yet. Before, the Memory Server and the hook could open the new database at the same moment and one of them gave up.

## 1.33.5 - 2026-10-05

### Fixed

- The message box takes your typing again after a Session sat idle for a long time. Before, once the Daemon had let the idle Session go, clicking the message box did nothing until you switched to another Session and back. Now the message you send loads the Session again first. On the desktop, in the browser and on the phone.

## 1.33.4 - 2026-10-04

### Fixed

- On a busy computer, loading previous messages keeps the message you are reading where it was. Before, it could move down by about a row once the earlier messages took their real heights. On the desktop and in the browser.

## 1.33.3 - 2026-10-04

### Fixed

- The model picker under the message box stays usable after previous messages load. Before, scrolling up in a long Session or jumping to an earlier message from the rail turned it grey, showing the model's id, until you started a new Session. On the desktop, in the browser and on the phone.

## 1.33.2 - 2026-10-04

### Fixed

- Loading previous messages keeps the message you are reading where it was again. In 1.33.1 it could move down by about a row. On the desktop and in the browser.

## 1.33.1 - 2026-10-04

### Fixed

- The rail of your messages has a mark for every message you sent, also after a restart. A Session opens with its latest 400 messages, and in a long run of tool calls those can hold one of yours or none, so the rail lost its older marks or did not show. It now reads your messages alone from the Daemon; clicking a mark from before the loaded messages loads the way there, its mark pulsing meanwhile, and jumps to it. On the desktop and in the browser.
- A subagent started in the background shows as running at once: its Task card says Running instead of Started in background, and the calling Session's row in the sidebar says how many subagents are running. Before, both waited until the subagent finished or you switched Sessions. On the desktop, in the browser and on the phone.

## 1.33.0 - 2026-10-03

### Added

- A rail along the transcript's right edge has a mark for every message you sent in the Session. Hovering or focusing a mark previews the message and the start of Droid's reply; clicking it jumps there, and the mark of the turn you are reading stands out as you scroll. The arrow keys, Home and End move between marks. It shows once a Session has two of your messages and the window has room beside the reading column. On the desktop and in the browser.

## 1.32.0 - 2026-10-03

### Added

- When Droid saves a Memory Entry, the answer lists up to three entries that may already say the same thing, from the same Memory and from the other scope (Global Memory for a Project write, the Workspace's Project Memory for a Global one), so Droid can merge or replace the old entry instead of keeping both. On the desktop, in the browser and on the phone.
- Memory keeps a log of every Memory Server call: the tool, the query, and the entries it found, wrote or showed as similar. Settings → Memory shows, for each Memory, its searches since the log began, how many found nothing, and how many entries no search has returned yet. On the desktop.

## 1.31.1 - 2026-10-03

### Fixed

- A Session started with Workspace: None no longer shows its folder (named like `2026-10-02-5c4802`) as a Workspace in the sidebar when the Daemon lists it without its tags. It stays under Recents, and the folder is left out of the recent Workspaces in New session. On the desktop, in the browser and on the phone.

## 1.31.0 - 2026-10-03

### Added

- Tool calls has a third choice, Both: the new Session's model may call tools directly or through Script, as it sees fit. It sits between Direct and Script in the model picker, on the phone's Tool calls sheet and in Session defaults. On the desktop, in the browser and on the phone.

## 1.30.0 - 2026-10-03

### Added

- A new Session can call tools directly or through Script: the choice sits under the reasoning effort in the model picker (on the phone, a Tool calls button next to it). Settings → Session defaults → Tool calls sets what new Sessions start with on this device: Follow droid settings, Direct or Script. A Session keeps the mode it starts with, since the Daemon cannot change it later. On the desktop, in the browser and on the phone.

## 1.29.0 - 2026-10-03

### Changed

- A pinned Session moves to the Pinned section at the top of the sidebar, before the pinned Workspaces, instead of only going first in its own Workspace or in Recents, where Recents sits at the bottom and the pin was easy to miss. Unpinned, it goes back. On the desktop and in the browser.

### Fixed

- Closing a tool row after scrolling part of the way down no longer throws the transcript up; the latest output stays in view. On the desktop and in the browser.
- A Session that starts working moves up to the top of its Workspace in the sidebar, with its time, instead of keeping the place and time from the last time the list was read. On the desktop, in the browser and on the phone.

## 1.28.0 - 2026-10-02

### Added

- A Session's id, or its details for another Session to read, can be copied from the Session's context menu in the sidebar and from a button in the Session header. The details list the title, the Session id, the Workspace and the path of the transcript file on the computer. On the desktop and in the browser.

## 1.27.0 - 2026-10-02

### Added

- Math in a reply is drawn as a formula instead of shown as TeX: a block between `$$` and inline math between single `$`. TeX that cannot be read is shown as its source, and a formula wider than the column scrolls on its own. On the desktop, in the browser and on the phone.

### Fixed

- A reply that mentions `<json-render>` in inline code no longer shows everything after it as a JSON code block. On the desktop, in the browser and on the phone.

## 1.26.0 - 2026-10-02

### Added

- A Script, the Daemon's tool that runs a small program calling other tools, shows as one row with the calls it made listed under it, instead of a row of escaped JavaScript beside them. It opens to the program with line numbers, its inputs, and what Droid read back, with the run's figures and its log file below. A run that takes longer than a minute says it is still running, and where Droid waits for it the calls it made meanwhile appear. A Script's permission card lists each call it will make by line, with the command and its impact, and shows the program on request. On the desktop, in the browser and on the phone.
- Rich output in a reply (`<json-render>`: tables, status lines, progress bars, charts, cards, timelines) is drawn in place instead of showing as raw JSON. On the desktop, in the browser and on the phone.

### Fixed

- A Session no longer waits forever when a Script asks for permission. The request never reached Droi, so the Session showed "Needs input" with no card to answer. On the desktop, in the browser and on the phone.

## 1.25.0 - 2026-10-01

### Changed

- The desktop app checks for a new release every hour, not only once after launch, so a release published while Droi stays open shows its card in the bottom-left corner within the hour. A check waits while an update is offered, downloading or waiting for a restart. On the desktop.

## 1.24.0 - 2026-10-01

### Changed

- The phone opens on the Session list instead of the last Session with the list in a drawer. Tapping a Session opens it on top, and a swipe from the left edge or the back button returns to the list, as in other iPhone apps. The list's title shows the computer and its connection and switches computers; New session and Settings sit at the top right. A subagent opens on top of its calling Session, so going back returns to the caller. The app still reopens the Session it last showed, with the list one swipe back, and a computer that cannot be reached keeps its last known list below the notice. On the phone.

## 1.23.0 - 2026-10-01

### Changed

- Memory search answers with the entries that hold every word first, and falls back to any word only when no entry holds them all; a quoted phrase is kept whole. Before, any word matched from the start, so a long query filled its ten results with entries sharing one common word. A one-character word (用, a) beside others is ignored instead of pulling in nearly every entry. On the desktop, in the browser and on the phone.

## 1.22.0 - 2026-10-01

### Changed

- A chat without a project (a Scratch Session) keeps no Project Memory. Its folder is made for the Session and trashed with it, so a fact saved there was never found again. Droid is told at the start that only Global Memory applies, a `project` save is refused with a pointer to `global` for facts about you or your computer, and the extraction from a long chat keeps only its Global entries. On the desktop, in the browser and on the phone.

## 1.21.1 - 2026-09-30

### Fixed

- While a turn runs, its tool calls show again. A Session whose model runs through a provider Droi did not know yet (Azure Anthropic) showed only a column of reasoning, and its tool calls appeared only after reopening the Session. On the desktop and the phone.

## 1.21.0 - 2026-09-30

### Changed

- Settings are grouped by what they are for, each group one card. The Factory API key sits with the sign-in under Account, and it reads "Not needed" while you are signed in. The Daemon tab is now Advanced: Daemon status and the droid executable, the Factory API base URL, and the system prompt addition and Scratch folder, which apply only to Droi and so left Session defaults. Version and updates have their own About tab, which the update card's Details opens. Notifications are grouped by event (finished, needs input), Remote Access shows pairing before the pairing address, Memory says when nothing is remembered yet, and every field's button reads Save. On the desktop.
- The phone's Settings follow the desktop's order: computers, appearance, the Session list, Session defaults, alerts, About. On the phone.

### Fixed

- After the Daemon tab, the Remote Access tab no longer shows a leftover "Factory API base URL" row. On the desktop.
- Account no longer says the droid CLI is not logged in while it shows you signed in with that login, and About no longer claims nothing leaves the computer. On the desktop.

## 1.20.2 - 2026-09-30

### Fixed

- Sending from New session on the phone opens the new Session and sends the first message again. Before, the page stayed where it was with a read-only composer, because the Daemon lists a Session only after its first message and the phone waited for it to be listed. On the phone.

## 1.20.1 - 2026-09-29

### Fixed

- A turn's time sits under its reply and says how long the turn took, counted from the prompt that started it (`23:13 · took 4m 12s`). A message sent while the turn ran no longer puts a time under the tool calls before it. On the desktop, in the browser and on the phone.
- The Daemon's record of a hook run (a user message with no content, one per prompt once Memory is on) was drawn as an empty bubble and split the reply around it; it is skipped now. On the desktop, in the browser and on the phone.

## 1.20.0 - 2026-09-29

### Changed

- A tool call from an MCP server shows the server as a muted prefix and the tool by its own name, instead of the Daemon's `server___tool` string, with a plug icon. A call with no command, file or query to show lists its first few inputs as `key: value` (`scope: project · category: insight`) rather than nothing; a Skill load names the skill. On the desktop, in the browser and on the phone.

## 1.19.0 - 2026-09-29

### Added

- Memory (Beta): Droid can remember across Sessions on Droi's own Daemon. It is off until switched on under Settings › Memory, which restarts the Daemon after a warning. Each Workspace has a Project Memory and there is one Global Memory, kept in a SQLite database under Droi's user data. Droid searches and saves them through Droi's own `droi-memory` MCP server, and a new Session starts with the Workspace's and Global Memory's corrections. Writes that look like secrets are refused. Beside the database, each Memory has a read-only Markdown copy. On the desktop.
- When a long Session saved nothing, Droi extracts what is worth keeping once it compacts or ends, in a hidden Session on the model chosen under Settings › Memory. From the same page you can consolidate a Memory, open the Memory folder and reset the prompts to their defaults. The page lists every Memory with its entries, size and last consolidation, and a corner card says when a Project Memory grows past its soft limit. On the desktop.
- The MCP panel shows `droi-memory` as Droi's own server, without a switch, and says where Memory is switched on. On the desktop, in the browser and on the phone.
- A Session can be renamed from its context menu in the Session list. The row turns into a title field; Enter or leaving the field saves the title, and Escape keeps the old one. On the desktop and in the browser.

## 1.18.1 - 2026-09-29

### Fixed

- A `/compact` that finishes while you are reading another Session no longer switches the view back to the compacted one. After a handoff from an older Daemon the view still moves to the new Session, but only if you are still on the one being compacted. On the desktop, in the browser and on the phone.

## 1.18.0 - 2026-09-29

### Added

- When the droid CLI updates itself, a card in the bottom-left corner says so and offers to restart the Daemon, which still runs the earlier version. Restarting from the card or from Settings › Session defaults clears it; closing it hides it until droid updates again. The Desktop Shell notices the new droid within about 10 seconds while it runs. On the desktop.

### Fixed

- The corner cards sit above the sidebar footer instead of covering its Settings button.

## 1.17.0 - 2026-09-28

### Added

- A Solarized Light+ theme (github.com/ryanolsonx/vscode-solarized-theme), chosen under Settings › Theme beside Light and Dark. It puts the theme's VS Code workbench colours on Droi's surfaces: the editor's cream behind the conversation, the sidebar's parchment behind the Session list, the unfocused list selection on the selected row, and VS Code's own light greys for the sidebar text. The conversation's text is Solarized's base01. On the desktop, in the browser and on the phone.
- Code blocks are highlighted: github-light and github-dark under the Light and Dark themes, the theme's own colours under Solarized Light+. On the desktop and in the browser.

### Changed

- Status colours (success, attention, working, added, removed, highlight) come from the theme instead of fixed greens, ambers and reds, so every theme colours them its own way.
- Text keeps the platform's font smoothing instead of the thinner antialiased rendering, matching VS Code and the rest of macOS. On the desktop and in the browser.

## 1.16.0 - 2026-09-28

### Added

- A sort menu beside the Session list's search box orders the workspaces by most sessions (as before), recent activity, name or by hand, and the sessions in each group, Recents too, newest first or by creation. By hand starts from the order on screen; a workspace is dragged into place or moved up and down from its context menu. The Daemon lists no creation time, so each device keeps the time it first saw a session, never later than its last change. The choices are kept per device. On the desktop and in the browser.
- A folded workspace, Recents, Pinned or Workspaces section shows how many of its sessions are working and how many wait for an answer.

### Changed

- The reasoning effort is set in the model picker: the button reads "GPT-5 High", and the picker ends in a row naming every level of the chosen model. Changing it leaves the picker open; picking a model closes it. The separate effort dropdown is gone from the composer. On the desktop and in the browser.
- The workspace folder icon in the Session list is smaller and lighter, and shows open when the group is.

### Fixed

- On macOS the window's traffic lights sit level with the sidebar toggle and the page headers instead of about 3pt higher.
- Closing the skills and MCP dialog no longer collapses it to its header during the fade.

## 1.15.2 - 2026-09-28

### Changed

- On the desktop, "Other folder…" on the New session page opens the system's folder dialog instead of asking for a typed path. The folder picked becomes the workspace, ready for the first message; cancelling keeps the one that was there. In a browser or on the phone, which cannot open the computer's folders, the path is still typed.

## 1.15.1 - 2026-09-28

### Changed

- Adding an MCP server opens a view of its own: a search box over Factory's catalogue, where one click adds an entry as it is. An entry whose command holds a value to fill in first (such as an API key) says "Set up" and opens the form filled in, with its note. A link at the foot opens the form for a server by hand, and Back leads from the form to the catalogue and on to the list. On the desktop, in the browser and on the phone.

### Fixed

- The command, arguments, URL and headers fields of the add-server form no longer collapse to a sliver on the desktop.

## 1.15.0 - 2026-09-28

### Added

- A picture a tool handed back (a Read of an image file, a screenshot) shows in the tool row's detail when it is opened, from the result itself. On the desktop, in the browser and on the phone.
- The Session list says "Compacting" while a conversation's context is being summarised, for an automatic compaction and for a `/compact` started here. When a `/compact` finishes it counts as a completion (sound, notification and unread mark as configured), and the footer under the composer says for a few seconds how many messages were summarised.

### Changed

- On the desktop, skills and MCP servers moved from the conversation's header to the composer's footer row, next to the model, reasoning and autonomy pickers: one button reading "Skills 96/98 · MCP 1" (skills on / total, a connection dot for the servers) whose hover text lists the servers and their state.
- Each skill is a switch instead of an Enabled/Disabled menu: a project skill switches for its project, a built-in one across all projects. Personal skills still have none; one turned off by the organization, in its own file or at the other level shows locked with the reason. On the desktop, in the browser and on the phone.

## 1.14.0 - 2026-09-28

### Added

- A wrench in a conversation's header opens its skills and MCP servers. Skills are grouped by where they live, with the switches the Daemon allows: a project skill off for that project, a built-in one across all projects, one the organization turned off read-only. A skill switched off leaves the "/" menu at once.
- MCP servers show their connection and their tools, switch on and off, tool by tool too, and can be removed; new ones come from Factory's catalogue or a form for a command, an HTTP or an SSE server. A server that needs signing in offers the page to open; from the phone or a remote browser the link is copied to open on the computer, where the Daemon takes the callback.
- Changes are written where the droid CLI and the Factory App read them (`~/.factory/settings.json`, `~/.factory/mcp.json`, the workspace's `.factory/`), so they show up there and in the next conversation.

### Fixed

- On the phone, opening a tool row, a reasoning fold or a subagent's details no longer flickers: the row grew a frame before the scroll that kept its header in place. The same fix stops output streaming within half a second of a tap from being scrolled twice.

## 1.13.2 - 2026-09-28

### Changed

- On the phone, a conversation opens on its latest message at once. Before, it drew from the first message and scrolled down through all of them, which flashed the whole conversation past on the way.
- On the phone, the transcript keeps what you are reading where it is while the reply goes on below, including an earlier part of the same turn, and the keyboard no longer moves it. Older messages come in above as you scroll up.
- On the phone, a long reply stays smooth while it streams: only its unfinished end is parsed again on each update, instead of the whole reply.

### Fixed

- A conversation reopened part way up could land at the end instead of where it was left, on a slow machine.

## 1.13.1 - 2026-09-27

### Changed

- Hovering a workspace header in the sidebar greys the whole row, the new-session button included, as Notion does; the button darkens a little more under the pointer. The Pinned, Workspaces and Recents headers do the same.
- A pinned workspace no longer shows a pin after its name; it already sits under Pinned.

## 1.13.0 - 2026-09-27

### Added

- A search box in the sidebar (and the phone's drawer) searches every session on the computer through the Daemon, two characters and up. The hits take the place of the workspace groups, each with the matching passage highlighted under its title.
- The sidebar lists the newest 100 sessions and offers "Load older sessions" at the bottom for the next 100, instead of stopping at the first 100 for good.
- A session working for another client, say one driven from the phone, shows as Working or Needs input in the sidebar on the computer too, without being opened there first.
- Escape in a conversation interrupts the running turn, as in the Factory App.
- Cancelling a turn keeps the messages that were queued behind it, marked Paused. A pencil puts one back into the composer to edit and send again; Remove drops it.
- Settings → Daemon shows what the Daemon is doing: running with its port, starting, or not running with the reason, the next attempt and the end of its log. The Daemon's output now goes to `logs/daemon.log` next to Droi's settings, kept to a megabyte, and "Show log file" reveals it.

### Fixed

- A screenshot the agent retakes under the same name shows its new picture when the conversation is opened again; the old one stayed before.
- A paused queued message could not be removed: Remove asked the Daemon, which no longer knew it.
- The Daemon counts as running once it answers `GET /health`, not as soon as its port opens, so a Daemon whose RPC server never came up is restarted instead of being waited on.

### Changed

- On macOS and Linux the Daemon watches a pipe from Droi (`--liveness-fd`) and ends the moment Droi does, instead of polling Droi's process id.

## 1.12.2 - 2026-09-27

### Changed

- A long conversation opens with its last 400 messages, and "Load previous messages" at the top brings in the ones before, 100 at a time, the way the Factory App does. The row being read stays where it is while they arrive. This replaces 1.12.1's fixed 2,000-message load.

## 1.12.1 - 2026-09-27

### Fixed

- A long conversation opens whole again. The Daemon sends only the last 100 messages of a session unless asked for more, so after a restart, or on the phone, everything before that point was missing and the transcript could not be scrolled further up. Droi now asks for the last 2,000 messages and says so at the top when a session is longer still.

## 1.12.0 - 2026-09-27

### Added

- Pinned, Workspaces and Recents in the desktop and browser sidebar are sections that fold as a whole, like a single workspace does. Recents has the same header as the other two, with its sessions listed straight under it, instead of a folder row.

### Fixed

- An image the agent writes into its reply as a path on the computer, such as a screenshot it took, is shown in the conversation. It read "Image not available" before. Droi reads the file through the Daemon, so it works on the desktop and on a phone or browser alike; a file that is not there shows its path instead.

## 1.11.2 - 2026-09-27

### Fixed

- The Settings page's left navigation is as wide as the session sidebar, so the content no longer jumps sideways when switching between Settings and a conversation.

## 1.11.1 - 2026-09-26

### Fixed

- The conversation is centred in the window, in line with the message box. Once a conversation was long enough to scroll, the hidden scrollbar took room on the right only, so the messages sat a little to the left, which showed most with the sidebar hidden. The column also no longer shifts sideways when the scrollbar appears.

## 1.11.0 - 2026-09-26

### Changed

- A new icon: a warm off-white tile with a geometric D and one green dot, in place of the dark tile with the glowing green D. The Mac app, the browser tab and the iPhone app use it, and the New session page shows the same mark. On the iPhone the icon now fills the whole square and iOS rounds it, instead of a rounded tile with a margin. macOS may keep showing the old icon in the Dock for a while after updating.

## 1.10.3 - 2026-09-26

### Fixed

- A session compacted with `/compact` stays in the sidebar. droid 0.228 compacts in place, keeping the same session, and Droi marked that session as continuing itself, so it disappeared from the sidebar once you switched away and could not be opened again. Sessions already affected show up again after the update.

## 1.10.2 - 2026-09-26

### Fixed

- Settings → Session defaults → Compaction model saves a model newer than Droi's copy of the droid SDK knows, such as DeepSeek V4.1 Flash. Before, the choice never reached the Daemon and the page went back to the stored model; a compaction model set that way elsewhere (for example in the droid CLI) kept the whole Session defaults page from loading.

## 1.10.1 - 2026-09-26

### Changed

- Sessions in the iPhone's session list are taller rows (44pt, Apple's minimum touch target) with larger titles, so they are easier to tap and read.

## 1.10.0 - 2026-09-26

### Added

- New session → Workspace: None starts a session that is not next to any project, the way a ChatGPT conversation stands on its own. Droi makes it a folder of its own in `~/.droi/chats` (Settings → Session defaults → Scratch folder), and these sessions are listed together under Recents at the bottom of the sidebar and the iPhone's session list. With no recent workspace yet, None is the default. Archiving one moves its folder to the Trash; unarchiving brings the folder back.

### Changed

- Droi for iPhone is built on Expo SDK 57 (React Native 0.86) with Xcode 27 and the iOS 27 SDK, so it installs on this year's iPhones.

### Fixed

- The spinners on the iPhone keep turning. Each time one was replaced by another it swept a shorter arc, and after a few seconds of tool calls they stood still.
- A long file name in the Git changes list is cut short instead of running over the line counts and pushing the list sideways.
- `pnpm install:phone` picks the connected iPhone rather than a simulator, which Xcode 27 lists as paired too.

## 1.9.0 - 2026-09-26

### Added

- Settings → Session defaults says when droid has updated itself since the Daemon started, with a Restart Daemon button. Until the restart the Daemon keeps the earlier droid and its model list, so newly released models were missing from Session defaults and the New session page although the chat already offered them.

### Changed

- Every model setting in Session defaults (default model, spec mode, compaction, the per-model compaction limits and the subagent task models) uses the chat's model picker, with brand filters, search, favourites and usage multipliers. "Same as main", "Inherit" and "Current model" stay pinned at the top of the list.

## 1.8.2 - 2026-09-24

### Changed

- Inline code in replies on the iPhone is monospaced and tinted, without a grey box behind it. The iPhone cannot round or pad that box as the desktop does, so it only hugged the letters.

## 1.8.1 - 2026-09-24

### Fixed

- Tables in replies on the iPhone line their columns up: every cell of a column has the same width, sized to the column's widest text. Before, each row sized its cells on its own, so the columns drifted apart from row to row.

## 1.8.0 - 2026-09-24

### Added

- Settings → Remote Access → Pairing address: a host name the pairing link and QR code use instead of this computer's network address, for a name that also reaches it away from home (Tailscale, or a Surge Ponte name such as `laptop.myhome`).
- `DROI_HTTP_DOMAINS` when building the iPhone app (`DROI_HTTP_DOMAINS=myhome pnpm install:phone`) lets it reach more domains over plain http, next to IP addresses, `.local` and `ts.net`.

### Changed

- The sidebar lists the Workspaces with the most conversations first; Workspaces without any conversation come last. Before, loading an old Session could move its Workspace to the top.

### Fixed

- A pairing that fails on the iPhone says why, and points out a pairing link without its port.

## 1.7.1 - 2026-09-24

### Fixed

- Coming back to a Session you left part way up opens it where you were reading. In a long Session it could land far up the conversation, near the start. On the desktop and the web Client.
- Going back from a subagent opens the calling Session at the Task you opened it from, not near the start.
- "Scroll to latest" reaches the latest message in one click after switching Sessions, instead of stopping part way.
- Tables in replies no longer show a white strip above their header row.

## 1.7.0 - 2026-09-24

### Added

- Settings → Session defaults: what every new Session starts with, as on the Factory App's page. Default model, reasoning level, interaction mode and autonomy; spec mode model, reasoning level and save folder; compaction (automatic, token limit, limits for specific models, compaction model); and subagent autonomy and the light, medium and heavy task models. They are kept by the Daemon in `~/.factory/settings.json`, shared with the droid CLI and the Factory App; settings your organization manages show but cannot be changed. On the desktop, the web Client and the iPhone app (Settings → Session defaults, for the selected computer).
- Text to add to Droid's system prompt, under Session defaults on the desktop. It is appended to Droid's own prompt in every new Session, whichever device starts it; existing Sessions and subagents keep theirs.

### Fixed

- Spinners that appear at different moments, such as a column of running tools, now turn together. On the desktop, the web Client and the iPhone app.
- The Settings page fits a phone-sized browser: its sections sit above the content.

## 1.6.3 - 2026-09-24

### Fixed

- Switching Sessions no longer flashes the transcript part way up the conversation before it jumps to the end. Coming back to a Session opens it where you left it; one you left at the latest message opens at the latest message. "Loading session…" shows only when loading takes a moment. On the desktop and the web Client.

## 1.6.2 - 2026-09-24

### Fixed

- Pasting or dropping a file that is not an image (an HTML page, say) into the message box inserts its full path where the caret is, instead of just the file name or nothing. A path with spaces is quoted; images are still attached. On the desktop.

## 1.6.1 - 2026-09-24

### Changed

- iPhone app: inline code in a reply is a faint wash with warm brown text, instead of a hard grey box that joined across wrapped lines.

### Fixed

- A long path or name in inline code wraps inside the reply instead of giving the transcript a sideways scrollbar. On the desktop and the web Client.

## 1.6.0 - 2026-09-23

### Changed

- Droi uses far less CPU while a Session works or streams. The spinners no longer repaint the window every frame; a streamed reply redraws only the message it adds to, at most about 30 times a second; and scrolling back through a long Session does less work per message. On the desktop, the web Client and the iPhone app.
- iPhone app: built with the React Compiler, as the web Client is, and settled Markdown is parsed once.

### Fixed

- A subagent started from a Session that another program drives (the `droid` CLI, say) shows in the header's subagent menu and leads back to that Session.

## 1.5.0 - 2026-09-23

### Changed

- iPhone app: menus and pickers open as the system's bottom sheet. The dimmed background fades in place while only the sheet slides up, a swipe down or a tap outside closes it, and on iOS 26 it is drawn in Liquid Glass with a quieter title.
- The repository is split into `apps/desktop` (the desktop app and web Client), `apps/mobile` (the iPhone app) and `tests`; the commands are unchanged.

### Fixed

- Leaving a subagent that was started before its Session was compacted returns to the current Session, not an earlier part of the conversation, and the subagent switcher lists all of that Session's subagents.

## 1.4.0 - 2026-09-23

### Added

- Subagents no longer crowd the Session list. A Session that handed work to a subagent (a Task call) shows it as a card in the transcript: the subagent and its task, whether it is running, finished or failed, how many tools it used and for how long, an Open button, and the prompt and report under Details. The header lists the Session's subagents; inside a subagent the title leads back to the Session that called it and switches to its other subagents. The calling Session's row says how many subagents are running, and subagents raise no alerts of their own. On the desktop, the web Client and the iPhone app.
- The model pickers show Factory's usage multiplier for each model (for example 1.6×); custom models show none.
- A picked `/` command or skill shows as a tag in front of the message, so it is clear it will run; Backspace at the start or the tag's × removes it.

### Changed

- Back from Settings returns to the Session (or page) it was opened from, instead of New session.
- iPhone app: brand marks in the model picker and on the model button, the desktop's spinner and activity marks instead of iOS's, a full-point composer border, and more room around the composer's footer.

## 1.3.0 - 2026-09-23

### Added

- Droi for iPhone: a native iPhone app that is another Client of the Droi on your computers. Install it from this repository with `pnpm install:phone` while the iPhone is connected; it is signed with your own Apple account, and a free account's signature lasts seven days, so run the command again to renew it (Settings shows the days left).
- Pair it by scanning the QR code in Droi → Settings → Remote Access or by pasting the pairing link. Several computers can be paired and switched from the drawer; the phone recognises a computer after its address changes, and keeps the Pairing Tokens in the iPhone keychain.
- It offers what the web Client offers: the Session list by Workspace with Working, Needs input and unread marks; the transcript with Markdown, tool rows, diffs and reasoning; the composer with photos and the camera, queued messages, the task list, the context meter, `/` commands and skills and per-Session drafts; permission and ask-user Prompts; New session; the Git changes in the header; pin, fold, archive and rename; the model, reasoning effort and autonomy.
- While the app is open, a Session finishing or starting to wait for an answer plays a short sound and a haptic, unless it is the Session on screen. Sounds follow the silent switch, and Settings turns the sound and the haptic on or off per event. Settings also picks the theme (system, light or dark) and the text size.
- In the background the app lets go of its connection; back in the foreground it reconnects and reloads the open Session, keeping the transcript and any typed text on screen.

### Changed

- The Gateway's `/meta` gives the computer's name and a stable id, which the iPhone app uses to recognise a computer.
- A Session continued after several `/compact`s can show every Session before it: each "Show earlier messages" adds the next earlier one, back to the first.
- Starting a New session in a typed folder no longer leaves a hidden draft Session open on the Daemon.

## 1.2.0 - 2026-09-23

### Changed

- The home view is the New session page; the "Select a session" placeholder is gone. Launch still reopens the last Session, and archiving the open Session or leaving Settings lands on New session.
- `/` on the New session page lists the Workspace's skills and commands before the first message is sent, and the page shows Droi's own mark.
- An ask-user question can be cancelled with its Cancel button or Escape; the Droid is told the question was dismissed.
- The sidebar shows "Needs input" for a Session waiting on a question or permission, and marks a Session that finished or started waiting while you looked elsewhere. The desktop app plays a sound (Factory's own, a bell, or a file you pick) and can show a notification that opens the Session; Settings → Notifications picks the sound per event and whether it plays always, only while Droi is focused, or only while it is not.
- The Session header has an "Open in" button that opens the Workspace in an installed editor, Finder or terminal (VS Code, Cursor, Zed, Xcode, Android Studio, Terminal, iTerm2, Ghostty, kitty, Warp) and remembers the last one picked. Desktop app only.
- The header's Git changes follow a turn's edits as they happen, and pick up edits made outside Droi within 15 seconds, without reopening the Session.
- Earlier messages stay in the transcript after the Daemon compacts a long Session's context, and a long Session opens with its whole history instead of the last 30 messages.
- Opening a tool row or reasoning block near the bottom keeps it where it was clicked instead of jumping to the end.
- A diff's line numbers stay readable when it is scrolled sideways, and a Create row shows the new file's content.
- A long link or word in a sent message wraps inside its bubble.
- More than two queued messages fold into one row that opens to the list, and finished tasks in the task list show a green check.
- The Kimi mark in the model picker is visible on the light theme.

## 1.1.2 - 2026-09-21

### Changed

- While the Desktop Shell is still starting the Daemon, the Client shows a quiet "Starting the Daemon" wait in place of the content; the warning banner is kept for a connection that was lost, or a Daemon that has not answered after 20 seconds.

## 1.1.1 - 2026-09-21

### Changed

- An available, downloading or installed update shows as a small card in the bottom-left corner (close it to hide that step), instead of a line under the header.

## 1.1.0 - 2026-09-21

### Changed

- The Desktop Shell reuses the `droid` CLI's login from `~/.factory` (the same login the Daemon runs as), so opening Droi needs no sign-in of its own. Sign in with Factory in Settings only to use a different account; an API key remains the fallback.

## 1.0.0 - 2026-09-20

### Upgrading

- Droi 1.0 is a rebuild: a thin Client of `droid daemon` with a Desktop Shell and a phone Client. A 0.x install cannot update in place; download the DMG once, and from 1.0 on updates arrive in the app.

### Changed

- Rebuilt as a thin Client of `droid daemon`: the Desktop Shell starts and supervises the Daemon and hosts a Gateway; the Client (desktop window and phone browser) speaks only the Daemon protocol through `@factory/droid-sdk`.
- Sign in with Factory through the `droid` CLI's device flow; an API key remains the fallback for automation.
- Redesigned after Waku: collapsible sidebar grouped by Workspace with pins, folds and context menus; a model picker with brands and favorites; quiet tool clusters with success and failure marks, Edit results as line diffs, reasoning folded away.
- Composer with pasted or picked images, queued messages, task list, context meter, `/` commands and skills, `/compact` handing off to a child Session, drafts kept per Session.
- Prompts (permissions and ask-user questions) take the composer's place; every attached Client sees and answers them, first answer wins.
- Transcript opens on the latest message, follows streamed output, and offers a way back down.
- Session header shows the Git branch with uncommitted counts and the changed files.
- Settings: theme, font (Geist or the system face), text size, `droid` path, Factory API base URL, Remote Access with pairing QR code and link.

### Added

- Phone access through pairing (QR code or pasted link) and Remote Access, with a PWA manifest and iOS safe-area handling.
- In-app update: the Shell fetches the latest Release's `app.asar`, verifies its SHA-256 and swaps it in; Settings → About checks and installs, a banner offers the restart.
- End-to-end suite against a Fake Daemon, an Electron smoke suite, and a live test against a real Daemon.

### Removed

- Droi's own JSON-RPC layer, session files under `~/.droid-app`, API key rotation and proxy, Hono API, Mission GUI, diagnostics and trace-chain, PostHog.

## 0.33.2 - 2026-04-25

### Fixes
- Improve key selection logic for spillover threshold and tie-breaking in `selectActiveKey`

## 0.33.1 - 2026-04-10

### Fixes
- Handle malformed `<{...}>` JSON render blocks in MarkdownRenderer

## 0.33.0 - 2026-04-10

### Features
- Add support for `<json-render>` tags in MarkdownRenderer

### Refactor
- Simplify `<json-render>` parsing by removing streaming logic

## 0.32.1 - 2026-04-10

### Tests
- Update mission and session tests for dynamic model catalog

## 0.32.0 - 2026-04-10

### Features
- Implement model catalog and dynamic model selection

## 0.31.1 - 2026-03-26

### Fixes
- Roll back the broken `0.31.0` release to the stable `0.30.1` code state

## 0.30.1 - 2026-03-19

### Refactor
- Update workspace manager to use workspaceDir and improve session state

## 0.30.0 - 2026-03-18

### Features
- Implement `getGitWorkspaceLookupDir` and improve session workspace handling

## 0.29.3 - 2026-03-18

### Fixes
- Adjust ChatPage layout for TodoPanel and AnimatePresence
- Refine ChatPage layout and input animation key

## 0.29.2 - 2026-03-18

### Tests
- Simplify mission directory watcher event assertion

## 0.29.1 - 2026-03-18

### Refactor
- Replace `@lobehub/ui` with `streamdown` for markdown rendering

## 0.29.0 - 2026-03-18

### Features
- Enhance key management with session bindings and usage tracking
- Add ApplyPatch support with detailed diff view and target path extraction

## 0.28.0 - 2026-03-16

### Features
- Remove deprecated model options and update the reasoning effort map
- Enhance tool execution UI with duration tracking and progress details

## 0.27.0 - 2026-03-13

### Features
- Integrate telemetry service and enable usage analytics
- Simplify telemetry events and enhance startup metrics tracking

## 0.26.0 - 2026-03-13

### Features
- Enhance session management and startup metrics tracking

## 0.25.0 - 2026-03-12

### Features
- Implement session restoration and merging logic for live updates

### Refactor
- Externalize TodoPanel and GitActionsButton state management

## 0.24.0 - 2026-03-12

### Features
- Enhance workspace handling with local workspace support

### Fixes
- Adjust TodoPanel padding for better layout

### Refactor
- Move and simplify the add-project button in the sidebar

## 0.23.0 - 2026-03-11

### Features
- Enhance mission model handling and runtime selection logic
- Enhance Mission Control feature details and state management

## 0.22.1 - 2026-03-11

### Refactor
- Improve code readability by formatting and simplifying conditional expressions

## 0.22.0 - 2026-03-11

### Features
- Implement Mission mode support with session management and UI enhancements
- Add Mission GUI (Mission Control, Mission Page, Worker List Panel)
- Integrate OpenSpec prompts and skills for change management (propose, explore, apply, archive)
- Enhance InputBar with readonly model support and mission settings
- Implement mission model settings management and UI integration
- Add support for paused worker sessions and runtime logging
- Surface mission control queue, timeline, and handoffs
- Add mission-specific backend services (watcher, reader, ipc bridge)
- Standardize Mission GUI testing with validation harnesses and proof recordings

### Refactor
- Streamline follow-up handling and mission state inference
- Refactor feature selection and handoff display in Mission Control Panel
- Enhance mission state handling with completion checks and notification updates
- Remove restartSessionWithActiveKey and related legacy logic

### Fixes
- Preserver mission permission option semantics
- Stabilize recovered handoff keys
- Preserve base mission dir fallback across restarts
- Await mission watcher teardown during cleanup

## 0.21.0 - 2026-03-08

### Features
- Add remote debugging support and enhance UI testability with data-testid attributes
- Integrate dropdown menu for file changes display in FilesChangedBadge
- Standardise UI components with design system buttons and refined styling
- Enhance permission options display with primary and advanced options
- Streamline project addition UI and improve messaging for no projects in AppSidebar
- Add design system skills (critique, distill, normalize, teach-impeccable)
- Add .factory mission infrastructure and validation skills

### Refactor
- Extract session components and improve sidebar modularity
- Remove disabled state and related styles for commit button in GitActionsButton
- Extract EditorIcon component for cleaner code in OpenInEditorButton

### Style
- Refine active scale transitions for buttons in InputBar and PermissionCard
- Update text-muted-foreground styles and hover effects for various components
- Adjust max-width for branch display in WorktreeIndicator
- Enhance sidebar padding transitions and layout responsiveness

## 0.20.0 - 2026-03-06

### Features
- Enhance workspace management and persistence

## 0.19.1 - 2026-03-06

### Features
- Add support for GPT-5.4 model

## 0.19.0 - 2026-03-04

### Features
- Use configured base branch as default for PR in CommitWizard

### Refactor
- Refine UI interactions and simplify SessionConfigPage

## 0.18.1 - 2026-03-02

### Features
- Add reasoning effort support for commit message generation

## 0.18.0 - 2026-03-02

### Features
- Update model reasoning levels for Claude Sonnet and Gemini 3.1

## 0.17.0 - 2026-02-28

### Features
- Use custom audio asset for attention beep

### Fixes
- Make SelectTrigger full width

## 0.16.0 - 2026-02-27

### Features
- Show AlertCircle icon and play beep for sessions needing user attention

### Fixes
- Ensure chat footer content is fully visible after appearing
- Pin New Project button above scrollable sidebar project list
- Adjust padding for new project sidebar slot

## 0.15.2 - 2026-02-26

### Fixes
- Conditionally render session indicators based on pending new session state

### Style
- Format code for improved readability and consistency across multiple files

## 0.15.1 - 2026-02-25

### Fixes
- Refine chat UI and assistant message duration tracking
- Improve project rename dialog behavior and state management

## 0.15.0 - 2026-02-25

### Features
- Implement project display names and renaming functionality
- Implement granular session working states and duration indicator
- Implement spec review interaction and session management
- Migrate editor icons from emojis to React components

### Fixes
- Improve session sidebar and navigation reliability

### Chore
- Cleanup outdated documentation
- Exclude local configuration files in .gitignore

## 0.14.0 - 2026-02-24

### Features
- Implement update notification system

### Fixes
- Update interactionMode without restarting session

## 0.13.1 - 2026-02-24

### Fixes
- Hot-switch interactionMode when switching to spec

### CI
- Split ASAR artifact job

## 0.13.0 - 2026-02-24

### Features
- Implement in-app ASAR updater and settings UI

### CI
- Update release workflow to support ASAR hot updates

## 0.12.1 - 2026-02-24

### Fixes
- Improve chat scroll stability and session switching

## 0.12.0 - 2026-02-24

### Features
- Implement usage-based spillover for API key selection

## 0.11.0 - 2026-02-24

### Features
- Add interaction mode support across the Droid session lifecycle
- Improve droid PATH resolution and Task tool UI summaries

## 0.10.0 - 2026-02-23

### Features
- Integrate oxlint and oxfmt for linting and formatting
- Update linting rules and clean up unused imports across components

### Refactor
- Improve code readability and maintainability

## 0.9.0 - 2026-02-23

### Features
- Implement session pinning and smooth sidebar scrolling

### Fixes
- Display last message time in session sidebar items

## 0.8.1 - 2026-02-23

### Fixes
- Auto-scroll chat to bottom when new messages arrive

### Refactor
- Simplify GitActionsButton and remove inline push logic

## 0.8.0 - 2026-02-23

### Features
- Add framer-motion and geist font support with UI enhancements

### Fixes
- Add artifactName to electron-builder config so x64 DMG is correctly named (by @copilot-swe-agent)

### Style
- Use theme-aware color tokens for consistency
- Refine component colors using theme tokens for consistency

## 0.7.1 - 2026-02-23

### Refactor
- Refine UI indicators and optimize sidebar rendering
- Extract AppInitializer and project helpers from store

### CI
- Parallelize ARM64 and x64 DMG builds across separate runners

## 0.7.0 - 2026-02-22

### Features
- Automatically pull branch after switching workspace

## 0.6.1 - 2026-02-22

### Fixes
- Ensure new branches do not automatically track upstream
- Enhance scanRoot to correctly handle symlinks and improve directory entry handling
- Fix gh-release changelog extraction to use exact string matching and merge duplicate categories

## 0.6.0 - 2026-02-22

### Features
- Add compatibility tests and update type checking configuration
- Add debug logs for session notifications
- Add app version display in settings

### Refactor
- Extract ModelSelect component to reduce duplication

### Style
- Add custom scrollbar and bottom padding to ChatView

## 0.5.0 - 2026-02-20

### Features
- Implement chat virtualization and refactor interaction components
- Implement LAN access setting for web UI

### Fixes
- Remove redundant key prop in renderItem and fix double space in AskUserCard className

## 0.4.1 - 2026-02-20

### Features
- Add Claude 4.6 Sonnet, Gemini 3.1 Pro and update Opus 4.6 Fast multiplier

### Fixes
- Resolve react hook violation and refactor draft handling

## 0.4.0 - 2026-02-18

### Features
- Implement session configuration and worktree branch management
- Refactor session bootstrap UI and integrate workspace prep status

## 0.3.2 - 2026-02-18

### Fixes
- Correct electron-builder architecture flags in release workflow

## 0.3.1 - 2026-02-18

### Fixes
- Correct electron-builder command syntax in release workflow

## 0.3.0 - 2026-02-18

### Features
- Track remote branches in workspace manager and refine sidebar UI

### Fixes
- Add artifact download step before release
- Improve changelog extraction and clean up workflow

### CI
- Split mac builds and automate changelog extraction

## 0.2.0 - 2026-02-18

### Features
- Enhance session management in runDroidAndCaptureAssistantText and add tests for session-id handling
- Add support for branch-derived titles in session store and update dependencies

### Fixes
- Correct typo in .gitignore for attachment exclusion
- Add note for unverified app installation on macOS
