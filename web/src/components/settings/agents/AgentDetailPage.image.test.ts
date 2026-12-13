import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import {
  createAgent,
  deleteAgent,
  fetchAgents,
  fetchRegistrySkills,
  fetchRegistryTools,
  updateAgent,
} from '@/features/agent/api/agentApi'
import { useModelCatalogStore, useProviderStore } from '@/features/provider'
import ConfirmDialog from '../ui/ConfirmDialog.vue'
import AgentDetailPage from './AgentDetailPage.vue'
import { agent, fillStores, model, settingsRouter } from './agentPages.testkit'

vi.mock('@/features/agent/api/agentApi', () => ({
  fetchAgents: vi.fn(),
  fetchRegistryTools: vi.fn(),
  fetchRegistrySkills: vi.fn(),
  fetchMemorySections: vi.fn(async () => []),
  createAgent: vi.fn(),
  updateAgent: vi.fn(),
  patchAgentOverrides: vi.fn(),
  deleteAgent: vi.fn(),
  reorderAgents: vi.fn(),
}))
vi.mock('@/features/provider/api/providerApi', () => ({
  fetchOfficialChannels: vi.fn(async () => []),
}))
vi.mock('@/features/machines/api/machineApi', () => ({
  fetchMachines: vi.fn(async () => []),
}))

let wrapper: VueWrapper | undefined

beforeEach(() => {
  HTMLElement.prototype.setPointerCapture = vi.fn()
  const store = fillStores([
    agent({
      id: 'a-design',
      name: '设计助手',
      tools: ['web'],
    }),
  ])
  store.registryTools = ['web', 'runner', 'image']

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

  vi.mocked(fetchAgents).mockImplementation(async () => ({
    agents: structuredClone(store.agents),
    default_config: store.defaultConfig ?? {
      model: 'claude-opus-5-5',
      thinking: 'auto',
      system_prompt: '',
      tools: [],
      skills: [],
    },
  }))
  vi.mocked(fetchRegistryTools).mockResolvedValue({ tools: ['web', 'runner', 'image'] })
  vi.mocked(fetchRegistrySkills).mockResolvedValue({ skills: store.registrySkills })
  vi.mocked(updateAgent).mockImplementation(async (id, req) => agent({ ...req, id }))
  vi.mocked(createAgent).mockImplementation(async (req) => agent({ ...req, id: 'a-new' }))
  vi.mocked(deleteAgent).mockResolvedValue()
})

afterEach(() => {
  wrapper?.unmount()
  document.body.innerHTML = ''
})

describe('AgentDetailPage image tool toggle', () => {
  it('enables image tool without exposing a per-agent image model override row', async () => {
    const router = await settingsRouter('/chat/settings/agents/a-design')
    const Page = defineComponent(() => () => [
      h(AgentDetailPage, { id: 'a-design' }),
      h(ConfirmDialog),
    ])
    wrapper = mount(Page, { attachTo: document.body, global: { plugins: [router] } })
    await flushPromises()

    const imageToolBox = wrapper
      .findAll('[role="checkbox"]')
      .find((el) => el.text().trim() === 'image')
    expect(imageToolBox).toBeDefined()
    await imageToolBox?.trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="agent-image-model-row"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="agent-legacy-image-model"]').exists()).toBe(false)

    const saveBtn = Array.from(document.querySelectorAll('button')).find(
      (btn) => btn.textContent?.trim() === '保存'
    )
    expect(saveBtn).toBeDefined()
    saveBtn?.click()
    await flushPromises()

    expect(updateAgent).toHaveBeenCalledWith(
      'a-design',
      expect.objectContaining({
        tools: expect.arrayContaining(['image']),
      })
    )
  })

  it('allows clearing a legacy per-agent image_model so the agent falls back to global default', async () => {
    const store = fillStores([
      agent({
        id: 'a-legacy',
        name: '旧版设计助手',
        tools: ['web', 'image'],
        image_model: 'gpt-image',
      }),
    ])
    store.registryTools = ['web', 'runner', 'image']
    useModelCatalogStore().models.push(
      model('gpt-image', 'GPT Image', {
        modalities: { in: ['text', 'image'], out: ['image'] },
        supportsTools: false,
      })
    )

    const router = await settingsRouter('/chat/settings/agents/a-legacy')
    const Page = defineComponent(() => () => [
      h(AgentDetailPage, { id: 'a-legacy' }),
      h(ConfirmDialog),
    ])
    wrapper = mount(Page, { attachTo: document.body, global: { plugins: [router] } })
    await flushPromises()

    expect(wrapper.get('[data-testid="agent-legacy-image-model"]').text()).toContain('GPT Image')
    await wrapper.get('[data-testid="clear-legacy-image-model"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="agent-legacy-image-model"]').exists()).toBe(false)

    const saveBtn = Array.from(document.querySelectorAll('button')).find(
      (btn) => btn.textContent?.trim() === '保存'
    )
    expect(saveBtn).toBeDefined()
    saveBtn?.click()
    await flushPromises()

    expect(updateAgent).toHaveBeenCalledTimes(1)
    expect(vi.mocked(updateAgent).mock.calls[0]?.[1].image_model).toBeUndefined()
  })
})
