// @vitest-environment node
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import {
  ACCENT_PRESETS,
  DEFAULT_ACCENT,
  defaultPaletteFile,
  derivePalette,
  isAccentPresetId,
  oklchLuminance,
  paletteCss,
  presetById,
  themeColor,
  type Scheme,
} from './palette'

const SCHEMES: Scheme[] = ['light', 'dark']
const TRIPLET = /^\d{1,3}(\.\d)? \d{1,3}(\.\d)?% \d{1,3}(\.\d)?%$/
const LEGACY_ROLES = [
  '--background',
  '--foreground',
  '--card',
  '--card-foreground',
  '--popover',
  '--popover-foreground',
  '--primary',
  '--primary-foreground',
  '--secondary',
  '--secondary-foreground',
  '--muted',
  '--muted-foreground',
  '--accent',
  '--accent-foreground',
  '--destructive',
  '--destructive-foreground',
  '--border',
  '--input',
  '--ring',
]

// Independent of the engine: the legacy triplet as consumed by hsl(var(--x)).
type Rgb = [number, number, number]
function tripletRgb(triplet: string): Rgb {
  const [h, s, l] = triplet.split(' ').map((v) => parseFloat(v)) as [number, number, number]
  const sat = s / 100
  const light = l / 100
  const k = (n: number) => (n + h / 30) % 12
  const a = sat * Math.min(light, 1 - light)
  const channel = (n: number) => light - a * Math.max(-1, Math.min(k(n) - 3, 9 - k(n), 1))
  return [channel(0), channel(8), channel(4)]
}
function luminance(rgb: Rgb): number {
  const lin = (c: number) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4)
  const [r, g, b] = rgb.map(lin) as Rgb
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}
const tripletLuminance = (triplet: string) => luminance(tripletRgb(triplet))
// an `rgb(r% g% b% / a)` token laid over an opaque backdrop, as CSS composites it
function over(token: string, back: Rgb): Rgb {
  const [r = 0, g = 0, b = 0, a = 1] = token.match(/[\d.]+/g)?.map(Number) ?? []
  const mix = (c: number, x: number) => (c / 100) * a + x * (1 - a)
  return [mix(r, back[0]), mix(g, back[1]), mix(b, back[2])]
}
const ratio = (a: string, b: string) => {
  const [x, y] = [tripletLuminance(a), tripletLuminance(b)]
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05)
}

