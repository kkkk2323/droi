import { describe, expect, test } from 'vitest'
import {
  buildVisualizationDocument,
  clampVisualizationHeight,
  VIS_MAX_HEIGHT,
  VIS_MIN_HEIGHT,
  visualizationNeedsD3,
} from './visualization'

const LIGHT_THEME = {
  scheme: 'light' as const,
  text: '#171717',
  textSecondary: '#636363',
  surface: '#ffffff',
  surfaceRaised: '#ffffff',
  hover: 'rgba(0, 0, 0, 0.04)',
  border: 'rgba(0, 0, 0, 0.12)',
  borderStrong: 'rgba(0, 0, 0, 0.15)',
  accent: '#0169cc',
  accentInk: '#ffffff',
  codeBg: 'rgba(0, 0, 0, 0.055)',
  success: '#10b981',
  warning: '#f59e0b',
  error: '#c81e1e',
}

describe('buildVisualizationDocument', () => {
  test('wraps fragment with CSP, CSS tokens, and height reporter', () => {
    const doc = buildVisualizationDocument('<div class="vis-card">ok</div>', {
      id: 'vis-1',
      theme: LIGHT_THEME,
    })
    expect(doc).toContain('data-theme="light"')
    expect(doc).toContain("connect-src 'none'")
    expect(doc).toContain('--vis-slot-1:#e85200;')
    expect(doc).toContain('droi:vis-height')
    expect(doc).toContain('<div class="vis-card">ok</div>')
  })

  test('inlines optional d3 script when requested', () => {
    const frag = '<div id="g"></div><script data-runtime="d3"></script>'
    expect(visualizationNeedsD3(frag)).toBe(true)
    const doc = buildVisualizationDocument(frag, {
      id: 'vis-2',
      theme: LIGHT_THEME,
      d3Script: 'window.d3 = { version: "7.9.0" };',
    })
    expect(doc).not.toContain('data-runtime="d3"')
    expect(doc).toContain('window.d3 = { version: "7.9.0" };')
  })

  test('clamps height to safe bounds', () => {
    expect(clampVisualizationHeight(10)).toBe(VIS_MIN_HEIGHT)
    expect(clampVisualizationHeight(99999)).toBe(VIS_MAX_HEIGHT)
    expect(clampVisualizationHeight(310.2)).toBe(311)
  })
})
