import { describe, expect, test } from 'vitest'
import type { DaemonConnection } from './connection'
import {
  claimScratchFolder,
  closeDraftSession,
  createScratchFolder,
  discardUnclaimedScratches,
} from './use-draft-session'

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((r) => (resolve = r))
  return { promise, resolve }
}

function fakeConnection() {
  const trashed: string[] = []
  const creates: Array<ReturnType<typeof deferred<string>>> = []
  const connection = {
    scratch: {
      create: () => {
        const d = deferred<string>()
        creates.push(d)
        return d.promise
      },
      trash: async (path: string) => {
        trashed.push(path)
      },
      restore: async () => {},
    },
    controller: {
      closeSession: async () => {},
    },
    getState: () => ({ status: 'connected' }),
    subscribe: () => () => {},
  } as unknown as DaemonConnection
  return { connection, trashed, creates }
}

describe('scratch workspace lifecycle', () => {
  test('closing before scratch.create() resolves trashes the created folder immediately', async () => {
    const { connection, trashed, creates } = fakeConnection()
    const creating = createScratchFolder(connection)
    closeDraftSession(connection)
    creates[0]!.resolve('/tmp/scratch-early')
    expect(await creating).toBeNull()
    expect(trashed).toEqual(['/tmp/scratch-early'])
  })

  test('switching away from scratch trashes an unclaimed folder even before a draft opened', async () => {
    const { connection, trashed, creates } = fakeConnection()
    const creating = createScratchFolder(connection)
    creates[0]!.resolve('/tmp/scratch-unclaimed')
    expect(await creating).toBe('/tmp/scratch-unclaimed')
    discardUnclaimedScratches(connection)
    expect(trashed).toEqual(['/tmp/scratch-unclaimed'])
  })

  test('claiming a scratch folder prevents closeDraftSession from trashing it', async () => {
    const { connection, trashed, creates } = fakeConnection()
    const creating = createScratchFolder(connection)
    creates[0]!.resolve('/tmp/scratch-claimed')
    const path = await creating
    claimScratchFolder(connection, path!)
    closeDraftSession(connection)
    expect(trashed).toEqual([])
  })
})
