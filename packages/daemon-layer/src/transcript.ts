// Turn the SDK's flat message list into what the transcript renders: user
// turns, assistant turns whose tool calls carry their results, and nothing
// for bare tool-result messages, which only exist to complete a tool call.
import type { ContentBlock, FactoryDroidMessage } from '@factory/droid-sdk'

export type ToolUseBlock = Extract<ContentBlock, { type: 'tool_use' }>
export type ToolResultBlock = Extract<ContentBlock, { type: 'tool_result' }>

export interface ToolCall {
  use: ToolUseBlock
  result: ToolResultBlock | null
  /**
   * Set on a Script or Script-wait call: the calls its run made while this
   * call was the latest one watching it (see script-runs.ts).
   */
  nested?: ToolCall[]
}

export type TranscriptBlock =
  | { kind: 'text'; id: string; text: string }
  | { kind: 'image'; id: string; src: string }
  | { kind: 'thinking'; id: string; text: string; durationMs: number | undefined }
  /** A run of tool calls with nothing said in between; rendered as one cluster. */
  | { kind: 'tools'; id: string; calls: ToolCall[] }
  /** A Task call: work handed to a subagent, shown on its own (see subagents.ts). */
  | { kind: 'subagent'; id: string; call: ToolCall }

/** The tool that starts a subagent. */
export const TASK_TOOL = 'Task'

/** The tool that runs a program calling other tools, and the tools that wait on or manage such a run. */
export const SCRIPT_TOOL = 'Script'
export const WAIT_FOR_SCRIPT_TOOL = 'WaitForScript'
export const WAIT_FOR_TOOL = 'WaitFor'

/** Whether name is one of the tools that waits on or manages a Script run. */
export function isWaitTool(name: string): boolean {
  return name === WAIT_FOR_SCRIPT_TOOL || name === WAIT_FOR_TOOL
}

function stringInput(value: unknown): string | null {
  return typeof value === 'string' && value.trim() ? value.trim() : null
}

/**
 * The run a Script or wait call names: the Script's own tool use id or the raw
 * target id. With knownScriptRuns, a WaitFor binds only to a known Script run
 * (or strips `_<digits>` to one for a nested call <runId>_<n>); a Task id or
 * PID that merely ends in `_<digits>` stays unbound.
 */
export function scriptRunOf(
  use: ToolUseBlock,
  knownScriptRuns?: ReadonlySet<string>,
): string | null {
  if (use.scriptExecution) return null
  if (use.name === SCRIPT_TOOL) return use.id
  if (use.name === WAIT_FOR_SCRIPT_TOOL) {
    return stringInput(use.input['toolCallId']) ?? stringInput(use.input['id'])
  }
  if (use.name === WAIT_FOR_TOOL) {
    const id = stringInput(use.input['id']) ?? stringInput(use.input['toolCallId'])
    if (!id) return null
    if (!knownScriptRuns) return id
    if (knownScriptRuns.has(id)) return id
    const nested = /^(.+)_\d+$/.exec(id)
    if (nested && knownScriptRuns.has(nested[1]!)) return nested[1]!
    return null
  }
  return null
}

export interface TranscriptEntry {
  id: string
  role: 'user' | 'assistant'
  blocks: TranscriptBlock[]
  createdAt: number
  isError: boolean
}

