import { fetchPendingQuestions } from '@/features/chat/api/chatApi'
import { applyAskUserState, parseAskUserEvent } from '@/features/chat/mappers/displayMetadata'
import type { Message } from '@/features/chat/types'
import { isEphemeralConversationId } from '@/shared/utils/conversationId'

/**
 * Questions still waiting on the user live only in the server's registry, so a
 * reopened conversation asks for them instead of trusting what it last showed
 * (a closed stream marks open cards cancelled).
 */
export async function restorePendingQuestionsFor(
  conversationId: string,
  getMessages: (id: string) => Message[] | undefined,
  isStale: () => boolean
): Promise<void> {
  if (isEphemeralConversationId(conversationId)) return
  const toolCalls = () => (getMessages(conversationId) ?? []).flatMap((m) => m.tool_calls ?? [])
  // A card the stream updated while the request was in flight is newer; keep it.
  const before = new Map(toolCalls().map((tc) => [tc.id, tc.meta?.askUser]))
  let payloads: unknown[]
  try {
    payloads = await fetchPendingQuestions(conversationId)
  } catch (error) {
    console.warn(`Failed to restore questions for ${conversationId}:`, error)
    return
  }
  if (isStale()) return
  const byId = new Map(toolCalls().map((tc) => [tc.id, tc]))
  for (const payload of payloads) {
    const parsed = parseAskUserEvent(payload)
    const tc = parsed && byId.get(parsed.toolCallId)
    if (!tc || tc.meta?.askUser !== before.get(tc.id)) continue
    applyAskUserState(tc, parsed.meta)
  }
}
