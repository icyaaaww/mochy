// Color rule: one hue in, every color token out.
//
// Everything hangs on one material law: a single pigment under white light, chroma growing
// as the surface falls into shade, C = .155·(.985 − L), highlights neutral. Neutrals, lines,
// fills, the light field and shadows are points on that law in the preset's hue, so the page
// reads as one material lit from the top-left. The accent is the same pigment at the dark
// end, at the same share (80%) of each hue's gamut edge so no preset is louder than another.
// Ink sits on top of the material, near neutral.
//
// Modern tokens are emitted as oklch(); the shadcn roles (--background, --primary, ...) are
// emitted as HSL triplets of the composited color, so `hsl(var(--x) / a)` keeps working.

export type Scheme = 'light' | 'dark'
export type AccentPresetId =
  | 'violet'
  | 'indigo'
  | 'steel'
  | 'pine'
  | 'champagne'
  | 'rose'
  | 'berry'
  | 'iris'
  | 'graphite'

export interface AccentPreset {
  id: AccentPresetId
  name: string
  h: number
  /** Fixed accent lightness; yellow only exists light, so champagne keeps its own. */
  l?: number
  /** Fixed accent chroma. */
  c?: number
  neutral?: boolean
}

export const ACCENT_PRESETS: readonly AccentPreset[] = [
  { id: 'violet', name: '紫', h: 279 },
  { id: 'indigo', name: '靛蓝', h: 264 },
  { id: 'steel', name: '钢蓝', h: 240 },
  { id: 'pine', name: '松绿', h: 168 },
  { id: 'champagne', name: '香槟金', h: 66, l: 0.76, c: 0.07 },
  { id: 'rose', name: '绯红', h: 10 },
  { id: 'berry', name: '莓红', h: 345 },
  { id: 'iris', name: '鸢尾', h: 302 },
  { id: 'graphite', name: '石墨', h: 0, neutral: true },
]
export const DEFAULT_ACCENT: AccentPresetId = 'violet'

export const isAccentPresetId = (value: string): value is AccentPresetId =>
  ACCENT_PRESETS.some((p) => p.id === value)

type Rgb = [number, number, number]
interface Lch {
  L: number
  C: number
  H: number
  a: number
}

// OKLCH -> linear sRGB (Ottosson)
function linear(L: number, C: number, H: number): Rgb {
  const a = C * Math.cos((H * Math.PI) / 180)
  const b = C * Math.sin((H * Math.PI) / 180)
  const l = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3
  const m = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3
  const s = (L - 0.0894841775 * a - 1.291485548 * b) ** 3
  return [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ]
}
const clamp01 = (x: number) => Math.min(1, Math.max(0, x))
const encode = (x: number) => (x <= 0.0031308 ? 12.92 * x : 1.055 * x ** (1 / 2.4) - 0.055)
const decode = (x: number) => (x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4)

export function maxChroma(L: number, H: number): number {
  let lo = 0
  let hi = 0.4
  for (let i = 0; i < 24; i++) {
    const mid = (lo + hi) / 2
    if (linear(L, mid, H).every((x) => x >= -1e-4 && x <= 1 + 1e-4)) lo = mid
    else hi = mid
  }
  return lo
}
const luminance = (L: number, C: number, H: number) => {
  const [r, g, b] = linear(L, C, H).map(clamp01) as Rgb
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}
/** Relative luminance of an oklch() token, for contrast checks. */
export function oklchLuminance(token: string): number {
  const [L = 0, C = 0, H = 0] = token.match(/[\d.]+/g)?.map(Number) ?? []
  return luminance(L, C, H)
}
export const contrast = (a: number, b: number) => (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05)

// gamma sRGB, which is where CSS composites alpha
const toRgb = ({ L, C, H }: Lch): Rgb => linear(L, C, H).map((x) => encode(clamp01(x))) as Rgb
function toOklab(c: Rgb): { L: number; C: number } {
  const [r, g, b] = c.map(decode) as Rgb
  const l = Math.cbrt(0.4122214708 * r + 0.5363015887 * g + 0.0514459929 * b)
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b)
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b)
  const A = 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s
  const B = 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s
  return { L: 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s, C: Math.hypot(A, B) }
}
const over = (top: Lch, back: Rgb): Rgb =>
  toRgb(top).map((x, i) => x * top.a + back[i]! * (1 - top.a)) as Rgb
