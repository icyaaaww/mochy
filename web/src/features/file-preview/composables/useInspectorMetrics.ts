import { computed, onScopeDispose, ref, watch, type ComputedRef, type Ref } from 'vue'
import { useMediaQuery } from '@/shared/composables/useMediaQuery'
import { readAppStorage, writeAppStorage } from '@/shared/lib/storage/appStorage'

export type InspectorMetricsMode = 'chat' | 'files' | 'env'

export interface UseInspectorMetricsOptions {
  plateRef?: Readonly<Ref<HTMLElement | null>>
  mode?: InspectorMetricsMode
  persist?: boolean
}

export interface InspectorMetrics {
  plateWidth: Readonly<Ref<number>>
  inspectorWidth: ComputedRef<number>
  minWidth: ComputedRef<number>
  maxWidth: ComputedRef<number>
  isOverlay: Readonly<Ref<boolean>>
  layoutAttr: ComputedRef<'split' | 'overlay'>
  plateStyle: ComputedRef<Record<string, string>>
  setPlate: (el: HTMLElement | null) => void
  grow: () => void
  shrink: () => void
  resetOffset: () => void
}

export const INSET_OVERHEAD = 12
const KEYBOARD_STEP = 16

const loadManualOffset = (): number => {
  const raw = readAppStorage('filePreviewMetrics')
  if (!raw) return 0
  try {
    const parsed = JSON.parse(raw) as { offset?: unknown }
    return typeof parsed.offset === 'number' && Number.isFinite(parsed.offset) ? parsed.offset : 0
  } catch {
    return 0
  }
}

export function computeInspectorGeometry(
  plateWidth: number,
  mode: InspectorMetricsMode,
  manualOffset: number
): {
  minSafe: number
  maxSafe: number
  baseWidth: number
  inspectorWidth: number
} {
  const W = Math.max(0, Math.round(plateWidth))
  if (W === 0) {
    return {
      minSafe: 320,
      maxSafe: 420,
      baseWidth: 420,
      inspectorWidth: 420,
    }
  }
  const preferredMinLeft = mode === 'chat' ? 280 : 260
  const minLeft = Math.min(preferredMinLeft, Math.max(180, W - 200 - INSET_OVERHEAD))
  const maxSafe = Math.max(180, Math.min(Math.round(W * 0.52), W - minLeft - INSET_OVERHEAD))
  const minSafe = Math.min(320, maxSafe)
  const baseWidth = Math.max(minSafe, Math.min(Math.round(W * 0.43), maxSafe))
  const inspectorWidth = Math.max(minSafe, Math.min(baseWidth + manualOffset, maxSafe))
  return {
    minSafe,
    maxSafe,
    baseWidth,
    inspectorWidth,
  }
}

/**
 * Measures `.detail-plate` with `Math.round(el.getBoundingClientRect().width)` synchronously
 * on mount/attachment and inside `ResizeObserver`, deriving a guaranteed-no-overflow
 * `--inspector-width` and switching to `data-inspector-layout="overlay"` below the minimum split width.
 */
export function useInspectorMetrics(options: UseInspectorMetricsOptions = {}): InspectorMetrics {
  const mode = options.mode ?? 'files'
  const persist = options.persist ?? false
  const plateWidth = ref(0)
  const manualOffset = ref(persist ? loadManualOffset() : 0)

  let plateEl: HTMLElement | null = null
  let observer: ResizeObserver | null = null

  const measure = (el: HTMLElement | null) => {
    if (!el) return
    const width = Math.round(el.getBoundingClientRect().width)
    if (width > 0 && width !== plateWidth.value) {
      plateWidth.value = width
    }
  }

  const ensureObserver = () => {
    if (observer || typeof ResizeObserver === 'undefined') return observer
    observer = new ResizeObserver(() => {
      measure(plateEl)
    })
    return observer
  }

  const setPlate = (el: HTMLElement | null) => {
    if (el === plateEl) {
      measure(el)
      return
    }
    if (plateEl && observer) observer.unobserve(plateEl)
    plateEl = el
    if (plateEl) {
      measure(plateEl)
      ensureObserver()?.observe(plateEl)
    }
  }

  if (options.plateRef) {
    watch(options.plateRef, (el) => setPlate(el), { immediate: true, flush: 'post' })
  }

  const geometry = computed(() =>
    computeInspectorGeometry(plateWidth.value, mode, manualOffset.value)
  )

  const inspectorWidth = computed(() => geometry.value.inspectorWidth)
  const minWidth = computed(() => geometry.value.minSafe)
  const maxWidth = computed(() => geometry.value.maxSafe)
  // Base the split on space after the sidebar has yielded. Measuring the moving
  // plate here would briefly cover the middle pane during the collapse spring.
  const isOverlay = useMediaQuery('(max-width: 839.98px)')
  const layoutAttr = computed<'split' | 'overlay'>(() => (isOverlay.value ? 'overlay' : 'split'))
  const plateStyle = computed<Record<string, string>>(() => ({
    '--inspector-width': `${inspectorWidth.value}px`,
  }))

  const saveOffset = () => {
    if (!persist) return
    writeAppStorage('filePreviewMetrics', JSON.stringify({ offset: manualOffset.value }))
  }

  const nudge = (delta: number) => {
    const { minSafe, maxSafe, baseWidth, inspectorWidth: current } = geometry.value
    const nextWidth = Math.max(minSafe, Math.min(current + delta, maxSafe))
    manualOffset.value = nextWidth - baseWidth
    saveOffset()
  }

  const grow = () => nudge(KEYBOARD_STEP)
  const shrink = () => nudge(-KEYBOARD_STEP)
  const resetOffset = () => {
    manualOffset.value = 0
    saveOffset()
  }

  onScopeDispose(() => {
    observer?.disconnect()
    observer = null
    plateEl = null
  })

  return {
    plateWidth,
    inspectorWidth,
    minWidth,
    maxWidth,
    isOverlay,
    layoutAttr,
    plateStyle,
    setPlate,
    grow,
    shrink,
    resetOffset,
  }
}
