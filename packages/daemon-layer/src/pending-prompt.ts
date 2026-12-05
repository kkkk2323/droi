// The first message typed on the New session page travels to the Session
// view through here, since the Session does not exist until the Daemon
// answers and the view mounts on its own route.
import type { ImageAttachment } from './attachments'

export interface PendingPrompt {
  text: string
  images: ImageAttachment[]
}

const pending = new Map<string, PendingPrompt>()
const inFlight = new Set<string>()

export function setPendingPrompt(sessionId: string, prompt: PendingPrompt): void {
  inFlight.delete(sessionId)
  pending.set(sessionId, prompt)
}

/** Claims the pending prompt for sending without deleting it until delivery succeeds. */
export function beginPendingPrompt(sessionId: string): PendingPrompt | null {
  if (inFlight.has(sessionId)) return null
  const prompt = pending.get(sessionId) ?? null
  if (prompt) inFlight.add(sessionId)
  return prompt
}

/** Confirms delivery of a pending prompt so it will not be sent again. */
export function commitPendingPrompt(sessionId: string, prompt: PendingPrompt): void {
  inFlight.delete(sessionId)
  if (pending.get(sessionId) === prompt) pending.delete(sessionId)
}

/** Releases the in-flight lock after a failed send so a reconnect can retry it. */
export function abortPendingPrompt(sessionId: string, prompt: PendingPrompt): void {
  if (pending.get(sessionId) === prompt) inFlight.delete(sessionId)
}

/** Returns the queued message once, or null. */
export function takePendingPrompt(sessionId: string): PendingPrompt | null {
  const prompt = pending.get(sessionId) ?? null
  pending.delete(sessionId)
  inFlight.delete(sessionId)
  return prompt
}
