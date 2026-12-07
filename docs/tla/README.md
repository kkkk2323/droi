# Droi 隐式状态机清单与 TLA+2 形式化验证报告

本目录包含 Droi 全代码库（`apps/native`、`packages/daemon-layer`、`apps/mobile`）隐式有限状态机（Implicit FSM）的 TLA+2 形式化规约、TLC 模型检验配置与自动化验证脚本。所有专业术语均遵循仓库根目录下 [CONTEXT.md](../../CONTEXT.md) 的统一词汇表。

---

## 一、运行方法

执行脚本 [run-tlc.sh](./run-tlc.sh)（使用 `/opt/homebrew/opt/openjdk/bin/java` 与 `.cache/tla/tla2tools.jar`，缺失时自动下载）：

```bash
# 1. 验证全部修复后规约（BuggyMode = FALSE）：检验安全性不变量、时序活性与无死锁
bash docs/tla/run-tlc.sh

# 2. 复现全部真实代码缺陷（BuggyMode = TRUE）：验证每个 *_buggy.cfg 均能触发真实 TLC 反例
bash docs/tla/run-tlc.sh --demonstrate-bugs
```

---

## 二、TLA+ 规约套件与 TLC 验证原始指标

> 以下数据均来自 `bash docs/tla/run-tlc.sh` 与 `bash docs/tla/run-tlc.sh --demonstrate-bugs` 在 TLC 2.19（`-workers auto`，开启默认死锁检查）下的完整执行输出：

| TLA+ 模块 | 覆盖子系统 | 修复态 (`BuggyMode=FALSE`) 原始指标 | 缺陷态 (`BuggyMode=TRUE`) 最短反例 |
| --- | --- | --- | --- |
| [ConnectionFailover.tla](./ConnectionFailover.tla) | Client 配对连接、Relay 故障切换、SDK 控制器与 `suspend/resume` | `7,232,778` states generated / `480,480` distinct states / diameter `27` (0 errors, 0 deadlocks; 含反复恢复 `LivenessEventualConnect`) | 3 步违背 `SafetyNoFalseUnpaired` (`208` generated / `60` distinct)；并可触发 `SafetyControllerSync`、`SafetyNoExhaustedReuse` 与 `LivenessEventualConnect` 违背 |
| [HostDaemonSupervisor.tla](./HostDaemonSupervisor.tla) | Host、`Supervisor`、Daemon 重启及 `Droi's droid` 准备/切换 | `1,393,803` states generated / `375,612` distinct states / diameter `38` (0 errors, 0 deadlocks; 含 `LivenessHostStopsCleanly`) | 5 步违背 `SafetySingleSpawn` (`236` generated / `158` distinct)；并涵盖 `SafetyStatusMatchesRunning`、`SafetyNoResurrectionAfterHostStop`、`SafetyDroiDroidRespectsDisable`、`SafetyNoMissedKeyWakeup` |
| [KeyPoolRouting.tla](./KeyPoolRouting.tla) | `Key Pool` 会话粘性路由、`LLM Proxy` 池冷却、`Pool.Stop/Start`、`CacheWarmer` | `413,733` states generated / `53,240` distinct states / diameter `32` (0 errors, 0 deadlocks) | 4 步违背 `SafetySingleWarmInFlight` (`344` generated / `194` distinct)；并涵盖 `SafetyNoRevertToFailedKey`、`SafetyNoClosedLiveSink`、`SafetyCorrectPoolCooled`、`SafetyNoWarmEntryWhenOff` |
| [BackgroundPipelines.tla](./BackgroundPipelines.tla) | `Memory` 控制器启停与 `passing`、`Automation Run` 判定、`Loop` 保活 | `51,937` states generated / `8,064` distinct states / diameter `19` (0 errors, 0 deadlocks; 含跨重连双项活性) | 4 步违背 `SafetyNoMemPassWhileOff` (`96` generated / `69` distinct)；并涵盖 `SafetyNoFalseInterrupted`、`SafetyNoStaleLoopsOverwrite`、`LivenessMemoryActiveWhenEnabled`、`LivenessLoopPinConverges` |
| [DraftAndTurnLifecycle.tla](./DraftAndTurnLifecycle.tla) | `Draft Session`、`Scratch Workspace`、首轮发送、`Queued Question`/排队消息、`Compaction`/`View.Busy`、`Session Times` 时钟 | `11,977` states generated / `1,872` distinct states / diameter `15` (0 errors, 0 deadlocks; 含 `LivenessDraftRecovers`) | 5 步违背 `SafetySingleSessionNoHijack` (`131` generated / `95` distinct)；并涵盖 `SafetyNoLostPendingPrompt`、`SafetyNoDuplicateQueuedExec`、`SafetyCompactionAndBusySafe`、`SafetyNoClockSkewUnreadSuppression`、`LivenessDraftRecovers` |
| [WorkstreamOrchestration.tla](./WorkstreamOrchestration.tla) | `Workstream` 归档与生成、`report` 与 `turnEnded`、Lineage `takeOver/adopt`、`Compaction` 世代、`Subagent` 恢复 | `23,777` states generated / `4,320` distinct states / diameter `15` (0 errors, 0 deadlocks; 含 `LivenessCompactCompletes`) | 2 步违背 `SafetyLineageComplete` (`66` generated / `50` distinct)；并涵盖 `SafetyArchiveConsistent`、`SafetyNoLostReportOrNotice`、`SafetyCompactionAndSubagent` |
| [GatewayAndRelay.tla](./GatewayAndRelay.tla) | `Gateway` `Remote Access` 调和、`Relay` 隧道多路复用/流控/上传、`Updater` 更新状态机 | `1,551` states generated / `300` distinct states / diameter `9` (0 errors, 0 deadlocks; 含双项活性) | 4 步违背 `SafetyNoRelayWhenRemoteOff` (`66` generated / `54` distinct)；并涵盖 `SafetyCreditBounded`、`SafetyDownloadNotClobbered`、`LivenessHealthySocketProgress`、`LivenessServerUploadNoHang` |

---

## 三、全代码库隐式状态机（Implicit FSM）完整清单与状态转移矩阵

### 3.1 Host 基础设施、认证、Key Pool 与网关层

