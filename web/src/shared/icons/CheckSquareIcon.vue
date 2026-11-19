<script setup lang="ts">
import { useAttrs } from 'vue'

// Hugeicons square-check-big's box, open at the top-right corner. The slot draws the pieces
// that animate: the corner closing the box, and the mark through the gap.

defineOptions({ inheritAttrs: false })
withDefaults(defineProps<{ size?: number | string; color?: string }>(), {
  size: 24,
  color: 'currentColor',
})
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
    stroke-width="1.5"
    stroke-linecap="round"
    stroke-linejoin="round"
    :color="color"
    :aria-hidden="attrs['aria-label'] || attrs['aria-labelledby'] ? undefined : true"
    v-bind="attrs"
    class="app-icon app-icon-check-square"
    data-icon="check-square"
    data-icon-library="hugeicons"
  >
    <path
      d="M15 2.5H12C7.52166 2.5 5.28249 2.5 3.89124 3.89124C2.5 5.28249 2.5 7.52166 2.5 12C2.5 16.4783 2.5 18.7175 3.89124 20.1088C5.28249 21.5 7.52166 21.5 12 21.5C16.4783 21.5 18.7175 21.5 20.1088 20.1088C21.5 18.7175 21.5 16.4783 21.5 12V10"
    />
    <slot />
  </svg>
</template>
