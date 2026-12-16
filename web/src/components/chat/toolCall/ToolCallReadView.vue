<script setup lang="ts">
import type { FriendlyReadView } from './toolCallFriendly'
import ToolCallReadFileView from './ToolCallReadFileView.vue'

defineProps<{
  read: FriendlyReadView
  isRunning?: boolean
  argsStreaming?: boolean
  previewDisabled?: boolean
  images?: string[]
  hasImages?: boolean
}>()
</script>

<template>
  <ToolCallReadFileView
    :read="read"
    :is-running="isRunning"
    :args-streaming="argsStreaming"
    :images="images"
    :has-images="hasImages"
    :preview-disabled="previewDisabled"
  />
</template>
