// Lays a tool call's raw text out for reading without changing a character of it.
//
// Every character on screen is one of the text's own, in order. Layout adds only line
// breaks and indentation (drawn by CSS, never characters), colour, and marks after
// characters that would otherwise not show (CSS generated content, which is neither
// selectable nor copied). The one exception is a multi-line JSON string shown as its
// decoded value; its source is JSON.stringify of that value. `sourceOf` inverts a
// layout by exactly the rules the panel's legend states, and the tests hold every
// layout, and every prefix of a streamed one, to it.

export type TokenKind = 'key' | 'string' | 'number' | 'literal' | 'punct' | 'space' | 'text'
export type Mark = 'tab' | 'trail' | 'ctrl' | 'hidden'

/** A piece of the text: its own characters, and for a mark, what to draw after them. */
export interface Run {
  text: string
  kind: TokenKind
  mark?: Mark
  label?: string
}

/** A real line: its number as shown (its own, Read's, or '–' for none), then its text. */
export interface Line {
  no: string
  /** Read's own number and the tab after it, which the gutter shows as `no`. */
  own?: string
  runs: Run[]
  /** A JSON value laid out under this line's text: the rest of the line. */
  rows?: Row[]
}

/** A multi-line JSON string, shown as its decoded value. */
export interface StringBlock {
  kind: 'block'
  lines: Line[]
  /** Still streaming: the string has not closed. */
  open: boolean
}

/** One member of laid-out JSON: its depth, then its tokens in order. */
export interface Row {
  depth: number
  items: (Run | StringBlock)[]
}

export type JsonStyle = 'compact' | 'spaced'

export type SourceLayout =
  | {
      mode: 'json'
      /** Null while streaming, until a colon or comma shows which style it is. */
      style: JsonStyle | null
      partial: boolean
      rows: Row[]
    }
  | { mode: 'read'; lines: Line[] }
  | { mode: 'text'; lines: Line[] }

const lastOf = <T>(items: readonly T[]): T | undefined => items[items.length - 1]

/** Minimum gutter width in characters for a list of lines (at least 2 for calm rhythm). */
export function gutterDigits(lines: readonly Line[]): number {
  let width = 2
  for (const line of lines) {
    if (line.no.length > width) width = line.no.length
  }
  return width
}

/** ES2020-safe check that a string contains no unpaired UTF-16 surrogates. */
function isWellFormedUtf16(text: string): boolean {
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i)
    if (code >= 0xd800 && code <= 0xdbff) {
      const next = text.charCodeAt(i + 1)
      if (!(next >= 0xdc00 && next <= 0xdfff)) return false
      i++
    } else if (code >= 0xdc00 && code <= 0xdfff) {
      return false
    }
  }
  return true
}

// ---- Characters that do not show ----

// C0 and C1 controls except tab and line feed, plus DEL.
// eslint-disable-next-line no-control-regex
const CONTROL = /[\x00-\x08\x0b-\x1f\x7f-\x9f]/
// Invisible, direction-changing, or space-like but not ASCII space.
const HIDDEN = /[\p{Default_Ignorable_Code_Point}\p{Bidi_Control}\u2028\u2029]|(?! )\p{Zs}/u
const SPECIAL = new RegExp(`\\t|${CONTROL.source}|${HIDDEN.source}`, 'gu')

const codePoint = (char: string) =>
  `U+${(char.codePointAt(0) ?? 0).toString(16).toUpperCase().padStart(4, '0')}`

const controlPicture = (char: string) => {
  const code = char.codePointAt(0) ?? 0
  if (code < 0x20) return String.fromCodePoint(0x2400 + code)
  if (code === 0x7f) return '\u2421'
  return codePoint(char)
}

