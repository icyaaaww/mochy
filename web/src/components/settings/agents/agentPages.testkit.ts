// Shared by the Agent page tests: stores filled as the app loads them, the agent API
// mocked by the test file, and a router on the settings routes.
import { createPinia, setActivePinia } from 'pinia'
import { h } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import type { Agent } from '@/features/agent'
import { useAgentStore } from '@/features/agent'
import { useModelCatalogStore, useProviderStore, type CatalogModel } from '@/features/provider'
import { useMachineStore } from '@/features/machines'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'

export const model = (
  id: string,
  name: string,
  over: Partial<CatalogModel> = {}
): CatalogModel => ({
  id,
  name,
  description: '',
  providerPriorityEnabled: false,
  thinkingLevels: null,
  officialThinkingLevels: null,
  position: 0,
  createdAt: '',
  updatedAt: '',
  ...over,
})

export const agent = (over: Partial<Agent> & Pick<Agent, 'id' | 'name'>): Agent => ({
  version: 1,
  description: '',
  system_prompt: '',
  model: 'claude-opus-5-5',
  thinking: 'auto',
  tools: [],
  skills: [],
  created_at: '',
  updated_at: '',
  ...over,
})

/**
 * Grok first in the list but with no channel; Claude routed through AiHubMix with the
 * official Claude ladder.
 */
export function fillStores(agents: Agent[]) {
  setActivePinia(createPinia())
  const catalog = useModelCatalogStore()
  catalog.models = [
    model('grok-5', 'Grok 5'),
    model('claude-opus-5-5', 'Claude Opus 5.5', {
      officialThinkingLevels: ['low', 'medium', 'high', 'xhigh', 'max'],
    }),
  ]
  useProviderStore().providers = [
    {
      id: 'p1',
      name: 'AiHubMix',
      enabled: true,
      executionMode: 'server',
      machineId: '',
      inlineImages: false,
      baseUrl: 'https://aihubmix.com/v1',
      hasApiKey: true,
      supportedFormats: ['anthropic'],
      endpoints: {},
      bindings: [{ modelId: 'claude-opus-5-5', supportedFormats: ['anthropic'] }],
      position: 0,
      createdAt: '',
      updatedAt: '',
    },
  ]
  useMachineStore().loaded = true
  // Memory on, as the server has said.
  const preferences = usePreferenceStore()
  preferences.memoryLoaded = true
  preferences.memoryEnabled = true
  const store = useAgentStore()
  store.agents = agents
  store.registryTools = ['web', 'runner', 's3']
  store.registrySkills = [
    { name: 'review', description: '审查代码改动' },
    { name: 'deploy', description: '发布到线上' },
  ]
  store.defaultConfig = {
    model: 'grok-5',
    thinking: 'high',
    system_prompt: '你是一个有帮助的助手。',
    tools: ['web'],
    skills: [],
  }
  return store
}

export async function settingsRouter(path: string) {
  const Noop = { render: () => h('div') }
  const router = createRouter({
    history: createMemoryHistory(),
    // Named as the app's: settings pages navigate by the route's name.
    routes: [{ path: '/chat/settings/:section?/:sub*', name: 'settings', component: Noop }],
  })
  await router.push('/chat/settings/agents')
  if (path !== '/chat/settings/agents') await router.push(path)
  return router
}
