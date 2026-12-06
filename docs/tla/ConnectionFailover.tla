------------------------ MODULE ConnectionFailover ------------------------
(*
  Formal specification of the Client's Paired Computer connection, Relay
  failover, SDK controller lifecycle, and suspend/resume state machine.

  Source files modeled:
    - packages/daemon-layer/src/connection.ts
    - packages/daemon-layer/src/pairing.ts
    - apps/mobile/src/connection/computer-connection.tsx
    - apps/mobile/src/connection/connection-notices.tsx

  Modeled bugs (active when BuggyMode = TRUE):
    B1: Un-epoched connect() vs suspend()/resume() race overwrites healthy
        "connected" state or destroys the active controller.
    B2: False permanent "unpaired" lock when direct LAN IP rejects the token
        (foreign host) while Relay is temporarily unreachable.
    B3: Unbounded Relay probe timeout (no AbortController waitMs) causes
        liveness failure (connection stalls forever in connecting/reconnecting).
    B4: Stale controller listeners not detached on replaceController(); a
        replaced controller emits connectionStatusChanged and corrupts state.
    B5: Reusing an exhausted SDK controller when recovery selects the same
        route instead of calling replaceController().
*)
EXTENDS Naturals, FiniteSets

CONSTANTS
  BuggyMode

ASSUME BuggyMode \in BOOLEAN

Tasks  == {1, 2}
Epochs == {1, 2, 3, 4}
Ctrls  == {1, 2, 3, 4}

ConnStates == {"connecting", "connected", "reconnecting", "unpaired", "unreachable"}
Routes     == {"direct", "relay"}
TaskPhases == {"idle", "probing_direct", "probing_relay", "connecting_ws"}
CtrlStates == {"unused", "fresh", "connected", "reconnecting", "exhausted", "detached"}

VARIABLES
  connState,         \* Current ConnectionState status
  route,             \* Current route ("direct" or "relay")
  suspended,         \* Host/app in background
  recoveryScheduled, \* recoveryTimer != null
  connEpoch,         \* Generation token (used in repaired mode)
  currentCtrl,       \* Currently active DaemonSessionController slot
  ctrlState,         \* [Ctrls -> CtrlStates]
  ctrlAttached,      \* [Ctrls -> BOOLEAN] whether status listener is active
  taskPhase,         \* [Tasks -> TaskPhases]
  taskEpoch,         \* [Tasks -> Epochs \cup {0}]
  taskVia,           \* [Tasks -> Routes]
  taskDirectRes,     \* [Tasks -> {"none", "ok", "rejected", "unreachable"}]
  directTarget,      \* Environment: LAN address outcome ("ok", "rejected", "unreachable")
  relayTarget,       \* Environment: Relay outcome ("ok", "unreachable")
  relayStalled,      \* Environment: Relay probe hangs if no timeout
  reusedExhausted    \* Safety witness: TRUE if attemptInitialConnection ran on exhausted ctrl

vars == <<
  connState, route, suspended, recoveryScheduled, connEpoch,
  currentCtrl, ctrlState, ctrlAttached,
  taskPhase, taskEpoch, taskVia, taskDirectRes,
  directTarget, relayTarget, relayStalled, reusedExhausted
>>

FreshEpoch ==
  CHOOSE e \in Epochs :
    e /= connEpoch /\ \A t \in Tasks : taskPhase[t] = "idle" \/ taskEpoch[t] /= e

FreshCtrl(usedSet) ==
  CHOOSE c \in Ctrls : c \notin usedSet /\ ctrlState[c] = "unused"

\* Replace currentCtrl with a fresh controller.
\* In BuggyMode, the previous controller keeps its listener attached (B4)!
ReplaceCtrl(nextCtrl, prevCtrl) ==
  /\ currentCtrl' = nextCtrl
  /\ ctrlState' =
       [ctrlState EXCEPT
         ![prevCtrl] = IF BuggyMode THEN @ ELSE "unused",
         ![nextCtrl] = "fresh"]
  /\ ctrlAttached' =
       [ctrlAttached EXCEPT
         ![prevCtrl] = IF BuggyMode THEN @ ELSE FALSE,
         ![nextCtrl] = TRUE]

