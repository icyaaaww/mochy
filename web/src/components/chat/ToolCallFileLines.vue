<script setup lang="ts">
import type { FriendlyReadLine } from './toolCallFriendly'

// File lines with their numbers, as the hover preview shows them. In an open card,
// lines that arrive after it is on screen fade in (`fadeNew`); the first ones show as they are.
const props = defineProps<{ lines: FriendlyReadLine[]; fadeNew?: boolean }>()
const mounted = new Set(props.lines.map((line) => line.id))
</script>

<template>
  <span
    v-for="line in lines"
    :key="line.id"
    class="grid grid-cols-[2.75rem_minmax(0,1fr)] gap-2 px-2 py-0.5 font-mono text-xs leading-4 text-ink-soft"
    :class="fadeNew && !mounted.has(line.id) ? 'tool-append-fade' : ''"
  >
    <span class="text-right text-ink-3">
      {{ line.lineNumber || '-' }}
    </span>
    <span class="whitespace-pre-wrap pr-[var(--fold-reserve,0px)] [overflow-wrap:anywhere]">
      {{ line.text || ' ' }}
    </span>
  </span>
</template>
