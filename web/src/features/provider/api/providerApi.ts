import type {
  ChannelBalance,
  ChannelPreset,
  OfficialChannel,
  ProbeResult,
  ProbeTarget,
  Provider,
  ProviderEndpoints,
  ProviderExecutionMode,
  ProviderModelBinding,
  RoutingPolicy,
  RoutingPolicyOverride,
} from '@/features/provider/types'
import {
  routingOverrideFromApi,
  routingOverrideToApi,
  routingPolicyFromApi,
  type ApiRoutingPolicy,
  type ApiRoutingPolicyOverride,
} from '@/features/provider/routingPolicy'
import { chatApiClient } from '@/shared/api/base'
import { getClientExecutorContext } from '@/shared/services/clientExecutor'

// --- snake_case ↔ camelCase mapping ---

interface ApiBinding {
  model_id: string
  override_api_id?: string
  supported_formats: string[]
}

interface ApiProvider {
  id: string
  name: string
  enabled: boolean
  execution_mode?: ProviderExecutionMode
  machine_id?: string
  inline_images?: boolean
  base_url: string
  has_api_key: boolean
  supported_formats: string[]
  endpoints: ProviderEndpoints
  bindings: ApiBinding[]
  position: number
  created_at: string
  updated_at: string
  preset_id?: string
  routing_policy?: ApiRoutingPolicyOverride
}

const bindingFromApi = (b: ApiBinding): ProviderModelBinding => ({
  modelId: b.model_id,
  overrideApiId: b.override_api_id,
  supportedFormats: b.supported_formats,
})

const fromApi = (p: ApiProvider): Provider => {
  const routingPolicy = routingOverrideFromApi(p.routing_policy)
  return {
    id: p.id,
    name: p.name,
    enabled: p.enabled,
    executionMode: p.execution_mode ?? 'server',
    machineId: p.machine_id ?? '',
    inlineImages: p.inline_images ?? false,
    baseUrl: p.base_url,
    hasApiKey: p.has_api_key,
    supportedFormats: p.supported_formats,
    endpoints: p.endpoints,
    bindings: (p.bindings ?? []).map(bindingFromApi),
    position: p.position,
    createdAt: p.created_at,
    updatedAt: p.updated_at,
    ...(p.preset_id ? { presetId: p.preset_id } : {}),
    ...(routingPolicy ? { routingPolicy } : {}),
  }
}

// --- API functions ---

export const fetchProviders = async (): Promise<Provider[]> => {
  const { data } = await chatApiClient.get<ApiProvider[]>('/api/v1/providers')
  return data.map(fromApi)
}

export const createProvider = async (req: {
  id: string
  name: string
  enabled?: boolean
  execution_mode?: ProviderExecutionMode
  machine_id?: string
  inline_images?: boolean
  base_url: string
  api_key?: string
  supported_formats: string[]
  endpoints?: ProviderEndpoints
  routing_policy?: ApiRoutingPolicyOverride
}): Promise<Provider> => {
  const { data } = await chatApiClient.post<ApiProvider>('/api/v1/providers', req)
  return fromApi(data)
}

export const updateProvider = async (
  id: string,
  req: {
    name?: string
    enabled?: boolean
    execution_mode?: ProviderExecutionMode
    machine_id?: string
    inline_images?: boolean
    base_url?: string
    api_key?: string
    supported_formats?: string[]
    endpoints?: ProviderEndpoints
    routing_policy?: ApiRoutingPolicyOverride
  }
): Promise<Provider> => {
  const { data } = await chatApiClient.put<ApiProvider>(
    `/api/v1/providers/${encodeURIComponent(id)}`,
    req
  )
  return fromApi(data)
}

export const getRoutingPolicy = async (): Promise<RoutingPolicy> => {
  const { data } = await chatApiClient.get<ApiRoutingPolicy>('/api/v1/routing-policy')
  return routingPolicyFromApi(data)
}

export const updateRoutingPolicy = async (patch: RoutingPolicyOverride): Promise<RoutingPolicy> => {
  const { data } = await chatApiClient.put<ApiRoutingPolicy>(
    '/api/v1/routing-policy',
    routingOverrideToApi(patch)
  )
  return routingPolicyFromApi(data)
}

export const deleteProvider = async (id: string): Promise<void> => {
  await chatApiClient.delete(`/api/v1/providers/${encodeURIComponent(id)}`)
}

export const reorderProviders = async (ids: string[]): Promise<void> => {
  await chatApiClient.post('/api/v1/providers/reorder', { ids })
}

// Its fields come back in the client's shape already.
export const fetchOfficialChannels = async (): Promise<OfficialChannel[]> => {
  const { data } = await chatApiClient.get<{ channels: OfficialChannel[] }>(
    '/api/v1/providers/official'
  )
  return data.channels
}

export const resetProviders = async (): Promise<Provider[]> => {
  const { data } = await chatApiClient.post<ApiProvider[]>('/api/v1/providers/reset')
  return data.map(fromApi)
}

export const addBinding = async (
  providerId: string,
  req: { model_id: string; override_api_id?: string; supported_formats?: string[] }
): Promise<void> => {
  await chatApiClient.post(`/api/v1/providers/${encodeURIComponent(providerId)}/bindings`, req)
}

