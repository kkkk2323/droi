// Draft Session: a Session the New session page opens as soon as it knows the
// Workspace, because the Daemon lists skills and commands per Session only
// and the composer wants them before the first send. The draft carries
// DRAFT_TAG, which keeps it out of every Client's list; the first send takes
// it over (drops the tag, applies the page's settings). A connection holds at
// most one draft: opening one for another Workspace closes the previous one.
// A draft in a Scratch Workspace takes its folder along when it is closed
// (the Gateway only removes it while it is empty).
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import type { DaemonConnection } from './connection'
import { useConnectionState, useDaemonConnection } from './connection-context'
import { LOAD_STATE } from './sdk-enums'
import { DRAFT_TAG, SESSIONS_QUERY_KEY, isScratch, type SessionTag } from './sessions'
import { defaultToolMode, type ToolMode } from './tool-mode'
import { openSession, type NewSessionSettings } from './use-new-session'

interface Opened {
  sessionId: string
  /** What the Daemon gave the draft; a Session keeps it for its lifetime. */
  toolMode: ToolMode | null
}

interface Draft {
  path: string
  /** What the Session keeps once taken; DRAFT_TAG comes on top while it is a draft. */
  tags: SessionTag[]
  /** The device default it was opened with; a draft from before a change is reopened. */
  requested: ToolMode | null
  opened: Promise<Opened | null>
  /** Set once the Daemon answered. */
  settled?: Opened | null
  /** Marked if the transport dropped while this draft was in flight or open. */
  stale?: boolean
}

const NO_TAGS: SessionTag[] = []
const drafts = new WeakMap<DaemonConnection, Draft>()
const unclaimedScratches = new WeakMap<DaemonConnection, Set<string>>()
const scratchRequests = new WeakMap<DaemonConnection, Set<{ cancelled: boolean }>>()
const observedConnections = new WeakSet<DaemonConnection>()

function ensureConnectionWatcher(connection: DaemonConnection): void {
  if (observedConnections.has(connection)) return
  observedConnections.add(connection)
  connection.subscribe(() => {
    if (connection.getState().status !== 'connected') {
      const current = drafts.get(connection)
      if (current) current.stale = true
    }
  })
}

function trackScratch(connection: DaemonConnection, path: string): void {
  let paths = unclaimedScratches.get(connection)
  if (!paths) {
    paths = new Set()
    unclaimedScratches.set(connection, paths)
  }
  paths.add(path)
}

/** Marks a Scratch Workspace folder as claimed by a real Session so closeDraftSession will not trash it. */
export function claimScratchFolder(connection: DaemonConnection, path: string): void {
  unclaimedScratches.get(connection)?.delete(path)
}

/** Creates a Scratch Workspace folder tied to this New Session flow; trashes it if cancelled before completion. */
export async function createScratchFolder(connection: DaemonConnection): Promise<string | null> {
  const token = { cancelled: false }
  let tokens = scratchRequests.get(connection)
  if (!tokens) {
    tokens = new Set()
    scratchRequests.set(connection, tokens)
  }
  tokens.add(token)
  try {
    const path = await connection.scratch.create()
    if (token.cancelled) {
      await connection.scratch.trash(path).catch(() => {})
      return null
    }
    trackScratch(connection, path)
    return path
  } finally {
    tokens.delete(token)
  }
}

function discard(connection: DaemonConnection, draft: Draft, keepFolder = false): void {
  if (drafts.get(connection) === draft) drafts.delete(connection)
  if (!keepFolder && isScratch(draft.tags)) {
    unclaimedScratches.get(connection)?.delete(draft.path)
  }
  void draft.opened.then(async (opened) => {
    if (opened) await connection.controller.closeSession(opened.sessionId).catch(() => {})
    if (!keepFolder && isScratch(draft.tags)) {
      await connection.scratch.trash(draft.path).catch(() => {})
    }
  })
}

/** The folder of the connection's draft when it is in a Scratch Workspace, to open again. */
export function scratchDraftFolder(connection: DaemonConnection): string | null {
  const current = drafts.get(connection)
  return current && isScratch(current.tags) ? current.path : null
}

/** Cancels pending scratch folder creation and trashes any unclaimed scratch folders. */
export function discardUnclaimedScratches(connection: DaemonConnection): void {
  const tokens = scratchRequests.get(connection)
  if (tokens) {
    for (const token of tokens) token.cancelled = true
    tokens.clear()
  }
  const current = drafts.get(connection)
  if (current && isScratch(current.tags)) discard(connection, current)
  const paths = unclaimedScratches.get(connection)
  if (paths) {
    for (const path of paths) void connection.scratch.trash(path).catch(() => {})
    paths.clear()
  }
}

