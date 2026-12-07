------------------------ MODULE BackgroundPipelines ------------------------
(*
  Formal specification of Host Background Pipelines:
    1. Memory Controller & Pipeline (hostrun/memory.go, memorywork/controller.go, pipeline.go)
    2. Automation Scheduler & droi.automation Run/Abandon (automationwork/scheduler.go, sessions.go)
    3. Loop Worker Keep-Alive & Reconnect Sync (internal/app/loops.go)

  Modeled bugs (active when BuggyMode = TRUE):
    B1: Toggle OFF (go m.Stop()) followed quickly by Toggle ON (m.Start()):
        Start() sees c.stop != nil and returns no-op; Stop() then sets c.stop = nil,
        leaving memEnabled=TRUE with dead Memory controller (hostrun/memory.go:58-60, controller.go:141-150).
    B2: UpdateNow() blocked on c.passing captures run before Lock and reads c.ctx after Lock;
        Stop() installs a fresh uncancelled c.ctx without waiting on c.passing, letting
        UpdateNow() run a Memory pass while stopped (controller.go:102-126, 207-220).
    B3: Automation TurnEnded (see) deletes st.runs[sid] and spawns async go st.finish();
        Scheduler.tick -> abandon() sees st.runs[sid] != runID and falsely records
        RunInterrupted, dropping the real RunSucceeded outcome (sessions.go:128-155, scheduler.go:388-397).
    B4: Loop keepWorker(id, true) vs keepWorker(id, false) unserialized LoadSession calls
        execute out of order on Daemon, leaving Daemon pinned when loop is paused/deleted
        or unpinned when active (loops.go:143-182); plus stale-epoch readLoops() overwrite (loops.go:37-78).
*)
EXTENDS Naturals, FiniteSets

CONSTANTS
  BuggyMode

ASSUME BuggyMode \in BOOLEAN

MemGens == {1, 2, 3, 4}

VARIABLES
  (* --- 1. Memory Controller --- *)
  memEnabled,       \* Settings MemoryEnabled
  memCtrlRunning,   \* Controller has live run loop (c.stop != nil)
  memStopping,      \* Async go m.Stop() in flight
  memGen,           \* Repaired guard: controller generation epoch
  memPassing,       \* Mutex c.passing held
  memPassCaller,    \* {"none", "waiting"}
  memPassGen,       \* Epoch captured by UpdateNow before passing.Lock()
  memRanWhileOff,   \* Witness for B2

  (* --- 2. Automation TurnEnded vs Abandon --- *)
  autoRunState,     \* {"idle", "running", "ended_pending_finish", "succeeded", "interrupted"}
  autoInRunsMap,    \* Whether st.runs[sid] = runID
  autoFinishPending,\* Async go st.finish() queued
  autoTrueOutcome,  \* {"none", "succeeded", "lost"}
  autoFalseInterrupt,\* Witness for B3

  (* --- 3. Loop Keep-Alive & Reconnect Sync --- *)
  loopDaemonGen,    \* Daemon connection generation {1, 2}
  loopDesiredKeep,  \* Whether loop is currently active (CronStatusHeld)
  loopKeptMap,      \* a.loops.kept[id]
  loopDaemonPinned, \* Daemon's actual DisableInactivityTimeout state
  loopKeepRPCs,     \* BuggyMode bag of unserialized RPCs: <<pendingTrue, pendingFalse>>
  loopRPCInFlight,  \* Repaired mode: single RPC currently on wire ("none", "true", "false")
  loopRPCQueued,    \* Repaired mode: coalesced desired next RPC ("none", "true", "false")
  loopReadInFlight, \* {"none", "g1"} stale ListCrons from daemon gen 1
  loopStaleOverwrote\* Witness for B4

vars == <<
  memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memPassCaller, memPassGen, memRanWhileOff,
  autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
  loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
  loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote
>>

NextMemGen(g) == IF g = 4 THEN 1 ELSE g + 1

