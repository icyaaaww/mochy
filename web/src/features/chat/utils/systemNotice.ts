import type { Message } from '../types'
import { backgroundTaskLabels } from '../composables/backgroundTasks'
import { monitorEndLabels } from '../composables/monitors'

// System-injected turns (task notifications, reminders, injected context) are
// context for the model, not conversation. A recognized one reads as one short
// line; anything else keeps showing its raw text.

const taskLabel = (status: string | undefined): string =>
  status && status in backgroundTaskLabels && status !== 'running'
    ? `后台任务${backgroundTaskLabels[status as keyof typeof backgroundTaskLabels]}`
    : '后台任务通知'

// Hidden context the backend injects, by the opening it writes.
const contextLabels: [prefix: string, label: string][] = [
  ['<todo_reminder>', '已提醒 Agent 更新待办'],
  ['根据用户云空间记忆文件', '已载入记忆'],
  ['<subagent-context>', '已附上委派说明'],
]

const skillUpdateLabel = (reminder: {
  added?: string[]
  updated?: string[]
  removed?: string[]
}): string => {
  const added = reminder.added?.filter(Boolean) ?? []
  const updated = reminder.updated?.filter(Boolean) ?? []
  const removed = reminder.removed?.filter(Boolean) ?? []
  const kinds =
    (added.length > 0 ? 1 : 0) + (updated.length > 0 ? 1 : 0) + (removed.length > 0 ? 1 : 0)
  if (kinds === 0) return 'Skill 已更新'
  if (kinds === 1) {
    if (added.length) return `已新增 Skill：${added.join('、')}`
    if (updated.length) return `Skill 已更新：${updated.join('、')}`
    return `已移除 Skill：${removed.join('、')}`
  }
  const segments: string[] = []
  if (added.length) segments.push(`新增 ${added.join('、')}`)
  if (updated.length) segments.push(`更新 ${updated.join('、')}`)
  if (removed.length) segments.push(`移除 ${removed.join('、')}`)
  return `Skill 已变更：${segments.join('；')}`
}

/** The one-line label of a system-injected message, or undefined to show its raw text. */
export function systemNoticeLabel(message: Message): string | undefined {
  if (!message.hidden) return undefined
  const reminder = message.systemReminder
  if (reminder?.type === 'background_task_input') return '后台命令可能在等待输入'
  if (reminder?.type === 'monitor') {
    const name = reminder.description || reminder.monitor_id
    if (reminder.status === 'fired') return `Monitor 已触发：${name}`
    // An exited stream without an exit code lost its process.
    const lost = reminder.status === 'exited' && reminder.exit === undefined
    const why = lost ? '进程已丢失' : monitorEndLabels[reminder.status]
    return `Monitor 已停止（${why}）：${name}`
  }
  if (reminder?.type === 'skill_update') return skillUpdateLabel(reminder)
  if (reminder?.type === 'background_task' || reminder?.type === 'task_notification')
    return taskLabel(reminder.status)
  const content = message.content.trimStart()
  if (message.notice) {
    // Notifications saved before the display projection carry the status on the wrapper.
    if (!content.startsWith('<system-reminder')) return undefined
    return taskLabel(/^<system-reminder\b[^>]*\bstatus="([a-z_]+)"/.exec(content)?.[1])
  }
  const known = contextLabels.find(([prefix]) => content.startsWith(prefix))?.[1]
  if (known) return known
  // Any other context wrapped in one tag is still system context; plain text falls back.
  return /^<([a-z][\w-]*)\b[^>]*>[\s\S]*<\/\1>\s*$/i.test(content) ? '系统提示' : undefined
}
