// A Workstream's ways around (ADR 0036): an orchestrator's header lists its
// agents, tasks, and shared folder files in a sheet, and an agent's title
// leads back to its orchestrator.
import { useDaemonConnection } from '@droi/daemon-layer/connection-context'
import type {
  SharedFileContent,
  SharedFileEntry,
  WorkstreamExperiment,
  WorkstreamExperiments,
  WorkstreamLedgers,
  WorkstreamTask,
} from '@droi/daemon-layer/gateway'
import type { SessionSummary } from '@droi/daemon-layer/sessions'
import type { SessionRef } from '@droi/daemon-layer/subagents'
import { useSessionActivity } from '@droi/daemon-layer/use-session-activity'
import {
  breaksLimit,
  experimentLinksCount,
  experimentStatusTitle,
  keyMetrics,
  metricDelta,
  metricStanding,
  metricValue,
  sortedExperiments,
} from '@droi/daemon-layer/workstream-experiments'
import { agentCount, groupAgents, type AgentStatus } from '@droi/daemon-layer/workstreams'
import { WorkstreamGatewayError } from '@droi/daemon-layer/workstreams-client'
import {
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  CircleDashed,
  FileText,
  FlaskConical,
  Network,
  TriangleAlert,
} from 'lucide-react-native'
import { useState } from 'react'
import { Linking, Pressable, ScrollView, StyleSheet, View } from 'react-native'
import { Spinner } from '../ui/activity'
import { Button, Text } from '../ui/primitives'
import { Sheet } from '../ui/sheet'
import { radius, space } from '../ui/theme'
import { useColors } from '../ui/use-colors'
import { useConnectedComputer } from './connected-computer'

type SheetTab = 'agents' | 'tasks' | 'ledger' | 'files'

interface TaskExperimentsState {
  loading: boolean
  loaded: boolean
  unavailable: boolean
  error: string | null
  data: WorkstreamExperiments | null
}

const OLDER_HOST_EXPERIMENTS_MSG =
  'The computer this workstream runs on has an older Droi that cannot read experiments. Update Droi there to see them.'

function isTaskExperimentsAutoOpen(task: WorkstreamTask): boolean {
  return task.status === 'in_progress' || task.status === 'in_review'
}

const GROUPS: ReadonlyArray<{ status: AgentStatus; label: string }> = [
  { status: 'waiting', label: 'Waiting on you' },
  { status: 'working', label: 'Working' },
  { status: 'idle', label: 'Idle' },
]

const TASK_GROUPS: ReadonlyArray<{ status: string; label: string }> = [
  { status: 'in_progress', label: 'In progress' },
  { status: 'in_review', label: 'In review' },
  { status: 'todo', label: 'Todo' },
  { status: 'done', label: 'Done' },
  { status: 'canceled', label: 'Canceled' },
]

function errorText(err: unknown): string {
  if (err instanceof WorkstreamGatewayError) {
    return err.unsupported ? 'Not supported by this host.' : err.message
  }
  return err instanceof Error ? err.message : 'Request failed.'
}