Init ==
  /\ memEnabled = TRUE
  /\ memCtrlRunning = TRUE
  /\ memStopping = FALSE
  /\ memGen = 1
  /\ memPassing = FALSE
  /\ memPassCaller = "none"
  /\ memPassGen = 1
  /\ memRanWhileOff = FALSE

  /\ autoRunState = "idle"
  /\ autoInRunsMap = FALSE
  /\ autoFinishPending = FALSE
  /\ autoTrueOutcome = "none"
  /\ autoFalseInterrupt = FALSE

  /\ loopDaemonGen = 1
  /\ loopDesiredKeep = FALSE
  /\ loopKeptMap = FALSE
  /\ loopDaemonPinned = FALSE
  /\ loopKeepRPCs = <<0, 0>>
  /\ loopRPCInFlight = "none"
  /\ loopRPCQueued = "none"
  /\ loopReadInFlight = "none"
  /\ loopStaleOverwrote = FALSE

-----------------------------------------------------------------------------
(* 1. Memory Controller & Pass *)

\* Toggle OFF is ALWAYS enabled regardless of memPassing!
MemToggleOff ==
  /\ memEnabled
  /\ memEnabled' = FALSE
  /\ IF BuggyMode
     THEN /\ memStopping' = TRUE
          /\ UNCHANGED <<memCtrlRunning, memGen>>
     ELSE /\ memCtrlRunning' = FALSE
          /\ memStopping' = FALSE
          /\ memGen' = NextMemGen(memGen)
  /\ UNCHANGED <<memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

MemAsyncStopExecute ==
  /\ BuggyMode
  /\ memStopping
  /\ memStopping' = FALSE
  /\ memCtrlRunning' = FALSE
  /\ memGen' = NextMemGen(memGen)
  /\ UNCHANGED <<memEnabled, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

MemToggleOn ==
  /\ ~memEnabled
  /\ memEnabled' = TRUE
  /\ IF BuggyMode
     THEN IF ~memCtrlRunning
          THEN /\ memCtrlRunning' = TRUE
               /\ memGen' = NextMemGen(memGen)
          ELSE UNCHANGED <<memCtrlRunning, memGen>>
     ELSE /\ memCtrlRunning' = TRUE
          /\ memGen' = NextMemGen(memGen)
  /\ UNCHANGED <<memStopping, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

MemUpdateNowQueue ==
  /\ memEnabled /\ memCtrlRunning
  /\ memPassCaller = "none"
  /\ memPassCaller' = "waiting"
  /\ memPassGen' = memGen
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memRanWhileOff,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

MemUpdateNowAcquire ==
  /\ memPassCaller = "waiting"
  /\ ~memPassing
  /\ IF ~BuggyMode /\ (~memCtrlRunning \/ ~memEnabled \/ memPassGen /= memGen)
     THEN /\ memPassCaller' = "none"
          /\ UNCHANGED <<memPassing, memRanWhileOff>>
     ELSE /\ memPassing' = TRUE
          /\ memPassCaller' = "none"
          /\ IF ~memEnabled \/ ~memCtrlRunning
             THEN memRanWhileOff' = TRUE
             ELSE UNCHANGED memRanWhileOff
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassGen,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

MemPeriodicPassStart ==
  /\ memEnabled /\ memCtrlRunning
  /\ ~memPassing
  /\ memPassing' = TRUE
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassCaller, memPassGen, memRanWhileOff,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

MemPassFinish ==
  /\ memPassing
  /\ memPassing' = FALSE
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassCaller, memPassGen, memRanWhileOff,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

-----------------------------------------------------------------------------
(* 2. Automation Run vs TurnEnded vs Abandon (B3) *)

AutoStartRun ==
  /\ autoRunState \in {"idle", "succeeded", "interrupted"}
  /\ ~autoFinishPending
  /\ autoRunState' = "running"
  /\ autoInRunsMap' = TRUE
  /\ autoTrueOutcome' = "none"
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoFinishPending, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

AutoTurnEnded ==
  /\ autoRunState = "running"
  /\ autoRunState' = "ended_pending_finish"
  /\ autoTrueOutcome' = "succeeded"
  /\ autoFinishPending' = TRUE
  /\ autoInRunsMap' = IF BuggyMode THEN FALSE ELSE TRUE
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

