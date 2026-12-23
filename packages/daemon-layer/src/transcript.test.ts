import { describe, expect, test } from 'vitest'
import type { FactoryDroidMessage } from '@factory/droid-sdk'
import {
  buildTranscript,
  formatDuration,
  formatTurnEnd,
  isWaitTool,
  reuseUnchanged,
  scriptRunOf,
  toolResultImages,
  toolResultText,
  turnEnds,
  WAIT_FOR_SCRIPT_TOOL,
  WAIT_FOR_TOOL,
  type ToolUseBlock,
} from './transcript'

const message = (
  role: 'user' | 'assistant' | 'tool' | 'system',
  content: unknown[],
  extra: Partial<FactoryDroidMessage> = {},
): FactoryDroidMessage =>
  ({
    id: `${role}-${Math.random()}`,
    role,
    content,
    createdAt: 1,
    updatedAt: 1,
    ...extra,
  }) as FactoryDroidMessage

describe('buildTranscript', () => {
  test('attaches tool results to their tool calls and drops tool messages', () => {
    const entries = buildTranscript([
      message('user', [{ type: 'text', text: 'run it' }]),
      message('assistant', [
        { type: 'thinking', thinking: 'plan', durationMs: 42 },
        { type: 'tool_use', id: 'call-1', name: 'Execute', input: { command: 'ls' } },
      ]),
      message('tool', [{ type: 'tool_result', toolUseId: 'call-1', content: 'a\nb' }]),
      message('assistant', [{ type: 'text', text: 'done' }]),
    ])
    expect(entries.map((e) => e.role)).toEqual(['user', 'assistant'])
    const [, assistant] = entries
    expect(assistant!.blocks.map((b) => b.kind)).toEqual(['thinking', 'tools', 'text'])
    const tools = assistant!.blocks[1]
    if (tools?.kind !== 'tools') throw new Error('expected tools block')
    expect(toolResultText(tools.calls[0]!.result)).toBe('a\nb')
  })

  test('reasoning a model wrote into its reply as <thinking> tags reads as thinking', () => {
    const reply = (text: string) =>
      buildTranscript([message('assistant', [{ type: 'text', text }])])[0]?.blocks ?? []
    expect(reply('<thinking>\nCheck the process.\n</thinking>')).toEqual([
      {
        kind: 'thinking',
        id: expect.any(String),
        text: 'Check the process.',
        durationMs: undefined,
      },
    ])
    expect(
      reply('<thinking>same</thinking><thinking>same</thinking><thinking>more</think>\n\nDone'),
    ).toEqual([
      { kind: 'thinking', id: expect.any(String), text: 'same\n\nmore', durationMs: undefined },
      { kind: 'text', id: expect.any(String), text: 'Done' },
    ])
    // A tag later in the reply, or in a user's message, is what they say.
    expect(reply('Wrap it in `<thinking>` tags.').map((b) => b.kind)).toEqual(['text'])
    const user = buildTranscript([
      message('user', [{ type: 'text', text: '<thinking>x</thinking>' }]),
    ])
    expect(user[0]!.blocks.map((b) => b.kind)).toEqual(['text'])
  })

  test('an open <thinking> tag is reasoning only while the reply may stream', () => {
    const open = message('assistant', [{ type: 'text', text: '<thinking>still going' }])
    expect(buildTranscript([open])[0]!.blocks.map((b) => b.kind)).toEqual(['thinking'])
    const after = message('user', [{ type: 'text', text: 'next' }])
    expect(buildTranscript([open, after])[0]!.blocks).toEqual([
      { kind: 'text', id: expect.any(String), text: '<thinking>still going' },
    ])
    expect(buildTranscript([message('assistant', [{ type: 'text', text: '<thin' }])])).toEqual([])
  })

  test('inline images become image blocks with a data URL', () => {
    const entries = buildTranscript([
      message('user', [
        { type: 'text', text: 'see' },
        { type: 'image', source: { type: 'base64', mediaType: 'image/png', data: 'AAAA' } },
      ]),
    ])
    expect(entries[0]!.blocks).toEqual([
      { kind: 'text', id: expect.any(String), text: 'see' },
      { kind: 'image', id: expect.any(String), src: 'data:image/png;base64,AAAA' },
    ])
  })

  test('a Task call stands on its own and splits the tool run around it', () => {
    const entries = buildTranscript([
      message('assistant', [
        { type: 'tool_use', id: 'a', name: 'Read', input: {} },
        { type: 'tool_use', id: 't', name: 'Task', input: { subagent_type: 'explorer' } },
        { type: 'tool_use', id: 'b', name: 'Grep', input: {} },
      ]),
      message('tool', [{ type: 'tool_result', toolUseId: 't', content: 'report' }]),
    ])
    const blocks = entries[0]!.blocks
    expect(blocks.map((b) => b.kind)).toEqual(['tools', 'subagent', 'tools'])
    const task = blocks[1]
    if (task?.kind !== 'subagent') throw new Error('expected subagent block')
    expect(toolResultText(task.call.result)).toBe('report')
  })

  test("a Script's calls go under the latest call watching its run, in order", () => {
    const nested = (id: string, name: string) =>
      message('assistant', [
        {
          type: 'tool_use',
          id,
          name,
          input: {},
          scriptExecution: { runId: 'run', outerToolUseId: 'run' },
        },
      ])
    const entries = buildTranscript([
      message('user', [{ type: 'text', text: 'go' }]),
      message('assistant', [
        { type: 'tool_use', id: 'run', name: 'Script', input: { script: '' } },
        { type: 'tool_use', id: 'other', name: 'ToolSearch', input: {} },
      ]),
      nested('run-1', 'Read'),
      message('tool', [{ type: 'tool_result', toolUseId: 'run-1', content: 'text' }]),
      nested('run-3', 'Execute'),
      message('tool', [
        {
          type: 'tool_result',
          toolUseId: 'run',
          content: '{"toolCallId":"run","status":"running"}',
        },
      ]),
      message('assistant', [{ type: 'text', text: 'Still going; waiting.' }]),
      message('assistant', [
        { type: 'tool_use', id: 'wait', name: 'WaitForScript', input: { toolCallId: 'run' } },
      ]),
      nested('run-5', 'Execute'),
    ])
    expect(entries.map((e) => e.role)).toEqual(['user', 'assistant'])
    const blocks = entries[1]!.blocks
    expect(blocks.map((b) => b.kind)).toEqual(['tools', 'text', 'tools'])
    const [first, , second] = blocks
    if (first?.kind !== 'tools' || second?.kind !== 'tools') throw new Error('expected tools')
    expect(first.calls.map((c) => c.use.id)).toEqual(['run', 'other'])
    expect(first.calls[0]!.nested!.map((c) => c.use.id)).toEqual(['run-1', 'run-3'])
    expect(toolResultText(first.calls[0]!.nested![0]!.result)).toBe('text')
    expect(first.calls[1]!.nested).toBeUndefined()
    expect(second.calls.map((c) => c.use.id)).toEqual(['wait'])
    expect(second.calls[0]!.nested!.map((c) => c.use.id)).toEqual(['run-5'])
  })

  test('WaitFor binds to known Script runs, including nested <runId>_<n> targets', () => {
    const nested = (id: string, name: string, outer: string) =>
      message('assistant', [
        {
          type: 'tool_use',
          id,
          name,
          input: {},
          scriptExecution: { runId: outer, outerToolUseId: outer },
        },
      ])
    const entries = buildTranscript([
      message('user', [{ type: 'text', text: 'go' }]),
      message('assistant', [
        {
          type: 'tool_use',
          id: 'run_1',
          name: 'Script',
          input: { script: 'await tools.Read({})' },
        },
      ]),
      nested('run_1-1', 'Read', 'run_1'),
      message('assistant', [
        { type: 'tool_use', id: 'w1', name: WAIT_FOR_TOOL, input: { id: 'run_1', action: 'wait' } },
      ]),
      nested('run_1-2', 'Execute', 'run_1'),
      message('assistant', [
        {
          type: 'tool_use',
          id: 'w2',
          name: WAIT_FOR_TOOL,
          input: { id: 'run_1_0', action: 'wait' },
        },
      ]),
      nested('run_1-3', 'Grep', 'run_1'),
      message('assistant', [
        {
          type: 'tool_use',
          id: 'w3',
          name: WAIT_FOR_TOOL,
          input: { id: 'task_1', action: 'status' },
        },
      ]),
      nested('run_1-4', 'LS', 'run_1'),
    ])
    const blocks = entries.flatMap((entry) => entry.blocks)
    const calls = blocks.flatMap((block) => (block.kind === 'tools' ? block.calls : []))
    const script = calls.find((call) => call.use.id === 'run_1')
    const w1 = calls.find((call) => call.use.id === 'w1')
    const w2 = calls.find((call) => call.use.id === 'w2')
    const w3 = calls.find((call) => call.use.id === 'w3')
    expect(script?.nested?.map((call) => call.use.id)).toEqual(['run_1-1'])
    expect(w1?.nested?.map((call) => call.use.id)).toEqual(['run_1-2'])
    expect(w2?.nested?.map((call) => call.use.id)).toEqual(['run_1-3', 'run_1-4'])
    expect(w3?.nested).toBeUndefined()
  })

  test('scriptRunOf resolves WaitFor targets only against known Script runs', () => {
    const wait = {
      type: 'tool_use',
      id: 'w',
      name: WAIT_FOR_TOOL,
      input: { id: 'run-1' },
    } as ToolUseBlock
    const nested = { ...wait, input: { id: 'run-1_0' } } as ToolUseBlock
    const task = { ...wait, input: { id: 'task_1' } } as ToolUseBlock
    const legacy = {
      ...wait,
      name: WAIT_FOR_SCRIPT_TOOL,
      input: { toolCallId: 'run-1' },
    } as ToolUseBlock
    expect(scriptRunOf(wait)).toBe('run-1')
    expect(scriptRunOf(wait, new Set(['run-1']))).toBe('run-1')
    expect(scriptRunOf(nested, new Set(['run-1']))).toBe('run-1')
    expect(scriptRunOf(task, new Set(['run-1']))).toBeNull()
    expect(scriptRunOf(legacy, new Set())).toBe('run-1')
    expect(isWaitTool(WAIT_FOR_TOOL) && isWaitTool(WAIT_FOR_SCRIPT_TOOL)).toBe(true)
    expect(isWaitTool('Task')).toBe(false)
  })

  test("a Script's call whose run is not in the transcript stays a call of its own", () => {
    const entries = buildTranscript([
      message('assistant', [
        {
          type: 'tool_use',
          id: 'n',
          name: 'Read',
          input: {},
          scriptExecution: { runId: 'gone', outerToolUseId: 'gone' },
        },
      ]),
    ])
    const tools = entries[0]!.blocks[0]
    if (tools?.kind !== 'tools') throw new Error('expected tools')
    expect(tools.calls.map((c) => c.use.id)).toEqual(['n'])
  })

  test('consecutive tool calls form one cluster; text splits clusters', () => {
    const entries = buildTranscript([
      message('assistant', [
        { type: 'tool_use', id: 'a', name: 'Read', input: {} },
        { type: 'tool_use', id: 'b', name: 'Grep', input: {} },
        { type: 'text', text: 'found it' },
        { type: 'tool_use', id: 'c', name: 'Edit', input: {} },
      ]),
    ])
    const blocks = entries[0]!.blocks
    expect(blocks.map((b) => (b.kind === 'tools' ? b.calls.length : b.kind))).toEqual([
      2,
      'text',
      1,
    ])
  })

  test('consecutive assistant messages merge into one entry; a user turn splits them', () => {
    const entries = buildTranscript([
      message('assistant', [{ type: 'tool_use', id: 'a', name: 'Read', input: {} }], {
        createdAt: 1,
      }),
      message('assistant', [{ type: 'tool_use', id: 'b', name: 'Grep', input: {} }], {
        createdAt: 2,
      }),
      message('assistant', [{ type: 'text', text: 'done' }], { createdAt: 3 }),
      message('user', [{ type: 'text', text: 'thanks' }]),
      message('assistant', [{ type: 'text', text: 'welcome' }]),
    ])
    expect(entries.map((e) => e.role)).toEqual(['assistant', 'user', 'assistant'])
    const first = entries[0]!
    expect(first.blocks.map((b) => (b.kind === 'tools' ? b.calls.length : b.kind))).toEqual([
      2,
      'text',
    ])
    expect(first.createdAt).toBe(3)
  })

  test('skips empty messages and hidden messages', () => {
    const entries = buildTranscript([
      message('assistant', []),
      message('user', [{ type: 'text', text: 'hidden' }], { isUserVisible: false }),
      message('assistant', [{ type: 'text', text: '' }]),
      // The Daemon's record of a hook run: a user message with nothing in it.
      message('user', [], { hookEventName: 'UserPromptSubmit', hookStatus: 'completed' } as never),
    ])
    expect(entries).toEqual([])
  })

  test("the Daemon's user-only notices read as the Droid's, live (system) or loaded (user)", () => {
    for (const role of ['system', 'user'] as const) {
      const notice = () =>
        message(role, [{ type: 'text', text: "You've reached your usage limit." }], {
          visibility: 'user_only',
        } as never)
      const entries = buildTranscript([
        message('user', [{ type: 'text', text: 'hi' }]),
        message('user', [], {
          hookEventName: 'UserPromptSubmit',
          visibility: 'user_only',
        } as never),
        notice(),
        notice(),
      ])
      expect(entries.map((e) => e.role)).toEqual(['user', 'assistant'])
      expect(entries[1]!.blocks.map((b) => b.kind)).toEqual(['text', 'text'])
      expect(turnEnds(entries, false).has(entries[1]!.id)).toBe(true)
    }
    expect(buildTranscript([message('system', [{ type: 'text', text: 'x' }])])).toEqual([])
  })

  test("a hook record between two assistant messages does not split the assistant's entry", () => {
    const entries = buildTranscript([
      message('assistant', [{ type: 'tool_use', id: 'a', name: 'Read', input: {} }]),
      message('user', [], { hookEventName: 'UserPromptSubmit' } as never),
      message('assistant', [{ type: 'text', text: 'done' }]),
    ])
    expect(entries.map((e) => e.role)).toEqual(['assistant'])
  })

  test('tool results may be block arrays', () => {
    expect(
      toolResultText({
        type: 'tool_result',
        toolUseId: 'x',
        content: [{ type: 'text', text: 'hi' }],
      } as never),
    ).toBe('hi')
  })

  test('a tool result carries the pictures it handed back, the text without them', () => {
    const result = {
      type: 'tool_result',
      toolUseId: 'x',
      content: [
        { type: 'text', text: 'Image file: shot.png' },
        { type: 'image', source: { type: 'base64', mediaType: 'image/png', data: 'AAAA' } },
        { type: 'image', source: { type: 'url', url: 'https://example.com/a.png' } },
      ],
    } as never
    expect(toolResultText(result)).toBe('Image file: shot.png')
    expect(toolResultImages(result)).toEqual(['data:image/png;base64,AAAA'])
    expect(
      toolResultImages({ type: 'tool_result', toolUseId: 'x', content: 'x' } as never),
    ).toEqual([])
    expect(toolResultImages(null)).toEqual([])
  })
})

