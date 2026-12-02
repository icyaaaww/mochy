import { computed, inject, provide, type ComputedRef, type InjectionKey } from 'vue'
import type { ImageAttachment, Message } from '@/features/chat/types'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import { attachmentSrc } from '@/features/chat/utils/imageQuote'

/** The branch's images that can show now, by their attachment:/ reference. */
export type BranchAttachments = ReadonlyMap<string, MessageImageItem>

export const BRANCH_ATTACHMENTS_KEY: InjectionKey<ComputedRef<BranchAttachments>> =
  Symbol('branch-attachments')

const attachmentItem = (attachment: ImageAttachment): MessageImageItem => ({
  src: attachmentSrc(attachment),
  mimeType: attachment.mimeType,
  ...(attachment.s3Key ? { s3Key: attachment.s3Key } : {}),
  ...(attachment.ref ? { ref: attachment.ref } : {}),
})

/**
 * Every image the messages hold under a server reference and with something to show:
 * users' attachments, replies' images and tool results' images, in branch order. A
 * reference names one stored image, so the latest copy (the freshest link) wins.
 */
export function collectBranchAttachments(messages: readonly Message[]): BranchAttachments {
  const byRef = new Map<string, MessageImageItem>()
  const add = (item: MessageImageItem) => {
    if (item.ref && item.src) byRef.set(item.ref, item)
  }
  for (const message of messages) {
    for (const attachment of message.attachments ?? []) add(attachmentItem(attachment))
    for (const item of message.imageItems ?? []) add(item)
    for (const call of message.tool_calls ?? []) for (const item of call.imageItems ?? []) add(item)
  }
  return byRef
}

/** Indexes the branch's images for the message views under this component. */
export function provideBranchAttachments(
  messages: () => readonly Message[]
): ComputedRef<BranchAttachments> {
  const byRef = computed(() => collectBranchAttachments(messages()))
  provide(BRANCH_ATTACHMENTS_KEY, byRef)
  return byRef
}

/** The branch's images by reference; empty where no conversation provides them. */
export function injectBranchAttachments(): ComputedRef<BranchAttachments> {
  return inject(BRANCH_ATTACHMENTS_KEY, () => computed(() => new Map()), true)
}
