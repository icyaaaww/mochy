import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import {
  useModelCatalogStore,
  useProviderStore,
  type CatalogModel,
  type ModelPreset,
  type Provider,
} from '@/features/provider'
import { useMachineStore } from '@/features/machines'
import { createModel, fetchModelPresets, updateModel } from '@/features/provider/api/modelApi'
import ConfirmDialog from '../ui/ConfirmDialog.vue'
import { answer } from '../ui/confirm'
import ModelDetailPage from './ModelDetailPage.vue'

vi.mock('@/features/provider/api/modelApi', () => ({
  fetchModels: vi.fn(async () => []),
  createModel: vi.fn(),
  updateModel: vi.fn(),
  deleteModel: vi.fn(async () => undefined),
  reorderModels: vi.fn(async () => undefined),
  resetModels: vi.fn(async () => []),
  fetchModelPresets: vi.fn(async () => []),
  fetchModelRoute: vi.fn(async () => []),
}))
vi.mock('@/features/provider/api/providerApi', () => ({
  fetchProviders: vi.fn(async () => []),
  fetchOfficialChannels: vi.fn(async () => []),
  addBinding: vi.fn(async () => undefined),
  updateProvider: vi.fn(async () => undefined),
}))
vi.mock('@/features/machines/api/machineApi', () => ({
  fetchMachines: vi.fn(async () => []),
}))
vi.mock('@/features/agent/api/agentApi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/agent/api/agentApi')>()
  return {
    ...actual,
    fetchAgents: vi.fn(async () => ({ agents: [], default_config: null })),
  }
})

const PRESETS: ModelPreset[] = [
  {
    id: 'gpt-6.3-astra',
    name: 'GPT-6.3 Astra',
    description: 'Flagship coding model',
    contextWindow: 1_050_000,
    sweetSpot: 272_000,
    officialInstructionsTemplate: 'Continue autonomously until resolved.',
    officialThinkingLevels: ['low', 'medium', 'high', 'xhigh'],
  },
  {
    id: 'claude-opus-5-5',
    name: 'Claude Opus 5.5',
    description: 'Deep reasoning model',
    contextWindow: 1_000_000,
    sweetSpot: 400_000,
    officialInstructionsTemplate: 'Carry tasks through to completion.',
    officialInstructionsTemplateDefault: true,
    officialThinkingLevels: ['off', 'low', 'medium', 'high', 'max'],
  },
]

const makeModel = (id: string, over: Partial<CatalogModel> = {}): CatalogModel => ({
  id,
  catalogId: `mdl_${id}`,
  version: 1,
  name: id,
  description: '',
  providerPriorityEnabled: false,
  thinkingLevels: null,
  officialThinkingLevels: null,
  position: 0,
  createdAt: '',
  updatedAt: '',
  ...over,
})

const makeProvider = (id: string, name: string, modelIds: string[]): Provider => ({
  id,
  name,
  enabled: true,
  executionMode: 'server',
  machineId: '',
  inlineImages: false,
  baseUrl: 'https://api.example.com/v1',
  hasApiKey: true,
  supportedFormats: ['openai'],
  endpoints: {},
  bindings: modelIds.map((modelId) => ({ modelId, supportedFormats: ['openai'] })),
  position: 0,
  createdAt: '',
  updatedAt: '',
})

let wrapper: VueWrapper | undefined
let router: Router

async function openPage(path: string, id?: string) {
  const Noop = { render: () => h('div') }
  router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/chat/settings/:section?/:sub*', name: 'settings', component: Noop }],
  })
  await router.push('/chat/settings/models')
  if (path !== '/chat/settings/models') await router.push(path)
  const Page = defineComponent(() => () => [h(ModelDetailPage, { id }), h(ConfirmDialog)])
  wrapper = mount(Page, { attachTo: document.body, global: { plugins: [router] } })
  await flushPromises()
  return wrapper
}

const buttonByText = (root: VueWrapper, text: string) =>
  root.findAll('button').find((b) => b.text().trim() === text)

