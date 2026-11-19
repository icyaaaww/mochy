<script setup lang="ts">
import { computed, getCurrentInstance, onMounted, onUnmounted, ref, watch } from 'vue'
import { useToolDetailsMotion } from './useToolDetailsMotion'

const props = defineProps<{ flow?: boolean; contentKey?: unknown }>()
const emit = defineEmits<{ afterLeave: [] }>()
// Keep one Transition and one mounted content node across preference changes.
const useFlow = ref(props.flow === true)
const flowMotion = useToolDetailsMotion({ flow: () => useFlow.value })
watch(
  () => props.flow,
  (value) => {
    if (value) useFlow.value = true
  }
)
const instance = getCurrentInstance()
watch(
  () => props.contentKey,
  () => {
    const element = instance?.subTree.el
    if (useFlow.value && element instanceof HTMLElement) flowMotion.resize(element)
  },
  { flush: 'pre' }
)
// Details shown on first render never run an enter hook; track their painted height too.
onMounted(() => {
  const element = instance?.subTree.el
  if (element instanceof HTMLElement) flowMotion.track(element)
})
const transitionProps = computed(() =>
  useFlow.value
    ? {
        css: false,
        onBeforeEnter: flowMotion.beforeEnter,
        onBeforeLeave: flowMotion.beforeLeave,
        onEnter: flowMotion.enter,
        onLeave: flowMotion.leave,
        onEnterCancelled: flowMotion.cancel,
        onLeaveCancelled: flowMotion.cancel,
        onAfterLeave: () => emit('afterLeave'),
      }
    : {
        name: 'tool-details',
        onBeforeLeave: retainContent,
        onAfterLeave: (el: Element) => {
          restore(el)
          emit('afterLeave')
        },
        onLeaveCancelled: restore,
      }
)

const restores = new Map<HTMLElement, () => void>()
function restore(element: Element) {
  const el = element as HTMLElement
  restores.get(el)?.()
  restores.delete(el)
}
function retainContent(element: Element) {
  const el = element as HTMLElement
  restore(el)
  const width = el.getBoundingClientRect().width
  const saved = {
    position: el.style.position,
    width: el.style.width,
    boxSizing: el.style.boxSizing,
  }
  const inert = el.inert
  restores.set(el, () => {
    Object.assign(el.style, saved)
    el.inert = inert
    delete el.dataset.toolDetailsLeaving
  })
  // Measure the collapsed shell without removing the outgoing text from paint.
  // The bubble clips that text as it shrinks; rapid reopening restores normal flow.
  el.dataset.toolDetailsLeaving = 'true'
  el.inert = true
  Object.assign(el.style, { position: 'absolute', width: `${width}px`, boxSizing: 'border-box' })
}
onUnmounted(() => {
  for (const el of restores.keys()) restore(el)
})
</script>

<template>
  <Transition v-bind="transitionProps"><slot /></Transition>
</template>

<style>
.tool-details-leave-active {
  transition: opacity var(--motion-fade-duration) var(--motion-fade);
  pointer-events: none;
}
.tool-details-leave-to {
  opacity: 0;
}
.ai-bubble:has(.tool-details-leave-active) {
  overflow: clip;
}
@media (prefers-reduced-motion: reduce) {
  .tool-details-leave-active {
    transition: none;
  }
}
</style>
