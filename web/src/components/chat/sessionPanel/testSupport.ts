import type { UserMachine } from '@/features/machines/types'
import type { DraftConfig } from '@/features/agent/sessionTypes'
import type { Conversation, Message, ToolCallState } from '@/features/chat'
import type { BackgroundTask } from '@/features/chat/composables/backgroundTasks'
import type { Monitor } from '@/features/chat/composables/monitors'
import type { ActivityRun, ConversationActivity } from '@/features/chat/wire'

export const machine = (overrides: Partial<UserMachine> = {}): UserMachine => ({
  id: 'm-1',
  name: 'MacBook Pro',
  os: 'darwin',
  arch: 'arm64',
  hostname: 'mbp',
  fingerprint: 'f',
  client_version: '0.1.0',
  online: true,
  created_at: '',
  last_seen_at: null,
  ...overrides,
})

export const draft = (overrides: Partial<DraftConfig> = {}): DraftConfig => ({
  model: 'm',
  tools: ['web'],
  skills: [],
  thinking: 'high',
  imageModel: '',
  ...overrides,
})

let seq = 0
export const reply = (calls: ToolCallState[]): Message => ({
  id: `m${++seq}`,
  conversationId: 'thread-1',
  role: 'assistant',
  content: '',
  timestamp: seq,
  status: 'sent',
  tool_calls: calls,
})

/** An exec_command the server moved to the background as `taskId`. */
export const commandCall = (id: string, taskId: string, cmd: string, description = '') =>
  ({
    id,
    name: 'exec_command',
    status: 'done',
    args: JSON.stringify({ cmd, description }),
    result: '{"status":"running"}',
    meta: { backgroundTask: { task_id: taskId, status: 'running' } },
  }) satisfies ToolCallState

/** An Agent call; `taskId` when it went to the background. */
export const agentCall = (
  id: string,
  args: { description?: string; session_id?: string } = {},
  options: { status?: ToolCallState['status']; taskId?: string } = {}
): ToolCallState => ({
  id,
  name: 'Agent',
  status: options.status ?? 'done',
  args: JSON.stringify({ prompt: 'p', ...args }),
  ...(options.taskId
    ? { meta: { backgroundTask: { task_id: options.taskId, status: 'running' as const } } }
    : {}),
})

export const task = (overrides: Partial<BackgroundTask> & { id: string }): BackgroundTask => ({
  call_id: 'c',
  run_id: 'r',
  tool: 'exec_command',
  status: 'running',
  created_at: '2026-10-24T08:00:00Z',
  started_at: '2026-10-24T08:00:00Z',
  ...overrides,
})

export const monitor = (overrides: Partial<Monitor> & { id: string }): Monitor => ({
  description: overrides.id,
  prompt: 'p',
  interval_ms: 600_000,
  has_command: false,
  recurring: true,
  status: 'active',
  fires: 0,
  check_errors: 0,
  next_at: '2026-12-05T06:32:00Z',
  expires_at: '2026-12-12T06:22:00Z',
  created_at: '2026-12-05T06:22:00Z',
  branch: 'thread-1',
  ...overrides,
})

/** A sub-agent's branch, started by `callId` in tree `treeId`. */
export const child = (id: string, callId: string, title = '', treeId = 'tree-1'): Conversation => ({
  id,
  title,
  updatedAt: 0,
  unreadCount: 0,
  treeId: `${id}-tree`,
  origin: {
    kind: 'agent',
    parent_tree_id: treeId,
    parent_session_id: 'thread-1',
    spawned_by_tool_call_id: callId,
  },
})

export const activity = (
  running: boolean,
  latest?: ActivityRun['status']
): ConversationActivity => ({
  version: 1,
  running,
  has_unread: false,
  unread_runs: [],
  ...(latest
    ? { latest_run: { run_id: 'r', session_id: 's', status: latest, final_message_id: 0 } }
    : {}),
})
