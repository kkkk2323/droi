// Workstreams (ADR 0036): the Host's orchestrator stays in the Session list,
// its agents leave it. The orchestrator's row counts them, its header lists
// them by whether they wait on the user, and an agent leads back to it.
import type { FakeDaemon } from '@droi/fake-daemon/fake-daemon'
import type { JsonRpcRequest } from '@droi/fake-daemon/protocol'
import {
  assistantMessage,
  session,
  userMessage,
  type SessionFixture,
} from '@droi/fake-daemon/scenario'
import { permissionTurn } from '@droi/fake-daemon/turns'
import {
  expect,
  inReadingOrder,
  openSessionList,
  pairPhone,
  pickSession,
  sheetsClosed,
  test,
} from './fixtures'

const repo = '/Users/dev/acme-pay'
const workstreamId = 'ws-payments'

const orchestrator = session(
  'Payments migration',
  repo,
  [
    userMessage('Move the payment service from REST to gRPC, one endpoint at a time.'),
    assistantMessage('I started two agents: one for the API, one for the clients.'),
  ],
  { tags: [{ name: 'droi.workstream', metadata: { workstreamId, role: 'orchestrator' } }] },
)

function agent(
  title: string,
  branch: string,
  messages = [userMessage(`[From orchestrator]\n${title}`)],
) {
  const path = `/Users/dev/.factory/worktrees/acme-pay-${branch}`
  return session(title, path, messages, {
    tags: [
      {
        name: 'droi.workstream',
        metadata: {
          workstreamId,
          role: 'agent',
          orchestratorId: orchestrator.sessionId,
          agentModel: 'glm-5.3-flash',
          agentReasoningEffort: 'high',
        },
      },
    ],
    worktree: { path, branch: `droi/${branch}`, lifecycle: 'persistent', repoRoot: repo },
  })
}

const api = agent('Port the charge endpoint', 'charge')
const clients = agent('Switch the web client', 'web-client')
const docs = agent('Write the migration notes', 'notes')
const retired: SessionFixture = {
  ...agent('Spike the proto layout', 'spike'),
  archivedAt: '2026-11-01T10:00:00.000Z',
}
const other = session('Fix the login bug', repo, [userMessage('Why does login fail?')])
// A run of one of Droi's own Automations, which leaves the list as the Daemon's runs do.
const run = session('Nightly triage', repo, [userMessage('Triage the new issues.')], {
  tags: [{ name: 'droi.automation', metadata: { automationId: 'nightly' } }],
})

test.use({
  scenario: {
    sessions: [orchestrator, api, clients, docs, retired, other, run],
    // What list_opened_sessions reports at connect; askPermission plays the waiting turn itself.
    opened: [
      { sessionId: api.sessionId, workingState: 'waiting_for_tool_confirmation' },
      { sessionId: clients.sessionId, workingState: 'streaming_assistant_message' },
    ],
  },
})

/**
 * The Host sends the agent a message and its turn stops on a permission
 * request, which a Client that loads the agent later gets with the load
 * (`pendingPermissions`).
 */
function askPermission(daemon: FakeDaemon) {
  void permissionTurn({
    command: 'go test ./payments/...',
    reply: 'The charge endpoint passes its tests.',
  })(
    { sessionId: api.sessionId, text: '[From orchestrator]\nRun the tests.' },
    { daemon, connectionId: 0 },
    { id: 'host-turn' } as unknown as JsonRpcRequest,
  )
}
test('the list shows the orchestrator with its counts, and not its agents', async ({
  page,
  fakeDaemon,
}) => {
  await pairPhone(page, fakeDaemon)
  askPermission(fakeDaemon)
  const list = await openSessionList(page)
  const row = list.getByRole('button', { name: /Payments migration/ })
  await expect(row.getByRole('img', { name: 'Workstream · 3 agents' })).toBeVisible()
  await expect(row.getByRole('status', { name: '1 waiting' })).toBeVisible()
  await expect(list.getByRole('button', { name: /Fix the login bug/ })).toBeVisible()
  for (const hidden of [api, clients, docs, retired, run]) {
    await expect(list.getByRole('button', { name: new RegExp(hidden.title) })).toHaveCount(0)
  }
})

