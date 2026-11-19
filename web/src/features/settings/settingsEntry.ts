// Where the chat's settings entry leads: the page of what the user is looking at.
import type { SettingsSection } from '@/shared/composables/useDestinationNav'

/**
 * The entry: its text, the shorter one where a name does not fit (the session panel's
 * button), and the settings page it opens (a section and the path below it).
 */
export interface SettingsEntry {
  label: string
  short: string
  section: SettingsSection
  sub: string[]
}

/**
 * In Agent mode on a saved Agent, that Agent's page; otherwise (Chat mode, the temporary
 * Agent) the model in use. A model the list no longer has, or none chosen, leaves the
 * model list.
 */
export function settingsEntry(input: {
  mode: 'agent' | 'chat'
  /** The saved Agent in use, if any. */
  agent?: { id: string; name: string }
  model: string
  models: { id: string; name: string }[]
}): SettingsEntry {
  const { mode, agent, model, models } = input
  if (mode === 'agent' && agent)
    return {
      label: `编辑「${agent.name}」`,
      short: '管理 Agent',
      section: 'agents',
      sub: [agent.id],
    }
  const chosen = models.find((m) => m.id === model)
  if (chosen)
    return {
      label: `「${chosen.name}」的设置`,
      short: '管理模型',
      section: 'models',
      sub: [chosen.id],
    }
  return { label: '模型设置', short: '管理模型', section: 'models', sub: [] }
}
