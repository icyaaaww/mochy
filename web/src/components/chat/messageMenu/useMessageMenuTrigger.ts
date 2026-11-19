import type { Ref } from 'vue'
import { useEventListener } from '@/shared/composables/useEventListener'
import type { Point } from './placement'
import { rise, sink } from './sink'
import type { MessageMenuRequest, MessageMenuSurface } from './types'

/** A press held this long on a bubble opens its menu: Android's own long press timeout
 * (ViewConfiguration). Its sink takes as long, so it gives way as it lands. */
export const LONG_PRESS_MS = 400
/** A press that moves farther than this is a scroll or a drag, not a hold. */
export const LONG_PRESS_SLOP = 10
/** A tap keeps the bubble down at least this long, over half way into its sink: released
 * sooner, it would only twitch. */
export const PRESS_MIN_MS = 160

// What keeps its own native menu inside a bubble: a link (open it, copy its address).
const NATIVE = 'a[href]'
// A control inside a bubble (a tool card's buttons, a question's options): a press on
// it is the control's own, not the bubble's.
const CONTROL = 'button, [role="button"], input, label'

/** The bubble a menu would open for at `target`, unless that spot keeps the native one. */
export function menuSurfaceAt(target: EventTarget | null) {
  if (!(target instanceof Element) || target.closest(NATIVE)) return null
  const surface = target.closest<HTMLElement>('[data-message-surface]')
  const row = surface?.closest<HTMLElement>('[data-message-id]')
  const messageId = row?.dataset.messageId
  if (!surface || !row || !messageId || surface.dataset.selecting !== undefined) return null
  return { surface, row, messageId, kind: surface.dataset.messageSurface as MessageMenuSurface }
}

export type MenuSurfaceHit = NonNullable<ReturnType<typeof menuSurfaceAt>>

/** A menu asked for on `hit` at `point`: the row's top now, which the point moves with. */
export const menuRequest = (
  hit: MenuSurfaceHit,
  point: Point,
  mode: MessageMenuRequest['mode'],
  keyboard = false,
  selection = ''
): MessageMenuRequest => ({
  ...hit,
  rowTop: hit.row.getBoundingClientRect().top,
  point,
  mode,
  keyboard,
  selection,
})

/** The selection, if it lies within `surface`: its text, and whether it is in a code block. */
export function selectionWithin(surface: HTMLElement) {
  const selection = document.getSelection()
  if (!selection || selection.isCollapsed || selection.rangeCount === 0) return null
  const node = selection.getRangeAt(0).commonAncestorContainer
  if (!surface.contains(node)) return null
  const element = node instanceof Element ? node : node.parentElement
  return { text: selection.toString(), code: !!element?.closest('pre') }
}

const isMenuKey = (event: KeyboardEvent) =>
  event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey)

/**
 * Opens a bubble's menu from what is done on it, delegated from the list: a right click
 * (Shift keeps the browser's own), a long press on touch, the menu key or Shift+F10 on a
 * focused bubble.
 */
export function useMessageMenuTrigger(
  root: Ref<HTMLElement | null>,
  enabled: () => boolean,
  open: (request: MessageMenuRequest) => void
) {
  // The touch on a bubble, from its press until the bubble is back up: `timer` opens the
  // menu while it is held, and lets a tap's bubble up once it has been down long enough.
  let press:
    | {
        pointerId: number
        start: Point
        at: number
        surface: HTMLElement
        held: boolean
        timer: ReturnType<typeof setTimeout>
      }
    | undefined
  // The touch whose hold opened the menu: its release is not a tap.
  let pressOpened = false
  // What was selected before the mouse press that opens the menu (the right button, or
  // Control-click on macOS): Safari and Chrome on macOS select the word under it first.
  let mousePress: { selection: ReturnType<typeof selectionWithin> } | undefined

  const request = (...args: Parameters<typeof menuRequest>) => open(menuRequest(...args))

  const release = () => {
    if (!press) return
    clearTimeout(press.timer)
    rise(press.surface)
    press = undefined
  }
  // A tap let go keeps its bubble down until PRESS_MIN_MS from its press; a scroll or a
  // move lets it up at once.
  const endPress = (tap: boolean) => {
    if (!press?.held) return
    const left = PRESS_MIN_MS - (performance.now() - press.at)
    if (!tap || left <= 0) return release()
    clearTimeout(press.timer)
    press.held = false
    press.timer = setTimeout(release, left)
  }
  const cancelPress = () => endPress(false)

  useEventListener<PointerEvent>(root, 'pointerdown', (event) => {
    pressOpened = false
    if (event.pointerType === 'mouse') {
      const hit = event.button === 2 || event.ctrlKey ? menuSurfaceAt(event.target) : null
      mousePress = hit ? { selection: selectionWithin(hit.surface) } : undefined
      return
    }
    release()
    const onControl = event.target instanceof Element && !!event.target.closest(CONTROL)
    const hit = enabled() && event.isPrimary && !onControl ? menuSurfaceAt(event.target) : null
    if (!hit) return
    const start = { x: event.clientX, y: event.clientY }
    // Down under the finger until the press ends or its menu opens.
    sink(hit.surface, start, LONG_PRESS_MS)
    press = {
      pointerId: event.pointerId,
      start,
      at: performance.now(),
      surface: hit.surface,
      held: true,
      timer: setTimeout(() => {
        release()
        pressOpened = true
        request(hit, start, 'touch')
      }, LONG_PRESS_MS),
    }
  })
  useEventListener<PointerEvent>(root, 'pointermove', (event) => {
    if (!press?.held || event.pointerId !== press.pointerId) return
    const dx = event.clientX - press.start.x
    const dy = event.clientY - press.start.y
    if (Math.hypot(dx, dy) > LONG_PRESS_SLOP) cancelPress()
  })
  useEventListener(root, 'pointerup', () => endPress(true))
  useEventListener(root, 'pointercancel', cancelPress)
  // A tap's click comes from touchend; the hold that opened the menu leaves none.
  useEventListener<TouchEvent>(
    root,
    'touchend',
    (event) => {
      if (!pressOpened) return
      pressOpened = false
      event.preventDefault()
    },
    { passive: false }
  )

  useEventListener<MouseEvent>(root, 'contextmenu', (event) => {
    const pressed = mousePress
    mousePress = undefined
    if (!enabled() || event.shiftKey) return
    const hit = menuSurfaceAt(event.target)
    if (!hit) return
    // A touch's own long press (Android's) only keeps the platform's menu away: the
    // hold opens ours on its own timer, the same on every platform.
    const pointerType = (event as PointerEvent).pointerType
    if (press || pressOpened || pointerType === 'touch' || pointerType === 'pen') {
      event.preventDefault()
      return
    }
    const kept = pressed ? pressed.selection : selectionWithin(hit.surface)
    // Text selected in a code block keeps the browser's menu (look up, search).
    if (kept?.code) return
    event.preventDefault()
    // Copy copies the whole message then: no word selected by the right click remains.
    if (!kept) document.getSelection()?.removeAllRanges()
    request(hit, { x: event.clientX, y: event.clientY }, 'pointer', false, kept?.text ?? '')
  })

  useEventListener<KeyboardEvent>(root, 'keydown', (event) => {
    if (!isMenuKey(event) || !enabled()) return
    const hit = menuSurfaceAt(event.target)
    if (!hit || event.target !== hit.surface) return
    event.preventDefault()
    const box = hit.surface.getBoundingClientRect()
    const selection = selectionWithin(hit.surface)?.text ?? ''
    request(hit, { x: box.left, y: box.bottom }, 'pointer', true, selection)
  })
}
