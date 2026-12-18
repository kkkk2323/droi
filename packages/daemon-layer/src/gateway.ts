// Contract between the Gateway (Desktop Shell) and the Client. Both sides import
// this file so the WebSocket path, the query parameter and the /meta shape
// cannot drift apart.

/**
 * WebSocket path the Client connects to; frames are forwarded to the Daemon.
 * A plain GET on the same path answers 204 or 401 so a Client can tell a bad
 * Pairing Token apart from an unreachable Daemon, which browsers hide behind
 * one opaque WebSocket error.
 */
export const GATEWAY_DAEMON_PATH = '/daemon'

/** Query parameter carrying the Pairing Token on the WebSocket upgrade. */
export const GATEWAY_TOKEN_QUERY = 'token'

/**
 * An endpoint of the Gateway at gatewayHttpUrl: an origin, or a Relay's address with its path
 * (https://relay.example.com/c/<Relay Id>, ADR 0034), which the endpoint's path goes after.
 */
export function gatewayEndpoint(gatewayHttpUrl: string, path: string): URL {
  const url = new URL(gatewayHttpUrl)
  url.pathname = url.pathname.replace(/\/+$/, '') + path
  url.search = ''
  url.hash = ''
  return url
}

/** Read-only endpoint describing the Desktop Shell. Never contains secrets. */
export const GATEWAY_META_PATH = '/meta'

export interface GatewayMeta {
  app: 'Droi'
  version: string
  remoteAccess: boolean
  /** The computer's display name, as the user named it in the system settings. */
  name: string
  /** Stable id of the computer; survives restarts, Pairing Token resets and address changes. */
  computerId: string
  /**
   * Where a phone reaches the computer through its Relay (ADR 0034), "" without one. Absent
   * from a Droi older than the Relay.
   */
  relay?: string
}

/**
 * Value the Client puts in `daemon.authenticate.params.apiKey`. The Gateway
 * replaces it with the real Factory API key, so its content never matters; a
 * fixed marker keeps the frame recognisable in logs and tests.
 */
export const GATEWAY_API_KEY_PLACEHOLDER = 'droi-gateway'

/**
 * Scratch Workspaces (ADR 0008): the Gateway answers these itself, POST with
 * the token in the query. Creating answers 201 with a ScratchWorkspaceCreated;
 * trash and restore take the folder in the `path` query parameter and answer
 * 204. No body and no custom header, so a browser sends them without a preflight.
 */
export const GATEWAY_SCRATCH_PATH = '/scratch-workspaces'
export const GATEWAY_SCRATCH_TRASH_PATH = '/scratch-workspaces/trash'
export const GATEWAY_SCRATCH_RESTORE_PATH = '/scratch-workspaces/restore'
export const GATEWAY_SCRATCH_PATH_QUERY = 'path'

export interface ScratchWorkspaceCreated {
  path: string
}

export function gatewayScratchUrl(
  gatewayHttpUrl: string,
  pairingToken: string,
  endpoint: string,
  path?: string,
): string {
  const url = gatewayEndpoint(gatewayHttpUrl, endpoint)
  url.searchParams.set(GATEWAY_TOKEN_QUERY, pairingToken)
  if (path !== undefined) url.searchParams.set(GATEWAY_SCRATCH_PATH_QUERY, path)
  return url.toString()
}

export const GATEWAY_SESSION_ID_QUERY = 'sessionId'

/**
 * How the computer's window lists its Sessions, so that a phone lists them the
 * same way: GET answers a SessionListOrder, or 404 from a Gateway with no
 * window. POST on the pin path, with kind, key and pinned, pins or unpins on
 * the computer and answers 204.
 */
export const GATEWAY_SESSION_LIST_PATH = '/session-list'
export const GATEWAY_SESSION_PIN_PATH = '/session-list/pin'

export interface SessionListOrder {
  pinnedSessions: string[]
  pinnedWorkspaces: string[]
  /** The Workspace groups' keys in the order the window last showed them. */
  workspaceOrder: string[]
  /** 'recent' or 'created'; '' is 'recent'. */
  sessionSort: string
  /** 'time', or '' for the Workspaces. */
  sessionView: string
}

export type PinKind = 'session' | 'workspace'

export function gatewaySessionListUrl(
  gatewayHttpUrl: string,
  pairingToken: string,
  pin?: { kind: PinKind; key: string; pinned: boolean },
): string {
  const url = gatewayEndpoint(
    gatewayHttpUrl,
    pin ? GATEWAY_SESSION_PIN_PATH : GATEWAY_SESSION_LIST_PATH,
  )
  url.searchParams.set(GATEWAY_TOKEN_QUERY, pairingToken)
  if (pin) {
    url.searchParams.set('kind', pin.kind)
    url.searchParams.set('key', pin.key)
    url.searchParams.set('pinned', String(pin.pinned))
  }
  return url.toString()
}

