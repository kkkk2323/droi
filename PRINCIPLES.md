# Design Principles

The durable decision rules for Droi, in priority order. When two principles
conflict, the earlier one wins. Agents: read this file before proposing options
on any tradeoff. Humans approve changes to this file.

## 1. Thin client over daemon

**Rule:** When implementing agent, filesystem, Git or MCP runtime logic inside Droi conflicts with delegating it to `droid daemon`, we choose delegating to the Daemon.
**Because:** The Daemon owns every Session, its transcript, and all filesystem and Git operations ([ADR 0001](./docs/adr/0001-client-talks-to-daemon-through-gateway.md), [ADR 0004](./docs/adr/0004-client-state-comes-from-the-sdk-session-controller.md)). A second runtime inside Droi would drift from the Daemon's behavior, break parity with the `droid` CLI, and give every Client its own state to get wrong.
**Example:** A proposal to add a built-in LLM tool loop or a separate MCP runner to Droi is rejected. Droi asks the Daemon to run the tool call or connect the MCP Server, and its own model work runs in hidden Sessions on the Daemon ([ADR 0011](./docs/adr/0011-droi-does-its-own-model-work-in-hidden-sessions-on-the-daemon.md), [ADR 0033](./docs/adr/0033-droi-runs-factorys-own-droid-with-a-preloaded-key-hook.md)).

## 2. Local-first Host, credentials stay local

**Rule:** When cloud-synced convenience conflicts with keeping state, Automations, Workstreams and credentials on the user's local Host, we choose local-first.
**Because:** The Host on the user's own computer owns the Daemon, Memory, Automations and Workstreams ([ADR 0010](./docs/adr/0010-memory-is-droi-owned-and-attached-through-the-runtime-overlay.md), [ADR 0012](./docs/adr/0012-the-host-runs-on-its-own-and-clients-connect-to-many-hosts-directly.md), [ADR 0035](./docs/adr/0035-droi-runs-its-own-automations-from-the-host-out-of-factorys-sync.md), [ADR 0036](./docs/adr/0036-droi-runs-workstreams-of-its-own-an-orchestrator-and-agents-the-host-starts.md)). A credential that never leaves that computer cannot leak through a Relay or a phone; the Relay only forwards an authenticated connection ([ADR 0034](./docs/adr/0034-remote-access-also-goes-through-a-relay-and-a-phone-tries-the-network-first.md)).
**Example:** A proposal to store API keys in a third-party cloud relay, or to send Factory credentials to mobile clients, is rejected. The Gateway attaches the Host's Factory credential to Daemon requests so Clients never hold it.

## 3. Fail-closed and quiet by default for external events

**Rule:** When automatic, eager model wake-ups or permissive defaults on external webhooks and Automations conflict with isolating untrusted data, dropping unknown ownership or permissions, and defaulting status updates to read-only notices, we choose fail-closed and quiet.
**Because:** External events are untrusted input ([ADR 0044](./docs/adr/0044-automations-deliver-external-events-into-existing-sessions.md)). A default that wakes a model, trusts an unknown sender, or grants write access turns every webhook into an attack surface and a source of noise. Narrowed tool sets and validation are the hard defense; prompts are not.
**Example:** Waking every Workstream Orchestrator on a pull request merge by default is rejected, and so is returning plaintext webhook secrets from agent tools. An event must name its target and pass validation before anything runs; unknown ownership is dropped, and a status update is a read-only notice unless the user chooses otherwise.

## 4. Mechanical enforcement over prose

**Rule:** When relying on prompts or style prose to prevent regressions conflicts with compile-time package boundaries, deterministic Fake Daemon view tests, fail-closed validation and git hooks, we choose mechanical enforcement.
**Because:** Instructions to a model are suggestions; a check that fails the build is a guarantee. Droi is built and maintained with agents, so the rules that must never break have to hold in code, tests and hooks ([ADR 0002](./docs/adr/0002-e2e-tests-run-the-client-against-a-fake-daemon.md), [AGENTS.md](./AGENTS.md)).
**Example:** Shipping permission checks enforced only by prompt wording, or deferring Fake Daemon view tests, is rejected. The boundary lives in the package import graph, the git hook refuses the commit or push, and the view test drives the real Client against a Scenario.

## 5. Neutral open core via compile-time extensions

**Rule:** When hard-coding private or organization-specific platforms directly into Droi conflicts with keeping the open repository neutral and injecting extensions at compile time through `pkg/droiapp` and `pkg/extension`, we choose compile-time extensions.
**Because:** Droi is also a library other apps build on under their own Brand ([ADR 0029](./docs/adr/0029-droi-runs-as-a-library-under-another-apps-brand-with-extensions.md)). Organization-specific code in the open repository leaks private context and makes every downstream app carry what only one of them needs.
**Example:** Adding company-specific alert parsers, private domains, or cgo runtime plugins to the open repository is rejected. The downstream app runs `droiapp.Run` with its own Extension, and Droi keeps the seams it plugs into.

## 6. Measured evidence over intuition or defaults

**Rule:** When acting on intuition or copying another product's defaults conflicts with running a cheap measurement, log replay or pilot first, we choose measured evidence, and we label unverified claims honestly.
**Because:** Defaults from another product come from different workloads. A small measurement costs little and often changes the decision; a claim with no measurement behind it misleads the next change.
**Example:** Switching prompt caching from 5 minutes to 1 hour without checking real usage logs first is rejected. Replay the logs or run a pilot, report the numbers, and say what the evidence does not cover.

## 7. Information density and quiet chrome over decoration

**Rule:** When adding colorful badges, persistent pills or generous whitespace conflicts with a compact, high-contrast UI built from `pkg/kit` and `pkg/theme` tokens that keeps code and conversation primary, we choose information density and quiet chrome.
**Because:** Droi's users are in deep work and value seeing more context at once ([CLAUDE.md](./CLAUDE.md), [ADR 0025](./docs/adr/0025-droi-wears-synaras-design.md), [ADR 0026](./docs/adr/0026-droi-keeps-1-59s-contrast-and-lets-density-pick-the-sizes.md)). Color is reserved for status, actions and the single blue tint, so decoration competes with the content that matters.
**Example:** Adding permanent colored role badges to every agent row, or persistent blue mode pills in the composer, is rejected. State surfaces when it is relevant, using the existing tokens and control heights.

## 8. Local practicality over blind parity with Factory App

**Rule:** When copying a Factory App UX pattern or server-centric behavior conflicts with what works better for Droi's local Host workflow, we choose local practicality while still borrowing good ideas.
**Because:** Droi runs on the user's computer with a local Host, and some Factory App patterns assume a cloud service that Droi does not need ([ADR 0012](./docs/adr/0012-the-host-runs-on-its-own-and-clients-connect-to-many-hosts-directly.md)). Parity is a source of ideas, not a requirement.
**Example:** Dropping Droi's per-agent git worktree isolation, or adopting cloud-only defaults just to match Factory App, is rejected. Where Factory App solves a problem better, Droi borrows the idea and adapts it to the local Host.

## Changelog

- 2026-12-29 — Initial set of 8 principles, agreed with Clive.
