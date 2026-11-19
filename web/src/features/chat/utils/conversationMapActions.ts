import type { ConversationMapNode } from './conversationMapLayout'

export type ConversationMapAction =
  | { type: 'fork'; nodeId: string; parentId: string | null; text: string }
  | { type: 'retry'; nodeId: string; parentId: string | null }

export function conversationMapAction(
  nodes: ConversationMapNode[],
  id: string
): ConversationMapAction | undefined {
  const node = nodes.find((item) => item.id === id)
  if (!node) return
  const context = {
    nodeId: id,
    parentId: node.parentSourceId === undefined ? node.parentId : node.parentSourceId,
  }
  if (node.message.role === 'user') return { ...context, type: 'fork', text: node.message.content }
  if (node.message.role === 'assistant') return { ...context, type: 'retry' }
}
