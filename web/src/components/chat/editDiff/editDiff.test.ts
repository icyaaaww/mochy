import { describe, expect, it } from 'vitest'
import type { FriendlyEditItem } from '../toolCallFriendly'
import {
  computeInlineSegments,
  countTrimmedEditLines,
  planEditFold,
  splitEditStrings,
  trimEditDiff,
  trimEditItem,
} from './editDiff'

function makeEditItem(
  oldText: string,
  newText: string,
  opts: { index?: number; startLine?: number; replaceAll?: boolean; hasNew?: boolean } = {}
): FriendlyEditItem {
  const index = opts.index ?? 1
  const startLine = opts.startLine ?? 0
  const { oldLines, newLines } = splitEditStrings(oldText, newText, { hasNew: opts.hasNew })
  const toLines = (lines: string[], side: string) =>
    lines.map((text, i) => ({
      id: `${index}-${side}-${i}-${text}`,
      lineNumber: startLine > 0 ? String(startLine + i) : '',
      text,
    }))
  return {
    id: `${index}`,
    index,
    startLine,
    oldString: oldText,
    newString: newText,
    oldLines: toLines(oldLines, 'old'),
    newLines: toLines(newLines, 'new'),
    oldPreview: '',
    newPreview: '',
    summary: '',
    replaceAll: opts.replaceAll ?? false,
  }
}

describe('splitEditStrings', () => {
  it('strips one shared trailing newline without synthesizing an empty line', () => {
    expect(splitEditStrings('a\nb\n', 'a\nc\n')).toEqual({
      oldLines: ['a', 'b'],
      newLines: ['a', 'c'],
    })
  })

  it('strips one trailing newline on pure insert and pure delete', () => {
    expect(splitEditStrings('', 'first\nsecond\n')).toEqual({
      oldLines: [],
      newLines: ['first', 'second'],
    })
    expect(splitEditStrings('first\nsecond\n', '')).toEqual({
      oldLines: ['first', 'second'],
      newLines: [],
    })
  })

  it('keeps a single deleted newline as one empty removed line', () => {
    expect(splitEditStrings('\n', '')).toEqual({
      oldLines: [''],
      newLines: [],
    })
  })

  it('preserves trailing-newline-only additions and blank line deletions', () => {
    expect(splitEditStrings('a\nb', 'a\nb\n')).toEqual({
      oldLines: ['a', 'b'],
      newLines: ['a', 'b', ''],
    })
    expect(splitEditStrings('a\n\n', 'a\n')).toEqual({
      oldLines: ['a', ''],
      newLines: ['a'],
    })
  })

  it('preserves trailing spaces and whitespace-only strings', () => {
    expect(splitEditStrings('foo  ', 'foo')).toEqual({
      oldLines: ['foo  '],
      newLines: ['foo'],
    })
    expect(splitEditStrings('   ', '')).toEqual({
      oldLines: ['   '],
      newLines: [],
    })
  })

  it('normalizes CRLF and CR line endings', () => {
    expect(splitEditStrings('a\r\nb\r\n', 'a\rc\r')).toEqual({
      oldLines: ['a', 'b'],
      newLines: ['a', 'c'],
    })
  })

  it('strips an in-progress trailing newline while streaming before new_string arrives', () => {
    expect(splitEditStrings('a\nb\n', '', { hasNew: false })).toEqual({
      oldLines: ['a', 'b'],
      newLines: [],
    })
    expect(splitEditStrings('', '')).toEqual({ oldLines: [], newLines: [] })
  })
})