test('the orchestrator lists its agents; one waiting is answered in its own Session', async ({
  page,
  fakeDaemon,
}) => {
  await pairPhone(page, fakeDaemon)
  askPermission(fakeDaemon)
  await pickSession(page, /Payments migration/)
  await page.getByRole('button', { name: '3 agents, 1 waiting on you' }).click()
  const sheet = page.getByRole('dialog', { name: 'Agents' })
  const group = (name: string) => sheet.getByRole('group', { name })
  await expect(group('Waiting on you').getByRole('button')).toHaveText([/Port the charge endpoint/])
  await expect(group('Working').getByRole('button')).toHaveText([/Switch the web client/])
  await expect(group('Idle').getByRole('button')).toHaveText([/Write the migration notes/])
  await expect(sheet.getByRole('button', { name: retired.title })).toHaveCount(0)

  await group('Waiting on you').getByRole('button', { name: api.title }).click()
  await sheetsClosed(page)
  const workstream = page.getByRole('navigation', { name: 'Workstream' })
  await expect(workstream.getByRole('heading', { name: api.title })).toBeVisible()
  const card = page.getByRole('group', { name: 'Permission request: Execute' })
  await expect(card).toContainText('go test ./payments/...')
  await card.getByRole('button', { name: 'Yes, allow' }).click()
  await expect(card).toHaveCount(0)
  await expect(page.getByRole('log', { name: 'Transcript' })).toContainText(
    'The charge endpoint passes its tests.',
  )

  // The way back leads to the orchestrator, now with nobody waiting.
  await workstream.getByRole('button', { name: 'Workstream: Payments migration' }).click()
  await expect(page.getByRole('navigation', { name: 'Workstream' })).toHaveCount(0)
  await expect(page.getByRole('heading', { name: orchestrator.title })).toBeVisible()
  await expect(page.getByRole('button', { name: '3 agents', exact: true })).toBeVisible()
})

test.describe('before the orchestrator starts any agent', () => {
  test.use({ scenario: { sessions: [orchestrator, other] } })

  test('its row and its Agents list say so', async ({ page, fakeDaemon }) => {
    await pairPhone(page, fakeDaemon)
    const list = await openSessionList(page)
    await expect(
      list
        .getByRole('button', { name: /Payments migration/ })
        .getByRole('img', { name: 'Workstream · 0 agents' }),
    ).toBeVisible()
    await pickSession(page, /Payments migration/)
    await page.getByRole('button', { name: '0 agents' }).click()
    await expect(page.getByRole('dialog', { name: 'Agents' })).toContainText(
      'No agents yet. The orchestrator starts them as it splits the work.',
    )
  })
})

test.describe('an orchestrator last used long ago', () => {
  const tenDaysAgo = Math.floor(Date.now() / 1000) - 10 * 24 * 60 * 60
  const quiet = { ...orchestrator, updatedAt: tenDaysAgo }
  const review = session('Review the release notes', repo, [userMessage('Read them.')])
  test.use({
    scenario: {
      sessions: [quiet, api, docs, other, review],
      opened: [{ sessionId: api.sessionId, workingState: 'waiting_for_tool_confirmation' }],
    },
  })

  test('comes first and stays in sight while an agent waits on you', async ({
    page,
    fakeDaemon,
  }) => {
    await pairPhone(page, fakeDaemon)
    const list = await openSessionList(page)
    const row = list.getByRole('button', { name: /Payments migration/ })
    await expect(row).toBeVisible()
    await expect(row.getByRole('status', { name: '1 waiting' })).toBeVisible()
    const rows = list.getByRole('group', { name: 'acme-pay' }).getByRole('button', {
      name: /Payments migration|Fix the login bug|Review the release notes/,
    })
    expect(await inReadingOrder(rows)).toEqual([
      expect.stringContaining('Payments migration'),
      expect.stringContaining('Review the release notes'),
      expect.stringContaining('Fix the login bug'),
    ])
  })

  test('in the time view it is in Right now, with its Workspace and its agents', async ({
    page,
    fakeDaemon,
  }) => {
    // The computer's list order, which the Fake Daemon's Gateway does not serve: by time.
    await page.route(
      (url) => url.pathname === '/session-list',
      (route) =>
        route.fulfill({
          headers: { 'access-control-allow-origin': '*' },
          json: {
            pinnedSessions: [],
            pinnedWorkspaces: [],
            workspaceOrder: [],
            sessionSort: '',
            sessionView: 'time',
          },
        }),
    )
    await pairPhone(page, fakeDaemon)
    const list = await openSessionList(page)
    const row = list
      .getByRole('group', { name: 'Right now' })
      .getByRole('button', { name: /Payments migration/ })
    await expect(row.getByRole('img', { name: 'In acme-pay' })).toBeVisible()
    await expect(row.getByRole('img', { name: 'Workstream · 2 agents' })).toBeVisible()
    await expect(row.getByRole('status', { name: '1 waiting' })).toBeVisible()
  })
})

