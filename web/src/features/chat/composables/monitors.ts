import { onScopeDispose, ref, watch, type Ref } from 'vue'
import { useTreeList } from './treeList'

export type MonitorStatus =
  | 'active'
  | 'done'
  | 'expired'
  | 'cancelled'
  | 'check_failing'
  | 'environment_gone'
  | 'branch_deleted'
  | 'failed'

/** One monitor as the server lists it; times are RFC 3339. */
export interface Monitor {
  id: string
  description: string
  prompt: string
  /** Set for an interval monitor; `at` for a one-time one. */
  interval_ms?: number
  at?: string
  has_command: boolean
  command?: string
  recurring: boolean
  status: MonitorStatus
  fires: number
  check_errors: number
  /** The stored next check; quiet checks do not report, so it may be in the past. */
  next_at: string
  expires_at: string
  last_error?: string
  last_fired_at?: string
  created_at: string
  ended_at?: string
  branch: string
}

/** Why a monitor ended, by its status. */
export const monitorEndLabels: Record<Exclude<MonitorStatus, 'active'>, string> = {
  done: '已完成',
  expired: '已过期',
  cancelled: '已取消',
  check_failing: '检查连续失败',
  environment_gone: '环境已不可用',
  branch_deleted: '对话已删除',
  failed: '失败',
}

// The displayed next check moves with the clock while the list is read.
const CLOCK_MS = 30_000

/** The conversation's monitors (its root tree's), read only while `active`: the session
 * panel is their one reader, so a closed panel costs no request. */
export function useMonitors(
  conversationId: Ref<string | null | undefined>,
  treeId: Ref<string | null | undefined>,
  active: Ref<boolean>
) {
  const {
    items: monitors,
    refresh,
    cancel,
  } = useTreeList<Monitor, 'monitors'>(conversationId, 'monitors', { treeId, active })
  const now = ref(Date.now())
  let clock: ReturnType<typeof setInterval> | undefined
  // A fresh list is shown against a fresh clock.
  watch(monitors, () => (now.value = Date.now()))
  watch(
    active,
    (on) => {
      if (clock) clearInterval(clock)
      clock = on ? setInterval(() => (now.value = Date.now()), CLOCK_MS) : undefined
    },
    { immediate: true }
  )
  onScopeDispose(() => {
    if (clock) clearInterval(clock)
  })
  return { monitors, now, refresh, cancel }
}
