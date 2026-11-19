import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Mermaid } from 'mermaid'
import { createLazyMermaid, whenIdle } from './mermaidLoader'

function fakeMermaid() {
  const calls: string[] = []
  const instance = {
    initialize: vi.fn((cfg: { theme?: string }) => calls.push(`init:${cfg.theme}`)),
    render: vi.fn(async (id: string) => {
      calls.push(`render:${id}`)
      return { svg: `<svg id="${id}"/>`, diagramType: 'flowchart' }
    }),
  }
  return { instance, calls, asMermaid: instance as unknown as Mermaid }
}

describe('createLazyMermaid', () => {
  it('does not load the library until preload or render is requested', () => {
    const load = vi.fn()
    const lazy = createLazyMermaid(load)
    lazy.initialize({ startOnLoad: false, theme: 'default' })
    expect(load).not.toHaveBeenCalled()
  })

  it('replays every initialize in order before the first render', async () => {
    const fake = fakeMermaid()
    const lazy = createLazyMermaid(async () => fake.asMermaid)
    lazy.initialize({ theme: 'default' })
    lazy.initialize({ theme: 'dark' })

    const result = await lazy.render('g1', 'graph TD; A-->B')

    expect(result.svg).toBe('<svg id="g1"/>')
    expect(fake.calls).toEqual(['init:default', 'init:dark', 'render:g1'])
  })

  it('forwards initialize directly once loaded (theme switch after preload)', async () => {
    const fake = fakeMermaid()
    const lazy = createLazyMermaid(async () => fake.asMermaid)
    await lazy.preload()
    lazy.initialize({ theme: 'dark' })
    expect(fake.instance.initialize).toHaveBeenCalledTimes(1)
    expect(fake.calls).toEqual(['init:dark'])
  })

  it('render issued before preload finishes waits for the library', async () => {
    const fake = fakeMermaid()
    let resolve!: (m: Mermaid) => void
    const lazy = createLazyMermaid(() => new Promise<Mermaid>((r) => (resolve = r)))
    const rendering = lazy.render('g1', 'graph TD; A-->B')
    await Promise.resolve()
    expect(fake.instance.render).not.toHaveBeenCalled()

    resolve(fake.asMermaid)
    await expect(rendering).resolves.toMatchObject({ svg: '<svg id="g1"/>' })
  })

  it('loads the module only once across concurrent preload and render calls', async () => {
    const fake = fakeMermaid()
    const load = vi.fn(async () => fake.asMermaid)
    const lazy = createLazyMermaid(load)
    await Promise.all([
      lazy.preload(),
      lazy.render('a', 'x'),
      lazy.render('b', 'y'),
      lazy.preload(),
    ])
    await lazy.render('c', 'z')
    expect(load).toHaveBeenCalledTimes(1)
  })

  it('propagates a load failure to render and retries on the next call', async () => {
    const fake = fakeMermaid()
    const load = vi
      .fn<() => Promise<Mermaid>>()
      .mockRejectedValueOnce(new Error('Failed to fetch dynamically imported module'))
      .mockResolvedValueOnce(fake.asMermaid)
    const lazy = createLazyMermaid(load)
    lazy.initialize({ theme: 'default' })

    await expect(lazy.render('g1', 'x')).rejects.toThrow('Failed to fetch')
    await expect(lazy.render('g2', 'x')).resolves.toMatchObject({ svg: '<svg id="g2"/>' })
    expect(load).toHaveBeenCalledTimes(2)
    // Queued config survives the failed attempt and is applied to the eventual instance.
    expect(fake.calls).toEqual(['init:default', 'render:g2'])
  })

  it('propagates errors thrown by the real render (bad diagram syntax)', async () => {
    const fake = fakeMermaid()
    fake.instance.render.mockRejectedValueOnce(new Error('Parse error'))
    const lazy = createLazyMermaid(async () => fake.asMermaid)
    await expect(lazy.render('g1', 'nonsense')).rejects.toThrow('Parse error')
  })
})

describe('whenIdle', () => {
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('uses requestIdleCallback with a timeout when available', () => {
    const ric = vi.fn((cb: () => void) => {
      cb()
      return 1
    })
    vi.stubGlobal('requestIdleCallback', ric)
    const task = vi.fn()
    whenIdle(task, 1500)
    expect(ric).toHaveBeenCalledWith(expect.any(Function), { timeout: 1500 })
    expect(task).toHaveBeenCalledOnce()
  })

  it('falls back to a timer when requestIdleCallback is missing (iOS Safari)', () => {
    vi.useFakeTimers()
    vi.stubGlobal('requestIdleCallback', undefined)
    const task = vi.fn()
    whenIdle(task, 2000)
    vi.advanceTimersByTime(1999)
    expect(task).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    expect(task).toHaveBeenCalledOnce()
  })
})
