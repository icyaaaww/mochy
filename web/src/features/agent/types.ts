import type { ThinkingLevel } from './thinking'

export type WorkMode = 'agent' | 'chat'

export type AgentEnvPolicy = 'default' | 'isolated'

export interface Agent {
  id: string
  version: number
  mode?: WorkMode
  name: string
  description?: string
  system_prompt: string
  model?: string
  image_model?: string
  thinking?: ThinkingLevel | null
  tools?: string[]
  skills?: string[]
  // Memory sections whose summaries a new conversation loads at its start.
  memory_sections?: string[]
  // Execution environment trust boundary: default (primary persistent) or isolated.
  envPolicy?: AgentEnvPolicy
  created_at: string
  updated_at: string
}

export interface CreateAgentRequest {
  name: string
  description?: string
  mode?: WorkMode
  system_prompt: string
  model?: string
  image_model?: string
  thinking?: ThinkingLevel | null
  tools?: string[]
  skills?: string[]
  // Left out, the server keeps the stored ones; [] clears them.
  memory_sections?: string[]
  envPolicy?: AgentEnvPolicy
}

export interface UpdateAgentRequest {
  version: number
  name: string
  description?: string
  mode?: WorkMode
  system_prompt: string
  model?: string
  image_model?: string
  thinking?: ThinkingLevel | null
  tools?: string[]
  skills?: string[]
  // Left out, the server keeps the stored ones; [] clears them.
  memory_sections?: string[]
  envPolicy?: AgentEnvPolicy
}

export interface PatchAgentOverridesRequest {
  version: number
  name?: string
  model?: string
  image_model?: string
  thinking?: ThinkingLevel
  tools?: string[]
  skills?: string[]
}

export interface AgentListResponse {
  agents: Agent[]
  default_config?: AgentConfiguration
}

export interface RegistryToolsResponse {
  tools: string[]
}

export interface SkillCatalogEntry {
  name: string
  description: string
}

/** A memory section as an agent's page offers it; description is its summary's first line. */
export interface MemorySection {
  name: string
  description: string
}

export interface RegistrySkillsResponse {
  skills: SkillCatalogEntry[]
}

export interface AgentConfiguration {
  model: string
  image_model?: string
  thinking: ThinkingLevel | null
  system_prompt: string
  tools: string[]
  skills: string[]
}
