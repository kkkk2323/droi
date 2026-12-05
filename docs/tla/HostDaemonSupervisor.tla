----------------------- MODULE HostDaemonSupervisor -----------------------
(*
  Formal specification of Host, Supervisor, and DroiDroid lifecycle FSMs.

  Source files modeled:
    - apps/native/pkg/host/supervisor.go (Supervisor: Start, Stop, Restart, launch, scheduleRestart)
    - apps/native/pkg/host/host.go       (Host: Stop, RestartDaemon, Auth/Account async restarts)
    - apps/native/pkg/host/droi_droid.go (DisableDroiDroid, prepareDroiDroidWait, AddPoolKey)

  Modeled bugs (active when BuggyMode = TRUE):
    B1: Supervisor.Stop() unlocks s.mu during <-ch.done, then unconditionally sets
        state.Status = DaemonStopped without checking !running / gen, clobbering a
        concurrent Start() into DaemonStopped while running=TRUE & child!=nil.
    B2: Supervisor.launch(gen) unlocks s.mu during Spawn(port); concurrent Stop()+Start()
        (or Restart()) sees child=nil, returns immediately, and launches a second
        concurrent Spawn() racing on KeyPool / hook-ready.json / FACTORY_HOME_OVERRIDE.
    B3: Host.Stop() has no hostStopped guard or restart serialization; an in-flight
        async RestartDaemon() / prepareDroiDroidWait() calls Daemon.Start() after
        Host.Stop() completed, resurrecting an orphan Daemon process.
    B4: DisableDroiDroid() vs in-flight prepareDroiDroidWait() unconditionally sets
        droidKind="droi" on completion and restarts Daemon, silently overriding user disable.
    B5: AddPoolKey() only wakes DaemonRestarting, missing DaemonStarting when a key
        arrives right before Check(pid) fails with ErrNoKeys (delayed/missed wakeup).
*)
EXTENDS Naturals, FiniteSets

CONSTANTS
  BuggyMode

ASSUME BuggyMode \in BOOLEAN

LaunchSlots == {1, 2}
Gens        == {1, 2, 3, 4}
Statuses    == {"stopped", "starting", "running", "restarting"}
LaunchPhases == {"idle", "pre_spawn", "spawning", "health_check", "alive"}
DroiKinds   == {"official", "droi"}

VARIABLES
  hostStopped,     \* Host.Stop() has been called
  hostStopNeedsSup,\* Host.Stop() still needs to run its own Daemon.Stop() after stopMu
  hostStopReturned,\* Host.Stop() has returned to caller
  supRunning,      \* Supervisor.running
  supStatus,       \* Supervisor.state.Status
  supGen,          \* Supervisor.gen (bounded fresh token from Gens)
  hasChild,        \* Supervisor.child != nil
  childSlot,       \* Which launch slot owns s.child (0 if none)
  stopPhase,       \* {"idle", "waiting_exit"}
  stoppingSlot,    \* Slot captured by Stop() to wait on <-ch.done (0 if none)
  stopGen,         \* Gen captured by Stop() (used in repaired mode)
  launchPhase,     \* [LaunchSlots -> LaunchPhases]
  launchGen,       \* [LaunchSlots -> Gens \cup {0}]
  activeSpawns,    \* Number of goroutines currently inside s.Spawn(port)
  restartPending,  \* Pending async go h.RestartDaemon() actor ("none", "stopping", "starting")
  prepPhase,       \* DroiDroid prepare phase ("idle", "preparing")
  prepGen,         \* DroiDroid prepare generation token
  droiGen,         \* Incremented on Enable/Disable DroiDroid
  droidKind,       \* Settings.DroidKind ("official" or "droi")
  wantDroiDroid,   \* User intent for DroiDroid
  poolEmpty,       \* KeyPool has 0 keys when DroiDroid is active
  missedKeyWakeup, \* TRUE if AddPoolKey occurred during DaemonStarting without waking retry
  timerArmed       \* Supervisor backoff timer armed