\* Genuine lost-touch while running (without TurnEnded): clears autoInRunsMap so Abandon legitimately interrupts
AutoLoseTouch ==
  /\ autoRunState = "running"
  /\ autoInRunsMap
  /\ autoInRunsMap' = FALSE
  /\ autoTrueOutcome' = "lost"
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoRunState, autoFinishPending, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

AutoFinishCallback ==
  /\ autoFinishPending
  /\ autoFinishPending' = FALSE
  /\ autoInRunsMap' = FALSE
  /\ IF autoRunState = "ended_pending_finish"
     THEN autoRunState' = "succeeded"
     ELSE UNCHANGED autoRunState
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

\* Scheduler.tick -> s.abandon() runs freely in BOTH BuggyMode and Repaired mode!
\* In Repaired mode, Abandon returns FALSE when autoInRunsMap \/ autoFinishPending (safe no-op).
AutoAbandonTick ==
  /\ autoRunState \in {"running", "ended_pending_finish"}
  /\ IF ~autoInRunsMap /\ (BuggyMode \/ ~autoFinishPending)
     THEN /\ autoRunState' = "interrupted"
          /\ IF autoTrueOutcome = "succeeded"
             THEN autoFalseInterrupt' = TRUE
             ELSE UNCHANGED autoFalseInterrupt
     ELSE UNCHANGED <<autoRunState, autoFalseInterrupt>>
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoInRunsMap, autoFinishPending, autoTrueOutcome,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

-----------------------------------------------------------------------------
(* 3. Loop Keep-Alive & Reconnect Sync (B4) *)

LoopToggleKeep ==
  /\ LET nextKeep == ~loopDesiredKeep
         wantStr == IF nextKeep THEN "true" ELSE "false"
     IN
     /\ loopDesiredKeep' = nextKeep
     /\ loopKeptMap' = nextKeep
     /\ IF BuggyMode
        THEN /\ IF nextKeep
                THEN loopKeepRPCs' = <<loopKeepRPCs[1] + 1, loopKeepRPCs[2]>>
                ELSE loopKeepRPCs' = <<loopKeepRPCs[1], loopKeepRPCs[2] + 1>>
             /\ UNCHANGED <<loopRPCInFlight, loopRPCQueued>>
        ELSE \* Repaired: single in-flight RPC + coalesced desired next state (preserves wire RPC!)
             /\ IF loopRPCInFlight = "none"
                THEN /\ loopRPCInFlight' = wantStr
                     /\ loopRPCQueued' = "none"
                ELSE /\ loopRPCQueued' = wantStr
                     /\ UNCHANGED loopRPCInFlight
             /\ UNCHANGED loopKeepRPCs
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDaemonPinned, loopReadInFlight, loopStaleOverwrote>>

LoopRPCKeepTrue ==
  /\ BuggyMode
  /\ loopKeepRPCs[1] > 0
  /\ loopKeepRPCs' = <<loopKeepRPCs[1] - 1, loopKeepRPCs[2]>>
  /\ loopDaemonPinned' = TRUE
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap,
               loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

LoopRPCKeepFalse ==
  /\ BuggyMode
  /\ loopKeepRPCs[2] > 0
  /\ loopKeepRPCs' = <<loopKeepRPCs[1], loopKeepRPCs[2] - 1>>
  /\ loopDaemonPinned' = FALSE
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap,
               loopRPCInFlight, loopRPCQueued, loopReadInFlight, loopStaleOverwrote>>

LoopSerializedRPCFinish ==
  /\ ~BuggyMode
  /\ loopRPCInFlight /= "none"
  /\ loopDaemonPinned' = (loopRPCInFlight = "true")
  /\ IF loopRPCQueued /= "none"
     THEN /\ loopRPCInFlight' = loopRPCQueued
          /\ loopRPCQueued' = "none"
     ELSE /\ loopRPCInFlight' = "none"
          /\ UNCHANGED loopRPCQueued
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopKeepRPCs, loopReadInFlight, loopStaleOverwrote>>

