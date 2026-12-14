<script setup lang="ts">
import type { FriendlyWriteView } from './toolCallFriendly'
import ToolCallWriteFileView from './ToolCallWriteFileView.vue'

defineProps<{
  write: FriendlyWriteView
  isRunning?: boolean
  previewDisabled?: boolean
}>()
</script>

<template>
  <ToolCallWriteFileView
    :write="write"
    :is-running="isRunning"
    :preview-disabled="previewDisabled"
  />
</template>
