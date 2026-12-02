import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { fetchOfficialChannels } from '@/features/provider/api/providerApi'
import { fetchMachines } from '@/features/machines/api/machineApi'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import MemoryModelSetting from './MemoryModelSetting.vue'
import { fillStores } from './agents/agentPages.testkit'

vi.mock('@/features/provider/api/providerApi', () => ({
  fetchOfficialChannels: vi.fn(async () => []),
}))
vi.mock('@/features/machines/api/machineApi', () => ({
  fetchMachines: vi.fn(async () => []),
}))

let wrapper: VueWrapper | undefined
let store: ReturnType<typeof usePreferenceStore>
beforeEach(() => {
  vi.clearAllMocks()
  // The catalog holds Grok 5 and Claude Opus 5.5.
  fillStores([])
  store = usePreferenceStore()
  store.memoryEnabled = true
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  document.body.innerHTML = ''
})

const open = async () => {
  wrapper = mount(MemoryModelSetting, { attachTo: document.body })
  await flushPromises()
  return wrapper
}
const valueButton = (w: VueWrapper) => w.get('button[aria-haspopup="dialog"]')
const options = () => [...document.querySelectorAll<HTMLElement>('[role="option"]')]
const option = (text: string) => options().find((o) => o.textContent?.includes(text))
const dialog = () => document.querySelector('[role="dialog"]')
const NO_DEFAULT = '不选时用各会话自己的模型。'
const WITH_DEFAULT =
  '不选时用服务端默认的记忆模型（Grok 5）；服务端也未配置时，用各会话自己的模型。'
const VEIL = '开启记忆后可选'
const line = (w: VueWrapper, text: string) => w.findAll('span').find((s) => s.text() === text)!

describe('the memory model row', () => {
  it('reads 默认 while no model is chosen, saying it means each conversation’s own', async () => {
    const w = await open()
    expect(valueButton(w).text()).toBe('默认')
    expect(w.text()).toContain('记忆模型')
    expect(line(w, NO_DEFAULT).isVisible()).toBe(true)
    expect(line(w, VEIL).isVisible()).toBe(false)
    await valueButton(w).trigger('click')
    expect(options()[0]!.textContent?.trim()).toBe('跟随会话模型')
  })

  it('names the deployment default where the server has one', async () => {
    store.memoryDefaultModel = 'grok-5'
    const w = await open()
    expect(valueButton(w).text()).toBe('默认')
    expect(line(w, WITH_DEFAULT).isVisible()).toBe(true)
    await valueButton(w).trigger('click')
    expect(options()[0]!.textContent?.trim()).toBe('默认（Grok 5）')
  })

  it('reads the chosen model by its name', async () => {
    store.memoryModel = 'claude-opus-5-5'
    const w = await open()
    expect(valueButton(w).text()).toBe('Claude Opus 5.5')
  })

  it('says what is wrong with a chosen model, as the agent page does, while memory is on', async () => {
    store.memoryModel = 'gone-model'
    const w = await open()
    expect(w.text()).toContain('模型已删除，请重新选择')
    store.memoryEnabled = false
    await flushPromises()
    expect(w.text()).not.toContain('模型已删除，请重新选择')
  })

  it('reads balances and computers again when the picker opens, not before', async () => {
    const w = await open()
    expect(fetchOfficialChannels).not.toHaveBeenCalled()
    expect(fetchMachines).not.toHaveBeenCalled()
    await valueButton(w).trigger('click')
    expect(fetchOfficialChannels).toHaveBeenCalledTimes(1)
    expect(fetchMachines).toHaveBeenCalledTimes(1)
  })

  it('opens the picker and saves the model picked through the store', async () => {
    const save = vi.spyOn(store, 'setMemoryModel').mockResolvedValue()
    const w = await open()
    await valueButton(w).trigger('click')
    expect(dialog()).not.toBeNull()
    option('Claude Opus 5.5')!.click()
    await flushPromises()
    expect(save).toHaveBeenCalledWith('claude-opus-5-5')
    expect(w.emitted('save')).toHaveLength(1)
    expect(dialog()).toBeNull()
  })

  it('saves an empty id when the first row is picked', async () => {
    store.memoryModel = 'grok-5'
    const save = vi.spyOn(store, 'setMemoryModel').mockResolvedValue()
    const w = await open()
    await valueButton(w).trigger('click')
    options()[0]!.click()
    await flushPromises()
    expect(save).toHaveBeenCalledWith('')
  })

  it('saves nothing when the model already chosen is picked again', async () => {
    store.memoryModel = 'grok-5'
    const save = vi.spyOn(store, 'setMemoryModel').mockResolvedValue()
    const w = await open()
    await valueButton(w).trigger('click')
    option('Grok 5')!.click()
    await flushPromises()
    expect(save).not.toHaveBeenCalled()
    expect(w.emitted('save')).toBeUndefined()
  })

  it('cannot be opened again until the server answers a save, success or failure', async () => {
    let settle!: (fail: boolean) => void
    vi.spyOn(store, 'setMemoryModel').mockImplementation(
      () => new Promise((resolve, reject) => (settle = (fail) => (fail ? reject() : resolve())))
    )
    const w = await open()
    await valueButton(w).trigger('click')
    option('Grok 5')!.click()
    await flushPromises()
    // The panel handles the failure; here it is only kept from going unhandled.
    const saved = w.emitted('save')![0]![0] as Promise<void>
    void saved.catch(() => undefined)
    expect(valueButton(w).attributes('disabled')).toBeDefined()
    await valueButton(w).trigger('click')
    expect(dialog()).toBeNull()

    settle(true)
    await flushPromises()
    expect(valueButton(w).attributes('disabled')).toBeUndefined()
    await valueButton(w).trigger('click')
    expect(dialog()).not.toBeNull()
  })

  it('closes the picker when memory is turned off elsewhere', async () => {
    const w = await open()
    await valueButton(w).trigger('click')
    expect(dialog()).not.toBeNull()
    store.memoryEnabled = false
    await flushPromises()
    expect(dialog()).toBeNull()
  })

  it('stays in place, veiled and not clickable, while memory is off', async () => {
    store.memoryEnabled = false
    store.memoryModel = 'grok-5'
    const w = await open()
    const button = valueButton(w)
    expect(button.attributes('disabled')).toBeDefined()
    expect(button.attributes('data-veiled')).toBe('true')
    expect(button.text()).toBe('Grok 5')
    expect(w.text()).toContain('记忆模型')
    expect(line(w, VEIL).isVisible()).toBe(true)
    expect(line(w, NO_DEFAULT).isVisible()).toBe(false)
    await button.trigger('click')
    expect(dialog()).toBeNull()
  })

  it('says when paused upkeep retries, only while memory is on', async () => {
    const at = new Date(2026, 11, 1, 18, 5)
    store.memoryRetryAt = at.toISOString()
    const w = await open()
    expect(w.text()).toContain('记忆整理暂停中，将于 18:05 自动重试')
    store.memoryEnabled = false
    await flushPromises()
    expect(w.text()).not.toContain('记忆整理暂停中')
    store.memoryEnabled = true
    store.memoryRetryAt = ''
    await flushPromises()
    expect(w.text()).not.toContain('记忆整理暂停中')
  })
})
