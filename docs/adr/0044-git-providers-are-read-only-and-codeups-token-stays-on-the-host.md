---
status: accepted
---

# Git providers are read-only, and Codeup's token stays on the Host

Workstreams show the pull requests their agents open. Today the window learns a PR's state from the Daemon's GitHub and GitLab resolver, and falls back to local `gh` for GitHub. Codeup is used inside the company but has neither a Daemon resolver nor a `gh` equivalent. The Workstream's PR panel therefore treats a Codeup link as a link only, and the Orchestrator learns of a merge or close only when the user returns to the session.

We decided:

- **One read-only model for GitHub, GitLab and Codeup.** `internal/gitprovider` parses URLs and remotes, maps each service's state, checks, review, conflict and unresolved comment count into one `Snapshot`, and leaves fields the service did not return unknown. Unknown services and spoofed hosts (for example `github.com.evil.example`) are never looked up; they show as Link only and open the original link.
- **Codeup is queried by the Host.** The Host holds the Codeup settings and token and calls the Codeup OpenAPI directly. It supports the central edition (`openapi-rdc.aliyuncs.com`) and Region editions (the instance's HTTPS API domain). The token is sent only to the configured API domain with the `x-yunxiao-token` header, never in a URL or query. Redirects drop the header, refuse non-HTTPS targets and refuse a different host. Without a configured token no request is made.
- **The token lives in the system keychain, never in settings, logs, errors, prompts, Sessions or test snapshots.** macOS uses Security.framework through purego, Windows uses Credential Manager, Linux uses `secret-tool` over stdin. When the keychain is unavailable the token is kept in memory only and the Settings page says so. One entry is kept per API domain, so changing the domain never sends the old domain's token to the new one.
- **Clients ask the Host through the Gateway.** `POST /git/pull-requests` carries queries (URL or branch) and returns snapshots; tokens never cross it. The Local Client uses it for Codeup and keeps the existing Daemon/gh path for GitHub and GitLab. A followed computer's Git service settings are changed on that computer.
- **The Host polls active Workstreams for terminal PR events.** Every 60 seconds it checks the open PRs linked from tasks, session artifacts, reports and non-default worktree branches of unarchived Workstreams. Failures back off exponentially up to 15 minutes, and closed/merged PRs stop being polled. The first time a PR is seen already merged or closed is recorded without a notice; a later transition from open/draft to merged/closed writes one muted system line into the Orchestrator's Session and one model-only reminder for its next turn. Neither starts a model turn.
- **Verified terminal webhooks deliver the same notice without starting an Automation run.** GitHub `pull_request closed` (merged or not) and Codeup merge request merge/close/reopen events are handled before the Automation trigger. Codeup's official examples confirm only `object_attributes.action = "open"`; the merge/close/reopen action names are matched by their common names and, when absent, by `state`. The existing Automation rule that ignores merged/closed PRs for review triggers stays unchanged.
- **PR notices are rendered as a muted system line.** The stored text is a hidden JSON marker plus a plain-text line. The native transcript parses the marker, strips Markdown/HTML link syntax and control characters from the external title, shows an icon, the number, the state and the title as plain text, and opens only the stored URL. It stays outside the Thinking State and out of Copy reply.
- **Settings gains one entry, Git services.** It configures Codeup's edition, API domain, organization ID (filled automatically from the first repository link), token, Test connection and Disconnect. GitHub and GitLab need no setup beyond the Daemon and `gh` they already use.

## Considered Options

- **Ask the Daemon to query Codeup.** Rejected for now: it changes droid-sdk-go and the Daemon, and the token would leave the Host's own storage. The Gateway endpoint keeps the token on the Host and can later be backed by the Daemon without changing Clients.
- **Store the token in Droi's settings JSON or an environment variable.** Rejected: it would be copied into backups and visible to any process reading the user's data, and environment variables reach child processes.
- **Send the token with redirects.** Rejected: a redirect could hand it to another host. Codeup's API does not need cross-host redirects for these read calls.
- **Start an Orchestrator turn when a PR merges.** Rejected for this step: a merge is information, not a user instruction. A muted notice plus a model-only reminder lets the Orchestrator act the next time the user speaks, without spending a turn.
- **Treat unknown services as open.** Rejected: a green Open state on an unverified link is a false claim. Unknown services and unconnected/failed lookups show their own muted or error state.

## Consequences

- Real Codeup access is verified only by unit tests against local HTTPS servers until the user enters a token and runs Test connection. The token needs read access to code management, merge requests and pipeline runs; Droi makes no write calls.
- `apps/native/go.mod` lists `github.com/ebitengine/purego` as a direct dependency; it was already present as an indirect dependency for MyGo. No new module is downloaded.
- Remote Clients and the Phone App can call `/git/pull-requests` through the Gateway, but their PR views and settings are out of scope for this change. The Followed Computer window hides Git services settings because those belong to the Host that owns the token.
- Polling adds a small number of read-only requests per active Workstream (one per open PR, plus patches and CI checks on Codeup); closed and merged PRs stop being queried and failures back off.
- Step 2 (agent-facing PR tools) and Step 3 (triggering follow-up work) remain open; the `Snapshot` model and notice store are the interfaces they will use.
- `CONTEXT.md` gains Git Provider and PR Notice.
