import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

const api = vi.hoisted(() => ({
  fetchMachines: vi.fn(),
  fetchSessionMachine: vi.fn(),
  putSessionMachine: vi.fn(),
}))
vi.mock('@/features/machines/api/machineApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/machines/api/machineApi')>()),
  ...api,
}))

import SessionCapsule from './SessionCapsule.vue'
import { machine } from './testSupport'

const render = async (conversationId = 'thread-1', running = 3) => {
  const wrapper = mount(SessionCapsule, { props: { conversationId, open: false, running } })
  await flushPromises()
  return wrapper
}
const capsule = (w: Awaited<ReturnType<typeof render>>) => w.get('[data-session-capsule]')

describe('SessionCapsule: the header says what the session holds', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    api.fetchMachines.mockResolvedValue([machine()])
    api.fetchSessionMachine.mockResolvedValue('m-1')
  })

  it('shows a mounted, online computer and how many things run', async () => {
    const w = await render()
    expect(capsule(w).find('.bg-lamp-ok').exists()).toBe(true)
    expect(capsule(w).find('.running').text()).toBe('3')
    expect(capsule(w).attributes('aria-label')).toBe('会话面板，已挂载 MacBook Pro，3 个运行中')
  })

  it('marks a mounted computer that went offline', async () => {
    api.fetchMachines.mockResolvedValue([machine({ online: false })])
    const w = await render()
    expect(capsule(w).find('.border-ink-3').exists()).toBe(true)
    expect(capsule(w).attributes('aria-label')).toContain('已挂载 MacBook Pro（离线）')
  })

  it('falls back to a plain panel icon with no computer and nothing running', async () => {
    api.fetchSessionMachine.mockResolvedValue('')
    const w = await render('thread-1', 0)
    expect(capsule(w).classes()).toContain('is-bare')
    expect(capsule(w).find('.running').exists()).toBe(false)
    expect(capsule(w).attributes('aria-label')).toBe('会话面板')
  })

  it('reads the devices and the mount of a saved conversation, again when it changes', async () => {
    const w = await render('thread-1')
    expect(api.fetchMachines).toHaveBeenCalledTimes(1)
    expect(api.fetchSessionMachine).toHaveBeenCalledWith('thread-1')
    await w.setProps({ conversationId: 'thread-2' })
    await flushPromises()
    expect(api.fetchSessionMachine).toHaveBeenLastCalledWith('thread-2')
  })

  it('does not ask the server about a conversation it does not know yet', async () => {
    await render('local_123')
    expect(api.fetchSessionMachine).not.toHaveBeenCalled()
  })

  it('says it is open', async () => {
    const w = await render()
    await w.setProps({ open: true })
    expect(capsule(w).attributes('aria-expanded')).toBe('true')
    expect(capsule(w).classes()).toContain('is-open')
  })
})
