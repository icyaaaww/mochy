import { computed, type ComputedRef } from 'vue'
import { resolveImageItems } from '@/features/chat/mappers/displayMetadata'
import {
  isPureImageModel,
  type MessageImageItem,
  type ModelCapabilityLike,
} from '@/shared/models/imageCapabilities'
import type { Message } from '@/features/chat/types'

export function useMessageImages(options: {
  message: ComputedRef<Message>
  isUser: ComputedRef<boolean>
  isStreaming: ComputedRef<boolean>
  isError: ComputedRef<boolean>
  getModelById: (id: string) => ModelCapabilityLike | undefined
}) {
  const isPureImageMessage = computed(
    () =>
      !options.isUser.value &&
      isPureImageModel(
        options.message.value.model ? options.getModelById(options.message.value.model) : undefined
      )
  )

  const showImageSkeletons = computed(
    () => isPureImageMessage.value && options.isStreaming.value && !options.isError.value
  )

  const assistantPreviewImages = computed<MessageImageItem[]>(() =>
    resolveImageItems(options.message.value.images, options.message.value.imageItems).map(
      (item, index) => ({
        ...item,
        alt: item.alt || `第 ${index + 1} 张生成图`,
      })
    )
  )

  const showAssistantImageGrid = computed(
    () =>
      !options.isUser.value &&
      (assistantPreviewImages.value.length > 0 ||
        showImageSkeletons.value ||
        !!options.message.value.imageGen?.oversized_count ||
        !!options.message.value.imageGen?.blocked_count)
  )

  return {
    isPureImageMessage,
    showImageSkeletons,
    assistantPreviewImages,
    showAssistantImageGrid,
  }
}
