<script setup lang="ts">
import { AlertCircle } from '@/shared/icons'

withDefaults(
  defineProps<{
    text: string
    expanded?: boolean
    framed?: boolean
  }>(),
  { expanded: false, framed: false }
)
</script>

<template>
  <div
    role="alert"
    class="flex bg-danger-soft text-danger-ink"
    :class="
      framed
        ? 'items-start gap-2 rounded-lg px-3 py-2 text-xs leading-relaxed'
        : expanded
          ? 'items-start gap-2 rounded-md px-2.5 py-1.5 text-xs leading-relaxed'
          : 'items-center gap-1.5 rounded-md px-2.5 py-1 text-meta leading-4'
    "
  >
    <AlertCircle
      :class="framed || expanded ? 'mt-0.5 h-3.5 w-3.5 shrink-0' : 'h-3 w-3 shrink-0'"
      aria-hidden="true"
    />
    <span
      class="min-w-0 flex-1 font-mono"
      :class="framed || expanded ? 'whitespace-pre-wrap break-words' : 'truncate'"
      >{{ text }}</span
    >
  </div>
</template>