| 子系统 FSM | 源码位置 | 核心状态变量 | 状态集合与转移矩阵 |
| --- | --- | --- | --- |
| **Host & Daemon Supervisor** | `apps/native/pkg/host/supervisor.go`<br>`apps/native/pkg/host/host.go` | `Supervisor.{state.Status, running, child, attempt, timer, gen, events}`；`Host.{build, hookReady, anchors, updating, wasIn}` | `DaemonStopped` --(`Start`)--> `DaemonStarting` --(`Spawn`+健康检查+`Check(pid)`)--> `DaemonRunning` --(`child` 退出 / 健康失败)--> `DaemonRestarting` --(`timer` 退避)--> `DaemonStarting`；任意态 --(`Stop`)--> `DaemonStopped` |
| **Droi's droid 准备与模型缓存** | `apps/native/pkg/host/droi_droid.go` | `droiDroidState.{gen, prepGen, preparing, checking, checked, models, modelsFor, modelsBusy}`；`Settings.{DroidKind, DroiDroidVersion}` | `official` --(`EnableDroiDroid` -> `prepareDroiDroidWait`)--> `droi` (触发 `RestartDaemon`)；`DisableDroiDroid` 递增 `gen` 立即置 `DroidKind=""` |
| **Factory Auth 与多账号** | `apps/native/pkg/host/factory_auth.go`<br>`accounts.go`, `usage.go` | `FactoryAuth.{state.Status, login, cancelPoll, refreshing, loaded}` | `SignedOut` --(`SignIn` `/authorize/device`)--> `Pending` --(`poll` 成功 + `Handoff`)--> `SignedIn`；`CancelSignIn`/`SignOut` -> `SignedOut` |
| **Key Pool 路由与 KeyRotator** | `apps/native/pkg/keypool/pool.go`<br>`llmproxy/keys/usage.go`<br>`llmproxy/proxy/proxy.go` | `Pool.{stored.Mode, px, rotator, sinks, sessions, userPreferred}`；`KeyRotator.{usages, activeKey, usageRefreshDisabled, usageProbed, stopCh}` | 会话绑定 `unbound` --(`Route`)--> `bound(key, pool)` --(`401/403/402/429` -> `MarkKey*Error` + `EvictAndSwitch`)--> `cooled` + 重绑新 key；`Pool`: `stopped` <-> `running` |
| **CacheWarmer 缓存预热** | `apps/native/pkg/llmproxy/proxy/cachewarm.go` | `mode (off\|dry-run\|streaming\|idle\|smart)`, `entries[sid].{state, timer, cancel, sentAt, refreshes}` | `none` --(`Observe`)--> `scheduled` --(`fire` / `Probe`)--> `refreshing` --(`finish`)--> `scheduled`；`SetMode(off)` -> 清空 `entries` |
| **Gateway & Relay 隧道** | `apps/native/pkg/gateway/{gateway,relay}.go`<br>`internal/relay/{agent,server}.go` | `Gateway.{closed, remote, relay}`；`relay.Agent.{Status, tunnel.reqs, tunnel.socks}`；`relay.Server.{reqs, socks, credit, opened}` | `Agent`: `Off` -> `Connecting` -> `Connected` <-> `Retrying` / `Refused`；`Server` HTTP 请求: `uploading` -> `headReceived` -> `responded`；Socket: `dialing` -> `opened` -> `closed` |
| **App Updater** | `apps/native/internal/updates/updates.go` | `Updater.{state.Status, release, skipped, automatic}` | `Idle` -> `Checking` -> `UpToDate` / `Available` -> `Downloading` -> `Ready` / `Failed` |

### 3.2 Host 编排与后台流水线层

| 子系统 FSM | 源码位置 | 核心状态变量 | 状态集合与转移矩阵 |
| --- | --- | --- | --- |
| **Memory 控制器与流水线** | `internal/hostrun/memory.go`<br>`internal/memorywork/{controller,pipeline,session}.go` | `Controller.{passing, working, stop, poke, ctx}`；`state.json.{Sessions, Summaries, Phase2}` | `Stopped` <--(`Start`/`Stop`)--> `Idle` --(`tick`/`poke`/`UpdateNow` 获取 `passing`)--> `Fold` -> `Phase1(summarize)` -> `Phase2(Memory Summary)` -> `Idle` |
| **HostSession Runner** | `internal/hostsession/runner.go` | `following[sid].{inTurn, firstError, reply, turnID, asking}`；`ctl` (`keepConnected`) | `idle` --(`Open`+`AddUserMessage`)--> `turnPending(turnID)` --(`WorkingState(!Idle)`)--> `inTurn` --(`AgentTurnCompleted` / `ProcessExited` / `askOutcome` / `LostTouch`)--> `ended` |
| **Automation 调度与运行** | `internal/automationwork/{scheduler,sessions}.go`<br>`internal/automations/store.go` | `.lock` 文件锁；`Scheduler.{active, orphans, halfStarts, LastScheduled}`；`SessionStarter.{runs, opening, early}` | `scheduled` --(`tick`/`RunNow` -> `begin`)--> `active(started=F)` --(`Starter.Start`)--> `RunRunning(started=T)` --(`TurnEnded`/`Abandon`/`Delete`)--> `RunSucceeded`/`RunInterrupted`/`RunFailed` (`orphans`) |
| **Loop 保活机制** | `internal/loops/loops.go`<br>`internal/app/loops.go` | `loopsState.{byID, kept, gen, inFlight, queued, sigOnce, sig}` + `a.publishLoops()` | `CronStatusHeld` --(`keepWorkers`)--> `kept[id]=T` + `LoadSession(DisableInactivityTimeout=T)`；暂停/停止 -> `kept[id]=F` + `LoadSession(F)`，主线程经 `a.publishLoops()` 更新 `loopsSig` |
| **Workstream 协调与 Lineage** | `internal/workstream/{coordinator,lineage,tools}.go` | `Workstream.{OrchestratorID, PreviousOrchestratorIDs, ArchivedAt, Agents}`；`Agent.{SessionID, PreviousSessionIDs, ArchivedAt, Awaiting, ReportedSinceMessage, PendingModel}`；`queue[a]` | `Orchestrator`: `creating` -> `active` -> `archived`；`Agent`: `spawning` -> `awaiting(turn)` --(`report`/`turnEnded`)--> `idle` --(`archiveAgent`)--> `archived`；`/handoff` -> `lineage.takeOver`/`adopt` 接管会话 |
| **Compaction / Subagent / Transcript** | `pkg/compaction/compaction.go`<br>`pkg/subagents/subagents.go`<br>`pkg/transcript/{background,wake,queued}.go` | `Compaction.{Pending, Finished}`；`Subagent.{pending, running, completed, failed, cancelled, launched}`；`QueuedState` | `Compaction`: `Pending` -> `Done`/`Fail`；`Subagent`: `Launched` / `Running` -> 终态；`Queued`: `NotQueued` -> `QueuedWaiting` -> `QueuedAnswered`/`QueuedDismissed` |
| **Session Times & Unread** | `pkg/sessiontimes/store.go`<br>`internal/app/session_times.go` | `{SentAt, EndedAt, ShownAt}`；`a.times.viewed[id]`；`Store.Since` | `Unread` 判定为 `EndedAt > max(ShownAt, viewed[id])`；`Show` 后更新 `ShownAt` 并异步上报 |

