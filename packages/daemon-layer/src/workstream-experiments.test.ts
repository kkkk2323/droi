import { describe, expect, it } from 'vitest'
import {
  breaksLimit,
  experimentLinksCount,
  keyMetrics,
  metricDelta,
  metricStanding,
  metricValue,
  sortedExperiments,
} from './workstream-experiments'

describe('workstream-experiments', () => {
  it('counts only experiment links', () => {
    expect(
      experimentLinksCount({
        links: [
          { type: 'session_id', value: 's1' },
          { type: 'experiment', value: 'experiments/exp-000.json' },
          { type: 'experiment', value: 'experiments/exp-001.json' },
        ],
      }),
    ).toBe(2)
  })

  it('sorts baseline, kept by rank, running, queued, then discarded', () => {
    const ordered = sortedExperiments([
      { id: 'EXP-003', path: 'a', title: 'Discarded', status: 'discarded', metrics: [] },
      { id: 'EXP-002', path: 'b', title: 'Second', status: 'kept', rank: 2, metrics: [] },
      { id: 'EXP-004', path: 'c', title: 'Queued', status: 'queued', metrics: [] },
      { id: 'EXP-001', path: 'd', title: 'First', status: 'kept', rank: 1, metrics: [] },
      { id: 'EXP-000', path: 'e', title: 'Base', status: 'baseline', metrics: [] },
      { id: 'EXP-005', path: 'f', title: 'Running', status: 'running', metrics: [] },
    ])
    expect(ordered.map((e) => e.id)).toEqual([
      'EXP-000',
      'EXP-001',
      'EXP-002',
      'EXP-005',
      'EXP-004',
      'EXP-003',
    ])
  })

  it('formats metric values and deltas cleanly', () => {
    expect(metricValue({ unit: 'usd' }, 0.35)).toBe('$0.35')
    expect(metricValue({ unit: 'usd' }, -1.5)).toBe('−$1.5')
    expect(metricValue({ unit: 'percent' }, 97.5)).toBe('97.5%')
    expect(metricValue({ unit: 'ms' }, 290)).toBe('290 ms')
    expect(metricDelta({ delta: -31, unit: 'ms' })).toBe('−31%')
    expect(metricDelta({ delta: 2.5, unit: 'percent' })).toBe('+2.5 pp')
    expect(metricDelta({ delta: 0, unit: 'ms' })).toBe('0%')
  })

  it('judges metric standing and limit breaches by direction', () => {
    expect(metricStanding({ value: 290, baseline: 420, direction: 'min' })).toBe('better')
    expect(metricStanding({ value: 421, baseline: 420, noise: 5, direction: 'min' })).toBe('noise')
    expect(metricStanding({ value: 510, baseline: 420, direction: 'min' })).toBe('worse')
    expect(breaksLimit({ value: 240, limit: 200, direction: 'min' })).toBe(true)
    expect(breaksLimit({ value: 175, limit: 200, direction: 'min' })).toBe(false)
    expect(breaksLimit({ value: 94, limit: 95, direction: 'max' })).toBe(true)
  })

  it('picks key metrics or falls back to the first metric', () => {
    expect(
      keyMetrics({
        metrics: [
          { name: 'a', label: 'A', key: false },
          { name: 'b', label: 'B', key: true },
        ],
      }).map((m) => m.name),
    ).toEqual(['b'])
    expect(
      keyMetrics({
        metrics: [
          { name: 'a', label: 'A' },
          { name: 'b', label: 'B' },
        ],
      }).map((m) => m.name),
    ).toEqual(['a'])
  })
})
