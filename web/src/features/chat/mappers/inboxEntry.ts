import type { InboxEntry, SessionMessage, SessionMessageInputPart } from '@/shared/types'

const DATA_URL_RE = /^data:([^;,]+);base64,(.+)$/

export const isInboxEntry = (value: unknown): value is InboxEntry =>
  typeof value === 'object' &&
  value !== null &&
  !Array.isArray(value) &&
  typeof (value as Record<string, unknown>).seq === 'number' &&
  typeof (value as Record<string, unknown>).kind === 'string'

const fileToInputPart = (file: string): SessionMessageInputPart | undefined => {
  if (!file) return undefined
  const dataMatch = DATA_URL_RE.exec(file)
  if (dataMatch) {
    return {
      type: 'image_url',
      image: { mime_type: dataMatch[1], base64data: dataMatch[2] },
    }
  }
  if (file.startsWith('http://') || file.startsWith('https://') || file.startsWith('/')) {
    return { type: 'image_url', image: { url: file } }
  }
  const semi = file.indexOf(';')
  if (semi > 0) {
    const mime = file.slice(0, semi)
    const key = file.slice(semi + 1)
    if (key) {
      return { type: 'image_url', image: { mime_type: mime, extra: { s3_key: key } } }
    }
  }
  return undefined
}

const attachFilesToMessage = (
  message: SessionMessage | undefined,
  files: string[] | undefined
): SessionMessage | undefined => {
  if (!message || !files?.length || message.user_input_multi_content?.length) return message
  const imageParts = files
    .map(fileToInputPart)
    .filter((part): part is SessionMessageInputPart => !!part)
  if (!imageParts.length) return message
  const parts: SessionMessageInputPart[] = []
  if (message.content) parts.push({ type: 'text', text: message.content })
  parts.push(...imageParts)
  return { ...message, user_input_multi_content: parts }
}

/** Attaches native agui.InboxEntry `files` onto `entry.message` for rendering. */
export const normalizeInboxEntry = (entry: InboxEntry): InboxEntry => {
  const message = attachFilesToMessage(entry.message, entry.files)
  return {
    ...entry,
    ...(message ? { message } : {}),
  }
}