### 3.3 Client 连接、交互界面与导航层

| 子系统 FSM | 源码位置 | 核心状态变量 | 状态集合与转移矩阵 |
| --- | --- | --- | --- |
| **Paired Computer 连接与切换** | `packages/daemon-layer/src/connection.ts`<br>`apps/mobile/src/connection/*` | `state (connecting\|connected\|reconnecting\|unpaired\|unreachable)`、`route`、`current`、`suspended`、`disposed`、`recoveryTimer` | `connecting` --(`choose`: 直连 2s 探测 -> Relay 探测 + `attemptInitialConnection`)--> `connected` / `unreachable` / `unpaired`；`connected` --(`WS drop`)--> `reconnecting` --(3 次耗尽)--> `scheduleRecovery(2s)`；`suspend` <-> `resume` |
| **Draft Session & Scratch Workspace** | `internal/app/{draft_session,new_session}.go`<br>`packages/daemon-layer/src/use-draft-session.ts`, `use-workspace-choice.ts` | 桌面 `(np *newSessionState).{creating, creatingSig, visitGen, draft, draftRevSig}` + `draftSession.{connGen, loaded}`；移动端 `WeakMap<DaemonConnection, Draft>`、`taken`、`NewSession.taking` | `Nil` -> `Opening` -> `Ready(loaded)` --(`FirstSend` `takeDraft`)--> `Promoted`（移除 `droi.draft`）或 --(`Leave`/`Switch`)--> `Closed`（销毁草稿与 `Scratch Workspace`） |
| **Turn / PendingPrompt / Queued / Prompt UI** | `internal/app/{composer,turn_rail,session}.go`<br>`pkg/sessionview/{view,composer,send,prompts,spec}.go`<br>`packages/daemon-layer/src/{use-turn,pending-prompt,use-queued-messages}.ts` | `WorkingState`, `sessionview.View.{compactingSig, promptErrSig, railBusy}`, `turnRail` (`jumpingTo` -> `v.SetRailBusy`), `pendingPrompt` | `Idle` --(`Send` / `takePending`)--> `Sending/Working` -> `Idle`；`Prompt`: `Pending` --(`Respond`)--> `Resolved`；`Queued`: `Queued` --(`edit/take`)--> `Composer` |

---

## 四、TLA+/TLC 发现的漏洞详情、反例追踪与代码修复映射

> 以下逐模块列出经 TLA+/TLC 形式化建模与检测的漏洞（含未在 TLA+ 主模块中单列但经侦察与源码对照确认的同源高危问题），并提供**精确 `file:line` 位置**、**违背的 TLA+ 不变量/活性**、**最短反例**以及**针对修复工程师 Concrete Fix Spec**。

### 模块 1：`ConnectionFailover.tla`（Client 连接与 Relay 故障切换）

| 编号 | 源码精确位置 | 违背的 TLA+ 性质与反例机制 | 具体修复规约 (`BuggyMode = FALSE` 映射) |
| --- | --- | --- | --- |
| **CF-1** | `packages/daemon-layer/src/connection.ts:216-248, 288-305` | **违背 `SafetyControllerSync`**：无 epoch 隔离的 `connect()` #1 在 `await choose()` 后遇到 `suspend()` -> `resume()` 启动 `connect()` #2；#1 恢复时 `disposed \|\| suspended` 均为 `false`，并发执行 `replaceController()` 销毁 #2 的连接或将 `connected` 覆写为 `unreachable`。 | 在 `createDaemonConnection` 中引入单调 `let connectEpoch = 0`。`start()`、`suspend()`、`resume()`、`scheduleRecovery()` 均递增 `connectEpoch`；`connect()` 在入口捕获 `const myEpoch = connectEpoch`，并在 `await choose()` 返回后及 `await controller.attemptInitialConnection()` 异常分支中检查 `if (disposed \|\| suspended \|\| myEpoch !== connectEpoch) return`。 |
| **CF-2** | `packages/daemon-layer/src/connection.ts:207-213, 224-227, 298-305` | **违背 `SafetyNoFalseUnpaired`**（3 步反例：`Init(directTarget="rejected", relayTarget="unreachable")` -> `TaskProbeDirect` -> `TaskProbeRelay` -> `connState="unpaired"`）：局域网 IP 遇陌生 Droi 返回 `401`（`direct="rejected"`）且此时 Relay 暂不可达时，`choose()` 返回 `pairing: 'rejected'`，导致 `resume()` 永久短路锁死。 | 修改 `choose()` (`L209-213`)：当配置了 `relay` 且 `viaRelay === 'unreachable'` 时，无论 `direct` 是否为 `'rejected'`，一律返回 `{ via: relay, pairing: 'unreachable' }`（交由 `scheduleRecovery()` 持续重试），仅当 `viaRelay === 'rejected'`（或无 `relay` 时 `direct === 'rejected'`）才进入 `unpaired(rejected-token)`。 |
| **CF-3** | `packages/daemon-layer/src/connection.ts:182, 209`<br>`apps/mobile/src/connection/connection-notices.tsx:142` | **违背 `LivenessEventualConnect`**：`checkPairing(relay)` 未传 `waitMs`，TCP/TLS 卡死时 `connect()` 永久阻塞在 `probing_relay`（即使直连此后恢复也无法退出）。 | 为 `checkPairing(relay, RELAY_WAIT_MS)` 传入超时（如 `5000ms` 的 `AbortController`）；`connection-notices.tsx:142` 对 `/meta` fetch 同样添加 `AbortSignal.timeout(5000)`。 |
| **CF-4** | `packages/daemon-layer/src/connection.ts:153-158, 250-266` | **违背 `SafetyControllerSync`**：`replaceController()` 未解绑 `previous` 的监听器，也未在回调校验 `ctrl === current`；僵尸控制器在 `destroy()` 期间发射 `connectionStatusChanged` 覆盖新连接状态。 | `replaceController()` 中在 `previous.destroy()` 前对 `subscriptions` 逐一调用 `previous.off(...)`；同时在 `controller.on('connectionStatusChanged', ...)` 外层包装捕获实例引用 `const ctrl = current`，仅当 `ctrl === current && !disposed` 时处理事件。 |
| **CF-5** | `packages/daemon-layer/src/connection.ts:220-223, 234, 261-265` | **违背 `SafetyNoExhaustedReuse`**：SDK 耗尽 `maxReconnectAttempts=3` 后进入 `scheduleRecovery()`，若 `choose()` 选中相同 `route`，`via !== route` 为假跳过 `replaceController()`，导致对已耗尽控制器调用 `attemptInitialConnection()`。 | 跟踪控制器耗尽状态 `let controllerExhausted = false`（在 `L261` 耗尽分支置 `true`，`replaceController()` 重置 `false`）；`L220` 改为 `if (via !== route \|\| controllerExhausted)` 时调用 `replaceController()`。 |
| **CF-6** | `apps/mobile/src/connection/connection-notices.tsx:144`<br>`apps/mobile/src/connection/computer-connection.tsx:22-29` | 活跃会话期间 `followRelay()` 变更 `computer.relay` 触发 `<Connected key=...>` 卸载重建与 `queries.clear()`；`token.isPending` 返回 `null` 卸载导航栈。 | `Connected` 的 `key` 仅锚定 `computer.id`（Relay/Address/Token 变更交由内部连接更新），且 `token.isPending` 时保留加载占位而非直接卸载导航栈。 |