/** Closes the connection's draft, if any: the New session page was left without sending. */
export function closeDraftSession(connection: DaemonConnection): void {
  const current = drafts.get(connection)
  if (current) discard(connection, current)
  discardUnclaimedScratches(connection)
}

/** The draft for this Workspace, opened (or reopened) when there is none usable. */
function draftFor(
  connection: DaemonConnection,
  path: string,
  tags: SessionTag[],
): Promise<Opened | null> {
  ensureConnectionWatcher(connection)
  const current = drafts.get(connection)
  const failed = current !== undefined && 'settled' in current && current.settled === null
  // A drop marks every Session not loaded; the Daemon may have restarted without it,
  // or the drop may have landed before the first Loaded event arrived.
  const lost =
    Boolean(current?.stale) ||
    failed ||
    (current?.settled != null &&
      connection.sessionState.getSessionLoadState(current.settled.sessionId) !== LOAD_STATE.loaded)
  const requested = defaultToolMode.get()
  if (current && current.path === path && current.requested === requested && !lost) {
    return current.opened
  }
  // A lost draft is reopened in the same folder, so that folder stays.
  if (current) discard(connection, current, current.path === path)
  const draft: Draft = {
    path,
    tags,
    requested,
    stale: false,
    // An unusable directory is reported by the ordinary create on send.
    opened: openSession(connection, path, {
      tags: [{ name: DRAFT_TAG }, ...tags],
      settings: {
        modelId: null,
        reasoningEffort: null,
        autonomyLevel: null,
        toolExecutionMode: requested,
      },
    }).then(
      (opened) =>
        'sessionId' in opened
          ? { sessionId: opened.sessionId, toolMode: opened.toolExecutionMode }
          : null,
      () => null,
    ),
  }
  void draft.opened.then((opened) => (draft.settled = opened))
  drafts.set(connection, draft)
  return draft.opened
}

export interface DraftSession {
  /** The draft for the Workspace, once the Daemon has opened it. */
  sessionId: string | null
  /** The draft's tool mode, once the Daemon has opened it. */
  toolMode: ToolMode | null
  /** A send is taking the draft over; the page is about to leave. */
  isTaking: boolean
  /**
   * Turns the draft into an ordinary Session with these settings. Resolves to
   * its id, or to null when there is no usable draft (one for another
   * Workspace, or with another tool mode, is closed) and the caller should
   * create the Session itself.
   */
  take(path: string, settings: NewSessionSettings): Promise<string | null>
}

export function useDraftSession(path: string | null, tags: SessionTag[] = NO_TAGS): DraftSession {
  const connection = useDaemonConnection()
  const connected = useConnectionState().status === 'connected'
  const queryClient = useQueryClient()
  // Once taken, the draft must not be reopened while the page is on its way out.
  const [taken, setTaken] = useState(false)
  const taking = useRef(false)

  const query = useQuery({
    queryKey: ['draft-session', path],
    enabled: connected && path !== null && !taken,
    // draftFor is the source of truth and answers repeat calls from memory, so
    // every mount or reconnect may ask again; nothing is kept for other paths.
    staleTime: 0,
    gcTime: 0,
    queryFn: () => draftFor(connection, path!, tags),
  })
  const sessionId = taken ? null : (query.data?.sessionId ?? null)
  const toolMode = taken ? null : (query.data?.toolMode ?? null)

  const take = async (target: string, settings: NewSessionSettings): Promise<string | null> => {
    if (taking.current) return null
    const draft = drafts.get(connection)
    if (!draft) return null
    const wanted = settings.toolExecutionMode
    if (
      draft.path !== target ||
      !draft.settled ||
      draft.settled.sessionId !== sessionId ||
      // The Daemon cannot change a Session's tool mode once it exists.
      (wanted && wanted !== draft.settled.toolMode)
    ) {
      // The caller creates the Session itself; this draft would linger unseen.
      // In the same folder the caller is about to use it, so that stays.
      discard(connection, draft, draft.path === target)
      return null
    }
    taking.current = true
    drafts.delete(connection)
    setTaken(true)
    const id = draft.settled.sessionId
    try {
      await connection.controller.updateSessionSettings(id, {
        tags: draft.tags,
        ...(settings.modelId ? { modelId: settings.modelId } : {}),
        ...(settings.reasoningEffort ? { reasoningEffort: settings.reasoningEffort as never } : {}),
        ...(settings.autonomyLevel ? { autonomyLevel: settings.autonomyLevel as never } : {}),
      })
    } catch {
      discard(connection, draft, true)
      taking.current = false
      setTaken(false)
      return null
    }
    claimScratchFolder(connection, target)
    await queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
    return id
  }

  return { sessionId, toolMode, isTaking: taken, take }
}
