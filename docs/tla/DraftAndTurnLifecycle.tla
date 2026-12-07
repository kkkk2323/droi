------------------------ MODULE DraftAndTurnLifecycle ------------------------
(*
  Formal specification of Draft Session (droi.draft), Scratch Workspace,
  First-Send Takeover, Pending Prompt handoff, Queued Message take(),
  Compaction/View Busy guards, and SessionTimes Unread clock skew.

  Source files modeled:
    - apps/native/internal/app/new_session.go, draft_session.go, composer.go, session_times.go, turn_rail.go
    - apps/native/pkg/sessionview/view.go, composer.go, send.go, prompts.go
    - packages/daemon-layer/src/use-draft-session.ts, use-new-session.ts,
      pending-prompt.ts, use-queued-messages.ts, session-times.ts

  Modeled bugs (active when BuggyMode = TRUE):
    B1: startSession() does not set creating=TRUE synchronously on UI thread,
        allowing double-Enter/click to spawn duplicate sessions; completion
        lacks visitGen/route=="new" check, hijacking navigation after leaving.
    B2: Draft opened (id != "") then Daemon disconnects before UI sees Loaded=TRUE;
        lost = d.loaded && !now stays FALSE forever, leaving dead draft stuck.
    B3: takePendingPrompt() deletes pending prompt before AddUserMessage succeeds;
        transport failure drops the user's initial prompt permanently.
    B4: Queued message take() catches resolveQueuedUserMessage error and returns
        the message to Composer anyway, causing duplicate execution when Daemon
        already consumed the queued message.
    B5: /compact bypasses compacting/placement guard and defers SetCompacting(true)
        to a.cfg.Update; View.Busy() misses rail.jumpingTo & pre-Update compacting,
        letting Evict/Forget/Trim race.
    B6: Client clock > Host clock stored in viewed[id] permanently suppresses
        Unread when a new turn later ends at hostClock < clientViewed.
*)
EXTENDS Naturals, FiniteSets

CONSTANTS
  BuggyMode

ASSUME BuggyMode \in BOOLEAN

StartSlots == {1, 2}
VisitGens  == {1, 2, 3, 4}

VARIABLES
  (* --- 1. Draft & New Session --- *)
  route,            \* {"new", "session_1", "session_new"}
  visitGen,         \* Incremented on every route change away/to "new"
  uiCreating,       \* Synchronous creating guard on UI thread
  startPhase,       \* [StartSlots -> {"idle", "creating", "done"}]
  startSlotGen,     \* [StartSlots -> VisitGens \cup {0}]
  sessionsCreated,  \* Count of sessions created from this NewSession flow (0..2)
  routeHijacked,    \* Witness for B1 route hijack
  draftState,       \* {"none", "opening", "unloaded_id", "loaded", "dead"}
  draftSeenLoaded,  \* d.loaded boolean
  daemonConnected,  \* Daemon WS status

  (* --- 2. Pending Prompt & Queued Message --- *)
  pendingPrompt,    \* {"none", "stored", "in_flight_send", "delivered", "lost"}
  queuedMsgState,   \* {"none", "queued_on_daemon", "consumed_by_daemon", "taking"}
  duplicateExec,    \* Witness for B4

  (* --- 3. Compaction & View Busy --- *)
  compacting,       \* Boolean (UI SetCompacting visible to View.Busy)
  compactPendingUpd,\* Goroutine started /compact before Update sets compacting=TRUE
  compactCount,     \* Concurrent compactions running (0..2)
  railJumping,      \* TurnRail loadUntil active
  viewEvicted,      \* Evict/Forget/Trim ran while busy (witness for B5)

  (* --- 4. SessionTimes Clock Skew --- *)
  hostClock,        \* Host monotonic turn clock (1..3)
  clientClock,      \* Client clock (can be ahead of hostClock!)
  lastEndedAt,      \* Host EndedAt (0..3)
  viewedAt,         \* Client viewed[id] (0..4)
  unreadSuppressed  \* Witness for B6: new turn ended after view, yet marked read!

