import type { Ref } from 'vue'
import { useRetainedRef } from '../retainedState'

/**
 * Fold state and height transition for unrecognized hidden system context in MessageBubble.
 * Reads its starting height from the screen so a toggle mid-way reverses from there.
 */
export function useHiddenContextFold(
  contentRef: Ref<HTMLElement | undefined>,
  defaultCollapsed: () => boolean
) {
  const isCollapsed = useRetainedRef('hidden:collapsed', defaultCollapsed)
  let pendingHandler: (() => void) | null = null

  function toggle() {
    const el = contentRef.value
    if (!el) {
      isCollapsed.value = !isCollapsed.value
      return
    }
    if (pendingHandler) {
      el.removeEventListener('transitionend', pendingHandler)
      pendingHandler = null
    }
    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches
    const from = el.getBoundingClientRect().height
    const collapsing = !isCollapsed.value
    el.style.transition = 'none'
    el.style.overflow = 'hidden'
    el.style.maxHeight = collapsing ? '3.5rem' : 'none'
    const to = collapsing ? parseFloat(getComputedStyle(el).maxHeight) : el.scrollHeight
    isCollapsed.value = collapsing
    if (reduced) {
      el.style.maxHeight = el.style.overflow = el.style.transition = ''
      return
    }
    el.style.maxHeight = `${from}px`
    void el.offsetHeight
    el.style.transition =
      'max-height var(--motion-layout-duration) var(--motion-layout), mask-size var(--motion-layout-duration) var(--motion-layout), -webkit-mask-size var(--motion-layout-duration) var(--motion-layout)'
    el.style.maxHeight = `${to}px`
    const handler = (event: TransitionEvent) => {
      if (event.target !== el || event.propertyName !== 'max-height') return
      el.style.maxHeight = el.style.overflow = el.style.transition = ''
      el.removeEventListener('transitionend', handler)
      pendingHandler = null
    }
    pendingHandler = handler as () => void
    el.addEventListener('transitionend', handler)
  }

  return {
    isCollapsed: isCollapsed as Ref<boolean>,
    toggle,
  }
}
