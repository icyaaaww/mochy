<script setup lang="ts">
import { computed } from 'vue'
import { sliceStreamRuns, useToolStreamText } from './useToolStreamText'

const props = withDefaults(
  defineProps<{
    text: string
    streaming?: boolean
    finish?: boolean
    pace?: boolean
  }>(),
  {
    pace: undefined,
  }
)

const streamed = useToolStreamText(() => props.text, {
  streaming: () => !!props.streaming,
  finish: () => !!props.finish,
  pace: () => props.pace ?? true,
})

const slices = computed(() =>
  streamed.runs.value.length ? sliceStreamRuns(streamed.text.value, streamed.runs.value) : []
)
const settledPrefix = computed(() =>
  slices.value[0] && slices.value[0].opacity >= 1 ? slices.value[0].text : ''
)
const fadingSlices = computed(() =>
  slices.value[0] && slices.value[0].opacity >= 1 ? slices.value.slice(1) : slices.value
)
</script>

<template>
  <template v-if="!streamed.runs.value.length">{{ streamed.text.value }}</template>
  <template v-else
    >{{ settledPrefix
    }}<span
      v-for="slice in fadingSlices"
      :key="slice.start"
      data-stream-fade
      :style="slice.opacity < 1 ? { opacity: String(slice.opacity) } : undefined"
      >{{ slice.text }}</span
    ></template
  >
</template>
