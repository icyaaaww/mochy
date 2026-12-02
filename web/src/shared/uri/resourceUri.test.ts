// @vitest-environment node
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

import { parseResourceUri, type ParsedResourceUri } from './resourceUri'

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
