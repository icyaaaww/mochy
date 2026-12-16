<script setup lang="ts">
import type { FriendlyWriteView } from './toolCallFriendly'
import ToolCallWriteFileView from './ToolCallWriteFileView.vue'

defineProps<{
  write: FriendlyWriteView
  isRunning?: boolean
  argsStreaming?: boolean
  previewDisabled?: boolean
}>()
</script>

<template>
  <ToolCallWriteFileView
    :write="write"
    :is-running="isRunning"
    :args-streaming="argsStreaming"
    :preview-disabled="previewDisabled"
  />
</template>
