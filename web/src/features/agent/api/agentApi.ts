import type {
  Agent,
  AgentConfiguration,
  AgentListResponse,
  CreateAgentRequest,
  RegistrySkillsResponse,
  RegistryToolsResponse,
  UpdateAgentRequest,
} from '@/features/agent/types'
import type { ThinkingLevel } from '@/features/agent/thinking'
import { chatApiClient } from '@/shared/api/base'
import { requestWithPolicy } from '@/shared/api/request'

interface ApiAgentSpec {
  name: string
  description?: string
  instructions: string
  model?: string
  model_key?: string
  image_model?: string
  image_model_key?: string
  thinking?: string
  mode: 'agent' | 'chat'
  tool_groups?: string[]
  skills?: string[]
}

interface ApiAgent {
  id: string
  kind: string
  version: number
  read_only: boolean
  spec: ApiAgentSpec
  created_at?: string
  updated_at?: string
}

interface ApiDefaultConfig {
  model?: string
  model_key?: string
  image_model?: string
  image_model_key?: string
  thinking?: string
  instructions?: string
  tool_groups?: string[]
  skills?: string[]
}

interface ApiAgentsListResponse {
  agents: ApiAgent[]
  default_config?: ApiDefaultConfig
}

interface ApiToolsResponse {
  tools?: unknown[]
  groups?: string[]
}

interface ApiSkill {
  name: string
  description: string
  disable_model_invocation?: boolean
}

interface ApiSkillsResponse {
  skills?: ApiSkill[]
}

const agentFromApi = (a: ApiAgent): Agent => {
  const imageModel = a.spec.image_model_key || a.spec.image_model || ''
  return {
    id: a.id,
    version: a.version,
    name: a.spec.name,
    description: a.spec.description ?? '',
    system_prompt: a.spec.instructions ?? '',
    model: a.spec.model_key || a.spec.model || '',
    ...(imageModel ? { image_model: imageModel } : {}),
    thinking: ((a.spec.thinking ?? '') || null) as ThinkingLevel | null,
    tools: [...(a.spec.tool_groups ?? [])],
    skills: [...(a.spec.skills ?? [])],
    created_at: a.created_at ?? '',
    updated_at: a.updated_at ?? '',
  }
}

const defaultConfigFromApi = (c?: ApiDefaultConfig): AgentConfiguration | undefined => {
  if (!c) return undefined
  const imageModel = c.image_model_key || c.image_model || ''
  return {
    model: c.model_key || c.model || '',
    ...(imageModel ? { image_model: imageModel } : {}),
    thinking: ((c.thinking ?? '') || null) as ThinkingLevel | null,
    system_prompt: c.instructions ?? '',
    tools: [...(c.tool_groups ?? [])],
    skills: [...(c.skills ?? [])],
  }
}

const specToApi = (req: CreateAgentRequest | UpdateAgentRequest): ApiAgentSpec => ({
  name: req.name,
  description: req.description ?? '',
  instructions: req.system_prompt,
  model: req.model ?? '',
  ...(req.image_model ? { image_model: req.image_model } : {}),
  thinking: req.thinking ?? '',
  mode: 'agent',
  tool_groups: [...(req.tools ?? [])],
  skills: [...(req.skills ?? [])],
})

export const fetchAgents = async (): Promise<AgentListResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<ApiAgentsListResponse>('/api/agents', { signal })
      return {
        agents: (response.data.agents ?? []).filter((a) => !a.read_only).map(agentFromApi),
        default_config: defaultConfigFromApi(response.data.default_config),
      }
    },
    {
      retryCount: 1,
      timeoutMs: 10000,
    }
  )
}

export const fetchAgent = async (id: string): Promise<Agent> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<ApiAgent>(`/api/agents/${encodeURIComponent(id)}`, {
        signal,
      })
      return agentFromApi(response.data)
    },
    {
      retryCount: 1,
      timeoutMs: 10000,
    }
  )
}

export const createAgent = async (req: CreateAgentRequest): Promise<Agent> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.post<ApiAgent>(
        '/api/agents',
        { spec: specToApi(req) },
        { signal }
      )
      return agentFromApi(response.data)
    },
    {
      retryCount: 0,
      timeoutMs: 10000,
    }
  )
}

export const updateAgent = async (id: string, req: UpdateAgentRequest): Promise<Agent> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.put<ApiAgent>(
        `/api/agents/${encodeURIComponent(id)}`,
        { version: req.version ?? 1, spec: specToApi(req) },
        { signal }
      )
      return agentFromApi(response.data)
    },
    {
      retryCount: 0,
      timeoutMs: 10000,
    }
  )
}

export const deleteAgent = async (id: string, version?: number): Promise<void> => {
  return requestWithPolicy(
    async (signal) => {
      await chatApiClient.delete(`/api/agents/${encodeURIComponent(id)}`, {
        params: { version: version ?? 1 },
        signal,
      })
    },
    {
      retryCount: 0,
      timeoutMs: 10000,
    }
  )
}

export const fetchRegistryTools = async (): Promise<RegistryToolsResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<ApiToolsResponse>('/api/tools', {
        signal,
      })
      return { tools: response.data.groups ?? [] }
    },
    {
      retryCount: 1,
      timeoutMs: 10000,
    }
  )
}

export const reorderAgents = async (ids: string[]): Promise<void> => {
  await chatApiClient.post('/api/agents/reorder', { ids })
}

export const fetchRegistrySkills = async (): Promise<RegistrySkillsResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<ApiSkillsResponse>('/api/skills', {
        signal,
      })
      return {
        skills: (response.data.skills ?? [])
          .filter((s) => !s.disable_model_invocation)
          .map((s) => ({ name: s.name, description: s.description })),
      }
    },
    {
      retryCount: 1,
      timeoutMs: 10000,
    }
  )
}
