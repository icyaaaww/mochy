import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { bindingRef, useModelCatalogStore, type CatalogModel } from '@/features/provider'
import ChannelIdSheet, { type ChannelList } from './ChannelIdSheet.vue'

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

const channel = {
  name: 'AiHubMix',
  baseUrl: 'https://aihubmix.com/v1',
  bindings: [
    { ...bindingRef('claude-opus-5-5', 'claude-opus-5-5'), supportedFormats: ['anthropic'] },
    { ...bindingRef('qwen3.5-max-preview', ''), supportedFormats: ['openai'] },
  ],
}
const target = { id: 'claude-haiku-5-5', name: 'Claude Haiku 5.5' }
const read: ChannelList = {
  ids: ['gpt-5.5', 'claude-opus-5-5', 'claude-haiku-5-5-20261001', 'glm-5'],
  loading: false,
  error: null,
}

let wrapper: VueWrapper | undefined
beforeEach(() => {
  setActivePinia(createPinia())
  useModelCatalogStore().models = [model('claude-opus-5-5', 'Claude Opus 5.5')]
})
afterEach(() => {
  wrapper?.unmount()
  document.body.innerHTML = ''
})

async function open(
  over: { list?: ChannelList; modelValue?: string; baseUrl?: string } = {}
): Promise<VueWrapper> {
  wrapper = mount(ChannelIdSheet, {
    attachTo: document.body,
    props: {
      open: false,
      channel: { ...channel, baseUrl: over.baseUrl ?? channel.baseUrl },
      model: target,
      modelValue: over.modelValue ?? 'claude-haiku-5-5-20261001',
      list: 'list' in over ? over.list : read,
    },
  })
  await wrapper.setProps({ open: true })
  await flushPromises()
  return wrapper
}
const sheet = () => document.querySelector<HTMLElement>('.dialog-scrim [role="dialog"]')!
const options = () => [...sheet().querySelectorAll<HTMLElement>('[role="option"]')]
const option = (text: string) => options().find((o) => o.textContent?.includes(text))!
const ids = () => options().map((o) => o.querySelector('.ms-row-title')!.textContent!.trim())
const type = async (q: string) => {
  const input = sheet().querySelector<HTMLInputElement>('input[type="search"]')!
  input.value = q
  input.dispatchEvent(new Event('input'))
  await flushPromises()
  return input
}

