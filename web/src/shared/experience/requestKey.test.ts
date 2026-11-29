import { describe, expect, it } from 'vitest'
import { requestKey } from './types'

describe('requestKey', () => {
  // A recording holds the stream in the profile it was recorded in, and the
  // client reads either: a recording from before the client asked for
  // profile 3 still replays.
  it('is the same request whichever profile the event stream asks for', () => {
    const recorded = requestKey('GET', '/api/branches/b1/events?run=r1')
    expect(requestKey('GET', '/api/branches/b1/events?profile=3&run=r1')).toBe(recorded)
    expect(requestKey('GET', 'http://h/api/branches/b1/events?run=r1&profile=3')).toBe(recorded)
  })

  it('still tells requests apart by every other parameter', () => {
    expect(requestKey('GET', '/api/branches/b1/events?profile=3&run=r2')).not.toBe(
      requestKey('GET', '/api/branches/b1/events?profile=3&run=r1')
    )
    expect(requestKey('GET', '/api/branches/b1/events?profile=3&from=round')).toBe(
      'GET /api/branches/b1/events?from=round'
    )
  })
})