Init ==
  /\ connState = "connecting"
  /\ route = "direct"
  /\ suspended = FALSE
  /\ recoveryScheduled = FALSE
  /\ connEpoch = 1
  /\ currentCtrl = 1
  /\ ctrlState = [c \in Ctrls |-> IF c = 1 THEN "fresh" ELSE "unused"]
  /\ ctrlAttached = [c \in Ctrls |-> c = 1]
  /\ taskPhase = [t \in Tasks |-> IF t = 1 THEN "probing_direct" ELSE "idle"]
  /\ taskEpoch = [t \in Tasks |-> IF t = 1 THEN 1 ELSE 0]
  /\ taskVia = [t \in Tasks |-> "direct"]
  /\ taskDirectRes = [t \in Tasks |-> "none"]
  /\ directTarget \in {"ok", "rejected", "unreachable"}
  /\ relayTarget \in {"ok", "unreachable"}
  /\ relayStalled \in BOOLEAN
  /\ reusedExhausted = FALSE

-----------------------------------------------------------------------------
(* Connect task progression: choose() -> replaceController -> attemptInitialConnection *)

\* Step 1 of choose(): probe direct gatewayUrl with DIRECT_WAIT_MS
TaskProbeDirect(t) ==
  /\ taskPhase[t] = "probing_direct"
  /\ LET d == directTarget IN
     IF d = "ok" THEN
       /\ taskDirectRes' = [taskDirectRes EXCEPT ![t] = "ok"]
       /\ taskVia' = [taskVia EXCEPT ![t] = "direct"]
       /\ taskPhase' = [taskPhase EXCEPT ![t] = "connecting_ws"]
       /\ UNCHANGED <<connState, route, suspended, recoveryScheduled, connEpoch,
                    currentCtrl, ctrlState, ctrlAttached, taskEpoch,
                    directTarget, relayTarget, relayStalled, reusedExhausted>>
     ELSE
       /\ taskDirectRes' = [taskDirectRes EXCEPT ![t] = d]
       /\ taskPhase' = [taskPhase EXCEPT ![t] = "probing_relay"]
       /\ UNCHANGED <<connState, route, suspended, recoveryScheduled, connEpoch,
                    currentCtrl, ctrlState, ctrlAttached, taskEpoch, taskVia,
                    directTarget, relayTarget, relayStalled, reusedExhausted>>

