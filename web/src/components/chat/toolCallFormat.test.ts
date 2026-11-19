import { describe, expect, it } from 'vitest'
import { formatToolResult, parseToolPayload } from './toolCallFormat'

// parseToolPayload is the streaming-tolerant parser behind a tool call's args /
// result display. Requirements:
//  - mid-stream JSON prefixes resolve to progressively-formed structured objects
//    (the whole point — no more raw half-JSON jitter while streaming)
//  - a fully-closed JSON string parses identically to JSON.parse
//  - genuinely malformed (not merely incomplete) input falls back to the raw string
//  - non-string / empty / nullish inputs are passed through untouched
describe('parseToolPayload', () => {
  describe('streaming prefixes resolve to structured objects', () => {
    it('an unclosed object with an in-progress string value completes the closer', () => {
      // `{"query":"北` — value still being typed, missing the trailing `"}`.
      expect(parseToolPayload('{"query":"北')).toEqual({ query: '北' })
    })

    it('the value grows char-by-char across successive prefixes (no broken string)', () => {
      expect(parseToolPayload('{"query":"北')).toEqual({ query: '北' })
      expect(parseToolPayload('{"query":"北京')).toEqual({ query: '北京' })
      expect(parseToolPayload('{"query":"北京天气"}')).toEqual({ query: '北京天气' })
    })

    it('a bare open brace is an empty object, not an error', () => {
      expect(parseToolPayload('{')).toEqual({})
    })

    it('an opened-but-empty string value resolves to an empty string field', () => {
      expect(parseToolPayload('{"q":"')).toEqual({ q: '' })
    })

    it('a half-typed key (no value yet) drops to an empty object', () => {
      // The key isn't committed until its closing quote + colon arrive.
      expect(parseToolPayload('{"que')).toEqual({})
    })

    it('an unclosed array drops the trailing comma and returns the known items', () => {
      expect(parseToolPayload('[1,2,')).toEqual([1, 2])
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
        expect(parseToolPayload(json)).toEqual(JSON.parse(json))
      })
    }
  })

  describe('malformed input falls back to the raw string', () => {
    it('non-JSON garbage returns the original string', () => {
      // partial-json throws MalformedJSON (not merely incomplete) → catch → raw.
      expect(parseToolPayload('abc')).toBe('abc')
    })

    it('a leading garbage token returns the original string', () => {
      expect(parseToolPayload('}{')).toBe('}{')
    })
  })

  describe('non-string / empty / nullish passthrough', () => {
    it('undefined → undefined', () => {
      expect(parseToolPayload(undefined)).toBeUndefined()
    })
    it('null → undefined (treated as no payload)', () => {
      expect(parseToolPayload(null)).toBeUndefined()
    })
    it('empty string → empty string (no payload yet, not {})', () => {
      expect(parseToolPayload('')).toBe('')
    })
    it('an already-parsed object is returned as-is (same reference)', () => {
      const obj = { already: 'parsed' }
      expect(parseToolPayload(obj)).toBe(obj)
    })
    it('a number value is returned as-is', () => {
      expect(parseToolPayload(42)).toBe(42)
    })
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
