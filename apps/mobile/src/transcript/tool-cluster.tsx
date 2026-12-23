// A run of tool calls as one quiet cluster, like the web Client's: a header
// that folds the list, and rows with a success or failure mark that open to
// the input and the result (a line diff for Edit and Create).
import {
  clusterLabel,
  readToolResult,
  toolDisplayName,
  toolInputText,
  toolSummary,
  toolSummaryParts,
  truncateLines,
} from '@droi/daemon-layer/tool-calls'
import { isScriptCall } from '@droi/daemon-layer/script-runs'
import type { ToolCall } from '@droi/daemon-layer/transcript'
import type { DiffLine } from '@droi/daemon-layer/tool-calls'
import {
  BookOpen,
  Check,
  ChevronRight,
  CircleX,
  FileEdit,
  FilePlus,
  FileText,
  FolderSearch,
  Globe,
  Plug,
  Search,
  Terminal,
  Wrench,
  type LucideIcon,
} from 'lucide-react-native'
import { Image, Pressable, ScrollView, StyleSheet, View } from 'react-native'
import { Spinner } from '../ui/activity'
import { Text } from '../ui/primitives'
import { fonts, radius, space } from '../ui/theme'
import { useColors } from '../ui/use-colors'
import { Folded, useFold } from './fold'
import { ScriptGroup } from './script-run'

const ICONS: Record<string, LucideIcon> = {
  Execute: Terminal,
  Read: FileText,
  Edit: FileEdit,
  Create: FilePlus,
  ApplyPatch: FileEdit,
  Grep: Search,
  Glob: FolderSearch,
  LS: FolderSearch,
  FetchUrl: Globe,
  WebSearch: Globe,
  Skill: BookOpen,
}

const RESULT_PREVIEW_LINES = 40

export function ToolCluster({ calls }: { calls: ToolCall[] }) {
  const colors = useColors()
  const fold = useFold(true)
  const { label, pending } = clusterLabel(calls)
  return (
    <View>
      <Pressable
        role="button"
        aria-expanded={fold.open}
        onPress={fold.toggle}
        style={styles.clusterHeader}
      >
        {pending ? <Spinner size={12} color={colors.mutedForeground} /> : null}
        <Text tone="muted" size="xs" weight="medium">
          {label}
        </Text>
        <ChevronRight
          size={12}
          color={colors.mutedForeground}
          style={{ transform: [{ rotate: fold.open ? '90deg' : '0deg' }] }}
        />
      </Pressable>
      <Folded fold={fold}>
        <View style={[styles.rows, { borderLeftColor: colors.border }]}>
          {calls.map((call) =>
            isScriptCall(call) ? (
              <ScriptGroup key={call.use.id} call={call}>
                {(call.nested ?? []).map((inner) => (
                  <ToolRow key={inner.use.id} call={inner} />
                ))}
              </ScriptGroup>
            ) : (
              <ToolRow key={call.use.id} call={call} />
            ),
          )}
        </View>
      </Folded>
    </View>
  )
}

function ToolRow({ call }: { call: ToolCall }) {
  const colors = useColors()
  const fold = useFold()
  const name = toolDisplayName(call.use.name)
  const Icon = ICONS[call.use.name] ?? (name.server ? Plug : Wrench)
  const summary = toolSummary(call)
  const parts = toolSummaryParts(call)
  const { text, images, pending, isError, diff, status } = readToolResult(call)
  const tint = isError ? colors.destructiveForeground : colors.mutedForeground
  return (
    <View>
      <Pressable
        role="button"
        aria-label={`${call.use.name}: ${summary}`}
        aria-expanded={fold.open}
        onPress={fold.toggle}
        style={({ pressed }) => [styles.row, pressed ? { backgroundColor: colors.muted } : null]}
      >
        <Icon size={14} color={tint} strokeWidth={1.75} />
        {name.server ? (
          <Text tone="muted" size="xs">
            {name.server}
          </Text>
        ) : null}
        <Text
          size="sm"
          weight="medium"
          style={isError ? { color: colors.destructiveForeground } : null}
        >
          {name.tool}
        </Text>
        {/* A key reads in the UI face, its value in mono, so the two tell apart in one colour. */}
        <Text tone="muted" size="xs" mono numberOfLines={1} style={styles.summary}>
          {parts.map((part, index) => (
            <Text key={part.key ?? index} tone="muted" size="xs" mono>
              {index > 0 ? ' · ' : ''}
              {part.key ? (
                <Text tone="muted" size="xs">
                  {part.key}:{' '}
                </Text>
              ) : null}
              {part.value}
            </Text>
          ))}
        </Text>
        {diff ? (
          <Text size="xs" mono>
            <Text size="xs" mono style={{ color: colors.success }}>
              +{diff.added}
            </Text>{' '}
            <Text size="xs" mono style={{ color: colors.destructiveForeground }}>
              −{diff.removed}
            </Text>
          </Text>
        ) : null}
        {pending ? (
          <View role="status" aria-label="Running">
            <Spinner size={14} color={colors.mutedForeground} />
          </View>
        ) : isError ? (
          <View role="img" aria-label="Failed">
            <CircleX size={14} color={colors.destructiveForeground} strokeWidth={2} />
          </View>
        ) : (
          <View role="img" aria-label="Succeeded">
            <Check size={14} color={colors.success} strokeWidth={2} />
          </View>
        )}
      </Pressable>
      <Folded fold={fold}>
        <View
          role="region"
          aria-label={`${call.use.name} details`}
          style={[styles.detail, { borderColor: colors.border, backgroundColor: colors.card }]}
        >
          <Text selectable size="xs" mono style={styles.detailText}>
            {toolInputText(call)}
          </Text>
          {diff ? (
            <DiffView lines={diff.lines} />
          ) : status ? (
            <Text
              size="xs"
              mono
              style={[
                styles.detailText,
                { color: status.success ? colors.success : colors.destructiveForeground },
              ]}
            >
              {status.message ?? (status.success ? 'Succeeded' : 'Failed')}
            </Text>
          ) : text ? (
            <Text
              selectable
              size="xs"
              mono
              style={[
                styles.detailText,
                { color: isError ? colors.destructiveForeground : colors.mutedForeground },
              ]}
            >
              {truncateLines(text, RESULT_PREVIEW_LINES)}
            </Text>
          ) : null}
          {images.map((src) => (
            // A fixed height, so the fold's measured size holds once the picture decodes.
            <Image
              key={src}
              source={{ uri: src }}
              alt={`Picture from ${call.use.name}`}
              accessibilityLabel={`Picture from ${call.use.name}`}
              resizeMode="contain"
              style={[styles.picture, { borderColor: colors.border }]}
            />
          ))}
        </View>
      </Folded>
    </View>
  )
}

