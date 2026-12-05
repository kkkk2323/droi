----------------------- MODULE WorkstreamOrchestration -----------------------
(*
  Formal specification of Workstream Coordinator, Agent Lifecycle, Report vs
  TurnEnded, Lineage Handoff/Adopt, Compaction Epochs, and Subagent Resume State.

  Source files modeled:
    - apps/native/internal/workstream/coordinator.go
    - apps/native/internal/workstream/tools.go
    - apps/native/internal/workstream/lineage.go
    - apps/native/internal/workstream/prompts.go
    - apps/native/pkg/compaction/compaction.go
    - apps/native/pkg/subagents/subagents.go

  Modeled bugs (active when BuggyMode = TRUE):
    B1: Workstream.Archive drops c.mu after snapshotting Agents and sets ArchivedAt
        at the end, letting concurrent spawn_agent append an unarchived orphan agent;
        send_message checks ArchivedAt outside inOrder(a), mutating Awaiting=TRUE
        on an already-archived agent (coordinator.go:1146-1200, tools.go:178-190).
    B2: report() runs outside serial(a) and sets ReportedSinceMessage=TRUE + save
        BEFORE c.send(orch); if c.send fails, turnEnded suppresses endNotice and
        stalls Orchestrator forever (coordinator.go:983-998, prompts.go:190-198).
    B3: lineage.takeOver unlocks c.mu before Load(next)/Unfollow(prev); cancel before
        Load leaves neither session followed; adopt(S1->S3) omits intermediate S2
        from PreviousSessionIDs so S2 is never archived (lineage.go:236-298).
    B4: CompactionLog.Finish lacks runID check (stale finish clears newer Pending);
        Subagent StateOf checks run!=nil before call.Result==nil on Task(resume),
        misreporting a running resumed subagent as Completed (compaction.go:53-93,
        subagents.go:341-358).
*)
EXTENDS Naturals, FiniteSets

CONSTANTS
  BuggyMode

ASSUME BuggyMode \in BOOLEAN

VARIABLES
  (* --- 1. Workstream Archive vs Spawn / Send --- *)
  wsArchivePhase,    \* {"active", "archiving", "archived"}
  spawnPhase,        \* {"idle", "checked_active", "done"}
  sendPhase,         \* {"idle", "checked_active", "queued"}
  agentArchived,     \* BOOLEAN
  agentAwaiting,     \* BOOLEAN
  orphanAgent,       \* Witness for B1: agent created during/after Archive left unarchived
  mutatedArchived,   \* Witness for B1: send_message set Awaiting=TRUE after archive

  (* --- 2. Report vs TurnEnded --- *)
  turnActive,        \* Agent turn running
  reportedFlag,      \* a.ReportedSinceMessage
  orchNotified,      \* Orchestrator received report or endNotice for this turn
  reportPhase,       \* {"idle", "sending_orch"}
  lostTurnNotice,    \* Witness for B2: turn ended with !orchNotified and no notice sent

  (* --- 3. Lineage takeOver & adopt --- *)
  lineageHop,        \* Current active session: 1 (S1), 2 (S2), 3 (S3)
  followedSess,      \* Session currently followed by Host (0 = none)
  prevArchived,      \* Set of archived previous hops \subseteq {1, 2}
  takeOverPhase,     \* {"idle", "swapped_id"}
  orphanHop,         \* Witness for B3: intermediate S2 missed on adopt & archive
  unfollowedActive,  \* Witness for B3: takeOver left neither session followed

  (* --- 4. Compaction Epoch & Subagent Resume --- *)
  compactEpoch,      \* {1, 2}
  compactPending,    \* BOOLEAN
  compactInFlight,   \* Epoch of in-flight Finish callback (0 if none)
  staleCompactClear, \* Witness for B4a
  subagentResumed,   \* C2 started with Task(resume: S1) while C1's old Run is cached
  subagentCallDone,  \* C2 call.Result /= nil
  subagentShownDone  \* Witness for B4b: C2 shown Completed while call.Result == nil

vars == <<
  wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
  turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
  lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
  compactEpoch, compactPending, compactInFlight, staleCompactClear,
  subagentResumed, subagentCallDone, subagentShownDone
>>

Init ==
  /\ wsArchivePhase = "active"
  /\ spawnPhase = "idle"
  /\ sendPhase = "idle"
  /\ agentArchived = FALSE
  /\ agentAwaiting = TRUE
  /\ orphanAgent = FALSE
  /\ mutatedArchived = FALSE

  /\ turnActive = TRUE
  /\ reportedFlag = FALSE
  /\ orchNotified = FALSE
  /\ reportPhase = "idle"
  /\ lostTurnNotice = FALSE

  /\ lineageHop = 1
  /\ followedSess = 1
  /\ prevArchived = {}
  /\ takeOverPhase = "idle"
  /\ orphanHop = FALSE
  /\ unfollowedActive = FALSE

  /\ compactEpoch = 1
  /\ compactPending = TRUE
  /\ compactInFlight = 1
  /\ staleCompactClear = FALSE
  /\ subagentResumed = FALSE
  /\ subagentCallDone = FALSE
  /\ subagentShownDone = FALSE

