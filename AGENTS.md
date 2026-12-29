<coding_guidelines>
# Repository Guidelines

Droi is a thin Client of the Droid Daemon. Read `CONTEXT.md` for the vocabulary
(Daemon, Desktop Shell, Gateway, Client, Pairing Token, Fake Daemon, ...),
`PRINCIPLES.md` for the durable rules on tradeoffs, and `docs/adr/` for the
decisions behind the layout. Use those names in code, comments, commits and
issues.

## What is maintained

Only two apps are maintained: the native app (`apps/native`, Go on MyGo, macOS and
Windows) and the Phone App (`apps/mobile`), with what they use: `packages/daemon-layer` and
`tests/mobile`. The Go SDK and the Fake Daemon they use live in their own repository,
[droid-sdk-go](https://github.com/kkkk2323/droid-sdk-go) (ADR 0021).

The Electron Desktop Shell and the web Client (`apps/desktop`) and their suites
(`tests/web`, `tests/electron`, `tests/live`) were removed after 1.59.0; the git history
before that has them, and the ADRs that describe them stay as the record of those decisions.
The release version lives in `apps/native/mygo.json`.

`apps/native/phone` is the same window drawn by MyGo on an iPhone, kept as an example until
MyGo's mobile support matures (ADR 0041). It is not what users install: keep it building and
its view tests passing (`internal/app/phone_test.go`), but put Phone App features in
`apps/mobile`. It has the Expo app's bundle identifier, so installing one replaces the other.

## Project Structure

```
apps/
├── native/     # The desktop app: Go on MyGo (macOS, Windows); see apps/native/README.md
│   ├── internal/app/   # The window: views and their tests against the Fake Daemon
│   ├── pkg/host/       # Host: settings, Daemon supervisor, sign-in, CLI login, Runtime Overlay
│   ├── internal/...    # memorywork (Memory), computer, updates, slash, ...
│   ├── phone/          # The MyGo Phone App example (ADR 0041): the same window on an iPhone
│   └── pkg/...         # Public, for WeCom Droi (ADR 0022): host, gateway (Remote Access),
│                       # sessionview (a Session's transcript, Prompts, plain composer),
│                       # settingsview (Settings' Appearance, Session defaults, model picker),
│                       # l10n, kit, theme, transcript, ...; and for apps built on Droi
│                       # (ADR 0029): droiapp (the app), brand, extension, mcpserver, dashkit
└── mobile/     # Phone App: Expo SDK 57 iPhone Client (expo-router under src/app,
                # screens under src/screens, hardware behind src/platform with
                # *.web.ts stand-ins for the tests); DEVICE-CHECKLIST.md
packages/
└── daemon-layer/  # @droi/daemon-layer: the Phone App's daemon layer (connection, Session
                   # state hooks, Gateway contract, local preferences); no DOM or Electron
tests/          # @droi/tests: the Playwright suites, one config per folder
└── mobile/        # The Phone App's web build against the Fake Daemon
scripts/        # install:phone, release.sh, test-native-app.sh, measure-cpu.py
docs/           # ADRs, agent docs, the README screenshot
```

The repository is a pnpm workspace plus a Go workspace (`go.work`); every command below runs
from the root. The root holds only workspace tooling (oxlint, oxfmt, vitest, TypeScript);
each app declares its own dependencies. TypeScript unit tests sit next to the code as
`*.test.ts` / `*.test.tsx` and run with vitest from the root; Go tests are `*_test.go`.

## Development Commands

| Command | Description |
|---------|-------------|
| `go run ./apps/native` | Run the native app (needs `droid` on PATH) |
| `go test ./apps/native/...` | Go unit tests and the native app's view tests |
| `pnpm test:native:app` | Run `apps/native/internal/app` view tests in parallel worker processes (default + `-cpu 1`; `--workers N`) |
| `go vet ./apps/native/...` | Once each with `GOOS=darwin`, `windows` and `linux`, as the PR workflow does |
| `go tool -modfile=apps/native/go.mod mygo build apps/native` | Build the native app (`.app` and `.dmg`; `-platform windows/amd64` for Windows) |
| `pnpm test` | Run vitest once |
| `pnpm test:e2e:phone` | Export the Phone App for web and run Playwright against it (Fake Daemon) |
| `pnpm install:phone` | Build a signed Release of the Phone App and install it on the connected iPhone |
| `pnpm typecheck` | TypeScript validation (root + shared daemon layer + Phone App + tests) |
| `(cd apps/native && go tool mygo build -platform ios/simulator phone)` | Build the MyGo Phone App example for the iOS simulator |
| `pnpm install:phone:mygo` | Build the MyGo Phone App example and install it on the connected iPhone (needs `xcodegen`) |
| `pnpm lint` / `pnpm lint:fix` | oxlint |
| `pnpm format` / `pnpm format:check` | oxfmt |
| `pnpm check` | format check + lint + typecheck |

## Working agreement

- Fix bugs and make small optimizations without asking first. For new features,
  interaction changes, new dependencies, public interfaces and architecture,
  propose first and wait for approval.
- While working and before each commit, run the checks for what you changed.
  Run the full Validation Workflow once, before opening the PR.
- For a bug that is hard to reproduce, a migration or a release, check as much
  as the risk needs.
- List unrelated problems at the end; do not fix them in the same change.
- For visible UI changes, compare screenshots and stop after two review rounds.
- Verify another agent's review comments before acting on them.

## Validation Workflow

Before opening a PR run `pnpm check && pnpm test`, and for Go changes
`"$(go env GOROOT)/bin/gofmt" -l apps/native`, `go vet` for darwin, windows and linux,
and `go test` over `./apps/native/...` plus `go test -cpu 1 ./apps/native/internal/app`
(as the PR workflow does: on one CPU a view test that races the Fake Daemon's answers fails
there, not in a Release; the workflow runs the view tests in shards of that binary, which
cover the same tests). Locally you can run `pnpm test:native:app` (wrapping
`.github/scripts/shard-go-tests.py`) in place of running `internal/app` single-threaded
twice—each worker runs in its own OS process (isolating MyGo 1.0's single-threaded reactive
runtime) across both default and `-cpu 1` modes. Format with that gofmt, which is go.mod's
Go: a `gofmt` on PATH from another Go lays out `pkg/l10n/zh.go` differently, and the PR
workflow rejects it (`go test ./apps/native` checks this too). Run
`pnpm test:e2e:phone` when the Phone App, the shared daemon layer or the Fake Daemon
changed. For what only an iPhone can show, walk `apps/mobile/DEVICE-CHECKLIST.md`. The PR
workflow also builds the MyGo Phone App example for the iOS simulator.

What must never break is code, not prose: `.claude/settings.json` and `.claude/hooks/` keep
keys out of reach and out of commits, refuse force pushes, pushes and commits to main, branch
switches in the main checkout and committed local pins, and run the checks above before a
Claude Code turn may end. `.claude/hooks/test.sh <main checkout> <worktree>` checks the hooks.

## droid-sdk-go

The Go SDK (`github.com/kkkk2323/droid-sdk-go`) and the Fake Daemon
(`@droi/fake-daemon`, which the Go SDK's `fakedaemon` package embeds) come from
[droid-sdk-go](https://github.com/kkkk2323/droid-sdk-go) at a tag. To change either, change
that repository (its README says how to rebuild the Fake Daemon), tag a release, then move
both pins here to it: `apps/native/go.mod` (`go get github.com/kkkk2323/droid-sdk-go@<tag>`
from `apps/native`) and `@droi/fake-daemon` in `tests/package.json`. While working on both,
`go work use <checkout>` and `link:<checkout>/fake-daemon` use a local checkout; do not
commit them.

The Phone App is pinned to Expo SDK 57 (ADR 0006). Expo changes its APIs every
SDK: read the versioned docs (`https://docs.expo.dev/versions/v57.0.0/`) or the
installed types before using an Expo module, and add Expo packages with
`npx expo install` from `apps/mobile` so the versions match the SDK.

## Releases and performance

- Releasing: `scripts/release.sh <version>`, after the changelog; steps in `apps/native/docs/releases.md`.
- CPU, memory or frame cost: how to measure and profile is in `apps/native/docs/performance.md`.

## Code Style

- Go: `gofmt`; no cgo in the desktop app (MyGo builds it with `CGO_ENABLED=0`), while the iOS
  example in `apps/native/phone` links its Go with Xcode's clang; platform code in
  `_windows.go` / `_other.go` (or `_darwin.go`) pairs
- TypeScript strict, `verbatimModuleSyntax`, `noUncheckedIndexedAccess`; the shared layer is
  imported as `@droi/daemon-layer/<module>` and uses relative imports inside itself
- The system's interface font for UI and JetBrains Mono for code (vendored as TTF in
  `apps/native/assets/fonts`; Geist stays for Settings → Font, ADR 0025). Sizes, radii and
  control heights come from `pkg/theme` and `pkg/kit`, and so do colours: `theme.Tokens`, or
  `dashkit.Palette` in a dashboard. Do not hard-code a colour in a view; add a token. A size
  that differs between Settings → Density's Compact and Comfortable is `k.Dense(compact, comfortable)`
  (ADR 0026).
- File naming: kebab-case for components, camelCase for utilities
- Git: Conventional Commits

## Testing

- The native app's view tests run `App.View` in MyGo's `ui.NewTester` (no window; click,
  type and read by text or label) against the real Fake Daemon, through the real SDK, so they
  cover everything but the window and the operating system. One test opens the window:
  `DROI_E2E=1 go test ./apps/native -run TestTheWindow -v` (macOS, a desktop session) builds
  the app with `-tags e2e`, which links MyGo's automation plugin, and drives the menu bar, a key
  and Quit through its socket, with no Daemon. Check installers and Windows behavior by hand,
  or drive the app with Cua Driver.
- Reference screens: `DROI_NATIVE_SHOTS=/tmp/shots go test ./apps/native/internal/app -v`
  writes each screen and its pixel diff against the recorded reference
- README screenshot: `DROI_README_SHOTS=1 go test ./apps/native/internal/app -run TestReadmeScreenshots`
  draws the native app against the Fake Daemon into `docs/screenshot.png` (skipped in a normal run)
- Prefer `getByRole` / `getByLabel` selectors in Playwright; add `data-testid` only when no accessible name fits
- E2E tests never need a Factory API key; they run against the Fake Daemon
- Live tests against a real Daemon, through the local droid-proxy (`dp`) with a cheap model.
  The key comes from the user: an agent never reads `~/.config/dp/keys.txt`; it asks for one.
  `FACTORY_API_KEY=<key> FACTORY_API_BASE_URL=$(dp status | awk '/baseURL/ {print $2}') go test ./apps/native/pkg/host ./apps/native/pkg/gateway ./apps/native/internal/hostrun -run Live -v -timeout 30m`
  (`DROI_LIVE_MODEL` defaults to `glm-5.3-flash`; the Daemon runs in a throwaway HOME so the key need not own this computer's Factory registration).
  `internal/hostrun`'s run the Host's Automations and Workstreams through its Gateway on Droi's droid
  (the newest under `~/Library/Application Support/Droi/droid/`; `DROID_PATH` picks another), macOS and Linux only
- After moving to a new droid, `DROI_LIVE_USE_CLI_LOGIN=1 DROID_PATH=<droid> go test ./apps/native/pkg/host -run TestLiveOverlaySkills -v`
  checks that it still lists the Workstream skills of the Runtime Overlay (ADR 0043). It uses this computer's droid login
  and sends no message to a model.

## Factory login

The native app hands its sign-in to the `droid` CLI (ADR 0015, `apps/native/pkg/host/cli_login.go`):
the two share one login, which the Daemon runs as. (The removed Electron Desktop Shell
used the CLI's device flow instead, ADR 0005.) More Factory accounts can be added in Settings:
each has its own folder, which the Daemon gets as `FACTORY_HOME_OVERRIDE`, linked to the CLI's
skills, settings and sessions (ADR 0017, `apps/native/pkg/host/accounts.go`).

## Factory API base URL

The native app passes `FACTORY_API_BASE_URL` to the Daemon when Settings has a
"Factory API base URL" (or its own environment sets it). Point it at droid-proxy
(`dp status` → baseURL) to route the Daemon's Factory traffic through the proxy.
</coding_guidelines>
