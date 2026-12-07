import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..')

const KEBAB_FILE_RE = /^[a-z0-9]+(?:-[a-z0-9]+)*(?:\.[a-z0-9]+)*\.tsx?$/
const EXPO_ROUTER_SPECIAL_RE = /^(?:_layout|\+not-found|\[\.{3}[a-z0-9-]*\]|\[[a-z0-9-]+\])\.tsx$/
const HEX_COLOR_RE = /#[0-9a-fA-F]{6}\b/g

// Genuine brand/SVG colour literals in mobile screens or composer views must be
// explicitly listed here by repo-relative path -> literal.
const ALLOWED_MOBILE_HEX_COLORS: Record<string, readonly string[]> = {}

interface PackageJsonShape {
  dependencies?: Record<string, string>
  devDependencies?: Record<string, string>
  peerDependencies?: Record<string, string>
  optionalDependencies?: Record<string, string>
  pnpm?: {
    overrides?: Record<string, string>
  }
}

function walkFiles(dir: string): string[] {
  const results: string[] = []
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (
      entry.name.startsWith('.') ||
      entry.name === 'node_modules' ||
      entry.name === 'test-results'
    ) {
      continue
    }
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      results.push(...walkFiles(full))
    } else if (entry.isFile()) {
      results.push(full)
    }
  }
  return results
}

function readPackageJson(relPath: string): PackageJsonShape {
  const raw = fs.readFileSync(path.join(repoRoot, relPath), 'utf8')
  return JSON.parse(raw) as PackageJsonShape
}

describe('repository hygiene (AGENTS.md)', () => {
  it('keeps TypeScript filenames in lowercase kebab-case', () => {
    const roots = ['apps/mobile/src', 'packages/daemon-layer/src', 'tests/mobile']
    const violations: string[] = []

    for (const relRoot of roots) {
      for (const absPath of walkFiles(path.join(repoRoot, relRoot))) {
        const base = path.basename(absPath)
        if (!base.endsWith('.ts') && !base.endsWith('.tsx')) {
          continue
        }
        const relPath = path.relative(repoRoot, absPath).split(path.sep).join('/')
        const inExpoRouterApp = relPath.startsWith('apps/mobile/src/app/')
        if (KEBAB_FILE_RE.test(base) || (inExpoRouterApp && EXPO_ROUTER_SPECIAL_RE.test(base))) {
          continue
        }
        violations.push(relPath)
      }
    }

    expect(violations).toEqual([])
  })

  it('keeps root package.json limited to workspace tooling (no runtime dependencies)', () => {
    const rootPkg = readPackageJson('package.json')
    expect(rootPkg.dependencies).toBeUndefined()
  })

  it('forbids committed link: or file: dependency specifiers across workspace manifests', () => {
    const manifests = [
      'package.json',
      'apps/mobile/package.json',
      'packages/daemon-layer/package.json',
      'tests/package.json',
    ]
    const violations: string[] = []

    for (const manifest of manifests) {
      const pkg = readPackageJson(manifest)
      const sections = [
        pkg.dependencies,
        pkg.devDependencies,
        pkg.peerDependencies,
        pkg.optionalDependencies,
        pkg.pnpm?.overrides,
      ]
      for (const section of sections) {
        if (!section) continue
        for (const [dep, spec] of Object.entries(section)) {
          if (spec.startsWith('link:') || spec.startsWith('file:')) {
            violations.push(`${manifest}: ${dep} -> ${spec}`)
          }
        }
      }
    }

    expect(violations).toEqual([])
  })

  it('pins @droi/fake-daemon in tests/package.json to a droid-sdk-go commit or release tag', () => {
    const testsPkg = readPackageJson('tests/package.json')
    const spec = testsPkg.devDependencies?.['@droi/fake-daemon']
    expect(spec).toMatch(
      /^github:kkkk2323\/droid-sdk-go#(?:[0-9a-f]{40}|v\d+\.\d+\.\d+)&path:\/fake-daemon$/,
    )
    const installedPkg = path.join(repoRoot, 'tests/node_modules/@droi/fake-daemon/package.json')
    expect(fs.existsSync(installedPkg)).toBe(true)
  })

  it('uses theme tokens instead of raw #rrggbb literals in Phone App screens and composer views', () => {
    const dirs = ['apps/mobile/src/screens', 'apps/mobile/src/composer']
    const violations: string[] = []

    for (const relDir of dirs) {
      for (const absPath of walkFiles(path.join(repoRoot, relDir))) {
        const base = path.basename(absPath)
        if (!base.endsWith('.tsx') || base.endsWith('.test.tsx')) {
          continue
        }
        const relPath = path.relative(repoRoot, absPath).split(path.sep).join('/')
        const allowed = ALLOWED_MOBILE_HEX_COLORS[relPath] ?? []
        const src = fs.readFileSync(absPath, 'utf8')
        for (const match of src.matchAll(HEX_COLOR_RE)) {
          const hex = match[0]
          if (!allowed.includes(hex)) {
            violations.push(`${relPath}: ${hex}`)
          }
        }
      }
    }

    expect(violations).toEqual([])
  })
})
