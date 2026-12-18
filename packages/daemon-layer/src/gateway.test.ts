import { expect, test } from 'vitest'
import {
  gatewayDaemonUrl,
  gatewayEndpoint,
  gatewayScratchUrl,
  gatewayWorkstreamUrl,
  GATEWAY_SCRATCH_PATH,
  GATEWAY_WORKSTREAM_FILES_PATH,
  GATEWAY_WORKSTREAM_FILE_PATH,
  GATEWAY_WORKSTREAM_TASKS_PATH,
} from './gateway'
import { createWorkstreamsGatewayClient, WorkstreamGatewayError } from './workstreams-client'

test("an endpoint goes after a Relay address's path, and on an origin as before", () => {
  const relay = 'https://relay.example.com/c/abcdefghijklmnop'
  expect(gatewayDaemonUrl(relay, 't')).toBe(
    'wss://relay.example.com/c/abcdefghijklmnop/daemon?token=t',
  )
  expect(gatewayDaemonUrl('http://192.168.1.2:41417', 't')).toBe(
    'ws://192.168.1.2:41417/daemon?token=t',
  )
  expect(gatewayScratchUrl(`${relay}/`, 't', GATEWAY_SCRATCH_PATH)).toBe(
    `${relay}/scratch-workspaces?token=t`,
  )
  expect(gatewayEndpoint('http://a:1/', '/meta').toString()).toBe('http://a:1/meta')
  expect(
    gatewayWorkstreamUrl(`${relay}/`, 't', GATEWAY_WORKSTREAM_TASKS_PATH, {
      id: 'ws-1',
      statuses: ['todo', 'in_progress'],
    }),
  ).toBe(`${relay}/workstreams/tasks?token=t&id=ws-1&status=todo%2Cin_progress`)
  expect(
    gatewayWorkstreamUrl('http://a:1', 't', GATEWAY_WORKSTREAM_FILES_PATH, {
      id: 'ws-1',
      prefix: 'notes/',
    }),
  ).toBe('http://a:1/workstreams/files?token=t&id=ws-1&prefix=notes%2F')
  expect(
    gatewayWorkstreamUrl('http://a:1', 't', GATEWAY_WORKSTREAM_FILE_PATH, {
      id: 'ws-1',
      path: 'plan.md',
    }),
  ).toBe('http://a:1/workstreams/file?token=t&id=ws-1&path=plan.md')
})

test('workstreams gateway client parses JSON and flags 404/409/503 errors', async () => {
  const client = (
    status: number,
    body: unknown,
  ): ReturnType<typeof createWorkstreamsGatewayClient> =>
    createWorkstreamsGatewayClient(
      { gatewayUrl: 'http://127.0.0.1:41417', pairingToken: 'tok' },
      (async () =>
        new Response(JSON.stringify(body), {
          status,
          headers: { 'Content-Type': 'application/json' },
        })) as typeof fetch,
    )

  const tasks = await client(200, [
    { id: 'TASK-1', title: 'Do', status: 'todo', version: 1, createdAt: '', updatedAt: '' },
  ]).listTasks('ws-1')
  expect(tasks[0]?.id).toBe('TASK-1')

  await expect(client(404, {}).listTasks('ws-1')).rejects.toMatchObject({
    status: 404,
    unsupported: true,
    conflict: false,
  })
  await expect(
    client(409, { error: 'agent_busy: running' }).archiveAgent('ws-1', 'a1', false),
  ).rejects.toSatisfy(
    (err: unknown) => err instanceof WorkstreamGatewayError && err.conflict && err.status === 409,
  )
  await expect(client(503, { error: 'elsewhere' }).list()).rejects.toMatchObject({
    status: 503,
    elsewhere: true,
  })
})

test('archiving a workstream names it in the query, where the Gateway reads it', async () => {
  const calls: { url: URL; init: RequestInit | undefined }[] = []
  const client = createWorkstreamsGatewayClient(
    { gatewayUrl: 'http://127.0.0.1:41417', pairingToken: 'tok' },
    (async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: new URL(String(input)), init })
      return new Response(JSON.stringify({ keptWorktrees: ['/wt/a1'] }), {
        headers: { 'Content-Type': 'application/json' },
      })
    }) as typeof fetch,
  )

  await expect(client.archive('ws-1')).resolves.toEqual({ keptWorktrees: ['/wt/a1'] })
  expect(calls).toHaveLength(1)
  expect(calls[0]?.url.pathname).toBe('/workstreams/archive')
  expect(calls[0]?.url.searchParams.get('id')).toBe('ws-1')
  expect(calls[0]?.url.searchParams.get('token')).toBe('tok')
  expect(calls[0]?.init?.method).toBe('POST')
})

test('experiments of a task are read by workstream and task', async () => {
  const calls: URL[] = []
  const answer = {
    experiments: [
      {
        id: 'E-01',
        path: 'experiments/TASK-1/E-01.json',
        title: 'Cache the graph',
        status: 'kept',
        metrics: [{ name: 'build_s', label: 'Build time', direction: 'min', value: 30, key: true }],
        costUsd: 0.42,
      },
    ],
    unreadable: [{ path: 'experiments/TASK-1/E-02.json', reason: 'it is not JSON' }],
  }
  const client = createWorkstreamsGatewayClient(
    { gatewayUrl: 'http://127.0.0.1:41417', pairingToken: 'tok' },
    (async (input: RequestInfo | URL) => {
      calls.push(new URL(String(input)))
      return new Response(JSON.stringify(answer), {
        headers: { 'Content-Type': 'application/json' },
      })
    }) as typeof fetch,
  )

  const found = await client.listExperiments('ws-1', 'TASK-1')
  expect(found.experiments[0]?.metrics[0]?.value).toBe(30)
  expect(found.unreadable[0]?.reason).toBe('it is not JSON')
  expect(calls[0]?.pathname).toBe('/workstreams/experiments')
  expect(calls[0]?.searchParams.get('id')).toBe('ws-1')
  expect(calls[0]?.searchParams.get('task')).toBe('TASK-1')

  const older = createWorkstreamsGatewayClient(
    { gatewayUrl: 'http://127.0.0.1:41417', pairingToken: 'tok' },
    (async () => new Response('', { status: 404 })) as typeof fetch,
  )
  await expect(older.listExperiments('ws-1', 'TASK-1')).rejects.toMatchObject({ unsupported: true })
})
