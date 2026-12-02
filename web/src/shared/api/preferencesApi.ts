import { chatApiClient } from '@/shared/api/base'

export interface UserPreferences {
  memory_enabled: boolean
  // The catalog model id that extracts and consolidates memories; '' takes
  // memory_default_model.
  memory_model: string
  // The deployment's memory model for an empty choice; '' follows each
  // conversation's own model.
  memory_default_model: string
  // RFC3339: memory upkeep is paused after failures until then; '' when not.
  memory_retry_at: string
  experience_improvement_enabled: boolean
  // Off: once a channel's retries are spent the run moves on by itself.
  manual_channel_switch: boolean
}

export type PreferenceTopic = 'memory' | 'capture' | 'model' | '*'

const MEMORY_SETTINGS_PATH = '/api/memory/settings'
const EXPERIENCE_CONSENT_PATH = '/api/experience/consent'
const MODEL_SETTINGS_PATH = '/api/model/settings'

const requireBoolean = (value: unknown, field: string): boolean => {
  if (typeof value !== 'boolean') {
    throw new Error(`Invalid preference response: ${field} must be a boolean`)
  }
  return value
}

type MemoryPreferences = Pick<
  UserPreferences,
  'memory_enabled' | 'memory_model' | 'memory_default_model' | 'memory_retry_at'
>
interface MemorySettingsBody {
  enabled?: unknown
  model?: unknown
  default_model?: unknown
  retry_at?: unknown
}
// A server older than the model setting answers without the model fields: they
// stay unconfirmed and the switch still works. retry_at is left out whenever
// upkeep is not paused, so its absence is an answer.
const memoryPreferences = (data: MemorySettingsBody | undefined): Partial<MemoryPreferences> => {
  const prefs: Partial<MemoryPreferences> = {
    memory_enabled: requireBoolean(data?.enabled, 'enabled'),
    memory_retry_at: typeof data?.retry_at === 'string' ? data.retry_at : '',
  }
  if (typeof data?.model === 'string') prefs.memory_model = data.model
  if (typeof data?.default_model === 'string') prefs.memory_default_model = data.default_model
  return prefs
}

// Failures propagate: a defaulted value is not a server confirmation, and
// consent must never be inferred from a failed request.
export const getMemorySettings = async (): Promise<Partial<MemoryPreferences>> => {
  const response = await chatApiClient.get<MemorySettingsBody>(MEMORY_SETTINGS_PATH)
  return memoryPreferences(response.data)
}

// Sends only the fields given; the server applies them together and answers with
// the whole setting.
export const updateMemorySettings = async (
  patch: Partial<Pick<MemoryPreferences, 'memory_enabled' | 'memory_model'>>
): Promise<Partial<MemoryPreferences>> => {
  const body: { enabled?: boolean; model?: string } = {}
  if (patch.memory_enabled !== undefined) body.enabled = patch.memory_enabled
  if (patch.memory_model !== undefined) body.model = patch.memory_model
  const response = await chatApiClient.put<MemorySettingsBody>(MEMORY_SETTINGS_PATH, body)
  return memoryPreferences(response.data)
}

export const getExperienceConsent = async (): Promise<boolean> => {
  const response = await chatApiClient.get<{ enabled?: unknown }>(EXPERIENCE_CONSENT_PATH)
  return requireBoolean(response.data?.enabled, 'enabled')
}

export const updateExperienceConsent = async (enabled: boolean): Promise<boolean> => {
  const response = await chatApiClient.put<{ enabled?: unknown }>(EXPERIENCE_CONSENT_PATH, {
    enabled,
  })
  return requireBoolean(response.data?.enabled, 'enabled')
}

export const getModelSettings = async (): Promise<boolean> => {
  const response = await chatApiClient.get<{ manual_channel_switch?: unknown }>(MODEL_SETTINGS_PATH)
  return requireBoolean(response.data?.manual_channel_switch, 'manual_channel_switch')
}

export const updateModelSettings = async (manualChannelSwitch: boolean): Promise<boolean> => {
  const response = await chatApiClient.put<{ manual_channel_switch?: unknown }>(
    MODEL_SETTINGS_PATH,
    { manual_channel_switch: manualChannelSwitch }
  )
  return requireBoolean(response.data?.manual_channel_switch, 'manual_channel_switch')
}

// Reads either one domain endpoint or all three in parallel via Promise.allSettled.
// For '*', partial failures return only the fulfilled domains so callers never
// fabricate unconfirmed values (especially consent = false); total failure rejects.
export const getPreferences = async (
  topic: PreferenceTopic = '*'
): Promise<Partial<UserPreferences>> => {
  if (topic === 'memory') {
    return getMemorySettings()
  }
  if (topic === 'capture') {
    return { experience_improvement_enabled: await getExperienceConsent() }
  }
  if (topic === 'model') {
    return { manual_channel_switch: await getModelSettings() }
  }
  const [memory, capture, model] = await Promise.allSettled([
    getMemorySettings(),
    getExperienceConsent(),
    getModelSettings(),
  ])
  const confirmed: Partial<UserPreferences> = {}
  if (memory.status === 'fulfilled') Object.assign(confirmed, memory.value)
  if (capture.status === 'fulfilled') confirmed.experience_improvement_enabled = capture.value
  if (model.status === 'fulfilled') confirmed.manual_channel_switch = model.value
  if (Object.keys(confirmed).length === 0) {
    const firstRejection = [memory, capture, model].find((r) => r.status === 'rejected')
    throw firstRejection?.status === 'rejected'
      ? firstRejection.reason
      : new Error('Failed to load preferences')
  }
  return confirmed
}

export const updatePreferences = async (
  prefs: Partial<UserPreferences>
): Promise<Partial<UserPreferences>> => {
  const writes: Array<Promise<Partial<UserPreferences>>> = []
  if (prefs.memory_enabled !== undefined || prefs.memory_model !== undefined) {
    const { memory_enabled, memory_model } = prefs
    writes.push(updateMemorySettings({ memory_enabled, memory_model }))
  }
  if (prefs.experience_improvement_enabled !== undefined) {
    const enabled = prefs.experience_improvement_enabled
    writes.push(
      updateExperienceConsent(enabled).then((v) => ({ experience_improvement_enabled: v }))
    )
  }
  if (prefs.manual_channel_switch !== undefined) {
    const enabled = prefs.manual_channel_switch
    writes.push(updateModelSettings(enabled).then((v) => ({ manual_channel_switch: v })))
  }
  if (writes.length === 0) {
    throw new Error('No preference field set')
  }
  const settled = await Promise.all(writes)
  return Object.assign({}, ...settled) as Partial<UserPreferences>
}