function DiffView({ lines }: { lines: DiffLine[] }) {
  const colors = useColors()
  const width = String(Math.max(1, ...lines.map((l) => Math.max(l.old ?? 0, l.new ?? 0)))).length
  const pad = (n: number | null) => String(n ?? '').padStart(width, ' ')
  return (
    <ScrollView horizontal showsHorizontalScrollIndicator={false}>
      <View role="group" aria-label="Diff" style={styles.diff}>
        {lines.map((line, index) =>
          line.type === 'header' ? (
            <View
              key={`header:${index}:${line.content}`}
              style={[
                styles.diffHeader,
                { backgroundColor: colors.muted, borderColor: colors.border },
              ]}
            >
              <Text size="xs" mono tone="muted" weight="medium">
                {line.content}
              </Text>
            </View>
          ) : (
            <View
              key={`${line.type}:${line.old ?? ''}:${line.new ?? ''}:${index}`}
              role="none"
              aria-label={`${line.type === 'added' ? 'Added' : line.type === 'removed' ? 'Removed' : 'Unchanged'}: ${line.content}`}
              style={[
                styles.diffLine,
                line.type === 'added'
                  ? { backgroundColor: colors.addedBackground }
                  : line.type === 'removed'
                    ? { backgroundColor: colors.removedBackground }
                    : null,
              ]}
            >
              <Text size="xs" mono tone="muted" style={styles.gutter}>
                {pad(line.old)} {pad(line.new)}
              </Text>
              <Text size="xs" mono style={styles.sign}>
                {line.type === 'added' ? '+' : line.type === 'removed' ? '−' : ' '}
              </Text>
              <Text size="xs" mono style={{ fontFamily: fonts.mono }}>
                {line.content}
              </Text>
            </View>
          ),
        )}
      </View>
    </ScrollView>
  )
}

const styles = StyleSheet.create({
  clusterHeader: { flexDirection: 'row', alignItems: 'center', gap: space.sm, minHeight: 44 },
  rows: { borderLeftWidth: 1, marginLeft: space.xs, paddingLeft: space.sm },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: space.sm,
    minHeight: 44,
    borderRadius: radius.md,
    paddingHorizontal: space.xs,
  },
  summary: { flex: 1 },
  detail: {
    borderWidth: 1,
    borderRadius: radius.lg,
    marginVertical: space.xs,
    overflow: 'hidden',
  },
  detailText: { padding: space.sm, lineHeight: 18 },
  picture: {
    height: 220,
    marginHorizontal: space.sm,
    marginBottom: space.sm,
    borderWidth: 1,
    borderRadius: radius.xl,
  },
  diff: { paddingBottom: space.xs },
  diffHeader: {
    paddingHorizontal: space.sm,
    paddingVertical: 3,
    borderTopWidth: 1,
    borderBottomWidth: 1,
  },
  diffLine: { flexDirection: 'row', paddingRight: space.md },
  gutter: { paddingHorizontal: space.sm, opacity: 0.6 },
  sign: { width: 14 },
})
