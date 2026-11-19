import { describe, expect, it } from 'vitest'
import type { UserMachine } from '../types'
import { modelRequestState } from './modelRequests'

const m = (online: boolean, supports?: boolean) =>
  ({ online, supports_model_requests: supports }) as UserMachine

describe('modelRequestState', () => {
  it('is ready only online with a capable client', () => {
    expect(modelRequestState(m(true, true))).toBe('ready')
    expect(modelRequestState(m(true, false))).toBe('upgrade')
    // Older backends omit the field: the client cannot be told apart from an old one.
    expect(modelRequestState(m(true))).toBe('upgrade')
    expect(modelRequestState(m(false, true))).toBe('offline')
  })
})
