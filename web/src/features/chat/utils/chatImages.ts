// The image types a chat message may carry: the server's rule
// (internal/files/domain imageExt), and the one list the composer admits by.
// internal/files/domain/testdata/chat-image-types.json holds it for both
// sides' tests.
export const CHAT_IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'] as const

export type ChatImageType = (typeof CHAT_IMAGE_TYPES)[number]

export const CHAT_IMAGE_REFUSAL = '只支持 PNG、JPEG、WebP、GIF 图片'

const BY_EXTENSION = new Map<string, ChatImageType>([
  ['png', 'image/png'],
  ['jpg', 'image/jpeg'],
  ['jpeg', 'image/jpeg'],
  ['webp', 'image/webp'],
  ['gif', 'image/gif'],
])

// Common image extensions a message may not carry, recognised when a pasted file has no MIME type
// so the composer gives the image format notice while leaving untyped non-images to the textarea.
const OTHER_IMAGE_EXTENSIONS = new Set([
  'heic',
  'heif',
  'bmp',
  'avif',
  'tif',
  'tiff',
  'svg',
  'ico',
  'jfif',
  'jxl',
])

const fileExtension = (name: string): string => {
  const dot = name.lastIndexOf('.')
  return dot > 0 ? name.slice(dot + 1).toLowerCase() : ''
}

/** The chat image type of a media type as the server reads it (parameters cut, trimmed, lower-cased). */
export const chatImageMime = (mime: string | undefined): ChatImageType | undefined => {
  const bare = (mime ?? '').split(';')[0]?.trim().toLowerCase() ?? ''
  return (CHAT_IMAGE_TYPES as readonly string[]).includes(bare)
    ? (bare as ChatImageType)
    : undefined
}

/**
 * The chat image type of a file, or undefined when a message may not carry it. A file
 * with a type is judged by that type alone; one with none, by its name's extension.
 */
export const chatImageType = (file: { type: string; name: string }): ChatImageType | undefined => {
  if (file.type.trim()) return chatImageMime(file.type)
  return BY_EXTENSION.get(fileExtension(file.name))
}

/** The file as a chat image, typed by its chat image type; undefined when a message may not carry it. */
export const chatImageFile = (file: File): File | undefined => {
  const type = chatImageType(file)
  if (!type) return undefined
  return file.type === type
    ? file
    : new File([file], file.name, { type, lastModified: file.lastModified })
}

/** Whether a pasted file is meant as an image: typed image/*, or untyped with an image extension. */
export const pastedAsImage = (file: File) => {
  const type = file.type.trim().toLowerCase()
  if (type) return type.startsWith('image/')
  const ext = fileExtension(file.name)
  return BY_EXTENSION.has(ext) || OTHER_IMAGE_EXTENSIONS.has(ext)
}

/**
 * Images (an edit's or a restore's) split into those a message may carry and the notice
 * for the last it may not, as choosing one would show; the notice is empty when none.
 */
export const admitChatImages = <T extends { mimeType: string; name?: string }>(
  images: T[]
): [T[], string] => {
  let refusal = ''
  const kept = images.filter((image) => {
    if (chatImageMime(image.mimeType)) return true
    refusal = `${image.name || '图片'}：${CHAT_IMAGE_REFUSAL}`
    return false
  })
  return [kept, refusal]
}