\* Step 2 of choose(): probe relayUrl.
\* In BuggyMode, waitMs = undefined so if relayStalled = TRUE, this hangs forever (B3).
\* In repaired mode, AbortController timeout resolves stalled probe as "unreachable".
TaskProbeRelay(t) ==
  /\ taskPhase[t] = "probing_relay"
  /\ (BuggyMode => ~relayStalled)
  /\ LET r == IF relayStalled THEN "unreachable" ELSE relayTarget
         d == taskDirectRes[t]
         \* BuggyMode B2: if direct="rejected" and viaRelay="unreachable", returns rejected!
         \* Repaired: relay is configured, so unreachable relay yields unreachable (recoverable).
         effectivePairing ==
           IF BuggyMode /\ r = "unreachable" /\ d = "rejected"
           THEN "rejected"
           ELSE r
         effectiveVia ==
           IF BuggyMode /\ r = "unreachable" /\ d = "rejected"
           THEN "direct"
           ELSE "relay"
     IN
     IF ~BuggyMode /\ taskEpoch[t] /= connEpoch THEN
       \* Stale epoch aborted before mutating state
       /\ taskPhase' = [taskPhase EXCEPT ![t] = "idle"]
       /\ taskEpoch' = [taskEpoch EXCEPT ![t] = 0]
       /\ taskDirectRes' = [taskDirectRes EXCEPT ![t] = "none"]
       /\ UNCHANGED <<connState, route, suspended, recoveryScheduled, connEpoch,
                    currentCtrl, ctrlState, ctrlAttached, taskVia,
                    directTarget, relayTarget, relayStalled, reusedExhausted>>
     ELSE IF suspended THEN
       /\ taskPhase' = [taskPhase EXCEPT ![t] = "idle"]
       /\ taskEpoch' = [taskEpoch EXCEPT ![t] = 0]
       /\ taskDirectRes' = [taskDirectRes EXCEPT ![t] = "none"]
       /\ UNCHANGED <<connState, route, suspended, recoveryScheduled, connEpoch,
                    currentCtrl, ctrlState, ctrlAttached, taskVia,
                    directTarget, relayTarget, relayStalled, reusedExhausted>>
     ELSE IF effectivePairing = "rejected" THEN
       /\ LET needReplace == (effectiveVia /= route) \/ (~BuggyMode /\ ctrlState[currentCtrl] = "exhausted")
              nextC == FreshCtrl({currentCtrl})
          IN
          /\ IF needReplace
             THEN /\ route' = effectiveVia
                  /\ ReplaceCtrl(nextC, currentCtrl)
             ELSE UNCHANGED <<route, currentCtrl, ctrlState, ctrlAttached>>
          /\ connState' = "unpaired"
          /\ recoveryScheduled' = FALSE
          /\ taskPhase' = [taskPhase EXCEPT ![t] = "idle"]
          /\ taskEpoch' = [taskEpoch EXCEPT ![t] = 0]
          /\ taskDirectRes' = [taskDirectRes EXCEPT ![t] = "none"]
          /\ UNCHANGED <<suspended, connEpoch, taskVia, directTarget, relayTarget, relayStalled, reusedExhausted>>
     ELSE IF effectivePairing = "unreachable" THEN
       /\ LET needReplace == (effectiveVia /= route) \/ (~BuggyMode /\ ctrlState[currentCtrl] = "exhausted")
              nextC == FreshCtrl({currentCtrl})
          IN
          /\ IF needReplace
             THEN /\ route' = effectiveVia
                  /\ ReplaceCtrl(nextC, currentCtrl)
             ELSE UNCHANGED <<route, currentCtrl, ctrlState, ctrlAttached>>
          /\ connState' = "unreachable"
          /\ recoveryScheduled' = TRUE
          /\ taskPhase' = [taskPhase EXCEPT ![t] = "idle"]
          /\ taskEpoch' = [taskEpoch EXCEPT ![t] = 0]
          /\ taskDirectRes' = [taskDirectRes EXCEPT ![t] = "none"]
          /\ UNCHANGED <<suspended, connEpoch, taskVia, directTarget, relayTarget, relayStalled, reusedExhausted>>
     ELSE
       \* pairing = "ok" via relay
       /\ taskVia' = [taskVia EXCEPT ![t] = "relay"]
       /\ taskPhase' = [taskPhase EXCEPT ![t] = "connecting_ws"]
       /\ UNCHANGED <<connState, route, suspended, recoveryScheduled, connEpoch,
                    currentCtrl, ctrlState, ctrlAttached, taskEpoch, taskDirectRes,
                    directTarget, relayTarget, relayStalled, reusedExhausted>>

