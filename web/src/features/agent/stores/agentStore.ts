import { ref } from 'vue'
import { defineStore } from 'pinia'
import { debounce } from '@/shared/lib/debounce'
import { reorderAgents } from '@/features/agent/api/agentApi'
import type { Agent, AgentConfiguration, SkillCatalogEntry } from '@/features/agent/types'

export const useAgentStore = defineStore('agent', () => {
  const agents = ref<Agent[]>([])
  const isLoading = ref(false)
  const defaultConfig = ref<AgentConfiguration | null>(null)
  const registryTools = ref<string[]>([])
  const registrySkills = ref<SkillCatalogEntry[]>([])

  const upsertAgent = (agent: Agent) => {
    const idx = agents.value.findIndex((a) => a.id === agent.id)
    if (idx >= 0) {
      agents.value[idx] = agent
    } else {
      agents.value.push(agent)
    }
  }

  const removeAgent = (id: string) => {
    agents.value = agents.value.filter((a) => a.id !== id)
  }

  const debouncedReorder = debounce((ids: string[]) => {
    reorderAgents(ids).catch((err) => console.warn('Failed to persist agent reorder:', err))
  }, 300)

  const reorderAgent = (fromIndex: number, toIndex: number): boolean => {
    if (
      fromIndex < 0 ||
      fromIndex >= agents.value.length ||
      toIndex < 0 ||
      toIndex >= agents.value.length ||
      fromIndex === toIndex
    )
      return false
    const [item] = agents.value.splice(fromIndex, 1)
    if (!item) return false
    agents.value.splice(toIndex, 0, item)
    debouncedReorder(agents.value.map((a) => a.id))
    return true
  }

  const setLoading = (loading: boolean) => {
    isLoading.value = loading
  }

  const setRegistryTools = (tools: string[]) => {
    registryTools.value = tools
  }

  const setRegistrySkills = (skills: SkillCatalogEntry[]) => {
    registrySkills.value = skills
  }

  return {
    agents,
    isLoading,
    defaultConfig,
    registryTools,
    registrySkills,
    upsertAgent,
    removeAgent,
    reorderAgent,
    setLoading,
    setRegistryTools,
    setRegistrySkills,
  }
})