describe('渠道内 ID sheet', () => {
  it('is titled by the channel and lists its IDs closest to the model first', async () => {
    await open()
    expect(sheet().querySelector('h3')?.textContent?.trim()).toBe('AiHubMix 的渠道内 ID')
    expect(sheet().querySelector('[role="listbox"]')?.getAttribute('aria-label')).toBe(
      'AiHubMix 的渠道内 ID'
    )
    // Listed, then the channel's own unlinked ID; closest to claude-haiku-5-5 first.
    expect(ids()).toEqual([
      'claude-haiku-5-5-20261001',
      'claude-opus-5-5',
      'gpt-5.5',
      'glm-5',
      'qwen3.5-max-preview',
    ])
  })

  it('checks the current choice, and makes it the one tab stop', async () => {
    await open()
    const current = option('claude-haiku-5-5-20261001')
    expect(current.getAttribute('aria-selected')).toBe('true')
    expect(options().filter((o) => o.getAttribute('aria-selected') === 'true')).toHaveLength(1)
    expect(options().filter((o) => o.tabIndex === 0)).toEqual([current])
  })

  it('lists a current choice the channel does not, checked', async () => {
    await open({ modelValue: 'claude-haiku-5-5' })
    expect(ids()).toContain('claude-haiku-5-5')
    expect(option('claude-haiku-5-5').getAttribute('aria-selected')).toBe('false')
    const own = options().find((o) => o.textContent?.trim() === 'claude-haiku-5-5')!
    expect(own.getAttribute('aria-selected')).toBe('true')
  })

  it('chooses a row and closes: there is no save button', async () => {
    const w = await open()
    expect(sheet().querySelector('.ms-btn-primary')).toBeNull()
    option('gpt-5.5').click()
    expect(w.emitted('update:modelValue')).toEqual([['gpt-5.5']])
    expect(w.emitted('close')).toHaveLength(1)
  })

  it('shows an ID another model holds as used, and does not take it', async () => {
    const w = await open()
    const held = option('claude-opus-5-5')
    expect(held.getAttribute('aria-disabled')).toBe('true')
    expect(held.textContent).toContain('已用于 Claude Opus 5.5')
    held.click()
    expect(w.emitted('update:modelValue')).toBeUndefined()
    // An unlinked ID is free.
    expect(option('qwen3.5-max-preview').getAttribute('aria-disabled')).toBeNull()
  })

  it('filters by what is typed, without offering a listed ID again', async () => {
    await open()
    await type('GPT')
    expect(ids()).toEqual(['使用「GPT」', 'gpt-5.5'])
    await type('gpt-5.5')
    expect(ids()).toEqual(['gpt-5.5'])
  })

  it('takes a typed ID from its first row, or on Enter', async () => {
    const w = await open()
    await type('  claude-haiku-5-5-custom  ')
    const first = options()[0]!
    expect(first.textContent).toContain('使用「claude-haiku-5-5-custom」')
    expect(first.getAttribute('aria-selected')).toBe('false')
    first.click()
    expect(w.emitted('update:modelValue')).toEqual([['claude-haiku-5-5-custom']])

    await w.setProps({ open: false })
    await w.setProps({ open: true })
    await flushPromises()
    const input = await type('my-own-id')
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    expect(w.emitted('update:modelValue')?.[1]).toEqual(['my-own-id'])
  })

  it('does nothing on Enter when nothing new is typed', async () => {
    const w = await open()
    const input = await type('')
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    expect(w.emitted('update:modelValue')).toBeUndefined()
  })

  it('moves focus with the arrow keys without choosing', async () => {
    const w = await open()
    option('claude-haiku-5-5-20261001').focus()
    option('claude-haiku-5-5-20261001').dispatchEvent(
      new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true })
    )
    expect(document.activeElement).toBe(option('claude-opus-5-5'))
    expect(w.emitted('update:modelValue')).toBeUndefined()
  })

  it('opens again with nothing typed', async () => {
    const w = await open()
    await type('zzz')
    await w.setProps({ open: false })
    await w.setProps({ open: true })
    await flushPromises()
    expect(sheet().querySelector<HTMLInputElement>('input[type="search"]')!.value).toBe('')
    expect(ids()).not.toContain('使用「zzz」')
  })
})

describe('渠道内 ID sheet, a channel it cannot read', () => {
  const failed: ChannelList = { ids: [], loading: false, error: 'API Key 无效或已过期' }

  it('says why, offers 重试, and lists only the current choice', async () => {
    const w = await open({ list: failed })
    const status = sheet().querySelector('.ms-unread')!
    expect(status.textContent).toContain('未能读取此渠道的模型列表')
    expect(status.textContent).toContain('API Key 无效或已过期')
    expect(status.textContent).toContain('可在上方直接输入渠道内 ID。')
    expect(ids()).toEqual(['claude-haiku-5-5-20261001'])
    const retry = [...status.querySelectorAll('button')].find(
      (b) => b.textContent?.trim() === '重试'
    )
    retry!.click()
    expect(w.emitted('retry')).toHaveLength(1)
  })

  it('still takes a typed ID, and marks one another model holds', async () => {
    const w = await open({ list: failed })
    await type('claude-opus-5-5')
    const held = options()[0]!
    expect(held.textContent).toContain('使用「claude-opus-5-5」')
    expect(held.textContent).toContain('已用于 Claude Opus 5.5')
    held.click()
    expect(w.emitted('update:modelValue')).toBeUndefined()
    await type('qwen-custom')
    options()[0]!.click()
    expect(w.emitted('update:modelValue')).toEqual([['qwen-custom']])
  })

  it('says a Base URL is needed, with nothing to retry', async () => {
    await open({ list: undefined, baseUrl: '' })
    const status = sheet().querySelector('.ms-unread')!
    expect(status.textContent).toContain('填写 Base URL 后可读取此渠道的模型')
    expect(
      [...status.querySelectorAll('button')].some((b) => b.textContent?.includes('重试'))
    ).toBe(false)
  })

  it('says it is reading while the list loads', async () => {
    await open({ list: { ids: [], loading: true, error: null } })
    expect(sheet().textContent).toContain('正在读取 aihubmix.com 的模型…')
    expect(sheet().querySelector('.ms-unread')).toBeNull()
  })
})
