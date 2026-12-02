// @vitest-environment node
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

import {
  formatAttachmentUri,
  isAttachmentUri,
  mayHoldAttachmentUri,
  parseAttachmentUri,
  parseResourceUri,
  type ParsedResourceUri,
} from './resourceUri'

interface FixtureCase {
  in: string
  kind?: 'path' | 'space' | 'attachment'
  path?: string
  dir?: boolean
  node?: string
  idx?: number
  err?: 'malformed' | 'unknown'
  hint?: string
}

// The server's tests read the same file against its own parser.
const fixture = JSON.parse(
  readFileSync(
    fileURLToPath(new URL('../../../../internal/resourceuri/testdata/cases.json', import.meta.url)),
    'utf8'
  )
) as { parse: FixtureCase[]; format_space: { in: string; out: string }[] }

function expected(c: FixtureCase): ParsedResourceUri {
  if (c.err)
    return c.hint ? { kind: 'error', err: c.err, hint: c.hint } : { kind: 'error', err: c.err }
  if (c.kind === 'space') return { kind: 'space', path: c.path ?? '', dir: c.dir ?? false }
  if (c.kind === 'attachment') return { kind: 'attachment', node: c.node ?? '', idx: c.idx ?? -1 }
  return { kind: 'path', path: c.path ?? '' }
}

describe('parseResourceUri', () => {
  it('reads every shared case as the server does', () => {
    expect(fixture.parse.length).toBeGreaterThan(0)
    for (const c of fixture.parse) {
      expect(parseResourceUri(c.in), c.in).toEqual(expected(c))
    }
  })

  // The client writes space references only in the hint for a retired files://
  // reference, whose suffix was a raw space path; it escapes as the server's
  // FormatSpace does.
  it('escapes a retired files:// path in its hint as the server formats it', () => {
    for (const c of fixture.format_space) {
      expect(parseResourceUri(`files://${c.in}`), c.in).toEqual({
        kind: 'error',
        err: 'unknown',
        hint: c.out,
      })
    }
  })
})

describe('attachment references', () => {
  it('reads the node and binary index of a valid reference', () => {
    expect(parseAttachmentUri('attachment:/n_1/0')).toEqual({ node: 'n_1', idx: 0 })
    expect(parseAttachmentUri('Attachment:/N-1/2147483647')).toEqual({
      node: 'N-1',
      idx: 2147483647,
    })
    expect(isAttachmentUri('attachment:/n1/3')).toBe(true)
  })

  it('agrees with the shared cases on every attachment reference', () => {
    for (const c of fixture.parse) {
      const valid = c.kind === 'attachment' && !c.err
      expect(isAttachmentUri(c.in), c.in).toBe(valid)
      if (valid) expect(parseAttachmentUri(c.in), c.in).toEqual({ node: c.node, idx: c.idx })
    }
  })

  it.each([
    undefined,
    '',
    'attachment:/n1',
    'attachment:/n1/01',
    'attachment:/n1/2147483648',
    `attachment:/${'n'.repeat(129)}/0`,
    'attachment:/n1/0.png',
    'attachment://n1/0',
    'space:/n1/0',
    '/tmp/n1/0',
  ])('refuses %s', (raw) => {
    expect(parseAttachmentUri(raw)).toBeUndefined()
    expect(isAttachmentUri(raw)).toBe(false)
  })

  it('formats the canonical reference that parses back to the same attachment', () => {
    expect(formatAttachmentUri({ node: 'n_1', idx: 2 })).toBe('attachment:/n_1/2')
    const canonical = formatAttachmentUri(parseAttachmentUri('ATTACHMENT:/n1/7')!)
    expect(canonical).toBe('attachment:/n1/7')
    expect(parseAttachmentUri(canonical)).toEqual({ node: 'n1', idx: 7 })
  })

  it('finds text that may hold a reference in any case of its scheme', () => {
    expect(mayHoldAttachmentUri('见 ![](attachment:/n1/0)')).toBe(true)
    expect(mayHoldAttachmentUri('见 ![](ATTACHMENT:/n1/0)')).toBe(true)
    expect(mayHoldAttachmentUri('见 [x]: Attachment:/n1/0')).toBe(true)
    expect(mayHoldAttachmentUri('普通回复，没有附件')).toBe(false)
  })
})
