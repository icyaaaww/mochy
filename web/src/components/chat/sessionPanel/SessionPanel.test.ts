import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createHttpStatusError } from '@/shared/api/errors'

const api = vi.hoisted(() => ({
  fetchMachines: vi.fn(),
  fetchSessionMachine: vi.fn(),
  putSessionMachine: vi.fn(),
  fetchDefaultMachine: vi.fn(),
  putDefaultMachine: vi.fn(),
}))
vi.mock('@/features/machines/api/machineApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/machines/api/machineApi')>()),
  ...api,
}))

import SessionPanel from './SessionPanel.vue'
import { useMachineStore } from '@/features/machines/stores/machineStore'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { summarizeUsage } from '@/features/chat/usage'
import type { DraftConfig } from '@/features/agent/sessionTypes'
import type { SessionResource } from './sessionResources'
import type { MonitorRow } from './sessionMonitors'
import { draft as makeDraft, machine } from './testSupport'

const tools = [
  { id: 'web', name: '联网搜索', description: '' },
  { id: 'runner', name: '工作环境', description: '' },
]
const skills = [{ name: 'deploy-check', description: '' }]
const usage = summarizeUsage(
  [
    {
      id: 'a',
      conversationId: 'c',
      role: 'assistant',
      content: '',
      timestamp: 0,
      status: 'sent',
      usage: { prompt: 60_000, cached: 30_000, completion: 4_000 },
    },
  ],
  128_000
)

const item = (
  key: string,
  title: string,
  extra: Partial<SessionResource> = {}
): SessionResource => ({
  key,
  kind: 'task',
  title,
  detail: '后台任务',
  running: true,
  stopping: false,
  ...extra,
})
// What the host derives (useSessionResources); here, set by each test.
const resources = (
  running: SessionResource[] = [
    item('task:t1', 'bun run build', { taskId: 't1' }),
    item('agent:s1', '查网关 504 日志', { kind: 'agent', sessionId: 's1' }),
  ],
  ended: SessionResource[] = [item('task:t0', 'go test ./...', { running: false })]
) => ({ running, ended, monitors: { active: [] as MonitorRow[], ended: [] as MonitorRow[] } })
const monitorRow = (id: string, title: string, extra: Partial<MonitorRow> = {}): MonitorRow => ({
  id,
  title,
  schedule: '每 10 分钟 · 下次 14:32',
  detail: '带检查命令 · 已触发 3 次',
  cancelFailed: false,
  active: true,
  stopping: false,
  ...extra,
})
const monitors = (
  active: MonitorRow[] = [monitorRow('m1', 'CI 状态', { error: 'exit 2: timeout' })],
  ended: MonitorRow[] = [
    monitorRow('m0', '部署', {
      schedule: '已过期 · 每 1 小时',
      detail: '无检查命令 · 已触发 1 次',
      active: false,
    }),
  ]
) => ({ monitors: { active, ended } })

let wrapper: VueWrapper | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

async function render(props: Record<string, unknown> = {}, { loaded = true } = {}) {
  let model: DraftConfig = makeDraft()
  wrapper = mount(SessionPanel, {
    attachTo: document.body,
    props: {
      layout: 'drawer',
      open: true,
      conversationId: 'thread-1',
      mode: 'agent',
      tools,
      skills,
      usage,
      canShare: true,
      manageLabel: '管理 Agent',
      ...resources(),
      draft: model,
      onUpdateTools: (toolsNext: string[]) => {
        model = { ...model, tools: toolsNext }
        void wrapper!.setProps({ draft: model })
      },
      onUpdateSkills: (skillsNext: string[]) => {
        model = { ...model, skills: skillsNext }
        void wrapper!.setProps({ draft: model })
      },
      ...props,
    },
  })
  if (loaded) {
    const machines = useMachineStore()
    await machines.load()
    await machines.loadDefault()
    await machines.loadMount('thread-1')
  }
  await flushPromises()
  return { w: wrapper, draft: () => model }
}
const tile = (w: VueWrapper, label: string) =>
  w.findAll('.session-tile').find((t) => t.find('.tile-label').text() === label)!
