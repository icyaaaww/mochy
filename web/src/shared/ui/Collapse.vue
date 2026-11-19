<script setup lang="ts" generic="T">
import { onBeforeUnmount, ref, shallowRef, watch } from 'vue'

/**
 * A disclosure: its content opens and closes on the layout spring (grid rows
 * 0fr ⇄ 1fr), clipped as it goes, and is inert while closed.
 *  - `lazy`: the content exists only while open, and stays mounted until the close
 *    has run (its transitionend), so closing mirrors opening. Each disclosure keeps
 *    its own, so one closing while another opens keeps its content too.
 *  - `hold`: the data the content shows. While closing, the content keeps the value
 *    it had when last open (a form closing as another opens keeps its own data).
 *  - `reveal`: while opening, keep it in view as it grows (nearest scroll, each frame),
 *    so a form opening at the bottom of a list brings its buttons along.
 */
const props = defineProps<{ open: boolean; lazy?: boolean; hold?: T; reveal?: boolean }>()
defineSlots<{ default(props: { held: T }): unknown }>()

const root = ref<HTMLElement>()
const mounted = ref(props.open)
const held = shallowRef(props.hold as T)
watch(
  () => [props.open, props.hold] as const,
  ([open, hold]) => {
    if (open) held.value = hold as T
  }
)

// The rows transition is running (none under reduced motion, or while not rendered).
const moving = (el: HTMLElement) =>
  el
    .getAnimations?.()
    .some((a) => (a as CSSTransition).transitionProperty === 'grid-template-rows') ?? false

let follow: ResizeObserver | undefined
const stopFollow = () => {
  follow?.disconnect()
  follow = undefined
}
const startFollow = (el: HTMLElement) => {
  stopFollow()
  if (!moving(el) || typeof ResizeObserver !== 'function') {
    el.scrollIntoView?.({ block: 'nearest' })
    return
  }
  follow = new ResizeObserver(() => el.scrollIntoView({ block: 'nearest' }))
  follow.observe(el)
}

watch(
  () => props.open,
  (open) => {
    const el = root.value
    if (open) {
      mounted.value = true
      if (props.reveal && el) startFollow(el)
      return
    }
    stopFollow()
    if (!el || !moving(el)) mounted.value = false
  },
  { flush: 'post' }
)

// A reversal replaces the running transition (cancelled, not ended): only an end
// settles it.
const settle = (event: TransitionEvent) => {
  if (event.propertyName !== 'grid-template-rows') return
  if (props.open) stopFollow()
  else mounted.value = false
}
onBeforeUnmount(stopFollow)
</script>

<template>
  <div
    ref="root"
    class="grid transition-[grid-template-rows] ease-layout duration-(--motion-layout-duration) motion-reduce:transition-none"
    :class="open ? 'grid-rows-[1fr]' : 'grid-rows-[0fr]'"
    :inert="!open || undefined"
    @transitionend.self="settle"
  >
    <div class="min-h-0 overflow-hidden">
      <slot v-if="!lazy || open || mounted" :held="held" />
    </div>
  </div>
</template>