---

### 模块 2：`HostDaemonSupervisor.tla`（Host 与 Daemon 监督器）

| 编号 | 源码精确位置 | 违背的 TLA+ 性质与反例机制 | 具体修复规约 (`BuggyMode = FALSE` 映射) |
| --- | --- | --- | --- |
| **HDS-1** | `apps/native/pkg/host/supervisor.go:146-173` | **违背 `SafetyStatusMatchesRunning`**：`Stop()` 在 `L156` 释放 `s.mu` 等待 `<-ch.done`（最长 12s），重锁后无条件执行 `s.setLocked(DaemonStopped)`；并发 `Start()` 在等待期间置 `running=true, gen++` 并拉起新 Daemon 后被 `Stop()` 覆盖为 `DaemonStopped`。 | `Stop()` 在 `L149` 记录 `stopGen := s.gen`；在 `L170` 重新加锁后检查 `if !s.running && s.gen == stopGen { s.setLocked(DaemonState{Status: DaemonStopped}) }`。 |
| **HDS-2** | `apps/native/pkg/host/supervisor.go:146-156, 176-179, 183-233` | **违背 `SafetySingleSpawn`**（5 步反例：`LaunchEnterSpawn` -> `SupStopBegin` -> `SupStart` -> `LaunchEnterSpawn`，`activeSpawns = 2`）：`launch(gen)` 在 `L208` 解锁执行 `Spawn(port)`，此时 `s.child == nil`；`Stop()`+`Start()` 立即启动第二个 `Spawn`，并发争夺 `KeyPool` 与 `hook-ready.json`。 | 在 `Supervisor` 增加 `launchWG sync.WaitGroup`（或 `spawning bool` + `spawnDone chan struct{}`），`launch(gen)` 全程持有 `launchWG`；`Stop()` 在等待 `ch.done` 之后、`Start()` 允许再次启动之前必须先等待在途 `launch` 彻底退出。 |
| **HDS-3** | `apps/native/pkg/host/host.go:150, 160, 183-196, 618, 632`<br>`accounts.go:118`; `droi_droid.go:309, 380` | **违背 `SafetyNoResurrectionAfterHostStop` & `LivenessHostStopsCleanly`**：`Host` 缺少停机标志与重启序列化，异步 `go h.RestartDaemon()` 在 `Host.Stop()` 返回后执行 `h.Daemon.Start()`，使已停止的 Host 复活孤儿 Daemon。 | 在 `Host` 增加 `stopMu` / `stopped bool` 与 `restartMu sync.Mutex` 及 `bgWG sync.WaitGroup`。`Host.Stop()` 置 `stopped = true` 并等待在途后台重启退出后再返回；`RestartDaemon()` 全程持 `restartMu` 且在 `Daemon.Stop()` 后、调用 `Daemon.Start()` 前校验 `!h.stopped`。 |
| **HDS-4** | `apps/native/pkg/host/droi_droid.go:222-229, 243-313` | **违背 `SafetyDroiDroidRespectsDisable`**：`DisableDroiDroid()` 置 `DroidKind=""` 后，未加锁运行的 `prepareDroiDroidWait()` 完成时无条件将 `st.DroidKind` 改回 `DroidDroi` 并重启 Daemon。 | 为 `droiDroidState` 增加递增 `gen uint64`（`DisableDroiDroid` 递增 `gen`）。`prepareDroiDroidWait` 启动前捕获 `myGen`，写入 `Settings` 及调用 `RestartDaemon` 前在锁内校验 `myGen == p.gen && !h.stopped`。 |
| **HDS-5** | `apps/native/pkg/host/droi_droid.go:373-383` | **违背 `SafetyNoMissedKeyWakeup`**：在 `Key Pool` 为空且 Daemon 处于 `DaemonStarting`（即将因 `ErrNoKeys` 失败进入退避睡眠）时调用 `AddPoolKey`，因仅检查 `Status == DaemonRestarting` 而漏掉唤醒。 | 在 `droi_droid.go:377-381` 将判断扩展为 `st.Status == DaemonRestarting \|\| st.Status == DaemonStarting`（并在 `Add` 前记录 `wasEmpty` 于加锁状态）。 |
| **HDS-6** | `apps/native/pkg/host/supervisor.go:116-130`<br>`factory_auth.go:176-214, 250-264, 431-504` | `setLocked` 持 `s.mu` 发送 `s.events <- st`（cap 64）有回调锁逆序死锁风险；`SignIn`/`CancelSignIn`/`AccessToken.refresh`/`poll` 缺锁与 epoch 保护导致轮询泄漏或登出复活。 | `setLocked` 改为锁外或非阻塞投递；`FactoryAuth` 持 `loginGen` 校验 `refresh()` 与 `poll()` 的 `ctx.Err()`，并在 `/authorize/device` 前后统一管理 `cancelPoll`。 |

---

### 模块 3：`KeyPoolRouting.tla`（Key Pool 路由、LLM Proxy 与 CacheWarmer）

