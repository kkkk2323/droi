// A Session opens with its most recent messages (LOADED_MESSAGE_LIMIT); the
// rest come a page at a time from `daemon.get_session_messages`, as the
// Factory App does it. The Daemon's cursor is a message id and the page holds
// the messages before it, newest first; the SDK merges them into the Session
// by id, so the transcript grows at the front.
import { LOCAL_MACHINE_ID, type DaemonSessionController } from '@factory/droid-sdk'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useDaemonConnection } from './connection-context'

export const OLDER_MESSAGES_PAGE = 100

type PageMessage = Awaited<
  ReturnType<DaemonSessionController['getSessionMessages']>
>['messages'][number]

export interface OlderMessages {
  isLoading: boolean
  error: string | null
  /** Brings the next page in; nothing when every message is loaded or a page is on its way. */
  load(): Promise<void>
  /**
   * Brings pages in until one holds the message, and says whether it is
   * loaded now. The pages land together, so a long way back renders once.
   */
  loadUntil(messageId: string): Promise<boolean>
}

export function useOlderMessages(sessionId: string): OlderMessages {
  const connection = useDaemonConnection()
  const { controller, sessionState } = connection
  const [loadingSession, setLoadingSession] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const loadingForRef = useRef<string | null>(null)
  const generationRef = useRef(0)

  useEffect(() => {
    const unsubscribe = connection.subscribe(() => {
      if (connection.getState().status !== 'connected') {
        generationRef.current += 1
        loadingForRef.current = null
        setLoadingSession(null)
      }
    })
    return () => {
      generationRef.current += 1
      loadingForRef.current = null
      unsubscribe()
    }
  }, [connection])

  const loadPages = useCallback(
    async (enough: (page: readonly PageMessage[]) => boolean): Promise<boolean> => {
      const manager = sessionState.getSessionManager(sessionId)
      let cursor = manager?.getMessages()[0]?.id
      if (!manager?.getHasOlderMessages() || !cursor || loadingForRef.current === sessionId) {
        return false
      }
      const myGen = ++generationRef.current
      loadingForRef.current = sessionId
      setLoadingSession(sessionId)
      setError(null)
      try {
        const pages: PageMessage[][] = []
        let hasMore = true
        let found = false
        while (cursor) {
          if (myGen !== generationRef.current) return false
          const page = await controller.getSessionMessages({
            sessionId,
            cursor,
            limit: OLDER_MESSAGES_PAGE,
          })
          if (myGen !== generationRef.current) return false
          pages.push(page.messages)
          hasMore = page.hasMore
          found = enough(page.messages)
          cursor = hasMore && !found ? (page.nextCursor ?? page.messages.at(-1)?.id) : undefined
        }
        // The SDK's merge clears the Session's state and restores its settings,
        // but not the Daemon's model list, which only load_session sends.
        const models = manager.getAvailableModels()
        sessionState.loadSession(sessionId, LOCAL_MACHINE_ID, pages.flat().reverse(), {
          hasOlderMessages: hasMore,
        })
        if (models) manager.getStore().setAvailableModels(models)
        return found
      } catch (cause) {
        if (myGen !== generationRef.current) return false
        setError(cause instanceof Error ? cause.message : String(cause))
        return false
      } finally {
        if (myGen === generationRef.current) {
          loadingForRef.current = null
          setLoadingSession(null)
        }
      }
    },
    [controller, sessionState, sessionId],
  )
  const load = useCallback(async () => {
    await loadPages(() => true)
  }, [loadPages])
  const loadUntil = useCallback(
    (messageId: string) => loadPages((page) => page.some((message) => message.id === messageId)),
    [loadPages],
  )
  return { isLoading: loadingSession === sessionId, error, load, loadUntil }
}
