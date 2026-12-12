// Parses ApplyPatch inputs (`*** Begin Patch`) and persisted ApplyPatch JSON
// results (unified diffs / multi-file changes) into file summaries and DiffLines
// so ApplyPatch displays with the same filename, +N / -M badges, and red/green
// diff view as Edit.
import type { DiffLine, DiffResult, SummaryPart } from './tool-calls'
import type { ToolCall } from './transcript'

const UPDATE_PREFIX = '*** Update File: '
const ADD_PREFIX = '*** Add File: '
const DELETE_PREFIX = '*** Delete File: '
const MOVE_PREFIX = '*** Move to: '
const UNIFIED_HUNK = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/

interface PatchFileEntry {
  op: 'update' | 'add' | 'delete'
  path: string
  moveTo?: string
  lines: DiffLine[]
}

export function isApplyPatchCall(call: ToolCall): boolean {
  const name = call.use.name.includes('___')
    ? call.use.name.slice(call.use.name.indexOf('___') + 3)
    : call.use.name
  if (name === 'ApplyPatch') return true
  const raw = call.use.input['input']
  return typeof raw === 'string' && raw.trimStart().startsWith('*** Begin Patch')
}

function patchInputOf(call: ToolCall): string {
  const input = call.use.input['input']
  if (typeof input === 'string') return input
  const patch = call.use.input['patch']
  return typeof patch === 'string' ? patch : ''
}

function formatEntryLabel(entry: PatchFileEntry): string {
  return entry.moveTo && entry.moveTo !== entry.path
    ? `${entry.path} → ${entry.moveTo}`
    : entry.path
}

function parsePatchFiles(patch: string): PatchFileEntry[] {
  const files: PatchFileEntry[] = []
  let cur: PatchFileEntry | null = null
  let inBody = false
  let addLineNo = 0

  const flush = () => {
    if (cur) {
      files.push(cur)
      cur = null
    }
  }

  for (const rawLine of patch.replace(/\r\n/g, '\n').split('\n')) {
    if (rawLine === '*** Begin Patch') continue
    if (rawLine === '*** End Patch') {
      flush()
      return files
    }
    if (rawLine.startsWith(UPDATE_PREFIX)) {
      flush()
      cur = { op: 'update', path: rawLine.slice(UPDATE_PREFIX.length).trim(), lines: [] }
      inBody = false
    } else if (rawLine.startsWith(ADD_PREFIX)) {
      flush()
      cur = { op: 'add', path: rawLine.slice(ADD_PREFIX.length).trim(), lines: [] }
      inBody = true
      addLineNo = 0
    } else if (rawLine.startsWith(DELETE_PREFIX)) {
      flush()
      cur = { op: 'delete', path: rawLine.slice(DELETE_PREFIX.length).trim(), lines: [] }
      inBody = false
    } else if (rawLine.startsWith(MOVE_PREFIX) && cur) {
      cur.moveTo = rawLine.slice(MOVE_PREFIX.length).trim()
    } else if (rawLine.startsWith('@@') && cur) {
      inBody = true
    } else if (rawLine === '*** End of File') {
      continue
    } else if (cur && inBody && rawLine.length > 0) {
      const prefix = rawLine[0]
      if (prefix === '+') {
        const newNo = cur.op === 'add' ? ++addLineNo : null
        cur.lines.push({ type: 'added', content: rawLine.slice(1), old: null, new: newNo })
      } else if (prefix === '-') {
        cur.lines.push({ type: 'removed', content: rawLine.slice(1), old: null, new: null })
      } else if (prefix === ' ') {
        cur.lines.push({ type: 'unchanged', content: rawLine.slice(1), old: null, new: null })
      }
    }
  }
  flush()
  return files
}

function truncateLabel(text: string, max: number): string {
  const line = text.split('\n')[0] ?? ''
  return line.length > max ? `${line.slice(0, max - 3)}…` : line
}

export function applyPatchSummaryParts(call: ToolCall): SummaryPart[] | null {
  if (!isApplyPatchCall(call)) return null
  const files = parsePatchFiles(patchInputOf(call))
  const first = files[0]
  if (!first) return null
  if (files.length === 1) {
    return [{ key: null, value: truncateLabel(formatEntryLabel(first), 120) }]
  }
  return [
    {
      key: null,
      value: `${truncateLabel(formatEntryLabel(first), 80)} (+${files.length - 1})`,
    },
  ]
}

export function applyPatchInputText(call: ToolCall): string | null {
  if (!isApplyPatchCall(call)) return null
  const files = parsePatchFiles(patchInputOf(call))
  if (files.length === 0) return null
  return files.map(formatEntryLabel).join('\n')
}

