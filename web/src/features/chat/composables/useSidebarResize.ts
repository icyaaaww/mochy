import { computed, onBeforeUnmount, onMounted, ref, type Ref } from 'vue'
import { readAppStorage, writeAppStorage } from '@/shared/lib/storage/appStorage'
import { HIDDEN_SIDEBAR_WIDTH, SHELL_CHROME } from '@/shared/theme/shell'

// Sidebar width is a fixed px intent (manualWidth) governed by a three-stage response
// to window resize, so that AT MOST ONE of {sidebar, chat} ever moves at a time:
//
//   1. Wide window, grow wider  → sidebar fixed, only the chat widens.
//   2. Narrowing                → sidebar fixed, only the chat shrinks (absorbs the loss).
//   3. Past the critical point  → chat frozen, only the sidebar shrinks.
//
// The critical point is derived from the LAST DRAG, not a magic constant: the chat freezes
// at the width that makes sidebar:chat = MAX_RATIO:(1-MAX_RATIO) (i.e. 35:65) at that moment,
//
//   chatFreeze = manualWidth * (1 - MAX_RATIO) / MAX_RATIO
//
// so a wider manual sidebar freezes a wider chat. Equivalently the freeze begins exactly
// when the (fixed) sidebar would otherwise grow past MAX_RATIO of the total — the same 35%
// line that caps a deliberate drag, so resize and drag obey one rule. The width is then:
//
//   width = clamp(manualWidth, MIN_VISIBLE, pageWidth - chatFreeze)
//
// manualWidth is mutated ONLY by an explicit drag/keyboard nudge — never by a window
// resize — so chatFreeze stays constant across a resize (clean stage-3 freeze) and the
// user's intent survives a narrow squeeze, restored when the page widens again.

const MAX_RATIO = 0.35 // sidebar's max share of the total — caps a drag AND sets the freeze line
const MIN_VISIBLE = 168 // px — narrow but still shows a few characters of conversation titles
const DEFAULT_WIDTH = SHELL_CHROME + 296 // px — the shell chrome + the prototype's 296 list
const COLLAPSE_DRAG_GRACE = 24 // px below MIN_VISIBLE before a drag flips to icon-only mode

// Chat-to-sidebar width ratio at the freeze boundary. sidebar is MAX_RATIO of the total,
// so the chat (the rest) is (1 - MAX_RATIO); their ratio is what manualWidth scales by.
const CHAT_FREEZE_RATIO = (1 - MAX_RATIO) / MAX_RATIO

// A finite, positive number (width must be drawable).
const isPositive = (n: unknown): n is number => typeof n === 'number' && Number.isFinite(n) && n > 0

const loadWidth = (): number => {
  const raw = readAppStorage('sidebarMetrics')
  if (raw) {
    try {
      // Reads the legacy { manualWidth, manualRatio } shape too — manualRatio is ignored.
      // Guard against NaN / negative / Infinity from a corrupted or hand-edited store:
      // an unchecked value flows into clamp() and yields `width: NaNpx` inline styles.
      const parsed = JSON.parse(raw) as { manualWidth?: unknown }
      if (isPositive(parsed.manualWidth)) return parsed.manualWidth
    } catch {
      // fall through to default
    }
  }
  return DEFAULT_WIDTH
}

const clamp = (value: number, min: number, max: number) => Math.min(Math.max(value, min), max)

// Pre-mount page-width estimate. The container :ref callback (setContainer) fires
// before onMounted and overwrites this with the real clientWidth, so it only seeds the
// first synchronous render. Guarded so the composable is safe under SSR / no-DOM.
const FALLBACK_PAGE_WIDTH = 1280
const initialPageWidth = () =>
  typeof window === 'undefined' ? FALLBACK_PAGE_WIDTH : window.innerWidth

