import { beforeEach, describe, expect, it, vi } from 'vitest'
import { preflightTerminal } from '../api/terminalApi'
import { useContainerTerminalStore } from './containerTerminalStore'

vi.mock('../api/terminalApi', () => ({ preflightTerminal: vi.fn() }))

describe('container terminal store', () => {
  beforeEach(() => vi.mocked(preflightTerminal).mockResolvedValue())

  it('opens one tab per container and focuses an existing shell without reconnecting', async () => {
    const store = useContainerTerminalStore()
    await store.open({ id: 'container-123456', state: 'running' })
    await store.open({ id: 'container-123456', state: 'running' })

    expect(store.tabs).toHaveLength(1)
    expect(store.activeContainerId).toBe('container-123456')
    expect(store.activationToken).toBe(2)
    expect(preflightTerminal).toHaveBeenCalledTimes(1)
  })

  it('reuses an in-flight open for the same container', async () => {
    let finishPreflight: (() => void) | undefined
    vi.mocked(preflightTerminal).mockImplementationOnce(
      () => new Promise<void>((resolve) => (finishPreflight = resolve))
    )
    const store = useContainerTerminalStore()

    const first = store.open({ id: 'container-123456', state: 'running' })
    const second = store.open({ id: 'container-123456', state: 'running' })
    expect(preflightTerminal).toHaveBeenCalledTimes(1)

    finishPreflight?.()
    await Promise.all([first, second])
    expect(store.tabs).toHaveLength(1)
    expect(store.activeContainerId).toBe('container-123456')
    expect(store.activationToken).toBe(2)
  })

  it('rejects stopped containers before preflight and surfaces preflight failures', async () => {
    const store = useContainerTerminalStore()
    await expect(store.open({ id: 'stopped', state: 'exited' })).rejects.toThrow('not running')
    expect(preflightTerminal).not.toHaveBeenCalled()

    vi.mocked(preflightTerminal).mockRejectedValueOnce(new Error('Forbidden'))
    await expect(store.open({ id: 'private', state: 'running' })).rejects.toThrow('Forbidden')
    expect(store.openError).toBe('Forbidden')
    expect(store.tabs).toHaveLength(0)
  })

  it('tracks state transitions, retries with a new generation, and closes deterministically', async () => {
    const store = useContainerTerminalStore()
    await store.open({ id: 'one', state: 'running' })
    await store.open({ id: 'two', state: 'running' })
    store.update('two', 'exited', { exitCode: 9 })
    expect(store.activeTab).toMatchObject({ status: 'exited', exitCode: 9 })

    store.retry('two')
    expect(store.activeTab).toMatchObject({ status: 'connecting', exitCode: null, generation: 1 })
    store.close('two')
    expect(store.activeContainerId).toBe('one')
    store.closeAll()
    expect(store.tabs).toHaveLength(0)
    expect(store.activeContainerId).toBeNull()
  })
})