vars == <<
  hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supStatus, supGen, hasChild, childSlot,
  stopPhase, stoppingSlot, stopGen, launchPhase, launchGen, activeSpawns,
  restartPending, prepPhase, prepGen, droiGen,
  droidKind, wantDroiDroid, poolEmpty, missedKeyWakeup, timerArmed
>>

FreshGen ==
  CHOOSE g \in Gens :
    g /= supGen /\ g /= stopGen /\ \A s \in LaunchSlots : launchPhase[s] = "idle" \/ launchGen[s] /= g

Init ==
  /\ hostStopped = FALSE
  /\ hostStopNeedsSup = FALSE
  /\ hostStopReturned = FALSE
  /\ supRunning = TRUE
  /\ supStatus = "starting"
  /\ supGen = 1
  /\ hasChild = FALSE
  /\ childSlot = 0
  /\ stopPhase = "idle"
  /\ stoppingSlot = 0
  /\ stopGen = 1
  /\ launchPhase = [s \in LaunchSlots |-> IF s = 1 THEN "pre_spawn" ELSE "idle"]
  /\ launchGen = [s \in LaunchSlots |-> IF s = 1 THEN 1 ELSE 0]
  /\ activeSpawns = 0
  /\ restartPending = "none"
  /\ prepPhase = "idle"
  /\ prepGen = 1
  /\ droiGen = 1
  /\ droidKind = "official"
  /\ wantDroiDroid = FALSE
  /\ poolEmpty = TRUE
  /\ missedKeyWakeup = FALSE
  /\ timerArmed = FALSE

-----------------------------------------------------------------------------
(* Supervisor.launch(gen) lifecycle *)

LaunchEnterSpawn(s) ==
  /\ launchPhase[s] = "pre_spawn"
  /\ supRunning /\ launchGen[s] = supGen
  /\ (~BuggyMode => activeSpawns = 0)
  /\ supStatus' = "starting"
  /\ launchPhase' = [launchPhase EXCEPT ![s] = "spawning"]
  /\ activeSpawns' = activeSpawns + 1
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supGen, hasChild, childSlot,
               stopPhase, stoppingSlot, stopGen, launchGen, restartPending,
               prepPhase, prepGen, droiGen, droidKind, wantDroiDroid,
               poolEmpty, missedKeyWakeup, timerArmed>>

LaunchAbortPreSpawn(s) ==
  /\ launchPhase[s] = "pre_spawn"
  /\ ~(supRunning /\ launchGen[s] = supGen)
  /\ launchPhase' = [launchPhase EXCEPT ![s] = "idle"]
  /\ launchGen' = [launchGen EXCEPT ![s] = 0]
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supStatus, supGen, hasChild, childSlot,
               stopPhase, stoppingSlot, stopGen, activeSpawns, restartPending,
               prepPhase, prepGen, droiGen, droidKind, wantDroiDroid,
               poolEmpty, missedKeyWakeup, timerArmed>>

LaunchFinishSpawn(s) ==
  /\ launchPhase[s] = "spawning"
  /\ activeSpawns' = activeSpawns - 1
  /\ IF supRunning /\ launchGen[s] = supGen /\ ~hasChild
     THEN /\ hasChild' = TRUE
          /\ childSlot' = s
          /\ launchPhase' = [launchPhase EXCEPT ![s] = "health_check"]
          /\ UNCHANGED <<launchGen>>
     ELSE /\ launchPhase' = [launchPhase EXCEPT ![s] = "idle"]
          /\ launchGen' = [launchGen EXCEPT ![s] = 0]
          /\ UNCHANGED <<hasChild, childSlot>>
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supStatus, supGen,
               stopPhase, stoppingSlot, stopGen, restartPending,
               prepPhase, prepGen, droiGen, droidKind, wantDroiDroid,
               poolEmpty, missedKeyWakeup, timerArmed>>

LaunchHealthSucceed(s) ==
  /\ launchPhase[s] = "health_check"
  /\ hasChild /\ childSlot = s
  /\ (droidKind = "official" \/ ~poolEmpty)
  /\ supStatus' = "running"
  /\ launchPhase' = [launchPhase EXCEPT ![s] = "alive"]
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supGen, hasChild, childSlot,
               stopPhase, stoppingSlot, stopGen, launchGen, activeSpawns,
               restartPending, prepPhase, prepGen, droiGen,
               droidKind, wantDroiDroid, poolEmpty, missedKeyWakeup, timerArmed>>

