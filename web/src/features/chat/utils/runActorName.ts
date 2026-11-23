import type { Message } from '@/features/chat/types'
import { findModelByRef } from '@/shared/lib/modelRef'

export function modelActivityName(name: string): string {
  const fullName = name.trim()
  if (!fullName) return 'AI'
  // Includes ordinary/Unicode whitespace, hyphens, dashes and the common underscore separator.
  const firstWord = fullName.split(/[\s_\-‐‑‒–—﹘﹣－]/u)[0] ?? ''
  return /[\p{L}\p{N}]/u.test(firstWord) ? firstWord : fullName
}

export function runActorName(
  actor: Pick<Message, 'mode' | 'agent' | 'agent_name' | 'model'>,
  agents: { id: string; name: string }[],
  models: { id: string; catalogId?: string; name: string }[]
): string {
  if (actor.mode === 'agent' || (!actor.mode && actor.agent)) {
    return (
      actor.agent_name?.trim() ||
      agents.find((agent) => agent.id === actor.agent)?.name.trim() ||
      'Agent'
    )
  }
  const matched = findModelByRef(models, actor.model)
  return modelActivityName(matched?.name ?? '')
}
