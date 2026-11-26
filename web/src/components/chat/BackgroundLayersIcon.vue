<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  backgroundLayerPaths,
  backgroundLayerCaps,
  backgroundLayerBody,
  backgroundLayerGap,
} from '@/shared/icons/backgroundLayersArtwork'
import { MOTION } from '@/shared/motion/tokens'

const props = withDefaults(defineProps<{ animated?: boolean }>(), { animated: false })
const [top, middle, bottom] = backgroundLayerPaths
const middleCaps = backgroundLayerCaps(11.7309, 16.4133, 11.0972)
const bottomCaps = backgroundLayerCaps(17.3176, 22, 16.2661)
const middleBody = backgroundLayerBody(middle)
const bottomBody = backgroundLayerBody(bottom)
const middleGap = backgroundLayerGap(top, 6.75, middle)
const bottomGap = backgroundLayerGap(middle, 11.7309, bottom)
const lowerEdges = backgroundLayerGap(bottom, 17.3176, bottom).edges
const phase = ref(0)
const media = window.matchMedia('(prefers-reduced-motion: reduce)')
const numberPattern = /-?\d*\.?\d+/g
const bottomCoordinates = Array.from(bottom.matchAll(numberPattern), (match) => match[0])

function ease(value: number): number {
  if (value <= 0) return 0
  if (value >= 1) return 1
  let t = value
  for (let i = 0; i < 5; i++) {
    t -= (0.6 * t * (1 - t) + t ** 3 - value) / (0.6 - 1.2 * t + 3 * t ** 2)
    t = Math.max(0, Math.min(1, t))
  }
  return 2.25 * t * (1 - t) ** 2 + 3 * t ** 2 * (1 - t) + t ** 3
}

const geometry = computed(() => {
  const shift = ease((phase.value - 0.34) / 0.3)
  const enter = ease((phase.value - 0.64) / 0.14)
  const scale = 1 + ((16.4133 - 11.7309) / 4.75 - 1) * shift
  let coordinate = 0
  const movingMiddle =
    shift === 0
      ? middle
      : shift === 1
        ? bottom
        : middle.replace(numberPattern, (value) => {
            const start = Number(value)
            return String(
              Number((start + (Number(bottomCoordinates[coordinate++]) - start) * shift).toFixed(6))
            )
          })
  const shiftedEdges = bottomGap.edges.map(
    (edge, i) =>
      edge.map((point, j) => {
        const target = lowerEdges[i]?.[j] as [number, number]
        return [
          point[0] + (target[0] - point[0]) * shift,
          point[1] + (target[1] - point[1]) * shift,
        ] as [number, number]
      }) as [[number, number], [number, number]]
  )
  const incomingEdges = middleGap.edges.map(
    (edge) =>
      edge.map((point) => [point[0], point[1] - 10.5 * (1 - enter)] as [number, number]) as [
        [number, number],
        [number, number],
      ]
  )
  const outgoingCovered = (point: [number, number]) =>
    bottomGap.covered(point, shiftedEdges, -6 * shift, 6 * shift)
  const incomingCovered = (point: [number, number]) => middleGap.covered(point, incomingEdges)
  const outgoingBody: [number, number] = shift === 0 ? [0, 1] : bottomBody(outgoingCovered)
  const incomingBody: [number, number] = enter === 1 ? [0, 1] : middleBody(incomingCovered)
  return {
    shift,
    enter,
    movingMiddle,
    topTransform: `translate(0 ${11.7309 * shift + 6.75 * (1 - shift) - 6.75 * scale}) scale(1 ${scale})`,
    outgoingTransform: `translate(${-6 * shift} ${6 * shift})`,
    incomingTransform: `translate(0 ${-10.5 * (1 - enter)})`,
    outgoingBody,
    incomingBody,
    outgoingCaps: bottomCaps.map((cap) => (shift === 0 ? 0 : cap.visibleUntil(outgoingCovered))),
    incomingCaps: middleCaps.map((cap) => (enter === 1 ? 0 : cap.visibleUntil(incomingCovered))),
  }
})

let frame = 0
let start = 0
let stopAt = 0
let stopFrom = 0
function tick(now: number) {
  if (props.animated) {
    if (!start) start = now - phase.value * 1800
    phase.value = ((now - start) % 1800) / 1800
    stopAt = 0
  } else {
    if (!stopAt) {
      stopAt = now
      stopFrom = phase.value
    }
    const progress = Math.min(1, (now - stopAt) / MOTION.fade.duration)
    phase.value = stopFrom + (1 - stopFrom) * ease(progress)
    if (progress === 1) {
      phase.value = 0
      frame = 0
      return
    }
  }
  frame = requestAnimationFrame(tick)
}
function syncMotion() {
  if (media.matches || (!props.animated && (phase.value <= 0.34 || phase.value >= 0.78))) {
    cancelAnimationFrame(frame)
    frame = 0
    phase.value = 0
  } else if (props.animated && !frame) {
    start = 0
    frame = requestAnimationFrame(tick)
  } else if (!props.animated) {
    start = 0
    stopAt = 0
  }
}
watch(() => props.animated, syncMotion)
onMounted(() => {
  media.addEventListener('change', syncMotion)
  syncMotion()
})
onBeforeUnmount(() => {
  cancelAnimationFrame(frame)
  media.removeEventListener('change', syncMotion)
})
</script>

<template>
  <svg
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="1.5"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
    class="background-layers-icon"
    :class="{ 'background-layers-icon--animated': animated }"
  >
    <g :transform="geometry.outgoingTransform" :opacity="1 - geometry.shift">
      <template v-for="(cap, index) in bottomCaps" :key="index">
        <path
          v-if="geometry.outgoingCaps[index]! > 0"
          :d="cap.d"
          pathLength="1"
          :stroke-dasharray="`${geometry.outgoingCaps[index]} 2`"
        />
      </template>
      <path
        :d="bottom"
        pathLength="1"
        :stroke-dasharray="
          geometry.outgoingBody[0] === 0 && geometry.outgoingBody[1] === 1
            ? undefined
            : `${geometry.outgoingBody[1] - geometry.outgoingBody[0]} 2`
        "
        :stroke-dashoffset="geometry.outgoingBody[0] === 0 ? undefined : -geometry.outgoingBody[0]"
      />
    </g>
    <path :d="geometry.movingMiddle" />
    <path v-if="geometry.shift < 1" :d="top" :transform="geometry.topTransform" />
    <g v-else>
      <template v-for="(cap, index) in middleCaps" :key="index">
        <path
          v-if="geometry.incomingCaps[index]! > 0"
          :d="cap.d"
          pathLength="1"
          :stroke-dasharray="`${geometry.incomingCaps[index]} 2`"
        />
      </template>
      <path
        :d="middle"
        pathLength="1"
        :stroke-dasharray="
          geometry.incomingBody[0] === 0 && geometry.incomingBody[1] === 1
            ? undefined
            : `${geometry.incomingBody[1] - geometry.incomingBody[0]} 2`
        "
        :stroke-dashoffset="geometry.incomingBody[0] === 0 ? undefined : -geometry.incomingBody[0]"
      />
    </g>
    <path :d="top" :transform="geometry.incomingTransform" :opacity="geometry.enter" />
  </svg>
</template>

<style>
.background-layers-icon {
  display: block;
  width: 14px;
  height: 14px;
  flex: none;
  overflow: visible;
  filter: drop-shadow(0 0 1.5px var(--lamp-run-glow));
}
/* Forced colours keep a filter's colour: drop the run glow so it does not tint the icon there. */
@media (forced-colors: active) {
  .background-layers-icon {
    filter: none;
  }
}
</style>
