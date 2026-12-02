import { parseImageGenMeta, parseImageItem, parseToolImageItems } from '../mappers/displayMetadata'
import type { Message, ToolCallState } from '@/features/chat/types'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import type { AguiEventOf } from '@/shared/types'
import { toolResultImages } from '@/shared/api/sse/mochyProfile'

export function applyImageContentEvent(msg: Message, rawValue: unknown): boolean {
  const item = parseImageItem(rawValue)
  if (!item) return false
  if (!msg.images) msg.images = []
  if (!msg.imageItems) msg.imageItems = msg.images.map((src) => ({ src }))
  const existingIdx = item.ref
    ? msg.imageItems.findIndex((existing) => existing.ref === item.ref)
    : -1
  if (existingIdx >= 0) {
    msg.imageItems[existingIdx] = item
    msg.images = msg.imageItems.map((entry) => entry.src).filter(Boolean)
    return false
  }
  msg.imageItems.push(item)
  if (item.src) msg.images.push(item.src)
  return true
}

export function clearMessageImageFields(msg: Message): void {
  msg.imageGen = undefined
  msg.imageItems = undefined
}

export function applyMessageDisplayEvent(
  list: Message[] | undefined,
  activeMsg: Message | null,
  rawValue: unknown
): boolean {
  if (!rawValue || typeof rawValue !== 'object' || Array.isArray(rawValue)) return false
  const payload = rawValue as { messageId?: unknown; message_id?: unknown; image_gen?: unknown }
  const imageGen = parseImageGenMeta(payload.image_gen)
  if (!imageGen) return false
  const id =
    typeof payload.messageId === 'string' && payload.messageId
      ? payload.messageId
      : typeof payload.message_id === 'string' && payload.message_id
        ? payload.message_id
        : undefined
  const target =
    (id ? list?.find((m) => m.id === id || m.sourceMessageId === id) : undefined) ?? activeMsg
  if (!target) return false
  target.imageGen = imageGen
  return true
}

// A tool result's images on its call. They replace rather than add, so a result read again
// shows them once; an item whose URL failed to sign keeps its place without a src.
export function applyToolImages(tc: ToolCallState, items: MessageImageItem[]): void {
  if (items.length === 0) return
  const srcs = items.map((item) => item.src).filter(Boolean)
  if (srcs.length > 0) tc.images = srcs
  tc.imageItems = items
}

// A result's images are the items in its mochy.images, in order, an unsigned one
// included; its content's image parts carry only the signed URLs.
export const resultImageItems = (event: AguiEventOf<'TOOL_CALL_RESULT'>): MessageImageItem[] =>
  parseToolImageItems(toolResultImages(event))
