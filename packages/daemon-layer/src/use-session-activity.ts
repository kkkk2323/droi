// What the Sessions are doing right now, for the sidebar's activity marks:
// working, or stopped until the human answers (a permission request or a
// question). A Session this Client has loaded reports through the SDK's state
// manager. For the rest, the Daemon's list of open Sessions gives the state at
// connect and its working-state notifications keep it current, so a Session
// driven from the phone shows as busy on the computer too, the way the
// Factory App does it. A `/compact` this Client started shows as compacting
// from its own log (compaction.ts), since the Daemon reports no state for it.
// A Queued Question counts as waiting for the human once the agent rests.
import { useCallback, useMemo, useSyncExternalStore } from 'react'
import { useCompactions } from './compaction'
import { useDaemonConnection } from './connection-context'
import type { DaemonConnection } from './connection'
import { LOAD_STATE, SESSION_EVENT } from './sdk-enums'

export type SessionActivity = 'working' | 'needs-input' | 'compacting'

const NONE: ReadonlyMap<string, SessionActivity> = new Map()

/** `pendingAskUser`: the ask-user Prompts the Session holds, Queued Questions among them. */
export function activityOf(
  workingState: string | null | undefined,
  pendingAskUser = 0,
): SessionActivity | null {
  if (!workingState || workingState === 'idle') return pendingAskUser > 0 ? 'needs-input' : null
  if (workingState === 'waiting_for_tool_confirmation') return 'needs-input'
  if (workingState === 'compacting_conversation') return 'compacting'
  return 'working'
}

/** How many of some Sessions are busy, for a folded group's header. */
export interface Busy {
  working: number
  needsInput: number
}

/**
 * Counts the Sessions working (subagents running count as working) and the
 * ones waiting for an answer; null when none is doing anything.
 */
export function countBusy(
  sessions: readonly { sessionId: string }[],
  activity: ReadonlyMap<string, SessionActivity>,
  subagentsRunning: ReadonlyMap<string, number> = new Map(),
): Busy | null {
  let working = 0
  let needsInput = 0
  for (const { sessionId } of sessions) {
    const doing = activity.get(sessionId)
    if (doing === 'needs-input') needsInput += 1
    else if (doing || (subagentsRunning.get(sessionId) ?? 0) > 0) working += 1
  }
  return working + needsInput > 0 ? { working, needsInput } : null
}

interface ActivityStore {
  subscribe(listener: () => void): () => void
  getSnapshot(): ReadonlyMap<string, SessionActivity>
}

const stores = new WeakMap<DaemonConnection, ActivityStore>()

function activityStore(connection: DaemonConnection): ActivityStore {
  let store = stores.get(connection)
  if (!store) {
    store = createActivityStore(connection)
    stores.set(connection, store)
  }
  return store
}

