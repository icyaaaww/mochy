import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent, ref } from 'vue'
import { afterEach, expect, it, vi } from 'vitest'
import { chatApiClient } from '@/shared/api/base'
import { backgroundTaskId, useBackgroundTasks } from './backgroundTasks'
import { useChatStore } from '../stores/chatStore'

afterEach(() => vi.restoreAllMocks())

it('reads the background task id from the receipt', () => {
  const base = { id: 'call', name: 'exec_command', status: 'done' as const }
  expect(backgroundTaskId({ ...base, result: '{"task_id":"legacy","status":"running"}' })).toBe(
    'legacy'
  )
  expect(backgroundTaskId({ ...base, result: '{"status":"running"}' })).toBeUndefined()
})

it('ignores stale snapshots after switching conversations and refreshes on reconnect', async () => {
  let finishOld!: (value: unknown) => void
  const get = vi
    .spyOn(chatApiClient, 'get')
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finishOld = resolve
        })
    )
    .mockResolvedValue({ data: { tasks: [{ id: 'current', status: 'running' }] } })
  const tree = ref<string | undefined>('old')
  let state!: ReturnType<typeof useBackgroundTasks>
  const pinia = createPinia()
  const wrapper = mount(
    defineComponent({
      setup() {
        state = useBackgroundTasks(tree)
        return () => null
      },
    }),
    {
      global: { plugins: [pinia] },
    }
  )
  tree.value = 'new'
  await flushPromises()
  expect(state.tasks.value[0]?.id).toBe('current')
  finishOld({ data: { tasks: [{ id: 'stale', status: 'running' }] } })
  await flushPromises()
  expect(state.tasks.value[0]?.id).toBe('current')
  window.dispatchEvent(new Event('online'))
  await flushPromises()
  expect(get).toHaveBeenCalledTimes(3)
  const store = useChatStore(pinia)
  store.activities.new = { version: 2, running: false, has_unread: false, unread_runs: [] }
  await flushPromises()
  expect(get).toHaveBeenCalledTimes(4)
  wrapper.unmount()
  window.dispatchEvent(new Event('online'))
  expect(get).toHaveBeenCalledTimes(4)
})

it('associates plain-text receipts through metadata and prioritizes it over legacy text', () => {
  const base = {
    id: 'call',
    name: 'exec_command',
    status: 'done' as const,
    meta: { backgroundTask: { task_id: 'current', status: 'running' as const } },
  }
  for (const result of [
    undefined,
    'Command started in background.',
    '{"task_id":"old","status":"running"}',
  ]) {
    expect(backgroundTaskId({ ...base, result })).toBe('current')
  }
  expect(
    backgroundTaskId({ ...base, meta: undefined, result: 'Command started in background.' })
  ).toBeUndefined()
})

it('switches to the backfilled tree id once recorded for a deep-linked forked branch', async () => {
  const get = vi
    .spyOn(chatApiClient, 'get')
    .mockResolvedValue({ data: { tasks: [{ id: 't1', status: 'running' }] } })
  const pinia = createPinia()
  const store = useChatStore(pinia)
  store.recordBranchTree('branch-fork', 'tree-root')
  const wrapper = mount(
    defineComponent({
      setup() {
        useBackgroundTasks(ref('branch-fork'))
        return () => null
      },
    }),
    { global: { plugins: [pinia] } }
  )
  await flushPromises()
  expect(get).toHaveBeenCalledExactlyOnceWith('/api/trees/tree-root/tasks')
  wrapper.unmount()
})