| 编号 | 源码精确位置 | 违背的 TLA+ 性质与反例机制 | 具体修复规约 (`BuggyMode = FALSE` 映射) |
| --- | --- | --- | --- |
| **KPR-1** | `apps/native/pkg/keypool/pool.go:480-498` | **违背 `SafetyNoRevertToFailedKey`**：对已绑定会话（`active == true`），`L483` 仍把过时的 `presentedKey`（而非 `b.key`）传给 `SelectKeyForModel`，将 `p.sessions[sid]` 覆写回刚被驱逐/冷却的旧 key。 | 修改 `pool.go:483` 为 `wantKey, pool = r.SelectKeyForModel(b.key, model, nil)`。 |
| **KPR-2** | `apps/native/pkg/keypool/pool.go:350, 568-594`<br>`apps/native/pkg/llmproxy/diag/sink.go:65-69` | **违背 `SafetyNoClosedLiveSink`**：`Pool.Stop()` 在 `L571` 保留 `p.sinks` 并释放 `p.mu`，随后新 `Pool.Start()` 在 `L350` 覆盖 `p.sinks`，旧 `Stop()` 在 `L589` 关闭了新池子的 `usageSink`。 | `Pool.Stop()` 在 `L571` 锁内原子摘取 `sinks := p.sinks; p.sinks = nil`，在 `L587-592` 关闭局部变量 `sinks` 而非重新读取 `p.sinks`；`FileSink` 增加 `closed` 标记拒绝关闭后重开。 |
| **KPR-3** | `apps/native/pkg/llmproxy/proxy/proxy.go:326-327, 433` | **违背 `SafetyCorrectPoolCooled`**：`ServeHTTP` 在 `L327` 用 `Route()` 返回的 `wantPool` 覆盖局部变量 `pool`，随后请求遭遇 `402/429` 时 `L433` 错误地用 `wantPool` 冷却 `presentedKey`。 | 在 `proxy.go:433` 传入 `requestedPool`（实际计费池 `ModelBillingPool(model)`）而非被 `Route()` 覆盖的 `pool`。 |
| **KPR-4** | `apps/native/pkg/llmproxy/proxy/cachewarm.go:288, 329-341` | **违背 `SafetyNoWarmEntryWhenOff`**：`Observe()` 在锁外检查 `w.Mode() == CacheWarmingOff`，与 `SetMode(off)` 清空 `entries` 竞态，导致关闭后仍插入 `scheduled` 条目。 | 在 `Observe()` 获取 `w.mu.Lock()` 之后再次检查 `if w.Mode() == CacheWarmingOff { return }`。 |
| **KPR-5** | `apps/native/pkg/llmproxy/proxy/cachewarm.go:551-609, 692-766` | **违背 `SafetySingleWarmInFlight`**（4 步反例：`PoolStopBegin` -> `WarmProbeStart` -> `WarmProbeStart`，`warmInFlight = 2`）：`fire()` 与 `Probe()` 对同一 `warmEntry` 并发调用 `w.send` 且不加锁读取/更新 `e.sentAt`/`e.refreshes`；`SetMode(off)` 后旧 `Probe` 亦可能误触发新条目 `finish`。 | 统一 `e.state == "refreshing"` 单飞门控，并在 `w.mu` 下更新 `e.sentAt`/`e.refreshes`（`decide()` 在 `w.mu` 下或基于快照运行）；为每个 `warmEntry` 绑定 `entryGen` 并在 `SetMode(off)` 时取消旧 `e.cancel()`。 |
| **KPR-6** | `apps/native/pkg/llmproxy/keys/usage.go:447-457, 616-618, 838-879, 978` | `CanServePool`/`selectKeyForModel` 在 `RUnlock()` 后无锁读取 `*KeyUsage` 字段（数据竞争）；`KeyRotator.Stop()` 重复 `close(stopCh)` panic；首次刷新全 401/403 永久禁用刷新。 | 在 `r.mu.RLock()` 保护下读取或拷贝 `KeyUsage`；`Stop()` 使用 `sync.Once` 关闭 `stopCh`；区分 401/403 与未探活退避而不永久置 `usageRefreshDisabled`。 |

---

### 模块 4：`BackgroundPipelines.tla`（Memory、Automation 与 Loop）

| 编号 | 源码精确位置 | 违背的 TLA+ 性质与反例机制 | 具体修复规约 (`BuggyMode = FALSE` 映射) |
| --- | --- | --- | --- |
| **BP-1** | `apps/native/internal/hostrun/memory.go:49-65`<br>`internal/memorywork/controller.go:141-150, 207-220` | **违背 `LivenessMemoryActiveWhenEnabled`**：关闭后快速重开 Memory，`m.Start()` 先于异步 `go m.Stop()` 抢锁并看到 `c.stop != nil` 直接返回，随后 `go m.Stop()` 杀死控制器，导致 `MemoryEnabled=true` 但控制器永久死亡。 | 在 `hostrun/memory.go` 串行化启停（或复用控制器 `Start/Stop` 生命周期锁，消除 `go m.Stop()` 与 `m.Start()` 并发窗口），确保 `Stop` 同步等待旧 loop 退出后再置 `stop = nil`。 |
| **BP-2** | `apps/native/internal/memorywork/controller.go:102-126, 207-220` | **违背 `SafetyNoMemPassWhileOff`**（4 步反例：`MemUpdateNowQueue` -> `MemToggleOff` -> `MemUpdateNowAcquire` -> `memRanWhileOff = TRUE`）：`UpdateNow()` 阻塞在 `c.passing` 时，`Stop()` 替换出全新未取消的 `c.ctx`，唤醒后的 `UpdateNow()` 在停机态下跑完 Memory pass。 | `Controller` 维护递增 `gen uint64`（`Stop()` 递增 `gen` 并将 `c.ctx` 保持已取消直到 `Start()`）；`pass()` 在获取 `c.passing.Lock()` **之后**于 `c.mu` 内重新校验 `c.stop != nil && passGen == c.gen`。 |
| **BP-3** | `apps/native/internal/automationwork/sessions.go:96-121, 128-136, 146-155`<br>`scheduler.go:388-397, 540, 606-623` | **违背 `SafetyNoFalseInterrupted`**：`see` 收到 `TurnEnded` 后立即删除 `st.runs[sid]` 并异步 `go st.finish()`；`Scheduler.tick` 调用 `Abandon(r)` 时看到 `st.runs[sid] != r.RunID`，将已成功完成的任务误判为 `RunInterrupted` 并丢弃真实结果。 | 在 `SessionStarter` 中增加 `completing map[string]string`（或保留 `runs[sid]` 直到 `st.finish()` 完成后再移除，或 `Abandon` 检查 `!st.isCompleting(r.RunID)`），使已收到 `TurnEnded` 待落盘的运行绝不被 `Abandon` 抢占。 |
| **BP-4** | `apps/native/internal/app/loops.go:37-78, 81-106, 143-182` | **违背 `LivenessLoopPinConverges` & `SafetyNoStaleLoopsOverwrite`**：1) 同一 Session 的 `keepWorker(true)` 与 `keepWorker(false)` 并发乱序到达 Daemon，导致状态与 `kept[id]` 反转；2) 重连前慢速 `readLoops()` 覆盖新 Daemon 的 `byID`/`kept` 并向远端/新 Daemon 误发 unpin。 | 为 `loopsState` 引入连接世代 `gen uint64`（重连/切机递增），`readLoops` 与 `keepWorker` 回调校验 `gen == a.loops.gen && !a.following()`；为每个 `sessionID` 增加单飞串行队列/版本号，仅按最新期望值向 Daemon 发送 `LoadSession`；`loopsChanged(Deleted)` 补充调用 `a.redraw()`。 |
| **BP-5** | `internal/memorywork/pipeline.go:194-200, 421-427`<br>`internal/automationwork/scheduler.go:322-334`; `tools.go:178-216` | `pipeline.go:423` 达到 `MaxFailures=3` 后不重置 `Failures=0` 导致后续会话恢复后一次失败即永久放弃；`fold()` 在 `.jsonl` 落盘前误删 `started/*.json`；`Scheduler.Run` 未等待 `wg` 退出。 | `pipeline.go:423` 在推进 `SummarizedMtime` 时重置 `rec.Failures = 0`；`fold()` 对无文件的新 `started` 保留短暂宽限期；`Scheduler.Run` 在 `<-ctx.Done()` 后执行 `wg.Wait()` 再返回。 |