/** The translucent layer (at `alpha`) that composites to `target` over `back`. */
const layer = (target: Rgb, back: Rgb, alpha: number): Rgb =>
  target.map((t, i) => clamp01(back[i]! + (t - back[i]!) / alpha)) as Rgb

const ok = ({ L, C, H, a }: Lch) =>
  `oklch(${L.toFixed(3)} ${C.toFixed(4)} ${H}${a === 1 ? '' : ` / ${a}`})`
const rgbCss = (c: Rgb, a = 1) =>
  `rgb(${c.map((x) => (x * 100).toFixed(2) + '%').join(' ')}${a < 1 ? ` / ${a}` : ''})`
/** HSL channel triplet, the shadcn role format consumed as hsl(var(--x)). */
function hslTriplet([r, g, b]: Rgb): string {
  const max = Math.max(r, g, b)
  const min = Math.min(r, g, b)
  const l = (max + min) / 2
  const d = max - min
  let h = 0
  let s = 0
  if (d > 1e-6) {
    s = d / (1 - Math.abs(2 * l - 1))
    if (max === r) h = ((g - b) / d) % 6
    else if (max === g) h = (b - r) / d + 2
    else h = (r - g) / d + 4
    h = (h * 60 + 360) % 360
  }
  return `${h.toFixed(1)} ${(s * 100).toFixed(1)}% ${(l * 100).toFixed(1)}%`
}

const CANVAS = { light: 0.952, dark: 0.16 }
const SLOPE = 0.155
const TOP = 0.985
const INK_C = 0.006
const ACCENT_L = { light: 0.56, dark: 0.72 }
const ACCENT_SHARE = 0.8
const ON = { light: 0.99, dark: 0.23 }
// Accent tints (user bubble, nav selection, avatar fallback): the lightness of the neutral
// fill they replace, one fixed chroma for every hue.
const TINT_C = { light: 0.03, dark: 0.04 }
const TINT_ALPHA = 0.3
// The accent's own fill ladder, as fill-1/fill-2 are the neutral one: step 1 for a tint at
// rest, a hover or a selection, step 2 for a hover over a step-1 tint.
const ACCENT_FILL = { 1: 0.1, 2: 0.16 }
// Selector track: how far the card shows through the composer; its glass thumb's opacity.
const TRACK_DEPTH = 0.7
const THUMB_GLASS = 0.45

export type PaletteTokens = Record<string, string>

// The thinking slider's own colours, the one place outside the preset's hue: a sky blue fill
// and, at a model's strongest level, deep blue running into violet (after Codex's slider).
// Fixed per scheme like the danger paint, so every preset shows the same slider. The inks are
// the text forms, fitted to clear 4.5:1 on the card.
const THINKING: Record<Scheme, Record<string, Lch>> = {
  light: {
    '--thinking': { L: 0.595, C: 0.2031, H: 261.3, a: 1 },
    '--thinking-ink': { L: 0.56, C: 0.2, H: 261.3, a: 1 },
    '--thinking-ultra-from': { L: 0.417, C: 0.1874, H: 268.5, a: 1 },
    '--thinking-ultra-mid': { L: 0.6, C: 0.21, H: 294, a: 1 },
    '--thinking-ultra-to': { L: 0.56, C: 0.19, H: 287, a: 1 },
    '--thinking-ultra-ink': { L: 0.52, C: 0.21, H: 294, a: 1 },
  },
  dark: {
    '--thinking': { L: 0.595, C: 0.2031, H: 261.3, a: 1 },
    '--thinking-ink': { L: 0.7, C: 0.16, H: 261.3, a: 1 },
    '--thinking-ultra-from': { L: 0.417, C: 0.1874, H: 268.5, a: 1 },
    '--thinking-ultra-mid': { L: 0.665, C: 0.1945, H: 294, a: 1 },
    '--thinking-ultra-to': { L: 0.584, C: 0.1867, H: 287, a: 1 },
    '--thinking-ultra-ink': { L: 0.74, C: 0.15, H: 294, a: 1 },
  },
}

/** The material law: chroma of a neutral surface at lightness L. */
function materialLaw(preset: AccentPreset, scheme: Scheme): (L: number) => number {
  const k = preset.neutral ? 0 : 1
  // dark keeps the light canvas's chroma, with C proportional to L
  const kd = (SLOPE * (TOP - CANVAS.light)) / CANVAS.dark
  return (L) =>
    Math.min(
      k * (scheme === 'dark' ? kd * L : Math.max(0, SLOPE * (TOP - L))),
      maxChroma(L, preset.h) * 0.9
    )
}