export function createActivityStore(connection: DaemonConnection): ActivityStore {
  const { controller, sessionState } = connection
  /** Working states the Daemon reported for Sessions, loaded here or not. */
  const reported = new Map<string, string>()
  /**
   * The ask-user Prompts each opened Session held when the Daemon last listed
   * them (`pendingAskUserRequestCount`), for the Sessions not followed.
   */
  const listedAskUser = new Map<string, number>()
  /**
   * Sessions whose ask-user Prompts this Client follows itself: a loaded one
   * restores them, and a Prompt the Daemon sends here is one it holds.
   */
  const followed = new Set<string>()
  const listeners = new Set<() => void>()
  let snapshot: ReadonlyMap<string, SessionActivity> | null = null

  const changed = () => {
    snapshot = null
    for (const listener of listeners) listener()
  }
  // One read of the opened Sessions at a time. A rest (or a reconnect) that
  // comes while one is in flight reads once more after it, since the answer
  // in flight may predate it. Updates received during an in-flight read are
  // buffered and replayed on top of a reset so live events are never wiped out.
  let reading = false
  let again = false
  let fresh = false
  const updatedDuringRead = new Map<string, string>()
  const followedDuringRead = new Set<string>()
  const read = () => {
    if (reading) {
      again = true
      return
    }
    reading = true
    const reset = fresh
    fresh = false
    updatedDuringRead.clear()
    followedDuringRead.clear()
    void controller
      .listOpenedSessions()
      .then(
        (opened) => {
          if (reset) {
            reported.clear()
            followed.clear()
            for (const session of opened) reported.set(session.sessionId, session.workingState)
            for (const [id, st] of updatedDuringRead) reported.set(id, st)
            for (const id of followedDuringRead) followed.add(id)
          }
          listedAskUser.clear()
          for (const session of opened) {
            if (session.pendingAskUserRequestCount && !followed.has(session.sessionId)) {
              listedAskUser.set(session.sessionId, session.pendingAskUserRequestCount)
            }
          }
          changed()
        },
        (error) => {
          if (reset) fresh = true
          console.error(error)
        },
      )
      .finally(() => {
        reading = false
        updatedDuringRead.clear()
        followedDuringRead.clear()
        if (again) {
          again = false
          read()
        }
      })
  }
  // The Daemon tells this Client of every Session's working state, but of a
  // Prompt only for the Sessions it loaded, and counts the Prompts only when
  // asked. A listed count is stale once the Session works, and a Queued
  // Question counts only once the agent rests, so each rest asks again.
  const onWorkingState = ({ sessionId, newState }: { sessionId: string; newState: string }) => {
    reported.set(sessionId, newState)
    if (reading) updatedDuringRead.set(sessionId, newState)
    if (!followed.has(sessionId)) {
      listedAskUser.delete(sessionId)
      if (newState === 'idle') read()
    }
    changed()
  }
  // Events missed while disconnected are made up for by asking what is open now.
  const onConnected = () => {
    fresh = true
    read()
  }
  const onAskUserRequested = ({ sessionId }: { sessionId: string }) => {
    followed.add(sessionId)
    if (reading) followedDuringRead.add(sessionId)
    changed()
  }

  let detach: (() => void) | null = null
  const attach = () => {
    controller.on('droidWorkingStateChanged', onWorkingState)
    controller.on('connected', onConnected)
    controller.on('askUserRequested', onAskUserRequested)
    controller.on('askUserResolved', changed)
    const unsubscribe = sessionState.subscribeToSessionEvents(
      [SESSION_EVENT.workingStateChanged, SESSION_EVENT.loadStateChanged],
      changed,
    )
    if (connection.getState().status === 'connected') onConnected()
    return () => {
      controller.off('droidWorkingStateChanged', onWorkingState)
      controller.off('connected', onConnected)
      controller.off('askUserRequested', onAskUserRequested)
      controller.off('askUserResolved', changed)
      unsubscribe()
    }
  }

  return {
    subscribe(listener) {
      if (listeners.size === 0) detach = attach()
      listeners.add(listener)
      return () => {
        listeners.delete(listener)
        if (listeners.size === 0) {
          detach?.()
          detach = null
        }
      }
    },
    getSnapshot() {
      if (snapshot) return snapshot
      const busy = new Map<string, SessionActivity>()
      const held = new Map<string, number>()
      for (const request of controller.getPendingAskUserRequests()) {
        held.set(request.sessionId, (held.get(request.sessionId) ?? 0) + 1)
      }
      const askUser = (id: string) =>
        followed.has(id) ? (held.get(id) ?? 0) : (listedAskUser.get(id) ?? held.get(id) ?? 0)
      for (const [id, state] of reported) {
        const activity = activityOf(state, askUser(id))
        if (activity) busy.set(id, activity)
      }
      for (const id of followed) {
        if (reported.has(id)) continue
        const activity = activityOf(null, askUser(id))
        if (activity) busy.set(id, activity)
      }
      // A loaded Session knows best; its manager has the state after any local step,
      // and its load restored the Prompts it holds.
      for (const id of sessionState.getAllSessionIds()) {
        const manager = sessionState.getSessionManager(id)
        if (!manager || sessionState.getSessionLoadState(id) !== LOAD_STATE.loaded) continue
        const activity = activityOf(manager.getDroidWorkingState(), held.get(id) ?? 0)
        if (activity) busy.set(id, activity)
        else busy.delete(id)
      }
      snapshot = busy.size === 0 ? NONE : busy
      return snapshot
    },
  }
}

export function useSessionActivity(): ReadonlyMap<string, SessionActivity> {
  const connection = useDaemonConnection()
  const store = activityStore(connection)
  const subscribe = useCallback((listener: () => void) => store.subscribe(listener), [store])
  const getSnapshot = useCallback(() => store.getSnapshot(), [store])
  const reported = useSyncExternalStore(subscribe, getSnapshot, () => NONE)
  const { pending } = useCompactions()
  return useMemo(() => {
    if (pending.size === 0) return reported
    const merged = new Map(reported)
    for (const id of pending) merged.set(id, 'compacting')
    return merged
  }, [reported, pending])
}