/** The orchestrator's header button: how many agents, how many wait on the user, and the sheet. */
export function AgentsButton({
  workstreamId,
  agents,
}: {
  workstreamId?: string | null
  agents: readonly SessionSummary[]
}) {
  const colors = useColors()
  const connected = useConnectedComputer()
  const connection = useDaemonConnection()
  const activity = useSessionActivity()
  const [open, setOpen] = useState(false)
  const [tab, setTab] = useState<SheetTab>('agents')

  // Agent management & workstream archive controls (outside role="group").
  const [manageMode, setManageMode] = useState(false)
  const [selectedAgent, setSelectedAgent] = useState<SessionSummary | null>(null)
  const [selectedStatus, setSelectedStatus] = useState<AgentStatus>('idle')
  const [actionBusy, setActionBusy] = useState(false)
  const [actionErr, setActionErr] = useState<string | null>(null)
  const [forceArchiveAgent, setForceArchiveAgent] = useState<string | null>(null)
  const [confirmArchiveWs, setConfirmArchiveWs] = useState(false)

  // Tasks, experiments & shared files state.
  const [tasks, setTasks] = useState<WorkstreamTask[]>([])
  const [tasksLoading, setTasksLoading] = useState(false)
  const [tasksErr, setTasksErr] = useState<string | null>(null)
  const [experimentsByTask, setExperimentsByTask] = useState<Record<string, TaskExperimentsState>>(
    {},
  )
  const [experimentsOpen, setExperimentsOpen] = useState<Record<string, boolean>>({})

  const [taskStatusBusy, setTaskStatusBusy] = useState<string | null>(null)
  const [taskStatusErr, setTaskStatusErr] = useState<string | null>(null)
  const [editingTaskId, setEditingTaskId] = useState<string | null>(null)

  const changeTaskStatus = async (task: WorkstreamTask, nextStatus: string) => {
    if (!workstreamId || taskStatusBusy || nextStatus === task.status) return
    setTaskStatusBusy(task.id)
    setTaskStatusErr(null)
    try {
      const updated = await connection.workstreams.updateTask({
        workstreamId,
        taskId: task.id,
        version: task.version,
        status: nextStatus,
      })
      setTasks((prev) => prev.map((t) => (t.id === updated.id ? updated : t)))
      setEditingTaskId(null)
    } catch (err) {
      if (err instanceof WorkstreamGatewayError && err.conflict) {
        setTaskStatusErr('This task changed elsewhere. Reloaded the latest version.')
        loadTasks()
      } else {
        setTaskStatusErr(errorText(err))
      }
    } finally {
      setTaskStatusBusy(null)
    }
  }

  const [ledgers, setLedgers] = useState<WorkstreamLedgers | null>(null)
  const [ledgersLoading, setLedgersLoading] = useState(false)
  const [ledgersErr, setLedgersErr] = useState<string | null>(null)

  const loadLedgers = () => {
    if (!workstreamId) return
    setLedgersLoading(true)
    setLedgersErr(null)
    void connection.workstreams
      .listLedgers(workstreamId)
      .then((res) => setLedgers(res))
      .catch((err: unknown) => setLedgersErr(errorText(err)))
      .finally(() => setLedgersLoading(false))
  }

  const [files, setFiles] = useState<SharedFileEntry[]>([])
  const [filesLoading, setFilesLoading] = useState(false)
  const [filesErr, setFilesErr] = useState<string | null>(null)
  const [filePreview, setFilePreview] = useState<SharedFileContent | null>(null)
  const [previewReturnTab, setPreviewReturnTab] = useState<'tasks' | 'files'>('files')
  const [previewLoading, setPreviewLoading] = useState(false)

  const loadExperiments = (taskId: string) => {
    if (!workstreamId) return
    setExperimentsByTask((prev) => ({
      ...prev,
      [taskId]: {
        loading: true,
        loaded: prev[taskId]?.loaded ?? false,
        unavailable: false,
        error: null,
        data: prev[taskId]?.data ?? null,
      },
    }))
    void connection.workstreams
      .listExperiments(workstreamId, taskId)
      .then((data) => {
        setExperimentsByTask((prev) => ({
          ...prev,
          [taskId]: { loading: false, loaded: true, unavailable: false, error: null, data },
        }))
      })
      .catch((err: unknown) => {
        const unavailable = err instanceof WorkstreamGatewayError && err.unsupported
        setExperimentsByTask((prev) => ({
          ...prev,
          [taskId]: {
            loading: false,
            loaded: true,
            unavailable,
            error: unavailable ? null : errorText(err),
            data: null,
          },
        }))
      })
  }

  const loadTasks = () => {
    if (!workstreamId) return
    setTasksLoading(true)
    setTasksErr(null)
    void connection.workstreams
      .listTasks(workstreamId)
      .then((res) => {
        setTasks(res)
        for (const task of res) {
          if (experimentLinksCount(task) > 0 && isTaskExperimentsAutoOpen(task)) {
            loadExperiments(task.id)
          }
        }
      })
      .catch((err: unknown) => setTasksErr(errorText(err)))
      .finally(() => setTasksLoading(false))
  }

  const loadFiles = () => {
    if (!workstreamId) return
    setFilesLoading(true)
    setFilesErr(null)
    void connection.workstreams
      .listFiles(workstreamId)
      .then((res) => setFiles(res.filter((e) => !e.isDir)))
      .catch((err: unknown) => setFilesErr(errorText(err)))
      .finally(() => setFilesLoading(false))
  }

  const resetOnClose = () => {
    setOpen(false)
    setManageMode(false)
    setSelectedAgent(null)
    setForceArchiveAgent(null)
    setConfirmArchiveWs(false)
    setActionErr(null)
    setTaskStatusErr(null)
    setEditingTaskId(null)
    setFilePreview(null)
  }

  const groups = groupAgents(agents, activity)
  const waiting = groups.waiting.length
  const label = `${agentCount(agents.length)}${waiting > 0 ? `, ${waiting} waiting on you` : ''}`
  const sheetTitle =
    tab === 'agents' ? 'Agents' : tab === 'tasks' ? 'Tasks' : tab === 'ledger' ? 'Ledger' : 'Files'

  const runInterrupt = async (agentId: string) => {
    if (!workstreamId || actionBusy) return
    setActionBusy(true)
    setActionErr(null)
    try {
      await connection.workstreams.interruptAgent(workstreamId, agentId)
      setSelectedAgent(null)
    } catch (err) {
      setActionErr(errorText(err))
    } finally {
      setActionBusy(false)
    }
  }

  const runArchiveAgent = async (agentId: string, force: boolean) => {
    if (!workstreamId || actionBusy) return
    setActionBusy(true)
    setActionErr(null)
    try {
      await connection.workstreams.archiveAgent(workstreamId, agentId, force)
      setSelectedAgent(null)
      setForceArchiveAgent(null)
    } catch (err) {
      if (!force && err instanceof WorkstreamGatewayError && err.conflict) {
        setForceArchiveAgent(err.message)
      } else {
        setActionErr(errorText(err))
      }
    } finally {
      setActionBusy(false)
    }
  }

  const runArchiveWorkstream = async () => {
    if (!workstreamId || actionBusy) return
    setActionBusy(true)
    setActionErr(null)
    try {
      await connection.workstreams.archive(workstreamId)
      resetOnClose()
    } catch (err) {
      setActionErr(errorText(err))
      setConfirmArchiveWs(false)
    } finally {
      setActionBusy(false)
    }
  }

  const openPreview = async (path: string, returnTab: 'tasks' | 'files' = 'files') => {
    if (!workstreamId || previewLoading) return
    setPreviewLoading(true)
    setPreviewReturnTab(returnTab)
    setFilesErr(null)
    try {
      const content = await connection.workstreams.readFile(workstreamId, path)
      setFilePreview(content)
      if (returnTab === 'tasks') setTab('files')
    } catch (err) {
      setFilesErr(errorText(err))
    } finally {
      setPreviewLoading(false)
    }
  }

  const resolveAgentId = (owner: string): string | null => {
    const match = agents.find((a) => a.sessionId === owner || a.title === owner)
    return match ? match.sessionId : null
  }

  return (
    <>
      <Pressable
        role="button"
        aria-label={label}
        aria-haspopup="dialog"
        onPress={() => {
          setTab('agents')
          setOpen(true)
        }}
        style={({ pressed }) => [
          styles.button,
          pressed ? { backgroundColor: colors.accent } : null,
        ]}
      >
        <Network size={14} color={colors.mutedForeground} strokeWidth={1.75} />
        <Text tone="muted" size="xs">
          {agents.length}
        </Text>
        {waiting > 0 ? (
          <>
            <CircleAlert
              size={14}
              color={colors.attention}
              strokeWidth={2}
              style={styles.waiting}
            />
            <Text size="xs" style={{ color: colors.attention }}>
              {waiting}
            </Text>
          </>
        ) : null}
      </Pressable>
      <Sheet visible={open} title={sheetTitle} onClose={resetOnClose}>
        {workstreamId ? (
          <View role="tablist" aria-label="Workstream panel" style={styles.tabs}>
            {(['agents', 'tasks', 'ledger', 'files'] as const).map((t) => {
              const active = tab === t
              const tabLabel =
                t === 'agents'
                  ? 'Agents'
                  : t === 'tasks'
                    ? 'Tasks'
                    : t === 'ledger'
                      ? 'Ledger'
                      : 'Files'
              return (
                <Pressable
                  key={t}
                  role="tab"
                  aria-selected={active}
                  onPress={() => {
                    setTab(t)
                    setFilePreview(null)
                    if (t === 'tasks') loadTasks()
                    else if (t === 'ledger') loadLedgers()
                    else if (t === 'files') loadFiles()
                  }}
                  style={[styles.tabButton, active ? { backgroundColor: colors.accent } : null]}
                >
                  <Text size="xs" weight={active ? 'semibold' : 'regular'}>
                    {tabLabel}
                  </Text>
                </Pressable>
              )
            })}
          </View>
        ) : null}

        {tab === 'agents' ? (
          <>
            <ScrollView style={styles.list}>
              {agents.length === 0 ? (
                <Text tone="muted" size="sm" style={styles.empty}>
                  No agents yet. The orchestrator starts them as it splits the work.
                </Text>
              ) : (
                GROUPS.map(({ status, label: groupLabel }) =>
                  groups[status].length > 0 ? (
                    <View key={status} role="group" aria-label={groupLabel} style={styles.group}>
                      <Text
                        role="heading"
                        size="xs"
                        weight="medium"
                        tone="muted"
                        style={styles.groupTitle}
                      >
                        {groupLabel}
                      </Text>
                      {groups[status].map((agent) => (
                        <AgentRow
                          key={agent.sessionId}
                          agent={agent}
                          status={status}
                          onPress={() => {
                            if (manageMode) {
                              setSelectedAgent(agent)
                              setSelectedStatus(status)
                              setForceArchiveAgent(null)
                              setActionErr(null)
                            } else {
                              resetOnClose()
                              connected?.open(agent.sessionId)
                            }
                          }}
                          onLongPress={() => {
                            setManageMode(true)
                            setSelectedAgent(agent)
                            setSelectedStatus(status)
                            setForceArchiveAgent(null)
                            setActionErr(null)
                          }}
                        />
                      ))}
                    </View>
                  ) : null,
                )
              )}
            </ScrollView>

            {selectedAgent ? (
              <View style={[styles.managePanel, { borderTopColor: colors.border }]}>
                <Text size="xs" weight="medium" numberOfLines={1}>
                  Manage: {selectedAgent.title}
                </Text>
                {actionErr ? (
                  <Text role="alert" size="xs" style={{ color: colors.destructiveForeground }}>
                    {actionErr}
                  </Text>
                ) : null}
                {forceArchiveAgent ? (
                  <View style={styles.actionRow}>
                    <Text size="xs" tone="muted" style={styles.shrink}>
                      {forceArchiveAgent}
                    </Text>
                    <Button
                      label="Force archive"
                      variant="primary"
                      disabled={actionBusy}
                      onPress={() => void runArchiveAgent(selectedAgent.sessionId, true)}
                    />
                  </View>
                ) : (
                  <View style={styles.actionRow}>
                    {selectedStatus === 'working' ? (
                      <Button
                        label="Interrupt"
                        variant="secondary"
                        disabled={actionBusy}
                        onPress={() => void runInterrupt(selectedAgent.sessionId)}
                      />
                    ) : null}
                    <Button
                      label="Archive"
                      variant="secondary"
                      disabled={actionBusy}
                      onPress={() => void runArchiveAgent(selectedAgent.sessionId, false)}
                    />
                    <Button
                      label="Cancel"
                      variant="ghost"
                      onPress={() => {
                        setSelectedAgent(null)
                        setManageMode(false)
                      }}
                    />
                  </View>
                )}
              </View>
            ) : null}

            {workstreamId ? (
              <View style={[styles.footer, { borderTopColor: colors.border }]}>
                {actionErr && !selectedAgent ? (
                  <Text role="alert" size="xs" style={{ color: colors.destructiveForeground }}>
                    {actionErr}
                  </Text>
                ) : null}
                {confirmArchiveWs ? (
                  <View style={styles.actionRow}>
                    <Button
                      label="Confirm archive"
                      variant="primary"
                      disabled={actionBusy}
                      onPress={() => void runArchiveWorkstream()}
                    />
                    <Button
                      label="Cancel"
                      variant="ghost"
                      onPress={() => setConfirmArchiveWs(false)}
                    />
                  </View>
                ) : (
                  <View style={styles.actionRow}>
                    {agents.length > 0 ? (
                      <Button
                        label={manageMode ? 'Done' : 'Manage'}
                        variant="secondary"
                        onPress={() => {
                          setManageMode((v) => !v)
                          setSelectedAgent(null)
                          setForceArchiveAgent(null)
                        }}
                      />
                    ) : null}
                    <Button
                      label="Archive workstream"
                      variant="ghost"
                      onPress={() => setConfirmArchiveWs(true)}
                    />
                  </View>
                )}
              </View>
            ) : null}
          </>
        ) : null}

        {tab === 'tasks' ? (
          <ScrollView style={styles.list}>
            {tasksLoading ? (
              <View style={styles.centerRow}>
                <Spinner size={14} color={colors.mutedForeground} />
                <Text tone="muted" size="xs">
                  Loading tasks…
                </Text>
              </View>
            ) : tasksErr ? (
              <Text tone="muted" size="sm" style={styles.empty}>
                {tasksErr}
              </Text>
            ) : tasks.length === 0 ? (
              <Text tone="muted" size="sm" style={styles.empty}>
                No tasks yet.
              </Text>
            ) : (
              <>
                {taskStatusErr ? (
                  <Text
                    role="alert"
                    size="xs"
                    style={[styles.empty, { color: colors.destructiveForeground }]}
                  >
                    {taskStatusErr}
                  </Text>
                ) : null}
                {TASK_GROUPS.map(({ status, label: groupLabel }) => {
                  const group = tasks.filter((t) => t.status === status)
                  if (group.length === 0) return null
                  return (
                    <View key={status} role="group" aria-label={groupLabel} style={styles.group}>
                      <Text
                        role="heading"
                        size="xs"
                        weight="medium"
                        tone="muted"
                        style={styles.groupTitle}
                      >
                        {groupLabel}
                      </Text>
                      {group.map((task) => {
                        const sessionLink = task.links?.find(
                          (l) => l.type === 'session_id' || l.type === 'session',
                        )
                        const prLink = task.links?.find(
                          (l) => l.type === 'pr_url' || l.type === 'pr',
                        )
                        const targetId = sessionLink ? resolveAgentId(sessionLink.value) : null
                        return (
                          <View
                            key={task.id}
                            style={[styles.taskCard, { borderColor: colors.border }]}
                          >
                            <View style={styles.taskHeader}>
                              <Text size="xs" mono tone="muted">
                                {task.id}
                              </Text>
                              {task.stage ? (
                                <Text size="xs" tone="muted">
                                  · {task.stage}
                                </Text>
                              ) : null}
                              <Pressable
                                role="button"
                                aria-label={`Change status of ${task.id}`}
                                aria-expanded={editingTaskId === task.id}
                                onPress={() => {
                                  setTaskStatusErr(null)
                                  setEditingTaskId((prev) => (prev === task.id ? null : task.id))
                                }}
                                style={({ pressed }) => [
                                  styles.statusChip,
                                  { borderColor: colors.border },
                                  pressed ? { backgroundColor: colors.accent } : null,
                                ]}
                              >
                                <Text size="xs" tone="muted">
                                  {groupLabel}
                                </Text>
                              </Pressable>
                            </View>
                            <Text size="sm" weight="medium">
                              {task.title}
                            </Text>
                            {editingTaskId === task.id ? (
                              <View
                                role="radiogroup"
                                aria-label={`Status of ${task.id}`}
                                style={styles.actionRow}
                              >
                                {TASK_GROUPS.map((opt) => {
                                  const current = opt.status === task.status
                                  return (
                                    <Pressable
                                      key={opt.status}
                                      role="radio"
                                      aria-checked={current}
                                      aria-label={opt.label}
                                      disabled={taskStatusBusy === task.id}
                                      onPress={() => void changeTaskStatus(task, opt.status)}
                                      style={[
                                        styles.statusOption,
                                        {
                                          borderColor: current ? colors.unread : colors.border,
                                          backgroundColor: current
                                            ? colors.accent
                                            : colors.background,
                                        },
                                      ]}
                                    >
                                      <Text size="xs" weight={current ? 'semibold' : 'regular'}>
                                        {opt.label}
                                      </Text>
                                    </Pressable>
                                  )
                                })}
                              </View>
                            ) : null}
                            {targetId || prLink ? (
                              <View style={styles.actionRow}>
                                {targetId ? (
                                  <Button
                                    label={sessionLink?.label || 'Open agent'}
                                    variant="secondary"
                                    onPress={() => {
                                      resetOnClose()
                                      connected?.open(targetId)
                                    }}
                                  />
                                ) : null}
                                {prLink ? (
                                  <Button
                                    label={prLink.label || 'Open PR'}
                                    variant="secondary"
                                    onPress={() => void Linking.openURL(prLink.value)}
                                  />
                                ) : null}
                              </View>
                            ) : null}
                            {experimentLinksCount(task) > 0 ? (
                              <TaskExperimentsSection
                                task={task}
                                expanded={
                                  experimentsOpen[task.id] ?? isTaskExperimentsAutoOpen(task)
                                }
                                state={experimentsByTask[task.id]}
                                onToggle={() => {
                                  const next = !(
                                    experimentsOpen[task.id] ?? isTaskExperimentsAutoOpen(task)
                                  )
                                  setExperimentsOpen((prev) => ({ ...prev, [task.id]: next }))
                                  if (next && !experimentsByTask[task.id]?.loaded) {
                                    loadExperiments(task.id)
                                  }
                                }}
                                onOpenExperiment={(path) => void openPreview(path, 'tasks')}
                              />
                            ) : null}
                          </View>
                        )
                      })}
                    </View>
                  )
                })}
              </>
            )}
          </ScrollView>
        ) : null}

        {tab === 'ledger' ? (
          <ScrollView style={styles.list}>
            {ledgersLoading ? (
              <View style={styles.centerRow}>
                <Spinner size={14} color={colors.mutedForeground} />
                <Text tone="muted" size="xs">
                  Loading ledgers…
                </Text>
              </View>
            ) : ledgersErr ? (
              <Text tone="muted" size="sm" style={styles.empty}>
                {ledgersErr}
              </Text>
            ) : !ledgers || ledgers.ledgers.length === 0 ? (
              <Text tone="muted" size="sm" style={styles.empty}>
                No ledgers yet. Run /ledger in the orchestrator to track progress here.
              </Text>
            ) : (
              ledgers.ledgers.map((l) => {
                const stateLabel =
                  l.state === 'done' ? 'Done' : l.state === 'dropped' ? 'Dropped' : 'Open'
                const pct =
                  l.progressEstimate !== undefined
                    ? `${Math.round(Math.max(0, Math.min(1, l.progressEstimate)) * 100)}%`
                    : null
                return (
                  <View
                    key={l.path}
                    role="listitem"
                    aria-label={`${l.title || l.id}, ${stateLabel}`}
                    style={[styles.taskCard, { borderColor: colors.border }]}
                  >
                    <View style={styles.taskHeader}>
                      <Text size="sm" weight="semibold" style={styles.expTitle} numberOfLines={1}>
                        {l.title || l.id}
                      </Text>
                      {pct ? (
                        <Text size="xs" mono tone="muted">
                          {pct}
                        </Text>
                      ) : null}
                      <Text
                        size="xs"
                        weight="medium"
                        style={{
                          color:
                            l.state === 'done'
                              ? colors.success
                              : l.state === 'dropped'
                                ? colors.mutedForeground
                                : colors.working,
                        }}
                      >
                        {stateLabel}
                      </Text>
                    </View>
                    {l.status ? <Text size="xs">{l.status}</Text> : null}
                    {l.summary ? (
                      <Text size="xs" tone="muted">
                        {l.summary}
                      </Text>
                    ) : null}
                    {l.remainingWork ? (
                      <Text size="xs" tone="muted">
                        Remaining: {l.remainingWork}
                      </Text>
                    ) : null}
                    {l.efforts.map((eff) => (
                      <View key={eff.id} style={styles.expRow}>
                        <Text size="xs" weight="medium">
                          {eff.title}
                        </Text>
                        {eff.description ? (
                          <Text size="xs" tone="muted">
                            {eff.description}
                          </Text>
                        ) : null}
                      </View>
                    ))}
                  </View>
                )
              })
            )}
          </ScrollView>
        ) : null}

        {tab === 'files' ? (
          filePreview ? (
            <View style={styles.previewWrap}>
              <View style={styles.previewHeader}>
                <Pressable
                  role="button"
                  aria-label={previewReturnTab === 'tasks' ? 'Back to tasks' : 'Back to files'}
                  onPress={() => {
                    setFilePreview(null)
                    if (previewReturnTab === 'tasks') setTab('tasks')
                  }}
                  style={styles.back}
                >
                  <ChevronLeft size={14} color={colors.mutedForeground} strokeWidth={2} />
                  <Text size="xs" tone="muted">
                    {previewReturnTab === 'tasks' ? 'Tasks' : 'Files'}
                  </Text>
                </Pressable>
                <Text size="xs" mono numberOfLines={1} style={styles.shrink}>
                  {filePreview.path}
                </Text>
              </View>
              <ScrollView style={styles.list}>
                <Text size="xs" mono style={styles.previewContent}>
                  {filePreview.content}
                </Text>
              </ScrollView>
            </View>
          ) : (
            <ScrollView style={styles.list}>
              {filesLoading || previewLoading ? (
                <View style={styles.centerRow}>
                  <Spinner size={14} color={colors.mutedForeground} />
                  <Text tone="muted" size="xs">
                    Loading files…
                  </Text>
                </View>
              ) : filesErr ? (
                <Text tone="muted" size="sm" style={styles.empty}>
                  {filesErr}
                </Text>
              ) : files.length === 0 ? (
                <Text tone="muted" size="sm" style={styles.empty}>
                  No shared files yet.
                </Text>
              ) : (
                files.map((entry) => (
                  <Pressable
                    key={entry.path}
                    role="button"
                    aria-label={entry.path}
                    onPress={() => void openPreview(entry.path)}
                    style={({ pressed }) => [
                      styles.row,
                      pressed ? { backgroundColor: colors.accent } : null,
                    ]}
                  >
                    <FileText size={14} color={colors.mutedForeground} strokeWidth={1.75} />
                    <Text size="sm" mono numberOfLines={1} style={styles.shrink}>
                      {entry.path}
                    </Text>
                  </Pressable>
                ))
              )}
            </ScrollView>
          )
        ) : null}
      </Sheet>
    </>
  )
}

