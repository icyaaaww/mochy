import type { ProviderFallbackInfo, RunStop } from '@/shared/types'
import type { RunTrouble } from '@/features/chat/types'

export interface RetryInfo {
  reason?: string
  attempt?: number
  max_retries?: number
  switchable?: boolean
  phase?: string
  /** The call's channel and its provider id (request_failed, machine_disconnected, slow_ttft);
   *  request_failed: the failed call's error and the wait before the retry;
   *  slow_ttft: delay_ms carries the configured slow-TTFT threshold in milliseconds. */
  channel?: string
  provider_id?: string
  error?: string
  delay_ms?: number
}

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value)

export const isProviderFallbackInfo = (value: unknown): value is ProviderFallbackInfo => {
  if (!isRecord(value)) return false
  const maybeString = (field: string) =>
    value[field] === undefined || typeof value[field] === 'string'
  return (
    maybeString('from_provider_id') &&
    maybeString('from_provider_name') &&
    maybeString('from_model') &&
    maybeString('to_provider_id') &&
    maybeString('to_provider_name') &&
    maybeString('to_model') &&
    maybeString('reason') &&
    maybeString('error') &&
    (value.attempt === undefined || typeof value.attempt === 'number')
  )
}

export const fallbackLabel = (name?: string, id?: string, model?: string, fallback = '默认渠道') =>
  name || id || model || fallback

export const formatRetryHint = (info: RetryInfo): string => {
  if (info.reason === 'machine_disconnected') return '连接中断，正在重试'
  if (info.reason === 'slow_ttft') return '等待首字响应较慢'
  const count = info.attempt && info.max_retries ? `（${info.attempt}/${info.max_retries}）` : ''
  return `请求失败，正在重试${count}...`
}

/**
 * Pure slow-TTFT notice: no failed attempt and no machine wait preceded it, so
 * first output or cancellation clears the line outright instead of showing
 * "0 次重试后恢复" or a bogus stopped-failure bubble.
 */
export const isPureSlowTtft = (trouble: RunTrouble | undefined): boolean =>
  !!trouble &&
  trouble.state === 'retrying' &&
  !trouble.attempts.length &&
  !trouble.machine &&
  trouble.slowTtftSec !== undefined

export const recoveredTrouble = (t: RunTrouble): RunTrouble => {
  const { slowTtftSec: _slow, ...rest } = t
  return { ...rest, state: 'recovered', nextAt: undefined }
}

export const stoppedTroubleOf = (
  trouble: RunTrouble | undefined,
  runStop: RunStop | undefined
): RunTrouble => {
  const channelId = runStop ? runStop.provider_id : trouble?.channelId
  return {
    state: 'stopped',
    ...(runStop ? { stop: runStop.kind } : {}),
    channel: runStop?.channel || trouble?.channel || '',
    ...(channelId ? { channelId } : {}),
    attempts: trouble?.attempts ?? [],
  }
}

export const nextRetryTrouble = (
  v: RetryInfo,
  prev: RunTrouble | undefined,
  now: number
): RunTrouble | null => {
  if (v.reason === 'machine_disconnected') {
    return {
      state: 'retrying',
      channel: v.channel ?? prev?.channel ?? '',
      ...(v.provider_id ? { channelId: v.provider_id } : {}),
      machine: v.phase === 'retrying' ? 'reconnected' : 'waiting',
      switchable: v.switchable === true,
      attempts: [...(prev?.attempts ?? [])],
    }
  }
  if (v.reason === 'slow_ttft') {
    const slowTtftSec =
      typeof v.delay_ms === 'number' && v.delay_ms > 0
        ? Math.max(1, Math.round(v.delay_ms / 1000))
        : 0
    return {
      state: 'retrying',
      channel: v.channel ?? prev?.channel ?? '',
      ...(v.provider_id ? { channelId: v.provider_id } : {}),
      ...(prev?.machine ? { machine: prev.machine } : {}),
      slowTtftSec,
      switchable: v.switchable === true,
      attempts: [...(prev?.attempts ?? [])],
    }
  }
  if (v.reason === 'request_failed') {
    const attempts = [...(prev?.attempts ?? [])]
    if (v.error) attempts.push({ at: now, channel: v.channel ?? '', error: v.error })
    return {
      state: 'retrying',
      channel: v.channel ?? '',
      ...(v.provider_id ? { channelId: v.provider_id } : {}),
      retry: v.attempt,
      maxRetries: v.max_retries,
      nextAt: v.delay_ms ? now + v.delay_ms : undefined,
      switchable: v.switchable === true,
      attempts,
    }
  }
  return null
}

export const nextFallbackTrouble = (
  info: ProviderFallbackInfo,
  prev: RunTrouble | undefined,
  now: number
): RunTrouble => {
  const attempts = [...(prev?.attempts ?? [])]
  const from = fallbackLabel(
    info.from_provider_name,
    info.from_provider_id,
    info.from_model,
    '原渠道'
  )
  if (info.error) attempts.push({ at: now, channel: from, error: info.error })
  const switchReason =
    info.reason === 'slow_ttft' || info.reason === 'first_frame_timeout' ? info.reason : undefined
  return {
    state: 'switched',
    channel: fallbackLabel(info.to_provider_name, info.to_provider_id, info.to_model),
    ...(info.to_provider_id ? { channelId: info.to_provider_id } : {}),
    ...(switchReason ? { switchReason } : {}),
    from,
    attempts,
  }
}