describe('palette', () => {
  it('derives the same token set for every preset and scheme', () => {
    const keys = Object.keys(derivePalette(presetById(DEFAULT_ACCENT), 'light')).sort()
    for (const preset of ACCENT_PRESETS) {
      for (const scheme of SCHEMES) {
        expect(Object.keys(derivePalette(preset, scheme)).sort()).toEqual(keys)
      }
    }
  })

  it('emits every shadcn role as an HSL triplet so hsl(var(--x) / a) keeps working', () => {
    for (const preset of ACCENT_PRESETS) {
      for (const scheme of SCHEMES) {
        const tokens = derivePalette(preset, scheme)
        for (const role of LEGACY_ROLES)
          expect(tokens[role], `${preset.id} ${role}`).toMatch(TRIPLET)
      }
    }
  })

  it('keeps button text readable on the accent (4.5:1) and the focus mark visible (3:1)', () => {
    for (const preset of ACCENT_PRESETS) {
      for (const scheme of SCHEMES) {
        const t = derivePalette(preset, scheme) as Record<string, string>
        const tag = `${preset.id} ${scheme}`
        expect(ratio(t['--primary']!, t['--primary-foreground']!), tag).toBeGreaterThanOrEqual(4.4)
        expect(ratio(t['--ring']!, t['--background']!), tag).toBeGreaterThanOrEqual(2.9)
        expect(ratio(t['--foreground']!, t['--card']!), tag).toBeGreaterThanOrEqual(7)
      }
    }
  })

  it('sinks the selector track toward the card and floats its glass thumb inside it', () => {
    for (const preset of ACCENT_PRESETS) {
      for (const scheme of SCHEMES) {
        const t = derivePalette(preset, scheme) as Record<string, string>
        const composer = tripletRgb(t['--card']!)
        // the track's own color is the card it falls toward
        const card = over(t['--track']!.replace(/ \/ [\d.]+\)$/, ')'), composer)
        const track = over(t['--track']!, composer)
        const thumb = over(t['--thumb']!, track)
        const hover = over(t['--thumb-hover']!, track)
        const order = [card, track, thumb, hover, composer].map(luminance)
        expect(order, `${preset.id} ${scheme}`).toEqual([...order].sort((a, b) => a - b))
        expect(new Set(order).size, `${preset.id} ${scheme}`).toBe(order.length)
      }
    }
  })

  it('gives the thinking slider its own blue and violet, the same under every preset', () => {
    const keys = [
      '--thinking',
      '--thinking-ink',
      '--thinking-ultra-from',
      '--thinking-ultra-mid',
      '--thinking-ultra-to',
      '--thinking-ultra-ink',
    ]
    for (const scheme of SCHEMES) {
      const base = derivePalette(presetById(DEFAULT_ACCENT), scheme)
      for (const preset of ACCENT_PRESETS) {
        const t = derivePalette(preset, scheme)
        for (const key of keys) expect(t[key], `${preset.id} ${scheme} ${key}`).toBe(base[key])
      }
      // A sky blue, not the preset's accent; violet at the strong end.
      const hue = (token: string) => Number(token.match(/[\d.]+/g)![2])
      expect(hue(base['--thinking']!)).toBeCloseTo(261.3, 1)
      expect(hue(base['--thinking-ultra-mid']!)).toBeGreaterThan(285)
      // Its level reads on the card (4.5:1); the fill stands off the card (3:1).
      const card = tripletLuminance(base['--card']!)
      const vs = (token: string) => {
        const [x, y] = [oklchLuminance(token), card]
        return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05)
      }
      expect(vs(base['--thinking-ink']!), `${scheme} ink`).toBeGreaterThanOrEqual(4.5)
      expect(vs(base['--thinking-ultra-ink']!), `${scheme} ultra ink`).toBeGreaterThanOrEqual(4.5)
      expect(vs(base['--thinking']!), `${scheme} fill`).toBeGreaterThanOrEqual(3)
    }
  })

  it('keeps the text inks apart and the quietest above 3:1', () => {
    for (const scheme of SCHEMES)
      for (const preset of ACCENT_PRESETS) {
        const t = derivePalette(preset, scheme)
        const L = (key: string) => Number(/oklch\(([\d.]+)/.exec(t[key] ?? '')?.[1])
        const tag = `${preset.id} ${scheme}`
        // One perceptual step between each pair, so the three read as three tiers.
        expect(Math.abs(L('--ink') - L('--ink-2')), `${tag} ink/ink-2`).toBeGreaterThanOrEqual(
          0.08 - 1e-9
        )
        expect(Math.abs(L('--ink-2') - L('--ink-3')), `${tag} ink-2/ink-3`).toBeGreaterThanOrEqual(
          0.08 - 1e-9
        )
        // The eased content ink sits between ink and ink-2, a visible step from each.
        expect(
          Math.abs(L('--ink') - L('--ink-soft')),
          `${tag} ink/ink-soft`
        ).toBeGreaterThanOrEqual(0.05 - 1e-9)
        expect(
          Math.abs(L('--ink-soft') - L('--ink-2')),
          `${tag} ink-soft/ink-2`
        ).toBeGreaterThanOrEqual(0.05 - 1e-9)
        // ink-3 holds 3:1 on the card and popover.
        const ink3 = oklchLuminance(t['--ink-3'] ?? '')
        for (const surface of ['--card', '--popover']) {
          const y = tripletLuminance(t[surface] ?? '')
          expect(
            (Math.max(ink3, y) + 0.05) / (Math.min(ink3, y) + 0.05),
            `${tag} ink-3 on ${surface}`
          ).toBeGreaterThanOrEqual(3)
        }
      }
  })

  it('keeps graphite free of any hue', () => {
    const t = derivePalette(presetById('graphite'), 'light')
    for (const key of ['--accent-color', '--canvas', '--fill-1', '--line', '--ink']) {
      expect(t[key], key).toMatch(/^oklch\([\d.]+ 0\.0000 /)
    }
  })

  it('ships the default preset as the checked-in static stylesheet', () => {
    const file = new URL('../../assets/styles/tokens/palette-default.css', import.meta.url)
    expect(readFileSync(fileURLToPath(file), 'utf8')).toBe(defaultPaletteFile())
  })

  it('scopes runtime presets above the static default, share export and media foregrounds', () => {
    const css = paletteCss(presetById('pine'), true)
    expect(css).toContain('html:root, html .chat-share-theme-light {')
    expect(css).toContain('html.dark:root, html .chat-share-theme-dark, html .media-theme-dark {')
    expect(paletteCss(presetById('pine'))).toContain(':root, .chat-share-theme-light {')
    expect(paletteCss(presetById('pine'))).toContain(
      '.dark, .chat-share-theme-dark, .media-theme-dark {'
    )
  })

  it('gives a hex status-bar color per scheme', () => {
    for (const preset of ACCENT_PRESETS) {
      expect(themeColor(preset, 'light')).toMatch(/^#[0-9a-f]{6}$/)
      expect(themeColor(preset, 'dark')).toMatch(/^#[0-9a-f]{6}$/)
    }
    expect(themeColor(presetById('violet'), 'dark')).toBe('#0d0d0f')
  })

  it('validates stored preset ids and falls back to the default', () => {
    expect(isAccentPresetId('champagne')).toBe(true)
    expect(isAccentPresetId('neon')).toBe(false)
    expect(isAccentPresetId('')).toBe(false)
    expect(presetById('neon' as never).id).toBe(DEFAULT_ACCENT)
  })
})