LaunchHealthFail(s) ==
  /\ launchPhase[s] = "health_check"
  /\ hasChild /\ childSlot = s
  /\ droidKind = "droi" /\ poolEmpty
  /\ hasChild' = FALSE
  /\ childSlot' = 0
  /\ launchPhase' = [launchPhase EXCEPT ![s] = "idle"]
  /\ launchGen' = [launchGen EXCEPT ![s] = 0]
  /\ IF supRunning /\ launchGen[s] = supGen
     THEN /\ supStatus' = "restarting"
          /\ timerArmed' = TRUE
     ELSE UNCHANGED <<supStatus, timerArmed>>
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supGen, stopPhase, stoppingSlot, stopGen, activeSpawns,
               restartPending, prepPhase, prepGen, droiGen,
               droidKind, wantDroiDroid, poolEmpty, missedKeyWakeup>>

ChildExit(s) ==
  /\ launchPhase[s] \in {"health_check", "alive"}
  /\ launchPhase' = [launchPhase EXCEPT ![s] = "idle"]
  /\ launchGen' = [launchGen EXCEPT ![s] = 0]
  /\ IF hasChild /\ childSlot = s
     THEN /\ hasChild' = FALSE
          /\ childSlot' = 0
          /\ IF supRunning /\ launchGen[s] = supGen
             THEN /\ supStatus' = "restarting"
                  /\ timerArmed' = TRUE
             ELSE UNCHANGED <<supStatus, timerArmed>>
     ELSE UNCHANGED <<hasChild, childSlot, supStatus, timerArmed>>
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supGen, stopPhase, stoppingSlot, stopGen, activeSpawns,
               restartPending, prepPhase, prepGen, droiGen,
               droidKind, wantDroiDroid, poolEmpty, missedKeyWakeup>>

BackoffTimerFire ==
  /\ timerArmed
  /\ supRunning
  /\ \E s \in LaunchSlots : launchPhase[s] = "idle"
  /\ LET s == CHOOSE x \in LaunchSlots : launchPhase[x] = "idle" IN
     /\ timerArmed' = FALSE
     /\ launchPhase' = [launchPhase EXCEPT ![s] = "pre_spawn"]
     /\ launchGen' = [launchGen EXCEPT ![s] = supGen]
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supStatus, supGen, hasChild, childSlot,
               stopPhase, stoppingSlot, stopGen, activeSpawns, restartPending,
               prepPhase, prepGen, droiGen, droidKind, wantDroiDroid,
               poolEmpty, missedKeyWakeup>>

-----------------------------------------------------------------------------
(* Supervisor.Start() and Supervisor.Stop() *)

SupStart ==
  /\ ~supRunning
  /\ ~hostStopped
  /\ (~BuggyMode => activeSpawns = 0)
  /\ \E s \in LaunchSlots : launchPhase[s] = "idle"
  /\ LET s == CHOOSE x \in LaunchSlots : launchPhase[x] = "idle"
         g == FreshGen
     IN
     /\ supRunning' = TRUE
     /\ supGen' = g
     /\ timerArmed' = FALSE
     /\ launchPhase' = [launchPhase EXCEPT ![s] = "pre_spawn"]
     /\ launchGen' = [launchGen EXCEPT ![s] = g]
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supStatus, hasChild, childSlot, stopPhase, stoppingSlot, stopGen,
               activeSpawns, restartPending, prepPhase, prepGen,
               droiGen, droidKind, wantDroiDroid, poolEmpty, missedKeyWakeup>>

SupStopBegin ==
  /\ ~hostStopped
  /\ stopPhase = "idle"
  /\ LET g == FreshGen IN
     /\ supRunning' = FALSE
     /\ supGen' = g
     /\ stopGen' = g
     /\ timerArmed' = FALSE
     /\ stoppingSlot' = childSlot
     /\ hasChild' = FALSE
     /\ childSlot' = 0
     /\ stopPhase' = "waiting_exit"
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supStatus, launchPhase, launchGen, activeSpawns,
               restartPending, prepPhase, prepGen, droiGen,
               droidKind, wantDroiDroid, poolEmpty, missedKeyWakeup>>

