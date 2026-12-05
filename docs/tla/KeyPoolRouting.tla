--------------------------- MODULE KeyPoolRouting ---------------------------
(*
  Formal specification of KeyPool session routing, LLMProxy error cooling,
  Pool.Start/Stop sink ownership, and CacheWarmer concurrency.

  Source files modeled:
    - apps/native/pkg/keypool/pool.go        (Pool: Start, Stop, Route, EvictAndSwitch)
    - apps/native/pkg/llmproxy/keys/usage.go (KeyRotator: SelectKeyForModel, MarkKeyPoolError)
    - apps/native/pkg/llmproxy/proxy/proxy.go(ServeHTTP: Route vs MarkKeyPoolError)
    - apps/native/pkg/llmproxy/proxy/cachewarm.go (CacheWarmer: Observe, SetMode, fire, Probe)

  Modeled bugs (active when BuggyMode = TRUE):
    B1: Pool.Route passes presentedKey (stale droid hook cache) instead of b.key
        to SelectKeyForModel for an active bound session, reverting p.sessions[sid]
        back onto a cooled/failed key (pool.go:480-498).
    B2: Pool.Stop unlocks p.mu with p.sinks non-nil, shuts down proxy, then re-locks
        and closes p.sinks[0]; a concurrent Pool.Start() creates new sinks that
        the old Stop() closes out from under the running pool (pool.go:350, 568-594).
    B3: proxy.ServeHTTP overwrites local `pool = wantPool` returned by Route() before
        402/429 error handling calls MarkKeyPoolError(presentedKey, pool, status),
        cooling the wrong billing pool on presentedKey (proxy.go:326-327, 433).
    B4: CacheWarmer.Observe() checks Mode()==off before acquiring w.mu; concurrent
        SetMode(off) clears entries, then Observe() adds a scheduled entry while off
        (cachewarm.go:288, 329-341).
    B5: CacheWarmer.fire() and Probe() run w.send concurrently on the same warmEntry
        without locking or per-entry single-flight guard (cachewarm.go:551-609, 692-766).
*)
EXTENDS Naturals, FiniteSets

CONSTANTS
  BuggyMode

ASSUME BuggyMode \in BOOLEAN

Keys    == {1, 2}
Pools   == {"standard", "core"}
Reqs    == {1}
Sinks   == {1, 2}
StopGen == {1, 2}

VARIABLES
  poolRunning,       \* Pool has active px/rotator
  activeSink,        \* Current sink ID (0 if none)
  nextSink,          \* Next sink ID to allocate (cyclic over Sinks)
  sinkClosed,        \* [Sinks -> BOOLEAN]
  stopPhase,         \* {"idle", "shutting_down"}
  stopCapturedSink,  \* Sink snapshot in Stop() (repaired mode)
  stopGen,           \* Pool Stop/Start epoch
  keyCooled,         \* [Keys -> [Pools -> BOOLEAN]]
  boundKey,          \* Session S1 bound key in p.sessions (0 if unbound)
  boundPool,         \* Session S1 bound pool in p.sessions
  hookKey,           \* What droid's Key Hook currently sends as presentedKey
  reqPhase,          \* [Reqs -> {"idle", "routed", "upstream_429"}]
  reqPresented,      \* [Reqs -> Keys]
  reqRequestedPool,  \* [Reqs -> Pools] (actual billing pool of the model)
  reqRecordedPool,   \* [Reqs -> Pools] (`pool` local var overwritten by Route in BuggyMode)
  revertedToFailed,  \* Safety witness for B1
  wrongPoolCooled,   \* Safety witness for B3
  cacheMode,         \* {"off", "idle"}
  observePhase,      \* {"idle", "checked_on"}
  warmState,         \* {"none", "scheduled", "refreshing"}
  warmInFlight,      \* Number of concurrent w.send calls in current entry (fire + Probe)
  warmStaleInFlight  \* Cancelled sends from prior SetMode(off) draining out

vars == <<
  poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
  keyCooled, boundKey, boundPool, hookKey,
  reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
  revertedToFailed, wrongPoolCooled,
  cacheMode, observePhase, warmState, warmInFlight, warmStaleInFlight
>>