export function derivePalette(preset: AccentPreset, scheme: Scheme): PaletteTokens {
  const H = preset.h
  const dark = scheme === 'dark'
  const k = preset.neutral ? 0 : 1
  const law = materialLaw(preset, scheme)
  const m = (L: number, a = 1): Lch => ({ L, C: law(L), H, a })
  const ink = (L: number): Lch => ({ L, C: k * INK_C, H, a: 1 })
  const accC = (L: number) => k * Math.min(preset.c ?? Infinity, ACCENT_SHARE * maxChroma(L, H))
  const acc = (L: number): Lch => ({ L, C: accC(L), H, a: 1 })

  const canvasL = CANVAS[scheme]
  const canvasY = luminance(canvasL, law(canvasL), H)
  // nearest lightness on the accent's own hue that reaches `target` contrast on the canvas;
  // a light fill (champagne) darkens into bronze rather than dropping to ink
  const fit = (L: number, target: number) => {
    let l = L
    while (contrast(luminance(l, accC(l), H), canvasY) < target) l += dark ? 0.005 : -0.005
    return acc(l)
  }
  let L = preset.neutral ? (dark ? 0.92 : 0.26) : (preset.l ?? ACCENT_L[scheme])
  // light: step down until the white glyph clears 4.5:1
  if (!dark && k && preset.l == null) {
    while (contrast(luminance(L, accC(L), H), luminance(ON.light, 0, 0)) < 4.5) L -= 0.005
  }
  const hoverL = dark ? L + 0.04 : L < 0.4 ? L + 0.06 : L - 0.05
  const accentY = luminance(L, accC(L), H)
  const onAccent =
    contrast(accentY, luminance(ON.light, 0, 0)) >= contrast(accentY, luminance(ON.dark, 0, 0))
      ? ink(ON.light)
      : ink(ON.dark)

  const s = dark
    ? {
        canvas: m(0.16),
        plate: m(0.22, 0.72),
        plateSolid: m(0.21),
        raised: m(0.28, 0.94),
        field: m(0.3, 0.5),
        fill1: m(0.85, 0.05),
        fill2: m(0.85, 0.09),
        line: m(0.9, 0.07),
        lineStrong: m(0.9, 0.12),
        edge: m(0.9, 0.035),
        ink: ink(0.94),
        inkSoft: ink(0.815),
        ink2: ink(0.75),
        ink3: ink(0.66),
      }
    : {
        canvas: m(0.952),
        plate: m(0.985, 0.6),
        plateSolid: m(0.972),
        raised: m(0.992, 0.88),
        field: { L: 1, C: 0, H, a: 0.56 },
        fill1: m(0.45, 0.055),
        fill2: m(0.45, 0.1),
        line: m(0.35, 0.11),
        lineStrong: m(0.35, 0.2),
        edge: m(0.35, 0.08),
        ink: ink(0.23),
        inkSoft: ink(0.405),
        ink2: ink(0.46),
        ink3: ink(0.54),
      }

  const canvasRgb = toRgb(s.canvas)
  const plateRgb = over(s.plate, canvasRgb)
  const cardRgb = over(s.raised, plateRgb)
  // A track sunk into the composer falls toward the card beneath it; its thumb rides at the
  // composer's height but is glass, so it lets the track through and lands between the two.
  const track = rgbCss(plateRgb, TRACK_DEPTH)
  const thumb = (a: number) => rgbCss(cardRgb, a)
  const tint = (lightness: number): Lch => ({
    L: lightness,
    C: preset.neutral ? 0 : TINT_C[scheme],
    H,
    a: 1,
  })
  // user bubble: on the chat plate; nav tile: straight on the canvas
  const bubbleTarget = toRgb(tint(toOklab(over(s.fill2, plateRgb)).L))
  const canvasTarget = toRgb(tint(toOklab(over(s.fill2, canvasRgb)).L))
  // the danger paint is hue-independent (it lives in CSS); only its legacy triplet is emitted here
  const danger: Lch = dark ? { L: 0.68, C: 0.17, H: 25, a: 1 } : { L: 0.56, C: 0.19, H: 25, a: 1 }
  const onDanger: Lch = dark ? { L: 0.2, C: 0.03, H: 25, a: 1 } : { L: 0.99, C: 0, H: 25, a: 1 }

  const shade = (a: number) => (dark ? `oklch(0 0 0 / ${a})` : ok(m(0.3, a)))
  // A track sunk into the surface, lit from above as the panels are: its top inner edge
  // falls in shadow, its lower lip catches the light, and a hairline ring bevels the rim.
  const well = (shadow: number, lip: string, ring: string) =>
    `inset 0 1px 3px ${shade(shadow)}, inset 0 -0.5px 0 ${lip}, inset 0 0 0 0.5px ${ring}`
  const shadows = dark
    ? {
        '--elev-1': `0 1px 2px ${shade(0.2)}, 0 8px 24px -8px ${shade(0.4)}`,
        '--elev-2': `0 2px 4px ${shade(0.25)}, 0 18px 44px -12px ${shade(0.55)}`,
        '--elev-0': `0 0 0 0.5px var(--line), 0 1px 2px ${shade(0.3)}`,
        // bubbles: halfway between the live contact shadow and the prototype's raised one
        '--elev-bubble': `0 1px 2px ${shade(0.125)}, 0 4px 16px -8px ${shade(0.2)}`,
        // the mobile sheet resting over the list: a leftward cast, strong enough for the dark canvas
        '--elev-peek': `-12px 0 32px -12px ${shade(0.6)}`,
        '--elev-well': well(0.6, ok({ ...s.edge, a: 0.16 }), 'var(--line-strong)'),
        // what rests on a surface without lifting off it: a contact shadow, no hairline ring
        '--elev-contact': `0 1px 2px ${shade(0.3)}`,
      }
    : {
        '--elev-1': `0 1px 2px ${shade(0.07)}, 0 6px 20px -8px ${shade(0.17)}`,
        '--elev-2': `0 2px 4px ${shade(0.07)}, 0 16px 40px -12px ${shade(0.28)}`,
        '--elev-0': `0 0 0 0.5px var(--line), 0 1px 2px ${shade(0.11)}`,
        '--elev-bubble': `0 1px 2px ${shade(0.06)}, 0 4px 14px -8px ${shade(0.09)}`,
        '--elev-peek': `-12px 0 32px -12px ${shade(0.2)}`,
        // the softer line: line-strong reads as an outline on a light track
        '--elev-well': well(0.2, 'oklch(1 0 0 / 0.85)', 'var(--line)'),
        '--elev-contact': `0 1px 2px ${shade(0.11)}`,
      }
  const edgeAt = (a: number) => ok({ ...s.edge, a })
  const rim = dark
    ? {
        // Dark keeps the lit top-left edge and fades out toward the far corner: no edge there
        // at all, so no inner ring either (it ran round all four sides).
        '--rim-light': edgeAt(0.13),
        '--rim-in': 'oklch(0 0 0 / 0)',
        '--rim-shade': 'oklch(0 0 0 / 0)',
        '--rim-far': 'oklch(0 0 0 / 0)',
      }
    : {
        '--rim-light': 'oklch(1 0 0 / 0.85)',
        '--rim-in': 'oklch(1 0 0 / 0.24)',
        '--rim-shade': edgeAt(0.22),
        // light coming through the glass at the far corner, half the near end
        '--rim-far': 'oklch(1 0 0 / 0.42)',
      }

  const accent = acc(L)
  const mark = fit(L, 3)
  return {
    '--accent-color': ok(accent),
    '--accent-hover': ok(acc(hoverL)),
    '--on-accent': ok(onAccent),
    '--mark': ok(mark),
    '--accent-ink': ok(fit(L, 4.5)),
    '--accent-fill-1': ok({ ...accent, a: ACCENT_FILL[1] }),
    '--accent-fill-2': ok({ ...accent, a: ACCENT_FILL[2] }),
    '--tint-bubble': rgbCss(layer(bubbleTarget, plateRgb, TINT_ALPHA), TINT_ALPHA),
    '--tint-nav': rgbCss(layer(canvasTarget, canvasRgb, TINT_ALPHA), TINT_ALPHA),
    '--canvas': ok(s.canvas),
    '--plate': ok(s.plate),
    '--plate-solid': ok(s.plateSolid),
    '--raised': ok(s.raised),
    // a raised surface with nothing to show through: the raised tier over the solid plate
    '--raised-solid': rgbCss(over(s.raised, toRgb(s.plateSolid))),
    '--field': ok(s.field),
    '--track': track,
    '--thumb': thumb(THUMB_GLASS),
    '--thumb-hover': thumb(THUMB_GLASS + 0.25),
    '--fill-1': ok(s.fill1),
    '--fill-2': ok(s.fill2),
    '--line': ok(s.line),
    '--line-strong': ok(s.lineStrong),
    '--edge': ok(s.edge),
    '--ink': ok(s.ink),
    '--ink-soft': ok(s.inkSoft),
    '--ink-2': ok(s.ink2),
    '--ink-3': ok(s.ink3),
    '--tag-bg': ok(ink(dark ? 0.9 : 0.25)),
    '--tag-fg': ok(m(dark ? 0.2 : 0.97)),
    '--light-key': dark ? ok(m(0.6, 0.1)) : 'oklch(1 0 0 / 0.78)',
    '--light-shade': dark ? 'oklch(0 0 0 / 0.28)' : ok(m(0.62, 0.16)),
    ...shadows,
    ...rim,
    // shadcn roles, composited to opaque HSL triplets. Fills and lines are taken over a card,
    // the lightest surface they commonly sit on, so they never vanish into it (dark raised ≈
    // fill-2 over the plate).
    '--background': hslTriplet(canvasRgb),
    '--foreground': hslTriplet(toRgb(s.ink)),
    '--card': hslTriplet(cardRgb),
    '--card-foreground': hslTriplet(toRgb(s.ink)),
    '--popover': hslTriplet(cardRgb),
    '--popover-foreground': hslTriplet(toRgb(s.ink)),
    '--primary': hslTriplet(toRgb(accent)),
    '--primary-foreground': hslTriplet(toRgb(onAccent)),
    '--secondary': hslTriplet(over(s.fill2, cardRgb)),
    '--secondary-foreground': hslTriplet(toRgb(s.ink)),
    '--muted': hslTriplet(over(s.fill2, cardRgb)),
    '--muted-foreground': hslTriplet(toRgb(s.ink2)),
    '--accent': hslTriplet(over(s.fill2, cardRgb)),
    '--accent-foreground': hslTriplet(toRgb(s.ink)),
    '--destructive': hslTriplet(toRgb(danger)),
    '--destructive-foreground': hslTriplet(toRgb(onDanger)),
    '--border': hslTriplet(over(s.line, cardRgb)),
    '--input': hslTriplet(over(s.line, cardRgb)),
    '--ring': hslTriplet(toRgb(mark)),
    ...Object.fromEntries(Object.entries(THINKING[scheme]).map(([k, v]) => [k, ok(v)])),
  }
}

