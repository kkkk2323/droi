import { describe, expect, test, vi } from 'vitest'
import { CompactionLog } from './compaction'

describe('CompactionLog', () => {
  test('a Session is pending from start to finish, then remembered as done where the user landed', () => {
    const log = new CompactionLog()
    const done = vi.fn()
    log.onDone(done)

    log.start('parent')
    expect(log.snapshot().pending.has('parent')).toBe(true)

    log.finish('parent', 'child', 12, 1000)
    const after = log.snapshot()
    expect(after.pending.has('parent')).toBe(false)
    expect(after.finished.get('child')).toEqual({ removedCount: 12, finishedAt: 1000 })
    expect(after.finished.has('parent')).toBe(false)
    expect(done).toHaveBeenCalledWith({
      sessionId: 'parent',
      shownIn: 'child',
      removedCount: 12,
      finishedAt: 1000,
    })
  })

  test('a failure clears pending without a done event', () => {
    const log = new CompactionLog()
    const done = vi.fn()
    log.onDone(done)
    log.start('s')
    log.fail('s')
    expect(log.snapshot().pending.size).toBe(0)
    expect(done).not.toHaveBeenCalled()
  })

  test('each change hands out a new snapshot and tells subscribers', () => {
    const log = new CompactionLog()
    const changed = vi.fn()
    const off = log.subscribe(changed)
    const before = log.snapshot()
    log.start('s')
    expect(log.snapshot()).not.toBe(before)
    expect(changed).toHaveBeenCalledTimes(1)
    off()
    log.fail('s')
    expect(changed).toHaveBeenCalledTimes(1)
  })

  test('stale runId from an earlier compaction cannot finish or fail a newer run', () => {
    const log = new CompactionLog()
    const run1 = log.start('s')
    const run2 = log.start('s')
    log.fail('s', run1)
    expect(log.snapshot().pending.has('s')).toBe(true)
    log.finish('s', 's', 3, 1000, run1)
    expect(log.snapshot().pending.has('s')).toBe(true)
    expect(log.snapshot().finished.has('s')).toBe(false)

    log.finish('s', 's', 5, 2000, run2)
    expect(log.snapshot().pending.has('s')).toBe(false)
    expect(log.snapshot().finished.get('s')).toEqual({ removedCount: 5, finishedAt: 2000 })
  })
})