export function buildTranscript(messages: readonly FactoryDroidMessage[]): TranscriptEntry[] {
  const results = new Map<string, ToolResultBlock>()
  for (const message of messages) {
    if (message.role !== 'tool') continue
    for (const block of message.content) {
      if (block.type === 'tool_result') results.set(block.toolUseId, block)
    }
  }

  // A call a Script made goes under the latest call watching its run, so the
  // calls a Script wait saw show where that wait sits in the turn.
  const watching = new Map<string, ToolCall>()
  const knownScriptRuns = new Set<string>()
  const entries: TranscriptEntry[] = []
  const lastMessage = messages[messages.length - 1]
  for (const message of messages) {
    // A user-only message is the Daemon telling the user something (a usage
    // limit, a model swap): a system message live, a user message once
    // loaded. It reads as the Droid's, as in Factory's own app.
    const role =
      message.visibility === 'user_only' && (message.role === 'system' || message.role === 'user')
        ? 'assistant'
        : message.role
    if (role !== 'user' && role !== 'assistant') continue
    if (message.isUserVisible === false) continue
    const blocks: TranscriptBlock[] = []
    message.content.forEach((block, index) => {
      const id = `${message.id}:${index}`
      switch (block.type) {
        case 'text': {
          let text = block.text
          if (role === 'assistant') {
            // The SDK does not mark a streaming block: only the very last one can be.
            const streaming = message === lastMessage && index === message.content.length - 1
            const split = leakedThinking(text, streaming)
            if (split.thinking)
              blocks.push({
                kind: 'thinking',
                id: `${id}:thinking`,
                text: split.thinking,
                durationMs: undefined,
              })
            text = split.reply
          }
          if (text) blocks.push({ kind: 'text', id, text })
          break
        }
        case 'image':
          if (block.source.type === 'base64')
            blocks.push({ kind: 'image', id, src: dataUrl(block.source) })
          break
        case 'thinking':
          if (block.thinking)
            blocks.push({
              kind: 'thinking',
              id,
              text: block.thinking,
              durationMs: block.durationMs,
            })
          break
        case 'tool_use': {
          const call: ToolCall = { use: block, result: results.get(block.id) ?? null }
          if (block.name === SCRIPT_TOOL && !block.scriptExecution) knownScriptRuns.add(block.id)
          const owner = block.scriptExecution
            ? watching.get(block.scriptExecution.outerToolUseId)
            : undefined
          if (owner) {
            owner.nested!.push(call)
            break
          }
          const run = scriptRunOf(block, knownScriptRuns)
          if (run) {
            call.nested = []
            watching.set(run, call)
          } else if (block.name === WAIT_FOR_SCRIPT_TOOL) {
            call.nested = []
          }
          if (block.name === TASK_TOOL) {
            blocks.push({ kind: 'subagent', id, call })
            break
          }
          const last = blocks[blocks.length - 1]
          if (last?.kind === 'tools') last.calls.push(call)
          else blocks.push({ kind: 'tools', id, calls: [call] })
          break
        }
        default:
          break
      }
    })
    // A user message with nothing to show is a record, not a turn: the
    // Daemon persists each hook run as one (`hookEventName`, no content), and
    // a message that was only a system reminder loses its text on the way.
    if (blocks.length === 0) continue
    const previous = entries[entries.length - 1]
    // One turn arrives as several assistant messages (reasoning, tool calls,
    // text); shown as one entry so nothing splits it. Tool runs join up too.
    if (role === 'assistant' && previous?.role === 'assistant') {
      for (const block of blocks) {
        const last = previous.blocks[previous.blocks.length - 1]
        if (block.kind === 'tools' && last?.kind === 'tools') last.calls.push(...block.calls)
        else previous.blocks.push(block)
      }
      previous.createdAt = message.createdAt
      previous.isError = previous.isError || message.isError === true
      continue
    }
    entries.push({
      id: message.id,
      role,
      blocks,
      createdAt: message.createdAt,
      isError: message.isError === true,
    })
  }
  return entries
}

const THINKING_OPEN = '<thinking>'
const THINKING_CLOSES = ['</thinking>', '</think>']

/**
 * A reply split into the reasoning a model wrote into it as
 * `<thinking>…</thinking>` instead of a thinking block, and the rest. Several
 * models do this now and then, most after droid turned their past reasoning
 * into tagged text on a provider switch. Only the start of the reply counts:
 * a tag further on is something the reply says. A tag not yet closed is
 * reasoning while the reply may still stream; otherwise where the reasoning
 * stops cannot be told, so it stays in the reply.
 */
function leakedThinking(text: string, streaming: boolean): { thinking: string; reply: string } {
  let s = text.trimStart()
  if (!s.startsWith(THINKING_OPEN)) {
    if (streaming && s && THINKING_OPEN.startsWith(s)) return { thinking: '', reply: '' }
    return { thinking: '', reply: text }
  }
  const parts: string[] = []
  let open = false
  while (s.startsWith(THINKING_OPEN)) {
    const body = s.slice(THINKING_OPEN.length)
    let end = -1
    let length = 0
    for (const close of THINKING_CLOSES) {
      const i = body.indexOf(close)
      if (i >= 0 && (end < 0 || i < end)) {
        end = i
        length = close.length
      }
    }
    if (end < 0) {
      if (!streaming) break
      end = body.length
      open = true
    }
    // Some models say the same reasoning several times over.
    const part = body.slice(0, end).trim()
    if (part && !parts.includes(part)) parts.push(part)
    s = body.slice(end + length).trimStart()
  }
  if (parts.length === 0) return { thinking: '', reply: open ? '' : text }
  return { thinking: parts.join('\n\n'), reply: s }
}

// The SDK hands out the same source object for an image on every read; the
// same string back keeps entries comparable without scanning megabytes.
const dataUrls = new WeakMap<object, string>()

function dataUrl(source: { mediaType: string; data: string }): string {
  let url = dataUrls.get(source)
  if (url === undefined) {
    url = `data:${source.mediaType};base64,${source.data}`
    dataUrls.set(source, url)
  }
  return url
}

function sameCalls(a: readonly ToolCall[], b: readonly ToolCall[]): boolean {
  return a.length === b.length && a.every((call, i) => sameCall(call, b[i]!))
}

function sameCall(a: ToolCall, b: ToolCall): boolean {
  if (a.use !== b.use || a.result !== b.result) return false
  if (!a.nested || !b.nested) return a.nested === b.nested
  return sameCalls(a.nested, b.nested)
}