function TaskExperimentsSection({
  task,
  expanded,
  state,
  onToggle,
  onOpenExperiment,
}: {
  task: WorkstreamTask
  expanded: boolean
  state: TaskExperimentsState | undefined
  onToggle: () => void
  onOpenExperiment: (path: string) => void
}) {
  const colors = useColors()
  const count = experimentLinksCount(task)
  const countLabel = count === 1 ? '1 experiment' : `${count} experiments`
  const keptCount = state?.data?.experiments.filter((exp) => exp.status === 'kept').length ?? 0

  return (
    <View style={styles.expSection}>
      <Pressable
        role="button"
        aria-label={`Experiments of ${task.id}`}
        aria-expanded={expanded}
        onPress={onToggle}
        style={({ pressed }) => [
          styles.expToggle,
          pressed ? { backgroundColor: colors.accent } : null,
        ]}
      >
        {expanded ? (
          <ChevronDown size={13} color={colors.mutedForeground} strokeWidth={2} />
        ) : (
          <ChevronRight size={13} color={colors.mutedForeground} strokeWidth={2} />
        )}
        <FlaskConical size={12} color={colors.mutedForeground} strokeWidth={1.75} />
        <Text size="xs" weight="medium" tone="muted">
          {countLabel}
        </Text>
        {keptCount > 0 ? (
          <Text size="xs" weight="medium" style={{ color: colors.success }}>
            {keptCount} kept
          </Text>
        ) : null}
      </Pressable>

      {expanded ? (
        !state || (state.loading && !state.loaded) ? (
          <View style={styles.expStatusRow}>
            <Spinner size={12} color={colors.mutedForeground} />
            <Text role="status" size="xs" tone="muted">
              Loading experiments…
            </Text>
          </View>
        ) : state.unavailable ? (
          <Text role="status" size="xs" tone="muted" style={styles.expNote}>
            {OLDER_HOST_EXPERIMENTS_MSG}
          </Text>
        ) : state.error && (!state.data || state.data.experiments.length === 0) ? (
          <Text role="status" size="xs" tone="muted" style={styles.expNote}>
            Could not load experiments: {state.error}
          </Text>
        ) : state.data ? (
          <View role="list" aria-label={`Experiments of ${task.id}`} style={styles.expList}>
            {sortedExperiments(state.data.experiments).map((exp) => (
              <ExperimentRow
                key={exp.path}
                experiment={exp}
                onPress={() => onOpenExperiment(exp.path)}
              />
            ))}
            {state.data.unreadable.length > 0 ? (
              <View
                role="status"
                aria-label={
                  state.data.unreadable.length === 1
                    ? '1 linked file is not an experiment'
                    : `${state.data.unreadable.length} linked files are not experiments`
                }
                style={styles.expStatusRow}
              >
                <TriangleAlert size={12} color={colors.attention} strokeWidth={2} />
                <Text size="xs" style={{ color: colors.attention }}>
                  {state.data.unreadable.length === 1
                    ? '1 linked file is not an experiment'
                    : `${state.data.unreadable.length} linked files are not experiments`}
                </Text>
              </View>
            ) : null}
          </View>
        ) : null
      ) : null}
    </View>
  )
}