vars == <<
  route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
  draftState, draftSeenLoaded, daemonConnected,
  pendingPrompt, queuedMsgState, duplicateExec,
  compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
  hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed
>>

NextVisitGen(g) == IF g = 4 THEN 1 ELSE g + 1

Init ==
  /\ route = "new"
  /\ visitGen = 1
  /\ uiCreating = FALSE
  /\ startPhase = [s \in StartSlots |-> "idle"]
  /\ startSlotGen = [s \in StartSlots |-> 0]
  /\ sessionsCreated = 0
  /\ routeHijacked = FALSE
  /\ draftState = "loaded"
  /\ draftSeenLoaded = TRUE
  /\ daemonConnected = TRUE
  /\ pendingPrompt = "none"
  /\ queuedMsgState = "queued_on_daemon"
  /\ duplicateExec = FALSE
  /\ compacting = FALSE
  /\ compactPendingUpd = 0
  /\ compactCount = 0
  /\ railJumping = FALSE
  /\ viewEvicted = FALSE
  /\ hostClock = 1
  /\ clientClock = 3    \* Phone/client clock 2 units ahead of Host clock
  /\ lastEndedAt = 1
  /\ viewedAt = 0
  /\ unreadSuppressed = FALSE

-----------------------------------------------------------------------------
(* 1. Draft Session & StartSession (B1, B2) *)

UserTriggerStart(s) ==
  /\ route = "new"
  /\ startPhase[s] = "idle"
  /\ (~uiCreating)
  /\ uiCreating' = IF BuggyMode THEN uiCreating ELSE TRUE
  /\ startPhase' = [startPhase EXCEPT ![s] = "creating"]
  /\ startSlotGen' = [startSlotGen EXCEPT ![s] = visitGen]
  /\ UNCHANGED <<route, visitGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               pendingPrompt, queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

StartGoroutineFinish(s) ==
  /\ startPhase[s] = "creating"
  /\ startPhase' = [startPhase EXCEPT ![s] = "idle"]
  /\ startSlotGen' = [startSlotGen EXCEPT ![s] = 0]
  /\ uiCreating' = FALSE
  /\ IF ~BuggyMode /\ (route /= "new" \/ startSlotGen[s] /= visitGen)
     THEN UNCHANGED <<route, sessionsCreated, routeHijacked, pendingPrompt>>
     ELSE /\ sessionsCreated' = IF sessionsCreated < 2 THEN sessionsCreated + 1 ELSE 2
          /\ IF route /= "new" THEN routeHijacked' = TRUE ELSE UNCHANGED routeHijacked
          /\ route' = "session_new"
          /\ pendingPrompt' = "stored"
  /\ UNCHANGED <<visitGen, draftState, draftSeenLoaded, daemonConnected,
               queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

NavigateToExisting ==
  /\ route = "new"
  /\ route' = "session_1"
  /\ visitGen' = NextVisitGen(visitGen)
  /\ UNCHANGED <<uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               pendingPrompt, queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

DraftOpen ==
  /\ route = "new"
  /\ draftState = "none"
  /\ daemonConnected
  /\ draftState' = "unloaded_id"
  /\ draftSeenLoaded' = FALSE
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               daemonConnected, pendingPrompt, queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

DraftObserveLoaded ==
  /\ draftState = "unloaded_id"
  /\ daemonConnected
  /\ draftState' = "loaded"
  /\ draftSeenLoaded' = TRUE
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               daemonConnected, pendingPrompt, queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

DaemonBounce ==
  /\ daemonConnected' = ~daemonConnected
  /\ IF daemonConnected
     THEN /\ IF draftState \in {"unloaded_id", "loaded"}
             THEN draftState' = "dead"
             ELSE UNCHANGED draftState
          /\ IF pendingPrompt = "in_flight_send"
             THEN pendingPrompt' = IF BuggyMode THEN "lost" ELSE "stored"
             ELSE UNCHANGED pendingPrompt
     ELSE UNCHANGED <<draftState, pendingPrompt>>
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftSeenLoaded, queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

