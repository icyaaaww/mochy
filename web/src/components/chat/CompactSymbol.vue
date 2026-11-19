<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { MOTION } from '@/shared/motion/tokens'
import { COMPACT_CYCLE_MS, COMPACT_MOTION, type CompactTrack } from './compactSymbolMotion'

const props = withDefaults(defineProps<{ size?: number; working?: boolean }>(), {
  size: 18,
  working: false,
})

const root = ref<SVGSVGElement>()
let running: Animation[] = []
let reduceMotion: MediaQueryList | null = null

function stop() {
  running.forEach((a) => a.cancel())
  running = []
}

function play() {
  running = parts().flatMap((el) =>
    el.animate
      ? [
          el.animate(COMPACT_MOTION[el.dataset.track as CompactTrack], {
            duration: COMPACT_CYCLE_MS,
            iterations: Infinity,
          }),
        ]
      : []
  )
  syncVisibility()
}

const parts = () => [...(root.value?.querySelectorAll<SVGElement>('[data-track]') ?? [])]

// Ease back from wherever the loop is instead of snapping to the rest pose.
function settle() {
  const poses = parts().map((el) => {
    const style = getComputedStyle(el)
    return [
      el,
      {
        transform: style.transform,
        opacity: style.opacity,
        strokeDashoffset: style.strokeDashoffset,
      },
    ] as const
  })
  stop()
  for (const [el, pose] of poses) {
    if (!el.animate) continue
    const rest = getComputedStyle(el)
    el.animate(
      [
        pose,
        {
          transform: rest.transform,
          opacity: rest.opacity,
          strokeDashoffset: rest.strokeDashoffset,
        },
      ],
      { duration: MOTION.fade.duration, easing: MOTION.fade.easing }
    )
  }
}

function sync() {
  const wanted = props.working && !reduceMotion?.matches
  if (wanted && !running.length) play()
  else if (!wanted && running.length) {
    if (reduceMotion?.matches) stop()
    else settle()
  }
}

function syncVisibility() {
  running.forEach((a) => (document.hidden ? a.pause() : a.play()))
}

onMounted(() => {
  reduceMotion = window.matchMedia?.('(prefers-reduced-motion: reduce)') ?? null
  reduceMotion?.addEventListener?.('change', sync)
  document.addEventListener('visibilitychange', syncVisibility)
  sync()
})
watch(() => props.working, sync)
onBeforeUnmount(() => {
  reduceMotion?.removeEventListener?.('change', sync)
  document.removeEventListener('visibilitychange', syncVisibility)
  stop()
})
</script>

<template>
  <svg
    ref="root"
    xmlns="http://www.w3.org/2000/svg"
    :width="size"
    :height="size"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    :stroke-width="size <= 14 ? 1.8 : 1.5"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
    data-compact-symbol
  >
    <!-- Hugeicons-style brackets around three text lines; the arrow below presses them into the first. -->
    <path
      d="M16 21c.93 0 1.395 0 1.776-.102a3 3 0 0 0 2.122-2.122C20 18.396 20 17.93 20 17V7c0-.93 0-1.395-.102-1.776a3 3 0 0 0-2.122-2.122C17.396 3 16.93 3 16 3M8 21c-.93 0-1.395 0-1.776-.102a3 3 0 0 1-2.122-2.122C4 18.396 4 17.93 4 17V7c0-.93 0-1.395.102-1.776a3 3 0 0 1 2.122-2.122C6.605 3 7.07 3 8 3"
    />
    <path data-track="top" d="M7 7H17" />
    <path data-track="middle" d="M7 10H17" />
    <path
      data-track="bottom"
      pathLength="1"
      stroke-dasharray="1 1"
      stroke-dashoffset="0.3"
      d="M7 13H17"
    />
    <path data-track="arrow" d="M14 18.5s-1.473-2-2-2s-2 2-2 2" />
  </svg>
</template>
