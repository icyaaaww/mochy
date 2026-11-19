<script setup lang="ts">
import type { FriendlyReadView } from './toolCallFriendly'
import ToolCallReadFileView from './ToolCallReadFileView.vue'

defineProps<{
  read: FriendlyReadView
  isRunning?: boolean
  previewDisabled?: boolean
  images?: string[]
}>()
</script>

<template>
  <ToolCallReadFileView
    :read="read"
    :is-running="isRunning"
    :images="images"
    :preview-disabled="previewDisabled"
  />
</template>
