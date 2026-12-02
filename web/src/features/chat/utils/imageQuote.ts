import type { ImageAttachment } from '@/features/chat/types'
import { formatAttachmentUri, parseAttachmentUri } from '@/shared/uri/resourceUri'

/** `ref` as the canonical attachment:/ reference, or undefined when it names no attachment. */
export const canonicalAttachmentRef = (ref: string | undefined): string | undefined => {
  const parsed = parseAttachmentUri(ref)
  return parsed && formatAttachmentUri(parsed)
}

/**
 * What makes an attachment an explicit quote of `ref`; nothing when `ref` is not an
 * attachment:/ reference (an upload, or a bad value).
 */
export function quoteOf(ref: string | undefined): Pick<ImageAttachment, 'quotedRef'> {
  const quotedRef = canonicalAttachmentRef(ref)
  return quotedRef ? { quotedRef } : {}
}

/**
 * Whether two attachments are the same stored image: a quote by what it quotes (the
 * server's copy also names its key, the composer's does not), an upload by its key.
 */
export const isSameAttachment = (
  a: Pick<ImageAttachment, 's3Key' | 'quotedRef'>,
  b: Pick<ImageAttachment, 's3Key' | 'quotedRef'>
): boolean => (a.quotedRef ? a.quotedRef === b.quotedRef : !!a.s3Key && a.s3Key === b.s3Key)

/** What an attachment shows: its link, else its inline bytes; '' when it has neither. */
export const attachmentSrc = (a: Pick<ImageAttachment, 'url' | 'data' | 'mimeType'>): string =>
  a.url || (a.data ? `data:${a.mimeType};base64,${a.data}` : '')
