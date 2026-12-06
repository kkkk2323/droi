import { describe, expect, test } from 'vitest'
import { takeQueuedMessage } from './use-queued-messages'

describe('takeQueuedMessage', () => {
  const sessionState = {
    getSessionManager: () => ({
      getQueuedMessages: () => [
        {
          requestId: 'req-1',
          kind: 'daemon_queued_end_of_loop',
          content: [{ type: 'text', text: 'run tests' }],
        },
      ],
    }),
  } as unknown as Parameters<typeof takeQueuedMessage>[1]

  test('returns null without handing text back when daemon delete fails (already consumed)', async () => {
    const content = await takeQueuedMessage(async () => false, sessionState, 's1', 'req-1')
    expect(content).toBeNull()
  })

  test('returns queued content when remove succeeds', async () => {
    const content = await takeQueuedMessage(async () => true, sessionState, 's1', 'req-1')
    expect(content).toEqual({ text: 'run tests', images: [] })
  })
})