const button = (w: VueWrapper, text: string) =>
  w.findAll('button').find((b) => b.text().includes(text))!
const option = (w: VueWrapper, text: string) =>
  w.findAll('[role="menuitemradio"]').find((b) => b.text().includes(text))

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  api.fetchMachines.mockResolvedValue([
    machine(),
    machine({ id: 'm-2', name: '台式机', online: false }),
  ])
  api.fetchSessionMachine.mockResolvedValue('m-1')
  api.putSessionMachine.mockImplementation(async (_id: string, machineId: string) => machineId)
  // A server with a sandbox: no computer is a choice too.
  api.fetchDefaultMachine.mockResolvedValue({ machineId: '', hostId: '', sandbox: true })
  api.putDefaultMachine.mockImplementation(async (machineId: string) => machineId)
})

describe('SessionPanel drawer', () => {
  it('stays in the page while closed, out of reach, and opens in place', async () => {
    const { w } = await render({ open: false })
    const aside = w.get('aside.session-drawer')
    expect(aside.attributes('aria-hidden')).toBe('true')
    expect(aside.attributes('inert')).toBeDefined()
    await w.setProps({ open: true })
    expect(aside.classes()).toContain('is-open')
  })

  it('tops the panel with computer, capabilities and skills, each saying its state', async () => {
    const { w } = await render()
    expect(tile(w, '电脑').text()).toContain('MacBook Pro')
    expect(tile(w, '能力').text()).toContain('1 项已开')
    expect(tile(w, 'Skills').text()).toContain('未开启')
  })

  it('unfolds a quick tile in place and folds it again', async () => {
    const { w } = await render()
    await tile(w, '能力').trigger('click')
    expect(w.find('.quick-detail').text()).toContain('联网搜索')
    await tile(w, '能力').trigger('click')
    expect(w.find('.quick-detail').exists()).toBe(false)
  })

  it("swaps one quick tile's list for another's while unfolded", async () => {
    const { w } = await render()
    await tile(w, '能力').trigger('click')
    await tile(w, 'Skills').trigger('click')
    const detail = w.get('.quick-detail')
    expect(detail.text()).toContain('deploy-check')
    expect(detail.text()).not.toContain('联网搜索')
    expect(tile(w, '能力').attributes('aria-expanded')).toBe('false')
    expect(tile(w, 'Skills').attributes('aria-expanded')).toBe('true')
  })

  it('switches capabilities and skills on the draft', async () => {
    const { w, draft } = await render()
    await tile(w, '能力').trigger('click')
    await w.get('[role="switch"][aria-label="工作环境"]').trigger('click')
    expect(draft().tools).toEqual(['web', 'runner'])
    await w.get('[role="switch"][aria-label="联网搜索"]').trigger('click')
    expect(draft().tools).toEqual(['runner'])
    await tile(w, 'Skills').trigger('click')
    await button(w, 'deploy-check').trigger('click')
    expect(draft().skills).toEqual(['deploy-check'])
  })

  it('mounts another computer of a saved conversation at once', async () => {
    const { w } = await render()
    api.fetchSessionMachine.mockClear()
    await tile(w, '电脑').trigger('click')
    await button(w, '不使用电脑').trigger('click')
    await flushPromises()
    expect(api.putSessionMachine).toHaveBeenCalledWith('thread-1', '')
    expect(tile(w, '电脑').text()).toContain('不使用')
  })

  it('saves a new conversation’s choice as the default: a computer, none, or the host', async () => {
    api.fetchDefaultMachine.mockResolvedValue({
      machineId: 'm-host',
      hostId: 'm-host',
      sandbox: true,
    })
    const { w } = await render({ conversationId: null })
    expect(tile(w, '电脑').text()).toContain('本机')
    await tile(w, '电脑').trigger('click')
    expect(option(w, '本机')!.attributes('aria-checked')).toBe('true')
    expect(option(w, '不使用电脑')!.attributes('aria-checked')).toBe('false')
    expect(w.text()).toContain('保存为默认电脑')

    await option(w, 'MacBook Pro')!.trigger('click')
    await flushPromises()
    expect(api.putDefaultMachine).toHaveBeenLastCalledWith('m-1')
    await option(w, '不使用电脑')!.trigger('click')
    await flushPromises()
    expect(api.putDefaultMachine).toHaveBeenLastCalledWith('')
    expect(option(w, '不使用电脑')!.attributes('aria-checked')).toBe('true')
    await option(w, '本机')!.trigger('click')
    await flushPromises()
    expect(api.putDefaultMachine).toHaveBeenLastCalledWith('m-host')
    expect(option(w, '本机')!.attributes('aria-checked')).toBe('true')
    expect(api.putSessionMachine).not.toHaveBeenCalled()
  })

  // A fork (a branch run before its 202) shows over its conversation, which stays open.
  it('under a fork shows its conversation’s mount, and a choice mounts that conversation', async () => {
    useChatStore().showView({ sourceId: 'thread-1', session: 'thread-1', path: [], messages: [] })
    const { w } = await render()
    expect(tile(w, '电脑').text()).toContain('MacBook Pro')
    await tile(w, '电脑').trigger('click')
    expect(w.text()).toContain('仅当前会话')
    await option(w, '不使用电脑')?.trigger('click')
    await flushPromises()
    expect(api.putSessionMachine).toHaveBeenCalledWith('thread-1', '')
    expect(api.putDefaultMachine).not.toHaveBeenCalled()
  })

  it('offers the host to a saved conversation as its own mount, not the default', async () => {
    api.fetchDefaultMachine.mockResolvedValue({
      machineId: 'm-host',
      hostId: 'm-host',
      sandbox: true,
    })
    const { w } = await render()
    await tile(w, '电脑').trigger('click')
    expect(w.text()).toContain('仅当前会话')
    await option(w, '本机')!.trigger('click')
    await flushPromises()
    expect(api.putSessionMachine).toHaveBeenCalledWith('thread-1', 'm-host')
    expect(api.putDefaultMachine).not.toHaveBeenCalled()
    expect(option(w, '本机')!.attributes('aria-checked')).toBe('true')
  })

  it('keeps the computer tile in place, veiled, where this server’s own host is the only place to work', async () => {
    api.fetchMachines.mockResolvedValue([])
    api.fetchDefaultMachine.mockResolvedValue({
      machineId: 'm-host',
      hostId: 'm-host',
      sandbox: false,
    })
    const { w } = await render()
    const computer = tile(w, '电脑')
    expect(computer.text()).toContain('仅本机')
    expect(computer.attributes('disabled')).toBeDefined()
    expect(tile(w, '能力')).toBeDefined()
    expect(tile(w, 'Skills')).toBeDefined()
  })

  it('shows the computer tile as usual until the devices and the server are read', async () => {
    api.fetchMachines.mockResolvedValue([])
    api.fetchDefaultMachine.mockReturnValue(new Promise(() => {}))
    const { w } = await render({}, { loaded: false })
    expect(tile(w, '电脑').attributes('disabled')).toBeUndefined()
    const machines = useMachineStore()
    await machines.load()
    void machines.loadDefault()
    await flushPromises()
    const computer = tile(w, '电脑')
    expect(computer.text()).not.toContain('没有设备')
    expect(computer.attributes('disabled')).toBeUndefined()
  })

  it('offers no computer as a choice only where a sandbox runs', async () => {
    api.fetchDefaultMachine.mockResolvedValue({ machineId: '', hostId: '', sandbox: false })
    const { w } = await render()
    await tile(w, '电脑').trigger('click')
    expect(option(w, 'MacBook Pro')).toBeDefined()
    expect(option(w, '不使用电脑')).toBeUndefined()
  })

  it('says a conversation without a sandbox has yet to pick a computer, not that it uses none', async () => {
    api.fetchSessionMachine.mockResolvedValue('')
    api.fetchDefaultMachine.mockResolvedValue({ machineId: '', hostId: '', sandbox: false })
    const { w } = await render()
    expect(tile(w, '电脑').text()).toContain('未选择')
  })

  it('offers no host row where the server has none', async () => {
    const { w } = await render({ conversationId: null })
    await tile(w, '电脑').trigger('click')
    expect(option(w, '本机')).toBeUndefined()
  })

  it('cannot pick an offline computer, and says why a mount failed', async () => {
    const { w } = await render()
    await tile(w, '电脑').trigger('click')
    expect(button(w, '台式机').attributes('disabled')).toBeDefined()
    api.putSessionMachine.mockRejectedValue(createHttpStatusError(403, 'forbidden'))
    await button(w, '不使用电脑').trigger('click')
    await flushPromises()
    expect(w.find('[role="alert"]').exists()).toBe(true)
    expect(tile(w, '电脑').text()).toContain('MacBook Pro')
  })

  it('lists what runs and asks the host to stop or open one', async () => {
    const { w } = await render()
    expect(w.findAll('[data-resource]').map((r) => r.attributes('data-resource'))).toEqual([
      'task:t1',
      'agent:s1',
    ])
    // Only a sub-agent has a conversation to open.
    expect(w.find('[aria-label="打开 bun run build"]').exists()).toBe(false)
    await w.get('[aria-label="停止 bun run build"]').trigger('click')
    expect(w.emitted('stop')?.[0]?.[0]).toMatchObject({ key: 'task:t1' })
    await w.get('[aria-label="打开 查网关 504 日志"]').trigger('click')
    expect(w.emitted('open')?.[0]?.[0]).toMatchObject({ key: 'agent:s1' })
  })

  it('offers no Stop for a sub-agent with nothing yet to stop it through', async () => {
    const { w } = await render(resources([item('call:a1', '整理清单', { kind: 'agent' })], []))
    expect(w.find('[aria-label="停止 整理清单"]').exists()).toBe(false)
  })

  it('shows a stop under way and takes no second press', async () => {
    const { w } = await render(
      resources([item('task:t1', 'build', { taskId: 't1', stopping: true })], [])
    )
    expect(w.get('[data-resource="task:t1"]').text()).toContain('正在停止')
    expect(w.get('[aria-label="停止 build"]').attributes('disabled')).toBeDefined()
  })

  it('folds the ended away until asked', async () => {
    const { w } = await render()
    expect(w.find('[data-resource="task:t0"]').exists()).toBe(false)
    await button(w, '已结束 1').trigger('click')
    expect(w.get('[data-resource="task:t0"]').classes()).toContain('is-ended')
  })

  it('shows files as still being built and Monitor in its place, between running and usage', async () => {
    const { w } = await render(monitors())
    const heads = w.findAll('.section-head').map((h) => h.text().replace(/\s*\d+$/, ''))
    expect(heads).toEqual(['运行中', '文件', 'Monitor', '用量'])
    const soon = w.get('section[data-coming-soon="files"]')
    expect(soon.text()).toContain('开发中')
    expect(soon.find('[aria-hidden="true"]').exists()).toBe(true)
    expect(soon.find('button').exists()).toBe(false)
    expect(w.find('section[data-coming-soon="monitor"]').exists()).toBe(false)
  })

  it('lists each active monitor with its cadence, command, fires and last error', async () => {
    const { w } = await render(monitors())
    const row = w.get('[data-monitor="m1"]')
    for (const text of ['CI 状态', '每 10 分钟 · 下次 14:32', '带检查命令 · 已触发 3 次'])
      expect(row.text()).toContain(text)
    expect(row.get('[title="exit 2: timeout"]').text()).toBe('exit 2: timeout')
  })

  it('cancels a monitor from its row, once, while the cancel is under way', async () => {
    const { w } = await render(monitors())
    await w.get('[aria-label="取消 CI 状态"]').trigger('click')
    expect(w.emitted('cancel-monitor')).toEqual([[expect.objectContaining({ id: 'm1' })]])
    await w.setProps(
      monitors([monitorRow('m1', 'CI 状态', { stopping: true, detail: '正在取消…' })], [])
    )
    expect(w.get('[aria-label="取消 CI 状态"]').attributes('disabled')).toBeDefined()
    expect(w.get('[data-monitor="m1"]').text()).toContain('正在取消…')
  })

  it('folds the ended monitors under 已结束, with why each ended', async () => {
    const { w } = await render({ ...resources([], []), ...monitors() })
    expect(w.find('[data-monitor="m0"]').exists()).toBe(false)
    await button(w, '已结束 1').trigger('click')
    const row = w.get('[data-monitor="m0"]')
    expect(row.text()).toContain('已过期 · 每 1 小时')
    expect(row.find('[aria-label="取消 部署"]').exists()).toBe(false)
  })

  it('says when no monitor is active', async () => {
    const { w } = await render(monitors([], []))
    expect(w.text()).toContain('没有运行中的 Monitor')
  })

  it('says so when nothing runs', async () => {
    const { w } = await render(resources([], []))
    expect(w.text()).toContain('没有运行中的后台任务或子 Agent')
    expect(w.find('.section-head .count').exists()).toBe(false)
  })

  it('shows the conversation’s real usage, or says there is none yet', async () => {
    const { w } = await render()
    expect(w.find('.usage-details').text()).toContain('128k')
    await w.setProps({ usage: undefined })
    expect(w.find('.usage-details').exists()).toBe(false)
    expect(w.text()).toContain('还没有用量数据')
  })

  it('rests computer, capabilities and skills together in Chat mode and hides save-as-Agent', async () => {
    const { w } = await render()
    expect(button(w, '存为 Agent')).toBeDefined()
    await tile(w, '能力').trigger('click')
    await w.setProps({ mode: 'chat' })
    for (const label of ['电脑', '能力', 'Skills'])
      expect(tile(w, label).attributes('disabled')).toBeDefined()
    expect(w.find('.quick-detail').exists()).toBe(false)
    expect(w.find('.quick-note').exists()).toBe(true)
    expect(button(w, '存为 Agent')).toBeUndefined()
    expect(button(w, '截图分享')).toBeDefined()
    expect(button(w, '管理 Agent')).toBeDefined()
  })

  it('shares, saves and manages from the foot; sharing needs a message', async () => {
    const { w } = await render({ canShare: false })
    expect(button(w, '截图分享').attributes('disabled')).toBeDefined()
    await w.setProps({ canShare: true })
    await button(w, '截图分享').trigger('click')
    await button(w, '存为 Agent').trigger('click')
    await button(w, '管理 Agent').trigger('click')
    expect(Object.keys(w.emitted())).toEqual(expect.arrayContaining(['share', 'save', 'manage']))
  })

  it('shows the 管理 text it is given, in both layouts', async () => {
    const { w } = await render({ manageLabel: '管理模型' })
    await button(w, '管理模型').trigger('click')
    expect(w.emitted('manage')).toHaveLength(1)
    await w.setProps({ layout: 'tiles' })
    expect(w.find('.tiles-foot').text()).toContain('管理模型')
  })

  it('closes on its button and on Escape', async () => {
    const { w } = await render()
    await w.get('[aria-label="关闭"]').trigger('click')
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(w.emitted('close')).toHaveLength(2)
  })

  it('refreshes the devices and the default each time it opens', async () => {
    const { w } = await render({ open: false })
    api.fetchMachines.mockClear()
    api.fetchDefaultMachine.mockClear()
    await w.setProps({ open: true })
    expect(api.fetchMachines).toHaveBeenCalledTimes(1)
    expect(api.fetchDefaultMachine).toHaveBeenCalledTimes(1)
  })
})