export const updateBinding = async (
  providerId: string,
  modelId: string,
  overrideApiId: string,
  req: { supported_formats?: string[] }
): Promise<void> => {
  const params = new URLSearchParams()
  if (overrideApiId) params.set('override_api_id', overrideApiId)
  const qs = params.toString()
  await chatApiClient.put(
    `/api/v1/providers/${encodeURIComponent(providerId)}/bindings/${encodeURIComponent(modelId)}${qs ? `?${qs}` : ''}`,
    req
  )
}

export const deleteBinding = async (
  providerId: string,
  modelId: string,
  overrideApiId?: string
): Promise<void> => {
  const params = new URLSearchParams()
  if (overrideApiId) params.set('override_api_id', overrideApiId)
  const qs = params.toString()
  await chatApiClient.delete(
    `/api/v1/providers/${encodeURIComponent(providerId)}/bindings/${encodeURIComponent(modelId)}${qs ? `?${qs}` : ''}`
  )
}

export const fetchRequestFormats = async (): Promise<string[]> => {
  const { data } = await chatApiClient.get<{ formats: string[] }>('/api/v1/request-formats')
  return data.formats
}

// --- Known channels -------------------------------------------------------------

interface ApiPreset {
  id: string
  name: string
  group: ChannelPreset['group']
  match: string[]
  base_url: string
  formats: string[]
  endpoints?: ProviderEndpoints
  model_list: string
  balance?: string
  key_prefixes?: string[]
  key_hints?: ChannelPreset['keyHints']
  links?: { api_key?: string; console?: string; docs?: string; models?: string; billing?: string }
}

const presetFromApi = (p: ApiPreset): ChannelPreset => ({
  id: p.id,
  name: p.name,
  group: p.group,
  match: p.match,
  baseUrl: p.base_url,
  formats: p.formats,
  endpoints: p.endpoints ?? {},
  modelList: p.model_list,
  balance: p.balance,
  keyPrefixes: p.key_prefixes ?? [],
  keyHints: p.key_hints ?? [],
  links: {
    apiKey: p.links?.api_key,
    console: p.links?.console,
    docs: p.links?.docs,
    models: p.links?.models,
    billing: p.links?.billing,
  },
})

export const fetchProviderPresets = async (): Promise<ChannelPreset[]> => {
  const { data } = await chatApiClient.get<ApiPreset[]>('/api/v1/providers/presets')
  return data.map(presetFromApi)
}

interface ApiBalance {
  kind: ChannelBalance['kind']
  amount: string
  currency: string
  limit?: number
  used_month?: number
  free_requests_left?: number
  low?: boolean
}

const balanceFromApi = (b: ApiBalance): ChannelBalance => ({
  kind: b.kind,
  amount: b.amount,
  currency: b.currency,
  limit: b.limit,
  usedMonth: b.used_month,
  freeRequestsLeft: b.free_requests_left,
  low: b.low,
})

interface ApiProbe {
  auth: ProbeResult['auth']
  error?: ProbeResult['error']
  models?: {
    id: string
    name?: string
    context_window?: number
    max_output?: number
    price_in?: number
    price_out?: number
    price_currency?: string
    free?: boolean
  }[]
  models_error?: ProbeResult['modelsError']
  balance?: ApiBalance
}

// This tab, for a channel sent from the browser: the server reads through it as a send would.
const executorParams = () => {
  const { clientExecutorId, clientInstanceId } = getClientExecutorContext()
  return {
    ...(clientExecutorId && { client_executor_id: clientExecutorId }),
    ...(clientInstanceId && { client_instance_id: clientInstanceId }),
  }
}

// A draft's key goes in the body, never the URL.
const probeBody = (t: ProbeTarget) => ({
  ...('providerId' in t
    ? { provider_id: t.providerId, api_key: t.apiKey || undefined }
    : {
        base_url: t.baseUrl,
        formats: t.formats,
        endpoints: t.endpoints,
        api_key: t.apiKey || undefined,
        execution_mode: t.executionMode,
        ...(t.executionMode === 'machine' ? { machine_id: t.machineId } : {}),
      }),
  ...executorParams(),
})

/** Reads a channel through the server: its key, its models and its balance at once. */
export const probeChannel = async (t: ProbeTarget, signal?: AbortSignal): Promise<ProbeResult> => {
  const { data } = await chatApiClient.post<ApiProbe>('/api/v1/providers/probe', probeBody(t), {
    signal,
  })
  return {
    auth: data.auth,
    error: data.error,
    models: (data.models ?? []).map((m) => ({
      id: m.id,
      name: m.name,
      contextWindow: m.context_window,
      maxOutput: m.max_output,
      priceIn: m.price_in,
      priceOut: m.price_out,
      priceCurrency: m.price_currency,
      free: m.free,
    })),
    modelsError: data.models_error,
    balance: data.balance ? balanceFromApi(data.balance) : undefined,
  }
}

export const fetchBalance = async (id: string): Promise<ChannelBalance> => {
  const { data } = await chatApiClient.get<ApiBalance>(
    `/api/v1/providers/${encodeURIComponent(id)}/balance`,
    { params: executorParams() }
  )
  return balanceFromApi(data)
}
