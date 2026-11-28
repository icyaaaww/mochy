<script setup lang="ts">
import { ref, computed, nextTick, watch, onBeforeUnmount } from 'vue'
import { Check, ImagePlus, Play, Send, Square, X } from '@/shared/icons'
import { cn } from '@/shared/lib/utils'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { useDraftStore } from '@/features/chat/stores/draftStore'
import { useEventListener } from '@/shared/composables/useEventListener'
import { uploadFileToS3 } from '@/shared/composables/useFileUpload'
import { holdVisualViewport } from '@/shared/composables/useVisualViewport'
import { normalizeApiError } from '@/shared/api/errors'
import { randomUUID } from '@/shared/utils/randomUUID'
import ChatNotice from './ChatNotice.vue'
import { useFlowEnterMotion } from './useFlowEnterMotion'
import { springDriver, writeLengths, type SpringDriver } from '@/shared/motion/springAnimate'
import type {
  ImageAttachment,
  ComposerImageAttachment as SelectedImage,
} from '@/features/chat/types'

const MAX_IMAGE_COUNT = 4
const IMAGE_MIME_TYPES: Record<string, string> = {
  jpg: 'image/jpeg',
  jpeg: 'image/jpeg',
  png: 'image/png',
  webp: 'image/webp',
  gif: 'image/gif',
  heic: 'image/heic',
  heif: 'image/heif',
  bmp: 'image/bmp',
}

const props = defineProps<{
  integrated?: boolean
  resizeImmediately?: boolean
  isStreaming?: boolean
  // A run shows as in progress, streamed here or not: Stop and double Esc reach it.
  canStop?: boolean
  sendDisabled?: boolean
  showUploadButton?: boolean
  enableDropZone?: boolean
  composerKey?: string | null
  editing?: boolean
  // The branch ended short and nothing runs: an empty composer offers to continue it.
  canContinue?: boolean
}>()

const emit = defineEmits<{
  (e: 'send', payload: { text: string; attachments?: ImageAttachment[] }): void
  (e: 'stop'): void
  (e: 'continue'): void
  (e: 'cancel'): void
  /** Whether the composer holds something to send. */
  (e: 'draft', hasDraft: boolean): void
}>()

const input = ref('')
// Rows above and below the text open and close on the layout spring, like a turn.
const flow = useFlowEnterMotion({ clip: true })
const textareaRef = ref<HTMLTextAreaElement | null>(null)
// iOS pans even a fixed app while revealing a natively focused input, before
// visualViewport reports the new geometry. Focus within the original tap with
// preventScroll and suppress WebKit's first-focus reveal snapshot.
const isIOS =
  /iPad|iPhone|iPod/.test(navigator.userAgent) ||
  (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)
let restoreFocusVisibility: (() => void) | undefined
let focusVisibilityTimer: ReturnType<typeof setTimeout> | undefined
const restoreVisibility = () => {
  clearTimeout(focusVisibilityTimer)
  restoreFocusVisibility?.()
  restoreFocusVisibility = undefined
}
onBeforeUnmount(restoreVisibility)
let focusTap: { x: number; y: number; time: number } | null = null
const cancelFocusTap = () => {
  focusTap = null
}
const handleTouchStart = (event: TouchEvent) => {
  cancelFocusTap()
  const touch = event.touches[0]
  if (
    !isIOS ||
    event.touches.length !== 1 ||
    !touch ||
    document.activeElement === textareaRef.value
  )
    return
  focusTap = { x: touch.clientX, y: touch.clientY, time: event.timeStamp }
}
const handleTouchMove = (event: TouchEvent) => {
  const touch = event.touches[0]
  if (
    focusTap &&
    (!touch ||
      event.touches.length !== 1 ||
      Math.hypot(touch.clientX - focusTap.x, touch.clientY - focusTap.y) > 10)
  )
    cancelFocusTap()
}
const handleTouchEnd = (event: TouchEvent) => {
  const tap = focusTap
  cancelFocusTap()
  const textarea = textareaRef.value
  // Leave scrolling, long presses, and editing an already focused field native.
  if (
    !tap ||
    !textarea ||
    !event.cancelable ||
    event.touches.length !== 0 ||
    event.timeStamp - tap.time > 500 ||
    document.activeElement === textarea
  )
    return
  event.preventDefault()
  // WebKit can ignore preventScroll while opening the keyboard for the first
  // time. A transparent input is excluded from its automatic reveal snapshot.
  // Keep focus synchronous in the touch gesture so the keyboard still opens.
  restoreVisibility()
  const opacity = textarea.style.opacity
  textarea.style.opacity = '0'
  restoreFocusVisibility = () => {
    textarea.style.opacity = opacity
  }
  textarea.focus({ preventScroll: true })
  focusVisibilityTimer = setTimeout(restoreVisibility, 0)
}

