<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Cursor02Icon } from '@hugeicons/core-free-icons'

// An agent's pointer on the map: Hugeicons' rounded cursor, filled, with a tag under
// its tip. Its box's top-left corner is the tip. `rocking`: it is moving as it
// writes, and the arrow's shaft rocks about its tip; the tag stays still. Told to
// stop, it eases back upright from wherever the rock is.
const props = defineProps<{ rocking?: boolean }>()
const outline = Cursor02Icon.map(([, attrs]) => attrs.d as string)

const ROCK = [
  { transform: 'rotate(0deg)', offset: 0 },
  { transform: 'rotate(-7deg)', offset: 0.2 },
  { transform: 'rotate(5deg)', offset: 0.45 },
  { transform: 'rotate(-4deg)', offset: 0.65 },
  { transform: 'rotate(6deg)', offset: 0.85 },
  { transform: 'rotate(0deg)', offset: 1 },
]
const arrow = ref<SVGSVGElement>()
let rock: Animation | undefined
const reducedMotion = () => matchMedia('(prefers-reduced-motion: reduce)').matches
function sync() {
  const el = arrow.value
  if (!el?.animate) return
  if (props.rocking && !rock && !reducedMotion()) {
    rock = el.animate(ROCK, { duration: 900, easing: 'ease-in-out', iterations: Infinity })
  } else if (!props.rocking && rock) {
    const from = getComputedStyle(el).transform
    rock.cancel()
    rock = undefined
    if (from && from !== 'none')
      el.animate([{ transform: from }, { transform: 'none' }], {
        duration: 200,
        easing: 'cubic-bezier(0.2, 0, 0, 1)',
      })
  }
}
watch(() => props.rocking, sync)
onMounted(sync)
onBeforeUnmount(() => rock?.cancel())
</script>

<template>
  <span class="map-pointer" aria-hidden="true">
    <svg ref="arrow" class="map-pointer-arrow" viewBox="3 3 18.6 18.6">
      <path v-for="d in outline" :key="d" :d="d" />
    </svg>
    <span class="map-pointer-tag"><i /><i /></span>
  </span>
</template>

<style scoped>
.map-pointer {
  position: absolute;
  top: 0;
  left: 0;
  width: 0;
  height: 0;
  color: hsl(var(--primary));
  pointer-events: none;
}
.map-pointer-arrow {
  position: absolute;
  top: 0;
  left: 0;
  width: 16px;
  height: 16px;
  overflow: visible;
  transform-origin: 0 0;
}
.map-pointer-arrow path {
  fill: currentColor;
  stroke: currentColor;
  stroke-width: 1.5;
  stroke-linejoin: round;
}
.map-pointer-tag {
  position: absolute;
  top: 11px;
  left: 12px;
  display: flex;
  gap: 4.5px;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 15px;
  border-radius: 999px;
  background: currentColor;
}
.map-pointer-tag i {
  width: 3.5px;
  height: 3.5px;
  border-radius: 50%;
  background: #fff;
}
</style>