/**
 * The Session Times (ADR 0032): when the user last sent each Session a message, when its last
 * turn ended and when a Client last showed it, in Unix ms. GET answers a SessionTimesSnapshot:
 * every Session's (`full`), or with `after` those changed after that revision, once one
 * changes or the Gateway's long poll (25 s) has passed. POST on the viewed path, with the
 * Session id, notes a Client showing the Session and answers 204. A Gateway that keeps none
 * answers 404.
 */
export const GATEWAY_SESSION_TIMES_PATH = '/session-times'
export const GATEWAY_SESSION_VIEWED_PATH = '/session-times/viewed'
export const GATEWAY_AFTER_QUERY = 'after'

export interface SessionTimes {
  sentAt?: number
  endedAt?: number
  viewedAt?: number
}

export interface SessionTimesSnapshot {
  rev: number
  full?: boolean
  sessions: Record<string, SessionTimes>
}

export function gatewaySessionTimesUrl(
  gatewayHttpUrl: string,
  pairingToken: string,
  after: number,
): string {
  const url = gatewayEndpoint(gatewayHttpUrl, GATEWAY_SESSION_TIMES_PATH)
  url.searchParams.set(GATEWAY_TOKEN_QUERY, pairingToken)
  if (after) url.searchParams.set(GATEWAY_AFTER_QUERY, String(after))
  return url.toString()
}

export function gatewaySessionViewedUrl(
  gatewayHttpUrl: string,
  pairingToken: string,
  sessionId: string,
): string {
  const url = gatewayEndpoint(gatewayHttpUrl, GATEWAY_SESSION_VIEWED_PATH)
  url.searchParams.set(GATEWAY_TOKEN_QUERY, pairingToken)
  url.searchParams.set(GATEWAY_SESSION_ID_QUERY, sessionId)
  return url.toString()
}

export function gatewayDaemonUrl(gatewayHttpUrl: string, pairingToken: string): string {
  const url = gatewayEndpoint(gatewayHttpUrl, GATEWAY_DAEMON_PATH)
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  url.searchParams.set(GATEWAY_TOKEN_QUERY, pairingToken)
  return url.toString()
}

export function gatewayPairingCheckUrl(gatewayHttpUrl: string, pairingToken: string): string {
  const url = gatewayEndpoint(gatewayHttpUrl, GATEWAY_DAEMON_PATH)
  url.searchParams.set(GATEWAY_TOKEN_QUERY, pairingToken)
  return url.toString()
}

export const GATEWAY_WORKSTREAMS_PATH = '/workstreams'
export const GATEWAY_WORKSTREAM_CREATE_PATH = '/workstreams/create'
export const GATEWAY_WORKSTREAM_ARCHIVE_PATH = '/workstreams/archive'
export const GATEWAY_WORKSTREAM_AGENT_INTERRUPT_PATH = '/workstreams/agent/interrupt'
export const GATEWAY_WORKSTREAM_AGENT_RENAME_PATH = '/workstreams/agent/rename'
export const GATEWAY_WORKSTREAM_AGENT_ARCHIVE_PATH = '/workstreams/agent/archive'
export const GATEWAY_WORKSTREAM_TASKS_PATH = '/workstreams/tasks'
export const GATEWAY_WORKSTREAM_TASK_PATH = '/workstreams/task'
export const GATEWAY_WORKSTREAM_EXPERIMENTS_PATH = '/workstreams/experiments'
export const GATEWAY_WORKSTREAM_LEDGERS_PATH = '/workstreams/ledgers'
export const GATEWAY_WORKSTREAM_FILES_PATH = '/workstreams/files'
export const GATEWAY_WORKSTREAM_FILE_PATH = '/workstreams/file'

export const GATEWAY_WORKSTREAM_ID_QUERY = 'id'
export const GATEWAY_WORKSTREAM_STATUS_QUERY = 'status'
export const GATEWAY_WORKSTREAM_PREFIX_QUERY = 'prefix'
export const GATEWAY_WORKSTREAM_PATH_QUERY = 'path'
export const GATEWAY_WORKSTREAM_TASK_QUERY = 'task'

export interface GatewayWorkstreamReport {
  kind: string
  text: string
  at: string
}

export interface GatewayWorkstreamAgent {
  sessionId: string
  title: string
  worktreePath?: string
  branch?: string
  baseBranch?: string
  createdAt: string
  archivedAt?: string
  awaiting: boolean
  lastReport?: GatewayWorkstreamReport
  lastActivityAt?: string
}

export interface GatewayWorkstream {
  id: string
  title: string
  workspace: string
  symbol?: string
  sharedFolder: string
  orchestratorId: string
  agentModel: string
  agentReasoningEffort: string
  createdAt: string
  archivedAt?: string
  agents: GatewayWorkstreamAgent[]
}

/** The `starter` of an autoresearch run (ADR 0043). */
export const WORKSTREAM_STARTER_RESEARCH = 'research'

export interface CreateWorkstreamRequest {
  title: string
  workspace: string
  goal?: string
  /** How the Workstream sets out; a Host that does not have the starter refuses the request. */
  starter?: string
  symbol?: string
  model?: string
  reasoningEffort?: string
  agentModel?: string
  agentReasoningEffort?: string
}

