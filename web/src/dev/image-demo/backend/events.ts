import type { FileStore, StoredImage } from './files'
import { imageRef, originKeyOf, type ReadSource } from './nodes'

// Run events in the server's AG-UI 1.0 profile 3 (run/sse profile.go), which the app
// asks for: what Mochy adds travels as mochy.-prefixed CUSTOM events and as metadata
// under mochy. keys; image_content and message_display name their message message_id.

export type RunEvent = Record<string, unknown>

export const custom = (name: string, value: unknown): RunEvent => ({
  type: 'CUSTOM',
  name: `mochy.${name}`,
  value,
})

/** An image as clients see it (runevent.ExitImage): signed now, kept without a URL when signing fails. */
export interface ExitImage {
  url?: string
  s3_key: string
  mime_type: string
  ref: string
  source_ref?: string
  origin_key: string
}

/** Image `idx` of node `nodeId` as it leaves the server; a Read copy names its `source`. */
export const exitImage = (
  files: FileStore,
  nodeId: string,
  idx: number,
  image: StoredImage,
  source?: ReadSource
): ExitImage => {
  const url = files.sign(image.key)
  return {
    ...(url ? { url } : {}),
    s3_key: image.key,
    mime_type: image.mime,
    ref: imageRef(nodeId, idx),
    ...(source ? { source_ref: source.ref } : {}),
    origin_key: source?.originKey ?? originKeyOf(image),
  }
}

export const imageContent = (messageId: string, image: ExitImage): RunEvent =>
  custom('image_content', { message_id: messageId, ...image })

/**
 * A tool result as one frame (result3): the text, then each image with a URL as an image
 * part; every image in order, unsigned ones included, under mochy.images, the one place a
 * client reads them from; the rest of the display under mochy.display.
 */
export const toolResult = (
  messageId: string,
  toolCallId: string,
  text: string,
  meta: { images?: ExitImage[]; display?: Record<string, unknown> } = {}
): RunEvent => {
  const images = meta.images ?? []
  const parts = images.flatMap((image) =>
    image.url
      ? [{ type: 'image', source: { type: 'url', value: image.url, mimeType: image.mime_type } }]
      : []
  )
  const metadata = {
    ...(meta.display ? { 'mochy.display': meta.display } : {}),
    ...(images.length ? { 'mochy.images': images } : {}),
  }
  return {
    type: 'TOOL_CALL_RESULT',
    messageId,
    toolCallId,
    role: 'tool',
    content: parts.length ? [...(text ? [{ type: 'text', text }] : []), ...parts] : text,
    ...(Object.keys(metadata).length ? { metadata } : {}),
  }
}