function ExperimentRow({
  experiment,
  onPress,
}: {
  experiment: WorkstreamExperiment
  onPress: () => void
}) {
  const colors = useColors()
  const baseStatus = experimentStatusTitle(experiment.status)
  const status =
    experiment.status === 'kept' && experiment.rank !== undefined
      ? `${baseStatus} #${experiment.rank}`
      : baseStatus
  const statusColor =
    experiment.status === 'kept'
      ? colors.success
      : experiment.status === 'running'
        ? colors.working
        : colors.mutedForeground
  const dim = experiment.status === 'discarded' || experiment.status === 'queued'
  const metrics = keyMetrics(experiment)

  return (
    <Pressable
      role="listitem"
      aria-label={`Experiment ${experiment.id}, ${status}`}
      onPress={onPress}
      style={({ pressed }) => [
        styles.expRow,
        dim ? styles.expDim : null,
        pressed ? { backgroundColor: colors.accent } : null,
      ]}
    >
      <View style={styles.expRowTop}>
        <Text size="xs" mono weight="medium" tone="muted">
          {experiment.id}
        </Text>
        <Text size="xs" numberOfLines={1} style={styles.expTitle}>
          {experiment.title || experiment.id}
        </Text>
        <Text size="xs" weight="medium" style={{ color: statusColor }}>
          {status}
        </Text>
      </View>
      {metrics.length > 0 || experiment.costUsd !== undefined ? (
        <View style={styles.expMetrics}>
          {metrics.map((m) => {
            const value = metricValue(m, m.value) || '—'
            const delta = experiment.status !== 'baseline' ? metricDelta(m) : ''
            const standing = metricStanding(m)
            const over = breaksLimit(m)
            const deltaColor =
              standing === 'better'
                ? colors.success
                : standing === 'worse'
                  ? colors.destructiveForeground
                  : colors.mutedForeground
            return (
              <View key={m.name} style={styles.expMetricItem}>
                <Text size="xs" tone="muted">
                  {m.label}
                </Text>
                <Text
                  size="xs"
                  mono
                  style={over ? { color: colors.destructiveForeground } : undefined}
                >
                  {value}
                </Text>
                {delta ? (
                  <Text size="xs" mono style={{ color: deltaColor }}>
                    {delta}
                  </Text>
                ) : null}
              </View>
            )
          })}
          {experiment.costUsd !== undefined ? (
            <Text size="xs" mono tone="muted">
              {metricValue({ unit: 'usd' }, experiment.costUsd)}
            </Text>
          ) : null}
        </View>
      ) : null}
    </Pressable>
  )
}

