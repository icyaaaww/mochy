import type { Message } from '../types'
import type { ModelResolver } from '@/shared/lib/modelRef'
import { conversationLabels } from './conversationLabels'
import {
  type DisplayMessage,
  groupFriendlyToolCallMessages,
  groupToolCallMessages,
} from '../groupToolCallMessages'

/**
 * A display bubble may not span a fork: both children must remain addressable.
 * Nor may it span the edge of superseded output, which folds away on its own.
 * Speakers compare through resolveModel, as the labels drawn over these bubbles do.
 */
export function conversationDisplayMessages(
  messages: Message[],
  mergeTools: boolean,
  superseded?: ReadonlySet<Message>,
  resolveModel?: ModelResolver
): DisplayMessage[] {
  const group = mergeTools ? groupToolCallMessages : groupFriendlyToolCallMessages
  const result: DisplayMessage[] = []
  const labels = conversationLabels(messages, superseded, resolveModel)
  let start = 0
  messages.forEach((message, index) => {
    const previous = messages[index - 1]
    const supersededEdge =
      !!superseded && !!previous && superseded.has(previous) !== superseded.has(message)
    // The compaction divider sits above its message, so no group may absorb it.
    if (
      labels[index]!.showTime ||
      (message.role === 'assistant' && !labels[index]!.hideLabel) ||
      message.startsBranch ||
      message.compactedAbove ||
      (message.branch?.total ?? 1) > 1 ||
      supersededEdge
    ) {
      result.push(...group(messages.slice(start, index)))
      start = index
    }
  })
  result.push(...group(messages.slice(start)))
  return result
}
