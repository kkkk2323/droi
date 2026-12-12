// Rich output in an assistant's reply: a `<json-render>` tag holding one line
// of JSON that describes a small tree of display components, or a
// `<droid-visualization>` tag holding an HTML/JS fragment. The Clients split
// the reply around these tags and draw each region with their own components
// or sandboxed web views. A tag inside a code fence or inline code span is
// text about the format, not output.

export interface RenderElement {
  type: string
  props: Record<string, unknown>
  children: string[]
}

export interface RenderSpec {
  root: string
  elements: Record<string, RenderElement>
}

export type ReplySegment =
  | { kind: 'markdown'; text: string }
  | { kind: 'render'; spec: RenderSpec }
  /** A `<json-render>` tag still open: the reply is streaming, or ended unclosed. */
  | { kind: 'pending'; raw: string }
  /** A complete `<droid-visualization>` HTML/JS fragment. */
  | { kind: 'visualization'; html: string; title?: string }
  /** A `<droid-visualization>` tag still streaming without its closing tag. */
  | { kind: 'visualization-pending'; raw: string; title?: string }

const OPEN = '<json-render>'
const CLOSE = '</json-render>'
const VIS_OPEN = '<droid-visualization>'
const VIS_CLOSE = '</droid-visualization>'
const FENCE = /^\s{0,3}(```|~~~)/

export function hasRenderTag(text: string): boolean {
  return text.includes(OPEN) || text.includes(VIS_OPEN)
}

export function hasVisualizationTag(text: string): boolean {
  return text.includes(VIS_OPEN)
}

function looksLikeVisualizationBody(inner: string): boolean {
  const trimmed = inner.trimStart()
  return trimmed.length === 0 || trimmed.startsWith('<')
}

export function splitReply(text: string): ReplySegment[] {
  if (!hasRenderTag(text)) return [{ kind: 'markdown', text }]
  const segments: ReplySegment[] = []
  let markdown: string[] = []
  let capturing: { kind: 'render' | 'visualization'; raw: string } | null = null
  let fence: string | null = null

  const flush = () => {
    const joined = markdown.join('\n')
    if (joined.trim()) segments.push({ kind: 'markdown', text: joined })
    markdown = []
  }
  const closeRender = (raw: string) => {
    flush()
    const spec = parseRenderSpec(raw)
    // What cannot be drawn is still shown, as the JSON it is.
    segments.push(
      spec
        ? { kind: 'render', spec }
        : { kind: 'markdown', text: '```json\n' + raw.trim() + '\n```' },
    )
  }
  const closeVisualization = (raw: string) => {
    flush()
    const html = raw.trim()
    const title = readVisualizationTitle(html)
    segments.push(title ? { kind: 'visualization', html, title } : { kind: 'visualization', html })
  }

  const lines = text.split('\n')
  for (let lineIdx = 0; lineIdx < lines.length; lineIdx++) {
    const whole = lines[lineIdx]!
    let line = whole
    if (capturing !== null) {
      const closeMarker = capturing.kind === 'visualization' ? VIS_CLOSE : CLOSE
      const end = line.indexOf(closeMarker)
      if (end < 0) {
        capturing.raw += '\n' + line
        continue
      }
      const full = capturing.raw + '\n' + line.slice(0, end)
      if (capturing.kind === 'visualization') closeVisualization(full)
      else closeRender(full)
      capturing = null
      line = line.slice(end + closeMarker.length)
      if (!line.trim()) continue
    }
    const marker = FENCE.exec(line)?.[1]
    if (marker) {
      if (fence === null) fence = marker
      else if (marker === fence) fence = null
      markdown.push(line)
      continue
    }
    if (fence !== null) {
      markdown.push(line)
      continue
    }
    for (;;) {
      const open = nextOpenTag(line)
      if (open === null) {
        if (line.trim() || line === whole) markdown.push(line)
        break
      }
      if (open.kind === 'visualization') {
        const after = line.slice(open.at + VIS_OPEN.length)
        let preview = after
        if (!preview.trim() && lineIdx + 1 < lines.length) {
          preview = lines.slice(lineIdx + 1).join('\n')
        }
        const previewClose = preview.indexOf(VIS_CLOSE)
        if (previewClose >= 0) preview = preview.slice(0, previewClose)
        if (!looksLikeVisualizationBody(preview)) {
          markdown.push(line.slice(0, open.at + VIS_OPEN.length))
          line = after
          if (!line) break
          continue
        }
        const before = line.slice(0, open.at)
        if (before.trim()) markdown.push(before)
        const end = after.indexOf(VIS_CLOSE)
        if (end < 0) {
          capturing = { kind: 'visualization', raw: after }
          break
        }
        closeVisualization(after.slice(0, end))
        line = after.slice(end + VIS_CLOSE.length)
        if (!line.trim()) break
        continue
      }
      const before = line.slice(0, open.at)
      if (before.trim()) markdown.push(before)
      const after = line.slice(open.at + OPEN.length)
      const end = after.indexOf(CLOSE)
      if (end < 0) {
        capturing = { kind: 'render', raw: after }
        break
      }
      closeRender(after.slice(0, end))
      line = after.slice(end + CLOSE.length)
      if (!line.trim()) break
    }
  }
  if (capturing !== null) {
    flush()
    if (capturing.kind === 'visualization') {
      const title = readVisualizationTitle(capturing.raw)
      segments.push(
        title
          ? { kind: 'visualization-pending', raw: capturing.raw, title }
          : { kind: 'visualization-pending', raw: capturing.raw },
      )
    } else {
      segments.push({ kind: 'pending', raw: capturing.raw })
    }
  }
  flush()
  return segments
}

/** Where the line's first tag opens; one inside an inline code span is text. */
function nextOpenTag(line: string): { at: number; kind: 'render' | 'visualization' } | null {
  const spans = codeSpans(line)
  let best: { at: number; kind: 'render' | 'visualization' } | null = null
  const search = (tag: string, kind: 'render' | 'visualization') => {
    for (let at = line.indexOf(tag); at >= 0; at = line.indexOf(tag, at + 1)) {
      if (!spans.some(([start, end]) => at > start && at < end)) {
        if (best === null || at < best.at) best = { at, kind }
        return
      }
    }
  }
  search(OPEN, 'render')
  search(VIS_OPEN, 'visualization')
  return best
}

const VIS_TITLE_PATTERN =
  /<([a-z][a-z0-9]*)\b[^>]*\bclass\s*=\s*["'][^"']*\bvis-title\b[^"']*["'][^>]*>([\s\S]*?)<\/\1\s*>/i

function decodeBasicEntities(s: string): string {
  return s
    .replace(/&amp;/g, '&')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#39;|&apos;/g, "'")
    .replace(/&nbsp;/g, ' ')
    .replace(/&#(\d+);/g, (_, code: string) => String.fromCodePoint(Number(code)))
    .replace(/&#x([0-9a-f]+);/gi, (_, hex: string) => String.fromCodePoint(parseInt(hex, 16)))
}

/** Plain text of a visualization fragment's first closed `vis-title` element. */
export function readVisualizationTitle(html: string): string | undefined {
  const markup = VIS_TITLE_PATTERN.exec(html)?.[2]
  if (markup === undefined) return undefined
  const title = decodeBasicEntities(markup.replace(/<[^<>]*>/g, ''))
    .replace(/\s+/g, ' ')
    .trim()
  return title || undefined
}

/** Remove `<droid-visualization>` regions while preserving surrounding Markdown prose. */
export function stripVisualizationTags(text: string): string {
  if (!hasVisualizationTag(text)) return text
  const pieces: string[] = []
  for (const segment of splitReply(text)) {
    if (segment.kind === 'markdown') {
      const trimmed = segment.text.trim()
      if (trimmed) pieces.push(trimmed)
    } else if (segment.kind === 'render') {
      pieces.push(OPEN + JSON.stringify(segment.spec) + CLOSE)
    } else if (segment.kind === 'pending') {
      pieces.push(OPEN + segment.raw)
    }
  }
  return pieces.join('\n\n')
}

/** The line's code spans: a backtick run up to the next run of the same length. */
function codeSpans(line: string): Array<[number, number]> {
  const spans: Array<[number, number]> = []
  let open: { at: number; length: number } | null = null
  for (const run of line.matchAll(/`+/g)) {
    if (open === null) open = { at: run.index, length: run[0].length }
    else if (run[0].length === open.length) {
      spans.push([open.at, run.index])
      open = null
    }
  }
  return spans
}