/** `text` as runs of `kind`, with the characters that do not show marked. */
function markRuns(text: string, kind: TokenKind, out: Run[]) {
  let at = 0
  for (const match of text.matchAll(SPECIAL)) {
    const index = match.index ?? 0
    if (index > at) out.push({ text: text.slice(at, index), kind })
    const char = match[0]
    if (char === '\t') out.push({ text: char, kind, mark: 'tab' })
    else if (CONTROL.test(char))
      out.push({ text: char, kind, mark: 'ctrl', label: controlPicture(char) })
    else out.push({ text: char, kind, mark: 'hidden', label: codePoint(char) })
    at = index + char.length
  }
  if (at < text.length) out.push({ text: text.slice(at), kind })
}

/** One real line's runs: spaces before its end are marked, each a run of its own. */
function lineRuns(text: string, kind: TokenKind): Run[] {
  const trimmed = text.replace(/ +$/, '')
  const runs: Run[] = []
  markRuns(trimmed, kind, runs)
  for (let i = trimmed.length; i < text.length; i++) runs.push({ text: ' ', kind, mark: 'trail' })
  return runs
}

const splitLines = (text: string) => text.split('\n')

// ---- JSON tokens, kept as written ----

interface Token {
  kind: TokenKind | 'open' | 'close' | 'colon' | 'comma'
  text: string
  /** A string that has not closed (the text ends inside it). */
  open?: boolean
  /** Half-written escape sequence at the end of an open streamed string. */
  held?: string
}

type Status = 'complete' | 'prefix' | 'invalid'

