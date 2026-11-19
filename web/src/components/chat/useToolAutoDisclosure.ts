import { computed, inject, ref, watch, type InjectionKey, type Ref } from 'vue'
import { useRetainedRef } from './retainedState'

export type ToolAutoDetails = 'expanded' | 'collapsed' | undefined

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
  const toggle = () => {
    if (mode() !== 'expanded') expanded.value = !expanded.value
  }
  const afterLeave = () => {
    if (!visible.value) liveContent.value = false
  }
  return { expanded, visible, toggle, managed, liveContent, afterLeave }
}
