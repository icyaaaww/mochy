import type {
  CatalogModel,
  ModelPreset,
  ProviderExecutionMode,
  ProviderPriorityEntry,
  RouteHop,
  RouteHopReason,
} from '@/features/provider/types'
import { chatApiClient } from '@/shared/api/base'

// --- snake_case ↔ camelCase mapping ---

interface ApiProviderPriorityEntry {
  provider_id: string
  api_model_id: string
}

interface ApiCatalogModel {
  id: string
  name: string
  description: string
  provider_priority_enabled: boolean
  provider_priority?: ApiProviderPriorityEntry[]
  context_window?: number
  thinking_levels?: string[] | null
  official_thinking_levels?: string[] | null
  position: number
  created_at: string
  updated_at: string
}

const priorityFromApi = (
  entries?: ApiProviderPriorityEntry[]
): ProviderPriorityEntry[] | undefined => {
  if (!entries) return undefined
  return entries.map((e) => ({ providerId: e.provider_id, apiModelId: e.api_model_id }))
}

const priorityToApi = (
  entries?: ProviderPriorityEntry[]
): ApiProviderPriorityEntry[] | undefined => {
  if (!entries) return undefined
  return entries.map((e) => ({ provider_id: e.providerId, api_model_id: e.apiModelId }))
}

const fromApi = (m: ApiCatalogModel): CatalogModel => ({
  id: m.id,
  name: m.name,
  description: m.description,
  providerPriorityEnabled: m.provider_priority_enabled,
  providerPriority: priorityFromApi(m.provider_priority),
  contextWindow: m.context_window || undefined,
  thinkingLevels: m.thinking_levels ?? null,
  officialThinkingLevels: m.official_thinking_levels ?? null,
  position: m.position,
  createdAt: m.created_at,
  updatedAt: m.updated_at,
})

// --- API functions ---

export const fetchModels = async (): Promise<CatalogModel[]> => {
  const { data } = await chatApiClient.get<ApiCatalogModel[]>('/api/v1/models')
  return data.map(fromApi)
}

export const createModel = async (req: {
  id: string
  name: string
  description?: string
  provider_priority_enabled?: boolean
  provider_priority?: ApiProviderPriorityEntry[]
  context_window?: number
  /** Unset follows the family's official ladder. */
  thinking_levels?: string[]
}): Promise<CatalogModel> => {
  const { data } = await chatApiClient.post<ApiCatalogModel>('/api/v1/models', req)
  return fromApi(data)
}

export const updateModel = async (
  id: string,
  req: {
    name?: string
    description?: string
    provider_priority_enabled?: boolean
    provider_priority?: ProviderPriorityEntry[]
    /** 0 clears it; undefined leaves it unchanged. */
    context_window?: number
    /** null goes back to the official ladder; undefined leaves it unchanged. */
    thinking_levels?: string[] | null
  }
): Promise<CatalogModel> => {
  const { data } = await chatApiClient.put<ApiCatalogModel>(
    `/api/v1/models/${encodeURIComponent(id)}`,
    {
      name: req.name,
      description: req.description,
      provider_priority_enabled: req.provider_priority_enabled,
      provider_priority: priorityToApi(req.provider_priority),
      context_window: req.context_window,
      thinking_levels: req.thinking_levels,
    }
  )
  return fromApi(data)
}

export const deleteModel = async (id: string): Promise<void> => {
  await chatApiClient.delete(`/api/v1/models/${encodeURIComponent(id)}`)
}

export const reorderModels = async (ids: string[]): Promise<void> => {
  await chatApiClient.post('/api/v1/models/reorder', { ids })
}

export const resetModels = async (): Promise<CatalogModel[]> => {
  const { data } = await chatApiClient.post<ApiCatalogModel[]>('/api/v1/models/reset')
  return data.map(fromApi)
}

interface ApiRouteHop {
  provider_id: string
  provider_name: string
  execution_mode: ProviderExecutionMode
  available: boolean
  reason?: RouteHopReason
  sticky?: boolean
  sticky_expires_in_ms?: number
}

/**
 * The channels the next request for a model would try, checked as a send would check
 * them (this tab's browser executor included). Empty means the server's default channel.
 */
export const fetchModelRoute = async (
  modelId: string,
  executor: { clientExecutorId?: string; clientInstanceId?: string },
  sessionId?: string
): Promise<RouteHop[]> => {
  const { data } = await chatApiClient.get<{ hops: ApiRouteHop[] }>(
    `/api/v1/models/${encodeURIComponent(modelId)}/route`,
    {
      params: {
        client_executor_id: executor.clientExecutorId,
        client_instance_id: executor.clientInstanceId,
        ...(sessionId ? { session_id: sessionId } : {}),
      },
    }
  )
  return data.hops.map((h) => ({
    providerId: h.provider_id,
    providerName: h.provider_name,
    executionMode: h.execution_mode,
    available: h.available,
    reason: h.reason,
    ...(h.sticky ? { sticky: true } : {}),
    ...(typeof h.sticky_expires_in_ms === 'number' &&
    Number.isFinite(h.sticky_expires_in_ms) &&
    h.sticky_expires_in_ms > 0
      ? { stickyExpiresInMs: h.sticky_expires_in_ms }
      : {}),
  }))
}

interface ApiModelPreset {
  id: string
  name: string
  description: string
  context_window?: number
  official_thinking_levels?: string[] | null
}

/** The server's built-in catalog, in its order. */
export const fetchModelPresets = async (): Promise<ModelPreset[]> => {
  const { data } = await chatApiClient.get<ApiModelPreset[]>('/api/v1/models/presets')
  return data.map((m) => ({
    id: m.id,
    name: m.name,
    description: m.description,
    contextWindow: m.context_window || undefined,
    officialThinkingLevels: m.official_thinking_levels ?? null,
  }))
}