---

### 模块 5：`DraftAndTurnLifecycle.tla`（Draft Session、Prompt、Queued 与 Session Times）

| 编号 | 源码精确位置 | 违背的 TLA+ 性质与反例机制 | 具体修复规约 (`BuggyMode = FALSE` 映射) |
| --- | --- | --- | --- |
| **DTL-1** | `apps/native/internal/app/new_session.go:450-477, 646-705`<br>`apps/mobile/src/screens/new-session-screen.tsx:154-189` | **违背 `SafetySingleSessionNoHijack`**（5 步反例：连按两次 `UserTriggerStart` -> 两次 `StartGoroutineFinish` -> `sessionsCreated = 2`）：UI 线程未同步置 `s.creating = true`，双击创建两个会话；且离开 `"new"` 后异步完成仍强行 `a.Go(session)` 劫持导航。 | 在 `start()` UI 线程同步设置 `s.creating = true`；引入页面访问世代 `s.visitGen`（在 `App.Go` 进出 `"new"` 时递增），`startSession` 的 `Update` 回调校验 `a.route.Name == "new" && gen == s.visitGen`。 |
| **DTL-2** | `apps/native/internal/app/draft_session.go:53-66, 147-159`<br>`packages/daemon-layer/src/use-draft-session.ts:82-96` | **违背 `LivenessDraftRecovers`**：`openDraft` 获取 `id` 后在首帧看到 `Loaded` 前断连重连，`d.loaded` 仍为 `false`，导致 `lost = d.loaded && !now` 恒为 `false`，死草稿永久卡在 5s 错误重试循环。 | 当连接就绪（Daemon Connected）且 `d.id != ""` 但 `Store().LoadState(d.id)` 既非 `Loaded` 也非 `Loading`（或 `readDraftItems` 返回 session not found / 经历过断连世代变化）时触发重建草稿。 |
| **DTL-3** | `apps/native/internal/app/composer.go:104`<br>`packages/daemon-layer/src/pending-prompt.ts:18-21` | **违背 `SafetyNoLostPendingPrompt`**：`takePendingPrompt` 在 `AddUserMessage` 成功前就删掉了暂存的初始 prompt；发送期间断连导致初始消息永久丢失。 | 改为先发起 `AddUserMessage`（或标记 `inFlight`），仅在收到成功响应时才删除 `pendingPrompt`（或保留在错误态供回填）。 |
| **DTL-4** | `packages/daemon-layer/src/use-queued-messages.ts:86-115`<br>`apps/native/internal/app/composer.go:1099-1153` | **违背 `SafetyNoDuplicateQueuedExec`**：用户编辑排队消息 (`take()`) 时 Daemon 恰好消费并执行了该消息，`ResolveQueuedUserMessage("delete")` 失败被吞掉，前端仍把文本塞回输入框引发重复执行。 | `remove()` 在 RPC 失败时向上抛出（或返回 `boolean` 成功标记）；`take()` 仅当服务端明确确认删除成功时才返回正文回填输入框；同时为每条队列项增加 per-ID 在途锁防止双击。 |
| **DTL-5** | `apps/native/internal/app/composer.go:116-143`<br>`pkg/sessionview/view.go:534-541`; `internal/app/{turn_rail.go:328-343, session.go:152-160}` | **违背 `SafetyCompactionAndBusySafe`**：`/compact` 在 `compacting == true` 时仍可被触发，且 `SetCompacting(true)` 延迟到 `Update` 导致空窗期；`View.Busy()` 漏掉 `rail.jumpingTo` 导致翻页跳转与 `TrimOlderMessages` 并发冲突。 | `/compact` 入口检查 `placement != "" \|\| v.Compacting()` 并同步置位 `compactingSig`；`turnRail` 通过 `SetRailBusy` 将跳转/读取态纳入 `View.Busy()`；`forget()` 清理子会话前校验 `!a.views[x].Busy()`。 |
| **DTL-6** | `apps/native/internal/app/session_times.go:81-88, 95-108`<br>`packages/daemon-layer/src/session-times.ts:149-178, 218-236` | **违背 `SafetyNoClockSkewUnreadSuppression`**：客户端本地时钟领先 Host 时将本地 `Date.now()` 写入 `viewed[id]` 且永不清理，后续 Host 新回合结束时 `EndedAt < viewed[id]`，永久抑制未读提示。 | 客户端记录已读水位应锚定服务端时间（如 `max(EndedAt, hostTime)`）或在成功收到服务端 `ShownAt` 确认并按 `ServerTimeOffset` 对齐后淘汰本地临时 `viewed` 条目。 |

---

### 模块 6：`WorkstreamOrchestration.tla`（Workstream、Lineage、Compaction 与 Subagent）