const saveBar = () => document.querySelector<HTMLElement>('[role="region"][aria-label]')
const saveBarButton = (label: string) =>
  [...(saveBar()?.querySelectorAll<HTMLButtonElement>('button') ?? [])].find(
    (b) => b.textContent?.trim() === label
  )

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  vi.mocked(fetchModelPresets).mockResolvedValue(PRESETS)
  useMachineStore().loaded = true

  const catalog = useModelCatalogStore()
  catalog.models = [
    makeModel('gpt-6.3-astra', {
      name: 'GPT-6.3 Astra',
      description: '主力编码',
      contextWindow: 1_050_000,
      compactionMode: 'sweet',
      sweetCompactionThreshold: 272_000,
      fullCompactionThreshold: 890_000,
      officialThinkingLevels: ['low', 'medium', 'high', 'xhigh'],
      officialInstructionsTemplate: 'Continue autonomously until resolved.',
    }),
    makeModel('team-astra-relay', {
      name: 'Team Astra',
      description: '内部中转',
      contextWindow: 1_050_000,
      compactionMode: 'sweet',
      referenceModel: 'gpt-6.3-astra',
      sweetCompactionThreshold: 272_000,
      fullCompactionThreshold: 890_000,
      officialThinkingLevels: ['low', 'medium', 'high', 'xhigh'],
      officialInstructionsTemplate: 'Continue autonomously until resolved.',
    }),
  ]
  useProviderStore().providers = [
    makeProvider('p1', 'Primary', ['gpt-6.3-astra', 'team-astra-relay']),
    makeProvider('p2', 'Backup', ['gpt-6.3-astra']),
  ]

  vi.mocked(updateModel).mockImplementation(async (catalogId, req) => {
    const existing =
      catalog.models.find((m) => (m.catalogId ?? m.id) === catalogId) ?? catalog.models[0]!
    return {
      ...existing,
      version: (existing.version ?? 1) + 1,
      name: req.name ?? existing.name,
      description: req.description ?? existing.description,
      providerPriorityEnabled: req.provider_priority_enabled ?? existing.providerPriorityEnabled,
      providerPriority: req.provider_priority ?? existing.providerPriority,
      contextWindow: req.context_window ?? existing.contextWindow,
      compactionMode: req.compaction_mode ?? existing.compactionMode,
      compactionThreshold: req.compaction_threshold ?? existing.compactionThreshold,
      referenceModel: req.reference_model ?? existing.referenceModel,
      instructions: req.instructions ?? existing.instructions,
      thinkingLevels:
        req.thinking_levels !== undefined ? req.thinking_levels : existing.thinkingLevels,
    }
  })
  vi.mocked(createModel).mockImplementation(async (req) =>
    makeModel(req.id, {
      name: req.name,
      description: req.description ?? '',
      contextWindow: req.context_window,
      compactionMode: req.compaction_mode,
      compactionThreshold: req.compaction_threshold,
      referenceModel: req.reference_model,
      instructions: req.instructions,
      thinkingLevels: req.thinking_levels ?? null,
    })
  )
})

afterEach(() => {
  answer(false)
  wrapper?.unmount()
  document.body.innerHTML = ''
})

