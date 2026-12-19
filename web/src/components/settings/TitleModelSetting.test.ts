import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { fetchOfficialChannels } from '@/features/provider/api/providerApi'
import { fetchMachines } from '@/features/machines/api/machineApi'
import { useModelCatalogStore, useProviderStore } from '@/features/provider'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import TitleModelSetting from './TitleModelSetting.vue'
import { fillStores, model } from './agents/agentPages.testkit'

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
  fillStores([])
  const catalog = useModelCatalogStore()
  catalog.models = [
    ...catalog.models,
    model('image-only', 'Image Only', {
      modalities: { in: ['text'], out: ['image'] },
      supportsTools: false,
    }),
  ]
  const providers = useProviderStore().providers
  if (providers[0]) {
    providers[0].bindings.push({ modelId: 'image-only', supportedFormats: ['openai'] })
  }
  store = usePreferenceStore()
  store.titleSummaryEnabled = true
  store.titleSummaryModel = ''
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  document.body.innerHTML = ''
})

const open = async () => {
  wrapper = mount(TitleModelSetting, { attachTo: document.body })
  await flushPromises()
  return wrapper
}
const valueButton = (w: VueWrapper) => w.get('button[aria-haspopup="dialog"]')
const options = () => [...document.querySelectorAll<HTMLElement>('[role="option"]')]
const option = (text: string) => options().find((o) => o.textContent?.includes(text))

describe('TitleModelSetting', () => {
  it('shows 默认 when unset and excludes image-only models from picker options', async () => {
    const w = await open()
    expect(w.text()).toContain('标题总结模型')
    expect(valueButton(w).text()).toBe('默认')

    await valueButton(w).trigger('click')
    expect(fetchOfficialChannels).toHaveBeenCalledTimes(1)
    expect(fetchMachines).toHaveBeenCalledTimes(1)
    const texts = options().map((o) => o.textContent ?? '')
    expect(texts[0]).toContain('默认（跟随对话模型）')
    expect(texts.some((t) => t.includes('Claude Opus 5.5'))).toBe(true)
    expect(texts.some((t) => t.includes('Image Only'))).toBe(false)
  })

  it('veils the picker button when title summarization is turned off', async () => {
    store.titleSummaryEnabled = false
    const w = await open()
    expect(valueButton(w).attributes('disabled')).toBeDefined()
    expect(valueButton(w).attributes('data-veiled')).toBe('true')
  })

  it('saves chosen model and clears back to default', async () => {
    const save = vi.spyOn(store, 'setTitleSummaryModel').mockResolvedValue()
    const w = await open()
    await valueButton(w).trigger('click')
    option('Claude Opus 5.5')!.click()
    await flushPromises()
    expect(save).toHaveBeenCalledWith('claude-opus-5-5')
    expect(w.emitted('save')).toHaveLength(1)

    store.titleSummaryModel = 'claude-opus-5-5'
    await flushPromises()
    expect(valueButton(w).text()).toBe('Claude Opus 5.5')

    await valueButton(w).trigger('click')
    options()[0]!.click()
    await flushPromises()
    expect(save).toHaveBeenCalledWith('')
  })

  it('warns when the configured title summary model cannot output text', async () => {
    store.titleSummaryModel = 'image-only'
    const w = await open()
    expect(w.text()).toContain('该模型不支持文本生成，请重新选择')
  })
})