function AgentRow({
  agent,
  status,
  onPress,
  onLongPress,
}: {
  agent: SessionSummary
  status: AgentStatus
  onPress: () => void
  onLongPress?: () => void
}) {
  const colors = useColors()
  return (
    <Pressable
      role="button"
      aria-label={agent.title}
      onPress={onPress}
      onLongPress={onLongPress}
      style={({ pressed }) => [styles.row, pressed ? { backgroundColor: colors.accent } : null]}
    >
      {status === 'waiting' ? (
        <CircleAlert size={14} color={colors.attention} strokeWidth={2} />
      ) : status === 'working' ? (
        <Spinner size={14} color={colors.working} />
      ) : (
        <CircleDashed size={14} color={colors.mutedForeground} strokeWidth={2} />
      )}
      <Text numberOfLines={1} style={styles.shrink}>
        {agent.title}
      </Text>
      {agent.worktree ? (
        <Text tone="muted" size="xs" mono numberOfLines={1} style={styles.branch}>
          {agent.worktree.branch}
        </Text>
      ) : null}
    </Pressable>
  )
}

/** An agent's header title: its orchestrator above, as the way back, and its own title. */
export function AgentTitle({ title, orchestrator }: { title: string; orchestrator: SessionRef }) {
  const colors = useColors()
  const connected = useConnectedComputer()
  const back = `Workstream: ${orchestrator.title}`
  return (
    <View role="navigation" aria-label="Workstream" style={styles.title}>
      <Pressable
        role="button"
        aria-label={back}
        hitSlop={4}
        onPress={() => connected?.open(orchestrator.sessionId)}
        style={styles.back}
      >
        <ChevronLeft size={12} color={colors.mutedForeground} strokeWidth={2} />
        <Text tone="muted" size="xs" numberOfLines={1} style={styles.shrink}>
          {back}
        </Text>
      </Pressable>
      <Text role="heading" weight="semibold" size="sm" numberOfLines={1}>
        {title}
      </Text>
    </View>
  )
}

