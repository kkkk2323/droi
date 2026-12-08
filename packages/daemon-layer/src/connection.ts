// The Client's one connection to the Daemon (through the Gateway). Wraps the
// SDK's DaemonSessionController, which owns the WebSocket, authentication and
// short-lived reconnection, and adds what the UI needs on top: a small state
// machine, a pairing check that tells a bad Pairing Token apart from an
// unreachable Daemon, and a patient poll loop for when the Daemon is away
// longer than the SDK is willing to wait.
import {
  DaemonSessionController,
  LOCAL_MACHINE_ID,
  MachineType,
  MultiSessionStateManager,
} from '@factory/droid-sdk'
import { GATEWAY_API_KEY_PLACEHOLDER, gatewayDaemonUrl, gatewayPairingCheckUrl } from './gateway'
import { DIRECT_WAIT_MS, RELAY_WAIT_MS } from './pairing'
import { createScratchWorkspaces, type ScratchWorkspaces } from './scratch-workspaces'
import { createSessionFileLookup } from './session-file'
import { createSessionListOrder, type SessionListOrderSource } from './session-list-order'
import { createSessionTimes, type SessionTimesSource } from './session-times'
import { createWorkstreamsGatewayClient, type WorkstreamsGatewayClient } from './workstreams-client'

/** Where a Client reaches the Gateway, and whether it is the Desktop Shell's own window. */
export interface ClientConfig {
  kind: 'local' | 'remote'
  gatewayUrl: string
  pairingToken: string | null
  /**
   * The computer's Relay address (ADR 0034), if it has one: used when gatewayUrl, its
   * network address, does not answer within a moment.
   */
  relayUrl?: string | null
}

export type ConnectionState =
  | { status: 'connecting' }
  | { status: 'connected' }
  | { status: 'reconnecting' }
  | { status: 'unpaired'; reason: 'missing-token' | 'rejected-token' }
  /** `initial`: never connected in this Client's lifetime, so the Daemon may just be starting. */
  | { status: 'unreachable'; detail: string; initial: boolean }

/** Before the first connection: the Desktop Shell is most likely still starting the Daemon. */
export function isStartingUp(state: ConnectionState): boolean {
  return state.status === 'connecting' || (state.status === 'unreachable' && state.initial)
}

export interface DaemonConnection {
  readonly controller: DaemonSessionController
  readonly sessionState: MultiSessionStateManager
  /** The Gateway's Scratch Workspaces on the same computer (ADR 0008). */
  readonly scratch: ScratchWorkspaces
  /** Where the computer keeps a Session's transcript; null when the Gateway cannot say. */
  sessionFile(sessionId: string): Promise<string | null>
  /** How the computer's window lists its Sessions (see session-list-order.ts). */
  readonly sessionListOrder: SessionListOrderSource
  /** The computer's Session Times (see session-times.ts). */
  readonly sessionTimes: SessionTimesSource
  /** The computer's Workstreams endpoints on the Gateway. */
  readonly workstreams: WorkstreamsGatewayClient
  getState(): ConnectionState
  /** The address the connection goes through now: the network's, or the Relay's. */
  gatewayUrl(): string
  subscribe(listener: () => void): () => void
  start(): void
  /**
   * The host went to the background (an iPhone app): let the socket go and
   * stop polling for the Gateway. Session state and listeners are kept.
   */
  suspend(): void
  /** Back in the foreground: re-check the pairing and connect again at once. */
  resume(): void
  /** Updates connection address, Relay or token in place without dropping a live Relay-discovery update. */
  updateConfig(patch: Partial<Pick<ClientConfig, 'gatewayUrl' | 'relayUrl' | 'pairingToken'>>): void
  dispose(): void
}

const RECOVERY_POLL_MS = 2_000

/**
 * How many of a Session's most recent messages a load brings; the rest come
 * page by page (use-older-messages.ts). The Daemon's own default is 100 (it
 * ignores `loadAllMessages`), which cut long Sessions short at the top on
 * every reopen. 400 is the Factory App's budget.
 */
export const LOADED_MESSAGE_LIMIT = 400

/**
 * The SDK's state manager as the Client wants it. Progressive UI rendering is
 * off: with it on, the SDK shows only the last 30 messages of a long Session
 * and deletes everything before the boundary when the Daemon compacts the
 * context in place. The transcript is virtualised, so it keeps them all.
 */
export function createSessionState(): MultiSessionStateManager {
  return new MultiSessionStateManager({ enableProgressiveUiRendering: false })
}

