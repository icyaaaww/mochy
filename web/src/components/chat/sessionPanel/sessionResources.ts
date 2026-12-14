import type { Conversation, Message, ToolCallState } from '@/features/chat'
import type { ConversationActivity } from '@/features/chat/wire'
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
  call: Pick<ToolCallState, 'name'>,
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
  call: Pick<ToolCallState, 'id' | 'status'>,
  view: Pick<FriendlyAgentView, 'description' | 'continuedSessionId'>,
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
  // A foreground continuation stops by branch. A previous background run
  // on this branch may still be in the list, even with a pending cancel.
  const active = activity?.active_run?.run_id
  const current = task?.status === 'running' && (!active || active === task.id)
  const ending = activity?.latest_run ? liveStatusLabel[activity.latest_run.status] : '已结束'
  return {
    key: sessionId ? `agent:${sessionId}` : `call:${call.id}`,
    kind: 'agent',
    title: child?.title?.trim() || view.description || '子 Agent',
    detail: running ? '子 Agent · 运行中' : `子 Agent · ${ending}`,
    running,
    taskId: running && !current ? undefined : task?.id,
    sessionId,
  }
}

type ResourceInput = Parameters<typeof sessionResources>[0]

// A call is a sub-agent by its view, else a resource only as a background task.
function callResource(
  call: ToolCallState,
  input: ResourceInput,
  tasks: Map<string, BackgroundTask>
) {
  const taskId = backgroundTaskId(call)
  const task = taskId ? tasks.get(taskId) : undefined
  const view = buildFriendlyToolView(call.name, parseToolCallPayload(call, 'args'), undefined)
  const resource =
    view?.kind === 'agent'
      ? agentResource(call, view, input, task)
      : taskId
        ? taskResource(call, view, taskId, task)
        : undefined
  return resource && { resource, task }
}

/** What the branch started in history not loaded yet, oldest first: its tasks and its
 * sub-agents as the server lists them, for calls the loaded messages do not hold. */
function olderResources(input: ResourceInput) {
  const branch = input.branchId
  if (!branch) return []
  const agents = new Map<string, BackgroundTask>()
  const entries: {
    at: number
    resource: Omit<SessionResource, 'stopping'>
    task?: BackgroundTask
  }[] = []
  // The task list is oldest first. A delegated run belongs to its child's
  // session, including a follow-up that did not spawn a new child.
  for (const task of input.tasks) {
    const view = buildFriendlyToolView(task.tool, {}, undefined)
    if (view?.kind === 'agent' && task.session_id) {
      agents.set(task.session_id, task)
    } else if (task.session_id === branch) {
      entries.push({
        at: Date.parse(task.started_at),
        resource: taskResource({ name: task.tool }, view, task.id, task),
        task,
      })
    }
  }
  for (const child of input.conversations) {
    const origin = child.origin
    if (origin?.kind !== 'agent' || origin.parent_session_id !== branch) continue
    const task = agents.get(child.id)
    entries.push({
      at: task ? Date.parse(task.started_at) : child.updatedAt,
      resource: agentResource(
        { id: origin.spawned_by_tool_call_id ?? '', status: 'done' },
        { description: origin.task ?? '', continuedSessionId: child.id },
        input,
        task
      ),
      task,
    })
  }
  return entries.sort((a, b) => a.at - b.at)
}

/** What the open branch started and still holds, newest first: its backgrounded
 * calls and its sub-agents, each once. Read off the branch's own tool calls, so
 * another branch's tasks stay with that branch; the loaded messages may be only the
 * latest page, so what `branchId` started above it comes from the server's lists.
 * `pending` and `failed` are the keys of stops asked for here, and of those that did
 * not go through. */
export function sessionResources(input: {
  messages: readonly Message[]
  tasks: readonly BackgroundTask[]
  treeId?: string
  branchId?: string
  conversations: readonly Conversation[]
  activities: Readonly<Record<string, ConversationActivity>>
  pending?: ReadonlySet<string>
  failed?: ReadonlySet<string>
}): SessionResource[] {
  const tasks = new Map(input.tasks.map((task) => [task.id, task]))
  const calls = input.messages.flatMap((message) => message.tool_calls ?? [])
  const loaded = calls.map((call) => callResource(call, input, tasks))
  const seen = new Set<string>()
  const out: SessionResource[] = []
  for (const entry of [...olderResources(input), ...loaded].reverse()) {
    if (!entry) continue
    const { resource, task } = entry
    // A follow-up call to the same sub-agent is the same resource.
    if (seen.has(resource.key)) continue
    seen.add(resource.key)
    const failed = resource.running && !!input.failed?.has(resource.key)
    out.push({
      ...resource,
      detail: failed ? '停止失败，请重试' : resource.detail,
      stopping:
        resource.running &&
        ((!!resource.taskId && !!task?.cancel_requested_at) || !!input.pending?.has(resource.key)),
    })
  }
  return out
}
