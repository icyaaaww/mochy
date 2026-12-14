import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import {
  bindingRef,
  useModelCatalogStore,
  type BindingRef,
  type CatalogModel,
  type ChannelModel,
} from '@/features/provider'
import ChannelModelList from './ChannelModelList.vue'

vi.mock('@/features/provider/api/modelApi', () => ({ fetchModelPresets: vi.fn(async () => []) }))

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
let add: ReturnType<typeof vi.fn>
beforeEach(() => {
  setActivePinia(createPinia())
  useModelCatalogStore().models = [
    model('claude-opus-5-5', 'Claude Opus 5.5'),
    model('gemini-3-pro', 'Gemini 3 Pro'),
    model('grok-5', 'Grok 5'),
  ]
})
// What the page read of the channel: two models, unless a test says otherwise.
const read = (models: ChannelModel[] = [{ id: 'claude-opus-5-5' }, { id: 'glm-5' }]) => ({
  models,
  loading: false,
  error: null as string | null,
})
afterEach(() => {
  wrapper?.unmount()
  document.body.innerHTML = ''
})

async function open(
  baseUrl: string,
  bindings: BindingRef[] = [],
  list = read(),
  listsNone = false
) {
  const channel = { name: 'AiHubMix', bindings }
  add = vi.fn(async ({ apiId, modelId }: { apiId: string; modelId: string }) => {
    channel.bindings.push(bindingRef(apiId, modelId))
    await wrapper!.setProps({ channel: { ...channel, bindings: [...channel.bindings] } })
  })
  wrapper = mount(ChannelModelList, {
    attachTo: document.body,
    props: { channel, baseUrl, list, listsNone, add, remove: vi.fn() },
    slots: { unread: '<button type="button" class="slot-action">回到第 1 步</button>' },
  })
  await flushPromises()
  return wrapper
}
const rowIds = (w: VueWrapper) =>
  w.findAll('[aria-label="模型"] [role="checkbox"] .ms-row-title').map((r) => r.text())
const sheetRow = (name: string) =>
  [...document.querySelectorAll<HTMLElement>('.dialog-scrim [role="checkbox"]')].find((r) =>
    r.textContent?.includes(name)
  )!
const sheetAdd = () =>
  [...document.querySelectorAll<HTMLButtonElement>('.dialog-scrim .ms-btn-primary')].find(
    (b) => b.textContent?.trim() === '添加'
  )!

describe('a channel whose list can be read', () => {
  it('lists only what the channel returned, plus the IDs already on it', async () => {
    const w = await open('https://aihubmix.com/v1', [bindingRef('x-ai/grok-5', 'grok-5')])
    expect(rowIds(w)).toEqual(['claude-opus-5-5', 'glm-5', 'x-ai/grok-5'])
    expect(w.find('.ms-unread').exists()).toBe(false)
    expect(w.text()).not.toContain('非渠道返回')
    expect(w.find('.ms-rows-catalog').exists()).toBe(false)
  })

  it('says under each row what the channel says of the model, when it says anything', async () => {
    const w = await open(
      'https://openrouter.ai/api/v1',
      [],
      read([
        { id: 'claude-opus-5-5', contextWindow: 200_000, priceIn: 3, priceOut: 15 },
        { id: 'glm-5', contextWindow: 128_000, priceIn: 0, priceOut: 0 },
        { id: 'grok-5', match: 'grok-5' },
      ])
    )
    const subs = w
      .findAll('[aria-label="模型"] [role="checkbox"]')
      .map((r) => r.findAll('.ms-row-sub').map((x) => x.text()))
    expect(subs[0]).toContain('200K 上下文 · $3 / $15 每百万 tokens')
    expect(subs[1]).toContain('128K 上下文 · 免费')
    // Nothing said of it: only the line naming its model.
    expect(subs[2]).toHaveLength(1)
    expect(subs[2]![0]).toContain('Grok 5')
  })

  it('uses the returned model key, including an explicit no-match, without rematching', async () => {
    const w = await open(
      'https://example.com/v1',
      [],
      read([
        { id: 'alias', match: 'grok-5' },
        { id: 'gemini-3-pro', match: '' },
      ])
    )
    for (const row of w.findAll('[aria-label="模型"] [role="checkbox"]')) {
      await row.trigger('click')
      await flushPromises()
    }
    expect(add.mock.calls.map((c) => c[0])).toEqual([
      { apiId: 'alias', modelId: 'grok-5' },
      { apiId: 'gemini-3-pro', modelId: '' },
    ])
  })

  it('asks the page to read the list again from its refresh button', async () => {
    const w = await open('https://aihubmix.com/v1')
    await w.get('[aria-label="重新读取模型列表"]').trigger('click')
    expect(w.emitted('reload')).toHaveLength(1)
  })

  it('offers 从我的模型中选择 beside the list', async () => {
    const w = await open('https://aihubmix.com/v1')
    expect(w.get('.ms-action-add').text()).toBe('从我的模型中选择')
  })

  it('adds the models picked there under their model IDs, in the list order', async () => {
    const w = await open('https://aihubmix.com/v1')
    await w.get('.ms-action-add').trigger('click')
    sheetRow('Grok 5').click()
    sheetRow('Gemini 3 Pro').click()
    await flushPromises()
    sheetAdd().click()
    await flushPromises()
    expect(add.mock.calls.map((c) => c[0])).toEqual([
      { apiId: 'gemini-3-pro', modelId: 'gemini-3-pro' },
      { apiId: 'grok-5', modelId: 'grok-5' },
    ])
    expect(rowIds(w)).toEqual(['claude-opus-5-5', 'glm-5', 'gemini-3-pro', 'grok-5'])
  })
})

