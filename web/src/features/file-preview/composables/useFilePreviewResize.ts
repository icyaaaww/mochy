import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { springDriver } from '@/shared/motion/springAnimate'
import { readAppStorage, writeAppStorage } from '@/shared/lib/storage/appStorage'

const DEFAULT_RATIO = 0.42
const MAX_RATIO = 0.6
const PREFERRED_MIN_WIDTH = 360
const COMPACT_MIN_WIDTH = 240
const MIN_CHAT_WIDTH = 280
const KEYBOARD_STEP = 16

const clamp = (value: number, min: number, max: number) => Math.min(Math.max(value, min), max)

const loadWidth = (): number | null => {
  const raw = readAppStorage('filePreviewMetrics')
  if (!raw) return null
  try {
    const value = (JSON.parse(raw) as { width?: unknown }).width
    return typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : null
  } catch {
    return null
  }
}

/**
 * The desktop preview's width: a share of what the sidebar leaves, or the width the
 * user dragged it to. The sidebar is measured as painted, so while it collapses or
 * expands the preview's share follows it frame by frame instead of jumping to the
 * end width ahead of it. The width is written as `--file-preview-width` on the root,
 * which the pane, the chat's yielding padding and the handle all read: a drag or a
 * window resize moves them together, 1:1; an arrow-key step eases there on the layout
 * spring, carrying on from the last step's speed when keys repeat.
 */
export function useFilePreviewResize() {
  const rootWidth = ref(typeof window === 'undefined' ? 1280 : window.innerWidth)
  const sidebarWidth = ref(0)
  const manualWidth = ref<number | null>(loadWidth())
  const isDragging = ref(false)
  let root: HTMLElement | null = null
  let sidebar: HTMLElement | null = null
  let observer: ResizeObserver | null = null
  let startX = 0
  let startWidth = 0

  const availableWidth = computed(() =>
    Math.max(COMPACT_MIN_WIDTH, rootWidth.value - sidebarWidth.value)
  )
  const minWidth = computed(() =>
    Math.max(
      COMPACT_MIN_WIDTH,
      Math.min(PREFERRED_MIN_WIDTH, availableWidth.value - MIN_CHAT_WIDTH)
    )
  )
  const maxWidth = computed(() => Math.max(minWidth.value, availableWidth.value * MAX_RATIO))
  const previewWidth = computed(() =>
    clamp(manualWidth.value ?? availableWidth.value * DEFAULT_RATIO, minWidth.value, maxWidth.value)
  )

  const writeWidth = ({ width }: { width?: number }) =>
    root?.style.setProperty('--file-preview-width', `${width ?? previewWidth.value}px`)
  const widthMotion = springDriver(writeWidth, {
    motion: 'layout',
    from: { width: previewWidth.value },
  })
  let easeNext = false
  watch(
    previewWidth,
    (width) => {
      // Reset the flag BEFORE any reactive work so re-entrancy never sees a stale value.
      const ease = easeNext && !window.matchMedia('(prefers-reduced-motion: reduce)').matches
      easeNext = false
      if (ease) return widthMotion.to({ width })
      widthMotion.stop()
      widthMotion.to({ width }, { width })
    },
    { flush: 'sync' }
  )

  const persist = () => {
    writeAppStorage('filePreviewMetrics', JSON.stringify({ width: manualWidth.value }))
  }

  const apply = (width: number) => {
    manualWidth.value = clamp(width, minWidth.value, maxWidth.value)
  }

  const onPointerMove = (event: PointerEvent) => {
    if (!isDragging.value) return
    apply(startWidth + startX - event.clientX)
  }

  const stopDragging = () => {
    if (!isDragging.value) return
    isDragging.value = false
    persist()
    window.removeEventListener('pointermove', onPointerMove)
    window.removeEventListener('pointerup', stopDragging)
    window.removeEventListener('pointercancel', stopDragging)
  }

  const onPointerDown = (event: PointerEvent) => {
    event.preventDefault()
    startX = event.clientX
    startWidth = previewWidth.value
    isDragging.value = true
    window.addEventListener('pointermove', onPointerMove)
    window.addEventListener('pointerup', stopDragging)
    window.addEventListener('pointercancel', stopDragging)
  }

  const nudge = (delta: number) => {
    // Set before apply so the sync watcher picks it up; the watcher resets it to false.
    easeNext = true
    apply(previewWidth.value + delta)
    // easeNext is already false here — the sync watch ran inside apply.
    persist()
  }

  const setRoot = (element: HTMLElement | null) => {
    if (element === root) return
    if (root && observer) observer.unobserve(root)
    root = element
    if (root && observer) observer.observe(root)
    if (root) rootWidth.value = root.clientWidth
    writeWidth(widthMotion.state().at)
  }

  const setSidebar = (element: HTMLElement | null) => {
    if (element === sidebar) return
    if (sidebar && observer) observer.unobserve(sidebar)
    sidebar = element
    if (sidebar && observer) observer.observe(sidebar)
    if (sidebar) sidebarWidth.value = sidebar.offsetWidth
  }

  onMounted(() => {
    observer = new ResizeObserver((entries) => {
      for (const entry of entries) {
        if (entry.target === root) rootWidth.value = entry.contentRect.width
        else sidebarWidth.value = entry.borderBoxSize?.[0]?.inlineSize ?? entry.contentRect.width
      }
    })
    if (root) observer.observe(root)
    if (sidebar) observer.observe(sidebar)
  })

  onBeforeUnmount(() => {
    observer?.disconnect()
    widthMotion.stop()
    stopDragging()
  })

  return {
    previewWidth,
    isDragging,
    setRoot,
    setSidebar,
    onPointerDown,
    grow: () => nudge(KEYBOARD_STEP),
    shrink: () => nudge(-KEYBOARD_STEP),
  }
}