describe('computeInlineSegments', () => {
  it('highlights the changed span within a shared line', () => {
    expect(computeInlineSegments('const retries = 3', 'const retries = 5')).toEqual([
      [
        { text: 'const retries = ', changed: false },
        { text: '3', changed: true },
      ],
      [
        { text: 'const retries = ', changed: false },
        { text: '5', changed: true },
      ],
    ])
  })

  it('makes trailing-space and indentation edits visible', () => {
    expect(computeInlineSegments('foo  ', 'foo')).toEqual([
      [
        { text: 'foo', changed: false },
        { text: '  ', changed: true },
      ],
      [{ text: 'foo', changed: false }],
    ])
    expect(computeInlineSegments('  foo', '    foo')).toEqual([
      [
        { text: '  ', changed: false },
        { text: 'foo', changed: false },
      ],
      [
        { text: '  ', changed: false },
        { text: '  ', changed: true },
        { text: 'foo', changed: false },
      ],
    ])
  })

  it('returns null for wholesale rewrites or lines sharing only leading indentation', () => {
    expect(computeInlineSegments('const a = 1', 'let b = 2')).toBeNull()
    expect(computeInlineSegments('    return null', '    throw err')).toBeNull()
    expect(computeInlineSegments('same', 'same')).toBeNull()
  })

  it('never splits UTF-16 surrogate pairs at prefix or suffix boundaries', () => {
    // '🎉' (\uD83C\uDF89) and '🎊' (\uD83C\uDF8A) share the same high surrogate \uD83C.
    const pair = computeInlineSegments('say 🎉 ok', 'say 🎊 ok')
    expect(pair).toEqual([
      [
        { text: 'say ', changed: false },
        { text: '🎉', changed: true },
        { text: ' ok', changed: false },
      ],
      [
        { text: 'say ', changed: false },
        { text: '🎊', changed: true },
        { text: ' ok', changed: false },
      ],
    ])
  })
})