export interface WorkstreamCreated {
  workstreamId: string
  orchestratorId: string
  /** The starter it set out with; absent from a Host older than starters, which leaves one out. */
  starter?: string
}

export interface WorkstreamArchived {
  keptWorktrees: string[]
}

export interface WorkstreamAgentArchived {
  removed: boolean
  keptWorktree?: string
  reason?: string
}

/** `type` is `session_id`, `pr_url`, `document`, `url` or `experiment`. */
export interface WorkstreamTaskLink {
  type: string
  value: string
  label?: string
}

export interface WorkstreamTask {
  id: string
  title: string
  notes?: string
  status: string
  stage?: string
  fields?: Record<string, unknown>
  links?: WorkstreamTaskLink[]
  version: number
  createdAt: string
  updatedAt: string
}

export interface UpdateWorkstreamTaskRequest {
  workstreamId: string
  taskId: string
  version: number
  title?: string
  notes?: string
  status?: string
  stage?: string
}

/** One measure of an Experiment; `name` is its key in the Experiment's file. */
export interface WorkstreamExperimentMetric {
  name: string
  label: string
  /** `usd` and `percent` read as money and percent; any other shows after the value. */
  unit?: string
  /** `min` or `max`, which way the metric improves; any other value cannot be judged. */
  direction?: string
  baseline?: number
  value?: number
  /** The change against the baseline: percentage points for `percent`, percent change otherwise. */
  delta?: number
  /** How far the value moves between repeats, in the metric's unit. */
  noise?: number
  goal?: number
  /** A bound every ranked result must hold: at most for `min`, at least for `max`. */
  limit?: number
  decimals?: number
  /** Key metrics are the ones a list shows as columns. */
  key?: boolean
}

/**
 * One attempt of an autoresearch run (ADR 0043), read from the file `path` in the
 * Workstream's Shared Folder. `status` is `queued`, `running`, `kept`, `discarded` or
 * `baseline`, or a value a newer skill writes.
 */
export interface WorkstreamExperiment {
  id: string
  path: string
  title: string
  status: string
  hypothesis?: string
  change?: string
  metrics: WorkstreamExperimentMetric[]
  costUsd?: number
  /** Its place among the results that hold every limit. */
  rank?: number
  notes?: string
  links?: WorkstreamTaskLink[]
  createdAt?: string
  modifiedAtMs?: number
}

/** The Experiments a task links, and the linked files that are not one, each with why. */
export interface WorkstreamExperiments {
  experiments: WorkstreamExperiment[]
  unreadable: { path: string; reason: string }[]
}

export interface WorkstreamLedgerDocument {
  path: string
  label?: string
}

export interface WorkstreamLedgerAgent {
  sessionId: string
  assignment?: string
}

export interface WorkstreamLedgerEffort {
  id: string
  title: string
  description?: string
  agents: WorkstreamLedgerAgent[]
  taskIds?: string[]
}

export interface WorkstreamLedgerHistory {
  id: string
  title: string
  description?: string
  recordedAt?: string
  kind?: string
  taskIds?: string[]
}

export interface WorkstreamLedger {
  id: string
  path: string
  title?: string
  about?: string
  promised?: boolean
  state?: string
  progressEstimate?: number
  taskIds?: string[]
  documents: WorkstreamLedgerDocument[]
  skippedDocuments?: number
  status?: string
  summary?: string
  remainingWork?: string
  efforts: WorkstreamLedgerEffort[]
  history: WorkstreamLedgerHistory[]
  modifiedAtMs?: number
}

export interface WorkstreamLedgers {
  ledgers: WorkstreamLedger[]
  unreadable: { path: string; reason: string }[]
}

export interface SharedFileEntry {
  path: string
  isDir: boolean
  size?: number
  modifiedAtMs?: number
}

export interface SharedFileContent {
  path: string
  content: string
  encoding: string
  size: number
  fingerprint: string
  modifiedAtMs: number
}

export function gatewayWorkstreamUrl(
  gatewayHttpUrl: string,
  pairingToken: string,
  endpoint: string,
  params?: {
    id?: string
    statuses?: readonly string[]
    prefix?: string
    path?: string
    task?: string
  },
): string {
  const url = gatewayEndpoint(gatewayHttpUrl, endpoint)
  url.searchParams.set(GATEWAY_TOKEN_QUERY, pairingToken)
  if (params?.id) url.searchParams.set(GATEWAY_WORKSTREAM_ID_QUERY, params.id)
  if (params?.statuses && params.statuses.length > 0) {
    url.searchParams.set(GATEWAY_WORKSTREAM_STATUS_QUERY, params.statuses.join(','))
  }
  if (params?.prefix) url.searchParams.set(GATEWAY_WORKSTREAM_PREFIX_QUERY, params.prefix)
  if (params?.path) url.searchParams.set(GATEWAY_WORKSTREAM_PATH_QUERY, params.path)
  if (params?.task) url.searchParams.set(GATEWAY_WORKSTREAM_TASK_QUERY, params.task)
  return url.toString()
}
