import { describe, expect, it } from 'vitest'
import { formatToolResult, parseToolArgs, parseToolResult } from './toolCallFormat'

// parseToolArgs is the streaming-tolerant parser behind a tool call's args
// display. Requirements:
//  - mid-stream JSON prefixes resolve to progressively-formed structured objects
//    (the whole point — no more raw half-JSON jitter while streaming)
//  - a fully-closed JSON string parses identically to JSON.parse
//  - genuinely malformed (not merely incomplete) input falls back to the raw string
//  - non-string / empty / nullish inputs are passed through untouched
describe('parseToolArgs', () => {
  describe('streaming prefixes resolve to structured objects', () => {
    it('an unclosed object with an in-progress string value completes the closer', () => {
      // `{"query":"北` — value still being typed, missing the trailing `"}`.
      expect(parseToolArgs('{"query":"北')).toEqual({ query: '北' })
    })

    it('the value grows char-by-char across successive prefixes (no broken string)', () => {
      expect(parseToolArgs('{"query":"北')).toEqual({ query: '北' })
      expect(parseToolArgs('{"query":"北京')).toEqual({ query: '北京' })
      expect(parseToolArgs('{"query":"北京天气"}')).toEqual({ query: '北京天气' })
    })

    it('a bare open brace is an empty object, not an error', () => {
      expect(parseToolArgs('{')).toEqual({})
    })

    it('an opened-but-empty string value resolves to an empty string field', () => {
      expect(parseToolArgs('{"q":"')).toEqual({ q: '' })
    })

    it('a half-typed key (no value yet) drops to an empty object', () => {
      // The key isn't committed until its closing quote + colon arrive.
      expect(parseToolArgs('{"que')).toEqual({})
    })

    it('an unclosed array drops the trailing comma and returns the known items', () => {
      expect(parseToolArgs('[1,2,')).toEqual([1, 2])
    })
  })

  describe('closed JSON parses identically to JSON.parse', () => {
    const cases = [
      '{"a":1,"b":2}',
      '{"nested":{"x":[1,2,3]},"s":"hi"}',
      '[]',
      '{}',
      '"plain string"',
      '42',
      'true',
      'null',
    ]
    for (const json of cases) {
      it(`matches JSON.parse for ${json}`, () => {
        expect(parseToolArgs(json)).toEqual(JSON.parse(json))
      })
    }
  })

  describe('malformed input falls back to the raw string', () => {
    it('non-JSON garbage returns the original string', () => {
      // partial-json throws MalformedJSON (not merely incomplete) → catch → raw.
      expect(parseToolArgs('abc')).toBe('abc')
    })

    it('a leading garbage token returns the original string', () => {
      expect(parseToolArgs('}{')).toBe('}{')
    })
  })

  describe('non-string / empty / nullish passthrough', () => {
    it('undefined → undefined', () => {
      expect(parseToolArgs(undefined)).toBeUndefined()
    })
    it('null → undefined (treated as no payload)', () => {
      expect(parseToolArgs(null)).toBeUndefined()
    })
    it('empty string → empty string (no payload yet, not {})', () => {
      expect(parseToolArgs('')).toBe('')
    })
    it('an already-parsed object is returned as-is (same reference)', () => {
      const obj = { already: 'parsed' }
      expect(parseToolArgs(obj)).toBe(obj)
    })
    it('a number value is returned as-is', () => {
      expect(parseToolArgs(42)).toBe(42)
    })
  })
})

// parseToolResult reads a finished result (or a saved result's preview). A result
// arrives whole, so it is JSON only when all of it parses; otherwise it is the
// tool's text, even when it starts the way JSON does.
describe('parseToolResult', () => {
  it('parses a whole JSON result', () => {
    expect(parseToolResult('{"error":"denied"}')).toEqual({ error: 'denied' })
    expect(parseToolResult('[1,2]')).toEqual([1, 2])
  })

  it('keeps text that starts like JSON as text', () => {
    for (const text of [
      '[Skip to content](https://example.com/#main)\n\n# Title',
      '42-依据：同一 Invocation',
      '{"categories":\\["docs"\\]}',
    ]) {
      expect(parseToolResult(text)).toBe(text)
    }
  })

  it('keeps a cut-off JSON prefix as text instead of completing it', () => {
    expect(parseToolResult('{"path":"docs/","dest":"/root/do')).toBe(
      '{"path":"docs/","dest":"/root/do'
    )
  })

  it('passes no payload, an empty one and a parsed value through', () => {
    const obj = { already: 'parsed' }
    expect(parseToolResult(undefined)).toBeUndefined()
    expect(parseToolResult(null)).toBeUndefined()
    expect(parseToolResult('')).toBe('')
    expect(parseToolResult(obj)).toBe(obj)
  })
})

describe('formatToolResult', () => {
  it('renders a single-field error envelope as readable text', () => {
    expect(
      formatToolResult({
        error: String.raw`Syntax error: Src:\"\", Msg:\"\"`,
      })
    ).toBe('Syntax error: Src:"", Msg:""')
  })

  it('preserves structured output that contains additional fields', () => {
    expect(formatToolResult({ error: 'failed', code: 'INVALID_INPUT' })).toBe(
      '{\n  "error": "failed",\n  "code": "INVALID_INPUT"\n}'
    )
  })
})
