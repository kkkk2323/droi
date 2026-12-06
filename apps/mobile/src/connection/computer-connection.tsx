// One connection, to the selected Paired Computer, through the shared daemon
// layer. A different computer, address or Pairing Token builds a new
// connection and a new QueryClient, so nothing of the last one carries over.
import { ConnectionProvider } from '@droi/daemon-layer/connection-context'
import { createDaemonConnection } from '@droi/daemon-layer/connection'
import { QueryClientProvider, useQuery } from '@tanstack/react-query'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { AppState } from 'react-native'
import { tokenKey, type PairedComputer } from '../computers/store'
import { keychain } from '../platform/keychain'
import { createQueryClient } from '../query-client'

export const PAIRING_TOKEN_QUERY = 'pairing-token'

export function ComputerConnection({
  computer,
  children,
}: {
  computer: PairedComputer
  children: ReactNode
}) {
  const token = useQuery({
    queryKey: [PAIRING_TOKEN_QUERY, computer.id],
    queryFn: () => keychain.get(tokenKey(computer.id)),
  })
  return (
    <Connected
      key={computer.id}
      address={computer.address}
      relay={computer.relay ?? null}
      token={token.data ?? null}
      tokenReady={!token.isPending}
    >
      {children}
    </Connected>
  )
}

function Connected({
  address,
  relay,
  token,
  tokenReady,
  children,
}: {
  address: string
  relay: string | null
  token: string | null
  tokenReady: boolean
  children: ReactNode
}) {
  // Connected is keyed on computer.id so one mount keeps the navigation stack
  // and QueryClient alive across Relay discovery and address/token updates.
  const [live] = useState(() => ({
    connection: createDaemonConnection({
      kind: 'remote',
      gatewayUrl: address,
      relayUrl: relay,
      pairingToken: token,
    }),
    queries: createQueryClient(),
  }))
  const started = useRef(false)
  const prev = useRef({ address, token })

  useEffect(() => {
    // iOS suspends a backgrounded app and its socket with it; let go on the
    // way out and reconnect on the way back rather than trust a dead socket.
    const appState = AppState.addEventListener('change', (next) => {
      if (next === 'background') live.connection.suspend()
      if (next === 'active') live.connection.resume()
    })
    return () => {
      appState.remove()
      live.connection.dispose()
      live.queries.clear()
    }
  }, [live])

  useEffect(() => {
    if (!tokenReady) return
    const endpointChanged = prev.current.address !== address || prev.current.token !== token
    prev.current = { address, token }
    if (!started.current) {
      started.current = true
      live.connection.updateConfig({ gatewayUrl: address, relayUrl: relay, pairingToken: token })
      if (!endpointChanged) live.connection.start()
      return
    }
    live.connection.updateConfig({ gatewayUrl: address, relayUrl: relay, pairingToken: token })
    if (endpointChanged) void live.queries.invalidateQueries()
  }, [live, address, relay, token, tokenReady])

  return (
    <QueryClientProvider client={live.queries}>
      <ConnectionProvider connection={live.connection}>{children}</ConnectionProvider>
    </QueryClientProvider>
  )
}
