import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import type { Router } from 'vue-router'
import { fetchAgents, reorderAgents } from '@/features/agent/api/agentApi'
import { useAgentStore, type Agent } from '@/features/agent'
import { markCreated } from '../ui/useJustCreated'
import AgentsPage from './AgentsPage.vue'
import { agent, fillStores, settingsRouter } from './agentPages.testkit'

vi.mock('@/features/agent/api/agentApi', () => ({
  fetchAgents: vi.fn(),
  patchAgentOverrides: vi.fn(),
  reorderAgents: vi.fn(),
}))
vi.mock('@/features/provider/api/providerApi', () => ({
  fetchOfficialChannels: vi.fn(async () => []),
}))
vi.mock('@/features/machines/api/machineApi', () => ({
  fetchMachines: vi.fn(async () => []),
}))

let wrapper: VueWrapper | undefined
let router: Router
const seed = (agents: Agent[]) => {
  const store = fillStores(agents)
  vi.mocked(fetchAgents).mockImplementation(async () => ({
    agents: structuredClone(store.agents),
    default_config: store.defaultConfig!,
  }))
  vi.mocked(reorderAgents).mockResolvedValue()
}
beforeEach(() => {
  seed([
    agent({ id: 'a-code', name: '代码助手', tools: ['web', 'runner', 's3'] }),
    agent({ id: 'a-res', name: '调研', model: 'gone-model' }),
    agent({ id: 'a-grok', name: '闲聊', model: 'grok-5', thinking: 'high' }),
  ])
})
afterEach(() => {
  wrapper?.unmount()
  document.body.innerHTML = ''
})

async function open() {
  router = await settingsRouter('/chat/settings/agents')
  wrapper = mount(AgentsPage, { attachTo: document.body, global: { plugins: [router] } })
  await flushPromises()
  return wrapper
}
const rowOf = (w: VueWrapper, name: string) =>
  w.findAll('[data-drag-item]').find((r) => r.find('.ms-title-link').text() === name)!

describe('Agent list', () => {
  it('names each agent’s model, its thinking and its tools', async () => {
    const w = await open()
    expect(rowOf(w, '代码助手').get('.ms-row-sub').text()).toBe(
      'Claude Opus 5.5 · 思考 auto · 3 个工具'
    )
  })

  it('warns of a deleted model, and the warning opens the model picker', async () => {
    const w = await open()
    const warn = rowOf(w, '调研').get('.row-warn')
    expect(warn.text()).toBe('模型已删除，请重新选择')
    await warn.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/chat/settings/agents/a-res/model')
  })

  it('warns of a model with no channel after its name', async () => {
    const w = await open()
    expect(rowOf(w, '闲聊').get('.row-warn').text()).toBe('Grok 5 · 无可用渠道')
  })

  it('opens an agent from its name', async () => {
    const w = await open()
    await rowOf(w, '代码助手').get('.ms-title-link').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/chat/settings/agents/a-code')
  })

  it('reorders by the handle’s arrows, saving the new order', async () => {
    const w = await open()
    vi.useFakeTimers()
    await rowOf(w, '代码助手').get('[data-reorder-handle]').trigger('keydown', { key: 'ArrowDown' })
    expect(useAgentStore().agents.map((a) => a.id)).toEqual(['a-res', 'a-code', 'a-grok'])
    vi.advanceTimersByTime(400)
    expect(reorderAgents).toHaveBeenCalledWith(['a-res', 'a-code', 'a-grok'])
    vi.useRealTimers()
  })

  it('marks the row just added, once', async () => {
    markCreated('a-grok')
    const w = await open()
    expect(rowOf(w, '闲聊').attributes('data-just-created')).toBe('true')
    expect(rowOf(w, '代码助手').attributes('data-just-created')).toBeUndefined()
  })

  it('is searchable only past 8 agents, by name, description or model', async () => {
    let w = await open()
    expect(w.find('input[type="search"]').exists()).toBe(false)
    w.unmount()
    seed(
      Array.from({ length: 9 }, (_, i) =>
        agent({ id: `a${i}`, name: `助手 ${i}`, model: i === 4 ? 'grok-5' : 'claude-opus-5-5' })
      )
    )
    w = await open()
    await w.get('input[type="search"]').setValue('grok')
    // Filtered-out rows fade out; the rows staying are those not leaving.
    const staying = w
      .findAll('[data-drag-item]')
      .filter((r) => !/-leave-/.test(r.classes().join(' ')))
    expect(staying.map((r) => r.get('.ms-title-link').text())).toEqual(['助手 4'])
    // Filtered, rows have no handles: places would be of the filtered list.
    expect(staying.some((r) => r.find('[data-reorder-handle]').exists())).toBe(false)
    await w.get('input[type="search"]').setValue('nothing')
    expect(w.text()).toContain('没有匹配的 Agent')
  })

  it('with no agents, offers to add one', async () => {
    seed([])
    const w = await open()
    const add = w.get('.ms-action-add')
    expect(add.text()).toBe('添加 Agent')
    await add.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/chat/settings/agents/new')
  })
})
