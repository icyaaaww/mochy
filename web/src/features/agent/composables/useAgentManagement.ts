import { storeToRefs } from 'pinia'
import { useAgentStore } from '@/features/agent/stores/agentStore'
import {
  createAgent,
  updateAgent as updateAgentApi,
  patchAgentOverrides as patchAgentApi,
  deleteAgent as deleteAgentApi,
  fetchRegistryTools,
  fetchRegistrySkills,
} from '@/features/agent/api/agentApi'
import type {
  CreateAgentRequest,
  PatchAgentOverridesRequest,
  UpdateAgentRequest,
} from '@/features/agent/types'

export function useAgentManagement() {
  const store = useAgentStore()
  const { agents, isLoading, registryTools, registrySkills } = storeToRefs(store)

  const loadAgents = () => store.loadAgents()

  const loadRegistry = async () => {
    try {
      const [toolsRes, skillsRes] = await Promise.all([fetchRegistryTools(), fetchRegistrySkills()])
      store.registryTools = toolsRes.tools ?? []
      store.registrySkills = skillsRes.skills ?? []
      return true
    } catch (error) {
      console.error('Failed to load registry:', error)
      return false
    }
  }

  const guarded = async <T>(op: () => Promise<T>, apply: (result: T) => void): Promise<T> => {
    const resetSeq = store.resetSeq
    const result = await op()
    if (store.resetSeq === resetSeq) apply(result)
    return result
  }

  const addAgent = (req: CreateAgentRequest) =>
    guarded(
      () => createAgent(req),
      (agent) => store.upsertAgent(agent)
    )

  const editAgent = (id: string, req: UpdateAgentRequest) =>
    guarded(
      () => updateAgentApi(id, req),
      (agent) => store.upsertAgent(agent)
    )

  const patchAgent = (id: string, req: PatchAgentOverridesRequest) =>
    guarded(
      () => patchAgentApi(id, req),
      (agent) => store.upsertAgent(agent)
    )

  const removeAgent = (id: string, version: number) =>
    guarded(
      () => deleteAgentApi(id, version),
      () => store.removeAgent(id)
    )

  return {
    agents,
    isLoading,
    registryTools,
    registrySkills,
    loadAgents,
    loadRegistry,
    addAgent,
    editAgent,
    patchAgent,
    removeAgent,
  }
}
