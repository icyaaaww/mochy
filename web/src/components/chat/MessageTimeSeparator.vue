<script setup lang="ts">
import { computed } from 'vue'
import { formatTimeSeparatorLabel } from './messageTimeSeparator'

const props = defineProps<{
  timestamp: number
}>()

const label = computed(() => formatTimeSeparatorLabel(props.timestamp))
const datetime = computed(() => new Date(props.timestamp).toISOString())
</script>

<template>
  <!-- C07 B: the time alone, centred, as in the prototype; no rules beside it. -->
  <div class="flex justify-center py-2 select-none" data-time-separator>
    <time :datetime="datetime" class="font-mono text-meta text-ink-3 tabular-nums">{{
      label
    }}</time>
  </div>
</template>