describe('turnEnds', () => {
  const at = (role: 'user' | 'assistant', createdAt: number, content: unknown[]) =>
    message(role, content, { createdAt, updatedAt: createdAt })
  const text = (t: string) => [{ type: 'text', text: t }]
  const tool = (id: string) => [{ type: 'tool_use', id, name: 'Read', input: {} }]

  test('a reply followed by a user message closes the turn, with the time since the prompt', () => {
    const entries = buildTranscript([
      at('user', 1_000, text('go')),
      at('assistant', 5_000, text('done')),
      at('user', 9_000, text('thanks')),
      at('assistant', 9_500, text('welcome')),
    ])
    const ends = turnEnds(entries, true)
    expect(ends.get(entries[1]!.id)).toEqual({ endedAt: 5_000, startedAt: 1_000 })
    // The last entry is still being written.
    expect(ends.has(entries[3]!.id)).toBe(false)
    expect(turnEnds(entries, false).get(entries[3]!.id)).toEqual({
      endedAt: 9_500,
      startedAt: 9_000,
    })
  })

  test('a user message that steers a turn in progress does not close it', () => {
    const entries = buildTranscript([
      at('user', 1_000, text('go')),
      at('assistant', 2_000, tool('a')),
      at('user', 3_000, text('also check b')),
      at('assistant', 8_000, [...tool('b'), ...text('both done')]),
    ])
    const ends = turnEnds(entries, false)
    expect(ends.has(entries[1]!.id)).toBe(false)
    // The turn's duration counts from the prompt that started it.
    expect(ends.get(entries[3]!.id)).toEqual({ endedAt: 8_000, startedAt: 1_000 })
  })

  test('the last entry closes once the Daemon rests, even on tool calls', () => {
    const entries = buildTranscript([
      at('user', 1_000, text('go')),
      at('assistant', 2_000, tool('a')),
    ])
    expect(turnEnds(entries, true).size).toBe(0)
    expect(turnEnds(entries, false).get(entries[1]!.id)).toEqual({
      endedAt: 2_000,
      startedAt: 1_000,
    })
  })

  test('a turn with no prompt before it has a time but no duration', () => {
    const entries = buildTranscript([at('assistant', 2_000, text('hi'))])
    expect(turnEnds(entries, false).get(entries[0]!.id)).toEqual({
      endedAt: 2_000,
      startedAt: null,
    })
  })
})

