import type { RunStop } from '@/shared/types'
import type { RunTrouble } from '../types'

const KINDS = new Set(['channel_failed', 'all_channels_failed'])

/** A run's stop as the server sent it (run_stopped, or a run in the activity feed). */
export const parseRunStop = (value: unknown): RunStop | undefined => {
  if (typeof value !== 'object' || value === null) return undefined
  const v = value as Record<string, unknown>
  if (typeof v.kind !== 'string' || !KINDS.has(v.kind)) return undefined
  const text = (field: string) => (typeof v[field] === 'string' ? (v[field] as string) : '')
  return {
    kind: v.kind as RunStop['kind'],
    channel: text('channel'),
    provider_id: text('provider_id'),
    error: text('error'),
    at: text('at'),
  }
}

/** The stopped record of a run known only by its stop (a reload): its one error. */
export const troubleFromStop = (stop: RunStop, fallbackAt: number): RunTrouble => {
  const at = Date.parse(stop.at)
  return {
    state: 'stopped',
    stop: stop.kind,
    channel: stop.channel,
    ...(stop.provider_id ? { channelId: stop.provider_id } : {}),
    attempts: [
      { at: Number.isFinite(at) ? at : fallbackAt, channel: stop.channel, error: stop.error },
    ],
  }
}
