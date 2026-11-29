import { describe, expect, it } from 'vitest'
import { parseToolResult } from '../toolCallFormat'
import { buildFriendlyToolView, getToolCallFailure } from '../toolCallFriendly'
import type { FriendlyGrepView } from './grepToolView'

// Requirements: a finished Grep call shows its card for every layout the server's text
// takes (files, content and count mode, each with matches, paging or none; content from
// many files or from one), without the server's notes as matches. Anything else the
// server does not send falls back to raw. A failed search keeps its card and reports
// the failure, not an empty result.
const done = { status: 'done', resultAvailable: true } as const

// Results go through the same parsing the tool card applies.
const grep = (args: Record<string, unknown>, result: string) =>
  buildFriendlyToolView('Grep', { pattern: 'RevokedHint', ...args }, parseToolResult(result), done)

function grepView(args: Record<string, unknown>, result: string): FriendlyGrepView {
  const view = grep(args, result)
  if (view?.kind !== 'grep') throw new Error(`expected grep view, got ${view?.kind}`)
  return view
}

describe('Grep result text', () => {
  it('lists the files of a files-mode search', () => {
    const view = grepView({}, 'Found 2 files\nsrc/a.ts\nsrc/b.ts')
    expect(view).toMatchObject({
      mode: 'files_with_matches',
      numFiles: 2,
      filenames: ['src/a.ts', 'src/b.ts'],
      noMatches: false,
    })
  })

  it('reads a paged files-mode search', () => {
    const view = grepView(
      { head_limit: 1, offset: 2 },
      'Found 1 file limit: 1, offset: 2\nsrc/c.ts'
    )
    expect(view).toMatchObject({ numFiles: 1, filenames: ['src/c.ts'] })
  })

  it('tells a files-mode search that found nothing', () => {
    expect(grepView({}, 'No files found')).toMatchObject({ noMatches: true, filenames: [] })
  })

  it('groups content-mode matches by file', () => {
    const view = grepView(
      { output_mode: 'content' },
      'src/a.ts:3:RevokedHint\nsrc/a.ts-4-next line\n--\nsrc/b.ts:9:RevokedHint()'
    )
    expect(view.numFiles).toBe(2)
    expect(view.contentMatches.map((m) => [m.file, m.lineNumber])).toEqual([
      ['src/a.ts', '3'],
      ['src/b.ts', '9'],
    ])
  })

  it('reads the lines of a single searched file, which carry no file name', () => {
    const view = grepView(
      { output_mode: 'content', path: 'docs/REPORT.txt', '-C': 1 },
      '41-before\n42:RevokedHint is published\n43-after\n--\n80:RevokedHint again'
    )
    expect(view.numFiles).toBe(1)
    expect(view.contentMatches.map((m) => [m.file, m.lineNumber, m.text])).toEqual([
      ['docs/REPORT.txt', '42', 'RevokedHint is published'],
      ['docs/REPORT.txt', '80', 'RevokedHint again'],
    ])
    expect(view.contentMatches[0]?.previewLines.map((l) => [l.lineNumber, l.isMatch])).toEqual([
      ['41', false],
      ['42', true],
      ['43', false],
    ])
  })

  it('leaves the paging and truncation notes out of the matches', () => {
    const view = grepView(
      { output_mode: 'content', head_limit: 1 },
      'src/a.ts:3:RevokedHint\n\n[Showing results with pagination = limit: 1]' +
        '\n\n(Search output was truncated at the size limit; results are incomplete. ' +
        'Use a more specific pattern, path or glob.)'
    )
    expect(view.contentMatches.map((m) => m.text)).toEqual(['RevokedHint'])
    expect(view.numFiles).toBe(1)
  })

  it('reads a search that created the sandbox as the same search', () => {
    const note = '\nEnvironment auto-created: c1 (workdir: /workspace, image: alpine)'
    const layouts: [Record<string, unknown>, string][] = [
      [{}, 'Found 1 file\nsrc/a.ts'],
      [{}, 'No files found'],
      [{ output_mode: 'content' }, 'src/a.ts:3:RevokedHint'],
      [{ output_mode: 'content' }, 'No matches found.'],
      [{ output_mode: 'count' }, 'src/a.ts:3\n\nFound 3 total occurrences across 1 file.'],
      [{ output_mode: 'count' }, 'No matches found.\n\nFound 0 total occurrences across 0 files.'],
    ]
    for (const [args, text] of layouts) {
      expect(grepView(args, text + note)).toEqual(grepView(args, text))
    }
  })

  it('reads the preview of a saved result around its omitted part', () => {
    const content = grepView(
      { output_mode: 'content' },
      'src/a.ts:3:RevokedHint\nsrc/a.ts-4-next\n…52000 bytes omitted…\nline cut mid-way\nsrc/z.ts:9:RevokedHint'
    )
    expect(content.contentMatches.map((m) => [m.file, m.lineNumber])).toEqual([
      ['src/a.ts', '3'],
      ['src/z.ts', '9'],
    ])
    const files = grepView({}, 'Found 900 files\nsrc/a.ts\n…31000 bytes omitted…\nsrc/z.ts')
    expect(files).toMatchObject({ numFiles: 900, filenames: ['src/a.ts', 'src/z.ts'] })
  })

  it('tells a content-mode search that found nothing', () => {
    expect(grepView({ output_mode: 'content' }, 'No matches found.')).toMatchObject({
      noMatches: true,
      contentMatches: [],
    })
  })

  it('reads per-file counts and the totals line of a count-mode search', () => {
    const view = grepView(
      { output_mode: 'count' },
      'src/a.ts:3\nsrc/b.ts:1\n\nFound 4 total occurrences across 2 files.'
    )
    expect(view).toMatchObject({ numFiles: 2, numMatches: 4, noMatches: false })
    expect(view.countEntries.map((e) => [e.file, e.count])).toEqual([
      ['src/a.ts', 3],
      ['src/b.ts', 1],
    ])
  })

  it('reads a paged count-mode search', () => {
    const view = grepView(
      { output_mode: 'count', head_limit: 1 },
      'src/a.ts:1\n\nFound 1 total occurrence across 1 file. with pagination = limit: 1'
    )
    expect(view).toMatchObject({ numFiles: 1, numMatches: 1 })
    expect(view.countEntries).toHaveLength(1)
  })

  it('tells a count-mode search that found nothing', () => {
    const view = grepView(
      { output_mode: 'count' },
      'No matches found.\n\nFound 0 total occurrences across 0 files.'
    )
    expect(view).toMatchObject({ noMatches: true, countEntries: [] })
  })

  it('falls back to raw for a text in no layout of its mode', () => {
    expect(grep({}, 'src/a.ts\nsrc/b.ts')).toBeNull()
    expect(grep({ output_mode: 'count' }, 'src/a.ts:3')).toBeNull()
    expect(grep({ output_mode: 'content' }, 'src/a.ts:3:RevokedHint\nnot a match line')).toBeNull()
  })

  it('falls back to raw for a structured result, which the server never sends', () => {
    const result = { mode: 'files_with_matches', filenames: ['src/a.ts'], numFiles: 1 }
    expect(buildFriendlyToolView('Grep', { pattern: 'RevokedHint' }, result, done)).toBeNull()
  })

  it('keeps the card of a failed search and reports the failure', () => {
    const result = '{"error":"search failed: regex parse error"}'
    const view = grepView({ pattern: '(' }, result)
    expect(view).toMatchObject({ pattern: '(', noMatches: false, numFiles: 0, filenames: [] })
    expect(getToolCallFailure({ status: 'done' }, parseToolResult(result))).toBe(
      'search failed: regex parse error'
    )
  })
})