Init ==
  /\ poolRunning = TRUE
  /\ activeSink = 1
  /\ nextSink = 2
  /\ sinkClosed = [s \in Sinks |-> FALSE]
  /\ stopPhase = "idle"
  /\ stopCapturedSink = 0
  /\ stopGen = 1
  /\ keyCooled = [k \in Keys |-> [p \in Pools |-> FALSE]]
  /\ boundKey = 1
  /\ boundPool = "standard"
  /\ hookKey = 1
  /\ reqPhase = [r \in Reqs |-> "idle"]
  /\ reqPresented = [r \in Reqs |-> 1]
  /\ reqRequestedPool = [r \in Reqs |-> "standard"]
  /\ reqRecordedPool = [r \in Reqs |-> "standard"]
  /\ revertedToFailed = FALSE
  /\ wrongPoolCooled = FALSE
  /\ cacheMode = "idle"
  /\ observePhase = "idle"
  /\ warmState = "none"
  /\ warmInFlight = 0
  /\ warmStaleInFlight = 0

-----------------------------------------------------------------------------
(* Pool Start & Stop vs p.sinks lifecycle (B2) *)

PoolStopBegin ==
  /\ poolRunning
  /\ stopPhase = "idle"
  /\ poolRunning' = FALSE
  /\ stopPhase' = "shutting_down"
  /\ stopCapturedSink' = activeSink
  /\ IF BuggyMode
     THEN UNCHANGED <<activeSink, sinkClosed, stopGen>>
     ELSE /\ activeSink' = 0
          /\ stopGen' = IF stopGen = 2 THEN 1 ELSE stopGen + 1
          /\ UNCHANGED sinkClosed
  /\ UNCHANGED <<nextSink, keyCooled, boundKey, boundPool, hookKey,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               cacheMode, observePhase, warmState, warmInFlight, warmStaleInFlight>>

PoolStopFinish ==
  /\ stopPhase = "shutting_down"
  /\ stopPhase' = "idle"
  \* Bug B2: In BuggyMode, Stop closes whatever p.sinks[0] currently is (activeSink),
  \* even if a concurrent PoolStart already allocated a new sink!
  /\ LET target == IF BuggyMode THEN activeSink ELSE stopCapturedSink IN
     /\ IF target /= 0
        THEN sinkClosed' = [sinkClosed EXCEPT ![target] = TRUE]
        ELSE UNCHANGED sinkClosed
     /\ IF BuggyMode
        THEN activeSink' = 0
        ELSE UNCHANGED activeSink
  /\ stopCapturedSink' = 0
  /\ UNCHANGED <<poolRunning, nextSink, stopGen, keyCooled, boundKey, boundPool, hookKey,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               cacheMode, observePhase, warmState, warmInFlight, warmStaleInFlight>>

PoolStart ==
  /\ ~poolRunning
  /\ LET s == nextSink IN
     /\ poolRunning' = TRUE
     /\ activeSink' = s
     /\ nextSink' = IF s = 2 THEN 1 ELSE 2
     /\ sinkClosed' = [sinkClosed EXCEPT ![s] = FALSE]
  /\ UNCHANGED <<stopPhase, stopCapturedSink, stopGen, keyCooled, boundKey, boundPool, hookKey,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               cacheMode, observePhase, warmState, warmInFlight, warmStaleInFlight>>

-----------------------------------------------------------------------------
(* KeyPool Routing & Proxy Error Handling (B1, B3) *)

\* A request arrives from droid carrying `hookKey` for a model in `requestedPool`.
ReqArrive(r) ==
  /\ poolRunning
  /\ reqPhase[r] = "idle"
  /\ \E mp \in Pools :
       LET presented == hookKey
           \* SelectKeyForModel prefers preferredKey if not cooled in mp, else picks uncooled key
           pref == IF BuggyMode /\ boundKey /= 0 THEN presented
                   ELSE IF boundKey /= 0 THEN boundKey ELSE presented
           chosen ==
             IF ~keyCooled[pref][mp] THEN pref
             ELSE IF \E k \in Keys : ~keyCooled[k][mp] THEN (CHOOSE k \in Keys : ~keyCooled[k][mp])
             ELSE pref
           \* Model's own pool vs fallback pool (if standard cooled, core might still work on same key)
           wantPool == IF ~keyCooled[chosen][mp] THEN mp ELSE "core"
       IN
       /\ reqPhase' = [reqPhase EXCEPT ![r] = "routed"]
       /\ reqPresented' = [reqPresented EXCEPT ![r] = presented]
       /\ reqRequestedPool' = [reqRequestedPool EXCEPT ![r] = mp]
       /\ reqRecordedPool' = [reqRecordedPool EXCEPT ![r] = IF BuggyMode THEN wantPool ELSE mp]
       /\ IF boundKey /= 0 /\ keyCooled[presented][mp] /\ ~keyCooled[boundKey][mp] /\ chosen = presented
          THEN revertedToFailed' = TRUE
          ELSE UNCHANGED revertedToFailed
       /\ boundKey' = chosen
       /\ boundPool' = wantPool
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               keyCooled, hookKey, wrongPoolCooled,
               cacheMode, observePhase, warmState, warmInFlight, warmStaleInFlight>>

