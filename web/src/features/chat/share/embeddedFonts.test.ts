import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  codePoints,
  coversAny,
  fontDataUrl,
  inlineFontFaces,
  neededFaces,
  parseUnicodeRange,
  type FontFaceSource,
} from './embeddedFonts'

describe('parseUnicodeRange', () => {
  it('reads single code points, ranges and lists', () => {
    expect(parseUnicodeRange('U+0131')).toEqual([[0x131, 0x131]])
    expect(parseUnicodeRange('U+0000-00FF, U+4E00-9FFF')).toEqual([
      [0x0, 0xff],
      [0x4e00, 0x9fff],
    ])
  })

  it('reads a wildcard as the range it spans', () => {
    expect(parseUnicodeRange('U+30??')).toEqual([[0x3000, 0x30ff]])
  })

  it('treats a face without a range as covering every character', () => {
    expect(parseUnicodeRange('')).toEqual([[0, 0x10ffff]])
  })
})

describe('coversAny', () => {
  const latin = parseUnicodeRange('U+0000-00FF')
  const han = parseUnicodeRange('U+4E00-9FFF')

  it('is true when any of the text’s characters falls in a range', () => {
    expect(coversAny(latin, codePoints('file'))).toBe(true)
    expect(coversAny(han, codePoints('Hello 中文'))).toBe(true)
  })

  it('is false when none does', () => {
    expect(coversAny(han, codePoints('Hello'))).toBe(false)
    expect(coversAny(latin, codePoints('中文'))).toBe(false)
    expect(coversAny(latin, codePoints(''))).toBe(false)
  })

  it('skips control characters, which are not drawn', () => {
    expect(codePoints('a\n\tb\u0085')).toEqual([0x61, 0x62])
    expect(codePoints(' \u00a0')).toEqual([0x20, 0xa0])
  })

  it('reads a character outside the BMP as one code point', () => {
    expect(codePoints('😀')).toEqual([0x1f600])
    expect(coversAny(parseUnicodeRange('U+D800-DFFF'), codePoints('😀'))).toBe(false)
  })
})

const face = (family: string, name: string, unicodeRange: string, italic = false) =>
  ({
    family,
    cssText: `@font-face { font-family: ${family}; src: url("https://h/${name}.woff2"); }`,
    unicodeRange,
    url: `https://h/${name}.woff2`,
    italic,
  }) satisfies FontFaceSource

describe('neededFaces', () => {
  const faces = [
    face('Jakarta', 'latin', 'U+0000-00FF'),
    face('Jakarta', 'latin-italic', 'U+0000-00FF', true),
    face('Noto', 'ascii-and-han', 'U+0020-007E, U+4E00-4E0F'),
    face('Noto', 'zhong', 'U+4E2D'),
    face('Noto', 'wen', 'U+6587'),
    face('Math', 'math', ''),
  ]
  const names = (found: FontFaceSource[]) => found.map((f) => f.url.slice('https://h/'.length, -6))

  it('gives each character to the first family whose faces cover it', () => {
    // Jakarta covers the ASCII, so Noto's slice that also holds ASCII is not needed.
    expect(names(neededFaces(faces, 'file 中', ['Jakarta', 'Noto'], false))).toEqual([
      'latin',
      'zhong',
      'math',
    ])
  })

  it('takes italic faces only when the text has italic', () => {
    expect(names(neededFaces(faces, 'file', ['Jakarta', 'Noto'], true))).toEqual([
      'latin',
      'latin-italic',
      'math',
    ])
  })

  it('matches a family outside the order against all of the text', () => {
    expect(names(neededFaces(faces, '中', ['Jakarta', 'Noto'], false))).toEqual(['zhong', 'math'])
    expect(names(neededFaces([face('Math', 'math', 'U+2200-22FF')], 'a', [], false))).toEqual([])
  })

  it('needs no face for text no face covers', () => {
    expect(neededFaces([face('Noto', 'zhong', 'U+4E2D')], 'file', ['Noto'], false)).toEqual([])
  })
})

describe('inlineFontFaces', () => {
  const load = (url: string) => Promise.resolve(`data:${url.slice('https://h/'.length, -6)}`)
  const inlined = (css: string) => [...css.matchAll(/url\("data:([^"]+)"\)/g)].map((m) => m[1])

  it('inlines each face’s font', async () => {
    const faces = [face('A', 'a', ''), face('B', 'b', '')]
    expect(inlined(await inlineFontFaces(faces, load))).toEqual(['a', 'b'])
  })

  it('leaves out a face whose font fails to load and keeps the rest', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const failing = (url: string) =>
      url.includes('/a.') ? Promise.reject(new Error('x')) : load(url)
    expect(
      inlined(await inlineFontFaces([face('A', 'a', ''), face('B', 'b', '')], failing))
    ).toEqual(['b'])
    expect(warn).toHaveBeenCalledTimes(1)
    warn.mockRestore()
  })

  it('is empty without faces', async () => {
    expect(await inlineFontFaces([], load)).toBe('')
  })
})

describe('fontDataUrl', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('reads the font into a data URL', async () => {
    // jsdom's FileReader reads only its own Blob, so the response hands one back.
    vi.stubGlobal('fetch', () =>
      Promise.resolve({ ok: true, blob: () => Promise.resolve(new Blob(['font'])) })
    )
    expect(await fontDataUrl('https://h/a.woff2')).toMatch(/^data:/)
  })

  it('rejects on an error status rather than inlining the error page', async () => {
    vi.stubGlobal('fetch', () => Promise.resolve({ ok: false, status: 404 }))
    await expect(fontDataUrl('https://h/a.woff2')).rejects.toThrow('HTTP 404')
  })
})
