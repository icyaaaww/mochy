import { useAgentStore } from '@/features/agent'
import type { PageResolver } from '../pages'
import AgentsPage from './AgentsPage.vue'
import AgentDetailPage from './AgentDetailPage.vue'

/** Agent's pages: the list; 添加 Agent (new); an agent (its id). */
export function useAgentPages(): PageResolver {
  const store = useAgentStore()
  return ([id]) => {
    if (!id)
      return {
        key: 'agents',
        title: 'Agent',
        depth: 1,
        component: AgentsPage,
        add: { label: '添加 Agent', to: ['new'] },
      }
    if (id === 'new')
      return {
        key: 'agents/new',
        title: '添加 Agent',
        depth: 2,
        backLabel: 'Agent',
        component: AgentDetailPage,
      }
    return {
      key: `agents/${id}`,
      title: store.agents.find((a) => a.id === id)?.name ?? 'Agent',
      depth: 2,
      backLabel: 'Agent',
      component: AgentDetailPage,
      props: { id },
    }
  }
}
