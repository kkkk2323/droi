// The connected computer's first page: its Session list. Its title switches
// computers; New session and Settings sit on the right of the bar. A launch
// that lands here reopens the Session the app last showed, pushed over the
// list so going back lands here.
import { archiveConversation, unarchiveConversation } from '@droi/daemon-layer/archive'
import { useDaemonConnection } from '@droi/daemon-layer/connection-context'
import { usePreference } from '@droi/daemon-layer/local-preference'
import { runningSubagents } from '@droi/daemon-layer/subagents'
import { WorkstreamGatewayError } from '@droi/daemon-layer/workstreams-client'
import { Stack, useFocusEffect, useNavigation, useRouter } from 'expo-router'
import { Network, Settings, SquarePen } from 'lucide-react-native'
import { useCallback, useEffect, useRef, useState } from 'react'
import { Pressable, StyleSheet, TextInput, View } from 'react-native'
import { lastSessionOf, pairedComputers } from '../computers/store'
import { ConnectionGate } from '../connection/connection-notices'
import { ComputerMenu, ComputerTitle } from '../sessions/computer-switch'
import { sessionPath, useConnectedComputer } from '../sessions/connected-computer'
import { SessionList } from '../sessions/session-list'
import { Button, IconButton, Text } from '../ui/primitives'
import { Sheet } from '../ui/sheet'
import { fontSize, fonts, radius, space } from '../ui/theme'
import { useColors } from '../ui/use-colors'

export function SessionsScreen() {
  const connected = useConnectedComputer()
  if (!connected) return null
  return <Sessions connected={connected} />
}

