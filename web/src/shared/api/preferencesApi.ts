import { chatApiClient } from '@/shared/api/base'

export interface UserPreferences {
  memory_enabled: boolean
  experience_improvement_enabled: boolean
  // Off: once a channel's retries are spent the run moves on by itself.
  manual_channel_switch: boolean
}

const defaultPreferences: UserPreferences = {
  memory_enabled: false,
  experience_improvement_enabled: false,
  manual_channel_switch: false,
}

// Failures propagate: a defaulted value is not a server confirmation, and
// consent must never be inferred from a failed request.
export const getPreferences = async (): Promise<UserPreferences> => {
  const response = await chatApiClient.get<Partial<UserPreferences>>('/api/v1/preferences')
  return { ...defaultPreferences, ...response.data }
}

export const updatePreferences = async (
  prefs: Partial<UserPreferences>
): Promise<UserPreferences> => {
  const response = await chatApiClient.put<Partial<UserPreferences>>('/api/v1/preferences', prefs)
  return { ...defaultPreferences, ...response.data }
}