const LITERALS = ['true', 'false', 'null']
const ESCAPE = /\\(?:["\\/bfnrt]|u[0-9a-fA-F]{4})/y
const isAsciiDigit = (char: string | undefined): boolean =>
  char !== undefined && char >= '0' && char <= '9'

/** The string token starting at `at`, or null when malformed. */
function readString(text: string, at: number): { end: number; open: boolean; held: string } | null {
  let i = at + 1
  while (i < text.length) {
    const char = text.charAt(i)
    if (char === '"') return { end: i + 1, open: false, held: '' }
    if (char === '\\') {
      ESCAPE.lastIndex = i
      if (ESCAPE.test(text)) {
        i = ESCAPE.lastIndex
        continue
      }
      // An escape cut off by the end of the text is still a valid streamed prefix.
      const tail = text.slice(i)
      return /^\\(u[0-9a-fA-F]{0,3})?$/.test(tail)
        ? { end: text.length, open: true, held: tail }
        : null
    }
    if (char < ' ') return null
    i++
  }
  return { end: text.length, open: true, held: '' }
}

/**
 * The JSON number token (or strict streamed prefix at EOF) starting at `at`, or null when
 * malformed. Rejects invalid starts like `.5`, `e+1`, `-.`, and incomplete tokens followed
 * by non-EOF characters (e.g. `1. `, `1e,`).
 */
function readNumber(text: string, at: number): { end: number; open: boolean } | null {
  let i = at
  if (text[i] === '-') {
    i++
    if (i === text.length) return { end: i, open: true }
  }
  const first = text[i]
  if (first === '0') {
    i++
  } else if (first !== undefined && first >= '1' && first <= '9') {
    i++
    while (isAsciiDigit(text[i])) i++
  } else {
    return null
  }
  if (text[i] === '.') {
    i++
    if (i === text.length) return { end: i, open: true }
    if (!isAsciiDigit(text[i])) return null
    while (isAsciiDigit(text[i])) i++
  }
  if (text[i] === 'e' || text[i] === 'E') {
    i++
    if (i === text.length) return { end: i, open: true }
    if (text[i] === '+' || text[i] === '-') {
      i++
      if (i === text.length) return { end: i, open: true }
    }
    if (!isAsciiDigit(text[i])) return null
    while (isAsciiDigit(text[i])) i++
  }
  return { end: i, open: false }
}

export function lexJson(text: string): { tokens: Token[]; status: Status } {
  const tokens: Token[] = []
  type Expect = 'value' | 'value-or-close' | 'key' | 'key-or-close' | 'colon' | 'comma-or-close'
  const stack: ('{' | '[')[] = []
  let expected: Expect = 'value'
  const expect = () => expected
  let done = false
  const afterValue = () => {
    if (stack.length === 0) done = true
    expected = 'comma-or-close'
  }
  let i = 0
  while (i < text.length) {
    const char = text.charAt(i)
    if (char === ' ' || char === '\n' || char === '\t' || char === '\r') {
      let j = i
      while (j < text.length && ' \n\t\r'.includes(text.charAt(j))) j++
      tokens.push({ kind: 'space', text: text.slice(i, j) })
      i = j
      continue
    }
    if (done) return { tokens, status: 'invalid' }
    if (char === '"') {
      if (!['value', 'value-or-close', 'key', 'key-or-close'].includes(expect()))
        return { tokens, status: 'invalid' }
      const read = readString(text, i)
      if (!read) return { tokens, status: 'invalid' }
      const isKey = expect() === 'key' || expect() === 'key-or-close'
      tokens.push({
        kind: isKey ? 'key' : 'string',
        text: text.slice(i, read.end),
        open: read.open,
        held: read.held,
      })
      i = read.end
      if (read.open) return { tokens, status: 'prefix' }
      if (isKey) expected = 'colon'
      else afterValue()
      continue
    }
    if (char === '{' || char === '[') {
      if (expect() !== 'value' && expect() !== 'value-or-close')
        return { tokens, status: 'invalid' }
      stack.push(char)
      tokens.push({ kind: 'open', text: char })
      expected = char === '{' ? 'key-or-close' : 'value-or-close'
      i++
      continue
    }
    if (char === '}' || char === ']') {
      const top = lastOf(stack)
      const closes = char === '}' ? '{' : '['
      const allowed =
        top === closes &&
        (expect() === 'comma-or-close' ||
          (char === '}' && expect() === 'key-or-close') ||
          (char === ']' && expect() === 'value-or-close'))
      if (!allowed) return { tokens, status: 'invalid' }
      stack.pop()
      tokens.push({ kind: 'close', text: char })
      i++
      afterValue()
      continue
    }
    if (char === ':') {
      if (expect() !== 'colon') return { tokens, status: 'invalid' }
      tokens.push({ kind: 'colon', text: char })
      expected = 'value'
      i++
      continue
    }
    if (char === ',') {
      if (expect() !== 'comma-or-close' || stack.length === 0) return { tokens, status: 'invalid' }
      tokens.push({ kind: 'comma', text: char })
      expected = lastOf(stack) === '{' ? 'key' : 'value'
      i++
      continue
    }
    if (expect() !== 'value' && expect() !== 'value-or-close') return { tokens, status: 'invalid' }
    if (char === '-' || isAsciiDigit(char)) {
      const read = readNumber(text, i)
      if (!read) return { tokens, status: 'invalid' }
      tokens.push({ kind: 'number', text: text.slice(i, read.end) })
      i = read.end
      if (read.open) return { tokens, status: 'prefix' }
      afterValue()
      continue
    }
    const literal = LITERALS.find((word) => text.startsWith(word, i))
    if (literal) {
      tokens.push({ kind: 'literal', text: literal })
      i += literal.length
      afterValue()
      continue
    }
    const rest = text.slice(i)
    if (rest.length > 0 && LITERALS.some((word) => word.startsWith(rest))) {
      tokens.push({ kind: 'literal', text: rest })
      return { tokens, status: 'prefix' }
    }
    return { tokens, status: 'invalid' }
  }
  return { tokens, status: done ? 'complete' : 'prefix' }
}

/**
 * Whether the JSON's whitespace is all of one of the two single-line styles: the
 * style, undefined while nothing has shown it yet, null when it is neither.
 */
function styleOf(tokens: Token[]): JsonStyle | null | undefined {
  let style: JsonStyle | null | undefined
  const settle = (next: JsonStyle) => {
    if (style && style !== next) return false
    style = next
    return true
  }
  for (let i = 0; i < tokens.length; i++) {
    const token = tokens[i]
    if (!token) continue
    const next = tokens[i + 1]
    if (token.kind === 'space') {
      const before = tokens[i - 1]
      if (token.text !== ' ' || !before || (before.kind !== 'colon' && before.kind !== 'comma'))
        return null
      continue
    }
    if (token.kind !== 'colon' && token.kind !== 'comma') continue
    if (!next) continue
    if (!settle(next.kind === 'space' ? 'spaced' : 'compact')) return null
  }
  return style
}

// ---- JSON layout ----

// A string decodes to the block that shows it when its completed prefix contains a real
// newline, JSON.stringify gives that exact prefix back (canonical JS escapes), and
// nothing in it is an unpaired UTF-16 surrogate. While streaming, a trailing partial
// escape (`token.held`) is rendered right after the open block so the card never flickers.
function blockOf(token: Token): StringBlock | null {
  if (!token.open && token.held) return null
  const raw = token.open && token.held ? token.text.slice(0, -token.held.length) : token.text
  if (!raw.includes('\\n')) return null
  const body = token.open ? `${raw}"` : raw
  let value: string
  try {
    value = JSON.parse(body) as string
  } catch {
    return null
  }
  if (!value.includes('\n')) return null
  if (JSON.stringify(value) !== body || !isWellFormedUtf16(value)) return null
  const lines = splitLines(value).map((line, index) => ({
    no: String(index + 1),
    runs: lineRuns(line, 'string'),
  }))
  return { kind: 'block', lines, open: !!token.open }
}

function nextSignificantKind(tokens: readonly Token[], from: number): Token['kind'] | undefined {
  for (let j = from; j < tokens.length; j++) {
    const kind = tokens[j]?.kind
    if (kind && kind !== 'space') return kind
  }
  return undefined
}

function jsonRows(tokens: readonly Token[]): Row[] {
  const rows: Row[] = []
  let row: Row = { depth: 0, items: [] }
  let prevSignificant: Token['kind'] | undefined
  const start = (depth: number) => {
    if (row.items.length) rows.push(row)
    row = { depth, items: [] }
  }
  for (let i = 0; i < tokens.length; i++) {
    const token = tokens[i]
    if (!token) continue
    switch (token.kind) {
      case 'open': {
        markRuns(token.text, 'punct', row.items as Run[])
        // An empty container stays on its line.
        if (nextSignificantKind(tokens, i + 1) !== 'close') start(row.depth + 1)
        prevSignificant = 'open'
        break
      }
      case 'close': {
        if (prevSignificant !== 'open') start(Math.max(0, row.depth - 1))
        row.items.push({ text: token.text, kind: 'punct' })
        prevSignificant = 'close'
        break
      }
      case 'comma': {
        row.items.push({ text: token.text, kind: 'punct' })
        // The space after it (a spaced original) stays at the end of this row.
        const nextSpace = tokens[i + 1]
        if (nextSpace?.kind === 'space') {
          row.items.push({ text: nextSpace.text, kind: 'space' })
          i++
        }
        start(row.depth)
        prevSignificant = 'comma'
        break
      }
      case 'colon':
        row.items.push({ text: token.text, kind: 'punct' })
        prevSignificant = 'colon'
        break
      case 'space':
        row.items.push({ text: token.text, kind: 'space' })
        break
      case 'string': {
        const block = blockOf(token)
        if (block) {
          row.items.push(block)
          if (token.open && token.held) row.items.push({ text: token.held, kind: 'string' })
        } else {
          markRuns(token.text, 'string', row.items as Run[])
        }
        prevSignificant = 'string'
        break
      }
      default:
        markRuns(token.text, token.kind as TokenKind, row.items as Run[])
        prevSignificant = token.kind
    }
  }
  if (row.items.length) rows.push(row)
  return rows
}

function layoutJson(text: string, streaming: boolean): SourceLayout | null {
  const { tokens, status } = lexJson(text)
  if (status === 'invalid' || (status === 'prefix' && !streaming)) return null
  const firstToken = tokens[0]
  const lastToken = lastOf(tokens)
  if (!firstToken || firstToken.kind === 'space') return null
  if (status === 'complete' && lastToken?.kind === 'space') return null
  const style = styleOf(tokens)
  if (style === null) return null
  const rows = jsonRows(tokens)
  // Mark a trailing space on a streaming prefix (`{"a": 1, ` vs `{"a": 1,`) so it stays visible.
  if (status === 'prefix' && lastToken?.kind === 'space') {
    const lastRow = lastOf(rows)
    const lastItem = lastRow ? lastOf(lastRow.items) : undefined
    if (lastItem && lastItem.kind === 'space') lastItem.mark = 'trail'
  }
  return {
    mode: 'json',
    // Text with no colon or comma has no whitespace at all.
    style: style ?? (status === 'complete' ? 'compact' : null),
    partial: status === 'prefix',
    rows,
  }
}

// ---- Text ----

const READ_LINE = /^(0|[1-9]\d*)\t/

/** Read's own numbered lines, if they are one run counting up by one. */
function layoutRead(text: string): SourceLayout | null {
  const raw = splitLines(text)
  let first = -1
  let last = -1
  let lastNo = -1
  for (let i = 0; i < raw.length; i++) {
    const match = READ_LINE.exec(raw[i] ?? '')
    const digits = match?.[1]
    if (!digits) continue
    if (digits.length > 15) return null
    const num = Number(digits)
    if (!Number.isSafeInteger(num)) return null
    if (first < 0) first = i
    else if (i !== last + 1 || num !== lastNo + 1) return null
    last = i
    lastNo = num
  }
  if (first < 0) return null
  const lines = raw.map((line, i): Line => {
    const match = i >= first && i <= last ? READ_LINE.exec(line) : null
    const digits = match?.[1]
    if (!match || !digits) return { no: '–', runs: lineRuns(line, 'text') }
    // The number and its tab are the line's own; the gutter shows the number.
    return { no: digits, own: match[0], runs: lineRuns(line.slice(match[0].length), 'text') }
  })
  return { mode: 'read', lines }
}

const LINKS = 'Links: '

function layoutText(text: string, tool: string): SourceLayout {
  const lines = splitLines(text).map((line, i): Line => {
    if (tool === 'WebSearch' && line.startsWith(LINKS)) {
      const json = layoutJson(line.slice(LINKS.length), false)
      if (json?.mode === 'json' && json.style === 'compact')
        return { no: String(i + 1), runs: [{ text: LINKS, kind: 'text' }], rows: json.rows }
    }
    return { no: String(i + 1), runs: lineRuns(line, 'text') }
  })
  return { mode: 'text', lines }
}

/**
 * The layout of one block of a call: its arguments, or its result. Arguments are
 * read as JSON while they stream; a result is laid out only once it is whole.
 */
export function layoutSource(
  text: string,
  { tool, part, streaming = false }: { tool: string; part: 'args' | 'result'; streaming?: boolean }
): SourceLayout {
  const json = layoutJson(text, part === 'args' && streaming)
  if (json) return json
  if (part === 'result' && tool === 'Read') {
    const read = layoutRead(text)
    if (read) return read
  }
  return layoutText(text, tool)
}

// ---- The inverse: what a reader does to get the text back ----

const blockValue = (block: StringBlock) =>
  block.lines.map((line) => line.runs.map((run) => run.text).join('')).join('\n')
const blockText = (block: StringBlock): string => {
  const encoded = JSON.stringify(blockValue(block))
  // An open block has not closed yet: drop the synthetic closing quote.
  return block.open ? encoded.slice(0, -1) : encoded
}
const runsText = (items: (Run | StringBlock)[]): string =>
  items.map((item) => (item.kind === 'block' ? blockText(item) : item.text)).join('')

/** Rows joined back into one line; a block's source is JSON.stringify of its value. */
const rowsText = (rows: Row[]): string => rows.map((row) => runsText(row.items)).join('')

/** The exact text a layout was made from, rebuilt by the rules the legend states. */
export function sourceOf(layout: SourceLayout): string {
  if (layout.mode === 'json') return rowsText(layout.rows)
  return layout.lines
    .map((line) => (line.own ?? '') + runsText(line.runs) + (line.rows ? rowsText(line.rows) : ''))
    .join('\n')
}