\* Step 3 of connect(): check suspended/epoch, maybe replaceController, attemptInitialConnection()
TaskAttemptWS(t) ==
  /\ taskPhase[t] = "connecting_ws"
  /\ IF ~BuggyMode /\ taskEpoch[t] /= connEpoch THEN
       /\ taskPhase' = [taskPhase EXCEPT ![t] = "idle"]
       /\ taskEpoch' = [taskEpoch EXCEPT ![t] = 0]
       /\ taskDirectRes' = [taskDirectRes EXCEPT ![t] = "none"]
       /\ UNCHANGED <<connState, route, suspended, recoveryScheduled, connEpoch,
                    currentCtrl, ctrlState, ctrlAttached, taskVia,
                    directTarget, relayTarget, relayStalled, reusedExhausted>>
     ELSE IF suspended THEN
       /\ taskPhase' = [taskPhase EXCEPT ![t] = "idle"]
       /\ taskEpoch' = [taskEpoch EXCEPT ![t] = 0]
       /\ taskDirectRes' = [taskDirectRes EXCEPT ![t] = "none"]
       /\ UNCHANGED <<connState, route, suspended, recoveryScheduled, connEpoch,
                    currentCtrl, ctrlState, ctrlAttached, taskVia,
                    directTarget, relayTarget, relayStalled, reusedExhausted>>
     ELSE
       LET via == taskVia[t]
           needReplace == (via /= route) \/ (~BuggyMode /\ ctrlState[currentCtrl] = "exhausted")
           targetCtrl == IF needReplace THEN FreshCtrl({currentCtrl}) ELSE currentCtrl
           wsReachable == IF via = "direct" THEN directTarget = "ok" ELSE (relayTarget = "ok" /\ ~relayStalled)
       IN
       /\ IF ~needReplace /\ ctrlState[currentCtrl] = "exhausted"
          THEN reusedExhausted' = TRUE
          ELSE UNCHANGED reusedExhausted
       /\ IF needReplace
          THEN /\ route' = via
               /\ currentCtrl' = targetCtrl
               /\ ctrlAttached' =
                    [ctrlAttached EXCEPT
                      ![currentCtrl] = IF BuggyMode THEN @ ELSE FALSE,
                      ![targetCtrl] = TRUE]
          ELSE UNCHANGED <<route, currentCtrl, ctrlAttached>>
       /\ IF wsReachable /\ (needReplace \/ ctrlState[currentCtrl] /= "exhausted")
          THEN \* WS handshake succeeds -> controller emits connected
               /\ connState' = "connected"
               /\ recoveryScheduled' = FALSE
               /\ ctrlState' =
                    IF needReplace
                    THEN [ctrlState EXCEPT ![currentCtrl] = IF BuggyMode THEN @ ELSE "unused",
                                           ![targetCtrl] = "connected"]
                    ELSE [ctrlState EXCEPT ![targetCtrl] = "connected"]
          ELSE \* attemptInitialConnection fails -> unreachable + scheduleRecovery
               /\ connState' = "unreachable"
               /\ recoveryScheduled' = TRUE
               /\ ctrlState' =
                    IF needReplace
                    THEN [ctrlState EXCEPT ![currentCtrl] = IF BuggyMode THEN @ ELSE "unused",
                                           ![targetCtrl] = "fresh"]
                    ELSE ctrlState
       /\ taskPhase' = [taskPhase EXCEPT ![t] = "idle"]
       /\ taskEpoch' = [taskEpoch EXCEPT ![t] = 0]
       /\ taskDirectRes' = [taskDirectRes EXCEPT ![t] = "none"]
       /\ UNCHANGED <<suspended, connEpoch, taskVia, directTarget, relayTarget, relayStalled>>

-----------------------------------------------------------------------------
(* SDK Controller events & recovery timer *)

\* Active controller drops WS and enters SDK internal reconnect loop
CtrlDisconnect(c) ==
  /\ ctrlAttached[c]
  /\ ctrlState[c] = "connected"
  /\ ctrlState' = [ctrlState EXCEPT ![c] = "reconnecting"]
  /\ IF c = currentCtrl \/ BuggyMode
     THEN connState' = "reconnecting"
     ELSE UNCHANGED connState
  /\ UNCHANGED <<route, suspended, recoveryScheduled, connEpoch,
               currentCtrl, ctrlAttached,
               taskPhase, taskEpoch, taskVia, taskDirectRes,
               directTarget, relayTarget, relayStalled, reusedExhausted>>

\* SDK internal reconnect succeeds if its route is healthy
CtrlReconnectSuccess(c) ==
  /\ ctrlAttached[c]
  /\ ctrlState[c] = "reconnecting"
  /\ IF c = currentCtrl
     THEN IF (route = "direct" /\ directTarget = "ok") \/ (route = "relay" /\ relayTarget = "ok" /\ ~relayStalled)
          THEN /\ ctrlState' = [ctrlState EXCEPT ![c] = "connected"]
               /\ connState' = "connected"
               /\ recoveryScheduled' = FALSE
          ELSE FALSE
     ELSE FALSE
  /\ UNCHANGED <<route, suspended, connEpoch, currentCtrl, ctrlAttached,
               taskPhase, taskEpoch, taskVia, taskDirectRes,
               directTarget, relayTarget, relayStalled, reusedExhausted>>

