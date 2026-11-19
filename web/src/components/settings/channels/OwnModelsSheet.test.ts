import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { bindingRef, useModelCatalogStore, type CatalogModel } from '@/features/provider'
import OwnModelsSheet from './OwnModelsSheet.vue'

const model = (id: string, name: string): CatalogModel => ({
  id,
  name,
  description: '',
  providerPriorityEnabled: false,
  thinkingLevels: null,
  officialThinkingLevels: null,
  position: 0,
  createdAt: '',
  updatedAt: '',
})

let wrapper: VueWrapper | undefined
beforeEach(() => {
  setActivePinia(createPinia())
  useModelCatalogStore().models = [
    model('claude-opus-5-5', 'Claude Opus 5.5'),
    model('gemini-3-pro', 'Gemini 3 Pro'),
    model('grok-5', 'Grok 5'),
    model('qwen3.5-max', 'Qwen3.5 Max'),
  ]
})
afterEach(() => {
  wrapper?.unmount()
  document.body.innerHTML = ''
})

async function open() {
  wrapper = mount(OwnModelsSheet, {
    attachTo: document.body,
    props: {
      open: false,
      channel: {
        name: 'AiHubMix',
        bindings: [
          bindingRef('claude-opus-5-5', 'claude-opus-5-5'),
          bindingRef('x-ai/grok-5', 'grok-5'),
          bindingRef('qwen3.5-max', ''),
        ],
      },
    },
  })
  await wrapper.setProps({ open: true })
  await flushPromises()
  return wrapper
}
const rows = () => [...document.querySelectorAll<HTMLElement>('.dialog-scrim [role="checkbox"]')]
const row = (name: string) => rows().find((r) => r.textContent?.includes(name))!
const addButton = () =>
  [...document.querySelectorAll<HTMLButtonElement>('.dialog-scrim .ms-btn-primary')].find(
    (b) => b.textContent?.trim() === '添加'
  )!
const search = async (q: string) => {
  const input = document.querySelector<HTMLInputElement>('.dialog-scrim input[type="search"]')!
  input.value = q
  input.dispatchEvent(new Event('input'))
  await flushPromises()
}

describe('从我的模型中选择', () => {
  it('lists my models with their IDs; those on the channel are checked and marked', async () => {
    await open()
    expect(document.querySelector('.dialog-scrim h3')?.textContent).toBe('从我的模型中选择')
    expect(rows()).toHaveLength(4)
    expect(row('Gemini 3 Pro').textContent).toContain('gemini-3-pro')
    // Under its own ID, or linked under another.
    for (const name of ['Claude Opus 5.5', 'Grok 5']) {
      expect(row(name).getAttribute('aria-checked')).toBe('true')
      expect(row(name).getAttribute('aria-disabled')).toBe('true')
      expect(row(name).textContent).toContain('已添加')
    }
    // An unlinked ID of the same name is linked by adding the model, so it can be picked.
    expect(row('Qwen3.5 Max').getAttribute('aria-checked')).toBe('false')
  })

  it('cannot add until a model is picked, and ignores ones already added', async () => {
    const w = await open()
    expect(addButton().disabled).toBe(true)
    row('Claude Opus 5.5').click()
    await flushPromises()
    expect(addButton().disabled).toBe(true)
    row('Gemini 3 Pro').click()
    await flushPromises()
    expect(addButton().disabled).toBe(false)
    row('Gemini 3 Pro').click()
    await flushPromises()
    expect(addButton().disabled).toBe(true)
    expect(w.emitted('add')).toBeUndefined()
  })

  it('adds the picked models in the list order and closes', async () => {
    const w = await open()
    row('Qwen3.5 Max').click()
    row('Gemini 3 Pro').click()
    await flushPromises()
    expect(document.querySelector('.dialog-scrim')?.textContent).toContain('已选 2')
    addButton().click()
    expect(w.emitted('add')).toEqual([[['gemini-3-pro', 'qwen3.5-max']]])
    expect(w.emitted('close')).toHaveLength(1)
  })

  it('searches by name or ID, keeping picks made before', async () => {
    const w = await open()
    row('Gemini 3 Pro').click()
    await search('QWEN3.5')
    expect(rows().map((r) => r.textContent)).toEqual([expect.stringContaining('Qwen3.5 Max')])
    row('Qwen3.5 Max').click()
    await search('nothing-like-it')
    expect(document.querySelector('.dialog-scrim')?.textContent).toContain('没有匹配的模型')
    await search('')
    addButton().click()
    expect(w.emitted('add')).toEqual([[['gemini-3-pro', 'qwen3.5-max']]])
  })

  it('opens again with nothing picked', async () => {
    const w = await open()
    row('Gemini 3 Pro').click()
    await w.setProps({ open: false })
    await w.setProps({ open: true })
    await flushPromises()
    expect(row('Gemini 3 Pro').getAttribute('aria-checked')).toBe('false')
    expect(addButton().disabled).toBe(true)
  })
})
