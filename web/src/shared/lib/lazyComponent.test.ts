import { defineComponent, isReactive } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import { lazyComponent } from './lazyComponent'

const Panel = defineComponent({ name: 'Panel', render: () => null })

describe('lazyComponent', () => {
  it('holds nothing until it is loaded, then the component itself', async () => {
    const importer = vi.fn(async () => ({ default: Panel }))
    const lazy = lazyComponent(importer)
    expect(lazy.component.value).toBeNull()
    expect(importer).not.toHaveBeenCalled()

    await expect(lazy.load()).resolves.toBe(Panel)
    expect(lazy.component.value).toBe(Panel)
    expect(isReactive(lazy.component.value)).toBe(false)
  })

  it('imports once for calls made while loading and after', async () => {
    const importer = vi.fn(async () => ({ default: Panel }))
    const lazy = lazyComponent(importer)
    await Promise.all([lazy.load(), lazy.load()])
    await lazy.load()
    expect(importer).toHaveBeenCalledTimes(1)
  })

  it('rejects a failed load and tries again on the next call', async () => {
    const failure = new Error('Failed to fetch dynamically imported module')
    const importer = vi
      .fn<() => Promise<{ default: typeof Panel }>>()
      .mockRejectedValueOnce(failure)
      .mockResolvedValueOnce({ default: Panel })
    const lazy = lazyComponent(importer)

    await expect(lazy.load()).rejects.toBe(failure)
    expect(lazy.component.value).toBeNull()
    await expect(lazy.load()).resolves.toBe(Panel)
    expect(importer).toHaveBeenCalledTimes(2)
  })
})