describe('trimEditItem & trimEditDiff', () => {
  it('trims common leading/trailing lines and keeps 1 context line before and after', () => {
    const item = makeEditItem(
      '\t\t} catch (error) {\n\t\t\tlastError = error\n\t\t\tawait sleep(ms)\n\t\t}',
      '\t\t} catch (error) {\n\t\t\tlastError = error\n\t\t\tif (done) break\n\t\t\tawait sleep(ms)\n\t\t}'
    )
    const hunk = trimEditItem(item)
    expect(hunk.beforeContext.map((l) => l.text)).toEqual(['\t\t\tlastError = error'])
    expect(hunk.removed).toEqual([])
    expect(hunk.added.map((l) => l.text)).toEqual(['\t\t\tif (done) break'])
    expect(hunk.afterContext.map((l) => l.text)).toEqual(['\t\t\tawait sleep(ms)'])
    expect(hunk.totalLines).toBe(3)
    expect(hunk.hasLineNumbers).toBe(false)
  })

  it('handles pure deletion inside surrounding context', () => {
    const hunk = trimEditItem(makeEditItem('a\nb\nx\ny\nc\nd', 'a\nb\nc\nd'))
    expect(hunk.beforeContext.map((l) => l.text)).toEqual(['b'])
    expect(hunk.removed.map((l) => l.text)).toEqual(['x', 'y'])
    expect(hunk.added).toEqual([])
    expect(hunk.afterContext.map((l) => l.text)).toEqual(['c'])
  })

  it('handles duplicate lines without overlapping prefix and suffix', () => {
    const ins = trimEditItem(makeEditItem('A\nB\nA', 'A\nB\nB\nA'))
    expect(ins.beforeContext.map((l) => l.text)).toEqual(['B'])
    expect(ins.removed).toEqual([])
    expect(ins.added.map((l) => l.text)).toEqual(['B'])
    expect(ins.afterContext.map((l) => l.text)).toEqual(['A'])

    const del = trimEditItem(makeEditItem('A\nA', 'A'))
    expect(del.beforeContext.map((l) => l.text)).toEqual(['A'])
    expect(del.removed.map((l) => l.text)).toEqual(['A'])
    expect(del.added).toEqual([])
    expect(del.afterContext).toEqual([])
  })

  it('keeps no-op identical edits neutral instead of collapsing to the last line only', () => {
    const hunk = trimEditItem(makeEditItem('a\nb\nc', 'a\nb\nc'))
    expect(hunk.beforeContext.map((l) => l.text)).toEqual(['a', 'b', 'c'])
    expect(hunk.removed).toEqual([])
    expect(hunk.added).toEqual([])
    expect(hunk.afterContext).toEqual([])
  })

  it('disables suffix trimming when streaming partial new_string', () => {
    const item = makeEditItem('fn() {\n  old()\n}', 'fn() {\n}')
    const streaming = trimEditItem(item, { trimSuffix: false })
    expect(streaming.beforeContext.map((l) => l.text)).toEqual(['fn() {'])
    expect(streaming.removed.map((l) => l.text)).toEqual(['  old()', '}'])
    expect(streaming.added.map((l) => l.text)).toEqual(['}'])
    expect(streaming.afterContext).toEqual([])

    const settled = trimEditItem(item, { trimSuffix: true })
    expect(settled.removed.map((l) => l.text)).toEqual(['  old()'])
    expect(settled.added).toEqual([])
    expect(settled.afterContext.map((l) => l.text)).toEqual(['}'])
  })

  it('keeps post-edit line numbers on afterContext when legacy startLine is present', () => {
    const hunk = trimEditItem(makeEditItem('a\nb\nc', 'a\nb1\nb2\nc', { startLine: 10 }))
    expect(hunk.hasLineNumbers).toBe(true)
    expect(hunk.beforeContext).toEqual([{ lineNumber: '10', text: 'a' }])
    expect(hunk.removed.map((l) => l.lineNumber)).toEqual(['11'])
    expect(hunk.added.map((l) => l.lineNumber)).toEqual(['11', '12'])
    expect(hunk.afterContext).toEqual([{ lineNumber: '13', text: 'c' }])
  })

  it('attaches inline segments on small paired edits (1..4 lines) and skips >4 lines', () => {
    const small = trimEditItem(makeEditItem('const a = 1', 'const a = 2'))
    expect(small.removed[0]?.segments).toBeTruthy()
    expect(small.added[0]?.segments).toBeTruthy()

    const bigOld = Array.from({ length: 5 }, (_, i) => `const v${i} = old${i}`).join('\n')
    const bigNew = Array.from({ length: 5 }, (_, i) => `const v${i} = new${i}`).join('\n')
    const big = trimEditItem(makeEditItem(bigOld, bigNew))
    expect(big.removed[0]?.segments).toBeUndefined()
    expect(big.added[0]?.segments).toBeUndefined()
  })

  it('counts trimmed added and removed lines accurately across single and MultiEdit', () => {
    const retryEdit = makeEditItem(
      'catch {\n  last = err\n  sleep()\n}',
      'catch {\n  last = err\n  if (done) break\n  sleep()\n}'
    )
    expect(countTrimmedEditLines([retryEdit])).toEqual({ added: 1, removed: 0 })

    const second = makeEditItem('x\nold1\nold2\ny', 'x\nnew1\ny', { index: 2 })
    expect(countTrimmedEditLines([retryEdit, second])).toEqual({ added: 2, removed: 2 })
    expect(countTrimmedEditLines([makeEditItem('same\nline', 'same\nline')])).toEqual({
      added: 0,
      removed: 0,
    })
  })

  it('matches trimEditDiff counts when trimSuffix is disabled during args streaming', () => {
    const edits = [makeEditItem('fn() {\n  old()\n}', 'fn() {\n}')]
    const streamingHunks = trimEditDiff(edits, { trimSuffix: false })
    expect(countTrimmedEditLines(edits, { trimSuffix: false })).toEqual({
      added: streamingHunks.reduce((sum, hunk) => sum + hunk.added.length, 0),
      removed: streamingHunks.reduce((sum, hunk) => sum + hunk.removed.length, 0),
    })
    expect(countTrimmedEditLines(edits, { trimSuffix: false })).toEqual({ added: 1, removed: 2 })
    expect(countTrimmedEditLines(edits)).toEqual({ added: 0, removed: 1 })
  })
})