function sameBlock(a: TranscriptBlock, b: TranscriptBlock): boolean {
  if (a.kind !== b.kind || a.id !== b.id) return false
  switch (a.kind) {
    case 'text':
      return a.text === (b as typeof a).text
    case 'image':
      return a.src === (b as typeof a).src
    case 'thinking':
      return a.text === (b as typeof a).text && a.durationMs === (b as typeof a).durationMs
    case 'tools':
      return sameCalls(a.calls, (b as typeof a).calls)
    case 'subagent':
      return sameCall(a.call, (b as typeof a).call)
  }
}

function sameEntry(a: TranscriptEntry, b: TranscriptEntry): boolean {
  return (
    a.role === b.role &&
    a.createdAt === b.createdAt &&
    a.isError === b.isError &&
    a.blocks.length === b.blocks.length &&
    a.blocks.every((block, i) => sameBlock(block, b.blocks[i]!))
  )
}

/**
 * A freshly built transcript that keeps the previous build's entry objects
 * wherever nothing changed, so rows can skip rendering. The SDK rebuilds every
 * message on each read; while a turn streams, only its last entry is new.
 */
export function reuseUnchanged(
  previous: readonly TranscriptEntry[],
  next: TranscriptEntry[],
): readonly TranscriptEntry[] {
  if (previous.length === 0) return next
  const byId = new Map(previous.map((entry) => [entry.id, entry]))
  let changed = previous.length !== next.length
  const entries = next.map((entry, i) => {
    const old = byId.get(entry.id)
    if (old && sameEntry(old, entry)) {
      if (previous[i] !== old) changed = true
      return old
    }
    changed = true
    return entry
  })
  return changed ? entries : previous
}

export function toolResultText(result: ToolResultBlock | null): string {
  if (!result) return ''
  const content: unknown = result.content
  if (typeof content === 'string') return content
  if (Array.isArray(content)) {
    return content
      .filter(
        (part: unknown): part is { text: unknown } =>
          typeof part === 'object' && part !== null && 'text' in part,
      )
      .map((part) => String(part.text))
      .join('\n')
  }
  return ''
}

/** The pictures a tool handed back (a Read of an image file, a screenshot), as data URLs. */
export function toolResultImages(result: ToolResultBlock | null): string[] {
  const content = result?.content
  if (!Array.isArray(content)) return []
  const images: string[] = []
  for (const part of content) {
    if (part.type === 'image' && part.source.type === 'base64') images.push(dataUrl(part.source))
  }
  return images
}

// Building a formatter is the slow part of toLocaleTimeString; a turn's
// timestamp renders every time its row mounts.
const TIME = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit' })
const DAY = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric' })

/** A turn's time, with the day in front when it was not today. */
export function formatTimestamp(ms: number, now = new Date()): string {
  const date = new Date(ms)
  const time = TIME.format(date)
  if (date.toDateString() === now.toDateString()) return time
  return `${DAY.format(date)} ${time}`
}

/** When a turn ended, and when the user's message that started it was sent. */
export interface TurnEnd {
  endedAt: number
  startedAt: number | null
}

/**
 * The assistant entries that close a turn, by id. A turn closes with a reply:
 * an assistant entry whose last block is text, followed by a user message.
 * One that stops on tool calls and is followed by a user message was steered
 * mid-turn, not closed; the turn goes on in the next entry. The last entry
 * closes once the Daemon rests, however it ends (cancelled, say).
 */
export function turnEnds(
  entries: readonly TranscriptEntry[],
  running: boolean,
): Map<string, TurnEnd> {
  const ends = new Map<string, TurnEnd>()
  let startedAt: number | null = null
  entries.forEach((entry, index) => {
    if (entry.role === 'user') {
      startedAt ??= entry.createdAt
      return
    }
    const next = entries[index + 1]
    const replied = entry.blocks[entry.blocks.length - 1]?.kind === 'text'
    const closes = next ? next.role === 'user' && replied : !running
    if (!closes) return
    ends.set(entry.id, { endedAt: entry.createdAt, startedAt })
    startedAt = null
  })
  return ends
}

/** `23:13`, or `23:13 · took 4m 12s` when the turn's start is known. */
export function formatTurnEnd(end: TurnEnd, now = new Date()): string {
  const time = formatTimestamp(end.endedAt, now)
  if (end.startedAt === null) return time
  const took = end.endedAt - end.startedAt
  return took >= 1_000 ? `${time} · took ${formatDuration(took)}` : time
}

/** `640 ms`, `12s`, `4m 12s`, `1h 03m`. */
export function formatDuration(ms: number): string {
  if (ms < 1_000) return `${Math.round(ms)} ms`
  const seconds = Math.round(ms / 1_000)
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`
  return `${Math.floor(minutes / 60)}h ${String(minutes % 60).padStart(2, '0')}m`
}

const WORKING_LABELS: Record<string, string> = {
  idle: '',
  thinking: 'Thinking',
  streaming_assistant_message: 'Responding',
  waiting_for_tool_confirmation: 'Waiting for your approval',
  executing_tool: 'Running a tool',
  compacting_conversation: 'Compacting',
}

/** What the activity row under the transcript says for a working state. */
export function workingLabel(workingState: string): string {
  return WORKING_LABELS[workingState] ?? workingState
}