export function createDaemonConnection(
  config: ClientConfig,
  fetchImpl: typeof fetch = (input, init) => fetch(input, init),
): DaemonConnection {
  const sessionState = createSessionState()
  const currentConfig: ClientConfig = { ...config }
  // The address in use: the network's, or the Relay's once the network's did not answer.
  let route = currentConfig.gatewayUrl
  const live = {
    get gatewayUrl() {
      return route
    },
    get pairingToken() {
      return currentConfig.pairingToken
    },
  }
  const makeController = () =>
    new DaemonSessionController({
      sessionStateManager: sessionState,
      config: {
        machineId: LOCAL_MACHINE_ID,
        machineType: MachineType.Local,
        url: gatewayDaemonUrl(route, currentConfig.pairingToken ?? ''),
        clientType: currentConfig.kind === 'local' ? 'desktop' : 'web',
        getCredential: async () => ({ apiKey: GATEWAY_API_KEY_PLACEHOLDER }),
        connectionTimeoutMs: 5_000,
        requestTimeout: 30_000,
        defaultMessageLimit: LOADED_MESSAGE_LIMIT,
        maxPollAttempts: 15,
        maxReconnectAttempts: 3,
        reconnectInterval: 1_000,
        maxReconnectDelay: 10_000,
        reconnectBackoffFactor: 1.5,
        supportsTerminalRestoreOnLoad: false,
      },
    })

  // The SDK's disconnect() is final (the controller never reads a socket
  // again), so letting the socket go in the background means a new controller
  // on the same Session state. Everyone holds this stand-in instead; it
  // forwards to the current controller and moves every listener across.
  let current = makeController()
  let disposed = false
  let controllerExhausted = false
  interface Subscription {
    event: string
    listener: (...args: never[]) => void
    bound: WeakMap<DaemonSessionController, (...args: never[]) => void>
  }
  const subscriptions: Subscription[] = []
  const bindTo = (target: DaemonSessionController, entry: Subscription) => {
    const wrapped = (...args: never[]) => {
      if (target === current && !disposed) entry.listener(...args)
    }
    entry.bound.set(target, wrapped)
    target.on(entry.event as never, wrapped as never)
  }
  const controller = new Proxy({} as DaemonSessionController, {
    get(_, prop) {
      if (prop === 'on') {
        return (event: string, listener: (...args: never[]) => void) => {
          const entry: Subscription = { event, listener, bound: new WeakMap() }
          subscriptions.push(entry)
          bindTo(current, entry)
          return controller
        }
      }
      if (prop === 'off') {
        return (event: string, listener: (...args: never[]) => void) => {
          const index = subscriptions.findIndex((s) => s.event === event && s.listener === listener)
          if (index >= 0) {
            const [entry] = subscriptions.splice(index, 1)
            const wrapped = entry?.bound.get(current)
            if (wrapped) current.off(event as never, wrapped as never)
          }
          return controller
        }
      }
      const value: unknown = Reflect.get(current, prop, current)
      return typeof value === 'function' ? value.bind(current) : value
    },
  })

  const replaceController = () => {
    const previous = current
    for (const entry of subscriptions) {
      const wrapped = entry.bound.get(previous)
      if (wrapped) previous.off(entry.event as never, wrapped as never)
    }
    current = makeController()
    controllerExhausted = false
    for (const entry of subscriptions) bindTo(current, entry)
    previous.destroy()
  }

  let state: ConnectionState = { status: 'connecting' }
  const listeners = new Set<() => void>()
  let suspended = false
  let everConnected = false
  let connectEpoch = 0
  let recoveryTimer: ReturnType<typeof setTimeout> | null = null

  const clearRecovery = () => {
    if (recoveryTimer) {
      clearTimeout(recoveryTimer)
      recoveryTimer = null
    }
  }

  const setState = (next: ConnectionState) => {
    // The Daemon only pushes notifications for Sessions loaded on the current
    // socket, and the SDK keeps them "loaded" across a drop. Marking them
    // NotLoaded makes useSession load them again once we are back.
    if (state.status === 'connected' && next.status !== 'connected') {
      sessionState.markSessionsNotLoadedForMachine(LOCAL_MACHINE_ID)
    }
    state = next
    for (const listener of listeners) listener()
  }

  const checkPairing = async (
    gatewayUrl: string,
    waitMs?: number,
  ): Promise<'ok' | 'rejected' | 'unreachable'> => {
    const abort = waitMs === undefined ? null : new AbortController()
    const timer = abort ? setTimeout(() => abort.abort(), waitMs) : null
    try {
      const response = await fetchImpl(
        gatewayPairingCheckUrl(gatewayUrl, currentConfig.pairingToken ?? ''),
        { cache: 'no-store', ...(abort ? { signal: abort.signal } : {}) },
      )
      if (response.status === 204) return 'ok'
      if (response.status === 401) return 'rejected'
      return 'unreachable'
    } catch {
      return 'unreachable'
    } finally {
      if (timer) clearTimeout(timer)
    }
  }

  /**
   * The network address first, then the Relay: the Relay when the network's does not answer,
   * or answers as another computer would, by refusing the token. When a Relay is configured,
   * an unreachable Relay remains recoverable (`unreachable`) even if the network address rejected.
   */
  const choose = async (): Promise<{ via: string; pairing: 'ok' | 'rejected' | 'unreachable' }> => {
    const relay = currentConfig.relayUrl
    if (!relay) {
      return {
        via: currentConfig.gatewayUrl,
        pairing: await checkPairing(currentConfig.gatewayUrl, RELAY_WAIT_MS),
      }
    }
    const direct = await checkPairing(currentConfig.gatewayUrl, DIRECT_WAIT_MS)
    if (direct === 'ok') return { via: currentConfig.gatewayUrl, pairing: direct }
    const viaRelay = await checkPairing(relay, RELAY_WAIT_MS)
    return { via: relay, pairing: viaRelay }
  }

  const connect = async () => {
    const myEpoch = ++connectEpoch
    clearRecovery()
    if (disposed || suspended) return
    if (!currentConfig.pairingToken) {
      setState({ status: 'unpaired', reason: 'missing-token' })
      return
    }
    const { via, pairing } = await choose()
    if (disposed || suspended || myEpoch !== connectEpoch) return
    if (via !== route || controllerExhausted) {
      route = via
      replaceController()
    }
    if (pairing === 'rejected') {
      setState({ status: 'unpaired', reason: 'rejected-token' })
      return
    }
    if (pairing === 'unreachable') {
      setState({ status: 'unreachable', detail: 'Gateway not reachable', initial: !everConnected })
      scheduleRecovery()
      return
    }
    try {
      await controller.attemptInitialConnection()
    } catch (error) {
      if (disposed || suspended || myEpoch !== connectEpoch) return
      controllerExhausted = true
      setState({ status: 'unreachable', detail: describe(error), initial: !everConnected })
      scheduleRecovery()
    }
  }

  const scheduleRecovery = () => {
    if (recoveryTimer || disposed || suspended) return
    recoveryTimer = setTimeout(() => {
      recoveryTimer = null
      void connect()
    }, RECOVERY_POLL_MS)
  }

  controller.on('connectionStatusChanged', (status) => {
    if (disposed) return
    if (status.transport === 'connected' && status.isAuthenticated) {
      everConnected = true
      controllerExhausted = false
      clearRecovery()
      setState({ status: 'connected' })
      return
    }
    if (status.recovery?.isReconnecting) {
      setState({ status: 'reconnecting' })
      return
    }
    if (state.status === 'connected' || state.status === 'reconnecting') {
      // The SDK gave up; keep the banner up and poll the Gateway ourselves.
      controllerExhausted = true
      setState({ status: 'reconnecting' })
      scheduleRecovery()
    }
  })

  return {
    controller,
    sessionState,
    scratch: createScratchWorkspaces(live, fetchImpl),
    sessionFile: createSessionFileLookup(live, fetchImpl),
    sessionListOrder: createSessionListOrder(live, fetchImpl),
    sessionTimes: createSessionTimes(live, fetchImpl),
    workstreams: createWorkstreamsGatewayClient(live, fetchImpl),
    getState: () => state,
    gatewayUrl: () => route,
    subscribe(listener) {
      listeners.add(listener)
      return () => void listeners.delete(listener)
    },
    start() {
      void connect()
    },
    suspend() {
      if (disposed || suspended) return
      suspended = true
      connectEpoch += 1
      clearRecovery()
      if (state.status === 'unpaired') return
      // What is on screen stays; its Sessions load again on the next socket.
      if (state.status === 'connected') setState({ status: 'reconnecting' })
      replaceController()
    },
    resume() {
      if (disposed || !suspended) return
      suspended = false
      if (state.status === 'unpaired') return
      // connect() checks the pairing first: the Pairing Token may have been
      // reset while the phone was away.
      void connect()
    },
    updateConfig(patch) {
      if (disposed) return
      const nextGateway = patch.gatewayUrl ?? currentConfig.gatewayUrl
      const nextRelay = patch.relayUrl !== undefined ? patch.relayUrl : currentConfig.relayUrl
      const nextToken =
        patch.pairingToken !== undefined ? patch.pairingToken : currentConfig.pairingToken
      const endpointChanged =
        nextGateway !== currentConfig.gatewayUrl || nextToken !== currentConfig.pairingToken
      const relayChanged = nextRelay !== currentConfig.relayUrl
      currentConfig.gatewayUrl = nextGateway
      currentConfig.relayUrl = nextRelay
      currentConfig.pairingToken = nextToken
      if (!endpointChanged) {
        if (relayChanged && state.status === 'unreachable' && !suspended) {
          void connect()
        }
        return
      }
      connectEpoch += 1
      clearRecovery()
      route = currentConfig.gatewayUrl
      replaceController()
      if (!currentConfig.pairingToken) {
        setState({ status: 'unpaired', reason: 'missing-token' })
        return
      }
      if (!suspended) {
        setState({ status: 'connecting' })
        void connect()
      }
    },
    dispose() {
      disposed = true
      connectEpoch += 1
      clearRecovery()
      for (const entry of subscriptions) {
        const wrapped = entry.bound.get(current)
        if (wrapped) current.off(entry.event as never, wrapped as never)
      }
      current.destroy()
    },
  }
}

function describe(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}