function Sessions({
  connected,
}: {
  connected: NonNullable<ReturnType<typeof useConnectedComputer>>
}) {
  const colors = useColors()
  const router = useRouter()
  const connection = useDaemonConnection()
  const [computers] = usePreference(pairedComputers)
  const [switching, setSwitching] = useState(false)
  const [newWsOpen, setNewWsOpen] = useState(false)
  const [wsTitle, setWsTitle] = useState('')
  const [wsWorkspace, setWsWorkspace] = useState('')
  const [wsGoal, setWsGoal] = useState('')
  const [wsStarter, setWsStarter] = useState<'' | 'research'>('')
  const [wsCreating, setWsCreating] = useState(false)
  const [wsErr, setWsErr] = useState<string | null>(null)
  const [wsStarterFallbackOrch, setWsStarterFallbackOrch] = useState<string | null>(null)
  const { computer, sessions, unread, runs } = connected
  useReopenLastSession(computer.id, (id) => connected.find(id) !== null)
  const computerTitle = (
    <ComputerTitle
      computer={computer}
      open={switching}
      onToggle={() => setSwitching((open) => !open)}
    />
  )
  const actions = (
    <View style={styles.actions}>
      <IconButton
        label="New workstream"
        icon={Network}
        onPress={() => {
          setWsTitle('')
          setWsGoal('')
          setWsStarter('')
          setWsErr(null)
          setWsStarterFallbackOrch(null)
          const recentCwd =
            sessions.sessions.find((s) => s.cwd && !s.cwd.includes('/.factory/scratch/'))?.cwd ??
            sessions.sessions[0]?.cwd ??
            ''
          setWsWorkspace(recentCwd)
          setNewWsOpen(true)
        }}
      />
      <IconButton label="New session" icon={SquarePen} onPress={() => router.push('/new')} />
      <IconButton label="Settings" icon={Settings} onPress={() => router.push('/settings')} />
    </View>
  )

  return (
    <View style={styles.fill}>
      <Stack.Screen
        options={{
          headerTitle: () => computerTitle,
          headerRight: () => actions,
          headerStyle: { backgroundColor: colors.background },
        }}
      />
      {switching ? (
        <ComputerMenu
          computer={computer}
          computers={computers}
          onAddComputer={() => {
            setSwitching(false)
            router.push('/pair')
          }}
        />
      ) : null}
      <ConnectionGate computer={computer} keepWhenUnreachable>
        <SessionList
          sessions={sessions}
          subagentsRunning={runningSubagents(sessions.sessions, runs)}
          unread={unread}
          onSelect={connected.open}
          onNewSessionIn={(workspace) =>
            router.push(
              workspace === null
                ? '/new?scratch=1'
                : `/new?workspace=${encodeURIComponent(workspace)}`,
            )
          }
          onArchiveToggle={(session) => {
            const change = session.archivedAt ? unarchiveConversation : archiveConversation
            void change(connection, sessions.sessions, session).catch(console.error)
          }}
          onRename={(session, title) =>
            void connection.controller.renameSession(session.sessionId, title).catch(console.error)
          }
        />
      </ConnectionGate>
      <Sheet
        visible={newWsOpen}
        title="New Workstream"
        onClose={() => {
          if (!wsCreating) setNewWsOpen(false)
        }}
      >
        <View style={styles.wsForm}>
          <Text size="xs" weight="medium" tone="muted">
            Workstream name
          </Text>
          <TextInput
            accessibilityLabel="Workstream name"
            placeholder="What should this workstream accomplish?"
            placeholderTextColor={colors.mutedForeground}
            value={wsTitle}
            onChangeText={setWsTitle}
            editable={!wsCreating}
            style={[
              styles.wsInput,
              {
                color: colors.foreground,
                backgroundColor: colors.background,
                borderColor: colors.input,
              },
            ]}
          />
          <Text size="xs" weight="medium" tone="muted">
            Working directory
          </Text>
          <TextInput
            accessibilityLabel="Working directory"
            placeholder="/Users/you/project"
            placeholderTextColor={colors.mutedForeground}
            value={wsWorkspace}
            onChangeText={setWsWorkspace}
            autoCapitalize="none"
            autoCorrect={false}
            editable={!wsCreating}
            style={[
              styles.wsInput,
              {
                color: colors.foreground,
                backgroundColor: colors.background,
                borderColor: colors.input,
              },
            ]}
          />
          <Text size="xs" weight="medium" tone="muted">
            Start with
          </Text>
          <View role="radiogroup" aria-label="Start with" style={styles.starterRow}>
            {(
              [
                { value: '', label: 'Blank' },
                { value: 'research', label: 'Research' },
              ] as const
            ).map((opt) => {
              const selected = wsStarter === opt.value
              return (
                <Pressable
                  key={opt.label}
                  role="radio"
                  aria-checked={selected}
                  aria-label={opt.label}
                  disabled={wsCreating}
                  onPress={() => setWsStarter(opt.value)}
                  style={[
                    styles.starterOption,
                    {
                      borderColor: selected ? colors.unread : colors.border,
                      backgroundColor: selected ? colors.accent : colors.background,
                    },
                  ]}
                >
                  <Text size="sm" weight={selected ? 'semibold' : 'regular'}>
                    {opt.label}
                  </Text>
                </Pressable>
              )
            })}
          </View>
          {wsStarter === 'research' ? (
            <Text size="xs" tone="muted">
              The orchestrator runs autoresearch: it agrees a metric and how to measure it with you,
              then has agents try changes against a baseline and keeps what the measurement proves.
            </Text>
          ) : null}
          <Text size="xs" weight="medium" tone="muted">
            Goal (optional)
          </Text>
          <TextInput
            accessibilityLabel="Goal"
            placeholder="First message for the orchestrator"
            placeholderTextColor={colors.mutedForeground}
            value={wsGoal}
            onChangeText={setWsGoal}
            editable={!wsCreating}
            style={[
              styles.wsInput,
              {
                color: colors.foreground,
                backgroundColor: colors.background,
                borderColor: colors.input,
              },
            ]}
          />
          {wsErr ? (
            <Text role="alert" size="xs" style={{ color: colors.destructiveForeground }}>
              {wsErr}
            </Text>
          ) : null}
          <View style={styles.wsButtons}>
            {wsStarterFallbackOrch ? (
              <Button
                label="Open workstream"
                onPress={() => {
                  const orch = wsStarterFallbackOrch
                  setWsStarterFallbackOrch(null)
                  setNewWsOpen(false)
                  connected.open(orch)
                }}
                style={styles.grow}
              />
            ) : (
              <>
                <Button
                  label="Cancel"
                  variant="secondary"
                  disabled={wsCreating}
                  onPress={() => setNewWsOpen(false)}
                />
                <Button
                  label={wsCreating ? 'Starting…' : 'Start'}
                  disabled={wsCreating}
                  onPress={() => {
                    const title = wsTitle.trim()
                    const workspace = wsWorkspace.trim()
                    if (!title) {
                      setWsErr('Workstream name is required.')
                      return
                    }
                    if (!workspace) {
                      setWsErr('Working directory is required.')
                      return
                    }
                    setWsCreating(true)
                    setWsErr(null)
                    void connection.workstreams
                      .create({
                        title,
                        workspace,
                        ...(wsGoal.trim() ? { goal: wsGoal.trim() } : {}),
                        ...(wsStarter ? { starter: wsStarter } : {}),
                      })
                      .then((created) => {
                        if (wsStarter && created.starter !== wsStarter) {
                          setWsStarterFallbackOrch(created.orchestratorId)
                          setWsErr(
                            'This computer runs an older Droi that does not support the Research starter. The workstream was created without autoresearch.',
                          )
                          return
                        }
                        setNewWsOpen(false)
                        connected.open(created.orchestratorId)
                      })
                      .catch((err: unknown) => {
                        if (err instanceof WorkstreamGatewayError && err.unsupported) {
                          setWsErr(
                            'This Droi host is older and cannot create workstreams from the phone.',
                          )
                        } else {
                          setWsErr(
                            err instanceof Error ? err.message : 'Could not create workstream.',
                          )
                        }
                      })
                      .finally(() => {
                        setWsCreating(false)
                      })
                  }}
                  style={styles.grow}
                />
              </>
            )}
          </View>
        </View>
      </Sheet>
    </View>
  )
}