export function parseRenderSpec(raw: string): RenderSpec | null {
  let parsed: unknown
  try {
    parsed = JSON.parse(raw.trim())
  } catch {
    return null
  }
  if (!isObject(parsed)) return null
  const root = parsed['root']
  const elements = parsed['elements']
  if (typeof root !== 'string' || !isObject(elements)) return null
  const normalized: Record<string, RenderElement> = {}
  for (const [id, value] of Object.entries(elements)) {
    if (!isObject(value) || typeof value['type'] !== 'string') continue
    normalized[id] = {
      type: value['type'],
      props: isObject(value['props']) ? value['props'] : {},
      children: Array.isArray(value['children'])
        ? value['children'].filter((c): c is string => typeof c === 'string')
        : [],
    }
  }
  if (!normalized[root]) return null
  return { root, elements: normalized }
}

/**
 * The elements under `id` that exist, each drawn once: a spec that lists an
 * element twice, or loops back to an ancestor, still draws a finite tree.
 */
export function childrenOf(spec: RenderSpec, id: string, seen: ReadonlySet<string>): string[] {
  const element = spec.elements[id]
  if (!element) return []
  return element.children.filter((child) => spec.elements[child] && !seen.has(child))
}

// Prop readers: the model writes the props, so each takes what it can and
// falls back instead of throwing.