| 编号 | 源码精确位置 | 违背的 TLA+ 性质与反例机制 | 具体修复规约 (`BuggyMode = FALSE` 映射) |
| --- | --- | --- | --- |
| **WS-1** | `apps/native/internal/workstream/coordinator.go:947-963, 1146-1200`<br>`apps/native/internal/workstream/tools.go:178-190, 259` | **违背 `SafetyArchiveConsistent`**（5 步反例：`WsArchiveBegin` -> `SendMsgCheck` -> `WsArchiveFinish` -> `SendMsgExecute` -> `mutatedArchived = TRUE`）：`Archive` 释放 `c.mu` 期间 `spawn_agent` 追加孤儿代理；`send_message` 在 `inOrder(a)` 外检查 `ArchivedAt` 导致在已归档代理上写入 `Awaiting=true`。 | `Archive` 在 `c.mu` 内先将 `w` 标记为 `Archiving`（拒绝一切新 `spawn_agent` / `send_message` / `SetAgentSettings`），并在 `c.mu` 与 `inOrder(a)` 内部再次校验 `w.ArchivedAt == "" && a.ArchivedAt == ""`。 |
| **WS-2** | `apps/native/internal/workstream/coordinator.go:983-998, 1252-1261`<br>`apps/native/internal/workstream/prompts.go:190-198` | **违背 `SafetyNoLostReportOrNotice`**：`report` 在 `serial(a)` 外先置 `ReportedSinceMessage=true` 再调用 `c.send(orch)`；若 `c.send` 失败，随后的 `turnEnded` 看到 `reported==true` 直接吞掉 `endNotice`，导致 `Orchestrator` 永久卡死；此外 `turnEnded` 3s `settleWait` 会丢弃被新回合打断的上一回合完成通知。 | 将 `report` 纳入 `serial(a)`，仅在 `c.send(orch)` 成功后再置 `ReportedSinceMessage = true`（失败则返回错误且保留 `endNotice` 兜底）；`turnEnded` 在检测到新回合活跃前先完成上一回合状态收敛与通知。 |
| **WS-3** | `apps/native/internal/workstream/lineage.go:236-298`<br>`internal/app/workstream_host.go:101-108` | **违背 `SafetyLineageComplete`**：`takeOver` 在 `Load(next)` 前释放 `c.mu` 且取消时仍 `Unfollow(prev)` 导致两端均失联；`adopt(S1->S3)` 跨多跳压缩链时遗漏中间会话 `S2`，永不归档。 | `takeOver` 先成功 `Sessions.Load(next)` 再在 `c.mu` 下切换 ID 并 `Unfollow(prev)`；`adopt` 沿压缩链收集全部中间跳加入 `Previous*IDs`；`pruneWsStates` 通过 `a.resolve(tab)` 识别已接管标签页。 |
| **WS-4** | `apps/native/pkg/compaction/compaction.go:53-93`<br>`apps/native/pkg/subagents/subagents.go:261-273, 341-358`<br>`apps/native/pkg/transcript/{background.go:211, wake.go:60}` | **违背 `SafetyCompactionAndSubagent`**：1) `Compaction` 缺少 `runID` 校验，旧回调清除新世代 `Pending`；2) `Task(resume: S1)` 时 `StateOf` 先于 `call.Result == nil` 检查旧 `run != nil`，将运行中子代理误显示为已完成；3) Transcript `script-completion` 两端解析字段错位（`<toolUse>` vs `<run>`）导致后台脚本永不完成。 | `CompactionLog` 为每次 `Start` 生成单调 `runID` 并在 `Finish/Fail` 校验匹配，且在锁内快照序后投递；`subagents.StateOf` 优先判断 `call.Result == nil`；统一 `background.go:211` 与 `wake.go:60` 的 `script-completion` ID 解析段。 |

---

### 模块 7：`GatewayAndRelay.tla`（Gateway、Relay 隧道与 App Updater）

| 编号 | 源码精确位置 | 违背的 TLA+ 性质与反例机制 | 具体修复规约 (`BuggyMode = FALSE` 映射) |
| --- | --- | --- | --- |
| **GR-1** | `apps/native/pkg/gateway/relay.go:41-69` | **违背 `SafetyNoRelayWhenRemoteOff`**（4 步反例：`GwReconcileRead` -> `GwDisableRemoteAccess` -> `GwReconcileSpawn`）：`ReconcileRelay` 在锁外读取 `RemoteAccess()` 后，加锁启动 `relay.Agent` 时未复核 `g.remote`，导致关闭 `Remote Access` 后 `Relay` 依然在后台建连运行。 | `ReconcileRelay` 在 `g.mu.Lock()` 内重新校验 `g.remote && !g.closed` 后才赋予 `g.relay` 并启动 `relay.Agent`。 |
| **GR-2** | `apps/native/internal/relay/agent.go:603-614` | **违背 `LivenessHealthySocketProgress`**：单条 `tunnel.read` 循环调用 `toLocal` 阻塞写入单个停滞 `localSocket` 的 `s.out` (cap 256)，一条慢 socket 引发整个 `Relay` 隧道队头死锁，其余全部健康请求与 socket 饥饿。 | `toLocal` 使用带 `default:` 的非阻塞 `select`（或每 socket 独立有界队列溢出即关闭该故障 socket 并向对端发送 `wclose`），严禁 `tunnel.read` 阻塞在单条子流通道上。 |
| **GR-3** | `apps/native/internal/relay/server.go:508-525, 630-632` | **违背 `LivenessServerUploadNoHang`**：`serverAgent.upload` 在 `r.Body.Read` 遇到非 EOF 错误时直接 `return` 而未关闭 `uploaded` 或通知 `failed`，导致 `serveHTTP` 与 Agent `bodyQueue` 永久挂死。 | 在 `upload` 的非 EOF 错误分支中向 `failed` 发送错误（或关闭取消信号通道 `close(failed)`/`cancel()`），确保 `serveHTTP` 立即中止并清理 `reqs[id]`。 |
| **GR-4** | `apps/native/internal/relay/server.go:430-436, 622` | **违背 `SafetyCreditBounded`**：`tunnelRequest.refund` 先执行 `credit.Add(n)` 再非原子判断 `if > bodyWindow { Store(bodyWindow) }`，与 `upload` 并发 `Add(-n)` 竞态，使流控额度突破 `bodyWindow`（甚至将扣减后的额度写回满窗）。 | 将 `refund` 改为基于 `credit.Load()` + `CompareAndSwap(cur, min(cur+n, bodyWindow))` 的无锁 CAS 循环。 |
| **GR-5** | `apps/native/internal/updates/updates.go:99-121, 125-151, 191-199` | **违背 `SafetyDownloadNotClobbered`**：`Check` 与 `Install` 在检查状态后释放 `u.mu` 才调用 `u.set(Checking/Downloading)`，允许并发 `Check` 或 `Skip` 覆盖正在进行的 `Downloading`。 | 将状态前置检查与 `u.setLocked(Checking / Downloading)` 合并在同一次 `u.mu` 临界区内原子完成。 |

