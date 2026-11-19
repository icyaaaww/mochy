<template>
  <!-- Under a channel's model ID: the model it stands for. -->
  <span class="ms-row-sub">
    <Link :size="12" class="shrink-0" aria-hidden="true" /><span class="sr-only">关联</span
    ><span>{{ name }}</span>
  </span>
</template>

<script setup lang="ts">
import { Link } from '@/shared/icons'
defineProps<{ name: string }>()
</script>
