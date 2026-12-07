<coding_guidelines>
# Repository Guidelines

Droi is a thin Client of the Droid Daemon. Use the domain vocabulary in `CONTEXT.md` across code, UI copy, comments, commits and issues; `docs/adr/` records architectural decisions and `docs/tla/` holds the TLA+2/TLC state-machine specs (`bash docs/tla/run-tlc.sh`).

## Maintained Scope

- `apps/native`: Go desktop app on MyGo 1.0 retained UI (`CGO_ENABLED=0`, macOS/Windows) and headless `droi host` / `droi-relay` (Linux); see `apps/native/README.md`. `apps/native/pkg/` is public API consumed by WeCom Droi (ADR 0022) and branded apps (ADR 0029).
- `apps/mobile`: Expo SDK 57 iPhone Client sharing `packages/daemon-layer` (`@droi/daemon-layer/*`), with Playwright E2E in `tests/mobile`. Check `https://docs.expo.dev/versions/v57.0.0/` or installed types and add Expo packages via `npx expo install` in `apps/mobile`.
- `apps/native/phone`: MyGo 1.0 iOS example sharing the Expo bundle ID (ADR 0041). Put Phone App features in `apps/mobile`; keep `phone` building and `internal/app/phone_test.go` passing.
- `apps/desktop` (Electron/web) was removed after 1.59.0; earlier ADRs remain as historical records.
- `github.com/kkkk2323/droid-sdk-go` (`apps/native/go.mod`) and `@droi/fake-daemon` (`tests/package.json`) come from `kkkk2323/droid-sdk-go`: tag there first, then bump both pins.

## Workflow & Validation

Work on a branch in a linked worktree (`git worktree add -b <branch> .worktrees/droi--<name>`). Run from the workspace root (never pass `-modfile=apps/native/go.mod` under `go.work`):

- **Fast loop while editing**: run targeted tests first (`pnpm vitest run <file>`, `go test ./apps/native/<pkg> -run <Pattern>`, `go test ./apps/native/pkg/l10n`), `"$(go env GOROOT)/bin/gofmt" -w apps/native`, `CGO_ENABLED=0 go tool mygo vet apps/native`, and `pnpm check`.
- **Before committing**:
  - TS / Phone App: `pnpm check && pnpm test`, plus `pnpm test:e2e:phone` when `apps/mobile`, `packages/daemon-layer` or Fake Daemon changes (`apps/mobile/DEVICE-CHECKLIST.md` for hardware-only checks).
  - Go / Native App: `CGO_ENABLED=0 go tool mygo vet apps/native`, `CGO_ENABLED=0 go vet ./apps/native/...` for `GOOS=darwin`, `windows` and `linux`, `go test ./apps/native/...`, `go test -cpu 1 ./apps/native/internal/app`, and `(cd apps/native && go tool mygo build -platform ios/simulator phone)` when `phone` or shared views change.

## MyGo 1.0 & UI Conventions

- Native views build a retained tree once on mount (`ui.Current()`): keep reactive state in `*ui.Signal[T]` / `*ui.Memo[T]`, never write signals inside a render body, branch with `ui.Show` / `ui.DynamicOn` / `ui.For`, and verify zero untracked reads or owned writes via `go tool mygo vet apps/native` and `h.assertClean()` in `ui.NewTester` (call `tt.Frame()` rather than `h.settle()` before asserting short-lived feedback timers).
- Use `k.DensePx(compact, comfortable)` (reactive `func() float32`) or `k.Style(...)` with `k.Dense(compact, comfortable)` for Density-dependent sizes (ADR 0026). Select UI elements by accessible role and label in `ui.NewTester` and Playwright (`getByRole` / `getByLabel`), using `data-testid` only when no accessible name fits.

## Specialized Tests & Runbooks

- Build desktop app: `go tool mygo build apps/native`. Window smoke test: `DROI_E2E=1 go test ./apps/native -run TestTheWindow -v`.
- Reference / README shots: `DROI_NATIVE_SHOTS=/tmp/shots go test ./apps/native/internal/app -v` and `DROI_README_SHOTS=1 go test ./apps/native/internal/app -run TestReadmeScreenshots`.
- Live Daemon tests via `droid-proxy` (`dp`): ask the user for `FACTORY_API_KEY` (never read `~/.config/dp/keys.txt`) and run `FACTORY_API_KEY=<key> FACTORY_API_BASE_URL=$(dp status | awk '/baseURL/ {print $2}') go test ./apps/native/pkg/host ./apps/native/pkg/gateway ./apps/native/internal/hostrun ./apps/native/internal/llmusage -run Live -v -timeout 30m`.
- Releases: `apps/native/docs/releases.md` (`scripts/release.sh <version>`). Profiling & frame budgets: `apps/native/docs/performance.md`.
</coding_guidelines>
