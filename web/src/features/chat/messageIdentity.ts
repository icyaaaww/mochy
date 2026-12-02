// Shared by live events and persisted-message projection. DB ids remain action
// metadata; a public message identity never changes when the message is saved.
export const messageUid = (extra?: Record<string, unknown>): string | undefined => {
  const value = extra?._message_uid
  return typeof value === 'string' && value.length > 0 ? value : undefined
}

export const toolMessageId = (messageId: string | undefined, toolCallId: string): string =>
  messageId ? `${messageId}:tc:${toolCallId}` : `tc-${toolCallId}`

export const hasMessageBody = (
  content?: string,
  images?: readonly string[],
  imageItems?: readonly unknown[]
): boolean => !!content?.trim() || !!images?.length || !!imageItems?.length
