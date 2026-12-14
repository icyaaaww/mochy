import { computed, ref, toValue, watch, type MaybeRefOrGetter } from 'vue'

interface ToolCallFileListAnimationOptions {
  itemCount: MaybeRefOrGetter<number>
  isRunning?: MaybeRefOrGetter<boolean | undefined>
  appear?: MaybeRefOrGetter<boolean | undefined>
}

/**
 * A list's first rows arriving play their staggered entrance even when the list is
 * not streaming; that window ends once those rows have entered (`settled`, from
 * ToolCallFileListTransition), however long their stagger takes.
 */
export function useToolCallFileListAnimation(options: ToolCallFileListAnimationOptions) {
  const transientAppear = ref(false)

  watch(
    () => Math.max(0, toValue(options.itemCount)),
    (count, previousCount) => {
      if (count === 0) transientAppear.value = false
      else if (previousCount === 0) transientAppear.value = true
    }
  )

  const shouldAnimate = computed(
    () => !!toValue(options.isRunning) || transientAppear.value || !!toValue(options.appear)
  )
  const shouldAppear = computed(() => transientAppear.value || !!toValue(options.appear))

  return {
    shouldAnimate,
    shouldAppear,
    settled: () => {
      transientAppear.value = false
    },
  }
}
