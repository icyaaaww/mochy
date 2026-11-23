import {
  computed,
  inject,
  onScopeDispose,
  provide,
  ref,
  watch,
  type InjectionKey,
  type Ref,
} from 'vue'
import { chatApiClient } from '@/shared/api/base'
import { useChatStore } from '../stores/chatStore'
import type { BackgroundTaskStatus, ToolCallState } from '../types'
import { parseBackgroundTaskMeta } from '../mappers/displayMetadata'

export interface BackgroundTask {
  session_id?: string
  id: string
  call_id: string
  run_id: string
  tool: string
  status: BackgroundTaskStatus
  failure_reason?: string
  created_at: string
  started_at: string
  finished_at?: string
  cancel_requested_at?: string
  /** A sub-agent's model rounds ended so far. */
  rounds?: number
}

export const backgroundTaskLabels: Record<BackgroundTask['status'], string> = {
  running: '后台运行中',
  completed: '已完成',
  failed: '失败',
  cancelled: '已取消',
  timed_out: '已超时',
  interrupted: '已中断',
}

export function backgroundTaskId(call: ToolCallState): string | undefined {
  const meta = parseBackgroundTaskMeta(call.meta?.backgroundTask)
  if (meta) return meta.task_id
  // Compatibility with receipts persisted before structured metadata was introduced.
  if (!call.result) return undefined
  try {
    const receipt: unknown = JSON.parse(call.result)
    if (
      !receipt ||
      typeof receipt !== 'object' ||
      !('status' in receipt) ||
      receipt.status !== 'running'
    )
      return undefined
    if ('task_id' in receipt && typeof receipt.task_id === 'string') return receipt.task_id
  } catch {
    return undefined
  }
  return undefined
}

interface BackgroundTasksContext {
  tasks: Ref<BackgroundTask[]>
  cancel: (taskId: string) => Promise<void>
  /** Any of them still runs. */
  running: Readonly<Ref<boolean>>
}

export const backgroundTasksKey: InjectionKey<BackgroundTasksContext> = Symbol('backgroundTasks')

/** One task's live state from the conversation's task list; running until the list says otherwise. */
export function useBackgroundTask(taskId: () => string | undefined) {
  const context = inject(backgroundTasksKey, undefined)
  const task = computed(() => {
    const id = taskId()
    return id ? context?.tasks.value.find((task) => task.id === id) : undefined
  })
  const running = computed(() => !!taskId() && (task.value?.status ?? 'running') === 'running')
  return { context, task, running }
}

export function useBackgroundTasks(
  conversationId: Ref<string | null | undefined>,
  treeId?: Ref<string | null | undefined>
) {
  const store = useChatStore()
  const tasks = ref<BackgroundTask[]>([])
  const resolvedTreeId = computed(() => {
    const id = conversationId.value
    if (!id || id.startsWith('local_')) return undefined
    return treeId?.value || store.treeIdOf(id) || id
  })
  let generation = 0
  let disposed = false
  let retry: ReturnType<typeof setTimeout> | undefined
  const refresh = async () => {
    const tree = resolvedTreeId.value
    const current = ++generation
    if (retry) clearTimeout(retry)
    if (!tree) {
      tasks.value = []
      return
    }
    try {
      const response = await chatApiClient.get<{ tasks: BackgroundTask[] }>(
        `/api/trees/${encodeURIComponent(tree)}/tasks`
      )
      if (!disposed && current === generation && tree === resolvedTreeId.value)
        tasks.value = response.data.tasks
    } catch {
      if (!disposed && current === generation) retry = setTimeout(() => void refresh(), 3000)
    }
  }
  const cancel = async (taskId: string) => {
    const tree = resolvedTreeId.value
    if (!tree) return
    const response = await chatApiClient.post<BackgroundTask>(
      `/api/trees/${encodeURIComponent(tree)}/tasks/${encodeURIComponent(taskId)}/cancel`
    )
    if (disposed || tree !== resolvedTreeId.value) return
    const index = tasks.value.findIndex((task) => task.id === taskId)
    if (index >= 0) tasks.value[index] = response.data
    else tasks.value.push(response.data)
    void refresh()
  }
  watch(
    resolvedTreeId,
    () => {
      tasks.value = []
      void refresh()
    },
    { immediate: true }
  )
  watch(
    () => (conversationId.value ? store.activities[conversationId.value]?.version : undefined),
    () => void refresh()
  )
  const onFocus = () => void refresh()
  window.addEventListener('focus', onFocus)
  window.addEventListener('online', onFocus)
  onScopeDispose(() => {
    disposed = true
    generation++
    if (retry) clearTimeout(retry)
    window.removeEventListener('focus', onFocus)
    window.removeEventListener('online', onFocus)
  })
  const running = computed(() => tasks.value.some((task) => task.status === 'running'))
  provide(backgroundTasksKey, { tasks, cancel, running })
  return { tasks, refresh, cancel, running }
}