\* SDK exhausts maxReconnectAttempts (3) and stops reconnecting -> scheduleRecovery()
\* Note B4: in BuggyMode, a replaced (zombie) controller can still emit this!
CtrlExhaustReconnect(c) ==
  /\ ctrlAttached[c]
  /\ ctrlState[c] \in {"reconnecting", "fresh"}
  /\ c /= currentCtrl => BuggyMode
  /\ IF c /= currentCtrl THEN
       \* Zombie controller event in BuggyMode: corrupts state and detaches after firing
       /\ ctrlState' = [ctrlState EXCEPT ![c] = "detached"]
       /\ ctrlAttached' = [ctrlAttached EXCEPT ![c] = FALSE]
       /\ IF connState \in {"connected", "reconnecting"}
          THEN /\ connState' = "reconnecting"
               /\ recoveryScheduled' = TRUE
          ELSE UNCHANGED <<connState, recoveryScheduled>>
     ELSE
       /\ ctrlState' = [ctrlState EXCEPT ![c] = "exhausted"]
       /\ UNCHANGED ctrlAttached
       /\ IF connState \in {"connected", "reconnecting"}
          THEN /\ connState' = "reconnecting"
               /\ recoveryScheduled' = TRUE
          ELSE UNCHANGED <<connState, recoveryScheduled>>
  /\ UNCHANGED <<route, suspended, connEpoch, currentCtrl,
               taskPhase, taskEpoch, taskVia, taskDirectRes,
               directTarget, relayTarget, relayStalled, reusedExhausted>>

\* Garbage-collect dead controllers back to "unused" so Ctrls pool never starves
RecycleCtrl(c) ==
  /\ c /= currentCtrl
  /\ ctrlState[c] \in {"detached", "exhausted", "fresh", "connected", "reconnecting"}
  /\ ~ctrlAttached[c]
  /\ ctrlState' = [ctrlState EXCEPT ![c] = "unused"]
  /\ UNCHANGED <<connState, route, suspended, recoveryScheduled, connEpoch,
               currentCtrl, ctrlAttached,
               taskPhase, taskEpoch, taskVia, taskDirectRes,
               directTarget, relayTarget, relayStalled, reusedExhausted>>

\* recoveryTimer fires -> spawns connect()
RecoveryFire ==
  /\ recoveryScheduled
  /\ ~suspended
  /\ \E t \in Tasks : taskPhase[t] = "idle"
  /\ LET t == CHOOSE x \in Tasks : taskPhase[x] = "idle"
         e == FreshEpoch
     IN
     /\ recoveryScheduled' = FALSE
     /\ connEpoch' = IF BuggyMode THEN connEpoch ELSE e
     /\ taskPhase' = [taskPhase EXCEPT ![t] = "probing_direct"]
     /\ taskEpoch' = [taskEpoch EXCEPT ![t] = IF BuggyMode THEN connEpoch ELSE e]
     /\ taskDirectRes' = [taskDirectRes EXCEPT ![t] = "none"]
  /\ UNCHANGED <<connState, route, suspended, currentCtrl, ctrlState, ctrlAttached,
               taskVia, directTarget, relayTarget, relayStalled, reusedExhausted>>

-----------------------------------------------------------------------------
(* App Lifecycle: suspend() and resume() *)

Suspend ==
  /\ ~suspended
  /\ suspended' = TRUE
  /\ recoveryScheduled' = FALSE
  /\ connEpoch' = IF BuggyMode THEN connEpoch ELSE FreshEpoch
  /\ IF connState = "unpaired"
     THEN UNCHANGED <<connState, route, currentCtrl, ctrlState, ctrlAttached>>
     ELSE /\ connState' = IF connState = "connected" THEN "reconnecting" ELSE connState
          /\ LET nextC == FreshCtrl({currentCtrl}) IN
             /\ ReplaceCtrl(nextC, currentCtrl)
             /\ UNCHANGED route
  /\ UNCHANGED <<taskPhase, taskEpoch, taskVia, taskDirectRes,
               directTarget, relayTarget, relayStalled, reusedExhausted>>