DraftRecoverDead ==
  /\ route = "new"
  /\ daemonConnected
  /\ draftState = "dead"
  /\ (BuggyMode => draftSeenLoaded)
  /\ draftState' = "unloaded_id"
  /\ draftSeenLoaded' = FALSE
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               daemonConnected, pendingPrompt, queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

-----------------------------------------------------------------------------
(* 2. Pending Prompt Delivery & Queued Message Take (B3, B4) *)

PendingTakeAndSend ==
  /\ route = "session_new"
  /\ daemonConnected
  /\ pendingPrompt = "stored"
  /\ pendingPrompt' = "in_flight_send"
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

PendingAckSuccess ==
  /\ pendingPrompt = "in_flight_send"
  /\ daemonConnected
  /\ pendingPrompt' = "delivered"
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

DaemonConsumeQueued ==
  /\ queuedMsgState = "queued_on_daemon"
  /\ queuedMsgState' = "consumed_by_daemon"
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               pendingPrompt, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

UserTakeQueued ==
  /\ queuedMsgState \in {"queued_on_daemon", "consumed_by_daemon"}
  /\ IF queuedMsgState = "queued_on_daemon"
     THEN /\ queuedMsgState' = "none"
          /\ UNCHANGED duplicateExec
     ELSE /\ queuedMsgState' = "none"
          /\ IF BuggyMode
             THEN duplicateExec' = TRUE
             ELSE UNCHANGED duplicateExec
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               pendingPrompt,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

-----------------------------------------------------------------------------
(* 3. Compaction & View Busy Eviction (B5) *)

StartCompact ==
  /\ (BuggyMode \/ (~compacting /\ compactPendingUpd = 0))
  /\ compactCount + compactPendingUpd < 2
  \* Bug B5: SetCompacting(true) is deferred to a.cfg.Update inside go compact(),
  \* leaving a window where compactPendingUpd > 0 while compacting=FALSE!
  /\ IF BuggyMode
     THEN /\ compactPendingUpd' = compactPendingUpd + 1
          /\ UNCHANGED <<compacting, compactCount>>
     ELSE /\ compacting' = TRUE
          /\ compactCount' = compactCount + 1
          /\ UNCHANGED compactPendingUpd
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               pendingPrompt, queuedMsgState, duplicateExec,
               railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

CompactApplyUpdate ==
  /\ compactPendingUpd > 0
  /\ compactPendingUpd' = compactPendingUpd - 1
  /\ compacting' = TRUE
  /\ compactCount' = compactCount + 1
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               pendingPrompt, queuedMsgState, duplicateExec,
               railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

FinishCompact ==
  /\ compactCount > 0
  /\ compactCount' = compactCount - 1
  /\ compacting' = (compactCount' > 0)
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               pendingPrompt, queuedMsgState, duplicateExec,
               compactPendingUpd, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

StartRailJump ==
  /\ ~railJumping
  /\ railJumping' = TRUE
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               pendingPrompt, queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

FinishRailJump ==
  /\ railJumping
  /\ railJumping' = FALSE
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               pendingPrompt, queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, viewEvicted,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

EvictOrTrimView ==
  /\ (~compacting)
  /\ (~BuggyMode => ~railJumping)
  /\ IF railJumping \/ compacting \/ compactCount > 0 \/ compactPendingUpd > 0
     THEN viewEvicted' = TRUE
     ELSE UNCHANGED viewEvicted
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               pendingPrompt, queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping,
               hostClock, clientClock, lastEndedAt, viewedAt, unreadSuppressed>>

-----------------------------------------------------------------------------
(* 4. SessionTimes Clock Skew & Unread (B6) *)

ClientViewSession ==
  /\ viewedAt = 0
  /\ viewedAt' = IF BuggyMode THEN clientClock ELSE lastEndedAt
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               pendingPrompt, queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               hostClock, clientClock, lastEndedAt, unreadSuppressed>>

