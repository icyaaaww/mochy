import type {
  Agent,
  AgentListResponse,
  CreateAgentRequest,
  RegistrySkillsResponse,
  RegistryToolsResponse,
  UpdateAgentRequest,
} from '@/features/agent/types'
import { chatApiClient } from '@/shared/api/base'
import { requestWithPolicy } from '@/shared/api/request'

export const fetchAgents = async (): Promise<AgentListResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<AgentListResponse>('/api/v1/agents', { signal })
      return response.data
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
      const response = await chatApiClient.get<Agent>(`/api/v1/agents/${id}`, { signal })
      return response.data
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
      const response = await chatApiClient.post<Agent>('/api/v1/agents', req, { signal })
      return response.data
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
      const response = await chatApiClient.put<Agent>(`/api/v1/agents/${id}`, req, { signal })
      return response.data
    },
    {
      retryCount: 0,
      timeoutMs: 10000,
    }
  )
}

export const deleteAgent = async (id: string): Promise<void> => {
  return requestWithPolicy(
    async (signal) => {
      await chatApiClient.delete(`/api/v1/agents/${id}`, { signal })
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
      const response = await chatApiClient.get<RegistryToolsResponse>('/api/v1/registry/tools', {
        signal,
      })
      return response.data
    },
    {
      retryCount: 1,
      timeoutMs: 10000,
    }
  )
}

export const reorderAgents = async (ids: string[]): Promise<void> => {
  await chatApiClient.post('/api/v1/agents/reorder', { ids })
}

export const fetchRegistrySkills = async (): Promise<RegistrySkillsResponse> => {
  return requestWithPolicy(
    async (signal) => {
      const response = await chatApiClient.get<RegistrySkillsResponse>('/api/v1/skills', {
        signal,
      })
      return response.data
    },
    {
      retryCount: 1,
      timeoutMs: 10000,
    }
  )
}
