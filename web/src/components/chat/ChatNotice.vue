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
    class="chat-notice"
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
/* One tone, in its soft fill and its ink: danger by default, ok for a success, warn for a warning. */
.chat-notice {
  --notice-soft: var(--danger-soft);
  --notice-ink: var(--danger-ink);
  display: flex;
  align-items: flex-start;
  gap: 8px;
  width: fit-content;
  max-width: 100%;
  padding: 6px 16px;
  border-radius: 16px;
  background: linear-gradient(var(--notice-soft), var(--notice-soft)), hsl(var(--background));
  box-shadow:
    0 1px 2px rgb(0 0 0 / 0.06),
    0 6px 18px -8px rgb(0 0 0 / 0.2);
  color: var(--notice-ink);
  font-size: var(--text-xs);
  font-weight: 500;
  line-height: 20px;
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
@supports ((backdrop-filter: blur(12px)) or (-webkit-backdrop-filter: blur(12px))) {
  .chat-notice {
    background:
      linear-gradient(var(--notice-soft), var(--notice-soft)), hsl(var(--background) / 0.3);
    -webkit-backdrop-filter: blur(8px) saturate(1.4);
    backdrop-filter: blur(8px) saturate(1.4);
  }
}
@media (prefers-reduced-transparency: reduce), (forced-colors: active) {
  .chat-notice {
    background: linear-gradient(var(--notice-soft), var(--notice-soft)), hsl(var(--background));
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }
}
</style>