HostTurnEnd ==
  /\ viewedAt > 0
  /\ hostClock = 1
  /\ hostClock' = 2
  /\ lastEndedAt' = 2
  /\ IF 2 <= viewedAt
     THEN unreadSuppressed' = TRUE
     ELSE UNCHANGED unreadSuppressed
  /\ UNCHANGED <<route, visitGen, uiCreating, startPhase, startSlotGen, sessionsCreated, routeHijacked,
               draftState, draftSeenLoaded, daemonConnected,
               pendingPrompt, queuedMsgState, duplicateExec,
               compacting, compactPendingUpd, compactCount, railJumping, viewEvicted,
               clientClock, viewedAt>>

Next ==
  \/ \E s \in StartSlots : UserTriggerStart(s) \/ StartGoroutineFinish(s)
  \/ NavigateToExisting
  \/ DraftOpen \/ DraftObserveLoaded \/ DaemonBounce \/ DraftRecoverDead
  \/ PendingTakeAndSend \/ PendingAckSuccess
  \/ DaemonConsumeQueued \/ UserTakeQueued
  \/ StartCompact \/ CompactApplyUpdate \/ FinishCompact \/ StartRailJump \/ FinishRailJump \/ EvictOrTrimView
  \/ ClientViewSession \/ HostTurnEnd

Spec ==
  /\ Init
  /\ [][Next]_vars
  /\ \A s \in StartSlots : WF_vars(StartGoroutineFinish(s))
  /\ WF_vars(DraftRecoverDead)
  /\ WF_vars(PendingTakeAndSend)
  /\ WF_vars(PendingAckSuccess)
  /\ WF_vars(CompactApplyUpdate)
  /\ WF_vars(FinishCompact)
  /\ WF_vars(FinishRailJump)

-----------------------------------------------------------------------------
(* Safety Invariants & Liveness *)

TypeOK ==
  /\ route \in {"new", "session_1", "session_new"}
  /\ visitGen \in VisitGens
  /\ uiCreating \in BOOLEAN
  /\ startPhase \in [StartSlots -> {"idle", "creating", "done"}]
  /\ startSlotGen \in [StartSlots -> VisitGens \cup {0}]
  /\ sessionsCreated \in 0..2
  /\ routeHijacked \in BOOLEAN
  /\ draftState \in {"none", "opening", "unloaded_id", "loaded", "dead"}
  /\ draftSeenLoaded \in BOOLEAN
  /\ daemonConnected \in BOOLEAN
  /\ pendingPrompt \in {"none", "stored", "in_flight_send", "delivered", "lost"}
  /\ queuedMsgState \in {"none", "queued_on_daemon", "consumed_by_daemon", "taking"}
  /\ duplicateExec \in BOOLEAN
  /\ compacting \in BOOLEAN
  /\ compactPendingUpd \in 0..2
  /\ compactCount \in 0..2
  /\ railJumping \in BOOLEAN
  /\ viewEvicted \in BOOLEAN
  /\ hostClock \in 1..3
  /\ clientClock \in 1..4
  /\ lastEndedAt \in 0..3
  /\ viewedAt \in 0..4
  /\ unreadSuppressed \in BOOLEAN

SafetySingleSessionNoHijack ==
  sessionsCreated <= 1 /\ ~routeHijacked

SafetyNoLostPendingPrompt ==
  pendingPrompt /= "lost"

SafetyNoDuplicateQueuedExec ==
  ~duplicateExec

SafetyCompactionAndBusySafe ==
  (compactCount + compactPendingUpd) <= 1 /\ ~viewEvicted

SafetyNoClockSkewUnreadSuppression ==
  ~unreadSuppressed

LivenessDraftRecovers ==
  []( (draftState = "dead" /\ [](route = "new" /\ daemonConnected)) => <> (draftState /= "dead") )

=============================================================================