/**
 * Continuous sidebar width state machine.
 * @param showChatSidebar two-way collapse flag shared with the rest of the shell;
 *        dragging below the legible minimum flips it to false (icon-only).
 * @param collapsedWidth the icon rail's footprint, where a drag from it starts.
 * `hidden` takes the list away entirely (header button, only shown expanded); any
 * grip interaction clears it, leaving showChatSidebar to the drag/click as before.
 */
export function useSidebarResize(
  showChatSidebar: Ref<boolean>,
  collapsedWidth: () => number = () => MIN_VISIBLE
) {
  const pageWidth = ref(initialPageWidth())
  const manualWidth = ref(loadWidth())
  const isDragging = ref(false)
  const hidden = ref(false)

  // The caller binds setContainer (a stable :ref callback) to the layout root; its
  // width is the page width `W`. Stable identity avoids per-render ref churn.
  let containerEl: HTMLElement | null = null
  let observer: ResizeObserver | null = null

  const setContainer = (el: HTMLElement | null) => {
    if (el === containerEl) return
    if (containerEl && observer) observer.unobserve(containerEl)
    containerEl = el
    if (!el) return
    if (observer) observer.observe(el)
    pageWidth.value = el.clientWidth
  }

  // The derived expanded width — the single source of truth for layout.
  // Fixed px (manualWidth) until the window narrows enough to freeze the chat at its
  // drag-derived width, after which the sidebar alone yields. Floored at MIN_VISIBLE.
  const sidebarWidth = computed(() => {
    const chatFreeze = manualWidth.value * CHAT_FREEZE_RATIO
    const chatFloorCap = Math.max(MIN_VISIBLE, pageWidth.value - chatFreeze)
    return clamp(manualWidth.value, MIN_VISIBLE, chatFloorCap)
  })

  // --- Drag handling -------------------------------------------------------
  // The grip is position:absolute on the sidebar's right edge, so it MOVES as the
  // sidebar widens during the drag. Earlier we relied on the grip element receiving
  // pointermove via setPointerCapture, but the grip's own geometry changing every
  // frame caused the browser to fire `lostpointercapture` mid-drag — the drag then
  // silently died, leaving isDragging stuck and the is-resizing optimisation never
  // applied. Instead we listen on `window`: tracking is immune to the grip moving,
  // to capture loss, and to the pointer leaving the 12px-wide grip hit area.
  // A press on the grip; it becomes a drag (isDragging) once it moves.
  let pressed = false
  let dragStartX = 0
  let dragStartWidth = 0
  let dragMoved = false
  let dragFromHidden = false

  // Upper bound for a deliberate drag/nudge: the sidebar's MAX_RATIO (35%) share of the
  // current page. At a fixed pageWidth this already guarantees the chat keeps the other
  // 65%, so no separate chat floor is needed here. Floored at MIN_VISIBLE for tiny windows.
  // (Window resize does NOT use this — see sidebarWidth.)
  const dragMaxWidth = computed(() => Math.max(MIN_VISIBLE, MAX_RATIO * pageWidth.value))

  // Update the manual intent live during a drag (reactive only — drives layout).
  // Persistence is deferred to drag end to avoid a localStorage write per move event.
  const applyWidth = (px: number) => {
    manualWidth.value = px
  }

  const onWindowPointerMove = (e: PointerEvent) => {
    if (!pressed) return
    const dx = e.clientX - dragStartX
    if (!dragMoved && Math.abs(dx) < 3) return
    dragMoved = true
    isDragging.value = true
    hidden.value = false
    const proposed = dragStartWidth + dx

    // Dragged clearly below legibility -> binary collapse to icon-only. The rail
    // expands again once the grip reaches the list's narrowest legible width, so
    // the grip stays under the finger on the way out.
    if (
      proposed < MIN_VISIBLE - COLLAPSE_DRAG_GRACE ||
      (!showChatSidebar.value && proposed < MIN_VISIBLE)
    ) {
      if (showChatSidebar.value) showChatSidebar.value = false
      return
    }

    // Above the collapse threshold: ensure expanded and apply the clamped width live.
    if (!showChatSidebar.value) showChatSidebar.value = true
    applyWidth(clamp(proposed, MIN_VISIBLE, dragMaxWidth.value))
  }

  const onWindowPointerUp = () => {
    if (!pressed) return
    pressed = false
    isDragging.value = false
    window.removeEventListener('pointermove', onWindowPointerMove)
    window.removeEventListener('pointerup', onWindowPointerUp)
    window.removeEventListener('pointercancel', onWindowPointerUp)
    // A clean click with no drag toggles collapse, preserving the old grip behavior.
    if (!dragMoved) {
      if (dragFromHidden) hidden.value = false
      else showChatSidebar.value = !showChatSidebar.value
      return
    }
    // Persist the final dragged metrics once, not on every move.
    writeAppStorage('sidebarMetrics', JSON.stringify({ manualWidth: manualWidth.value }))
  }

  const onPointerDown = (e: PointerEvent) => {
    e.preventDefault()
    pressed = true
    dragMoved = false
    dragFromHidden = hidden.value
    dragStartX = e.clientX
    // Start from where the grip actually sits: hidden, the icon rail or the list.
    dragStartWidth = dragFromHidden
      ? HIDDEN_SIDEBAR_WIDTH
      : showChatSidebar.value
        ? sidebarWidth.value
        : collapsedWidth()
    window.addEventListener('pointermove', onWindowPointerMove)
    window.addEventListener('pointerup', onWindowPointerUp)
    window.addEventListener('pointercancel', onWindowPointerUp)
  }

  // --- Keyboard handling (a11y) --------------------------------------------
  // The seam handle is a focusable role="separator". Arrow keys nudge the width and
  // Enter/Space toggles collapse — the keyboard-equivalent of dragging and clicking.
  // Both reuse the same clamp/persist path as the pointer drag, so behaviour matches.
  const nudgeWidth = (deltaPx: number) => {
    if (hidden.value) {
      if (deltaPx > 0) hidden.value = false
      return
    }
    // From icon-only, a positive nudge re-expands from the collapsed footprint.
    if (!showChatSidebar.value) {
      if (deltaPx <= 0) return
      showChatSidebar.value = true
      applyWidth(clamp(MIN_VISIBLE + deltaPx, MIN_VISIBLE, dragMaxWidth.value))
    } else {
      const next = sidebarWidth.value + deltaPx
      // Nudging below legibility collapses to icon-only, mirroring the drag threshold.
      if (next < MIN_VISIBLE - COLLAPSE_DRAG_GRACE) {
        showChatSidebar.value = false
        return
      }
      applyWidth(clamp(next, MIN_VISIBLE, dragMaxWidth.value))
    }
    writeAppStorage('sidebarMetrics', JSON.stringify({ manualWidth: manualWidth.value }))
  }

  const toggleCollapse = () => {
    if (hidden.value) hidden.value = false
    else showChatSidebar.value = !showChatSidebar.value
  }

  onMounted(() => {
    observer = new ResizeObserver((entries) => {
      const entry = entries[0]
      if (entry) pageWidth.value = entry.contentRect.width
    })
    if (containerEl) {
      observer.observe(containerEl)
      pageWidth.value = containerEl.clientWidth
    }
  })

  onBeforeUnmount(() => {
    observer?.disconnect()
    observer = null
    // Defensive: if unmounted mid-drag, drop the window listeners.
    window.removeEventListener('pointermove', onWindowPointerMove)
    window.removeEventListener('pointerup', onWindowPointerUp)
    window.removeEventListener('pointercancel', onWindowPointerUp)
  })

  return {
    sidebarWidth,
    isDragging,
    hidden,
    setContainer,
    onPointerDown,
    nudgeWidth,
    toggleCollapse,
  }
}