\* Daemon reconnects: new Daemon starts unpinned; Host reads loops and re-queues keepWorkers
LoopDaemonReconnect ==
  /\ loopDaemonGen = 1
  /\ loopDaemonGen' = 2
  /\ loopReadInFlight' = "g1"
  /\ loopDaemonPinned' = FALSE
  /\ IF ~BuggyMode
     THEN \* Repaired: reconnect clears kept and re-reconciles desired keep state on new Daemon
          /\ loopKeptMap' = loopDesiredKeep
          /\ IF loopDesiredKeep
             THEN IF loopRPCInFlight = "none"
                  THEN /\ loopRPCInFlight' = "true"
                       /\ loopRPCQueued' = "none"
                  ELSE /\ loopRPCQueued' = "true"
                       /\ UNCHANGED loopRPCInFlight
             ELSE UNCHANGED <<loopRPCInFlight, loopRPCQueued>>
          /\ UNCHANGED loopKeepRPCs
     ELSE UNCHANGED <<loopKeptMap, loopKeepRPCs, loopRPCInFlight, loopRPCQueued>>
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDesiredKeep, loopStaleOverwrote>>

LoopStaleReadReturn ==
  /\ loopReadInFlight = "g1"
  /\ loopReadInFlight' = "none"
  /\ IF BuggyMode /\ loopDaemonGen = 2
     THEN loopStaleOverwrote' = TRUE
     ELSE UNCHANGED loopStaleOverwrote
  /\ UNCHANGED <<memEnabled, memCtrlRunning, memStopping, memGen, memPassing, memPassCaller, memPassGen, memRanWhileOff,
               autoRunState, autoInRunsMap, autoFinishPending, autoTrueOutcome, autoFalseInterrupt,
               loopDaemonGen, loopDesiredKeep, loopKeptMap, loopDaemonPinned,
               loopKeepRPCs, loopRPCInFlight, loopRPCQueued>>

Next ==
  \/ MemToggleOff \/ MemAsyncStopExecute \/ MemToggleOn
  \/ MemUpdateNowQueue \/ MemUpdateNowAcquire \/ MemPeriodicPassStart \/ MemPassFinish
  \/ AutoStartRun \/ AutoTurnEnded \/ AutoLoseTouch \/ AutoFinishCallback \/ AutoAbandonTick
  \/ LoopToggleKeep \/ LoopRPCKeepTrue \/ LoopRPCKeepFalse \/ LoopSerializedRPCFinish
  \/ LoopDaemonReconnect \/ LoopStaleReadReturn

Spec ==
  /\ Init
  /\ [][Next]_vars
  /\ WF_vars(MemAsyncStopExecute)
  /\ WF_vars(MemUpdateNowAcquire)
  /\ WF_vars(MemPassFinish)
  /\ WF_vars(AutoFinishCallback)
  /\ WF_vars(LoopRPCKeepTrue)
  /\ WF_vars(LoopRPCKeepFalse)
  /\ WF_vars(LoopSerializedRPCFinish)
  /\ WF_vars(LoopStaleReadReturn)

-----------------------------------------------------------------------------
(* Safety Invariants & Liveness *)

TypeOK ==
  /\ memEnabled \in BOOLEAN
  /\ memCtrlRunning \in BOOLEAN
  /\ autoRunState \in {"idle", "running", "ended_pending_finish", "succeeded", "interrupted"}
  /\ loopDaemonPinned \in BOOLEAN

SafetyNoMemPassWhileOff ==
  ~memRanWhileOff

SafetyNoFalseInterrupted ==
  ~autoFalseInterrupt

SafetyNoStaleLoopsOverwrite ==
  ~loopStaleOverwrote

LivenessMemoryActiveWhenEnabled ==
  []( ([] memEnabled) => <> memCtrlRunning )

\* Verified across BOTH daemon generations (before and after reconnect)!
LivenessLoopPinConverges ==
  /\ (<>[](loopDesiredKeep)) => ([]<>(loopDaemonPinned))
  /\ (<>[](~loopDesiredKeep)) => ([]<>(~loopDaemonPinned))

=============================================================================
