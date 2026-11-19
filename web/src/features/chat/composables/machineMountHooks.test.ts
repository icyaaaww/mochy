import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  machineMountHooks,
  registerMachineMountHooks,
  type MachineMountHooks,
} from './machineMountHooks'

const hooks = (): MachineMountHooks => ({
  pendingMount: vi.fn(),
  markSynced: vi.fn(),
  applyServerMount: vi.fn(),
  moveMount: vi.fn(),
})

describe('machineMountHooks', () => {
  const cleanups: Array<() => void> = []
  afterEach(() => cleanups.splice(0).forEach((fn) => fn()))

  it('is empty until the app shell registers an implementation', () => {
    expect(machineMountHooks()).toBeUndefined()
  })

  it('returns the registered implementation until it is unregistered', () => {
    const impl = hooks()
    const unregister = registerMachineMountHooks(impl)
    expect(machineMountHooks()).toBe(impl)
    unregister()
    expect(machineMountHooks()).toBeUndefined()
  })

  it('lets a later registration replace an earlier one; a stale unregister is a no-op', () => {
    const first = hooks()
    const second = hooks()
    const unregisterFirst = registerMachineMountHooks(first)
    cleanups.push(registerMachineMountHooks(second))
    unregisterFirst()
    expect(machineMountHooks()).toBe(second)
  })
})
