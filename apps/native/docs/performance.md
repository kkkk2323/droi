# Native app performance

How the MyGo native app (`apps/native`) compares with the Electron Desktop
Shell, measured on 2026-10-07. Both were version 1.33.5 (Electron 44.4.3) and
ran on one MacBook Pro (Apple M4 Pro, 48 GB, built-in 120 Hz display), each
with a fresh profile (`DROI_USER_DATA_DIR`) and a Daemon of its own, opening
the same Session of 1166 messages (the latest 400 load).

## Results

|                                               | Native     | Electron     |
| --------------------------------------------- | ---------- | ------------ |
| Launch to the Session list shown              | **0.95 s** | 2.9 s        |
| Launch to the long Session's transcript shown | **2.0 s**  | 4.1 s        |
| Processes, the Daemon left out                | **1**      | 4            |
| Memory 10 s after launch                      | **252 MB** | 640 MB       |
| Memory after 40 s idle                        | **103 MB** | 526 MB       |
| CPU while idle                                | 1.1%       | 1.2%         |
| CPU time for the same scroll                  | **1.2 s**  | 5.7 s        |
| App size                                      | **19 MB**  | 394 MB       |
| DMG                                           | **6.6 MB** | about 139 MB |

The Daemon's memory is the same on both sides (530 to 600 MB): it is the same
`droid` binary.

Scrolling the transcript (14 times up, 8 times down, 5 wheel notches each):

- Native: a frame takes 2.3 ms at the median, 4.7 ms at p99 and 8.1 ms at
  most; none missed the display's 8.3 ms.
- Electron: most frames keep the 120 Hz pace, but 3 gaps were longer than
  25 ms, the longest 158 ms (a long animation frame of 151 ms).

The two scrolling figures are measured differently: MyGo reports how long it
took to make each frame (`MYGO_FRAME_STATS`), Chromium only the time between
frames (`requestAnimationFrame`, `long-animation-frame`). Both show dropped
frames; the numbers are not otherwise comparable.

## How it was measured

- **Launch**: from `open -n` to the first frame that lists the Sessions, and
  to the first frame with the Session's transcript after the app is asked to
  open it. The 1.33.5 native app logged both under `DROI_BENCH=1` (one-off
  benchmark instrumentation, since removed; see `MYGO_FRAME_STATS` and
  `DROI_PPROF` below for profiling current builds); the Electron one was
  read through the DevTools protocol (`--remote-debugging-port`), waiting two
  animation frames after the DOM has them.
- **Memory**: the summed physical footprint (`footprint`) of the app's
  process tree without the Daemon and what it runs, 10 s after launch and
  again 40 s later.
- **CPU**: the CPU time (`ps -o time`) of the same processes over 30 s of
  idle, and before and after the scroll.
- Each launch figure is the median of two runs; they differed by less than
  5%.

## Why the native app scrolls smoothly

On MyGo 1.0, Droi mounts a **retained element tree** once (`View()`) and keeps
transcript updates **O(1)** in history length:

- `View()` builds the retained tree once on mount rather than re-running on
  every frame. Only reactive bindings (`*ui.Signal`, `*ui.Memo`, `ui.Show`,
  `ui.For`, `ui.DynamicOn`) whose inputs changed re-run.
- `pkg/transcript.IncrementalBuilder` updates only the active tail message on
  streaming deltas and tool-call updates (`BenchmarkIncrementalAppend8000`
  takes ~54 µs per streaming chunk on an 8,000-message Session;
  `TestIncrementalBudget8000Messages` in `pkg/sessionview/perf_test.go` enforces
  the O(1) budget).
- The virtualized transcript list lays out only visible rows, splits each reply
  into rows per block, tool call and Script sub-call, and decodes a tool call's
  JSON result once rather than per frame.

To look at frames yourself, run the app with `MYGO_FRAME_STATS=all`, which
logs how long each frame's reactive update, layout, paint and present took.

## The Phone App

The MyGo Phone App example (`apps/native/phone`, ADR 0041) against the Expo Phone App,
measured on 2026-11-18 on an iPhone 18 Pro Max (iOS 27.2, 120 Hz), 60 s per run, both 1.97.1
on the same long Session. "CPU" is
the share of one core; the compositor is `backboardd`, which puts the app's frames on screen.

|                                  | MyGo                       | Expo                    |
| -------------------------------- | -------------------------- | ----------------------- |
| Idle, a spinner on screen        | 6.6% (compositor 6.2%)     | 4.8% (compositor 11.4%) |
| Idle, nothing moving             | **0.3%** (compositor 1.2%) |                         |
| Scrolling without stopping       | 44% (compositor 26%)       | 46% (compositor 31%)    |
| Memory while scrolling           | **206 MiB**                | 340 MiB                 |
| Wake-ups a second, idle, spinner | 1206                       | **164**                 |
| App installed                    | **25 MB**                  | 61 MB                   |