test('the workstream sheet loads tasks and shared files and handles unsupported hosts', async ({
  page,
  fakeDaemon,
}) => {
  await page.route(
    (url) => url.pathname === '/workstreams/tasks',
    (route) =>
      route.fulfill({
        headers: { 'access-control-allow-origin': '*' },
        json: [
          {
            id: 'TASK-1',
            title: 'Implement charge handler',
            status: 'in_progress',
            stage: 'implement',
            links: [{ type: 'session_id', value: api.sessionId, label: api.title }],
            version: 1,
            createdAt: '2026-12-01T00:00:00Z',
            updatedAt: '2026-12-01T00:00:00Z',
          },
        ],
      }),
  )
  await page.route(
    (url) => url.pathname === '/workstreams/files',
    (route) =>
      route.fulfill({
        headers: { 'access-control-allow-origin': '*' },
        json: [{ path: 'plan.md', isDir: false, size: 12, modifiedAtMs: 1700000000000 }],
      }),
  )
  await page.route(
    (url) => url.pathname === '/workstreams/file',
    (route) =>
      route.fulfill({
        headers: { 'access-control-allow-origin': '*' },
        json: {
          path: 'plan.md',
          content: '# Payment Migration Plan\n',
          encoding: 'utf-8',
          size: 25,
          fingerprint: 'abc',
          modifiedAtMs: 1700000000000,
        },
      }),
  )

  await pairPhone(page, fakeDaemon)
  await pickSession(page, /Payments migration/)
  await page.getByRole('button', { name: /3 agents/ }).click()
  const dialog = page.getByRole('dialog', { name: 'Agents' })
  await expect(dialog).toBeVisible()

  await dialog.getByRole('tab', { name: 'Tasks' }).click()
  const tasksDialog = page.getByRole('dialog', { name: 'Tasks' })
  await expect(tasksDialog).toContainText('TASK-1')
  await expect(tasksDialog).toContainText('Implement charge handler')

  await tasksDialog.getByRole('tab', { name: 'Files' }).click()
  const filesDialog = page.getByRole('dialog', { name: 'Files' })
  await expect(filesDialog.getByRole('button', { name: 'plan.md' })).toBeVisible()
  await filesDialog.getByRole('button', { name: 'plan.md' }).click()
  await expect(filesDialog).toContainText('# Payment Migration Plan')
})

test('older gateways without /workstreams/tasks answer cleanly on mobile', async ({
  page,
  fakeDaemon,
}) => {
  await page.route(
    (url) => url.pathname === '/workstreams/tasks',
    (route) =>
      route.fulfill({
        status: 404,
        headers: { 'access-control-allow-origin': '*' },
        json: {},
      }),
  )
  await pairPhone(page, fakeDaemon)
  await pickSession(page, /Payments migration/)
  await page.getByRole('button', { name: /3 agents/ }).click()
  const dialog = page.getByRole('dialog', { name: 'Agents' })
  await dialog.getByRole('tab', { name: 'Tasks' }).click()
  await expect(page.getByRole('dialog', { name: 'Tasks' })).toContainText(
    'Not supported by this host.',
  )
})