describe('a channel whose list cannot be read', () => {
  it('says why and offers 重试 on a failed read, with no list in its place', async () => {
    const failed = { ...read([]), error: '渠道拒绝了 Key，请检查或更换 Key' }
    const w = await open('https://dashscope.aliyuncs.com/v1', [], failed)
    const unread = w.get('.ms-unread')
    expect(unread.text()).toContain('未能读取此渠道的模型列表')
    expect(unread.text()).toContain('渠道拒绝了 Key')
    expect(unread.get('.ms-btn-primary').text()).toBe('从我的模型中选择')
    expect(rowIds(w)).toEqual([])
    expect(w.find('.ms-action-add').exists()).toBe(false)

    const retry = unread.findAll('button').find((b) => b.text() === '重试')!
    await retry.trigger('click')
    expect(w.emitted('reload')).toHaveLength(1)
    await w.setProps({ list: read([{ id: 'qwen3.5-max' }]) })
    expect(w.find('.ms-unread').exists()).toBe(false)
    expect(rowIds(w)).toEqual(['qwen3.5-max'])
  })

  it('of a channel that lists no models, says so and offers no retry', async () => {
    const w = await open('https://open.bigmodel.cn/api/paas/v4', [], read([]), true)
    const unread = w.get('.ms-unread')
    expect(unread.text()).toContain('此渠道不提供可读的模型列表')
    expect(unread.text()).not.toContain('重试')
    expect(unread.get('.ms-btn-primary').text()).toBe('从我的模型中选择')
  })

  it('without a Base URL says to fill one in, and offers no retry', async () => {
    const w = await open('')
    const unread = w.get('.ms-unread')
    expect(unread.text()).toContain('填写 Base URL 后可读取此渠道的模型')
    expect(unread.text()).not.toContain('重试')
    expect(unread.find('.slot-action').exists()).toBe(true)
  })

  it('with an invalid Base URL says to fix it', async () => {
    const w = await open('aihubmix')
    expect(w.get('.ms-unread').text()).toContain('Base URL 格式无效，修正后可读取此渠道的模型')
    expect(w.get('.ms-unread').text()).not.toContain('重试')
  })

  it('lists the IDs already on the channel, and those picked from my models', async () => {
    const w = await open('', [bindingRef('claude-opus-5-5', 'claude-opus-5-5')])
    expect(rowIds(w)).toEqual(['claude-opus-5-5'])
    expect(w.get('.ms-group-head').text()).toContain('已添加 1')
    await w.get('.ms-unread .ms-btn-primary').trigger('click')
    sheetRow('Grok 5').click()
    await flushPromises()
    sheetAdd().click()
    await flushPromises()
    expect(rowIds(w)).toEqual(['claude-opus-5-5', 'grok-5'])
    expect(w.get('.ms-group-head').text()).toContain('已添加 2')
  })
})
