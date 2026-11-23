import { storeToRefs } from 'pinia'
import { useAgentStore } from '@/features/agent/stores/agentStore'
import {
  fetchAgents,
  createAgent,
  updateAgent as updateAgentApi,
  deleteAgent as deleteAgentApi,
  fetchRegistryTools,
  fetchRegistrySkills,
} from '@/features/agent/api/agentApi'
import type { CreateAgentRequest, UpdateAgentRequest } from '@/features/agent/types'

export function useAgentManagement() {
  const store = useAgentStore()
  const { agents, isLoading, registryTools, registrySkills } = storeToRefs(store)

  const loadAgents = async () => {
    store.setLoading(true)
    try {
      const response = await fetchAgents()
      store.agents = response.agents ?? []
      store.defaultConfig = response.default_config ?? null
      return true
    } catch (error) {
      console.error('Failed to load agents:', error)
      return false
    } finally {
      store.setLoading(false)
    }
  }

  const loadRegistry = async () => {
    try {
      const [toolsRes, skillsRes] = await Promise.all([fetchRegistryTools(), fetchRegistrySkills()])
      store.setRegistryTools(toolsRes.tools ?? [])
      store.setRegistrySkills(skillsRes.skills ?? [])
      return true
    } catch (error) {
      console.error('Failed to load registry:', error)
      return false
    }
  }

  const addAgent = async (req: CreateAgentRequest) => {
    const agent = await createAgent(req)
    store.upsertAgent(agent)
    return agent
  }

  const editAgent = async (id: string, req: UpdateAgentRequest) => {
    const version = req.version ?? store.agents.find((a) => a.id === id)?.version
    const agent = await updateAgentApi(id, version !== undefined ? { ...req, version } : req)
    store.upsertAgent(agent)
    return agent
  }

  const removeAgent = async (id: string) => {
    const version = store.agents.find((a) => a.id === id)?.version
    await deleteAgentApi(id, version)
    store.removeAgent(id)
  }

  return {
    agents,
    isLoading,
    registryTools,
    registrySkills,
    loadAgents,
    loadRegistry,
    addAgent,
    editAgent,
    removeAgent,
  }
}