export function str(props: Record<string, unknown>, key: string): string {
  const value = props[key]
  if (typeof value === 'string') return value
  if (typeof value === 'number' || typeof value === 'boolean') return String(value)
  return ''
}

export function num(props: Record<string, unknown>, key: string): number | null {
  const value = props[key]
  if (typeof value === 'number' && Number.isFinite(value)) return value
  if (typeof value === 'string' && value.trim() && Number.isFinite(Number(value)))
    return Number(value)
  return null
}

export function records(
  props: Record<string, unknown>,
  key: string,
): Array<Record<string, unknown>> {
  const value = props[key]
  return Array.isArray(value) ? value.filter(isObject) : []
}

export function strings(props: Record<string, unknown>, key: string): string[] {
  const value = props[key]
  if (!Array.isArray(value)) return []
  return value.filter((v) => typeof v === 'string' || typeof v === 'number').map((v) => String(v))
}

export function numbers(props: Record<string, unknown>, key: string): number[] {
  const value = props[key]
  if (!Array.isArray(value)) return []
  return value.filter((v): v is number => typeof v === 'number' && Number.isFinite(v))
}

/** A cell's text: strings and numbers as they are, anything else as JSON. */
export function cell(value: unknown): string {
  if (value === null || value === undefined) return ''
  if (typeof value === 'string') return value
  if (typeof value === 'number' || typeof value === 'boolean') return String(value)
  return JSON.stringify(value)
}

/**
 * The meaning behind a colour or status name, so each Client draws it with
 * its own tokens. Colour carries status only; anything else reads as plain.
 */
export type Tone = 'default' | 'muted' | 'success' | 'warning' | 'error' | 'info'

const TONES: Record<string, Tone> = {
  success: 'success',
  ok: 'success',
  done: 'success',
  completed: 'success',
  green: 'success',
  warning: 'warning',
  warn: 'warning',
  pending: 'warning',
  yellow: 'warning',
  error: 'error',
  danger: 'error',
  failed: 'error',
  red: 'error',
  info: 'info',
  tip: 'info',
  note: 'info',
  blue: 'info',
  cyan: 'info',
  gray: 'muted',
  grey: 'muted',
  dim: 'muted',
  muted: 'muted',
  secondary: 'muted',
}

export function toneOf(name: string): Tone {
  return TONES[name.trim().toLowerCase()] ?? 'default'
}

/** A fraction for a bar, clamped to 0..1. */
export function fraction(value: number, max: number): number {
  if (!(max > 0)) return 0
  return Math.min(1, Math.max(0, value / max))
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}
