import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { fetchOfficialChannels } from '@/features/provider/api/providerApi'
import { fetchMachines } from '@/features/machines/api/machineApi'
import { useModelCatalogStore, useProviderStore } from '@/features/provider'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import ImageModelSetting from './ImageModelSetting.vue'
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
    model('gpt-image', 'GPT Image', {
      modalities: { in: ['text', 'image'], out: ['image'] },
      supportsTools: false,
    }),
  ]
  const providers = useProviderStore().providers
  if (providers[0]) {
    providers[0].bindings.push({ modelId: 'gpt-image', supportedFormats: ['openai'] })
  }
  store = usePreferenceStore()
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  document.body.innerHTML = ''
})

const open = async () => {
  wrapper = mount(ImageModelSetting, { attachTo: document.body })
  await flushPromises()
  return wrapper
}
const valueButton = (w: VueWrapper) => w.get('button[aria-haspopup="dialog"]')
const options = () => [...document.querySelectorAll<HTMLElement>('[role="option"]')]
const option = (text: string) => options().find((o) => o.textContent?.includes(text))

describe('ImageModelSetting', () => {
  it('shows 自动 when unset and filters picker options to image-capable models', async () => {
    const w = await open()
    expect(w.text()).toContain('默认画图模型')
    expect(valueButton(w).text()).toBe('自动')

    await valueButton(w).trigger('click')
    expect(fetchOfficialChannels).toHaveBeenCalledTimes(1)
    expect(fetchMachines).toHaveBeenCalledTimes(1)
    const texts = options().map((o) => o.textContent ?? '')
    expect(texts[0]).toContain('自动')
    expect(texts.some((t) => t.includes('GPT Image'))).toBe(true)
    expect(texts.some((t) => t.includes('Claude Opus 5.5'))).toBe(false)
  })

  it('saves chosen image model and clears with empty id', async () => {
    const save = vi.spyOn(store, 'setDefaultImageModel').mockResolvedValue()
    const w = await open()
    await valueButton(w).trigger('click')
    option('GPT Image')!.click()
    await flushPromises()
    expect(save).toHaveBeenCalledWith('gpt-image')
    expect(w.emitted('save')).toHaveLength(1)

    store.defaultImageModel = 'gpt-image'
    await flushPromises()
    expect(valueButton(w).text()).toBe('GPT Image')

    await valueButton(w).trigger('click')
    options()[0]!.click()
    await flushPromises()
    expect(save).toHaveBeenCalledWith('')
  })

  it('warns when the configured global default image model was deleted', async () => {
    store.defaultImageModel = 'gone-image-model'
    const w = await open()
    expect(w.text()).toContain('模型已删除，请重新选择')
  })

  it('warns when the configured global default image model no longer outputs images', async () => {
    store.defaultImageModel = 'claude-opus-5-5'
    const w = await open()
    expect(w.text()).toContain('该模型不支持画图，请重新选择')
  })
})