Resume ==
  /\ suspended
  /\ suspended' = FALSE
  /\ IF connState = "unpaired"
     THEN UNCHANGED <<connState, route, recoveryScheduled, connEpoch,
                    currentCtrl, ctrlState, ctrlAttached,
                    taskPhase, taskEpoch, taskVia, taskDirectRes,
                    directTarget, relayTarget, relayStalled, reusedExhausted>>
     ELSE \E t \in Tasks :
            /\ taskPhase[t] = "idle"
            /\ LET e == FreshEpoch IN
               /\ connEpoch' = IF BuggyMode THEN connEpoch ELSE e
               /\ taskPhase' = [taskPhase EXCEPT ![t] = "probing_direct"]
               /\ taskEpoch' = [taskEpoch EXCEPT ![t] = IF BuggyMode THEN connEpoch ELSE e]
               /\ taskDirectRes' = [taskDirectRes EXCEPT ![t] = "none"]
               /\ UNCHANGED <<connState, route, recoveryScheduled,
                            currentCtrl, ctrlState, ctrlAttached, taskVia,
                            directTarget, relayTarget, relayStalled, reusedExhausted>>

-----------------------------------------------------------------------------
(* Environment changes *)

EnvChange ==
  /\ \E d \in {"ok", "rejected", "unreachable"} : directTarget' = d
  /\ \E r \in {"ok", "unreachable"} : relayTarget' = r
  /\ \E s \in BOOLEAN : relayStalled' = s
  /\ UNCHANGED <<connState, route, suspended, recoveryScheduled, connEpoch,
               currentCtrl, ctrlState, ctrlAttached,
               taskPhase, taskEpoch, taskVia, taskDirectRes, reusedExhausted>>

Next ==
  \/ \E t \in Tasks : TaskProbeDirect(t) \/ TaskProbeRelay(t) \/ TaskAttemptWS(t)
  \/ \E c \in Ctrls : CtrlDisconnect(c) \/ CtrlReconnectSuccess(c) \/ CtrlExhaustReconnect(c) \/ RecycleCtrl(c)
  \/ RecoveryFire
  \/ Suspend
  \/ Resume
  \/ EnvChange

Spec ==
  /\ Init
  /\ [][Next]_vars
  /\ \A t \in Tasks : WF_vars(TaskProbeDirect(t))
  /\ \A t \in Tasks : WF_vars(TaskProbeRelay(t))
  /\ \A t \in Tasks : WF_vars(TaskAttemptWS(t))
  /\ \A c \in Ctrls : WF_vars(CtrlReconnectSuccess(c))
  /\ \A c \in Ctrls : WF_vars(CtrlExhaustReconnect(c))
  /\ WF_vars(RecoveryFire)
  /\ \A c \in Ctrls : WF_vars(RecycleCtrl(c))

-----------------------------------------------------------------------------
(* Safety Invariants & Liveness Properties *)

TypeOK ==
  /\ connState \in ConnStates
  /\ route \in Routes
  /\ suspended \in BOOLEAN
  /\ recoveryScheduled \in BOOLEAN
  /\ connEpoch \in Epochs
  /\ currentCtrl \in Ctrls

\* Safety 1 (B2): A valid token with Relay configured must never falsely lock into "unpaired".
SafetyNoFalseUnpaired ==
  connState /= "unpaired"

\* Safety 2 (B5): Never call attemptInitialConnection on an exhausted controller.
SafetyNoExhaustedReuse ==
  ~reusedExhausted

\* Safety 3 (B1/B4): When connected and not suspended, currentCtrl must actually be connected!
\* A stale connect task or zombie controller must never leave connState="connected" out-of-sync
\* with currentCtrl, nor overwrite a healthy connected controller while no disconnect occurred.
SafetyControllerSync ==
  (connState = "connected" /\ ~suspended) => (ctrlState[currentCtrl] = "connected")

\* Liveness (B2/B3): Whenever the app stays unsuspended and at least one route
\* becomes stably reachable (not oscillating mid-probe), the connection
\* must recover to "connected" repeatedly after any disconnect.
LivenessEventualConnect ==
  /\ (<>[](~suspended /\ directTarget = "ok")) => []<> (connState = "connected")
  /\ (<>[](~suspended /\ directTarget /= "ok" /\ relayTarget = "ok" /\ ~relayStalled)) => []<> (connState = "connected")

=============================================================================
