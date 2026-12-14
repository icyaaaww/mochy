import type { ActivityRun } from '@/features/chat/wire'

/** What the Agent symbol reports. */
export type AgentState = 'rest' | 'working' | 'waiting' | 'done' | 'failed'

/** How a run's server status reads on the symbol. A stop is the user's own: it rests. */
export const runStatusState = (status: ActivityRun['status'] | undefined): AgentState =>
  status === 'running'
    ? 'working'
    : status === 'succeeded'
      ? 'done'
      : status === 'failed' || status === 'interrupted'
        ? 'failed'
        : 'rest'
