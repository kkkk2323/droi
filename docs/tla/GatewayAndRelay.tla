--------------------------- MODULE GatewayAndRelay ---------------------------
(*
  Formal specification of Gateway Remote Access / Relay Reconciliation,
  Relay Tunnel Multiplexing & Flow Control, and App Updater State Machine.

  Source files modeled:
    - apps/native/pkg/gateway/relay.go      (ReconcileRelay vs SetRemoteAccess)
    - apps/native/internal/relay/agent.go   (tunnel.toLocal blocking tunnel.read)
    - apps/native/internal/relay/server.go  (upload error hang, tunnelRequest.refund race)
    - apps/native/internal/updates/updates.go (Check / Install / Skip TOCTOU)

  Modeled bugs (active when BuggyMode = TRUE):
    B1: Gateway.ReconcileRelay reads RemoteAccess() outside g.mu and spawns
        relay.Agent without re-checking g.remote under g.mu, leaving Relay
        running when Remote Access is disabled (gateway/relay.go:41-69).
    B2: Agent tunnel.read calls toLocal(s.out <- msg), blocking unconditionally
        on one stalled localSocket's buffered channel and deadlocking all other
        healthy requests/sockets on the tunnel (relay/agent.go:603-614).
    B3: Server upload() on non-EOF r.Body.Read error returns without closing
        uploaded or signalling failed, hanging serveHTTP forever (relay/server.go:508-525).
    B4: tunnelRequest.refund() uses non-atomic Add(n) + clamp Store(bodyWindow),
        racing with upload()'s Add(-n) to inflate credit > bodyWindow (server.go:430-436).
    B5: Updater Check/Install unlock u.mu after checking Status before setting
        Checking/Downloading, letting Check/Skip overwrite Downloading (updates.go:99-199).
*)
EXTENDS Naturals, FiniteSets

CONSTANTS
  BuggyMode

ASSUME BuggyMode \in BOOLEAN

BodyWindow == 4

VARIABLES
  (* --- 1. Gateway Remote Access vs ReconcileRelay (B1) --- *)
  gwRemoteAccess,    \* g.remote
  reconcilePhase,    \* {"idle", "read_true"}
  relayRunning,      \* g.relay != nil

  (* --- 2. Relay Agent Head-of-Line Deadlock (B2) --- *)
  sock1Stalled,      \* localSocket 1 stopped reading s.out
  sock1BufFull,      \* s1.out buffer full
  sock2PendingMsg,   \* Healthy localSocket 2 has a frame waiting in tunnel.read
  tunnelBlockedOnS1, \* tunnel.read goroutine stuck on s1.out <- msg
  sock2Delivered,    \* Healthy socket 2 received its frame

  (* --- 3. Server upload error hang & credit race (B3, B4) --- *)
  httpPhase,         \* {"idle", "uploading", "body_err", "responded", "hung"}
  credit,            \* tunnelRequest credit counter (0..BodyWindow+2)
  refundStep,        \* {"idle", "added_needs_clamp"}
  creditOverflowed,  \* Witness for B4

  (* --- 4. App Updater Check/Install/Skip TOCTOU (B5) --- *)
  updStatus,         \* {"available", "checking", "downloading", "ready"}
  installPhase,      \* {"idle", "checked_avail"}
  checkPhase,        \* {"idle", "checked_avail"}
  downloadClobbered  \* Witness for B5

vars == <<
  gwRemoteAccess, reconcilePhase, relayRunning,
  sock1Stalled, sock1BufFull, sock2PendingMsg, tunnelBlockedOnS1, sock2Delivered,
  httpPhase, credit, refundStep, creditOverflowed,
  updStatus, installPhase, checkPhase, downloadClobbered
>>

Init ==
  /\ gwRemoteAccess = TRUE
  /\ reconcilePhase = "idle"
  /\ relayRunning = FALSE

  /\ sock1Stalled = TRUE
  /\ sock1BufFull = TRUE
  /\ sock2PendingMsg = TRUE
  /\ tunnelBlockedOnS1 = FALSE
  /\ sock2Delivered = FALSE

  /\ httpPhase = "uploading"
  /\ credit = 2
  /\ refundStep = "idle"
  /\ creditOverflowed = FALSE

  /\ updStatus = "available"
  /\ installPhase = "idle"
  /\ checkPhase = "idle"
  /\ downloadClobbered = FALSE

-----------------------------------------------------------------------------
(* 1. Gateway ReconcileRelay vs SetRemoteAccess(false) (B1) *)

GwReconcileRead ==
  /\ reconcilePhase = "idle"
  /\ gwRemoteAccess
  /\ ~relayRunning
  /\ reconcilePhase' = "read_true"
  /\ UNCHANGED <<gwRemoteAccess, relayRunning,
               sock1Stalled, sock1BufFull, sock2PendingMsg, tunnelBlockedOnS1, sock2Delivered,
               httpPhase, credit, refundStep, creditOverflowed,
               updStatus, installPhase, checkPhase, downloadClobbered>>

