import {
  GATEWAY_WORKSTREAMS_PATH,
  GATEWAY_WORKSTREAM_AGENT_ARCHIVE_PATH,
  GATEWAY_WORKSTREAM_AGENT_INTERRUPT_PATH,
  GATEWAY_WORKSTREAM_AGENT_RENAME_PATH,
  GATEWAY_WORKSTREAM_ARCHIVE_PATH,
  GATEWAY_WORKSTREAM_CREATE_PATH,
  GATEWAY_WORKSTREAM_EXPERIMENTS_PATH,
  GATEWAY_WORKSTREAM_LEDGERS_PATH,
  GATEWAY_WORKSTREAM_FILES_PATH,
  GATEWAY_WORKSTREAM_FILE_PATH,
  GATEWAY_WORKSTREAM_TASKS_PATH,
  GATEWAY_WORKSTREAM_TASK_PATH,
  gatewayWorkstreamUrl,
  type CreateWorkstreamRequest,
  type GatewayWorkstream,
  type SharedFileContent,
  type SharedFileEntry,
  type WorkstreamAgentArchived,
  type WorkstreamArchived,
  type WorkstreamCreated,
  type UpdateWorkstreamTaskRequest,
  type WorkstreamExperiments,
  type WorkstreamLedgers,
  type WorkstreamTask,
} from './gateway'

export class WorkstreamGatewayError extends Error {
  readonly status: number
  readonly unsupported: boolean
  readonly conflict: boolean
  readonly elsewhere: boolean
  readonly code?: string

  constructor(
    status: number,
    message: string,
    opts?: {
      code?: string
    },
  ) {
    super(message)
    this.name = 'WorkstreamGatewayError'
    this.status = status
    this.unsupported = status === 404
    this.conflict = status === 409
    this.elsewhere = status === 503
    if (opts?.code) this.code = opts.code
  }
}

export interface WorkstreamsGatewayClient {
  list(): Promise<GatewayWorkstream[]>
  create(req: CreateWorkstreamRequest): Promise<WorkstreamCreated>
  archive(id: string): Promise<WorkstreamArchived>
  interruptAgent(workstreamId: string, agentId: string): Promise<void>
  renameAgent(workstreamId: string, agentId: string, title: string): Promise<void>
  archiveAgent(
    workstreamId: string,
    agentId: string,
    force?: boolean,
  ): Promise<WorkstreamAgentArchived>
  listTasks(workstreamId: string, statuses?: readonly string[]): Promise<WorkstreamTask[]>
  /** Updates a task's title, notes, status or stage; rejects with conflict on stale version. */
  updateTask(req: UpdateWorkstreamTaskRequest): Promise<WorkstreamTask>
  /** The Experiments the task links; an older Host rejects with `unsupported`. */
  listExperiments(workstreamId: string, taskId: string): Promise<WorkstreamExperiments>
  /** Reads a Workstream's progress ledgers; an older Host rejects with `unsupported`. */
  listLedgers(workstreamId: string): Promise<WorkstreamLedgers>
  listFiles(workstreamId: string, prefix?: string): Promise<SharedFileEntry[]>
  readFile(workstreamId: string, path: string): Promise<SharedFileContent>
}

export function createWorkstreamsGatewayClient(
  config: { gatewayUrl: string; pairingToken: string | null },
  fetchImpl: typeof fetch,
): WorkstreamsGatewayClient {
  const token = () => config.pairingToken ?? ''

  const request = async (
    endpoint: string,
    init: RequestInit,
    params?: Parameters<typeof gatewayWorkstreamUrl>[3],
  ): Promise<Response> => {
    const response = await fetchImpl(
      gatewayWorkstreamUrl(config.gatewayUrl, token(), endpoint, params),
      {
        ...init,
        cache: 'no-store',
      },
    )
    if (response.ok) return response
    const parsed = await response
      .json()
      .then((body: { error?: unknown; code?: unknown; reason?: unknown }) => ({
        error: typeof body.error === 'string' ? body.error : null,
        reason: typeof body.reason === 'string' ? body.reason : null,
        code: typeof body.code === 'string' ? body.code : undefined,
      }))
      .catch(() => ({ error: null, reason: null, code: undefined }))
    const fallback =
      response.status === 404
        ? 'Not supported by this host.'
        : response.status === 503
          ? 'Workstreams are running in another Droi window on this computer.'
          : `Request failed (HTTP ${response.status}).`
    const message = parsed.reason ?? parsed.error ?? fallback
    throw new WorkstreamGatewayError(response.status, message, {
      ...(parsed.code ? { code: parsed.code } : {}),
    })
  }

  const postJson = async (endpoint: string, body: unknown): Promise<Response> =>
    request(endpoint, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    })

  return {
    async list() {
      const res = await request(GATEWAY_WORKSTREAMS_PATH, { method: 'GET' })
      return (await res.json()) as GatewayWorkstream[]
    },
    async create(req) {
      const res = await postJson(GATEWAY_WORKSTREAM_CREATE_PATH, req)
      return (await res.json()) as WorkstreamCreated
    },
    async archive(id) {
      const res = await request(GATEWAY_WORKSTREAM_ARCHIVE_PATH, { method: 'POST' }, { id })
      return (await res.json()) as WorkstreamArchived
    },
    async interruptAgent(workstreamId, agentId) {
      await postJson(GATEWAY_WORKSTREAM_AGENT_INTERRUPT_PATH, { workstreamId, agentId })
    },
    async renameAgent(workstreamId, agentId, title) {
      await postJson(GATEWAY_WORKSTREAM_AGENT_RENAME_PATH, { workstreamId, agentId, title })
    },
    async archiveAgent(workstreamId, agentId, force = false) {
      const res = await postJson(GATEWAY_WORKSTREAM_AGENT_ARCHIVE_PATH, {
        workstreamId,
        agentId,
        force,
      })
      return (await res.json()) as WorkstreamAgentArchived
    },
    async listTasks(workstreamId, statuses) {
      const res = await request(
        GATEWAY_WORKSTREAM_TASKS_PATH,
        { method: 'GET' },
        { id: workstreamId, ...(statuses ? { statuses } : {}) },
      )
      return (await res.json()) as WorkstreamTask[]
    },
    async updateTask(req) {
      const res = await postJson(GATEWAY_WORKSTREAM_TASK_PATH, req)
      return (await res.json()) as WorkstreamTask
    },
    async listExperiments(workstreamId, taskId) {
      const res = await request(
        GATEWAY_WORKSTREAM_EXPERIMENTS_PATH,
        { method: 'GET' },
        { id: workstreamId, task: taskId },
      )
      return (await res.json()) as WorkstreamExperiments
    },
    async listLedgers(workstreamId) {
      const res = await request(
        GATEWAY_WORKSTREAM_LEDGERS_PATH,
        { method: 'GET' },
        { id: workstreamId },
      )
      return (await res.json()) as WorkstreamLedgers
    },
    async listFiles(workstreamId, prefix) {
      const res = await request(
        GATEWAY_WORKSTREAM_FILES_PATH,
        { method: 'GET' },
        { id: workstreamId, ...(prefix ? { prefix } : {}) },
      )
      return (await res.json()) as SharedFileEntry[]
    },
    async readFile(workstreamId, path) {
      const res = await request(
        GATEWAY_WORKSTREAM_FILE_PATH,
        { method: 'GET' },
        { id: workstreamId, path },
      )
      return (await res.json()) as SharedFileContent
    },
  }
}