describe('planEditFold', () => {
  it('does not fold edits with <= 4 trimmed lines (including 1-line replace with context)', () => {
    const hunks = trimEditDiff([makeEditItem('ctx1\nold\nctx2', 'ctx1\nnew\nctx2')])
    expect(hunks[0]?.totalLines).toBe(4)
    expect(planEditFold(hunks)).toEqual({ mode: 'none', collapsible: false, totalLines: 4 })
  })

  it('folds single-line prose edits exceeding the character threshold in single mode', () => {
    const longOld = 'x'.repeat(220)
    const longNew = 'y'.repeat(220)
    const plan = planEditFold(trimEditDiff([makeEditItem(longOld, longNew)]))
    expect(plan).toEqual({
      mode: 'single',
      collapsible: true,
      totalLines: 2,
      outerMaxHeight: 'calc(0.25rem + 4.6875rem)',
    })
  })

  it('uses single mode for pure insertions, pure deletions, and small-red edits', () => {
    const pureIns = trimEditDiff([makeEditItem('a\nz', 'a\n1\n2\n3\n4\nz')])
    expect(planEditFold(pureIns).mode).toBe('single')

    const smallRed = trimEditDiff([makeEditItem('a\nr1\nr2\nz', 'a\na1\na2\na3\na4\na5\nz')])
    expect(planEditFold(smallRed).mode).toBe('single')
  })

  it('uses paired mode when B + R >= 4 and additions exist so green stays visible while folded', () => {
    const sixToSix = trimEditDiff([
      makeEditItem(
        'ctx0\nctx1\nr1\nr2\nr3\nr4\nr5\nr6\nend1\nend2',
        'ctx0\nctx1\na1\na2\na3\na4\na5\na6\nend1\nend2'
      ),
    ])
    expect(planEditFold(sixToSix)).toEqual({
      mode: 'paired',
      collapsible: true,
      totalLines: 14,
      removedMaxHeight: '2.1875rem',
      addedMaxHeight: '2.1875rem',
      collapseAfterContext: true,
    })

    // Small green side (<= 2 short lines) stays unclipped in paired mode.
    const sixToOne = trimEditDiff([makeEditItem('ctx\nr1\nr2\nr3\nr4\nend', 'ctx\na1\nend')])
    expect(planEditFold(sixToOne)).toEqual({
      mode: 'paired',
      collapsible: true,
      totalLines: 7,
      removedMaxHeight: '2.1875rem',
      addedMaxHeight: null,
      collapseAfterContext: true,
    })

    // 1–2 added lines exceeding 200 chars still compress in paired mode so wrapped text never blows up the card.
    const wrappedAdd = trimEditDiff([
      makeEditItem('ctx\nr1\nr2\nr3\nr4\nend', `ctx\n${'a'.repeat(220)}\nend`),
    ])
    expect(planEditFold(wrappedAdd)).toEqual({
      mode: 'paired',
      collapsible: true,
      totalLines: 7,
      removedMaxHeight: '2.1875rem',
      addedMaxHeight: '2.1875rem',
      collapseAfterContext: true,
    })

    // Without leading context, removed band gets 2.75 rows (2 full + optical half-line).
    const noCtx = trimEditDiff([makeEditItem('r1\nr2\nr3\nr4', 'a1\na2\na3\na4')])
    expect(planEditFold(noCtx)).toEqual({
      mode: 'paired',
      collapsible: true,
      totalLines: 8,
      removedMaxHeight: '3.4375rem',
      addedMaxHeight: '2.1875rem',
      collapseAfterContext: false,
    })
  })

  it('uses single mode for MultiEdit and very long beforeContext lines', () => {
    const multi = trimEditDiff([
      makeEditItem('a\nb', 'a\nc', { index: 1 }),
      makeEditItem('d\ne\nf', 'd\ng\nh', { index: 2 }),
    ])
    expect(planEditFold(multi).mode).toBe('single')

    const longCtx = `${'c'.repeat(170)}\nr1\nr2\nr3\nr4`
    const longCtxNew = `${'c'.repeat(170)}\na1\na2\na3\na4`
    expect(planEditFold(trimEditDiff([makeEditItem(longCtx, longCtxNew)])).mode).toBe('single')
  })
})