GwReconcileSpawn ==
  /\ reconcilePhase = "read_true"
  /\ reconcilePhase' = "idle"
  \* Repaired B1: re-check gwRemoteAccess under g.mu before spawning relay.Agent
  /\ IF ~BuggyMode /\ ~gwRemoteAccess
     THEN UNCHANGED relayRunning
     ELSE relayRunning' = TRUE
  /\ UNCHANGED <<gwRemoteAccess,
               sock1Stalled, sock1BufFull, sock2PendingMsg, tunnelBlockedOnS1, sock2Delivered,
               httpPhase, credit, refundStep, creditOverflowed,
               updStatus, installPhase, checkPhase, downloadClobbered>>

GwDisableRemoteAccess ==
  /\ gwRemoteAccess
  /\ gwRemoteAccess' = FALSE
  /\ relayRunning' = FALSE
  /\ UNCHANGED <<reconcilePhase,
               sock1Stalled, sock1BufFull, sock2PendingMsg, tunnelBlockedOnS1, sock2Delivered,
               httpPhase, credit, refundStep, creditOverflowed,
               updStatus, installPhase, checkPhase, downloadClobbered>>

-----------------------------------------------------------------------------
(* 2. Relay Agent tunnel.read vs stalled localSocket (B2) *)

TunnelDispatchS1 ==
  /\ sock1BufFull
  /\ ~tunnelBlockedOnS1
  /\ IF BuggyMode
     THEN \* Bug B2: blocking send s.out <- msg freezes tunnel.read goroutine!
          tunnelBlockedOnS1' = TRUE
     ELSE \* Repaired B2: non-blocking select / drop & close stalled socket keeps tunnel.read live
          UNCHANGED tunnelBlockedOnS1
  /\ UNCHANGED <<gwRemoteAccess, reconcilePhase, relayRunning,
               sock1Stalled, sock1BufFull, sock2PendingMsg, sock2Delivered,
               httpPhase, credit, refundStep, creditOverflowed,
               updStatus, installPhase, checkPhase, downloadClobbered>>

TunnelDispatchS2 ==
  /\ sock2PendingMsg
  /\ ~tunnelBlockedOnS1
  /\ sock2PendingMsg' = FALSE
  /\ sock2Delivered' = TRUE
  /\ UNCHANGED <<gwRemoteAccess, reconcilePhase, relayRunning,
               sock1Stalled, sock1BufFull, tunnelBlockedOnS1,
               httpPhase, credit, refundStep, creditOverflowed,
               updStatus, installPhase, checkPhase, downloadClobbered>>

-----------------------------------------------------------------------------
(* 3. Relay Server upload() error hang & refund() credit race (B3, B4) *)

ServerUploadReadErr ==
  /\ httpPhase = "uploading"
  \* Bug B3: non-EOF read error returns without closing uploaded or signalling failed -> hung!
  \* Repaired B3: signals failed channel / aborts stream so serveHTTP responds with error.
  /\ httpPhase' = IF BuggyMode THEN "hung" ELSE "responded"
  /\ UNCHANGED <<gwRemoteAccess, reconcilePhase, relayRunning,
               sock1Stalled, sock1BufFull, sock2PendingMsg, tunnelBlockedOnS1, sock2Delivered,
               credit, refundStep, creditOverflowed,
               updStatus, installPhase, checkPhase, downloadClobbered>>

ServerUploadConsumeCredit ==
  /\ httpPhase = "uploading"
  /\ credit >= 2
  /\ credit' = credit - 2
  /\ UNCHANGED <<gwRemoteAccess, reconcilePhase, relayRunning,
               sock1Stalled, sock1BufFull, sock2PendingMsg, tunnelBlockedOnS1, sock2Delivered,
               httpPhase, refundStep, creditOverflowed,
               updStatus, installPhase, checkPhase, downloadClobbered>>

ServerRefundStep1 ==
  /\ refundStep = "idle"
  /\ credit <= BodyWindow
  /\ IF BuggyMode
     THEN /\ credit' = credit + 3
          /\ refundStep' = "added_needs_clamp"
          /\ IF credit' > BodyWindow
             THEN creditOverflowed' = TRUE
             ELSE UNCHANGED creditOverflowed
     ELSE \* Repaired B4: atomic CAS loop caps at BodyWindow
          /\ credit' = IF credit + 3 > BodyWindow THEN BodyWindow ELSE credit + 3
          /\ UNCHANGED <<refundStep, creditOverflowed>>
  /\ UNCHANGED <<gwRemoteAccess, reconcilePhase, relayRunning,
               sock1Stalled, sock1BufFull, sock2PendingMsg, tunnelBlockedOnS1, sock2Delivered,
               httpPhase, updStatus, installPhase, checkPhase, downloadClobbered>>

ServerRefundClamp ==
  /\ refundStep = "added_needs_clamp"
  /\ refundStep' = "idle"
  /\ credit' = IF credit > BodyWindow THEN BodyWindow ELSE credit
  /\ UNCHANGED <<gwRemoteAccess, reconcilePhase, relayRunning,
               sock1Stalled, sock1BufFull, sock2PendingMsg, tunnelBlockedOnS1, sock2Delivered,
               httpPhase, creditOverflowed,
               updStatus, installPhase, checkPhase, downloadClobbered>>

