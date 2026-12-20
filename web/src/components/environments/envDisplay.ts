import {
  environmentTargetId,
  formatHoldReasons,
  isEphemeralSandbox,
  isRunningState,
  isStoppedState,
  type ContainerDetail,
} from '@/features/container-inspector'
import type { UserMachine } from '@/features/machines/types'

export const VIRTUAL_EMPTY_ID = 'virtual-empty'

const MS_PER_MINUTE = 60_000

/** Parses unix seconds, unix milliseconds, or ISO timestamp strings into epoch ms. */
export const parseTimestampMs = (value: number | string | undefined | null): number | null => {
  if (value === undefined || value === null || value === '') return null
  if (typeof value === 'number') {
    if (!Number.isFinite(value) || value <= 0) return null
    return value < 1e12 ? value * 1000 : value
  }
  const parsed = Date.parse(value)
  return Number.isFinite(parsed) ? parsed : null
}

export const formatDurationShort = (diffMs: number): string => {
  const safeMs = Math.max(0, diffMs)
  const mins = Math.max(1, Math.ceil(safeMs / MS_PER_MINUTE))
  if (mins < 60) return `${mins}m`
  const hours = Math.floor(mins / 60)
  const remMins = mins % 60
  if (hours < 24) return remMins > 0 ? `${hours}h${remMins}m` : `${hours}h`
  const days = Math.floor(hours / 24)
  const remHours = hours % 24
  return remHours > 0 ? `${days}d${remHours}h` : `${days}d`
}

const resolveIdleSleepAtMs = (env: ContainerDetail): number | null => {
  const direct = parseTimestampMs(env.idle_sleep_at)
  if (direct) return direct
  const lastActive = parseTimestampMs(env.last_active_at)
  if (lastActive && env.idle_timeout_sec && env.idle_timeout_sec > 0) {
    return lastActive + env.idle_timeout_sec * 1000
  }
  return null
}

const resolveAutoDestroyAtMs = (env: ContainerDetail): number | null => {
  if (env.never_auto_destroy) return null
  const direct = parseTimestampMs(env.auto_destroy_at) ?? parseTimestampMs(env.reclaim_at)
  if (direct) return direct
  const stoppedAt = parseTimestampMs(env.stopped_at)
  if (stoppedAt && env.stopped_retention_sec && env.stopped_retention_sec > 0) {
    return stoppedAt + env.stopped_retention_sec * 1000
  }
  return null
}

export const environmentSpecs = (env: ContainerDetail): string => {
  const parts: string[] = []
  if (env.cpu_cores && env.cpu_cores > 0) parts.push(`${env.cpu_cores} 核 CPU`)
  if (env.memory_bytes && env.memory_bytes > 0) {
    const mib = env.memory_bytes / 2 ** 20
    const memory = mib >= 1024 ? `${Number((mib / 1024).toFixed(2))} GiB` : `${Math.round(mib)} MiB`
    parts.push(`${memory} 内存`)
  }
  return parts.join(' · ')
}

export interface EnvSubline {
  lamp: string
  text: string
}

export const environmentStatus = (env: ContainerDetail, nowMs: number): EnvSubline => {
  if (isStoppedState(env.state)) {
    const at = isEphemeralSandbox(env) ? resolveAutoDestroyAtMs(env) : null
    const retention = env.stopped_retention_sec
    let text = '已休眠'
    if (at) text += at > nowMs ? ` · ${formatDurationShort(at - nowMs)} 后清理` : ' · 即将清理'
    else if (isEphemeralSandbox(env) && !env.never_auto_destroy && retention)
      text += ` · 休眠满 ${formatDurationShort(retention * 1000)} 后清理`
    return { lamp: 'ms-lamp-warn', text }
  }
  if (!isRunningState(env.state))
    return { lamp: 'ms-lamp-off', text: env.status || env.state || '准备中' }
  const holds = formatHoldReasons(env.active_holds)
  if (holds) return { lamp: 'ms-lamp-run', text: holds }
  const at = resolveIdleSleepAtMs(env)
  let text = '运行中'
  if (at) text += at > nowMs ? ` · ${formatDurationShort(at - nowMs)} 后休眠` : ' · 即将休眠'
  else if (env.idle_timeout_sec && env.idle_timeout_sec > 0)
    text += ` · 空闲 ${formatDurationShort(env.idle_timeout_sec * 1000)} 后休眠`
  return { lamp: 'ms-lamp-ok', text }
}

export const formatLastSeen = (value: string | null | undefined): string => {
  if (!value) return '未知'
  const time = Date.parse(value)
  if (Number.isNaN(time)) return '未知'
  const minutes = Math.floor((Date.now() - time) / MS_PER_MINUTE)
  if (minutes < 1) return '刚刚'
  if (minutes < 60) return `${minutes} 分钟前`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours} 小时前`
  const days = Math.floor(hours / 24)
  if (days < 30) return `${days} 天前`
  return new Date(time).toLocaleDateString()
}

export const formatProfileLabel = (profile: string): string => {
  if (profile === 'default') return '默认规格'
  if (profile === 'heavy') return '高性能规格'
  return profile
}

export const getAvailableTiers = (
  env: ContainerDetail | null | undefined,
  globalTiers: readonly string[]
): string[] => {
  if (env?.available_tiers && env.available_tiers.length > 0) return [...env.available_tiers]
  return [...globalTiers]
}

export const hasMultipleSpecTiers = (
  env: ContainerDetail | null | undefined,
  globalTiers: readonly string[],
  globalProfiles: readonly string[] = []
): boolean => getAvailableTiers(env, globalTiers).length > 1 || globalProfiles.length > 1

export const nextWorkspacePlaceholder = (workspaces: readonly ContainerDetail[]): string => {
  const used = new Set(workspaces.map((w) => w.name?.trim()).filter(Boolean))
  if (!used.has('工作区')) return '工作区'
  let n = 2
  while (used.has(`工作区 ${n}`)) n += 1
  return `工作区 ${n}`
}

export const resolveDefaultEnvSelection = (params: {
  host: UserMachine | null
  machines: readonly UserMachine[]
  workspaces: readonly ContainerDetail[]
  ephemerals: readonly ContainerDetail[]
  sandboxesEnabled: boolean
}): string | null => {
  const firstWorkspace = params.workspaces[0]
  if (firstWorkspace) return environmentTargetId(firstWorkspace)
  if (params.host) return params.host.id
  const firstMachine = params.machines[0]
  if (firstMachine) return firstMachine.id
  if (params.sandboxesEnabled) return VIRTUAL_EMPTY_ID
  const firstEphemeral = params.ephemerals[0]
  if (firstEphemeral) return environmentTargetId(firstEphemeral)
  return null
}

export const isEnvMatch = (env: ContainerDetail, id: string): boolean =>
  env.id === id || env.world_id === id

export const envRootPath = (env: ContainerDetail): string => {
  if (env.kind === 'user_machine') {
    const dir = env.work_dir?.replaceAll('\\', '/') || '/'
    return dir.startsWith('/') ? dir : '/' + dir
  }
  if (env.work_dir?.trim()) return env.work_dir.trim()
  return isEphemeralSandbox(env) ? '/tmp/work' : '/workspace'
}
