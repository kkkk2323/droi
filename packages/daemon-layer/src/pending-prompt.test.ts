import { describe, expect, test } from 'vitest'
import {
  abortPendingPrompt,
  beginPendingPrompt,
  commitPendingPrompt,
  setPendingPrompt,
} from './pending-prompt'

describe('pendingPrompt delivery lifecycle', () => {
  test('stays stored on failed send so reconnect can retry, and deletes on commit', () => {
    const prompt = { text: 'hello', images: [] }
    setPendingPrompt('s1', prompt)

    const claimed = beginPendingPrompt('s1')
    expect(claimed).toEqual(prompt)
    // Second concurrent attempt while in flight is suppressed.
    expect(beginPendingPrompt('s1')).toBeNull()

    // Transport failed -> abort releases lock without losing the prompt.
    abortPendingPrompt('s1', claimed!)
    const retried = beginPendingPrompt('s1')
    expect(retried).toEqual(prompt)

    commitPendingPrompt('s1', retried!)
    expect(beginPendingPrompt('s1')).toBeNull()
  })
})
