import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import type { Router } from 'vue-router'
import {
  createAgent,
  deleteAgent,
  fetchAgents,
  fetchMemorySections,
  fetchRegistrySkills,
  fetchRegistryTools,
  updateAgent,
} from '@/features/agent/api/agentApi'
import { getPreferences } from '@/shared/api/preferencesApi'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { useAgentStore } from '@/features/agent'
import { createHttpStatusError } from '@/shared/api/errors'
import ConfirmDialog from '../ui/ConfirmDialog.vue'
import { answer, request } from '../ui/confirm'
import AgentDetailPage from './AgentDetailPage.vue'
import { agent, fillStores, settingsRouter } from './agentPages.testkit'

vi.mock('@/features/agent/api/agentApi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/agent/api/agentApi')>()
  return {
    ...actual,
    fetchAgents: vi.fn(),
    fetchRegistryTools: vi.fn(),
    fetchRegistrySkills: vi.fn(),
    fetchMemorySections: vi.fn(),
    createAgent: vi.fn(),
    updateAgent: vi.fn(),
    patchAgentOverrides: vi.fn(),
    deleteAgent: vi.fn(),
    reorderAgents: vi.fn(),
  }
})
vi.mock('@/features/provider/api/providerApi', () => ({
  fetchOfficialChannels: vi.fn(async () => []),
}))
vi.mock('@/features/machines/api/machineApi', () => ({
  fetchMachines: vi.fn(async () => []),
}))
const fetchCapabilities = vi.hoisted(() => vi.fn())
vi.mock('@/shared/api/capabilitiesApi', () => ({ fetchCapabilities }))
vi.mock('@/shared/api/preferencesApi', () => ({
  getPreferences: vi.fn(),
  updatePreferences: vi.fn(),
}))

const code = agent({
  id: 'a-code',
  name: '代码助手',
  description: '读代码',
  system_prompt: '先读代码再动手。',
  thinking: 'medium',
  tools: ['runner'],
  skills: ['review'],
})
const research = agent({ id: 'a-res', name: '调研', model: 'gone-model' })

let wrapper: VueWrapper | undefined
let router: Router
beforeEach(() => {
  HTMLElement.prototype.setPointerCapture = vi.fn()
  const store = fillStores([structuredClone(code), structuredClone(research)])
  // The server answers with what the stores already hold.
  vi.mocked(fetchAgents).mockImplementation(async () => ({
    agents: structuredClone(store.agents),
    default_config: store.defaultConfig!,
  }))
  fetchCapabilities.mockResolvedValue({
    memory: true,
    cloudSpace: true,
    machinesEnabled: true,
    sandboxes: ['docker'],
    sandboxTiers: ['standard'],
    sandboxProfiles: ['default', 'heavy'],
    previewMode: 'isolated_proxy',
    isolationAvailable: true,
    strongIsolation: false,
  })
  vi.mocked(fetchRegistryTools).mockResolvedValue({ tools: ['web', 'runner', 's3'] })
  vi.mocked(fetchRegistrySkills).mockResolvedValue({ skills: store.registrySkills })
  vi.mocked(fetchMemorySections).mockResolvedValue([
    { name: 'go-infra', description: 'Go 工具链与部署' },
    { name: 'work-mochy', description: 'Mochy 项目的架构约定与进度' },
  ])
  vi.mocked(createAgent).mockImplementation(async (req) => agent({ ...req, id: 'a-new' }))
  vi.mocked(updateAgent).mockImplementation(async (id, req) => agent({ ...req, id }))
  vi.mocked(deleteAgent).mockResolvedValue()
})
afterEach(() => {
  answer(false)
  wrapper?.unmount()
  document.body.innerHTML = ''
})

async function open(path: string, id?: string) {
  router = await settingsRouter(path)
  const Page = defineComponent(() => () => [h(AgentDetailPage, { id }), h(ConfirmDialog)])
  wrapper = mount(Page, { attachTo: document.body, global: { plugins: [router] } })
  await flushPromises()
  return wrapper
}
// The bar fades out when saved or dropped: the one on screen is the one not leaving.
const bar = () => document.querySelector<HTMLElement>('.ms-savebar:not(.ms-savebar-leave-active)')
const saveButton = () => bar()?.querySelector<HTMLButtonElement>('.ms-btn-primary') ?? null
const field = (w: VueWrapper, label: string) =>
  w
    .findAll('label.ms-field')
    .find((f) => f.get('.ms-label').text() === label)!
    .get('input')
