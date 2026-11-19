<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'

const props = defineProps<{ value: string; paused?: boolean }>()
const viewport = ref<HTMLElement | null>(null)
const source = ref<HTMLElement | null>(null)
const textWidth = ref<number>()
const scrolling = ref(false)
let observer: ResizeObserver | undefined
let disposed = false

// The viewport width depends only on the real name, never on the repeated copy.
// Observe its available space too: a longer verb may narrow the name on mobile.
async function measure() {
  if (!source.value || !viewport.value || disposed) return
  textWidth.value = parseFloat(getComputedStyle(source.value).width) || source.value.offsetWidth
  await nextTick()
  if (!viewport.value || disposed) return
  scrolling.value =
    viewport.value.clientWidth > 0 && (textWidth.value ?? 0) > viewport.value.clientWidth + 1
}
const duration = computed(() => `${Math.max(7, (textWidth.value ?? 0) / 24 + 2)}s`)
watch(source, (node, previous) => {
  if (previous) observer?.unobserve(previous)
  if (node) observer?.observe(node)
})
watch(
  () => props.value,
  () => void measure(),
  { flush: 'post' }
)
onMounted(() => {
  void measure()
  observer = new ResizeObserver(() => void measure())
  if (viewport.value) observer.observe(viewport.value)
  if (source.value) observer.observe(source.value)
})
onBeforeUnmount(() => {
  disposed = true
  observer?.disconnect()
})
</script>

<template>
  <span
    ref="viewport"
    class="run-activity-name"
    :class="{ 'is-scrolling': scrolling, 'is-paused': paused }"
    :style="{
      width: textWidth === undefined ? undefined : `${textWidth}px`,
      '--name-scroll-duration': duration,
    }"
    :title="value"
    :aria-label="value"
  >
    <span :key="value" class="run-name-track" aria-hidden="true">
      <span class="run-name-part"
        ><span ref="source" class="run-name-source">{{ value }}</span></span
      >
      <span v-if="scrolling" class="run-name-part">{{ value }}</span>
    </span>
  </span>
</template>

<style scoped>
.run-activity-name {
  display: inline-block;
  min-width: 0;
  max-width: 8em;
  flex-shrink: 1;
  overflow: hidden;
  white-space: nowrap;
  vertical-align: bottom;
}
.run-name-track {
  display: inline-flex;
  width: max-content;
}
.run-name-part,
.run-name-source {
  display: inline-block;
  flex-shrink: 0;
  width: max-content;
}
.is-scrolling .run-name-part {
  padding-right: 1.5em;
}
.is-scrolling .run-name-track {
  animation: run-name-scroll var(--name-scroll-duration) linear infinite;
}
.is-paused .run-name-track {
  animation-play-state: paused;
}
/* Each cycle ends on an identical second copy, so looping never snaps backwards. */
@keyframes run-name-scroll {
  0%,
  10% {
    transform: translateX(0);
  }
  90%,
  100% {
    transform: translateX(-50%);
  }
}
@media (prefers-reduced-motion: reduce) {
  .is-scrolling .run-name-track {
    animation: none;
  }
  .run-activity-name {
    text-overflow: ellipsis;
  }
}
</style>
