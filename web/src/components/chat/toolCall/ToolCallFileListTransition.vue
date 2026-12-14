<script setup lang="ts">
import { computed, onBeforeUpdate } from 'vue'

const DEFAULT_STAGGER_STEP_MS = 30
const DEFAULT_STAGGER_MAX_MS = 220

const props = withDefaults(
  defineProps<{
    isRunning?: boolean
    animate?: boolean | null
    appear?: boolean
    tag?: string
    stagger?: boolean
    staggerBaseMs?: number
    staggerStepMs?: number
    staggerMaxMs?: number
  }>(),
  {
    animate: null,
    tag: 'div',
    stagger: true,
    staggerBaseMs: 0,
    staggerStepMs: DEFAULT_STAGGER_STEP_MS,
    staggerMaxMs: DEFAULT_STAGGER_MAX_MS,
  }
)

const emit = defineEmits<{ settled: [] }>()

const shouldAnimate = computed(() => props.animate ?? (!!props.isRunning || props.appear))
const shouldAppear = computed(() => shouldAnimate.value && props.appear)

let enterIndex = 0

const resetEnterSequence = () => {
  enterIndex = 0
}

const clearEnterDelay = (el: Element) => {
  const element = el as HTMLElement
  element.style.removeProperty('--tool-file-slide-delay')
  delete element.dataset.toolFileStaggerIndex
  delete element.dataset.toolFileStaggerDelay
}

const setEnterDelay = (el: Element) => {
  clearEnterDelay(el)
  if (!shouldAnimate.value || !props.stagger) return

  const index = enterIndex
  enterIndex += 1

  const base = Math.max(0, props.staggerBaseMs)
  const step = Math.max(0, props.staggerStepMs)
  const max = Math.max(0, props.staggerMaxMs)
  const delay = base + Math.min(index * step, max)
  const element = el as HTMLElement

  element.style.setProperty('--tool-file-slide-delay', `${delay}ms`)
  element.dataset.toolFileStaggerIndex = String(index)
  element.dataset.toolFileStaggerDelay = `${delay}ms`
}

// Rows still entering; the list has settled once the last of them has.
let entering = 0
const beforeEnter = (el: Element) => {
  setEnterDelay(el)
  if (shouldAnimate.value) entering++
}
const enterEnded = (el: Element) => {
  clearEnterDelay(el)
  if (entering > 0 && --entering === 0) emit('settled')
}
// An outgoing row fades over its place without holding it (it keeps its width out
// of flow); the rows below glide up into the room (the move transition).
const beforeLeave = (el: Element) => {
  if (!shouldAnimate.value) return
  const row = el as HTMLElement
  row.style.width = `${row.offsetWidth}px`
}
const afterLeave = (el: Element) => {
  ;(el as HTMLElement).style.width = ''
}

onBeforeUpdate(resetEnterSequence)
</script>

<template>
  <TransitionGroup
    name="tool-file-slide"
    :css="shouldAnimate"
    :appear="shouldAppear"
    :tag="tag"
    data-tool-call-file-list
    :data-streaming="isRunning ? 'true' : 'false'"
    :data-animate="shouldAnimate ? 'true' : 'false'"
    :data-appear="shouldAppear ? 'true' : 'false'"
    @before-enter="beforeEnter"
    @after-enter="enterEnded"
    @enter-cancelled="enterEnded"
    @before-leave="beforeLeave"
    @after-leave="afterLeave"
    @leave-cancelled="afterLeave"
  >
    <slot />
  </TransitionGroup>
</template>

<style>
.tool-file-slide-enter-active,
.tool-file-slide-leave-active {
  transition:
    opacity var(--motion-fade-duration) var(--motion-fade),
    transform var(--motion-fade-duration) var(--motion-fade);
}
.tool-file-slide-enter-active {
  transition-delay: var(--tool-file-slide-delay, 0ms);
}
.tool-file-slide-leave-active {
  position: absolute;
  pointer-events: none;
}
.tool-file-slide-move {
  transition: transform var(--motion-layout-duration) var(--motion-layout);
}

.tool-file-slide-enter-from,
.tool-file-slide-leave-to {
  opacity: 0;
  transform: translateX(-10px);
}

.tool-file-slide-enter-to,
.tool-file-slide-leave-from {
  opacity: 1;
  transform: translateX(0);
}
@media (prefers-reduced-motion: reduce) {
  .tool-file-slide-enter-active,
  .tool-file-slide-leave-active,
  .tool-file-slide-move {
    transition: none;
    transition-delay: 0ms;
  }
}
</style>
