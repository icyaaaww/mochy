import { computed, onScopeDispose, ref, type Ref } from 'vue'
import {
  getImageCapabilities,
  hasImageParamOptions,
  imageInputLimit,
  isPureImageModel,
  outputsImage,
  type ModelCapabilityLike,
} from '@/shared/models/imageCapabilities'
import type { ComposerLimits } from '@/features/chat/types'

export interface TransientNotice {
  message: string
  kind: 'error' | 'success'
}

export function useAgentComposerImage<
  M extends { id: string; name: string } & ModelCapabilityLike,
>(options: { models: Readonly<Ref<M[]>>; activeModelId: () => string }) {
  const attachmentCount = ref(0)
  const transientNotice = ref<TransientNotice | null>(null)
  let noticeTimer: ReturnType<typeof setTimeout> | undefined

  const showNotice = (
    message: string,
    kind: 'error' | 'success' = 'success',
    durationMs = 2000
  ) => {
    clearTimeout(noticeTimer)
    transientNotice.value = { message, kind }
    noticeTimer = setTimeout(() => {
      transientNotice.value = null
    }, durationMs)
  }

  onScopeDispose(() => clearTimeout(noticeTimer))

  const activeModel = computed(() =>
    options.models.value.find((m) => m.id === options.activeModelId())
  )
  const pureImage = computed(() => isPureImageModel(activeModel.value))
  const imageCapabilities = computed(() => getImageCapabilities(activeModel.value))
  const showImageParams = computed(
    () => outputsImage(activeModel.value) && hasImageParamOptions(imageCapabilities.value)
  )
  const showThinking = computed(() => !pureImage.value)
  const maxImages = computed(() => imageInputLimit(activeModel.value))
  const limits = computed<ComposerLimits>(() => ({
    requireText: pureImage.value,
    maxImages: maxImages.value,
  }))
  const imageModels = computed(() => options.models.value.filter((m) => outputsImage(m)))

  const placeholder = computed(() => {
    if (!pureImage.value) return undefined
    if (maxImages.value === 0) return '描述想画的画面（仅文生图，仅发本条）'
    if (attachmentCount.value > 0) return '描述如何修改或参考这些图片…'
    return '描述想画的画面（仅发本条，不读上文）'
  })

  return {
    attachmentCount,
    transientNotice,
    showNotice,
    activeModel,
    pureImage,
    imageCapabilities,
    showImageParams,
    showThinking,
    maxImages,
    limits,
    imageModels,
    placeholder,
  }
}