const checkbox = (w: VueWrapper, text: string) =>
  w.findAll('[role="checkbox"]').find((b) => b.text().includes(text))!
const groupTitle = (w: VueWrapper, id: string) => w.get(`#${id}`).text()

describe('添加 Agent', () => {
  it('prefills the first model that can send now, not the server default', async () => {
    const w = await open('/chat/settings/agents/new')
    const row = w.get('[aria-haspopup="dialog"]')
    expect(row.text()).toContain('Claude Opus 5.5')
    expect(row.text()).toContain('优先 AiHubMix')
    // The default configuration fills the rest.
    expect(w.get('textarea').element.value).toBe('你是一个有帮助的助手。')
    expect(groupTitle(w, 'agent-tools')).toBe('工具 · 已选 1/3')
  })

  it('cannot be added without a name, nor with one already taken', async () => {
    const w = await open('/chat/settings/agents/new')
    expect(bar()?.textContent).toContain('填写名称后可添加')
    expect(saveButton()?.disabled).toBe(true)
    await field(w, '名称').setValue('调研')
    expect(w.text()).toContain('已有同名 Agent')
    expect(saveButton()?.disabled).toBe(true)
    await field(w, '名称').setValue('写作')
    expect(saveButton()?.disabled).toBe(false)
  })

  it('saves every field, then goes back to the list marking the new row', async () => {
    const w = await open('/chat/settings/agents/new')
    await field(w, '名称').setValue(' 写作 ')
    await field(w, '描述').setValue('写文档')
    await checkbox(w, 'review').trigger('click')
    saveButton()!.click()
    await flushPromises()
    expect(createAgent).toHaveBeenCalledWith({
      name: '写作',
      description: '写文档',
      system_prompt: '你是一个有帮助的助手。',
      model: 'claude-opus-5-5',
      thinking: 'high',
      tools: ['web'],
      skills: ['review'],
      memory_sections: [],
      envPolicy: 'default',
    })
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/chat/settings/agents'))
    expect(useAgentStore().agents.some((a) => a.id === 'a-new')).toBe(true)
  })

  it('says a name the server finds taken where the save failed', async () => {
    vi.mocked(createAgent).mockRejectedValue(
      createHttpStatusError(409, 'Conflict', { error: 'name_taken', message: 'name taken' })
    )
    const w = await open('/chat/settings/agents/new')
    await field(w, '名称').setValue('写作')
    saveButton()!.click()
    await flushPromises()
    expect(bar()?.textContent).toContain('已有同名 Agent')
    expect(router.currentRoute.value.path).toBe('/chat/settings/agents/new')
  })

  it('distinguishes version conflict 409 from name_taken when editing', async () => {
    vi.mocked(updateAgent).mockRejectedValue(
      createHttpStatusError(409, 'Conflict', { error: 'conflict', message: 'version mismatch' })
    )
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    await field(w, '描述').setValue('新描述')
    saveButton()!.click()
    await flushPromises()
    expect(bar()?.textContent).toContain('Agent 已被其他操作修改')
    expect(bar()?.textContent).not.toContain('已有同名 Agent')
  })

  it('keeps captured baseVersion when a dirty form encounters background SSE refresh', async () => {
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    await field(w, '描述').setValue('本地未保存描述')

    // Background SSE bumps the preset in store from v1 to v2 while the form is dirty.
    useAgentStore().upsertAgent({
      ...structuredClone(code),
      version: 2,
      system_prompt: '其他设备更新的人设',
    })
    await flushPromises()

    // Saving must still submit baseVersion=1 so the server detects the conflict (409).
    vi.mocked(updateAgent).mockRejectedValueOnce(
      createHttpStatusError(409, 'Conflict', { error: 'conflict', message: 'version mismatch' })
    )
    saveButton()!.click()
    await flushPromises()
    expect(updateAgent).toHaveBeenCalledWith(
      'a-code',
      expect.objectContaining({ version: 1, description: '本地未保存描述' })
    )
    expect(bar()?.textContent).toContain('Agent 已被其他操作修改')
  })
})

