import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import type { RunAgentInput } from '@/shared/types'
import type { StreamChatCallbacks } from '@/shared/api/chatApi'

// Each run resolves immediately after announcing the backend thread id, so the
// test can inspect exactly which machineId every run carried.
const runs: RunAgentInput[] = []
vi.mock('@/features/chat/api/chatApi', () => ({
  streamChatMessage: vi.fn(async (request: RunAgentInput, callbacks: StreamChatCallbacks) => {
    runs.push(request)
    callbacks.onEvent?.({
      type: 'RUN_STARTED',
      threadId: 'tree_1',
      sessionId: 'session_1',
      runId: 'r',
    })
    callbacks.onEvent?.({ type: 'RUN_FINISHED', threadId: 'session_1', runId: 'r' })
    callbacks.onDone?.()
  }),
  streamSessionEvents: vi.fn(async () => {}),
  fetchSessions: vi.fn(async () => ({ sessions: [] })),
  fetchSessionMessages: vi.fn(async () => ({ messages: [] })),
  fetchPendingQuestions: vi.fn(async () => []),
}))

const fetchSessionMachine = vi.hoisted(() => vi.fn())
const fetchDefaultMachine = vi.hoisted(() => vi.fn())
const putDefaultMachine = vi.hoisted(() => vi.fn())
vi.mock('@/features/machines/api/machineApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/machines/api/machineApi')>()),
  fetchSessionMachine,
  fetchDefaultMachine,
  putDefaultMachine,
}))

import { useChat } from './useChat'
import { registerMachineMountHooks } from './machineMountHooks'
import { createMachineMountHooks, useMachineStore } from '@/features/machines/stores/machineStore'

const hasMachineId = (run: RunAgentInput | undefined) => !!run && 'machineId' in run

describe('useChat machine mount', () => {
  let unregister = () => {}
  beforeEach(() => {
    runs.length = 0
    setActivePinia(createPinia())
    fetchDefaultMachine.mockResolvedValue({ machineId: '', hostId: '', sandbox: true })
    putDefaultMachine.mockImplementation(async (machineId: string) => machineId)
    // The app shell wires these in main.ts; chat itself never imports machines.
    unregister = registerMachineMountHooks(createMachineMountHooks())
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })
  afterEach(() => {
    unregister()
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('omits machineId for a new conversation while the owner has no default machine', async () => {
    const { createConversation, sendMessage } = useChat()
    createConversation()
    await sendMessage('hi')
    expect(hasMachineId(runs[0])).toBe(false)
  })

  it('sends the owner’s default machine for a new conversation, then omits it once unchanged', async () => {
    const { createConversation, sendMessage, activeConversationId } = useChat()
    const machines = useMachineStore()
    createConversation()
    await machines.chooseDefault('m-1')

    await sendMessage('first')
    expect(runs[0]?.machineId).toBe('m-1')
    // The local id was promoted to its branch session_1; the mount followed it.
    expect(activeConversationId.value).toBe('session_1')
    expect(machines.mountOf('session_1')).toBe('m-1')

    await sendMessage('second')
    expect(hasMachineId(runs[1])).toBe(false)
  })

  it('sends nothing for a new conversation once the default is cleared', async () => {
    const { createConversation, sendMessage } = useChat()
    const machines = useMachineStore()
    await machines.chooseDefault('m-1')
    await machines.chooseDefault('')
    createConversation()
    await sendMessage('no machine')
    expect(hasMachineId(runs[0])).toBe(false)
  })

  it('waits for an in-flight default machine read before the first send on a new conversation', async () => {
    let resolveDefault!: (v: { machineId: string; hostId: string; sandbox: boolean }) => void
    fetchDefaultMachine.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveDefault = resolve
        })
    )
    const { createConversation, sendMessage } = useChat()
    const machines = useMachineStore()
    createConversation()
    void machines.loadDefault()

    const sending = sendMessage('hi fast')
    expect(runs).toHaveLength(0)
    resolveDefault({ machineId: 'm-default', hostId: '', sandbox: true })
    await sending
    expect(runs[0]?.machineId).toBe('m-default')
  })

  it('omits machineId for a loaded conversation until the user changes it', async () => {
    fetchSessionMachine.mockResolvedValue('m-1')
    const { sendMessage, activeConversationId, conversations } = useChat()
    const machines = useMachineStore()
    conversations.value.push({ id: 'session_1', title: 't', updatedAt: 0, unreadCount: 0 })
    activeConversationId.value = 'session_1'
    await machines.loadMount('session_1')

    await sendMessage('keep')
    expect(hasMachineId(runs[0])).toBe(false)

    machines.selectMount('session_1', '')
    await sendMessage('unmount')
    expect(runs[1]?.machineId).toBe('')

    await sendMessage('still unmounted')
    expect(hasMachineId(runs[2])).toBe(false)

    machines.selectMount('session_1', 'm-2')
    await sendMessage('switch')
    expect(runs[3]?.machineId).toBe('m-2')
  })

  it('shows a mount the agent got approved during the run, and sends nothing for it', async () => {
    const { streamChatMessage } = await import('@/features/chat/api/chatApi')
    vi.mocked(streamChatMessage).mockImplementationOnce(async (request, callbacks) => {
      runs.push(request)
      callbacks.onEvent?.({
        type: 'RUN_STARTED',
        threadId: 'tree_1',
        sessionId: 'session_1',
        runId: 'r',
      })
      callbacks.onEvent?.({ type: 'CUSTOM', name: 'machine_mount', value: { machine_id: 'm-1' } })
      callbacks.onEvent?.({ type: 'RUN_FINISHED', threadId: 'session_1', runId: 'r' })
      callbacks.onDone?.()
    })
    const { sendMessage, activeConversationId, conversations } = useChat()
    const machines = useMachineStore()
    conversations.value.push({ id: 'session_1', title: 't', updatedAt: 0, unreadCount: 0 })
    activeConversationId.value = 'session_1'

    await sendMessage('use my mac')
    expect(machines.mountOf('session_1')).toBe('m-1')
    await sendMessage('next')
    expect(hasMachineId(runs[1])).toBe(false)
  })

  it('keeps a change pending when the run never starts', async () => {
    const { streamChatMessage } = await import('@/features/chat/api/chatApi')
    vi.mocked(streamChatMessage).mockImplementationOnce(async (request, callbacks) => {
      runs.push(request)
      callbacks.onError?.('offline')
      throw new Error('offline')
    })
    const { sendMessage, activeConversationId, conversations } = useChat()
    const machines = useMachineStore()
    conversations.value.push({ id: 'session_1', title: 't', updatedAt: 0, unreadCount: 0 })
    activeConversationId.value = 'session_1'
    machines.selectMount('session_1', 'm-1')

    await sendMessage('fails').catch(() => {})
    expect(runs[0]?.machineId).toBe('m-1')
    expect(machines.pendingMount('session_1')).toBe('m-1')
  })
})
