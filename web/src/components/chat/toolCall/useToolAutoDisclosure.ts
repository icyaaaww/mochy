import {
  computed,
  inject,
  provide,
  ref,
  watch,
  type ComputedRef,
  type InjectionKey,
  type Ref,
} from 'vue'
import { getActivePinia } from 'pinia'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { useRetainedRef } from '../retainedState'

export type ToolAutoDetails = 'expanded' | 'collapsed' | undefined

const innerFoldOpeningKey: InjectionKey<Ref<number>> = Symbol('innerFoldOpening')
const innerFoldExpandKey: InjectionKey<ComputedRef<boolean>> = Symbol('innerFoldExpand')

/** Expands new inner folds and hides their toggles (share export). */
export function provideToolInnerFoldExpand(expand: () => boolean): void {
  provide(innerFoldExpandKey, computed(expand))
}

/** Whether an ancestor (share export) forces new inner folds open. */
export function useToolInnerFoldForceOpen(): ComputedRef<boolean> {
  const inherited = inject(innerFoldExpandKey, null)
  return computed(() => !!inherited?.value)
}

/**
 * A long input or output inside a tool's details: folded or not, as the reader left it
 * within this opening of the details. A new opening can only fold it again (when folded
 * is where it starts), never open it: the details opening, by the stream or by the
 * reader, never opens what is inside.
 */
export function useInnerFold(name: string, initial?: () => boolean): Ref<boolean> {
  // Where it starts is the reader's 次要长内容 setting (folded unless 始终展开),
  // unless a caller fixes its own starting state.
  const initialOpen = () => {
    if (initial) return initial()
    if (!getActivePinia()) return false
    return !usePreferenceStore().secondaryLongContentAutoCollapse
  }
  const opening = inject(innerFoldOpeningKey, ref(0))
  const kept = useRetainedRef(`inner:${name}`, () => ({
    opening: opening.value,
    open: initialOpen(),
  }))
  return computed({
    get: () =>
      kept.value.opening === opening.value ? kept.value.open : kept.value.open && initialOpen(),
    set: (open: boolean) => (kept.value = { opening: opening.value, open }),
  })
}

/** True while the card's bubble plays its entrance: details open once it has landed. */
export const toolBubbleEnteringKey: InjectionKey<Ref<boolean>> = Symbol('toolBubbleEntering')

/**
 * Automatic expansion owns the active tail; after it ends, manual reopening still works.
 * The reader's choice survives a remount of the row (see retainedState).
 */
export function useToolAutoDisclosure(mode: () => ToolAutoDetails, expandedByDefault = false) {
  const settle = (next: ToolAutoDetails) => (next === undefined ? expandedByDefault : false)
  const retained = <T>(name: string, initial: () => T) => useRetainedRef(`details:${name}`, initial)
  const expanded = retained('expanded', () => settle(mode()))
  const managed = retained('managed', () => mode() !== undefined)
  // The mode the retained state last followed: a change while unmounted applies on return.
  const followed = retained<ToolAutoDetails>('mode', mode)
  // Only a mounted fold can still be leaving, so this never outlives a remount.
  const liveContent = ref(mode() === 'expanded')
  const follow = (next: ToolAutoDetails) => {
    followed.value = next
    expanded.value = settle(next)
    if (next !== undefined) managed.value = true
  }
  if (followed.value !== mode()) follow(mode())
  watch(
    mode,
    (next) => {
      follow(next)
      if (next === 'expanded') liveContent.value = true
    },
    { flush: 'sync' }
  )
  const entering = inject(toolBubbleEnteringKey, ref(false))
  // Opening on its own while the card still pops in would be two motions on one surface.
  const visible = computed(() => (mode() === 'expanded' && !entering.value) || expanded.value)
  // Each time the details come into view counts one opening, before they render: a fold
  // inside goes back to folded on the next one (useInnerFold). Kept with the row, so a
  // card folded while scrolled away still counts its next opening.
  const openings = retained('openings', () => 0)
  const wasShown = retained('was-shown', () => false)
  watch(
    visible,
    (shown) => {
      if (shown && !wasShown.value) openings.value++
      wasShown.value = shown
    },
    { immediate: true, flush: 'sync' }
  )
  provide(innerFoldOpeningKey, openings)
  const toggle = () => {
    if (mode() !== 'expanded') expanded.value = !expanded.value
  }
  const afterLeave = () => {
    if (!visible.value) liveContent.value = false
  }
  return { expanded, visible, toggle, managed, liveContent, afterLeave }
}
