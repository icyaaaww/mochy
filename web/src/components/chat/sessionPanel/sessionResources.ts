import type { Conversation, Message, ToolCallState } from '@/features/chat'
import type { ConversationActivity } from '@/shared/types'
import {
  backgroundTaskId,
  backgroundTaskLabels,
  type BackgroundTask,
} from '@/features/chat/composables/backgroundTasks'
import { liveStatusLabel } from '@/features/chat/utils/conversationMapLayout'
import {
  buildFriendlyToolView,
  type FriendlyAgentView,
  type FriendlyToolView,
} from '../toolCallFriendly'
import { parseToolCallPayload } from '../toolCallFormat'
import { subagentBranchId } from '../conversationListDisplay'

/** Something the conversation started that runs on its own: a backgrounded tool
 * call, or a sub-agent. */
export interface SessionResource {
  key: string
  kind: 'task' | 'agent'
  title: string
  detail: string
  running: boolean
  /** A stop was asked for and the server has not reported the end yet. */
  stopping: boolean
  /** The background task behind it, to stop. */
  taskId?: string
  /** A sub-agent's own conversation, to open (and stop when it runs there). */
  sessionId?: string
}

const clock = (iso: string | undefined) =>
  iso
    ? new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
    : ''

function taskResource(
  call: ToolCallState,
  view: FriendlyToolView | null,
  id: string,
  task?: BackgroundTask
): Omit<SessionResource, 'stopping'> {
  const title =
    (view?.kind === 'command' && (view.description || view.command)) ||
    view?.displayName ||
    call.name
  // Until the list arrives the receipt says it runs.
  const status = task?.status ?? 'running'
  const running = status === 'running'
  const started = clock(task?.started_at)
  return {
    key: `task:${id}`,
    kind: 'task',
    title,
    detail: running
      ? ['后台任务', started && `${started} 开始`].filter(Boolean).join(' · ')
      : `后台任务 · ${backgroundTaskLabels[status]}`,
    running,
    taskId: id,
  }
}

function agentResource(
  call: ToolCallState,
  view: FriendlyAgentView,
  input: Pick<Parameters<typeof sessionResources>[0], 'treeId' | 'conversations' | 'activities'>,
  task: BackgroundTask | undefined
): Omit<SessionResource, 'stopping'> {
  const sessionId =
    subagentBranchId(
      { id: call.id, treeId: input.treeId, continuedSessionId: view.continuedSessionId },
      input.conversations
    ) || undefined
  const child = sessionId ? input.conversations.find((c) => c.id === sessionId) : undefined
  const activity = sessionId ? input.activities[sessionId] : undefined
  // Its own run says best; before its branch is listed, the call (or its task) does.
  const running = activity
    ? activity.running
    : task
      ? task.status === 'running'
      : call.status === 'running'
  const ending = activity?.latest_run ? liveStatusLabel[activity.latest_run.status] : '已结束'
  return {
    key: sessionId ? `agent:${sessionId}` : `call:${call.id}`,
    kind: 'agent',
    title: child?.title?.trim() || view.description || '子 Agent',
    detail: running ? '子 Agent · 运行中' : `子 Agent · ${ending}`,
    running,
    taskId: task?.id,
    sessionId,
  }
}

/** What the open branch started and still holds, newest first: its backgrounded
 * calls and its sub-agents, each once. Read off the branch's own tool calls, so
 * another branch's tasks stay with that branch. `pending` and `failed` are the
 * keys of stops asked for here, and of those that did not go through. */
export function sessionResources(input: {
  messages: readonly Message[]
  tasks: readonly BackgroundTask[]
  treeId?: string
  conversations: readonly Conversation[]
  activities: Readonly<Record<string, ConversationActivity>>
  pending?: ReadonlySet<string>
  failed?: ReadonlySet<string>
}): SessionResource[] {
  const tasks = new Map(input.tasks.map((task) => [task.id, task]))
  const seen = new Set<string>()
  const out: SessionResource[] = []
  for (const message of input.messages) {
    for (const call of message.tool_calls ?? []) {
      const taskId = backgroundTaskId(call)
      const task = taskId ? tasks.get(taskId) : undefined
      const view = buildFriendlyToolView(call.name, parseToolCallPayload(call, 'args'), undefined)
      const resource =
        view?.kind === 'agent'
          ? agentResource(call, view, input, task)
          : taskId
            ? taskResource(call, view, taskId, task)
            : undefined
      // A follow-up call to the same sub-agent is the same resource.
      if (!resource || seen.has(resource.key)) continue
      seen.add(resource.key)
      const failed = resource.running && !!input.failed?.has(resource.key)
      out.push({
        ...resource,
        detail: failed ? '停止失败，请重试' : resource.detail,
        stopping:
          resource.running && (!!task?.cancel_requested_at || !!input.pending?.has(resource.key)),
      })
    }
  }
  return out.reverse()
}
