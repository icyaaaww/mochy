<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { springDriver } from '@/shared/motion/springAnimate'

const props = defineProps<{ path: string; label: string }>()
const nav = ref<HTMLElement>()
const viewport = ref<HTMLElement>()
const trail = ref<{ $el: HTMLElement }>()
let followEnd = true
let resize: ResizeObserver | undefined

const showEnd = () => {
  const el = nav.value
  if (el && followEnd) el.scrollLeft = el.scrollWidth
}

// Native scrollLeft clamps to the current overflow. Move the visible edge
// and the trail separately so the copy button never hits that clamp.
const paint = ({ visible = 0, scroll = 0 }) => {
  const clip = viewport.value
  const row = trail.value?.$el
  if (!clip || !row) return
  clip.style.width = `${visible}px`
  row.style.transform = `translateX(${-scroll}px)`
}
const settle = () => {
  viewport.value?.style.removeProperty('width')
  trail.value?.$el.style.removeProperty('transform')
  showEnd()
}
const motion = springDriver(paint, { from: {}, motion: 'layout', onRest: settle })

const moveToEnd = () => {
  const el = nav.value
  const clip = viewport.value
  const row = trail.value?.$el
  const copy = el?.lastElementChild
  if (!el || !clip || !row || !copy) return
  if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
    motion.stop()
    settle()
    return
  }
  const width = row.getBoundingClientRect().width
  const bounds = clip.getBoundingClientRect()
  const reserved = copy.getBoundingClientRect().right - bounds.right
  const visible = Math.min(width, Math.max(0, el.clientWidth - reserved))
  const start = { visible: bounds.width - el.scrollLeft, scroll: el.scrollLeft }
  if (!motion.running) {
    paint(start)
    el.scrollLeft = 0
  }
  motion.to({ visible, scroll: width - visible }, start)
}

const trackScroll = () => {
  const el = nav.value
  if (el && !motion.running) followEnd = el.scrollWidth - el.scrollLeft - el.clientWidth <= 1
}

// Save every departing segment's position before any sibling leaves the row.
const positions = new WeakMap<Element, number>()
const pinLeavingCrumb = (el: Element) => {
  const segment = el as HTMLElement
  segment.style.left = `${positions.get(el) ?? segment.offsetLeft}px`
  segment.inert = true
}
watch(
  () => props.path,
  () => {
    const row = trail.value?.$el
    const clip = viewport.value
    if (!row || !clip) return
    for (const child of row.children) positions.set(child, (child as HTMLElement).offsetLeft)
    clip.style.width = `${clip.getBoundingClientRect().width}px`
  }
)
watch(
  () => props.path,
  () => {
    followEnd = true
    moveToEnd()
  },
  { flush: 'post' }
)

onMounted(() => {
  showEnd()
  resize = new ResizeObserver(() => {
    if (motion.running) moveToEnd()
    else showEnd()
  })
  if (nav.value) resize.observe(nav.value)
})
onBeforeUnmount(() => {
  resize?.disconnect()
  motion.stop()
})
</script>
<template>
  <nav
    ref="nav"
    class="breadcrumbs flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto"
    :aria-label="label"
    @scroll.passive="trackScroll"
  >
    <div ref="viewport" class="shrink-0 overflow-clip">
      <TransitionGroup
        ref="trail"
        tag="div"
        name="crumb"
        class="relative flex w-max items-center gap-0.5"
        @before-leave="pinLeavingCrumb"
      >
        <slot />
      </TransitionGroup>
    </div>
    <slot name="copy" />
  </nav>
</template>
<style scoped>
@media (prefers-reduced-motion: no-preference) {
  .breadcrumbs :deep(.crumb-enter-active),
  .breadcrumbs :deep(.crumb-leave-active) {
    transition:
      transform var(--motion-layout-duration) var(--motion-layout),
      opacity var(--motion-fade-duration) var(--motion-fade);
  }
  .breadcrumbs :deep(.crumb-enter-from),
  .breadcrumbs :deep(.crumb-leave-to) {
    opacity: 0;
    transform: translateX(24px);
  }
  .breadcrumbs :deep(.crumb-leave-active) {
    position: absolute;
    pointer-events: none;
  }
  .breadcrumbs :deep(button) {
    transition: color var(--motion-fade-duration) var(--motion-fade);
  }
}

.breadcrumbs {
  scrollbar-width: none;
  overflow-anchor: none;
}

.breadcrumbs::-webkit-scrollbar {
  display: none;
}
</style>