const imageInputRef = ref<HTMLInputElement | null>(null)
const selectedImages = ref<SelectedImage[]>([])
const selectionError = ref('')
const uploads = new Map<string, AbortController>()
const imageError = computed(
  () => selectionError.value || selectedImages.value.find((image) => image.uploadError)?.uploadError
)
const isDragOver = ref(false)
// 输入法组合态:由 compositionstart/end 维护,作为 keyCode 229 / isComposing 之外的兜底
const isComposing = ref(false)

// Draft persistence
const chatStore = useChatStore()
const drafts = useDraftStore()
const pendingRestoredImages = computed(
  () =>
    (props.composerKey ? chatStore.composerRestores[props.composerKey] : undefined)?.reduce(
      (count, item) => count + (item.attachments?.length ?? 0),
      0
    ) ?? 0
)

const saveDraft = (key?: string | null) => {
  const id = key ?? props.composerKey
  if (!id) return
  chatStore.setDraft(id, input.value)
  if (selectedImages.value.length) chatStore.composerImageDrafts.set(id, selectedImages.value)
  else chatStore.composerImageDrafts.delete(id)
  if (chatStore.inboxComposerDrafts[id]) {
    chatStore.saveInboxComposerDraft(
      id,
      input.value,
      selectedImages.value.map(({ mimeType, data, name, s3Key, previewUrl }) => ({
        mimeType,
        data,
        name,
        s3Key,
        url: previewUrl,
      }))
    )
  }
}

onBeforeUnmount(() => saveDraft())

const isValid = computed(() => input.value.trim().length > 0 || selectedImages.value.length > 0)
const canSend = computed(
  () =>
    isValid.value &&
    !props.sendDisabled &&
    !selectedImages.value.some((image) => image.uploading || image.uploadError)
)

// The height follows each new line on the layout spring, bending (not restarting)
// when the next line arrives while it moves.
const reduceMotion = window.matchMedia?.('(prefers-reduced-motion: reduce)')
let heightDriver: SpringDriver | undefined
onBeforeUnmount(() => heightDriver?.stop())

// What the last full measurement saw: the text and its natural content height
// (scrollHeight at height auto).
let measuredText: string | undefined
let measuredScrollHeight = -1

/** Whether `next` is `prev` with text inserted just before the caret. */
function insertedAtCaret(prev: string, next: string, caret: number) {
  const added = next.length - prev.length
  const at = caret - added
  return (
    added >= 0 &&
    at >= 0 &&
    next.slice(0, at) === prev.slice(0, at) &&
    next.slice(caret) === prev.slice(at)
  )
}
const adjustHeight = () => {
  const textarea = textareaRef.value
  if (!textarea) return

  // Typing only inserts, and an insertion never takes lines away. At any height,
  // including one the spring is passing through, scrollHeight is the larger of the
  // content and the box, so it still equals the last natural height only when the
  // content kept that height: the spring's target is already right and it keeps
  // running untouched. One read instead of laying out at height auto. Anything else
  // (deleting, replacing a selection) measures again.
  const text = textarea.value
  const inserted =
    measuredText !== undefined && insertedAtCaret(measuredText, text, textarea.selectionEnd)
  if (inserted && !props.resizeImmediately && textarea.scrollHeight === measuredScrollHeight) {
    measuredText = text
    return
  }

  const moving = heightDriver?.running ? heightDriver.state().at.height : undefined
  const currentHeight = moving ?? textarea.getBoundingClientRect().height
  // Measure natural content height without painting the temporary auto height.
  textarea.style.height = 'auto'
  const borderHeight = textarea.offsetHeight - textarea.clientHeight
  measuredText = text
  measuredScrollHeight = textarea.scrollHeight
  const targetHeight = Math.min(measuredScrollHeight + borderHeight, 160)
  // Map transitions capture destination geometry while this composer is hidden.
  // Settle restored/prefilled drafts before that capture instead of running a
  // second height animation underneath the bubble morph and dock slide.
  if (props.resizeImmediately || reduceMotion?.matches) {
    heightDriver?.stop()
    textarea.style.height = `${targetHeight}px`
    return
  }
  textarea.style.height = `${currentHeight}px`
  heightDriver ??= springDriver(writeLengths(textarea), {
    motion: 'layout',
    from: { height: currentHeight },
  })
  heightDriver.to({ height: targetHeight }, { height: currentHeight })
}

