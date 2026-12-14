import { getBooleanField, getNumberField, getStringField, isPlainObject } from '../toolCallFormat'

export type FriendlyGrepMode = 'files_with_matches' | 'content' | 'count'

export interface FriendlyGrepPreviewLine {
  id: string
  lineNumber: string
  text: string
  isMatch: boolean
}

export interface FriendlyGrepContentMatch {
  id: string
  file: string
  lineNumber: string
  text: string
  previewLines: FriendlyGrepPreviewLine[]
}

export interface FriendlyGrepCount {
  id: string
  file: string
  count: number
}

export interface FriendlyGrepView extends GrepResult {
  kind: 'grep'
  displayName: '搜索关键词'
  pattern: string
  path: string
  glob: string
  type: string
  mode: FriendlyGrepMode
  caseInsensitive: boolean
  multiline: boolean
  headLimit: string
  offset: string
}

/** What a finished search found, read from the server's text. */
export interface GrepResult {
  numFiles: number
  numMatches: number
  filenames: string[]
  contentMatches: FriendlyGrepContentMatch[]
  countEntries: FriendlyGrepCount[]
  noMatches: boolean
}

const NO_RESULT: GrepResult = {
  numFiles: 0,
  numMatches: 0,
  filenames: [],
  contentMatches: [],
  countEntries: [],
  noMatches: false,
}
const FOUND_NOTHING: GrepResult = { ...NO_RESULT, noMatches: true }

function grepMode(args: Record<string, unknown>): FriendlyGrepMode {
  const value = getStringField(args, ['output_mode'])
  return value === 'content' || value === 'count' ? value : 'files_with_matches'
}

interface ParsedGrepContentLine {
  id: string
  file: string
  lineNumber: string
  text: string
  isMatch: boolean
}

// rg names the file on every line ("file:N:text" for a match, "file-N-text" for
// context), except when it searched a single file: then a line is "N:text" or
// "N-text", and the file is the call's path. Groups are split by "--".
const FILE_LINE = /^(.+?)([:-])(\d+)\2(.*)$/
const ONE_FILE_LINE = /^(\d+)([:-])(.*)$/

// A saved result's preview is its head and tail around an "…N bytes omitted…"
// line; the tail may start mid-line.
const OMITTED_LINE = /^…\d+ bytes omitted…$/
const isLocated = (line: string) => FILE_LINE.test(line) || ONE_FILE_LINE.test(line)

/** The located lines of a content-mode result; null when a line has no location. */
function parseGrepContentLines(lines: string[], path: string): ParsedGrepContentLine[] | null {
  const rows = [...lines.entries()].filter(
    ([index, line]) =>
      line.trim() !== '--' &&
      !OMITTED_LINE.test(line) &&
      !(OMITTED_LINE.test(lines[index - 1] ?? '') && !isLocated(line))
  )
  const oneFile = rows.every(([, line]) => ONE_FILE_LINE.test(line))
  const entries: ParsedGrepContentLine[] = []
  for (const [index, line] of rows) {
    const match = (oneFile ? ONE_FILE_LINE : FILE_LINE).exec(line)
    if (!match) return null
    const [file, separator, lineNumber, text] = oneFile
      ? [path, match[2], match[1], match[3]]
      : [match[1], match[2], match[3], match[4]]
    entries.push({
      id: `${index}-${file}-${lineNumber}`,
      file: file ?? '',
      lineNumber: lineNumber ?? '',
      text: text ?? '',
      isMatch: separator === ':',
    })
  }
  return entries
}

function getGrepContextRadius(args: Record<string, unknown>, entries: ParsedGrepContentLine[]) {
  const context = Math.max(
    getNumberField(args, ['context']),
    getNumberField(args, ['-C']),
    getNumberField(args, ['-B']),
    getNumberField(args, ['-A'])
  )
  if (context > 0) return context
  return entries.some((entry) => !entry.isMatch) ? 2 : 0
}

// Each match with the lines of its file around it, as far as the call's context reaches.
function buildGrepContentMatches(
  entries: ParsedGrepContentLine[],
  args: Record<string, unknown>
): FriendlyGrepContentMatch[] {
  const contextRadius = getGrepContextRadius(args, entries)
  return entries
    .filter((entry) => entry.isMatch)
    .map((match) => ({
      id: match.id,
      file: match.file,
      lineNumber: match.lineNumber,
      text: match.text,
      previewLines: entries
        .filter(
          (entry) =>
            entry.file === match.file &&
            Math.abs(Number(entry.lineNumber) - Number(match.lineNumber)) <= contextRadius
        )
        .map((entry) => ({
          id: entry.id,
          lineNumber: entry.lineNumber,
          text: entry.text,
          isMatch: entry.id === match.id,
        })),
    }))
}