SupStopFinish ==
  /\ stopPhase = "waiting_exit"
  /\ (BuggyMode \/ (IF stoppingSlot = 0 THEN TRUE ELSE launchPhase[stoppingSlot] \notin {"health_check", "alive"}))
  /\ (~BuggyMode => \A s \in LaunchSlots : ~(launchPhase[s] = "spawning" /\ launchGen[s] /= supGen))
  /\ stopPhase' = "idle"
  /\ stoppingSlot' = 0
  /\ IF BuggyMode \/ (~supRunning /\ supGen = stopGen)
     THEN supStatus' = "stopped"
     ELSE UNCHANGED supStatus
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supGen, hasChild, childSlot, stopGen,
               launchPhase, launchGen, activeSpawns, restartPending,
               prepPhase, prepGen, droiGen, droidKind, wantDroiDroid,
               poolEmpty, missedKeyWakeup, timerArmed>>

-----------------------------------------------------------------------------
(* Host lifecycle: Host.Stop() vs async RestartDaemon() vs DroiDroid *)

HostTriggerAsyncRestart ==
  /\ ~hostStopped
  /\ restartPending = "none"
  /\ restartPending' = "stopping"
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supStatus, supGen, hasChild, childSlot,
               stopPhase, stoppingSlot, stopGen, launchPhase, launchGen, activeSpawns,
               prepPhase, prepGen, droiGen, droidKind, wantDroiDroid,
               poolEmpty, missedKeyWakeup, timerArmed>>

AsyncRestartStop ==
  /\ restartPending = "stopping"
  /\ stopPhase = "idle"
  /\ IF ~BuggyMode /\ hostStopped THEN
       /\ restartPending' = "none"
       /\ UNCHANGED <<supRunning, supGen, stopGen, timerArmed, stoppingSlot, hasChild, childSlot, stopPhase>>
     ELSE
       LET g == FreshGen IN
       /\ supRunning' = FALSE
       /\ supGen' = g
       /\ stopGen' = g
       /\ timerArmed' = FALSE
       /\ stoppingSlot' = childSlot
       /\ hasChild' = FALSE
       /\ childSlot' = 0
       /\ stopPhase' = "waiting_exit"
       /\ restartPending' = "starting"
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supStatus, launchPhase, launchGen, activeSpawns,
               prepPhase, prepGen, droiGen, droidKind, wantDroiDroid,
               poolEmpty, missedKeyWakeup>>

AsyncRestartStart ==
  /\ restartPending = "starting"
  /\ stopPhase = "idle"
  /\ (~BuggyMode => activeSpawns = 0)
  /\ IF ~BuggyMode /\ hostStopped THEN
       /\ restartPending' = "none"
       /\ UNCHANGED <<supRunning, supStatus, supGen, timerArmed, launchPhase, launchGen>>
     ELSE
       /\ ~supRunning
       /\ \E s \in LaunchSlots : launchPhase[s] = "idle"
       /\ LET s == CHOOSE x \in LaunchSlots : launchPhase[x] = "idle"
              g == FreshGen
          IN
          /\ supRunning' = TRUE
          /\ supGen' = g
          /\ timerArmed' = FALSE
          /\ launchPhase' = [launchPhase EXCEPT ![s] = "pre_spawn"]
          /\ launchGen' = [launchGen EXCEPT ![s] = g]
          /\ restartPending' = "none"
          /\ UNCHANGED supStatus
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, hasChild, childSlot, stopPhase, stoppingSlot, stopGen,
               activeSpawns, prepPhase, prepGen, droiGen,
               droidKind, wantDroiDroid, poolEmpty, missedKeyWakeup>>