Before the spinner asked for 30 frames a second, and MyGo's iPhone surface let the display
link tick that often (egoist/mygo#2004), a spinner on screen cost 22.9% of a core idle.
Go wakes up far more often than React Native does; that is what is left to win.

To measure it, with the iPhone connected and the app on the screen to measure:

```
xcrun xctrace record --instrument "Power Profiler" --instrument "Activity Monitor" \
  --device <udid> --all-processes --time-limit 60s --output run.trace
```

Attaching to the app (`--attach`) fails on iOS 27; recording everything still has each
process's CPU time, memory and wake-ups in the `activity-monitor-process-live` table
(`xcrun xctrace export --input run.trace --xpath …`). Instruments reports no power use per
app while the iPhone charges. When the recording ends after a second with "Device
disconnected", run `xcrun devicectl device info details --device <udid>` first, which
brings the connection back, and keep Xcode builds off the iPhone meanwhile.

## Finding what costs CPU

A frame should cost what is on screen and what changed, not what the history holds.
In MyGo 1.0, `View()` mounts the retained UI tree once (`ui.Current()`): frames do
not re-run `View()`. Only `*ui.Signal`, `*ui.Memo`, `ui.Show`, `ui.For` and
`ui.DynamicOn` closures subscribed to a changed signal re-run. `CGO_ENABLED=0 go tool mygo vet apps/native`
(`uivet`) statically flags untracked signal reads or owned writes inside views, and
`h.assertClean()` in `ui.NewTester` verifies zero reactive leaks at runtime. Animations
move in `Draw`, so their frames only paint: the pulses (`kit.Pulse`) and spinners
(`kit.Spinner`) at 30 Hz (`Painter.AnimationFrameRate`), and MyGo's loading indicators
once per display refresh while visible. Derivations over the Session list subscribe to
`a.listedSig` through `wsGroupsMemo` and `timeGroupsMemo` (`internal/app/sidebar.go`),
recomputing only when `a.listedSig` changes.

- **Retained frame & O(1) transcript benchmarks**: `BenchmarkRetainedFrames` (in
  `internal/app/retained_bench_test.go`) measures retained-frame cost (~3.77 µs for a
  Session switch over 4,379 Sessions + 372 subagents, ~17.6 µs idle frame on an
  8,000-message Session) and reports `made/op`, `measured/op`, `bindings/op` and
  `painted/op`. `BenchmarkIncrementalAppend8000` (in `pkg/transcript`) and
  `TestIncrementalBudget8000Messages` (in `pkg/sessionview`) guard O(1) streaming append
  (~54 µs/chunk at 8,000 messages).
- **Frame cost in a test**: `TestAFrameOverALongHistoryStaysCheap` (in
  `internal/app`, with `-v`) draws the window over 4,379 Sessions and 372 subagents
  and logs each frame's time and allocations; it fails over `frameBudget`. Add
  `-cpuprofile` or `-memprofile` (with `-memprofilerate 4096`) and read them with
  `go tool pprof`. The Fake Daemon does not start with more than about 5,000 Sessions.
- **A long Session in a test**: `TestALongTranscriptStaysCheap` (in `internal/app`, with
  `-v`) loads all 8,000 messages of a synthetic working Session and logs a frame's and a
  new tool call's time and allocations; it fails over `transcriptFrameBudget` or
  `liveCallBudget`. `TestALongSessionLetsGoOfWhatItRead` checks that what was read back
  goes once the transcript follows its end again or the Session is left. To measure a
  real Session, replay its `.jsonl` through the Fake Daemon in a local test of the same
  shape (the Fake Daemon takes a scenario of more than about 1 MB from a file, as
  `longTranscriptHarness` does).
- **The running app**: `MYGO_FRAME_STATS=all` logs each frame's reactive update, layout, paint and
  present; `DROI_PPROF=127.0.0.1:6061` serves Go's profiles
  (`/debug/pprof/profile?seconds=30`). Both need a restart, which ends the Sessions an
  agent runs through that Droi: try a build on another computer instead, with a throwaway
  `DROI_USER_DATA_DIR` that follows this computer's Gateway.
- **The installed app, without a restart**: `sample <pid> 5`, then name the Droi frames
  with `lipo Droi -thin arm64` and `go tool addr2line` on each offset plus `0x100000000`.
- **Its CPU over time**: `scripts/measure-cpu.py 60 <label> <log.jsonl>` reads the
  installed app's and its Daemon's CPU for 60 seconds; run it three times per version,
  with the window the same.
- **Another Mac**: an app started there over SSH may not reach this computer's Gateway on
  the local network ("no route to host": macOS's Local Network privacy), so forward it with
  `ssh -N -R 41418:127.0.0.1:41417 <host>` and add the computer there as `127.0.0.1:41418`.