/** Status-bar color for <meta name="theme-color">: the canvas, as hex. */
export function themeColor(preset: AccentPreset, scheme: Scheme): string {
  const L = CANVAS[scheme]
  return (
    '#' +
    toRgb({ L, C: materialLaw(preset, scheme)(L), H: preset.h, a: 1 })
      .map((x) =>
        Math.round(x * 255)
          .toString(16)
          .padStart(2, '0')
      )
      .join('')
  )
}

const block = (selector: string, tokens: PaletteTokens) =>
  `${selector} {\n${Object.entries(tokens)
    .map(([k, v]) => `  ${k}: ${v};`)
    .join('\n')}\n}\n`

// Share exports and foregrounds over dark media carry an explicit palette.
const LIGHT_SCOPE = ':root, .chat-share-theme-light'
const DARK_SCOPE = '.dark, .chat-share-theme-dark, .media-theme-dark'
const STRONG_LIGHT_SCOPE = 'html:root, html .chat-share-theme-light'
const STRONG_DARK_SCOPE = 'html.dark:root, html .chat-share-theme-dark, html .media-theme-dark'

/** Both schemes for one preset. `strong` outranks the static default stylesheet. */
export function paletteCss(preset: AccentPreset, strong = false): string {
  return (
    block(strong ? STRONG_LIGHT_SCOPE : LIGHT_SCOPE, derivePalette(preset, 'light')) +
    block(strong ? STRONG_DARK_SCOPE : DARK_SCOPE, derivePalette(preset, 'dark'))
  )
}

export const presetById = (id: AccentPresetId): AccentPreset =>
  ACCENT_PRESETS.find((p) => p.id === id) ?? ACCENT_PRESETS[0]!

/** Content of src/assets/styles/tokens/palette-default.css (scripts/gen-palette.ts). */
export const defaultPaletteFile = () =>
  '/* Generated by scripts/gen-palette.ts from src/shared/theme/palette.ts. Do not edit. */\n' +
  paletteCss(presetById(DEFAULT_ACCENT))