\* Request hits upstream 429/402 capacity error on `reqPresented[r]`
ReqHitCapacityError(r) ==
  /\ reqPhase[r] = "routed"
  /\ LET pk == reqPresented[r]
         actualPool == reqRequestedPool[r]
         cooledPool == reqRecordedPool[r]
     IN
     /\ IF cooledPool /= actualPool
        THEN wrongPoolCooled' = TRUE
        ELSE UNCHANGED wrongPoolCooled
     /\ keyCooled' = [keyCooled EXCEPT ![pk][cooledPool] = TRUE]
     \* EvictAndSwitch moves session binding away from failed pk if another uncooled key exists
     /\ IF \E k \in Keys : k /= pk /\ ~keyCooled[k][actualPool]
        THEN LET nxt == CHOOSE k \in Keys : k /= pk /\ ~keyCooled[k][actualPool] IN
             /\ boundKey' = nxt
             /\ boundPool' = actualPool
        ELSE UNCHANGED <<boundKey, boundPool>>
     /\ reqPhase' = [reqPhase EXCEPT ![r] = "idle"]
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               hookKey, reqPresented, reqRequestedPool, reqRecordedPool, revertedToFailed,
               cacheMode, observePhase, warmState, warmInFlight, warmStaleInFlight>>

\* Request succeeds upstream
ReqSucceed(r) ==
  /\ reqPhase[r] = "routed"
  /\ ~keyCooled[reqPresented[r]][reqRequestedPool[r]]
  /\ reqPhase' = [reqPhase EXCEPT ![r] = "idle"]
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               keyCooled, boundKey, boundPool, hookKey,
               reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               cacheMode, observePhase, warmState, warmInFlight, warmStaleInFlight>>

\* Droid Key Hook eventually syncs llm-key file to boundKey (or lags behind!)
HookSync ==
  /\ boundKey /= 0
  /\ hookKey /= boundKey
  /\ hookKey' = boundKey
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               keyCooled, boundKey, boundPool,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               cacheMode, observePhase, warmState, warmInFlight, warmStaleInFlight>>

\* Periodic usage refresh clears cooldowns when quota resets
ResetCooldowns ==
  /\ \E k \in Keys, p \in Pools : keyCooled[k][p]
  /\ keyCooled' = [k \in Keys |-> [p \in Pools |-> FALSE]]
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               boundKey, boundPool, hookKey,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               cacheMode, observePhase, warmState, warmInFlight, warmStaleInFlight>>

-----------------------------------------------------------------------------
(* CacheWarmer Observe vs SetMode(off) & fire vs Probe (B4, B5) *)

WarmObserveCheck ==
  /\ observePhase = "idle"
  /\ cacheMode /= "off"
  /\ observePhase' = "checked_on"
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               keyCooled, boundKey, boundPool, hookKey,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               cacheMode, warmState, warmInFlight, warmStaleInFlight>>

WarmObserveCommit ==
  /\ observePhase = "checked_on"
  /\ observePhase' = "idle"
  \* Repaired B4: re-check cacheMode /= "off" under w.mu before scheduling entry
  /\ IF ~BuggyMode /\ cacheMode = "off"
     THEN UNCHANGED warmState
     ELSE warmState' = IF warmState = "none" THEN "scheduled" ELSE warmState
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               keyCooled, boundKey, boundPool, hookKey,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               cacheMode, warmInFlight, warmStaleInFlight>>