---

## 五、已落地代码修复与回归测试核对表（Post-Fix Verification Mapping）

> 第四章中的历史行号记录了修复前基线（`dd7d270a`）的缺陷触发点；为避免后续代码演进导致行号腐化，以下表格按**包路径/文件 + 核心符号 + 确定性并发/状态机回归测试**锚定当前工作区已落地的修复实现。

| TLA+ 模块 (`BuggyMode = FALSE`) | 已落地修复源码文件与关键符号 | 对应回归测试文件 |
| --- | --- | --- |
| **ConnectionFailover.tla** | `packages/daemon-layer/src/connection.ts`（`createDaemonConnection` `connectEpoch`、`RELAY_WAIT_MS`、`choose()` Relay 暂不可达优先重试、`replaceController()` `previous.off` + `ctrl === current`、`controllerExhausted`、`updateConfig()`）；`apps/mobile/src/connection/{computer-connection,connection-notices}.tsx` | `packages/daemon-layer/src/connection.test.ts` |
| **HostDaemonSupervisor.tla** | `apps/native/pkg/host/supervisor.go`（`Supervisor.{stopMu, spawnMu, gen, eventQ, drainEvents}`、`Stop()` `stopGen` 守卫）；`pkg/host/host.go`（`Host.{stopped, restartMu, bgWG}`、`Stop()`、`RestartDaemon()`）；`pkg/host/droi_droid.go`（`droiDroidState.{gen, prepGen}`、`AddPoolKey` `DaemonStarting` 唤醒）；`pkg/host/factory_auth.go`（`FactoryAuth.loginGen`） | `apps/native/pkg/host/fsm_regression_test.go` |
| **KeyPoolRouting.tla** | `apps/native/pkg/keypool/pool.go`（`Pool.Route` `SelectKeyForModel(b.key, ...)`、`Pool.Stop` 锁内摘取 `p.sinks`）；`pkg/llmproxy/diag/sink.go`（`FileSink.closed`）；`pkg/llmproxy/proxy/proxy.go`（`ServeHTTP` `MarkKeyPoolError(key, requestedPool, ...)`）；`pkg/llmproxy/keys/{usage,plan}.go`（`KeyRotator` 锁内快照、`stopOnce`）；`pkg/llmproxy/proxy/cachewarm.go`（`CacheWarmer.Observe` 锁内复核 `CacheWarmingOff`、`fire`/`Probe` `e.state == "refreshing"` 单飞门控） | `apps/native/pkg/keypool/fsm_regression_test.go`<br>`apps/native/pkg/llmproxy/keys/fsm_regression_test.go`<br>`apps/native/pkg/llmproxy/proxy/fsm_regression_test.go` |
| **BackgroundPipelines.tla** | `apps/native/internal/hostrun/memory.go`（单飞合并 `reconcile`）；`internal/memorywork/{controller,pipeline}.go`（`Controller.{lifeMu, gen}`、`fold` 新建 `started/*.json` 宽限期、恢复会话重置 `Failures`）；`internal/automationwork/{sessions,scheduler,tools}.go` & `internal/automations/store.go`（`SessionStarter.completing`、`Scheduler.Run` `wg.Wait()`、原子 `Update`/`Save`）；`internal/app/loops.go`（`loopsState.{gen, inFlight, queued, sig}` + `App.publishLoops`） | `apps/native/internal/hostrun/memory_test.go`<br>`apps/native/internal/memorywork/controller_race_test.go`<br>`apps/native/internal/automationwork/sessions_race_test.go` |
| **DraftAndTurnLifecycle.tla** | `apps/native/internal/app/{new_session,draft_session,composer,turn_rail,session,session_times,app}.go` & `pkg/sessionview/{view,composer,send,prompts,spec}.go` & `pkg/sessiontimes/store.go`（`(np *newSessionState).{creating, creatingSig, visitGen}`、`draftSession.connGen`、`App.Close` 草稿清理、`View.{compactingSig, promptErrSig, railBusy, SetRailBusy, Busy}`、同步 `/compact` 守卫、`Store.LastRev` 与服务端时间锚定 `viewed`）；`packages/daemon-layer/src/{use-draft-session,pending-prompt,use-queued-messages,session-times,use-session-activity,use-older-messages,use-session-alerts}.ts`；`apps/mobile/src/screens/{new-session-screen,session-screen}.tsx` | `apps/native/internal/app/regression_test.go`<br>`packages/daemon-layer/src/use-draft-session.test.ts`<br>`packages/daemon-layer/src/pending-prompt.test.ts`<br>`packages/daemon-layer/src/use-queued-messages.test.ts`<br>`packages/daemon-layer/src/session-times.test.ts`<br>`packages/daemon-layer/src/use-session-activity-store.test.ts` |
| **WorkstreamOrchestration.tla** | `apps/native/internal/workstream/{coordinator,lineage,tools}.go` & `internal/app/workstream_host.go`（`Coordinator.archiving` 全链路门控、`report` `serial(a)` 先发后置位、`takeOver` 先 `Load` 后 `Unfollow`、多跳 `adopt` 收集、`pruneWsStates` `a.resolve(tab)`）；`pkg/compaction/compaction.go` & `packages/daemon-layer/src/compaction.ts`（`StartRun` `runID` 与每连接隔离）；`pkg/subagents/subagents.go`（`StateOf`）；`pkg/transcript/{background,wake,queued}.go` | `apps/native/internal/workstream/race_test.go`<br>`apps/native/pkg/compaction/compaction_test.go`<br>`packages/daemon-layer/src/compaction.test.ts` |
| **GatewayAndRelay.tla** | `apps/native/pkg/gateway/relay.go`（`Gateway.ReconcileRelay` `g.mu` 内复核 `g.remote && !g.closed`）；`internal/relay/agent.go`（`tunnel.toLocal` 非阻塞 `default` 防队头死锁）；`internal/relay/server.go`（`serverAgent.upload` 非 EOF 错误通知 `failed`、`tunnelRequest.refund` `CompareAndSwap` 有界流控、早期 `werr/wclose` 唤醒 `serveSocket`）；`internal/updates/updates.go`（`Updater` `u.mu` 内原子 `setLocked`） | `apps/native/pkg/gateway/fsm_regression_test.go`<br>`apps/native/internal/relay/fsm_regression_test.go`<br>`apps/native/internal/updates/fsm_regression_test.go` |