function parseGrepCountLine(line: string, index: number): FriendlyGrepCount {
  const idx = line.lastIndexOf(':')
  if (idx < 0) return { id: `${index}-${line}`, file: line, count: 0 }
  const count = Number(line.slice(idx + 1).trim())
  return {
    id: `${index}-${line}`,
    file: line.slice(0, idx),
    count: Number.isFinite(count) ? count : 0,
  }
}

const CREATED_NOTE = /\nEnvironment auto-created: [^\n]*$/
const CUT_NOTE = /\n\n\(Search output was truncated at the size limit;[\s\S]*$/
const PAGE_NOTE = /\n\n\[Showing results with pagination = [^\n]*\]$/
const FILES_HEAD = /^Found (\d+) files?(?: [^\n]*)?\n/
const COUNT_TAIL =
  /(?:^|\n\n)Found (\d+) total occurrences? across (\d+) files?\.(?: with pagination = [^\n]*)?$/
const NO_MATCHES = 'No matches found.'

const linesOf = (text: string) => text.split(/\r?\n/).filter(Boolean)
const rowsOf = (text: string) => linesOf(text).filter((line) => !OMITTED_LINE.test(line))

/**
 * A finished Grep's result. The server answers in text, one layout per mode.
 * Files: "No files found", or "Found N file(s)" (with any paging) over a path per
 * line. Content: the matched lines or "No matches found.", then an optional
 * paging note. Count: "path:n" lines or "No matches found.", over "Found T total
 * occurrence(s) across F file(s).". A search cut at the size limit ends with a
 * note, and one that created the sandbox with an "Environment auto-created" line
 * after it. A saved result's preview keeps its head and tail around an
 * "…N bytes omitted…" line. These are the server's words: change them on both
 * sides. Null for a text in no layout of the call's mode.
 */
export function parseGrepResult(parsedArgs: unknown, text: string): GrepResult | null {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  const body = text.replace(CREATED_NOTE, '').replace(CUT_NOTE, '')

  switch (grepMode(args)) {
    case 'content': {
      const content = body.replace(PAGE_NOTE, '')
      if (content === NO_MATCHES) return FOUND_NOTHING
      const entries = parseGrepContentLines(linesOf(content), getStringField(args, ['path']).trim())
      if (!entries) return null
      const contentMatches = buildGrepContentMatches(entries, args)
      const files = new Set(entries.map((entry) => entry.file))
      return {
        ...NO_RESULT,
        numFiles: files.size,
        numMatches: contentMatches.length,
        contentMatches,
      }
    }
    case 'count': {
      const tail = COUNT_TAIL.exec(body)
      if (!tail) return null
      const rows = body.slice(0, tail.index)
      if (rows === NO_MATCHES) return FOUND_NOTHING
      const countEntries = rowsOf(rows).map(parseGrepCountLine)
      return {
        ...NO_RESULT,
        numFiles: Number(tail[2]),
        numMatches: Number(tail[1]),
        countEntries,
      }
    }
    default: {
      if (body === 'No files found') return FOUND_NOTHING
      const head = FILES_HEAD.exec(body)
      if (!head) return null
      const filenames = rowsOf(body.slice(head[0].length))
      return { ...NO_RESULT, numFiles: Number(head[1]), filenames }
    }
  }
}

/** The Grep card's view of a call; result is null until a result arrives, or for a failure. */
export function buildGrepView(parsedArgs: unknown, result: GrepResult | null): FriendlyGrepView {
  const args = isPlainObject(parsedArgs) ? parsedArgs : {}
  return {
    kind: 'grep',
    displayName: '搜索关键词',
    pattern: getStringField(args, ['pattern']).trim(),
    path: getStringField(args, ['path']).trim(),
    glob: getStringField(args, ['glob']).trim(),
    type: getStringField(args, ['type']).trim(),
    mode: grepMode(args),
    caseInsensitive: getBooleanField(args, ['-i']),
    multiline: getBooleanField(args, ['multiline']),
    headLimit: getStringField(args, ['head_limit']).trim(),
    offset: getStringField(args, ['offset']).trim(),
    ...(result ?? NO_RESULT),
  }
}
