// The Experiments a Workstream task links (ADR 0043): sorting, formatting and
// standing rules shared with the desktop app.
import type { WorkstreamExperiment, WorkstreamExperimentMetric, WorkstreamTask } from './gateway'

export const EXPERIMENT_LINK_TYPE = 'experiment'

export function experimentLinksCount(task: Pick<WorkstreamTask, 'links'>): number {
  let count = 0
  for (const link of task.links ?? []) {
    if (link.type === EXPERIMENT_LINK_TYPE) count += 1
  }
  return count
}

export function experimentStatusTitle(status: string): string {
  switch (status) {
    case 'baseline':
      return 'Baseline'
    case 'kept':
      return 'Kept'
    case 'running':
      return 'Running'
    case 'queued':
      return 'Queued'
    case 'discarded':
      return 'Discarded'
    default:
      return status
  }
}

function experimentPlace(status: string): number {
  switch (status) {
    case 'baseline':
      return 0
    case 'kept':
      return 1
    case 'running':
      return 2
    case 'queued':
      return 3
    case 'discarded':
      return 5
    default:
      return 4
  }
}

/** Order Experiments as a reader scans them: baseline, kept by rank, running, queued, discarded. */
export function sortedExperiments(list: readonly WorkstreamExperiment[]): WorkstreamExperiment[] {
  return [...list].sort((a, b) => {
    const placeDiff = experimentPlace(a.status) - experimentPlace(b.status)
    if (placeDiff !== 0) return placeDiff
    const rankA = a.rank ?? Number.MAX_SAFE_INTEGER
    const rankB = b.rank ?? Number.MAX_SAFE_INTEGER
    if (rankA !== rankB) return rankA - rankB
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
  })
}

export function metricNumber(value: number, decimals?: number): string {
  if (decimals !== undefined) {
    return value.toFixed(Math.min(Math.max(0, Math.trunc(decimals)), 6))
  }
  if (value !== 0 && Math.abs(value) < 0.01) {
    return Number(value.toPrecision(3)).toString()
  }
  const fixed = value.toFixed(2)
  return fixed.includes('.') ? fixed.replace(/\.?0+$/, '') : fixed
}

export function metricValue(
  metric: Pick<WorkstreamExperimentMetric, 'unit' | 'decimals'>,
  value: number | undefined,
): string {
  if (value === undefined) return ''
  const formatted = metricNumber(value, metric.decimals)
  const unit = (metric.unit ?? '').toLowerCase()
  if (unit === 'usd') {
    return formatted.startsWith('-') ? `−$${formatted.slice(1)}` : `$${formatted}`
  }
  if (unit === 'percent') return `${formatted}%`
  if (!metric.unit) return formatted
  return `${formatted} ${metric.unit}`
}

export function metricDelta(metric: Pick<WorkstreamExperimentMetric, 'delta' | 'unit'>): string {
  if (metric.delta === undefined) return ''
  const formatted = metricNumber(Math.abs(metric.delta))
  const sign = metric.delta < 0 ? '−' : metric.delta > 0 ? '+' : ''
  if ((metric.unit ?? '').toLowerCase() === 'percent') {
    return `${sign}${formatted} pp`
  }
  return `${sign}${formatted}%`
}

export type MetricStanding = 'better' | 'worse' | 'noise' | 'unknown'

export function metricStanding(
  metric: Pick<WorkstreamExperimentMetric, 'value' | 'baseline' | 'delta' | 'noise' | 'direction'>,
): MetricStanding {
  let diff: number
  if (metric.value !== undefined && metric.baseline !== undefined) {
    diff = metric.value - metric.baseline
    if (metric.noise !== undefined && Math.abs(diff) <= metric.noise) {
      return 'noise'
    }
  } else if (metric.delta !== undefined) {
    diff = metric.delta
  } else {
    return 'unknown'
  }
  if (diff === 0) return 'noise'
  if (metric.direction === 'min') {
    diff = -diff
  } else if (metric.direction !== 'max') {
    return 'unknown'
  }
  return diff > 0 ? 'better' : 'worse'
}

export function breaksLimit(
  metric: Pick<WorkstreamExperimentMetric, 'value' | 'limit' | 'direction'>,
): boolean {
  if (metric.value === undefined || metric.limit === undefined) return false
  if (metric.direction === 'min') return metric.value > metric.limit
  if (metric.direction === 'max') return metric.value < metric.limit
  return false
}

export function keyMetrics(
  exp: Pick<WorkstreamExperiment, 'metrics'>,
): WorkstreamExperimentMetric[] {
  const marked = exp.metrics.filter((m) => m.key)
  if (marked.length > 0) return marked
  const first = exp.metrics[0]
  return first ? [first] : []
}