const handleInput = () => {
  adjustHeight()
}

const formatImageSize = (size: number) => {
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`
  return `${(size / (1024 * 1024)).toFixed(1)} MB`
}

const canUploadImages = () => selectedImages.value.length < MAX_IMAGE_COUNT

// The picker always settles with change or cancel; the composer stays under its menu until then.
let releaseViewport: (() => void) | undefined
const settleImagePicker = () => {
  releaseViewport?.()
  releaseViewport = undefined
}

const openImagePicker = () => {
  if (!canUploadImages() || !imageInputRef.value) return
  releaseViewport = holdVisualViewport()
  imageInputRef.value.click()
}

const abortUploads = () => {
  for (const image of selectedImages.value) {
    if (!image.uploading) continue
    image.uploading = false
    image.uploadError = '上传已中断，请重试'
  }
  for (const controller of uploads.values()) controller.abort()
  uploads.clear()
}

onBeforeUnmount(() => {
  abortUploads()
  if (props.editing) selectedImages.value.forEach(revokePreviewUrl)
  settleImagePicker()
})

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
      const response = await fetch(image.url!, { signal: controller.signal })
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

const uploadLabel = (image: SelectedImage) => {
  if (!image.file) return '正在读取…'
  if (image.uploadProgress === 100) return '正在确认…'
  if (image.uploadProgress == null) return '正在上传…'
  return `上传 ${image.uploadProgress}%`
}

const addImageFiles = async (files: File[]) => {
  if (files.length === 0) return
  selectionError.value = ''
  for (const original of files) {
    if (!canUploadImages()) {
      selectionError.value = `最多添加 ${MAX_IMAGE_COUNT} 张图片`
      break
    }
    const ext = original.name.split('.').pop()?.toLowerCase() || ''
    const mimeType = original.type || IMAGE_MIME_TYPES[ext]
    if (!mimeType?.startsWith('image/')) {
      selectionError.value = `${original.name}：无法识别为图片`
      continue
    }
    const file = original.type
      ? original
      : new File([original], original.name, { type: mimeType, lastModified: original.lastModified })
    const imageId = randomUUID()
    selectedImages.value.push({
      id: imageId,
      name: file.name,
      mimeType,
      data: '',
      size: file.size,
      file,
    })
    void uploadImage(imageId)
  }
}

const handleImageSelect = async (event: Event) => {
  settleImagePicker()
  const inputEl = event.target as HTMLInputElement
  const files = Array.from(inputEl.files || [])
  await addImageFiles(files)

  inputEl.value = ''
}

const handlePaste = (event: ClipboardEvent) => {
  const files = Array.from(event.clipboardData?.files || []).filter((file) =>
    file.type.startsWith('image/')
  )
  if (files.length === 0) return
  // Let the textarea paste accompanying text at the current selection as usual.
  if (!event.clipboardData?.getData('text/plain')) event.preventDefault()
  void addImageFiles(files)
}

const handleDragOver = (event: DragEvent) => {
  if (props.enableDropZone === false) return
  if (!event.dataTransfer?.types.includes('Files')) return
  event.preventDefault()
  if (!canUploadImages()) {
    isDragOver.value = false
    return
  }
  isDragOver.value = true
}

const handleDragLeave = (event: DragEvent) => {
  if (props.enableDropZone === false) return
  if (!event.currentTarget) return
  const currentTarget = event.currentTarget as HTMLElement
  const relatedTarget = event.relatedTarget as Node | null
  if (!relatedTarget || !currentTarget.contains(relatedTarget)) {
    isDragOver.value = false
  }
}

const handleDrop = async (event: DragEvent) => {
  if (props.enableDropZone === false) return
  if (!event.dataTransfer?.types.includes('Files')) return
  event.preventDefault()
  isDragOver.value = false
  const files = Array.from(event.dataTransfer?.files || [])
  await addImageFiles(files)
}

const revokePreviewUrl = (img: SelectedImage) => {
  if (img.file && img.previewUrl?.startsWith('blob:')) URL.revokeObjectURL(img.previewUrl)
}

const removeImage = (id: string) => {
  uploads.get(id)?.abort()
  uploads.delete(id)
  const img = selectedImages.value.find((item) => item.id === id)
  if (img) revokePreviewUrl(img)
  selectedImages.value = selectedImages.value.filter((item) => item.id !== id)
  selectionError.value = ''
}

const handleSend = () => {
  if (!canSend.value) return
  emit('send', {
    text: input.value,
    attachments: selectedImages.value.map(({ mimeType, data, name, s3Key, previewUrl }) => ({
      mimeType,
      data,
      name,
      s3Key,
      // Keep previewUrl as display URL for s3_key images (no base64 data).
      // Session reload will use backend-provided presigned URL instead.
      ...(s3Key && previewUrl ? { url: previewUrl } : {}),
    })),
  })
  input.value = ''
  selectionError.value = ''
  // Only revoke ObjectURLs for images NOT sent with s3Key (those need previewUrl for display)
  selectedImages.value.forEach((img) => {
    if (!img.s3Key) revokePreviewUrl(img)
  })
  selectedImages.value = []
  if (props.composerKey) {
    chatStore.clearDraft(props.composerKey)
    chatStore.composerImageDrafts.delete(props.composerKey)
    chatStore.clearInboxComposerDraft(props.composerKey)
  }
  restoreQueuedInput()
  nextTick(() => {
    adjustHeight()
  })
}

let lastEscapeAt: number | null = null

watch([() => props.canStop, () => props.composerKey], () => {
  lastEscapeAt = null
})

const handleStop = () => {
  lastEscapeAt = null
  emit('stop')
}

const handleCompositionStart = () => {
  isComposing.value = true
}

const handleCompositionEnd = () => {
  isComposing.value = false
}

const handleKeydown = (e: KeyboardEvent) => {
  if (props.editing && e.key === 'Escape' && !e.isComposing && !isComposing.value) {
    e.preventDefault()
    emit('cancel')
    return
  }
  if (props.editing && !e.metaKey && !e.ctrlKey) return
  if (e.key !== 'Enter' || e.shiftKey) return

  // 输入法组合态的回车只用于确认候选词,不发送。
  // 走到这里 e.key 必为 'Enter'(key==='Process' 的确认态已被开头的 early-return 挡掉),
  // 故 Enter 分支内的兜底只能靠 keyCode 229(legacy)与手动维护的组合标志。
  if (e.isComposing || e.keyCode === 229 || isComposing.value) return

  e.preventDefault()
  handleSend()
}

const handleStopKeydown = (e: KeyboardEvent) => {
  if (
    !props.canStop ||
    e.key !== 'Escape' ||
    e.defaultPrevented ||
    e.isComposing ||
    e.keyCode === 229 ||
    isComposing.value ||
    e.ctrlKey ||
    e.altKey ||
    e.metaKey ||
    e.shiftKey
  ) {
    lastEscapeAt = null
    return
  }
  if (e.repeat) return
  const now = performance.now()
  if (lastEscapeAt !== null && now - lastEscapeAt <= 500) {
    e.preventDefault()
    handleStop()
  } else {
    lastEscapeAt = now
  }
}

useEventListener(window, 'keydown', handleStopKeydown)

const toSelectedImage = (image: ImageAttachment, id: string): SelectedImage => ({
  ...image,
  id,
  size: 0,
  previewUrl: image.url || (image.data ? `data:${image.mimeType};base64,${image.data}` : undefined),
  uploadError:
    !image.s3Key && !image.data && (!image.url || image.url.startsWith('blob:'))
      ? '原始图片不可用，请重新选择'
      : undefined,
})

const uploadUrlImages = () => {
  for (const image of selectedImages.value) {
    if (image.url && !image.s3Key && !image.data && !image.uploadError) void uploadImage(image.id)
  }
}

function setText(text: string, attachments?: ImageAttachment[]) {
  if (attachments) {
    abortUploads()
    selectionError.value = ''
    selectedImages.value.forEach(revokePreviewUrl)
    selectedImages.value = attachments.map((image, i) => toSelectedImage(image, `fork-${i}`))
    uploadUrlImages()
  }
  input.value = text
  saveDraft()
  void nextTick(adjustHeight)
}

// Withdrawn or unsent turns come back ahead of whatever is typed now.
let restoredImageSeq = 0
function restoreQueuedInput() {
  if (!props.composerKey) return
  const room = Math.max(MAX_IMAGE_COUNT - selectedImages.value.length, 0)
  const restores = chatStore.takeComposerRestores(props.composerKey, room)
  if (!restores.length) return
  const texts = restores.map((item) => item.text.trim()).filter(Boolean)
  if (input.value.trim()) texts.push(input.value)
  input.value = texts.join('\n')
  const images = restores.flatMap((item) => item.attachments ?? [])
  selectedImages.value.push(
    ...images.map((image) => toSelectedImage(image, `restored-${restoredImageSeq++}`))
  )
  uploadUrlImages()
  saveDraft()
  void nextTick(adjustHeight)
}

watch(
  () => props.composerKey,
  (newId, oldId) => {
    // A draft becoming the branch its first message opened is the same composer going on:
    // what it holds, uploads in flight included, is kept under the branch's key alone.
    if (oldId && newId && drafts.adopted[oldId] === newId) return saveDraft()
    if (oldId) saveDraft(oldId)
    abortUploads()
    selectionError.value = ''
    const recovered = newId ? chatStore.inboxComposerDrafts[newId] : undefined
    const images = newId ? chatStore.composerImageDrafts.get(newId) : undefined
    input.value = recovered?.text ?? (newId && chatStore.drafts[newId]) ?? ''
    if (!oldId) selectedImages.value.forEach(revokePreviewUrl)
    selectedImages.value =
      images ??
      (recovered?.attachments ?? []).map((image) =>
        toSelectedImage(image, `restored-${restoredImageSeq++}`)
      )
    uploadUrlImages()
    restoreQueuedInput()
    void nextTick(adjustHeight)
  },
  { immediate: true }
)

watch([input, selectedImages], () => saveDraft(), { deep: true })
// Report after restoration, including switches between two conversations with drafts.
watch([isValid, () => props.composerKey], ([hasDraft]) => emit('draft', hasDraft), {
  immediate: true,
})

watch(
  () => props.composerKey && chatStore.inboxComposerDrafts[props.composerKey]?.attachments,
  (attachments) => {
    if (!attachments) return
    for (const image of selectedImages.value) {
      const recovered = image.s3Key
        ? attachments.find((item) => item.s3Key === image.s3Key)
        : undefined
      if (recovered?.url && recovered.url !== image.previewUrl) image.previewUrl = recovered.url
    }
  },
  { deep: true }
)

watch(
  () => (props.composerKey ? chatStore.composerRestores[props.composerKey] : undefined),
  restoreQueuedInput
)

defineExpose({
  setText,
  openImagePicker,
  addImageFiles,
  focus: () => {
    const textarea = textareaRef.value
    textarea?.focus({ preventScroll: true })
    textarea?.setSelectionRange(input.value.length, input.value.length)
  },
})
</script>

<template>
  <div
    class="px-4 pt-1 pb-[max(2px,env(safe-area-inset-bottom))] rounded-lg transition-colors"
    :class="[
      { 'chat-input-integrated workspace-raised': integrated, 'chat-input-editor': editing },
      isDragOver ? 'bg-accent-fill-1' : '',
    ]"
    @dragover="handleDragOver"
    @dragleave="handleDragLeave"
    @drop="handleDrop"
  >
    <input
      ref="imageInputRef"
      type="file"
      accept="image/png,image/jpeg,image/webp,image/gif"
      multiple
      class="hidden"
      @change="handleImageSelect"
      @cancel="settleImagePicker"
    />

    <Transition
      :css="false"
      @before-enter="flow.beforeEnter"
      @enter="flow.enter"
      @enter-cancelled="flow.cancel"
      @leave="flow.leave"
    >
      <div v-if="pendingRestoredImages" class="flow-root">
        <p class="mb-2 text-xs text-ink-2" role="status">
          还有 {{ pendingRestoredImages }} 张退回的图片已保留，发送当前内容后继续恢复。
        </p>
      </div>
    </Transition>

    <Transition
      :css="false"
      @before-enter="flow.beforeEnter"
      @enter="flow.enter"
      @enter-cancelled="flow.cancel"
      @leave="flow.leave"
    >
      <div v-if="imageError" class="flow-root">
        <ChatNotice :message="imageError" class="mb-2" />
      </div>
    </Transition>

    <Transition
      :css="false"
      @before-enter="flow.beforeEnter"
      @enter="flow.enter"
      @enter-cancelled="flow.cancel"
      @leave="flow.leave"
    >
      <div v-if="selectedImages.length > 0" class="flow-root">
        <div class="mb-2 flex flex-wrap gap-2">
          <div
            v-for="image in selectedImages"
            :key="image.id"
            class="relative max-w-full overflow-hidden rounded-md border border-edge bg-fill-1"
            :class="editing ? 'w-32' : 'w-36'"
          >
            <div class="relative flex h-24 w-full items-center justify-center bg-black/5 px-1 py-1">
              <img
                v-if="image.previewUrl || image.data"
                :src="image.previewUrl || `data:${image.mimeType};base64,${image.data}`"
                :alt="image.name || '待发送图片'"
                class="max-h-full max-w-full object-contain"
                :class="image.uploading ? 'blur-sm' : ''"
              />
              <span v-else class="text-xs text-ink-2">图片暂时无法预览</span>
              <div
                v-if="image.uploading"
                class="absolute inset-0 flex items-center justify-center bg-media-scrim"
                role="progressbar"
                :aria-label="`${image.name || '图片'} 上传进度`"
                :aria-valuenow="image.uploadProgress ?? undefined"
                :aria-valuetext="uploadLabel(image)"
                aria-valuemin="0"
                aria-valuemax="100"
              >
                <span
                  class="image-upload-clock media-theme-dark text-ink-3"
                  :class="{ 'image-upload-clock--indeterminate': image.uploadProgress == null }"
                  :style="{ '--upload-progress': `${image.uploadProgress ?? 25}%` }"
                  aria-hidden="true"
                />
              </div>
            </div>
            <div class="px-2 py-1">
              <p class="truncate text-xs text-ink-soft">{{ image.name || '图片' }}</p>
              <p v-if="image.size" class="text-xs text-ink-2">
                {{ formatImageSize(image.size) }}
              </p>
              <button
                v-if="
                  image.uploadError && (image.file || (image.url && !image.url.startsWith('blob:')))
                "
                type="button"
                class="mt-1 text-xs text-primary underline"
                :aria-label="`重试上传 ${image.name || '图片'}`"
                @click="uploadImage(image.id)"
              >
                重试上传
              </button>
            </div>
            <button
              type="button"
              :aria-label="`移除 ${image.name || '图片'}`"
              class="absolute right-1 top-1 rounded-full bg-black/50 p-1 text-white hover:bg-black/70"
              @click="removeImage(image.id)"
            >
              <X class="h-3 w-3" />
            </button>
          </div>
        </div>
      </div>
    </Transition>

    <div class="chat-input-content relative flex items-end gap-2 group">
      <button
        v-if="showUploadButton !== false"
        type="button"
        :disabled="!canUploadImages()"
        :class="
          cn(
            'p-2 rounded-md transition-all duration-200 flex items-center justify-center shrink-0',
            !canUploadImages()
              ? 'bg-transparent text-ink-2 cursor-not-allowed opacity-50'
              : 'bg-fill-1 text-ink-2 hover:bg-fill-2'
          )
        "
        title="上传图片"
        @click="openImagePicker"
      >
        <ImagePlus class="w-4 h-4" />
      </button>

      <!-- enterkeyhint=send:iOS 第三方输入法据此把回车键显示为"发送",长按才给"换行"
           (以文本插入,key 不是 Enter,不会触发发送);缺省时轻点与长按都是同一个 Enter -->
      <textarea
        ref="textareaRef"
        v-model="input"
        :aria-label="editing ? '编辑消息内容' : '消息'"
        :rows="editing ? 4 : 1"
        :enterkeyhint="editing ? 'enter' : 'send'"
        class="flex-1 rounded-md px-3 py-2 text-sm text-ink placeholder:text-ink-3 resize-none max-h-40 min-h-[36px] leading-relaxed scrollbar-hide"
        :class="!integrated ? 'surface-input' : ''"
        placeholder="输入消息"
        @touchstart="handleTouchStart"
        @touchmove="handleTouchMove"
        @touchcancel="cancelFocusTap"
        @touchend="handleTouchEnd"
        @input="handleInput"
        @paste="handlePaste"
        @keydown="handleKeydown"
        @compositionstart="handleCompositionStart"
        @compositionend="handleCompositionEnd"
      ></textarea>

      <div v-if="integrated && !editing" class="chat-input-toolbar">
        <slot name="toolbar" />
      </div>
      <div class="chat-input-actions flex items-end gap-2 shrink-0">
        <span v-if="integrated && !editing" class="chat-input-shortcut">
          <span><kbd>Enter</kbd>{{ isStreaming ? '排队' : '发送' }}</span>
          <span><kbd>Shift + Enter</kbd>换行</span>
        </span>
        <button
          v-if="editing"
          type="button"
          class="chat-input-button text-ink-2 hover:bg-fill-1"
          aria-label="取消编辑"
          title="取消编辑"
          @click="emit('cancel')"
        >
          <X class="w-4 h-4" />
        </button>
        <button
          v-if="canStop && !isValid"
          type="button"
          class="chat-input-button bg-destructive text-destructive-foreground hover:bg-destructive/90"
          aria-label="停止生成"
          title="停止生成（双击 Esc）"
          @click="handleStop"
        >
          <Square class="w-4 h-4" />
        </button>
        <button
          v-else-if="canContinue && !isValid"
          type="button"
          class="chat-input-button bg-ok text-on-ok hover:bg-ok-hover"
          data-testid="continue-run"
          aria-label="继续运行"
          title="从中断处接着运行"
          @click="emit('continue')"
        >
          <Play class="w-4 h-4" />
        </button>
        <!-- mousedown.prevent:点按钮不让输入框失焦,iOS 键盘留着,和键盘上的"发送"一致;
             收键盘会让视口变化、整页重排,正是发送那一下卡顿的来源。iOS 的失焦发生在
             点按合成的 mousedown 上,取消 pointerdown 拦不住 -->
        <button
          v-else
          type="button"
          :aria-label="editing ? '确认编辑' : '发送消息'"
          :disabled="!canSend"
          :class="
            cn(
              'chat-input-send chat-input-button',
              canSend
                ? 'bg-accent-color text-on-accent hover:bg-accent-hover'
                : 'bg-fill-2 text-ink-3 cursor-not-allowed'
            )
          "
          :title="
            editing
              ? '确认编辑（Ctrl/⌘ + Enter）'
              : isStreaming
                ? '排队发送，下一步送达'
                : '发送消息'
          "
          @mousedown.prevent
          @click="handleSend"
        >
          <Check v-if="editing" class="w-4 h-4" />
          <Send v-else class="w-4 h-4" />
        </button>
      </div>
    </div>
    <Transition
      :css="false"
      @before-enter="flow.beforeEnter"
      @enter="flow.enter"
      @enter-cancelled="flow.cancel"
      @leave="flow.leave"
    >
      <div v-if="isDragOver && props.enableDropZone !== false" class="flow-root">
        <div
          class="mt-2 rounded-md border border-dashed border-primary/40 bg-accent-fill-1 px-2 py-1 text-center text-xs text-primary/80"
        >
          松开即可上传图片
        </div>
      </div>
    </Transition>
  </div>
</template>

<style scoped>
.image-upload-clock {
  display: block;
  width: 32px;
  height: 32px;
  padding: 3px;
  border: 2px solid currentColor;
  border-radius: 50%;
  background: conic-gradient(currentColor var(--upload-progress), transparent 0);
  background-clip: content-box;
}
.image-upload-clock--indeterminate {
  animation: image-upload-clock-spin 1.2s linear infinite;
}
@keyframes image-upload-clock-spin {
  to {
    transform: rotate(360deg);
  }
}
.chat-input-content textarea {
  transition:
    border-color 180ms ease,
    box-shadow 180ms ease,
    background-color 180ms ease;
}
.chat-input-integrated {
  position: relative;
  margin: 4px 16px max(8px, env(safe-area-inset-bottom));
  padding: 12px 12px 8px 16px;
  border-radius: 16px;
  transition: box-shadow 180ms ease;
}
.chat-input-editor {
  margin: 0;
}
.chat-input-integrated .chat-input-content {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 8px;
}
.chat-input-integrated textarea {
  grid-column: 1 / -1;
  grid-row: 1;
  width: 100%;
  min-height: 30px;
  padding: 2px 0;
  border-radius: 6px;
  background: transparent;
  outline: none;
}
/* The whole composer owns focus, rather than a second ring around its textarea.
   The mark takes the edge, so the lit rim steps aside while focused. */
.chat-input-integrated:has(textarea:focus-visible) {
  box-shadow:
    inset 0 0 0 1px var(--mark),
    0 0 0 3px var(--fill-1),
    var(--elev-1);
}
.chat-input-integrated:has(textarea:focus-visible)::after {
  opacity: 0;
}
.chat-input-toolbar {
  display: flex;
  align-items: center;
  min-width: 0;
  gap: 8px;
}
.chat-input-shortcut {
  display: grid;
  justify-items: end;
  gap: 2px;
  flex-shrink: 0;
  font-size: 12px;
  line-height: 16px;
  color: var(--ink-3);
}
.chat-input-shortcut kbd {
  margin-right: 4px;
  padding: 0 4px;
  border-radius: 4px;
  font: 500 11px/16px var(--font-mono);
  box-shadow: inset 0 0 0 1px var(--line-strong);
}
.chat-input-button {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  width: 32px;
  height: 32px;
  border-radius: 8px;
  transition:
    background-color 120ms ease,
    color 120ms ease,
    transform 120ms ease;
}
.chat-input-button:not(:disabled):active {
  transform: scale(0.98);
}
.chat-input-integrated .chat-input-actions {
  grid-column: 2;
  grid-row: 2;
  align-self: center;
}
.chat-input-integrated .chat-input-content > button {
  grid-column: 1;
  grid-row: 2;
  justify-self: start;
}
@media (max-width: 480px) {
  .chat-input-integrated {
    margin-inline: 12px;
    padding-inline: 12px;
  }
}
/* The hints go first when the chat window (the container) can't fit the full toolbar. */
@container (max-width: 737px) {
  .chat-input-shortcut {
    display: none;
  }
}

.scrollbar-hide::-webkit-scrollbar {
  display: none;
}
.scrollbar-hide {
  -ms-overflow-style: none;
  scrollbar-width: none;
}

@media (prefers-reduced-motion: reduce) {
  .image-upload-clock--indeterminate {
    animation: none;
  }
  .chat-input-content textarea,
  .chat-input-integrated {
    transition: none;
  }
}
</style>