describe('SessionPanel tiles', () => {
  it('renders only while open', async () => {
    const { w } = await render({ layout: 'tiles', open: false })
    expect(w.find('.session-tiles').exists()).toBe(false)
    await w.setProps({ open: true })
    expect(w.find('.session-tiles').exists()).toBe(true)
  })

  it('shows every area as a tile, the first running item named', async () => {
    const { w } = await render({ layout: 'tiles' })
    const labels = w.findAll('.tile-label').map((l) => l.text())
    expect(labels).toEqual([
      '电脑',
      '能力',
      'Skills',
      '截图',
      '运行中',
      '上下文',
      '文件',
      'Monitor',
    ])
    expect(tile(w, '运行中').text()).toContain('bun run build 等 2 个')
    expect(tile(w, '上下文').text()).toContain('64k · 50%')
  })

  it('drills into a tile and comes back with the back button or Escape', async () => {
    const { w } = await render({ layout: 'tiles' })
    await tile(w, '上下文').trigger('click')
    expect(w.find('.page-head').text()).toContain('用量')
    await w.get('[aria-label="返回"]').trigger('click')
    expect(w.find('.tile-grid').exists()).toBe(true)
    await tile(w, '运行中').trigger('click')
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(w.find('.tile-grid').exists()).toBe(true)
    expect(w.emitted('close')).toBeUndefined()
  })

  it('slides a page in from the right, and back to the grid from the left', async () => {
    const { w } = await render({ layout: 'tiles' })
    // The view coming in carries the direction's transition classes.
    const entering = () => w.get('.tiles-view[class*="-enter-active"]').classes()
    await tile(w, '运行中').trigger('click')
    expect(entering()).toContain('drill-in-enter-active')
    await w.get('[aria-label="返回"]').trigger('click')
    expect(entering()).toContain('drill-out-enter-active')
  })

  it('closes on a click outside, not on the capsule that toggles it', async () => {
    const { w } = await render({ layout: 'tiles' })
    const capsule = document.createElement('button')
    capsule.dataset.sessionCapsule = ''
    document.body.append(capsule)
    capsule.click()
    expect(w.emitted('close')).toBeUndefined()
    document.body.click()
    expect(w.emitted('close')).toHaveLength(1)
    capsule.remove()
  })

  it('stays open when a tile drills in, though the tile leaves the page', async () => {
    const { w } = await render({ layout: 'tiles' })
    tile(w, '运行中').element.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()
    expect(w.find('.page-head').text()).toContain('运行中')
    expect(w.emitted('close')).toBeUndefined()
  })

  it('starts again from the grid when reopened', async () => {
    const { w } = await render({ layout: 'tiles' })
    await tile(w, '上下文').trigger('click')
    await w.setProps({ open: false })
    await w.setProps({ open: true })
    expect(w.find('.tile-grid').exists()).toBe(true)
  })

  it('shows files as a tile still being built, which does not open', async () => {
    const { w } = await render({ layout: 'tiles' })
    expect(tile(w, '文件').text()).toContain('开发中')
    expect(tile(w, '文件').attributes('disabled')).toBeDefined()
  })

  it('counts the active monitors on its tile, or says none', async () => {
    const { w } = await render({ layout: 'tiles', ...monitors() })
    expect(tile(w, 'Monitor').text()).toContain('1 个运行中')
    expect(tile(w, 'Monitor').attributes('disabled')).toBeUndefined()
    await w.setProps(monitors([monitorRow('m1', 'CI 状态'), monitorRow('m2', '部署')], []))
    expect(tile(w, 'Monitor').text()).toContain('2 个运行中')
    await w.setProps(monitors([], []))
    expect(tile(w, 'Monitor').text()).toContain('无')
  })

  it('opens the Monitor page from its tile and cancels there', async () => {
    const { w } = await render({ layout: 'tiles', ...monitors() })
    await tile(w, 'Monitor').trigger('click')
    expect(w.get('[data-monitor="m1"]').text()).toContain('每 10 分钟 · 下次 14:32')
    await w.get('[aria-label="取消 CI 状态"]').trigger('click')
    expect(w.emitted('cancel-monitor')).toHaveLength(1)
  })

  it('dims the share tile with no message to share', async () => {
    const { w } = await render({ layout: 'tiles', canShare: false })
    expect(tile(w, '截图').attributes('disabled')).toBeDefined()
  })

  it('hides save-as-Agent in tiles layout when in Chat mode while keeping manage visible', async () => {
    const { w } = await render({ layout: 'tiles', mode: 'agent', manageLabel: '管理 Agent' })
    expect(button(w, '存为 Agent')).toBeDefined()
    await w.setProps({ mode: 'chat', manageLabel: '管理模型' })
    expect(button(w, '存为 Agent')).toBeUndefined()
    expect(button(w, '管理模型')).toBeDefined()
  })
})