describe('ModelDetailPage', () => {
  it('saves card name and description immediately without opening SaveBar', async () => {
    const w = await openPage('/chat/settings/models/gpt-6.3-astra', 'gpt-6.3-astra')
    const nameInput = w.get('input[aria-label="模型名称"]')
    expect(nameInput.attributes('readonly')).toBeDefined()

    await buttonByText(w, '编辑')!.trigger('click')
    expect(nameInput.attributes('readonly')).toBeUndefined()
    await nameInput.setValue('Astra Pro')
    await w.get('input[aria-label="模型简介"]').setValue('新简介')
    await buttonByText(w, '保存')!.trigger('click')
    await flushPromises()

    expect(updateModel).toHaveBeenCalledWith(
      'mdl_gpt-6.3-astra',
      expect.objectContaining({ name: 'Astra Pro', description: '新简介' })
    )
    expect(saveBar()).toBeNull()
  })

  it('toggles channel ordering between 跟随全局 and 单独排序', async () => {
    const w = await openPage('/chat/settings/models/gpt-6.3-astra', 'gpt-6.3-astra')
    const group = w.get('[role="radiogroup"][aria-label="渠道排序方式"]')
    const globalRadio = group.findAll('[role="radio"]').find((r) => r.text().trim() === '跟随全局')!
    const customRadio = group.findAll('[role="radio"]').find((r) => r.text().trim() === '单独排序')!

    expect(globalRadio.attributes('aria-checked')).toBe('true')
    expect(w.text()).not.toContain('已单独排序')

    await customRadio.trigger('click')
    await flushPromises()
    expect(customRadio.attributes('aria-checked')).toBe('true')
    expect(w.text()).toContain('已单独排序')
    expect(updateModel).toHaveBeenCalledWith(
      'mdl_gpt-6.3-astra',
      expect.objectContaining({ provider_priority_enabled: true })
    )

    await globalRadio.trigger('click')
    await flushPromises()
    expect(globalRadio.attributes('aria-checked')).toBe('true')
    expect(w.text()).not.toContain('已单独排序')
  })

  it('switches compaction modes, updates slider threshold, and saves instructions from template', async () => {
    const w = await openPage('/chat/settings/models/gpt-6.3-astra', 'gpt-6.3-astra')
    const group = w.get('[role="radiogroup"][aria-label="压缩阈值策略"]')
    const customRadio = group.findAll('[role="radio"]').find((r) => r.text().trim() === '自定义')!
    await customRadio.trigger('click')

    const slider = w.get('[role="slider"][aria-label="自定义压缩阈值滑条"]')
    expect(slider.attributes('aria-valuenow')).toBe('272000')
    await slider.trigger('keydown', { key: 'ArrowRight' })
    expect(Number(slider.attributes('aria-valuenow'))).toBe(280_000)

    const advButton = w.get('button[aria-expanded]')
    expect(advButton.attributes('aria-expanded')).toBe('false')
    await advButton.trigger('click')
    expect(advButton.attributes('aria-expanded')).toBe('true')

    expect(w.text()).toContain('1,050,000 tokens')
    expect(w.text()).toContain('默认配置')
    expect(w.text()).not.toContain('官方 ·')

    await buttonByText(w, '填入官方优化模板')!.trigger('click')
    expect((w.get('textarea').element as HTMLTextAreaElement).value).toBe(
      'Continue autonomously until resolved.'
    )

    saveBarButton('保存')!.click()
    await flushPromises()
    expect(updateModel).toHaveBeenCalledWith(
      'mdl_gpt-6.3-astra',
      expect.objectContaining({
        compaction_mode: 'custom',
        compaction_threshold: 280_000,
        instructions: 'Continue autonomously until resolved.',
      })
    )
  })

  it('lets a relay model pick a reference spec and adopts its context window', async () => {
    const w = await openPage('/chat/settings/models/team-astra-relay', 'team-astra-relay')
    await w.get('button[aria-haspopup="dialog"]').trigger('click')
    await flushPromises()

    const claudeOption = [...document.querySelectorAll<HTMLButtonElement>('[role="option"]')].find(
      (el) => el.textContent?.includes('Claude Opus 5.5')
    )!
    expect(claudeOption.textContent).toContain('1M · 甜点 400K')
    claudeOption.click()
    await flushPromises()

    saveBarButton('保存')!.click()
    await flushPromises()
    expect(updateModel).toHaveBeenCalledWith(
      'mdl_team-astra-relay',
      expect.objectContaining({
        reference_model: 'claude-opus-5-5',
        context_window: 1_000_000,
      })
    )
  })

  it('promotes required context window on new unknown models and blocks creation until filled', async () => {
    const w = await openPage('/chat/settings/models/new')
    const idInput = w.get('input[aria-label="模型 ID"]')
    await idInput.setValue('internal-coder-70b')
    expect(saveBar()?.textContent).toContain('请填写上下文窗口')
    expect(saveBarButton('添加')?.disabled).toBe(true)

    const winInput = w.get('input[placeholder="如 128K、256K、1M"]')
    await winInput.setValue('256K')
    expect(w.text()).toContain('256,000 tokens')
    expect(saveBarButton('添加')?.disabled).toBe(false)

    await w.get('button[aria-expanded]').trigger('click')
    await buttonByText(w, '填入官方优化模板')!.trigger('click')
    expect((w.get('textarea').element as HTMLTextAreaElement).value).toBe(
      'Carry tasks through to completion.'
    )

    saveBarButton('添加')!.click()
    await flushPromises()
    expect(createModel).toHaveBeenCalledWith(
      expect.objectContaining({
        id: 'internal-coder-70b',
        context_window: 256_000,
        compaction_mode: 'sweet',
        instructions: 'Carry tasks through to completion.',
      })
    )
  })

  it('clearing reference spec drops stale official ladder and falls back to default template', async () => {
    const w = await openPage('/chat/settings/models/team-astra-relay', 'team-astra-relay')
    await w.get('button[aria-haspopup="dialog"]').trigger('click')
    await flushPromises()

    const noneOption = [...document.querySelectorAll<HTMLButtonElement>('[role="option"]')].find(
      (el) => el.textContent?.includes('未指定')
    )!
    noneOption.click()
    await flushPromises()

    await w.get('button[aria-expanded]').trigger('click')
    expect(w.text()).toContain('暂无可选档位')
    await buttonByText(w, '填入官方优化模板')!.trigger('click')
    expect((w.get('textarea').element as HTMLTextAreaElement).value).toBe(
      'Carry tasks through to completion.'
    )
  })
})
