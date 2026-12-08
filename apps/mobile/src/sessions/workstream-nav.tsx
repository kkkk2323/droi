// A Workstream's ways around (ADR 0036): an orchestrator's header lists its
// agents, tasks, and shared folder files in a sheet, and an agent's title
// leads back to its orchestrator.
import { useDaemonConnection } from '@droi/daemon-layer/connection-context'
import type { SharedFileContent, SharedFileEntry, WorkstreamTask } from '@droi/daemon-layer/gateway'
import type { SessionSummary } from '@droi/daemon-layer/sessions'
import type { SessionRef } from '@droi/daemon-layer/subagents'
import { useSessionActivity } from '@droi/daemon-layer/use-session-activity'
import { agentCount, groupAgents, type AgentStatus } from '@droi/daemon-layer/workstreams'
import { WorkstreamGatewayError } from '@droi/daemon-layer/workstreams-client'
import { ChevronLeft, CircleAlert, CircleDashed, FileText, Network } from 'lucide-react-native'
import { useState } from 'react'
import { Linking, Pressable, ScrollView, StyleSheet, View } from 'react-native'
import { Spinner } from '../ui/activity'
import { Button, Text } from '../ui/primitives'
import { Sheet } from '../ui/sheet'
import { radius, space } from '../ui/theme'
import { useColors } from '../ui/use-colors'
import { useConnectedComputer } from './connected-computer'

type SheetTab = 'agents' | 'tasks' | 'files'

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

  // Tasks & shared files state.
  const [tasks, setTasks] = useState<WorkstreamTask[]>([])
  const [tasksLoading, setTasksLoading] = useState(false)
  const [tasksErr, setTasksErr] = useState<string | null>(null)

  const [files, setFiles] = useState<SharedFileEntry[]>([])
  const [filesLoading, setFilesLoading] = useState(false)
  const [filesErr, setFilesErr] = useState<string | null>(null)
  const [filePreview, setFilePreview] = useState<SharedFileContent | null>(null)
  const [previewLoading, setPreviewLoading] = useState(false)

  const loadTasks = () => {
    if (!workstreamId) return
    setTasksLoading(true)
    setTasksErr(null)
    void connection.workstreams
      .listTasks(workstreamId)
      .then((res) => setTasks(res))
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
    setFilePreview(null)
  }

  const groups = groupAgents(agents, activity)
  const waiting = groups.waiting.length
  const label = `${agentCount(agents.length)}${waiting > 0 ? `, ${waiting} waiting on you` : ''}`
  const sheetTitle = tab === 'agents' ? 'Agents' : tab === 'tasks' ? 'Tasks' : 'Files'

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

  const openPreview = async (path: string) => {
    if (!workstreamId || previewLoading) return
    setPreviewLoading(true)
    setFilesErr(null)
    try {
      const content = await connection.workstreams.readFile(workstreamId, path)
      setFilePreview(content)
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
            {(['agents', 'tasks', 'files'] as const).map((t) => {
              const active = tab === t
              const tabLabel = t === 'agents' ? 'Agents' : t === 'tasks' ? 'Tasks' : 'Files'
              return (
                <Pressable
                  key={t}
                  role="tab"
                  aria-selected={active}
                  onPress={() => {
                    setTab(t)
                    setFilePreview(null)
                    if (t === 'tasks') loadTasks()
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
              TASK_GROUPS.map(({ status, label: groupLabel }) => {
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
                      const prLink = task.links?.find((l) => l.type === 'pr_url' || l.type === 'pr')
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
                          </View>
                          <Text size="sm" weight="medium">
                            {task.title}
                          </Text>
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
                        </View>
                      )
                    })}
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
                  aria-label="Back to files"
                  onPress={() => setFilePreview(null)}
                  style={styles.back}
                >
                  <ChevronLeft size={14} color={colors.mutedForeground} strokeWidth={2} />
                  <Text size="xs" tone="muted">
                    Files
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