HostStop ==
  /\ ~hostStopped
  /\ hostStopped' = TRUE
  /\ IF stopPhase = "idle" THEN
       LET g == FreshGen IN
       /\ supRunning' = FALSE
       /\ supGen' = g
       /\ stopGen' = g
       /\ timerArmed' = FALSE
       /\ stoppingSlot' = childSlot
       /\ hasChild' = FALSE
       /\ childSlot' = 0
       /\ stopPhase' = "waiting_exit"
       /\ UNCHANGED hostStopNeedsSup
     ELSE
       /\ supRunning' = FALSE
       /\ timerArmed' = FALSE
       /\ hostStopNeedsSup' = IF BuggyMode THEN FALSE ELSE TRUE
       /\ UNCHANGED <<supGen, stopGen, stoppingSlot, hasChild, childSlot, stopPhase>>
  /\ UNCHANGED <<hostStopReturned, supStatus, launchPhase, launchGen, activeSpawns,
               restartPending, prepPhase, prepGen, droiGen,
               droidKind, wantDroiDroid, poolEmpty, missedKeyWakeup>>

HostStopRunSupStop ==
  /\ hostStopped
  /\ hostStopNeedsSup
  /\ stopPhase = "idle"
  /\ LET g == FreshGen IN
     /\ supRunning' = FALSE
     /\ supGen' = g
     /\ stopGen' = g
     /\ timerArmed' = FALSE
     /\ stoppingSlot' = childSlot
     /\ hasChild' = FALSE
     /\ childSlot' = 0
     /\ stopPhase' = "waiting_exit"
     /\ hostStopNeedsSup' = FALSE
  /\ UNCHANGED <<hostStopped, hostStopReturned, supStatus, launchPhase, launchGen, activeSpawns,
               restartPending, prepPhase, prepGen, droiGen,
               droidKind, wantDroiDroid, poolEmpty, missedKeyWakeup>>

HostStopReturn ==
  /\ hostStopped
  /\ ~hostStopReturned
  /\ stopPhase = "idle"
  /\ (~BuggyMode => (~hostStopNeedsSup /\ restartPending = "none" /\ activeSpawns = 0 /\ ~supRunning /\ ~hasChild))
  /\ hostStopReturned' = TRUE
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, supRunning, supStatus, supGen, hasChild, childSlot,
               stopPhase, stoppingSlot, stopGen, launchPhase, launchGen, activeSpawns,
               restartPending, prepPhase, prepGen, droiGen,
               droidKind, wantDroiDroid, poolEmpty, missedKeyWakeup, timerArmed>>

EnableDroiDroid ==
  /\ ~hostStopped
  /\ prepPhase = "idle"
  /\ ~wantDroiDroid
  /\ wantDroiDroid' = TRUE
  /\ prepPhase' = "preparing"
  /\ prepGen' = droiGen
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supStatus, supGen, hasChild, childSlot,
               stopPhase, stoppingSlot, stopGen, launchPhase, launchGen, activeSpawns,
               restartPending, droiGen, droidKind,
               poolEmpty, missedKeyWakeup, timerArmed>>

DisableDroiDroid ==
  /\ ~hostStopped
  /\ wantDroiDroid
  /\ wantDroiDroid' = FALSE
  /\ droidKind' = "official"
  /\ droiGen' = IF droiGen = 4 THEN 1 ELSE droiGen + 1
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supStatus, supGen, hasChild, childSlot,
               stopPhase, stoppingSlot, stopGen, launchPhase, launchGen, activeSpawns,
               restartPending, prepPhase, prepGen,
               poolEmpty, missedKeyWakeup, timerArmed>>

FinishPrepareDroiDroid ==
  /\ prepPhase = "preparing"
  /\ prepPhase' = "idle"
  /\ IF BuggyMode \/ (~hostStopped /\ wantDroiDroid /\ prepGen = droiGen)
     THEN /\ droidKind' = "droi"
          /\ IF restartPending = "none" /\ ~hostStopped
             THEN restartPending' = "stopping"
             ELSE UNCHANGED restartPending
     ELSE UNCHANGED <<droidKind, restartPending>>
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supStatus, supGen, hasChild, childSlot,
               stopPhase, stoppingSlot, stopGen, launchPhase, launchGen, activeSpawns,
               prepGen, droiGen, wantDroiDroid,
               poolEmpty, missedKeyWakeup, timerArmed>>

