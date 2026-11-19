<script setup lang="ts">
import { useAttrs } from 'vue'

defineOptions({ inheritAttrs: false })
withDefaults(defineProps<{ size?: number | string; color?: string; filled?: boolean }>(), {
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
    :color="color"
    :aria-hidden="attrs['aria-label'] || attrs['aria-labelledby'] ? undefined : true"
    v-bind="attrs"
    class="app-icon app-icon-message-square"
    data-icon="message-square"
    data-icon-library="mingcute"
  >
    <!-- Preserve the circular body; move both states up 0.5 in the 24px viewBox. -->
    <g transform="translate(0 -0.5)">
      <path
        v-if="filled"
        fill="currentColor"
        fill-rule="evenodd"
        stroke="currentColor"
        stroke-width="1.5"
        stroke-linecap="round"
        stroke-linejoin="round"
        d="M3.25 21.75H12a9.75 9.75 0 1 0-9.75-9.75v8.75a1 1 0 0 0 1 1ZM8.75 9.5h6.5a1.5 1.5 0 0 1 0 3h-6.5a1.5 1.5 0 0 1 0-3ZM8.75 13.5H12a1.5 1.5 0 0 1 0 3H8.75a1.5 1.5 0 0 1 0-3Z"
      />
      <path
        v-else
        stroke="currentColor"
        stroke-width="1.5"
        stroke-linecap="round"
        stroke-linejoin="round"
        d="M8.75 11h6.5m-6.5 4H12m-8.75 6.75H12a9.75 9.75 0 1 0-9.75-9.75v8.75a1 1 0 0 0 1 1"
      />
    </g>
  </svg>
</template>
