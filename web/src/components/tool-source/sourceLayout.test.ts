import { describe, expect, it } from 'vitest'
import { gutterDigits, layoutSource, lexJson, sourceOf, type Row } from './sourceLayout'

function assertLossless(
  text: string,
  opts: { tool: string; part: 'args' | 'result'; streaming?: boolean }
) {
  const layout = layoutSource(text, opts)
  expect(sourceOf(layout)).toBe(text)
  return layout
}

function assertEveryPrefixLossless(text: string, tool = 'Write') {
  for (let i = 1; i <= text.length; i++) {
    const prefix = text.slice(0, i)
    const layout = layoutSource(prefix, { tool, part: 'args', streaming: true })
    expect(sourceOf(layout), `prefix length ${i}: ${JSON.stringify(prefix)}`).toBe(prefix)
  }
}

describe('lexJson', () => {
  it('accepts valid streaming number prefixes and rejects malformed starts', () => {
    for (const prefix of ['-', '1.', '0.', '-12.', '1e', '1E', '1e+', '1e-', '1.5e-', '-0.2E+']) {
      expect(lexJson(prefix).status, prefix).toBe('prefix')
      expect(lexJson(`{"n":${prefix}`).status, `obj ${prefix}`).toBe('prefix')
    }
    for (const bad of [
      '.5',
      '.',
      'e',
      'e+1',
      '-.',
      '-e',
      '01',
      '-01',
      '1.e',
      '1.e1',
      '1. ',
      '1e,',
    ]) {
      expect(lexJson(bad).status, bad).toBe('invalid')
      expect(lexJson(`{"n":${bad}}`).status, `obj ${bad}`).toBe('invalid')
    }
  })

  it('agrees with JSON.parse on an exhaustive small-alphabet sweep (complete <=> valid JSON)', () => {
    const alphabet = ['{', '}', '[', ']', ':', ',', '"a"', '0', '1', '-', 'true', 'null', ' ', '.']
    const check = (candidate: string) => {
      let parsed = false
      try {
        JSON.parse(candidate)
        parsed = true
      } catch {
        parsed = false
      }
      expect(lexJson(candidate).status === 'complete', candidate).toBe(parsed)
    }
    // Length 1..3 exhaustively, plus structured length-4 combinations.
    for (const a of alphabet) {
      check(a)
      for (const b of alphabet) {
        check(a + b)
        for (const c of alphabet) {
          check(a + b + c)
        }
      }
    }
    const structural = ['{', '}', '[', ']', ':', ',', '"a"', '0', '-', 'true']
    for (const a of structural) {
      for (const b of structural) {
        for (const c of structural) {
          for (const d of structural) {
            check(a + b + c + d)
          }
        }
      }
    }
  })
})