test('tasks sheet renders linked experiments, opens experiment files, and handles older hosts', async ({
  page,
  fakeDaemon,
}) => {
  await page.route(
    (url) => url.pathname === '/workstreams/tasks',
    (route) =>
      route.fulfill({
        headers: { 'access-control-allow-origin': '*' },
        json: [
          {
            id: 'TASK-1',
            title: 'Cut checkout p95 latency',
            status: 'in_progress',
            stage: 'optimize',
            links: [
              { type: 'experiment', value: 'experiments/exp-000.json' },
              { type: 'experiment', value: 'experiments/exp-002.json' },
              { type: 'experiment', value: 'experiments/broken.json' },
            ],
            version: 1,
            createdAt: '2026-12-01T00:00:00Z',
            updatedAt: '2026-12-01T00:00:00Z',
          },
        ],
      }),
  )
  await page.route(
    (url) => url.pathname === '/workstreams/experiments',
    (route) =>
      route.fulfill({
        headers: { 'access-control-allow-origin': '*' },
        json: {
          experiments: [
            {
              id: 'EXP-002',
              path: 'experiments/exp-002.json',
              title: 'Batch price lookup',
              status: 'kept',
              rank: 1,
              costUsd: 0.35,
              metrics: [
                {
                  name: 'p95',
                  label: 'p95',
                  key: true,
                  direction: 'min',
                  unit: 'ms',
                  value: 290,
                  baseline: 420,
                  delta: -31,
                },
              ],
            },
            {
              id: 'EXP-000',
              path: 'experiments/exp-000.json',
              title: 'Baseline checkout',
              status: 'baseline',
              metrics: [
                {
                  name: 'p95',
                  label: 'p95',
                  key: true,
                  direction: 'min',
                  unit: 'ms',
                  value: 420,
                  baseline: 420,
                },
              ],
            },
          ],
          unreadable: [{ path: 'experiments/broken.json', reason: 'invalid JSON' }],
        },
      }),
  )
  await page.route(
    (url) => url.pathname === '/workstreams/file',
    (route) =>
      route.fulfill({
        headers: { 'access-control-allow-origin': '*' },
        json: {
          path: 'experiments/exp-002.json',
          content: '{"id":"EXP-002","title":"Batch price lookup"}',
          encoding: 'utf-8',
          size: 45,
          fingerprint: 'exp2',
          modifiedAtMs: 1700000000000,
        },
      }),
  )

  await pairPhone(page, fakeDaemon)
  await pickSession(page, /Payments migration/)
  await page.getByRole('button', { name: /3 agents/ }).click()
  const dialog = page.getByRole('dialog', { name: 'Agents' })
  await dialog.getByRole('tab', { name: 'Tasks' }).click()

  const tasksDialog = page.getByRole('dialog', { name: 'Tasks' })
  await expect(tasksDialog).toContainText('3 experiments')
  await expect(tasksDialog).toContainText('1 kept')
  await expect(tasksDialog).toContainText('Batch price lookup')
  await expect(tasksDialog).toContainText('290 ms')
  await expect(tasksDialog).toContainText('−31%')
  await expect(tasksDialog).toContainText('$0.35')
  await expect(tasksDialog).toContainText('1 linked file is not an experiment')

  // Click experiment row to preview its Shared Folder JSON, then return to Tasks.
  await tasksDialog.getByRole('listitem', { name: 'Experiment EXP-002, Kept #1' }).click()
  const filesDialog = page.getByRole('dialog', { name: 'Files' })
  await expect(filesDialog).toContainText('experiments/exp-002.json')
  await expect(filesDialog).toContainText('Batch price lookup')
  await filesDialog.getByRole('button', { name: 'Back to tasks' }).click()
  await expect(page.getByRole('dialog', { name: 'Tasks' })).toBeVisible()
})

test('new workstream sheet lets the user pick the Research starter', async ({
  page,
  fakeDaemon,
}) => {
  let sentBody: Record<string, unknown> | null = null
  await page.route(
    (url) => url.pathname === '/workstreams/create',
    async (route) => {
      sentBody = route.request().postDataJSON() as Record<string, unknown>
      await route.fulfill({
        headers: { 'access-control-allow-origin': '*' },
        json: {
          workstreamId: 'ws-research',
          orchestratorId: orchestrator.sessionId,
          starter: 'research',
        },
      })
    },
  )

  await pairPhone(page, fakeDaemon)
  await openSessionList(page)
  await page.getByRole('button', { name: 'New workstream' }).click()
  const dialog = page.getByRole('dialog', { name: 'New Workstream' })
  await dialog.getByLabel('Workstream name').fill('Optimize query planner')
  await dialog.getByRole('radio', { name: 'Research' }).click()
  await expect(dialog).toContainText('autoresearch')
  await dialog.getByRole('button', { name: 'Start' }).click()
  await expect
    .poll(() => sentBody)
    .toMatchObject({
      title: 'Optimize query planner',
      starter: 'research',
    })
})