-----------------------------------------------------------------------------
(* 1. Workstream Archive vs Spawn / Send (B1) *)

WsArchiveBegin ==
  /\ wsArchivePhase = "active"
  /\ wsArchivePhase' = IF BuggyMode THEN "archiving" ELSE "archived"
  \* Repaired B1: mark ws archiving/archived atomically under c.mu before stopping agents
  /\ agentArchived' = IF BuggyMode THEN agentArchived ELSE TRUE
  /\ IF ~BuggyMode THEN agentAwaiting' = FALSE ELSE UNCHANGED agentAwaiting
  /\ UNCHANGED <<spawnPhase, sendPhase, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

WsArchiveFinish ==
  /\ wsArchivePhase = "archiving"
  /\ wsArchivePhase' = "archived"
  /\ agentArchived' = TRUE
  /\ agentAwaiting' = FALSE
  /\ UNCHANGED <<spawnPhase, sendPhase, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

SpawnCheck ==
  /\ spawnPhase = "idle"
  /\ wsArchivePhase /= "archived"
  /\ spawnPhase' = "checked_active"
  /\ UNCHANGED <<wsArchivePhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

SpawnCommit ==
  /\ spawnPhase = "checked_active"
  /\ spawnPhase' = "done"
  \* Repaired B1: re-check w.ArchivedAt == "" under c.mu before appending new agent
  /\ IF ~BuggyMode /\ wsArchivePhase /= "active"
     THEN UNCHANGED orphanAgent
     ELSE IF wsArchivePhase = "archived"
          THEN orphanAgent' = TRUE
          ELSE UNCHANGED orphanAgent
  /\ UNCHANGED <<wsArchivePhase, sendPhase, agentArchived, agentAwaiting, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

SendMsgCheck ==
  /\ sendPhase = "idle"
  /\ ~agentArchived
  /\ sendPhase' = "queued"
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

SendMsgExecute ==
  /\ sendPhase = "queued"
  /\ sendPhase' = "idle"
  \* Repaired B1: re-check a.ArchivedAt == "" inside inOrder(a)
  /\ IF ~BuggyMode /\ agentArchived
     THEN UNCHANGED <<agentAwaiting, mutatedArchived>>
     ELSE /\ agentAwaiting' = TRUE
          /\ IF agentArchived THEN mutatedArchived' = TRUE ELSE UNCHANGED mutatedArchived
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, agentArchived, orphanAgent,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

-----------------------------------------------------------------------------
(* 2. Report vs TurnEnded (B2) *)

\* Agent calls report tool:
\* Bug B2: sets ReportedSinceMessage=TRUE BEFORE c.send(orch)!
\* Repaired B2: sends to orch first (or sets ReportedSinceMessage=TRUE ONLY on c.send success)
\* and runs inside serial(a).
ReportStart ==
  /\ turnActive
  /\ reportPhase = "idle"
  /\ reportPhase' = "sending_orch"
  /\ IF BuggyMode
     THEN reportedFlag' = TRUE
     ELSE UNCHANGED reportedFlag
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, orchNotified, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

ReportSendSucceed ==
  /\ reportPhase = "sending_orch"
  /\ reportPhase' = "idle"
  /\ reportedFlag' = TRUE
  /\ orchNotified' = TRUE
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

ReportSendFail ==
  /\ reportPhase = "sending_orch"
  /\ reportPhase' = "idle"
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

AgentTurnEnd ==
  /\ turnActive
  /\ (~BuggyMode => reportPhase = "idle")
  /\ turnActive' = FALSE
  \* endNotice is sent iff ~reportedFlag
  /\ IF ~reportedFlag
     THEN /\ orchNotified' = TRUE
          /\ UNCHANGED lostTurnNotice
     ELSE /\ UNCHANGED orchNotified
          /\ IF ~orchNotified
             THEN lostTurnNotice' = TRUE
             ELSE UNCHANGED lostTurnNotice
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               reportedFlag, reportPhase,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

-----------------------------------------------------------------------------
(* 3. Lineage takeOver & adopt (B3) *)

\* Handoff S1 -> S2 -> S3 (multi-hop compaction chain)
LineageAdvanceToS3 ==
  /\ lineageHop = 1
  /\ takeOverPhase = "idle"
  /\ lineageHop' = 3
  /\ IF BuggyMode
     THEN \* Bug B3a: adopt jumps S1->S3, forgetting S2 from PreviousSessionIDs!
          /\ prevArchived' = {1}
          /\ orphanHop' = TRUE
     ELSE \* Repaired B3a: walks intermediate hops and records S1 and S2
          /\ prevArchived' = {1, 2}
          /\ UNCHANGED orphanHop
  /\ takeOverPhase' = "swapped_id"
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               followedSess, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

TakeOverLoadSuccess ==
  /\ takeOverPhase = "swapped_id"
  /\ takeOverPhase' = "idle"
  /\ followedSess' = lineageHop
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, prevArchived, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