describe('an agent', () => {
  it('opens as saved, with nothing to save', async () => {
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    expect(field(w, '名称').element.value).toBe('代码助手')
    expect(w.get('.ms-hero').text()).toContain(
      'Claude Opus 5.5 · 思考 medium · 1 个工具 · 1 个技能'
    )
    expect(bar()).toBeNull()
  })

  it('selects every tool, or none', async () => {
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    const all = w.get('[aria-labelledby="agent-tools"] .ms-group-head .ms-link')
    expect(all.text()).toBe('全选')
    await all.trigger('click')
    expect(groupTitle(w, 'agent-tools')).toBe('工具 · 已选 3/3')
    expect(all.text()).toBe('全不选')
    await all.trigger('click')
    expect(groupTitle(w, 'agent-tools')).toBe('工具 · 已选 0/3')
  })

  it('lists skills with their descriptions and says checked ones are all it may load', async () => {
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    expect(groupTitle(w, 'agent-skills')).toBe('技能 · 已选 1/2')
    expect(checkbox(w, 'deploy').text()).toContain('发布到线上')
    expect(checkbox(w, 'review').attributes('aria-checked')).toBe('true')
    expect(w.text()).toContain('勾选的技能由 Agent 按需加载；未勾选的技能对此 Agent 不可用。')
  })

  it('chooses thinking on the model ladder, and the bulb switches to auto', async () => {
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    const notches = w.findAll('.thinking-notch').map((n) => n.attributes('data-level'))
    expect(notches).toEqual(['low', 'medium', 'high', 'xhigh', 'max'])
    await w.get('[data-testid="thinking-slider"]').trigger('keydown', { key: 'End' })
    expect(w.get('[data-testid="thinking-title"]').text()).toBe('max')
    await w.get('[data-testid="thinking-auto"]').trigger('click')
    expect(w.get('[data-testid="thinking-title"]').text()).toBe('auto')
    saveButton()!.click()
    await flushPromises()
    expect(updateAgent).toHaveBeenCalledWith(
      'a-code',
      expect.objectContaining({ thinking: 'auto', version: 1 })
    )
    // Saved: the page stays, with nothing left to save.
    expect(router.currentRoute.value.path).toBe('/chat/settings/agents/a-code')
    expect(bar()).toBeNull()
  })

  it('on a model with no thinking levels, says so in place of the card', async () => {
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    await w.get('[aria-haspopup="dialog"]').trigger('click')
    document.querySelector<HTMLElement>('[role="option"]')!.click()
    await flushPromises()
    expect(w.find('[data-testid="thinking-section"]').exists()).toBe(false)
    expect(w.text()).toContain('该模型无可选思考档位。')
    expect(w.text()).not.toContain('当前模型不支持调整思考')
  })

  it('switches models in the picker, which says what cannot send', async () => {
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    await w.get('[aria-haspopup="dialog"]').trigger('click')
    const options = [...document.querySelectorAll<HTMLElement>('[role="option"]')]
    expect(options.map((o) => o.textContent?.trim())).toEqual([
      expect.stringContaining('Grok 5无可用渠道'),
      'Claude Opus 5.5',
    ])
    options[0]!.click()
    await flushPromises()
    expect(w.get('[aria-haspopup="dialog"]').text()).toContain('无可用渠道')
    expect(bar()?.textContent).toContain('有未保存的修改')
  })

  it('opens its model’s own page from the model group; the row still opens the picker', async () => {
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    await w.get('[data-testid="agent-model-settings"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/chat/settings/models/claude-opus-5-5')
    expect(request.value).toBeNull()
  })

  it('opens the model chosen on the page, asking first since the choice is unsaved', async () => {
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    await w.get('[aria-haspopup="dialog"]').trigger('click')
    // Grok 5 is listed first.
    document.querySelector<HTMLElement>('[role="option"]')!.click()
    await flushPromises()
    await w.get('[data-testid="agent-model-settings"]').trigger('click')
    await flushPromises()
    expect(request.value?.title).toBe('放弃未保存的修改？')
    answer(true)
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/chat/settings/models/grok-5')
  })

  it('取消 on a new agent goes back to the list without asking', async () => {
    const w = await open('/chat/settings/agents/new')
    await field(w, '名称').setValue('新的')
    const cancel = [...bar()!.querySelectorAll('button')].find(
      (b) => b.textContent?.trim() === '取消'
    )!
    cancel.click()
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/chat/settings/agents'))
    expect(request.value).toBeNull()
  })

  it('asks before leaving with edits unsaved', async () => {
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    await field(w, '描述').setValue('改了')
    const going = router.push('/chat/settings/agents')
    await flushPromises()
    expect(request.value?.title).toBe('放弃未保存的修改？')
    answer(false)
    await going
    expect(router.currentRoute.value.path).toBe('/chat/settings/agents/a-code')
  })

  it('deletes after confirming with the confirmed version even if store updates mid-dialog', async () => {
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    await w
      .findAll('button')
      .find((b) => b.text() === '删除 Agent')!
      .trigger('click')
    expect(request.value?.title).toBe('删除「代码助手」？')
    // Preset updates in background while confirm dialog is open
    useAgentStore().upsertAgent({ ...structuredClone(code), version: 2 })
    answer(true)
    await flushPromises()
    expect(deleteAgent).toHaveBeenCalledWith('a-code', 1)
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/chat/settings/agents'))
  })
})