test('tasks sheet lets the user change task status and handles 409 conflicts', async ({
  page,
  fakeDaemon,
}) => {
  let currentStatus = 'todo'
  let currentVersion = 1
  let conflictNext = false
  let lastUpdate: Record<string, unknown> | null = null

  await page.route(
    (url) => url.pathname === '/workstreams/tasks',
    (route) =>
      route.fulfill({
        headers: { 'access-control-allow-origin': '*' },
        json: [
          {
            id: 'TASK-1',
            title: 'Ship mobile status toggle',
            status: currentStatus,
            version: currentVersion,
            createdAt: '2026-12-01T00:00:00Z',
            updatedAt: '2026-12-01T00:00:00Z',
          },
        ],
      }),
  )
  await page.route(
    (url) => url.pathname === '/workstreams/task',
    async (route) => {
      const body = route.request().postDataJSON() as Record<string, unknown>
      lastUpdate = body
      if (conflictNext) {
        conflictNext = false
        currentVersion = 5
        await route.fulfill({
          status: 409,
          headers: { 'access-control-allow-origin': '*' },
          json: { code: 'revision_conflict', reason: 'stale version' },
        })
        return
      }
      currentStatus = String(body.status ?? currentStatus)
      currentVersion += 1
      await route.fulfill({
        headers: { 'access-control-allow-origin': '*' },
        json: {
          id: 'TASK-1',
          title: 'Ship mobile status toggle',
          status: currentStatus,
          version: currentVersion,
          createdAt: '2026-12-01T00:00:00Z',
          updatedAt: '2026-12-01T00:00:00Z',
        },
      })
    },
  )

  await pairPhone(page, fakeDaemon)
  await pickSession(page, /Payments migration/)
  await page.getByRole('button', { name: /3 agents/ }).click()
  const dialog = page.getByRole('dialog', { name: 'Agents' })
  await dialog.getByRole('tab', { name: 'Tasks' }).click()

  const tasksDialog = page.getByRole('dialog', { name: 'Tasks' })
  await tasksDialog.getByRole('button', { name: 'Change status of TASK-1' }).click()
  await tasksDialog.getByRole('radio', { name: 'Done' }).click()
  await expect
    .poll(() => lastUpdate)
    .toMatchObject({
      taskId: 'TASK-1',
      version: 1,
      status: 'done',
    })
  await expect(tasksDialog.getByRole('group', { name: 'Done' })).toContainText(
    'Ship mobile status toggle',
  )

  conflictNext = true
  await tasksDialog.getByRole('button', { name: 'Change status of TASK-1' }).click()
  await tasksDialog.getByRole('radio', { name: 'In progress' }).click()
  await expect(tasksDialog).toContainText(
    'This task changed elsewhere. Reloaded the latest version.',
  )
})

test('workstream sheet renders ledgers in the Ledger tab', async ({ page, fakeDaemon }) => {
  await page.route(
    (url) => url.pathname === '/workstreams/ledgers',
    (route) =>
      route.fulfill({
        headers: { 'access-control-allow-origin': '*' },
        json: {
          ledgers: [
            {
              id: 'pay',
              path: 'ledgers/pay.json',
              title: 'Payment gRPC migration',
              promised: true,
              progressEstimate: 0.65,
              status: 'Porting billing RPCs',
              summary: 'Checkout complete.',
              remainingWork: 'Cut over clients.',
              documents: [],
              efforts: [{ id: 'e1', title: 'Billing endpoints', agents: [] }],
              history: [],
            },
          ],
          unreadable: [],
        },
      }),
  )

  await pairPhone(page, fakeDaemon)
  await pickSession(page, /Payments migration/)
  await page.getByRole('button', { name: /3 agents/ }).click()
  const dialog = page.getByRole('dialog', { name: 'Agents' })
  await dialog.getByRole('tab', { name: 'Ledger' }).click()

  const ledgerDialog = page.getByRole('dialog', { name: 'Ledger' })
  await expect(ledgerDialog).toContainText('Payment gRPC migration')
  await expect(ledgerDialog).toContainText('65%')
  await expect(ledgerDialog).toContainText('Porting billing RPCs')
  await expect(ledgerDialog).toContainText('Billing endpoints')
})
