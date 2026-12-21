<script lang="ts">
export type ChatNoticeKind = 'error' | 'connection' | 'success' | 'warning'
</script>

<script setup lang="ts">
import { AlertCircle, Check, WifiOff } from '@/shared/icons'

withDefaults(defineProps<{ message?: string; kind?: ChatNoticeKind }>(), {
  kind: 'error',
})
const ICONS = { error: AlertCircle, connection: WifiOff, success: Check, warning: AlertCircle }
</script>

<template>
  <div
    class="chat-notice workspace-island"
    :class="{
      'chat-notice--success': kind === 'success',
      'chat-notice--warning': kind === 'warning',
    }"
    :role="kind === 'error' ? 'alert' : 'status'"
  >
    <component :is="ICONS[kind]" class="notice-icon" aria-hidden="true" />
    <span>{{ message }}</span>
  </div>
</template>

<style scoped>
/* One tone, in its soft fill and its ink: danger by default, ok for a success, warn for a warning.
   Pairs --notice-soft with --notice-glass (~30–32% combined alpha), a top-left directional
   specular highlight (--notice-rim, zero white on bottom/right), and capsule shadow --elev-notice. */
.chat-notice {
  --notice-soft: var(--danger-soft);
  --notice-ink: var(--danger-ink);
  --island-bg: linear-gradient(var(--notice-soft), var(--notice-soft)), var(--notice-glass);
  --island-solid-bg: linear-gradient(var(--notice-soft), var(--notice-soft)), var(--raised-solid);
  --island-shadow: var(--elev-notice);
  display: flex;
  align-items: flex-start;
  gap: 8px;
  width: fit-content;
  max-width: 100%;
  padding: 6px 16px;
  border-radius: 16px;
  color: var(--notice-ink);
  font-size: var(--text-xs);
  font-weight: 500;
  line-height: 20px;
}
.chat-notice::after {
  background: var(--notice-rim);
}
.chat-notice--success {
  --notice-soft: var(--ok-soft);
  --notice-ink: var(--ok-ink);
}
.chat-notice--warning {
  --notice-soft: var(--warn-soft);
  --notice-ink: var(--warn-ink);
}
.notice-icon {
  flex-shrink: 0;
  width: 16px;
  height: 16px;
  margin-top: 2px;
}
.chat-notice span {
  min-width: 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