const styles = StyleSheet.create({
  button: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 4,
    height: 30,
    paddingHorizontal: space.sm,
    borderRadius: radius.md,
  },
  tabs: {
    flexDirection: 'row',
    gap: space.xs,
    paddingHorizontal: space.lg,
    paddingBottom: space.sm,
  },
  tabButton: {
    paddingHorizontal: space.md,
    paddingVertical: space.xs,
    borderRadius: radius.md,
  },
  list: { flexGrow: 0, maxHeight: 380 },
  empty: { paddingHorizontal: space.lg, paddingVertical: space.sm },
  centerRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: space.sm,
    paddingHorizontal: space.lg,
    paddingVertical: space.md,
  },
  group: { marginBottom: space.sm },
  groupTitle: {
    paddingHorizontal: space.lg,
    marginHorizontal: space.sm,
    paddingVertical: space.xs,
  },
  waiting: { marginLeft: space.xs },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: space.sm,
    minHeight: 44,
    paddingHorizontal: space.lg,
    marginHorizontal: space.sm,
    borderRadius: radius.md,
  },
  managePanel: {
    borderTopWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: space.lg,
    paddingTop: space.sm,
    gap: space.xs,
  },
  footer: {
    borderTopWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: space.lg,
    paddingTop: space.sm,
    marginTop: space.xs,
    gap: space.xs,
  },
  actionRow: {
    flexDirection: 'row',
    flexWrap: 'wrap',
    alignItems: 'center',
    gap: space.xs,
  },
  taskCard: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: radius.md,
    padding: space.sm,
    marginHorizontal: space.lg,
    marginBottom: space.xs,
    gap: space.xs,
  },
  taskHeader: { flexDirection: 'row', alignItems: 'center', gap: space.xs },
  statusChip: {
    marginLeft: 'auto',
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: radius.sm,
    paddingHorizontal: space.xs,
    paddingVertical: 2,
  },
  statusOption: {
    borderWidth: 1,
    borderRadius: radius.sm,
    paddingHorizontal: space.sm,
    paddingVertical: 4,
  },
  expSection: { gap: space.xs, marginTop: 2 },
  expToggle: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: space.xs,
    paddingVertical: 4,
    paddingHorizontal: space.xs,
    marginHorizontal: -space.xs,
    borderRadius: radius.sm,
  },
  expList: { gap: 2 },
  expRow: {
    gap: 2,
    paddingVertical: 4,
    paddingHorizontal: space.xs,
    marginHorizontal: -space.xs,
    borderRadius: radius.sm,
  },
  expDim: { opacity: 0.72 },
  expRowTop: { flexDirection: 'row', alignItems: 'center', gap: space.xs },
  expTitle: { flex: 1, flexShrink: 1 },
  expMetrics: { flexDirection: 'row', flexWrap: 'wrap', alignItems: 'center', gap: space.sm },
  expMetricItem: { flexDirection: 'row', alignItems: 'center', gap: 4 },
  expStatusRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: space.xs,
    paddingVertical: 2,
  },
  expNote: { paddingVertical: 2 },
  previewWrap: { gap: space.sm },
  previewHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: space.sm,
    paddingHorizontal: space.lg,
  },
  previewContent: { paddingHorizontal: space.lg, paddingVertical: space.sm },
  shrink: { flexShrink: 1 },
  branch: { marginLeft: 'auto', flexShrink: 1, maxWidth: '45%' },
  title: { maxWidth: 240, justifyContent: 'center' },
  back: { flexDirection: 'row', alignItems: 'center', gap: 2, alignSelf: 'flex-start' },
})
