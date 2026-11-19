import type { AvatarItem, Message } from '@/features/chat/types'
import type { Responder } from '@/shared/types'

// Who wrote each visible reply, oldest first: the same facts the server sends
// for an entry it lists (BranchActivity.responders, where an agent counts once
// whatever model it ran, else the model; responderAvatars applies the same).
export const messageResponders = (messages: Message[]): Responder[] =>
  messages
    .filter((m) => m.role === 'assistant' && !m.hidden && (m.model || m.mode === 'agent'))
    .map((m) => ({ mode: m.mode, model: m.model, agent_id: m.agent }))

/** The avatars of a conversation: its latest distinct responders, an agent over its model. */
export function responderAvatars(responders: Responder[], limit = 4): AvatarItem[] {
  const seen = new Set<string>()
  const result: AvatarItem[] = []
  for (let i = responders.length - 1; i >= 0 && result.length < limit; i--) {
    const { mode, model, agent_id } = responders[i]!
    if (mode === 'agent') {
      const id = agent_id || `mode:agent:${model ?? ''}`
      if (seen.has(`agent:${id}`)) continue
      seen.add(`agent:${id}`)
      result.push({ type: 'agent', id, modelId: model })
    } else if (model && !seen.has(`model:${model}`)) {
      seen.add(`model:${model}`)
      result.push({ type: 'model', id: model })
    }
  }
  return result.reverse()
}

export const extractConversationAvatars = (msgs: Message[]): AvatarItem[] =>
  responderAvatars(messageResponders(msgs))
