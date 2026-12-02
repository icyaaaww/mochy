import { computed, ref, type Ref } from 'vue'
import { uploadFileToS3 } from '@/shared/composables/useFileUpload'
import { normalizeApiError } from '@/shared/api/errors'
import { randomUUID } from '@/shared/utils/randomUUID'
import { MAX_IMAGE_COUNT } from '@/shared/models/imageCapabilities'
import { CHAT_IMAGE_REFUSAL, chatImageFile } from '@/features/chat/utils/chatImages'
import { attachmentSrc } from '@/features/chat/utils/imageQuote'
import type { ImageReferenceResult } from '@/features/chat/composables/useImageReference'
import type {
  ImageAttachment,
  ComposerImageAttachment as SelectedImage,
} from '@/features/chat/types'

export const formatImageSize = (size: number) => {
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`
  return `${(size / (1024 * 1024)).toFixed(1)} MB`
}

export const uploadLabel = (image: SelectedImage) => {
  if (!image.file) return '正在读取…'
  if (image.uploadProgress === 100) return '正在确认…'
  if (image.uploadProgress == null) return '正在上传…'
  return `上传 ${image.uploadProgress}%`
}

// A quote is sent by what it quotes, so it needs neither bytes nor a stored key.
const needsUpload = (image: ImageAttachment) => !image.quotedRef && !image.s3Key && !image.data

export const toSelectedImage = (image: ImageAttachment, id: string): SelectedImage => ({
  ...image,
  id,
  size: 0,
  previewUrl: attachmentSrc(image) || undefined,
  uploadError:
    needsUpload(image) && (!image.url || image.url.startsWith('blob:'))
      ? '原始图片不可用，请重新选择'
      : undefined,
})

/**
 * What a composer image sends or keeps as a draft: its content and quote, without local
 * upload state. url is the preview to keep, if any.
 */
export const toImageAttachment = (image: SelectedImage, url?: string): ImageAttachment => ({
  mimeType: image.mimeType,
  data: image.data,
  name: image.name,
  s3Key: image.s3Key,
  ...(url ? { url } : {}),
  ...(image.quotedRef ? { quotedRef: image.quotedRef } : {}),
})

export const revokePreviewUrl = (img: SelectedImage) => {
  if (img.file && img.previewUrl?.startsWith('blob:')) URL.revokeObjectURL(img.previewUrl)
}

export function useComposerAttachments(options: {
  maxImages: () => number | undefined
  selectedImages?: Ref<SelectedImage[]>
}) {
  const selectedImages = options.selectedImages ?? ref<SelectedImage[]>([])
  const selectionError = ref('')
  const uploads = new Map<string, AbortController>()
  let referenceSeq = 0

  const effectiveMaxImages = computed(() => {
    const raw = options.maxImages()
    if (raw === undefined) return MAX_IMAGE_COUNT
    return Math.max(0, Math.min(MAX_IMAGE_COUNT, Math.floor(raw)))
  })

  const imageLimitError = computed(() => {
    const count = selectedImages.value.length
    if (count === 0) return ''
    if (effectiveMaxImages.value === 0) {
      return '当前模型不支持图片输入，请移除图片或切换支持图片的模型'
    }
    if (count > effectiveMaxImages.value) {
      return `当前模型最多支持 ${effectiveMaxImages.value} 张参考图，请先移除多余图片`
    }
    return ''
  })

  const imageError = computed(
    () =>
      imageLimitError.value ||
      selectionError.value ||
      selectedImages.value.find((image) => image.uploadError)?.uploadError
  )

  const canUploadImages = () =>
    effectiveMaxImages.value > 0 && selectedImages.value.length < effectiveMaxImages.value

  const abortUploads = () => {
    for (const image of selectedImages.value) {
      if (!image.uploading) continue
      image.uploading = false
      image.uploadError = '上传已中断，请重试'
    }
    for (const controller of uploads.values()) controller.abort()
    uploads.clear()
  }

  const uploadImage = async (imageId: string) => {
    const image = selectedImages.value.find((item) => item.id === imageId)
    if (!image || (!image.file && !image.url) || image.uploading) return
    image.uploading = true
    image.uploadProgress = 0
    image.uploadError = undefined
    const controller = new AbortController()
    uploads.set(imageId, controller)
    try {
      // Legacy history can contain a URL without a durable key or inline bytes.
      // Read its original bytes before resending through the same upload path.
      if (!image.file) {
        if (!image.url) return
        const response = await fetch(image.url, { signal: controller.signal })
        if (!response.ok) throw new Error(`读取原图失败（HTTP ${response.status}）`)
        const blob = await response.blob()
        if (controller.signal.aborted) return
        image.file = new File([blob], image.name || 'image', { type: image.mimeType })
        image.size = image.file.size
        image.previewUrl = URL.createObjectURL(image.file)
      }
      const ext = image.file.name.split('.').pop() || 'bin'
      image.previewUrl ||= URL.createObjectURL(image.file)
      const { s3Key } = await uploadFileToS3(image.file, 'images/uploaded', `${imageId}.${ext}`, {
        signal: controller.signal,
        onProgress: (percent) => {
          if (!controller.signal.aborted) image.uploadProgress = percent
        },
      })
      if (!controller.signal.aborted) image.s3Key = s3Key
    } catch (error) {
      if (!controller.signal.aborted) {
        image.uploadError = `${image.name || '图片'}：${normalizeApiError(error, '上传失败').message}`
      }
    } finally {
      if (uploads.get(imageId) === controller) {
        image.uploading = false
        uploads.delete(imageId)
      }
    }
  }

  const uploadUrlImages = () => {
    for (const image of selectedImages.value) {
      if (image.url && needsUpload(image) && !image.uploadError) void uploadImage(image.id)
    }
  }

  const addImageFiles = async (files: File[]) => {
    if (files.length === 0) return
    selectionError.value = ''
    if (effectiveMaxImages.value === 0) {
      selectionError.value = '当前模型不支持上传图片'
      return
    }
    for (const original of files) {
      if (!canUploadImages()) {
        selectionError.value = `最多添加 ${effectiveMaxImages.value} 张图片`
        break
      }
      const file = chatImageFile(original)
      if (!file) {
        selectionError.value = `${original.name}：${CHAT_IMAGE_REFUSAL}`
        continue
      }
      const imageId = randomUUID()
      selectedImages.value.push({
        id: imageId,
        name: file.name,
        mimeType: file.type,
        data: '',
        size: file.size,
        file,
      })
      void uploadImage(imageId)
    }
  }

  const addReferenceImage = (attachment: ImageAttachment): ImageReferenceResult => {
    selectionError.value = ''
    if (effectiveMaxImages.value === 0) {
      const notice = '当前模型不支持参考图，请先切换到支持图生图的模型'
      selectionError.value = notice
      return { ok: false, notice }
    }
    if (selectedImages.value.length >= effectiveMaxImages.value) {
      const notice = `最多添加 ${effectiveMaxImages.value} 张图片`
      selectionError.value = notice
      return { ok: false, notice }
    }
    const next = toSelectedImage(attachment, `ref-${referenceSeq++}`)
    selectedImages.value.push(next)
    if (!next.s3Key) uploadUrlImages()
    return { ok: true }
  }

  // Moves an image one place earlier or later; the order is the order it is sent in.
  const moveImage = (id: string, delta: -1 | 1) => {
    const list = selectedImages.value
    const from = list.findIndex((item) => item.id === id)
    const to = from + delta
    if (from < 0 || to < 0 || to >= list.length) return
    const next = [...list]
    ;[next[from], next[to]] = [next[to]!, next[from]!]
    selectedImages.value = next
  }

  const removeImage = (id: string) => {
    uploads.get(id)?.abort()
    uploads.delete(id)
    const img = selectedImages.value.find((item) => item.id === id)
    if (img) revokePreviewUrl(img)
    selectedImages.value = selectedImages.value.filter((item) => item.id !== id)
    selectionError.value = ''
  }

  return {
    selectedImages,
    selectionError,
    effectiveMaxImages,
    imageLimitError,
    imageError,
    canUploadImages,
    abortUploads,
    uploadImage,
    uploadUrlImages,
    addImageFiles,
    addReferenceImage,
    moveImage,
    removeImage,
  }
}
