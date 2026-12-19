<script setup lang="ts">
import { useAttrs } from 'vue'

// Hugeicons Tick02Icon path with optional stroke-draw + pop settle for live completions.
defineOptions({ inheritAttrs: false })

withDefaults(
  defineProps<{
    animate?: boolean
    size?: number | string
    color?: string
    strokeWidth?: number | string
  }>(),
  {
    animate: false,
    size: 24,
    color: 'currentColor',
    strokeWidth: 1.5,
  }
)

const attrs = useAttrs()
</script>

<template>
  <svg
    xmlns="http://www.w3.org/2000/svg"
    :width="size"
    :height="size"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    :stroke-width="strokeWidth"
    stroke-linecap="round"
    stroke-linejoin="round"
    :color="color"
    :aria-hidden="attrs['aria-label'] || attrs['aria-labelledby'] ? undefined : true"
    v-bind="attrs"
    :class="['app-icon app-icon-check', animate ? 'animated-check--play' : '']"
    data-icon="check"
    data-icon-library="hugeicons"
  >
    <path class="animated-check__path" d="M5 14L8.5 17.5L19 6.5" pathLength="1" />
  </svg>
</template>

<style scoped>
.animated-check--play {
  animation: animated-check-pop var(--motion-pop-duration) var(--motion-pop) both;
}

.animated-check--play .animated-check__path {
  stroke-dasharray: 1;
  stroke-dashoffset: 1;
  animation: animated-check-draw var(--motion-fade-duration) var(--motion-fade) both;
}

@keyframes animated-check-draw {
  from {
    stroke-dashoffset: 1;
  }
  to {
    stroke-dashoffset: 0;
  }
}

@keyframes animated-check-pop {
  0% {
    transform: scale(0.84);
  }
  100% {
    transform: scale(1);
  }
}

@media (prefers-reduced-motion: reduce) {
  .animated-check--play,
  .animated-check--play .animated-check__path {
    animation: none;
    stroke-dashoffset: 0;
  }
}
</style>