export function applyPatchPermissionSummary(input: Record<string, unknown>): string | null {
  const raw =
    typeof input['input'] === 'string'
      ? input['input']
      : typeof input['patch'] === 'string'
        ? input['patch']
        : ''
  if (!raw.trimStart().startsWith('*** Begin Patch')) return null
  const files = parsePatchFiles(raw)
  if (files.length === 0) return null
  return files.map(formatEntryLabel).join(', ')
}

function parseUnifiedDiffLines(unified: string): DiffLine[] {
  const lines: DiffLine[] = []
  let oldNo = 0
  let newNo = 0
  let inHunk = false
  for (const rawLine of unified.replace(/\r\n/g, '\n').split('\n')) {
    const match = UNIFIED_HUNK.exec(rawLine)
    if (match) {
      oldNo = Number(match[1])
      newNo = Number(match[2])
      inHunk = true
      continue
    }
    if (!inHunk || rawLine.startsWith('\\ No newline') || rawLine.length === 0) continue
    const prefix = rawLine[0]
    if (prefix === '+') {
      lines.push({ type: 'added', content: rawLine.slice(1), old: null, new: newNo++ })
    } else if (prefix === '-') {
      lines.push({ type: 'removed', content: rawLine.slice(1), old: oldNo++, new: null })
    } else if (prefix === ' ') {
      lines.push({ type: 'unchanged', content: rawLine.slice(1), old: oldNo++, new: newNo++ })
    }
  }
  return lines
}

function buildDiff(lines: DiffLine[]): DiffResult | null {
  if (lines.length === 0) return null
  let added = 0
  let removed = 0
  for (const line of lines) {
    if (line.type === 'added') added++
    else if (line.type === 'removed') removed++
  }
  return { lines, added, removed }
}

export function parseApplyPatchResult(text: string): DiffResult | null {
  if (!text.startsWith('{')) return null
  if (
    !text.includes('"diff"') &&
    !text.includes('"files"') &&
    !text.includes('"display_operation"')
  ) {
    return null
  }
  let parsed: unknown
  try {
    parsed = JSON.parse(text)
  } catch {
    return null
  }
  if (typeof parsed !== 'object' || parsed === null) return null
  const obj = parsed as {
    file_path?: unknown
    display_operation?: unknown
    diff?: unknown
    content?: unknown
    files?: unknown
  }
  interface FileEntry {
    file_path?: string
    display_operation?: string
    diff?: string
    content?: string
  }
  const entries: FileEntry[] = []
  if (Array.isArray(obj.files)) {
    for (const raw of obj.files) {
      if (typeof raw !== 'object' || raw === null) continue
      const f = raw as Record<string, unknown>
      entries.push({
        file_path: typeof f['file_path'] === 'string' ? f['file_path'] : undefined,
        display_operation:
          typeof f['display_operation'] === 'string' ? f['display_operation'] : undefined,
        diff: typeof f['diff'] === 'string' ? f['diff'] : undefined,
        content: typeof f['content'] === 'string' ? f['content'] : undefined,
      })
    }
  } else if (
    typeof obj.diff === 'string' ||
    (obj.display_operation === 'create' && typeof obj.content === 'string')
  ) {
    entries.push({
      file_path: typeof obj.file_path === 'string' ? obj.file_path : undefined,
      display_operation:
        typeof obj.display_operation === 'string' ? obj.display_operation : undefined,
      diff: typeof obj.diff === 'string' ? obj.diff : undefined,
      content: typeof obj.content === 'string' ? obj.content : undefined,
    })
  }
  if (entries.length === 0) return null

  const lines: DiffLine[] = []
  const multi = entries.length > 1
  for (const entry of entries) {
    let fileLines: DiffLine[] = []
    if (entry.diff) {
      fileLines = parseUnifiedDiffLines(entry.diff)
    } else if (entry.display_operation === 'create' && entry.content) {
      const clean = entry.content.replace(/\r\n/g, '\n')
      const trimmed = clean.endsWith('\n') ? clean.slice(0, -1) : clean
      fileLines = trimmed
        .split('\n')
        .map((content, idx) => ({ type: 'added', content, old: null, new: idx + 1 }))
    }
    if (fileLines.length === 0) continue
    if (multi && entry.file_path) {
      lines.push({ type: 'header', content: entry.file_path, old: null, new: null })
    }
    lines.push(...fileLines)
  }
  return buildDiff(lines)
}

export function applyPatchInputDiff(call: ToolCall): DiffResult | null {
  if (!isApplyPatchCall(call)) return null
  const files = parsePatchFiles(patchInputOf(call))
  if (files.length === 0) return null
  const lines: DiffLine[] = []
  const multi = files.length > 1
  for (const file of files) {
    if (file.lines.length === 0) continue
    if (multi && file.path) {
      lines.push({ type: 'header', content: formatEntryLabel(file), old: null, new: null })
    }
    lines.push(...file.lines)
  }
  return buildDiff(lines)
}