WarmSetModeOff ==
  /\ cacheMode /= "off"
  /\ cacheMode' = "off"
  /\ warmState' = "none"
  /\ IF ~BuggyMode
     THEN /\ warmStaleInFlight' = warmStaleInFlight + warmInFlight
          /\ warmInFlight' = 0
     ELSE UNCHANGED <<warmInFlight, warmStaleInFlight>>
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               keyCooled, boundKey, boundPool, hookKey,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               observePhase>>

WarmSetModeOn ==
  /\ cacheMode = "off"
  /\ cacheMode' = "idle"
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               keyCooled, boundKey, boundPool, hookKey,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               observePhase, warmState, warmInFlight, warmStaleInFlight>>

WarmFireStart ==
  /\ warmState = "scheduled"
  /\ cacheMode /= "off"
  /\ warmInFlight + warmStaleInFlight < 2
  /\ warmState' = "refreshing"
  /\ warmInFlight' = warmInFlight + 1
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               keyCooled, boundKey, boundPool, hookKey,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               cacheMode, observePhase, warmStaleInFlight>>

\* Bug B5: Probe() runs even when warmState="refreshing" in BuggyMode!
WarmProbeStart ==
  /\ cacheMode /= "off"
  /\ (BuggyMode \/ warmState /= "refreshing")
  /\ warmInFlight + warmStaleInFlight < 2
  /\ warmState' = "refreshing"
  /\ warmInFlight' = warmInFlight + 1
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               keyCooled, boundKey, boundPool, hookKey,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               cacheMode, observePhase, warmStaleInFlight>>

WarmSendFinish ==
  /\ warmInFlight > 0
  /\ warmInFlight' = warmInFlight - 1
  /\ IF warmInFlight' = 0 /\ warmState = "refreshing"
     THEN warmState' = IF cacheMode = "off" THEN "none" ELSE "scheduled"
     ELSE UNCHANGED warmState
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               keyCooled, boundKey, boundPool, hookKey,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               cacheMode, observePhase, warmStaleInFlight>>

WarmStaleSendDrain ==
  /\ warmStaleInFlight > 0
  /\ warmStaleInFlight' = warmStaleInFlight - 1
  /\ UNCHANGED <<poolRunning, activeSink, nextSink, sinkClosed, stopPhase, stopCapturedSink, stopGen,
               keyCooled, boundKey, boundPool, hookKey,
               reqPhase, reqPresented, reqRequestedPool, reqRecordedPool,
               revertedToFailed, wrongPoolCooled,
               cacheMode, observePhase, warmState, warmInFlight>>

Next ==
  \/ PoolStopBegin \/ PoolStopFinish \/ PoolStart
  \/ \E r \in Reqs : ReqArrive(r) \/ ReqHitCapacityError(r) \/ ReqSucceed(r)
  \/ HookSync \/ ResetCooldowns
  \/ WarmObserveCheck \/ WarmObserveCommit \/ WarmSetModeOff \/ WarmSetModeOn
  \/ WarmFireStart \/ WarmProbeStart \/ WarmSendFinish \/ WarmStaleSendDrain

Spec ==
  /\ Init
  /\ [][Next]_vars
  /\ WF_vars(PoolStopFinish)
  /\ WF_vars(WarmSendFinish)
  /\ WF_vars(WarmStaleSendDrain)

-----------------------------------------------------------------------------
(* Safety Invariants *)

TypeOK ==
  /\ poolRunning \in BOOLEAN
  /\ activeSink \in Sinks \cup {0}
  /\ boundKey \in Keys \cup {0}
  /\ warmInFlight \in 0..2

\* S1 (B1): Active bound session never reverts to a failed presentedKey when b.key is healthy.
SafetyNoRevertToFailedKey ==
  ~revertedToFailed

\* S2 (B2): A running Pool's active sink must never be closed by an old Stop().
SafetyNoClosedLiveSink ==
  (poolRunning /\ activeSink /= 0) => ~sinkClosed[activeSink]

\* S3 (B3): 402/429 error must cool the model's requested billing pool, never a mismatched wantPool.
SafetyCorrectPoolCooled ==
  ~wrongPoolCooled

\* S4 (B4): While CacheWarmer mode is "off", no warmEntry may remain scheduled.
SafetyNoWarmEntryWhenOff ==
  (cacheMode = "off") => (warmState /= "scheduled")

\* S5 (B5): At most one concurrent warm send (fire/Probe) per entry.
SafetySingleWarmInFlight ==
  warmInFlight <= 1

=============================================================================