-----------------------------------------------------------------------------
(* 4. App Updater Check / Install TOCTOU (B5) *)

UpdCheckBegin ==
  /\ checkPhase = "idle"
  /\ updStatus = "available"
  /\ IF BuggyMode
     THEN /\ checkPhase' = "checked_avail"
          /\ UNCHANGED updStatus
     ELSE \* Repaired B5: transition to "checking" atomically under u.mu before unlock
          /\ updStatus' = "checking"
          /\ UNCHANGED checkPhase
  /\ UNCHANGED <<gwRemoteAccess, reconcilePhase, relayRunning,
               sock1Stalled, sock1BufFull, sock2PendingMsg, tunnelBlockedOnS1, sock2Delivered,
               httpPhase, credit, refundStep, creditOverflowed,
               installPhase, downloadClobbered>>

UpdCheckCommit ==
  /\ checkPhase = "checked_avail"
  /\ checkPhase' = "idle"
  /\ IF updStatus = "downloading"
     THEN downloadClobbered' = TRUE
     ELSE UNCHANGED downloadClobbered
  /\ updStatus' = "checking"
  /\ UNCHANGED <<gwRemoteAccess, reconcilePhase, relayRunning,
               sock1Stalled, sock1BufFull, sock2PendingMsg, tunnelBlockedOnS1, sock2Delivered,
               httpPhase, credit, refundStep, creditOverflowed,
               installPhase>>

UpdInstallBegin ==
  /\ installPhase = "idle"
  /\ updStatus = "available"
  /\ IF BuggyMode
     THEN /\ installPhase' = "checked_avail"
          /\ UNCHANGED updStatus
     ELSE /\ updStatus' = "downloading"
          /\ UNCHANGED installPhase
  /\ UNCHANGED <<gwRemoteAccess, reconcilePhase, relayRunning,
               sock1Stalled, sock1BufFull, sock2PendingMsg, tunnelBlockedOnS1, sock2Delivered,
               httpPhase, credit, refundStep, creditOverflowed,
               checkPhase, downloadClobbered>>

UpdInstallCommit ==
  /\ installPhase = "checked_avail"
  /\ installPhase' = "idle"
  /\ updStatus' = "downloading"
  /\ UNCHANGED <<gwRemoteAccess, reconcilePhase, relayRunning,
               sock1Stalled, sock1BufFull, sock2PendingMsg, tunnelBlockedOnS1, sock2Delivered,
               httpPhase, credit, refundStep, creditOverflowed,
               checkPhase, downloadClobbered>>

Next ==
  \/ GwReconcileRead \/ GwReconcileSpawn \/ GwDisableRemoteAccess
  \/ TunnelDispatchS1 \/ TunnelDispatchS2
  \/ ServerUploadReadErr \/ ServerUploadConsumeCredit \/ ServerRefundStep1 \/ ServerRefundClamp
  \/ UpdCheckBegin \/ UpdCheckCommit \/ UpdInstallBegin \/ UpdInstallCommit

Spec ==
  /\ Init
  /\ [][Next]_vars
  /\ WF_vars(TunnelDispatchS2)
  /\ WF_vars(ServerUploadReadErr)

-----------------------------------------------------------------------------
(* Safety Invariants & Liveness *)

TypeOK ==
  /\ gwRemoteAccess \in BOOLEAN
  /\ reconcilePhase \in {"idle", "read_true"}
  /\ relayRunning \in BOOLEAN
  /\ sock1Stalled \in BOOLEAN
  /\ sock1BufFull \in BOOLEAN
  /\ sock2PendingMsg \in BOOLEAN
  /\ tunnelBlockedOnS1 \in BOOLEAN
  /\ sock2Delivered \in BOOLEAN
  /\ httpPhase \in {"idle", "uploading", "body_err", "responded", "hung"}
  /\ credit \in 0..(BodyWindow + 3)
  /\ refundStep \in {"idle", "added_needs_clamp"}
  /\ creditOverflowed \in BOOLEAN
  /\ updStatus \in {"available", "checking", "downloading", "ready"}
  /\ installPhase \in {"idle", "checked_avail"}
  /\ checkPhase \in {"idle", "checked_avail"}
  /\ downloadClobbered \in BOOLEAN

\* S1 (B1): Relay Agent must never be running when Remote Access is disabled.
SafetyNoRelayWhenRemoteOff ==
  (~gwRemoteAccess) => ~relayRunning

\* S2 (B4): Flow-control credit must never exceed BodyWindow.
SafetyCreditBounded ==
  ~creditOverflowed /\ credit <= BodyWindow

\* S3 (B5): An active Download must never be clobbered back to Checking.
SafetyDownloadNotClobbered ==
  ~downloadClobbered

\* Liveness 1 (B2): Healthy socket 2 must eventually receive its frame even if socket 1 is stalled.
LivenessHealthySocketProgress ==
  <>(sock2Delivered)

\* Liveness 2 (B3): Server upload error must eventually allow serveHTTP to respond (never hang).
LivenessServerUploadNoHang ==
  <>(httpPhase = "responded")

=============================================================================