/**
 * The first time the list is on screen, pushes the Session the app last
 * showed, if it is still known. Coming back to the list forgets it, so the
 * next launch opens on the list.
 */
function useReopenLastSession(computerId: string, known: (sessionId: string) => boolean) {
  const router = useRouter()
  const navigation = useNavigation()
  // A reload on a Session's own address builds the list underneath it; that
  // launch did not land here.
  const first = useRef(navigation.isFocused())
  const latest = useRef(known)
  useEffect(() => {
    latest.current = known
  })
  useFocusEffect(
    useCallback(() => {
      const last = lastSessionOf(computerId)
      const reopen = first.current ? last.get() : null
      first.current = false
      if (reopen && latest.current(reopen)) router.push(sessionPath(reopen))
      else last.set(null)
    }, [computerId, router]),
  )
}

const styles = StyleSheet.create({
  fill: { flex: 1 },
  actions: { flexDirection: 'row', alignItems: 'center' },
  wsForm: { gap: space.sm, paddingHorizontal: space.lg },
  wsInput: {
    height: 44,
    borderWidth: 1,
    borderRadius: radius.md,
    paddingHorizontal: space.md,
    fontFamily: fonts.sans,
    fontSize: fontSize.base,
  },
  wsButtons: { flexDirection: 'row', gap: space.sm },
  starterRow: { flexDirection: 'row', gap: space.sm },
  starterOption: {
    flex: 1,
    minHeight: 36,
    borderWidth: 1,
    borderRadius: radius.md,
    alignItems: 'center',
    justifyContent: 'center',
    paddingHorizontal: space.md,
  },
  grow: { flex: 1 },
})