AddPoolKey ==
  /\ ~hostStopped
  /\ poolEmpty
  /\ poolEmpty' = FALSE
  /\ IF droidKind = "droi" /\ supStatus = "starting"
     THEN IF BuggyMode
          THEN /\ missedKeyWakeup' = TRUE
               /\ UNCHANGED <<timerArmed, restartPending>>
          ELSE /\ IF restartPending = "none" THEN restartPending' = "stopping" ELSE UNCHANGED restartPending
               /\ UNCHANGED <<timerArmed, missedKeyWakeup>>
     ELSE UNCHANGED <<missedKeyWakeup, timerArmed, restartPending>>
  /\ UNCHANGED <<hostStopped, hostStopNeedsSup, hostStopReturned, supRunning, supStatus, supGen, hasChild, childSlot,
               stopPhase, stoppingSlot, stopGen, launchPhase, launchGen, activeSpawns,
               prepPhase, prepGen, droiGen, droidKind, wantDroiDroid>>

HostHaltedStutter ==
  /\ hostStopped /\ ~hostStopNeedsSup /\ hostStopReturned
  /\ ~supRunning
  /\ ~hasChild
  /\ stopPhase = "idle"
  /\ restartPending = "none"
  /\ activeSpawns = 0
  /\ UNCHANGED vars

Next ==
  \/ \E s \in LaunchSlots :
       LaunchEnterSpawn(s) \/ LaunchAbortPreSpawn(s) \/ LaunchFinishSpawn(s)
       \/ LaunchHealthSucceed(s) \/ LaunchHealthFail(s) \/ ChildExit(s)
  \/ BackoffTimerFire
  \/ SupStart \/ SupStopBegin \/ SupStopFinish
  \/ HostTriggerAsyncRestart \/ AsyncRestartStop \/ AsyncRestartStart
  \/ HostStop \/ HostStopRunSupStop \/ HostStopReturn
  \/ EnableDroiDroid \/ DisableDroiDroid \/ FinishPrepareDroiDroid
  \/ AddPoolKey
  \/ HostHaltedStutter

Spec ==
  /\ Init
  /\ [][Next]_vars
  /\ \A s \in LaunchSlots : WF_vars(LaunchEnterSpawn(s))
  /\ \A s \in LaunchSlots : WF_vars(LaunchAbortPreSpawn(s))
  /\ \A s \in LaunchSlots : WF_vars(LaunchFinishSpawn(s))
  /\ \A s \in LaunchSlots : WF_vars(LaunchHealthSucceed(s))
  /\ \A s \in LaunchSlots : WF_vars(LaunchHealthFail(s))
  /\ \A s \in LaunchSlots : WF_vars(stopPhase = "waiting_exit" /\ ChildExit(s))
  /\ WF_vars(SupStopFinish)
  /\ WF_vars(AsyncRestartStop)
  /\ WF_vars(AsyncRestartStart)
  /\ WF_vars(HostStopRunSupStop)
  /\ WF_vars(HostStopReturn)
  /\ WF_vars(BackoffTimerFire)

-----------------------------------------------------------------------------
(* Safety Invariants & Liveness *)

TypeOK ==
  /\ hostStopped \in BOOLEAN
  /\ hostStopNeedsSup \in BOOLEAN
  /\ hostStopReturned \in BOOLEAN
  /\ supRunning \in BOOLEAN
  /\ supStatus \in Statuses
  /\ supGen \in Gens
  /\ activeSpawns \in 0..2

SafetyStatusMatchesRunning ==
  (supRunning /\ hasChild) => (supStatus /= "stopped")

SafetySingleSpawn ==
  activeSpawns <= 1

SafetyNoResurrectionAfterHostStop ==
  hostStopReturned => (~supRunning /\ ~hasChild /\ activeSpawns = 0)

SafetyDroiDroidRespectsDisable ==
  (~wantDroiDroid) => (droidKind /= "droi")

SafetyNoMissedKeyWakeup ==
  ~missedKeyWakeup

LivenessHostStopsCleanly ==
  [](hostStopped => <> (hostStopReturned /\ ~supRunning /\ supStatus = "stopped" /\ stopPhase = "idle"))

=============================================================================
