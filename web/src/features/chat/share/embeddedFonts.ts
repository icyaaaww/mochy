// modern-screenshot embeds every @font-face of a family the node uses, whatever its unicode-range:
// on Windows that is all 101 Noto Sans SC slices for one short message. This builds the font CSS
// for the image from the faces that draw the node's text: the families in its font-family order,
// each taking the characters its faces cover, and the italic faces only when there is italic text.

type CodePointRange = [number, number]

export interface FontFaceSource {
  family: string
  cssText: string
  unicodeRange: string
  url: string
  italic: boolean
}

export function parseUnicodeRange(value: string): CodePointRange[] {
  if (!value.trim()) return [[0, 0x10ffff]]
  return value.split(',').map((part) => {
    const [lo = '', hi = lo] = part.trim().replace(/^U\+/i, '').split('-')
    return [parseInt(lo.replace(/\?/g, '0'), 16), parseInt(hi.replace(/\?/g, 'F'), 16)]
  })
}

// Control characters (the newlines and tabs between elements in textContent) are not drawn.
const drawn = (point: number) => point >= 0x20 && (point < 0x7f || point > 0x9f)

// The text's distinct drawn code points, ascending: read once, then searched per face.
export const codePoints = (text: string): number[] =>
  [...new Set(Array.from(text, (char) => char.codePointAt(0) ?? 0))]
    .filter(drawn)
    .sort((a, b) => a - b)

export function coversAny(ranges: CodePointRange[], points: number[]): boolean {
  return ranges.some(([lo, hi]) => {
    let low = 0
    let high = points.length
    while (low < high) {
      const mid = (low + high) >> 1
      if ((points[mid] ?? Infinity) < lo) low = mid + 1
      else high = mid
    }
    const first = points[low]
    return first !== undefined && first <= hi
  })
}

// Sorted, non-overlapping ranges, so a code point is found by binary search.
function mergeRanges(ranges: CodePointRange[]): CodePointRange[] {
  const merged: CodePointRange[] = []
  for (const [lo, hi] of [...ranges].sort((a, b) => a[0] - b[0])) {
    const last = merged[merged.length - 1]
    if (last && lo <= last[1] + 1) last[1] = Math.max(last[1], hi)
    else merged.push([lo, hi])
  }
  return merged
}

function inRanges(merged: CodePointRange[], point: number): boolean {
  let low = 0
  let high = merged.length
  while (low < high) {
    const mid = (low + high) >> 1
    if ((merged[mid]?.[0] ?? Infinity) <= point) low = mid + 1
    else high = mid
  }
  const range = merged[low - 1]
  return range !== undefined && point <= range[1]
}

// The faces that draw the text. A family takes the characters its faces cover, so a later family
// only sees what is left: Jakarta draws ASCII, so the Noto Sans SC slices that also hold ASCII are
// never used. Faces of a family outside that order are matched against all of the text.
export function neededFaces(
  faces: FontFaceSource[],
  text: string,
  families: string[],
  italic: boolean
): FontFaceSource[] {
  const usable = faces.filter((face) => italic || !face.italic)
  const all = codePoints(text)
  let left = all
  const needed: FontFaceSource[] = []
  for (const family of families) {
    const own = usable.filter((face) => face.family === family)
    if (!own.length) continue
    needed.push(...own.filter((face) => coversAny(parseUnicodeRange(face.unicodeRange), left)))
    const covered = mergeRanges(own.flatMap((face) => parseUnicodeRange(face.unicodeRange)))
    left = left.filter((point) => !inRanges(covered, point))
  }
  const others = usable.filter((face) => !families.includes(face.family))
  return [
    ...needed,
    ...others.filter((face) => coversAny(parseUnicodeRange(face.unicodeRange), all)),
  ]
}

// A font as a data URL. An error status throws, so an old page asking for a font a deploy removed
// leaves the face out instead of inlining the error page.
export async function fontDataUrl(url: string): Promise<string> {
  const response = await fetch(url, { cache: 'force-cache' })
  if (!response.ok) throw new Error(`HTTP ${response.status}`)
  const blob = await response.blob()
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(reader.result as string)
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(blob)
  })
}

// Each needed face with its font inlined as a data URL: an image rendered from SVG cannot fetch
// fonts itself. A face that fails to load is left out, as modern-screenshot does, so its
// characters fall back to an installed font instead of the whole image failing.
export async function inlineFontFaces(
  faces: FontFaceSource[],
  load: (url: string) => Promise<string> = fontDataUrl
): Promise<string> {
  const results = await Promise.allSettled(
    faces.map(async (face) => face.cssText.replace(face.url, await load(face.url)))
  )
  return results
    .flatMap((result, i) => {
      if (result.status === 'fulfilled') return [result.value]
      console.warn('share image: font not embedded', faces[i]?.url, result.reason)
      return []
    })
    .join('\n')
}

function fontFaceRules(rules: CSSRuleList, found: CSSFontFaceRule[] = []): CSSFontFaceRule[] {
  for (const rule of Array.from(rules)) {
    if (rule instanceof CSSFontFaceRule) found.push(rule)
    else if ('cssRules' in rule) fontFaceRules((rule as CSSGroupingRule).cssRules, found)
  }
  return found
}

// A stylesheet from another origin (a browser extension's, say) cannot be read; its faces cannot
// be embedded either way.
const readableRules = (sheet: CSSStyleSheet): CSSFontFaceRule[] => {
  try {
    return fontFaceRules(sheet.cssRules)
  } catch {
    return []
  }
}

const familyNames = (value: string): string[] =>
  value.split(',').map((name) => name.trim().replace(/^["']|["']$/g, ''))

// The page's @font-face rules, with each face's first font URL made absolute.
function pageFontFaces(): FontFaceSource[] {
  return Array.from(document.styleSheets)
    .flatMap(readableRules)
    .flatMap((rule) => {
      const url = /url\(["']?([^"')]+)["']?\)/.exec(rule.style.getPropertyValue('src'))?.[1]
      if (!url) return []
      const absolute = new URL(url, rule.parentStyleSheet?.href ?? document.baseURI).href
      return [
        {
          family: familyNames(rule.style.getPropertyValue('font-family'))[0] ?? '',
          cssText: rule.cssText.replace(url, absolute),
          unicodeRange: rule.style.getPropertyValue('unicode-range'),
          url: absolute,
          italic: /italic|oblique/.test(rule.style.getPropertyValue('font-style')),
        },
      ]
    })
}

// Font CSS for an image of the node; empty when its text needs no web font.
export function embeddedFontCss(node: HTMLElement): Promise<string> {
  const italic = [node, ...Array.from(node.querySelectorAll('*'))].some(
    (el) => getComputedStyle(el).fontStyle !== 'normal'
  )
  const families = familyNames(getComputedStyle(node).fontFamily)
  return inlineFontFaces(neededFaces(pageFontFaces(), node.textContent ?? '', families, italic))
}