describe('formatTurnEnd', () => {
  const now = new Date(2026, 8, 29, 23, 30)
  const endedAt = new Date(2026, 8, 29, 23, 13).getTime()

  // The clock time follows the locale (23:13 or 11:13 PM).
  const time = String.raw`^\d{1,2}:13(?: PM)?`

  test('the time alone without a start, or when the turn took under a second', () => {
    expect(formatTurnEnd({ endedAt, startedAt: null }, now)).toMatch(new RegExp(`${time}$`))
    expect(formatTurnEnd({ endedAt, startedAt: endedAt - 400 }, now)).not.toContain('took')
  })

  test('the time and the duration', () => {
    expect(formatTurnEnd({ endedAt, startedAt: endedAt - 252_000 }, now)).toMatch(
      new RegExp(`${time} · took 4m 12s$`),
    )
  })
})

describe('formatDuration', () => {
  test('picks the unit for the size', () => {
    expect(formatDuration(640)).toBe('640 ms')
    expect(formatDuration(12_400)).toBe('12s')
    expect(formatDuration(252_000)).toBe('4m 12s')
    expect(formatDuration(3_780_000)).toBe('1h 03m')
  })
})

describe('reuseUnchanged', () => {
  // The SDK copies every message on each read but keeps the blocks inside.
  const copies = (messages: FactoryDroidMessage[]) => messages.map((m) => ({ ...m }))
  const use = { type: 'tool_use', id: 'call-1', name: 'Read', input: {} }
  const image = { type: 'image', source: { type: 'base64', mediaType: 'image/png', data: 'AAAA' } }
  const asked = message('user', [{ type: 'text', text: 'look' }, image])
  const reading = message('assistant', [use])
  const answered = message('tool', [{ type: 'tool_result', toolUseId: 'call-1', content: 'x' }])

  test('keeps every entry, and the list, when nothing changed', () => {
    const first = buildTranscript([asked, reading, answered])
    const again = reuseUnchanged(first, buildTranscript(copies([asked, reading, answered])))
    expect(again).toBe(first)
  })

  test('replaces only the entry that changed', () => {
    const first = buildTranscript([asked, reading])
    const next = reuseUnchanged(first, buildTranscript(copies([asked, reading, answered])))
    expect(next).not.toBe(first)
    expect(next[0]).toBe(first[0])
    expect(next[1]).not.toBe(first[1])
  })

  test('a streamed text keeps earlier entries and renews the growing one', () => {
    const reply = (text: string) => message('assistant', [{ type: 'text', text }], { id: 'reply' })
    const first = buildTranscript([asked, reply('Hel')])
    const next = reuseUnchanged(first, buildTranscript([asked, reply('Hello')]))
    expect(next[0]).toBe(first[0])
    expect(next[1]).not.toBe(first[1])
    expect(next[1]!.blocks[0]).toMatchObject({ text: 'Hello' })
  })
})
