<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useMediaQuery } from '@/shared/composables/useMediaQuery'

const props = defineProps<{ value: string }>()
const reducedMotion = useMediaQuery('(prefers-reduced-motion: reduce)')
const measure = ref<HTMLElement | null>(null)
const current = ref(props.value)
const incoming = ref<string | null>(null)
const width = ref<number>()
const version = ref(0)
let disposed = false
let starting = false
let observer: ResizeObserver | undefined
let fallback: ReturnType<typeof setTimeout> | undefined

function measureWidth() {
  const node = measure.value
  if (node) width.value = parseFloat(getComputedStyle(node).width) || node.offsetWidth
}

function settle() {
  clearTimeout(fallback)
  if (incoming.value !== null) current.value = incoming.value
  incoming.value = null
  void advance()
}

// Finish an in-flight reel before taking the latest value, just like tool count
// flips. Rapid reconnect/recovery changes never reset a half-visible word.
async function advance() {
  if (disposed || starting || incoming.value !== null || current.value === props.value) return
  starting = true
  await nextTick()
  starting = false
  if (disposed || current.value === props.value) return
  if (reducedMotion.value) {
    current.value = props.value
    measureWidth()
    return
  }
  incoming.value = props.value
  version.value++
  measureWidth()
  // animationend is authoritative; the fallback handles detached/throttled views.
  fallback = setTimeout(settle, 450)
}
watch(
  () => props.value,
  () => void advance()
)
watch(reducedMotion, (reduce) => {
  if (!reduce) return
  clearTimeout(fallback)
  incoming.value = null
  current.value = props.value
  measureWidth()
})
onMounted(() => {
  measureWidth()
  observer = new ResizeObserver(() => {
    if (incoming.value === null && current.value === props.value) measureWidth()
  })
  if (measure.value) observer.observe(measure.value)
})
onBeforeUnmount(() => {
  disposed = true
  clearTimeout(fallback)
  observer?.disconnect()
})
</script>

<template>
  <span
    class="run-verb-reel"
    :style="width === undefined ? undefined : { width: `${width}px` }"
    :data-current="current"
    :data-incoming="incoming"
  >
    <!-- Only the requested word is measured; no longest-word spacer participates in layout. -->
    <span ref="measure" class="run-verb-measure" aria-hidden="true">{{ value }}</span>
    <span
      :key="version"
      class="run-verb-track"
      :class="{ 'is-flipping': incoming !== null }"
      @animationend.self="settle"
    >
      <span v-if="incoming !== null" class="run-verb-word run-verb-next">{{ incoming }}</span>
      <span class="run-verb-word">{{ current }}</span>
    </span>
  </span>
</template>

<style scoped>
.run-verb-reel {
  position: relative;
  display: inline-block;
  flex-shrink: 0;
  height: 1.5em;
  line-height: 1.5;
  overflow: hidden;
  white-space: nowrap;
  vertical-align: bottom;
  transition: width var(--motion-layout-duration) var(--motion-layout);
}
.run-verb-measure {
  display: inline-block;
  width: max-content;
  visibility: hidden;
}
.run-verb-track {
  position: absolute;
  inset: 0;
}
.run-verb-word {
  position: absolute;
  top: 0;
  right: 0;
}
.run-verb-next {
  transform: translate3d(0, -100%, 0);
}
.run-verb-track.is-flipping {
  animation: run-verb-reel var(--motion-layout-duration) var(--motion-layout) both;
}
@keyframes run-verb-reel {
  from {
    transform: translate3d(0, 0, 0);
  }
  to {
    transform: translate3d(0, 100%, 0);
  }
}
@media (prefers-reduced-motion: reduce) {
  .run-verb-reel {
    transition: none;
  }
  .run-verb-track.is-flipping {
    animation: none;
  }
}
</style>
