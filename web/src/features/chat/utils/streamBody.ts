import type { Message } from '../types'

// History places the body before its round's tools. Move the prelude and its
// original time together; the tool keeps its own start after giving it back.
export function restoreBodyThinking(list: Message[], body: Message, messageId: string) {
  const firstTool = list.find(
    (m) => m !== body && m.sourceMessageId === messageId && m.tool_calls?.length
  )
  if (!firstTool) return
  if (firstTool.reasoning_content) {
    body.timestamp = firstTool.timestamp
    body.contentEnd = firstTool.contentEnd
    body.previousContentAt = firstTool.previousContentAt
    const call = firstTool.tool_calls?.[0]
    firstTool.timestamp = call?.contentAt ?? firstTool.timestamp
    firstTool.contentEnd = firstTool.timestamp
    firstTool.previousContentAt = call?.previousContentAt
    body.reasoning_content = firstTool.reasoning_content
    body.reasoningStatus = firstTool.reasoningStatus
    body.reasoningMs = firstTool.reasoningMs
    firstTool.reasoning_content = undefined
    firstTool.reasoningStatus = undefined
    firstTool.reasoningMs = undefined
  }
  list.splice(list.indexOf(body), 1)
  list.splice(list.indexOf(firstTool), 0, body)
}
