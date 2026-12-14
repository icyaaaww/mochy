import { nextTick, onUnmounted, ref } from 'vue'

interface FloatingPreviewOptions {
  maxWidthPx?: number
  headerHeight?: number
  closeDelayMs?: number
  /** While true the preview does not open: the same content is already open in place. */
  disabled?: () => boolean
}

const PREVIEW_GAP = 4
const PREVIEW_VIEWPORT_MARGIN = 12

export function useToolCallFloatingPreview(options: FloatingPreviewOptions = {}) {
  const previewOpen = ref(false)
  const previewTriggerRef = ref<HTMLElement | null>(null)
  const previewBodyRef = ref<HTMLElement | null>(null)
  const previewStyle = ref<Record<string, string>>({})
  const previewBodyMaxHeight = ref(320)
  const previewCanScroll = ref(false)

  let previewCloseTimer: ReturnType<typeof setTimeout> | null = null
  let listenersAttached = false

  function updatePreviewPlacement() {
    const trigger = previewTriggerRef.value
    if (!trigger) return

    const rect = trigger.getBoundingClientRect()
    const viewportWidth = window.innerWidth || document.documentElement.clientWidth
    const viewportHeight = window.innerHeight || document.documentElement.clientHeight
    const maxWidth = Math.max(
      0,
      Math.min(options.maxWidthPx ?? 544, viewportWidth - PREVIEW_VIEWPORT_MARGIN * 2)
    )
    const left = Math.min(
      Math.max(rect.left, PREVIEW_VIEWPORT_MARGIN),
      Math.max(PREVIEW_VIEWPORT_MARGIN, viewportWidth - PREVIEW_VIEWPORT_MARGIN - maxWidth)
    )
    const headerHeight = options.headerHeight ?? 28
    const maxBodyHeight = Math.max(0, Math.floor(viewportHeight * 0.5) - headerHeight)
    const desiredHeight = headerHeight + maxBodyHeight
    const spaceBelow = viewportHeight - rect.bottom - PREVIEW_GAP - PREVIEW_VIEWPORT_MARGIN
    const spaceAbove = rect.top - PREVIEW_GAP - PREVIEW_VIEWPORT_MARGIN
    const shouldOpenAbove = spaceBelow < desiredHeight && spaceAbove > spaceBelow
    const availableHeight = shouldOpenAbove ? spaceAbove : spaceBelow

    previewBodyMaxHeight.value = Math.max(
      0,
      Math.min(maxBodyHeight, availableHeight - headerHeight)
    )
    previewStyle.value = {
      left: `${left}px`,
      width: `${maxWidth}px`,
      ...(shouldOpenAbove
        ? { bottom: `${viewportHeight - rect.top + PREVIEW_GAP}px` }
        : { top: `${rect.bottom + PREVIEW_GAP}px` }),
    }
  }

  function updatePreviewScrollable() {
    const body = previewBodyRef.value
    previewCanScroll.value = !!body && body.scrollHeight > body.clientHeight + 1
  }

  function setPreviewTriggerRef(value: unknown) {
    previewTriggerRef.value = value instanceof HTMLElement ? value : null
  }

  function setPreviewBodyRef(value: unknown) {
    previewBodyRef.value = value instanceof HTMLElement ? value : null
  }

  function addListeners() {
    if (listenersAttached) return
    window.addEventListener('scroll', updatePreviewPlacement, true)
    window.addEventListener('resize', updatePreviewPlacement)
    listenersAttached = true
  }

  function removeListeners() {
    if (!listenersAttached) return
    window.removeEventListener('scroll', updatePreviewPlacement, true)
    window.removeEventListener('resize', updatePreviewPlacement)
    listenersAttached = false
  }

  async function showPreview() {
    if (options.disabled?.()) return
    if (previewCloseTimer) {
      clearTimeout(previewCloseTimer)
      previewCloseTimer = null
    }
    previewOpen.value = true
    addListeners()
    await nextTick()
    updatePreviewPlacement()
    await nextTick()
    updatePreviewScrollable()
  }

  function closePreviewNow() {
    previewOpen.value = false
    removeListeners()
  }

  function hidePreview() {
    if (options.closeDelayMs === 0) {
      if (previewCloseTimer) {
        clearTimeout(previewCloseTimer)
        previewCloseTimer = null
      }
      closePreviewNow()
      return
    }

    if (previewCloseTimer) clearTimeout(previewCloseTimer)
    previewCloseTimer = setTimeout(() => {
      closePreviewNow()
      previewCloseTimer = null
    }, options.closeDelayMs ?? 120)
  }

  onUnmounted(() => {
    if (previewCloseTimer) clearTimeout(previewCloseTimer)
    removeListeners()
  })

  return {
    previewOpen,
    previewTriggerRef,
    previewBodyRef,
    setPreviewTriggerRef,
    setPreviewBodyRef,
    previewStyle,
    previewBodyMaxHeight,
    previewCanScroll,
    showPreview,
    hidePreview,
  }
}
