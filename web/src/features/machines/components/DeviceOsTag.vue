<template>
  <!-- A device's system at the start of its subtitle: the system's mark, its name and its
       architecture, as a chip that never shrinks, so the hostname after it is what truncates. -->
  <span v-if="label" class="ms-chip inline-flex items-center gap-1">
    <svg
      v-if="mark"
      width="13"
      height="13"
      viewBox="0 0 24 24"
      fill="currentColor"
      aria-hidden="true"
      :data-icon="`os-${mark}`"
    >
      <path
        v-if="mark === 'apple'"
        d="M12.152 6.896c-.948 0-2.415-1.078-3.96-1.04-2.04.027-3.91 1.183-4.961 3.014-2.117 3.675-.546 9.103 1.519 12.09 1.013 1.454 2.208 3.09 3.792 3.039 1.52-.065 2.09-.987 3.935-.987 1.831 0 2.35.987 3.96.948 1.637-.026 2.676-1.48 3.676-2.948 1.156-1.688 1.636-3.325 1.662-3.415-.039-.013-3.182-1.221-3.22-4.857-.026-3.04 2.48-4.494 2.597-4.559-1.429-2.09-3.623-2.324-4.39-2.376-2-.156-3.675 1.09-4.61 1.09zM15.53 3.83c.843-1.012 1.4-2.427 1.245-3.83-1.207.052-2.662.805-3.532 1.818-.78.896-1.454 2.338-1.273 3.714 1.338.104 2.715-.688 3.559-1.701"
      />
      <path
        v-else-if="mark === 'windows'"
        d="M3 3h8v8H3Z M13 3h8v8h-8Z M3 13h8v8H3Z M13 13h8v8h-8Z"
      />
      <template v-else>
        <path
          fill-rule="evenodd"
          d="M12 2.5c-2.9 0-4.6 2.3-4.6 5.4v2.3c0 1.1-.6 2-1.3 3-.9 1.4-1.5 2.8-1.5 4.4 0 2.4 3 3.9 7.4 3.9s7.4-1.5 7.4-3.9c0-1.6-.6-3-1.5-4.4-.7-1-1.3-1.9-1.3-3V7.9c0-3.1-1.7-5.4-4.6-5.4Z M12 11.6c-2 0-3.6 2-3.6 4.4s1.6 4.2 3.6 4.2 3.6-1.8 3.6-4.2-1.6-4.4-3.6-4.4Z M10.4 6.3a.95.95 0 1 0 0 1.9.95.95 0 0 0 0-1.9Z M13.6 6.3a.95.95 0 1 0 0 1.9.95.95 0 0 0 0-1.9Z M10.7 9.1h2.6L12 10.7Z"
        />
        <ellipse cx="8.4" cy="20.9" rx="2.5" ry="1.25" />
        <ellipse cx="15.6" cy="20.9" rx="2.5" ry="1.25" />
      </template></svg
    >{{ label }}
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { platformLabel } from '../utils/platform'

const props = defineProps<{ os: string; arch: string }>()

// A system's mark is brand artwork, not an interface icon, so all three are drawn here as filled
// silhouettes in one 24px frame: the same weight side by side in a list. A system this does not
// know shows its name alone.
const MARKS: Partial<Record<string, 'apple' | 'windows' | 'linux'>> = {
  darwin: 'apple',
  windows: 'windows',
  linux: 'linux',
}
const mark = computed(() => MARKS[props.os])
const label = computed(() => platformLabel(props.os, props.arch))
</script>