describe('an agent on a deleted model', () => {
  it('says so, cannot be saved until another is chosen', async () => {
    const w = await open('/chat/settings/agents/a-res', 'a-res')
    expect(w.get('[aria-haspopup="dialog"]').text()).toContain('模型已删除，请重新选择')
    await field(w, '描述').setValue('x')
    expect(bar()?.textContent).toContain('请选择模型')
    expect(saveButton()?.disabled).toBe(true)
  })

  it('has no model page to open', async () => {
    const w = await open('/chat/settings/agents/a-res', 'a-res')
    expect(w.find('[data-testid="agent-model-settings"]').exists()).toBe(false)
  })

  it('opened by the picker’s address, starts on it; closing it returns to the page', async () => {
    await open('/chat/settings/agents/a-res/model', 'a-res')
    expect(document.querySelector('[role="listbox"][aria-label="模型"]')).not.toBeNull()
    // Kept while open: a reload reopens it.
    expect(router.currentRoute.value.path).toBe('/chat/settings/agents/a-res/model')
    document.querySelector<HTMLElement>('[role="option"]')!.click()
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/chat/settings/agents/a-res')
    expect(document.querySelector('[role="listbox"][aria-label="模型"]')).toBeNull()
    // The choice is an edit of the page, not a way out of it: nothing is asked.
    expect(request.value).toBeNull()
  })
})