\* Load(next) fails/cancels mid-takeOver:
\* Bug B3b: still calls Unfollow(prev), leaving followedSess = 0!
\* Repaired B3b: Load(next) runs before Unfollow(prev); on failure keeps prev followed.
TakeOverLoadFail ==
  /\ takeOverPhase = "swapped_id"
  /\ takeOverPhase' = "idle"
  /\ IF BuggyMode
     THEN /\ followedSess' = 0
          /\ unfollowedActive' = TRUE
     ELSE UNCHANGED <<followedSess, unfollowedActive>>
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, prevArchived, orphanHop,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

-----------------------------------------------------------------------------
(* 4. Compaction Epoch & Subagent Resume (B4) *)

\* Overlapping /compact #2 starts while #1's finish callback is still in flight
CompactStartOverlap ==
  /\ compactEpoch = 1
  /\ compactEpoch' = 2
  /\ compactPending' = TRUE
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

CompactFinishCallback ==
  /\ compactInFlight > 0
  /\ compactInFlight' = 0
  /\ IF BuggyMode \/ compactInFlight = compactEpoch
     THEN /\ compactPending' = FALSE
          /\ IF compactInFlight /= compactEpoch
             THEN staleCompactClear' = TRUE
             ELSE UNCHANGED staleCompactClear
     ELSE UNCHANGED <<compactPending, staleCompactClear>>
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, subagentResumed, subagentCallDone, subagentShownDone>>

CompactFinishEpoch2 ==
  /\ compactEpoch = 2
  /\ compactInFlight = 0
  /\ compactPending
  /\ compactPending' = FALSE
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactInFlight, staleCompactClear,
               subagentResumed, subagentCallDone, subagentShownDone>>

SubagentStartResume ==
  /\ ~subagentResumed
  /\ subagentResumed' = TRUE
  \* Bug B4b: StateOf checks stale prior Run != nil before call.Result == nil!
  /\ IF BuggyMode
     THEN subagentShownDone' = TRUE
     ELSE UNCHANGED subagentShownDone
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentCallDone>>

SubagentFinishResume ==
  /\ subagentResumed
  /\ ~subagentCallDone
  /\ subagentCallDone' = TRUE
  /\ subagentShownDone' = TRUE
  /\ UNCHANGED <<wsArchivePhase, spawnPhase, sendPhase, agentArchived, agentAwaiting, orphanAgent, mutatedArchived,
               turnActive, reportedFlag, orchNotified, reportPhase, lostTurnNotice,
               lineageHop, followedSess, prevArchived, takeOverPhase, orphanHop, unfollowedActive,
               compactEpoch, compactPending, compactInFlight, staleCompactClear,
               subagentResumed>>

WorkstreamTerminated ==
  /\ wsArchivePhase = "archived"
  /\ spawnPhase \in {"idle", "done"}
  /\ sendPhase = "idle"
  /\ ~turnActive
  /\ reportPhase = "idle"
  /\ lineageHop = 3
  /\ takeOverPhase = "idle"
  /\ compactInFlight = 0
  /\ ~compactPending
  /\ subagentCallDone
  /\ UNCHANGED vars

Next ==
  \/ WsArchiveBegin \/ WsArchiveFinish
  \/ SpawnCheck \/ SpawnCommit \/ SendMsgCheck \/ SendMsgExecute
  \/ ReportStart \/ ReportSendSucceed \/ ReportSendFail \/ AgentTurnEnd
  \/ LineageAdvanceToS3 \/ TakeOverLoadSuccess \/ TakeOverLoadFail
  \/ CompactStartOverlap \/ CompactFinishCallback \/ CompactFinishEpoch2
  \/ SubagentStartResume \/ SubagentFinishResume
  \/ WorkstreamTerminated

Spec ==
  /\ Init
  /\ [][Next]_vars
  /\ WF_vars(WsArchiveFinish)
  /\ WF_vars(SendMsgExecute)
  /\ WF_vars(CompactFinishCallback)
  /\ WF_vars(CompactFinishEpoch2)

-----------------------------------------------------------------------------
(* Safety Invariants *)

TypeOK ==
  /\ wsArchivePhase \in {"active", "archiving", "archived"}
  /\ lineageHop \in {1, 3}
  /\ compactEpoch \in {1, 2}

\* S1 (B1): Archiving a Workstream never leaves an orphan unarchived agent or sends to archived agent.
SafetyArchiveConsistent ==
  ~orphanAgent /\ ~mutatedArchived

\* S2 (B2): When an agent's turn ends, the Orchestrator is never silently left without report or notice.
SafetyNoLostReportOrNotice ==
  ~lostTurnNotice

\* S3 (B3): Lineage handoff never drops intermediate hops or leaves active agent unfollowed.
SafetyLineageComplete ==
  ~orphanHop /\ ~unfollowedActive

\* S4 (B4): Stale compaction callbacks never clear a newer epoch; running resumed subagent never shows Done.
SafetyCompactionAndSubagent ==
  ~staleCompactClear /\ (~subagentCallDone => ~subagentShownDone)

\* Liveness: Active compaction eventually finishes.
LivenessCompactCompletes ==
  [](compactPending => <> ~compactPending)

=============================================================================