describe('layoutSource and sourceOf lossless round-trip', () => {
  it('lays out compact and spaced single-line JSON and rejects mixed or multi-line JSON', () => {
    const compact = assertLossless('{"file_path":"/src/a.ts","limit":20,"ok":true,"v":null}', {
      tool: 'Read',
      part: 'args',
    })
    expect(compact.mode).toBe('json')
    if (compact.mode === 'json') expect(compact.style).toBe('compact')

    const spaced = assertLossless('{"a": 1, "b": [2, 3], "empty": {}, "list": []}', {
      tool: 'Write',
      part: 'args',
    })
    expect(spaced.mode).toBe('json')
    if (spaced.mode === 'json') expect(spaced.style).toBe('spaced')

    const mixed = assertLossless('{"a":1, "b":2}', { tool: 'Read', part: 'args' })
    expect(mixed.mode).toBe('text')

    const multiline = assertLossless('{\n  "a": 1\n}', { tool: 'Read', part: 'args' })
    expect(multiline.mode).toBe('text')

    const broken = assertLossless('{"a":', { tool: 'Read', part: 'args', streaming: false })
    expect(broken.mode).toBe('text')
  })

  it('expands canonical multiline strings only when the decoded value contains a real newline', () => {
    const multiline = assertLossless(
      '{"path":"/a.ts","content":"line 1\\n\\tline 2  \\nline 3\\n"}',
      { tool: 'Write', part: 'args' }
    )
    expect(multiline.mode).toBe('json')
    if (multiline.mode === 'json') {
      const blocks = multiline.rows.flatMap((row) => row.items.filter((i) => i.kind === 'block'))
      expect(blocks).toHaveLength(1)
      expect(blocks[0]?.lines).toHaveLength(4)
    }

    // Escaped backslash + n ("C:\\new", "\\n") has no real newline and must stay inline.
    for (const inlineJson of ['{"path":"C:\\\\new"}', '{"literal":"\\\\n"}']) {
      const layout = assertLossless(inlineJson, { tool: 'Read', part: 'args' })
      expect(layout.mode).toBe('json')
      if (layout.mode === 'json') {
        const blocks = layout.rows.flatMap((row) => row.items.filter((i) => i.kind === 'block'))
        expect(blocks).toHaveLength(0)
      }
    }

    // Non-canonical Go-style HTML escape stays inline so reconstruction remains obvious.
    const goEscaped = assertLossless('{"html":"a\\n\\u003cb\\u003e"}', {
      tool: 'WebFetch',
      part: 'result',
    })
    expect(goEscaped.mode).toBe('json')
    if (goEscaped.mode === 'json') {
      const blocks = goEscaped.rows.flatMap((row) => row.items.filter((i) => i.kind === 'block'))
      expect(blocks).toHaveLength(0)
    }

    // Unpaired UTF-16 surrogate stays inline without crashing (ES2020-safe check).
    const loneSurrogate = assertLossless('{"bad":"a\\n\\uD800b"}', {
      tool: 'Write',
      part: 'args',
    })
    expect(loneSurrogate.mode).toBe('json')
    if (loneSurrogate.mode === 'json') {
      const blocks = loneSurrogate.rows.flatMap((row) =>
        row.items.filter((i) => i.kind === 'block')
      )
      expect(blocks).toHaveLength(0)
    }
  })

  it('handles every streaming prefix losslessly, including trailing backslashes and partial escapes', () => {
    const samples = [
      '{"cmd":"printf \\"a\\\\nb\\\\\\n\\"","n":1.5e-2,"ok":false}',
      '{"content":"line1\\n\\\\\\n\\\\u12\\n\\u0041\\n😀\\n"}',
      '{"path": "/workspace/a.ts", "old_string": "a\\n\\tb  \\nc", "new_string": "a\\n\\td"}',
    ]
    for (const sample of samples) assertEveryPrefixLossless(sample)

    // Complete trailing double-backslash while streaming keeps the block open without flickering.
    const completeBackslash = '{"content":"a\\n\\\\'
    const layout = assertLossless(completeBackslash, {
      tool: 'Write',
      part: 'args',
      streaming: true,
    })
    expect(layout.mode).toBe('json')
    if (layout.mode === 'json') {
      const block = layout.rows.flatMap((r) => r.items).find((i) => i.kind === 'block')
      expect(block?.open).toBe(true)
    }

    // Half-written escapes at streaming EOF keep the open StringBlock steady (zero flicker)
    // and render the incomplete escape visibly as a trailing string Run.
    for (const [midEscape, expectedTail] of [
      ['{"content":"a\\n\\\\\\', '\\'],
      ['{"content":"a\\n\\u12', '\\u12'],
    ] as const) {
      const midLayout = assertLossless(midEscape, {
        tool: 'Write',
        part: 'args',
        streaming: true,
      })
      expect(midLayout.mode).toBe('json')
      if (midLayout.mode === 'json') {
        const contentRow = midLayout.rows.find((r) => r.items.some((i) => i.kind === 'block'))
        expect(contentRow).toBeDefined()
        const items = contentRow?.items ?? []
        const blockIndex = items.findIndex((i) => i.kind === 'block')
        const block = items[blockIndex]
        const tail = items[blockIndex + 1]
        expect(block?.kind === 'block' && block.open).toBe(true)
        expect(tail).toEqual({ text: expectedTail, kind: 'string' })
      }
    }
  })

  it('marks trailing streaming JSON space with trail dot and clears it once more tokens arrive', () => {
    for (const withTrailingSpace of ['{"a": ', '{"a": 1, ', '{"a": "x\\ny", ']) {
      const layout = assertLossless(withTrailingSpace, {
        tool: 'Write',
        part: 'args',
        streaming: true,
      })
      expect(layout.mode).toBe('json')
      if (layout.mode === 'json') {
        expect(layout.partial).toBe(true)
        const lastRow = layout.rows[layout.rows.length - 1]
        const lastItem = lastRow?.items[lastRow.items.length - 1]
        expect(lastItem).toEqual({ text: ' ', kind: 'space', mark: 'trail' })
      }
    }

    for (const noTrailingSpace of ['{"a": 1,', '{"a":', '{"a": 1, "b": 2']) {
      const layout = assertLossless(noTrailingSpace, {
        tool: 'Write',
        part: 'args',
        streaming: true,
      })
      expect(layout.mode).toBe('json')
      if (layout.mode === 'json') {
        const trailingMarks = layout.rows.flatMap((r) =>
          r.items.filter((i) => i.kind === 'space' && i.mark === 'trail')
        )
        expect(trailingMarks).toHaveLength(0)
      }
    }
  })

  it('lays out Read outputs with native line numbers and guards huge or broken sequences', () => {
    const readText = [
      'File: /workspace/src/retry.ts; total lines: 2.',
      '1\timport { sleep } from "./clock"',
      '2\texport const x = 1  ',
      'Next page: offset=3',
    ].join('\n')
    const layout = assertLossless(readText, { tool: 'Read', part: 'result' })
    expect(layout.mode).toBe('read')
    if (layout.mode === 'read') {
      expect(layout.lines.map((l) => l.no)).toEqual(['–', '1', '2', '–'])
    }

    // Non-consecutive numbering falls back to plain text.
    const gap = assertLossless('1\ta\n3\tb', { tool: 'Read', part: 'result' })
    expect(gap.mode).toBe('text')

    // Overly long line numbers (>15 digits) do not overflow Number.MAX_SAFE_INTEGER.
    const huge = assertLossless('99999999999999999999\ta\n99999999999999999999\tb', {
      tool: 'Read',
      part: 'result',
    })
    expect(huge.mode).toBe('text')
  })

  it('lays out WebSearch Links JSON including multiline snippets', () => {
    const search = [
      'Web search results for query: "backoff"',
      '',
      'Links: [{"title":"One","snippet":"line 1\\nline 2","url":"https://example.com"}]',
    ].join('\n')
    const layout = assertLossless(search, { tool: 'WebSearch', part: 'result' })
    expect(layout.mode).toBe('text')
    if (layout.mode === 'text') {
      const linksLine = layout.lines[2]
      expect(linksLine?.rows).toBeDefined()
      const blocks = ((linksLine?.rows ?? []) as Row[]).flatMap((r) =>
        r.items.filter((i) => i.kind === 'block')
      )
      expect(blocks).toHaveLength(1)
    }
  })

  it('marks tabs, trailing spaces, control chars, and invisible/bidi chars losslessly', () => {
    const tricky = 'api\tUp 2 hours  \nworker\r\x00\x7f\nzero\u200Bwidth\u202Ebidi\u00A0nbsp\uFFFD'
    const layout = assertLossless(tricky, { tool: 'exec_command', part: 'result' })
    expect(layout.mode).toBe('text')
    if (layout.mode === 'text') {
      const marks = layout.lines.flatMap((l) => l.runs.filter((r) => r.mark))
      expect(marks.some((r) => r.mark === 'tab')).toBe(true)
      expect(marks.filter((r) => r.mark === 'trail')).toHaveLength(2)
      expect(marks.some((r) => r.mark === 'ctrl' && r.label === '\u240d')).toBe(true)
      expect(marks.some((r) => r.mark === 'ctrl' && r.label === '\u2421')).toBe(true)
      expect(marks.some((r) => r.mark === 'hidden' && r.label === 'U+200B')).toBe(true)
      expect(marks.some((r) => r.mark === 'hidden' && r.label === 'U+202E')).toBe(true)
      expect(marks.some((r) => r.mark === 'hidden' && r.label === 'U+00A0')).toBe(true)
    }
  })

  it('scales linearly on large JSON payloads and computes adaptive gutter digits', () => {
    const large = JSON.stringify(
      Array.from({ length: 1000 }, (_, i) => ({ id: i, name: `item-${i}` }))
    )
    const layout = assertLossless(large, { tool: 'List', part: 'result' })
    expect(layout.mode).toBe('json')

    expect(gutterDigits([{ no: '1', runs: [] }])).toBe(2)
    expect(
      gutterDigits([
        { no: '1', runs: [] },
        { no: '128', runs: [] },
      ])
    ).toBe(3)
    expect(gutterDigits([{ no: '1000', runs: [] }])).toBe(4)
  })
})