describe('memory sections', () => {
  const pinned = agent({
    id: 'a-mem',
    name: '记忆助手',
    memory_sections: ['work-mochy', 'old-name'],
  })
  const talker = agent({ id: 'a-chat', name: '闲聊', mode: 'chat', memory_sections: [] })
  beforeEach(() => {
    useAgentStore().agents.push(structuredClone(pinned), structuredClone(talker))
  })
  const group = (w: VueWrapper) => w.get('[data-testid="agent-memory"]')
  const rowsOf = (w: VueWrapper) =>
    group(w)
      .findAll('[role="checkbox"]')
      .map((r) => [r.text(), r.attributes('aria-checked'), r.attributes('aria-disabled') ?? ''])

  it('lists the sections, ticks the chosen ones, and keeps a gone one greyed to untick', async () => {
    const w = await open('/chat/settings/agents/a-mem', 'a-mem')
    expect(groupTitle(w, 'agent-memory')).toBe('记忆分区 · 已选 1/2')
    expect(rowsOf(w)).toEqual([
      ['go-infraGo 工具链与部署', 'false', ''],
      ['work-mochyMochy 项目的架构约定与进度', 'true', ''],
      ['old-name已不存在（取消勾选即可移除）', 'true', ''],
    ])
    expect(group(w).attributes('data-veiled')).toBeUndefined()
    // No runner or fs among its tools: nothing is said about reading the rest.
    expect(group(w).text()).toContain('勾选的分区会在对话开始时载入摘要。')
    expect(group(w).text()).not.toContain('其余分区可按需读取')

    await checkbox(w, 'old-name').trigger('click')
    await checkbox(w, 'go-infra').trigger('click')
    saveButton()?.click()
    await flushPromises()
    expect(updateAgent).toHaveBeenCalledWith(
      'a-mem',
      expect.objectContaining({ version: 1, memory_sections: ['work-mochy', 'go-infra'] })
    )
  })

  it('says the rest can be read when the agent has file tools', async () => {
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    expect(group(w).text()).toContain('勾选的分区会在对话开始时载入摘要。其余分区可按需读取。')
  })

  it('says sections come by themselves when there are none yet', async () => {
    vi.mocked(fetchMemorySections).mockResolvedValue([])
    const w = await open('/chat/settings/agents/a-code', 'a-code')
    expect(groupTitle(w, 'agent-memory')).toBe('记忆分区 · 已选 0/0')
    expect(group(w).text()).toContain('还没有分区，记忆整理时会自动生成。')
  })

  it('veils the whole group in place on a Chat preset', async () => {
    const w = await open('/chat/settings/agents/a-chat', 'a-chat')
    expect(group(w).attributes('data-veiled')).toBe('chat')
    expect(group(w).text()).toContain('Chat 模式不读取记忆')
    const rows = rowsOf(w)
    expect(rows).toHaveLength(2)
    expect(rows.every(([, , disabled]) => disabled === 'true')).toBe(true)
    await checkbox(w, 'go-infra').trigger('click')
    expect(checkbox(w, 'go-infra').attributes('aria-checked')).toBe('false')
    expect(bar()).toBeNull()
  })

  it('veils in place while the user has memory off, follows the switch live, and saves the ticks as they were', async () => {
    const w = await open('/chat/settings/agents/a-mem', 'a-mem')
    const before = rowsOf(w).map(([text, checked]) => [text, checked])
    usePreferenceStore().memoryEnabled = false
    await flushPromises()
    expect(group(w).attributes('data-veiled')).toBe('user')
    // The same rows in the same order, ticks unchanged, none choosable.
    expect(rowsOf(w).map(([text, checked]) => [text, checked])).toEqual(before)
    expect(rowsOf(w).every(([, , disabled]) => disabled === 'true')).toBe(true)
    await checkbox(w, 'go-infra').trigger('click')
    expect(checkbox(w, 'go-infra').attributes('aria-checked')).toBe('false')
    // Saving another field keeps the sections as they were.
    await field(w, '描述').setValue('新描述')
    saveButton()?.click()
    await flushPromises()
    expect(updateAgent).toHaveBeenCalledWith(
      'a-mem',
      expect.objectContaining({ memory_sections: ['work-mochy', 'old-name'] })
    )
    usePreferenceStore().memoryEnabled = true
    await flushPromises()
    expect(group(w).attributes('data-veiled')).toBeUndefined()
  })

  it('reads the memory switch when it has not been read, and veils if it is off', async () => {
    usePreferenceStore().memoryLoaded = false
    usePreferenceStore().memoryEnabled = false
    vi.mocked(getPreferences).mockResolvedValue({ memory_enabled: false })
    const w = await open('/chat/settings/agents/a-mem', 'a-mem')
    expect(getPreferences).toHaveBeenCalledWith('memory')
    expect(group(w).attributes('data-veiled')).toBe('user')
  })

  it('does not veil for memory off before the switch is known', async () => {
    usePreferenceStore().memoryLoaded = false
    usePreferenceStore().memoryEnabled = false
    vi.mocked(getPreferences).mockReturnValue(new Promise(() => {}))
    const w = await open('/chat/settings/agents/a-mem', 'a-mem')
    expect(group(w).attributes('data-veiled')).toBeUndefined()
    // Not veiled, but held still: the switch may be off, so no tick changes yet.
    expect(checkbox(w, 'work-mochy').attributes('aria-disabled')).toBe('true')
    await checkbox(w, 'work-mochy').trigger('click')
    expect(checkbox(w, 'work-mochy').attributes('aria-checked')).toBe('true')
  })

  it('holds the rows still while the section list loads, then lets them change', async () => {
    let answer: (v: Awaited<ReturnType<typeof fetchMemorySections>>) => void = () => {}
    vi.mocked(fetchMemorySections).mockReturnValue(new Promise((r) => (answer = r)))
    const w = await open('/chat/settings/agents/a-mem', 'a-mem')
    expect(checkbox(w, 'work-mochy').attributes('aria-disabled')).toBe('true')
    await checkbox(w, 'work-mochy').trigger('click')
    expect(checkbox(w, 'work-mochy').attributes('aria-checked')).toBe('true')
    answer([{ name: 'work-mochy', description: 'Mochy' }])
    await flushPromises()
    expect(checkbox(w, 'work-mochy').attributes('aria-disabled')).toBeUndefined()
    await checkbox(w, 'work-mochy').trigger('click')
    expect(checkbox(w, 'work-mochy').attributes('aria-checked')).toBe('false')
  })

  it('says the list could not be read, keeping the chosen ones listed to save', async () => {
    vi.mocked(fetchMemorySections).mockRejectedValue(new Error('500'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const w = await open('/chat/settings/agents/a-mem', 'a-mem')
    expect(group(w).attributes('data-veiled')).toBeUndefined()
    expect(groupTitle(w, 'agent-memory')).toBe('记忆分区')
    expect(group(w).text()).toContain('未能读取分区列表')
    expect(group(w).text()).not.toContain('勾选的分区会在对话开始时载入摘要')
    // Held still: an unticked row could not be shown again to tick back.
    expect(rowsOf(w)).toEqual([
      ['work-mochy', 'true', 'true'],
      ['old-name', 'true', 'true'],
    ])
    await checkbox(w, 'old-name').trigger('click')
    expect(checkbox(w, 'old-name').attributes('aria-checked')).toBe('true')
    // The rows are told why they are veiled or what failed by the note.
    expect(group(w).get('[role="group"]').attributes('aria-describedby')).toBe('agent-memory-note')
    expect(w.find('#agent-memory-note').exists()).toBe(true)
  })

  it('says the list could not be read when the deployment has not said whether memory runs', async () => {
    fetchCapabilities.mockRejectedValue(new Error('offline'))
    const w = await open('/chat/settings/agents/a-mem', 'a-mem')
    expect(fetchMemorySections).not.toHaveBeenCalled()
    expect(group(w).attributes('data-veiled')).toBeUndefined()
    expect(group(w).text()).toContain('未能读取分区列表')
  })

  it('veils in place when the deployment runs without memory, keeping the ticks to save', async () => {
    fetchCapabilities.mockResolvedValue({ memory: false, cloudSpace: true, sandboxes: [] })
    const w = await open('/chat/settings/agents/a-mem', 'a-mem')
    // The capabilities say so: the sections are not asked for.
    expect(fetchMemorySections).not.toHaveBeenCalled()
    expect(group(w).attributes('data-veiled')).toBe('deployment')
    expect(groupTitle(w, 'agent-memory')).toBe('记忆分区')
    expect(group(w).text()).toContain('此部署未开启记忆')
    // The chosen ones stay listed, not called gone: the list is not known.
    expect(rowsOf(w)).toEqual([
      ['work-mochy', 'true', 'true'],
      ['old-name', 'true', 'true'],
    ])
    await field(w, '描述').setValue('新描述')
    saveButton()?.click()
    await flushPromises()
    expect(updateAgent).toHaveBeenCalledWith(
      'a-mem',
      expect.objectContaining({ memory_sections: ['work-mochy', 'old-name'] })
    )
  })
})

describe('默认锁定环境', () => {
  const section = (w: VueWrapper) => w.get('[data-testid="agent-env-policy"]')
  const lockSwitch = (w: VueWrapper) => section(w).get('[data-testid="agent-default-lock-switch"]')

  it('allows toggling default environment lock when sandboxes are available and saves envPolicy', async () => {
    const w = await open('/chat/settings/agents/new')
    expect(section(w).attributes('data-veiled')).toBeUndefined()
    expect(lockSwitch(w).attributes('role')).toBe('switch')
    expect(lockSwitch(w).attributes('aria-checked')).toBe('false')

    await field(w, '名称').setValue('外部代码审查')
    await lockSwitch(w).trigger('click')
    expect(lockSwitch(w).attributes('aria-checked')).toBe('true')

    saveButton()?.click()
    await flushPromises()
    expect(createAgent).toHaveBeenCalledWith(
      expect.objectContaining({ name: '外部代码审查', envPolicy: 'isolated' })
    )
  })

  it('veils default environment lock in place when deployment has no sandboxes', async () => {
    fetchCapabilities.mockResolvedValue({
      memory: true,
      cloudSpace: false,
      machinesEnabled: false,
      sandboxes: [],
      sandboxTiers: [],
      sandboxProfiles: [],
      previewMode: 'disabled',
      isolationAvailable: false,
      strongIsolation: false,
    })
    const store = useAgentStore()
    store.agents.push(agent({ id: 'a-iso', name: '隔离助手', envPolicy: 'isolated' }))
    const w = await open('/chat/settings/agents/a-iso', 'a-iso')

    expect(section(w).attributes('data-veiled')).toBe('deployment')
    expect(section(w).text()).toContain('默认锁定环境需要沙箱部署')
    expect(lockSwitch(w).attributes('aria-checked')).toBe('true')
    expect(lockSwitch(w).attributes('aria-disabled')).toBe('true')
    // Clicking while veiled must not drop the stored locked policy.
    await lockSwitch(w).trigger('click')
    expect(lockSwitch(w).attributes('aria-checked')).toBe('true')
  })

  it('veils default environment lock for chat-mode presets', async () => {
    const store = useAgentStore()
    store.agents.push(agent({ id: 'a-chat', name: '纯聊助手', mode: 'chat' }))
    const w = await open('/chat/settings/agents/a-chat', 'a-chat')
    expect(section(w).attributes('data-veiled')).toBe('chat')
    expect(lockSwitch(w).attributes('aria-disabled')).toBe('true')
  })
})
