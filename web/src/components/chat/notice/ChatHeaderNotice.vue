<script lang="ts">
import type { ChatNoticeKind } from '../ChatNotice.vue'

export interface HeaderNotice {
  kind: ChatNoticeKind
  message: string
}

export interface ChatHeaderNoticeItem extends HeaderNotice {
  key?: string
  testId?: string
}
</script>

<script setup lang="ts">
import ChatNotice from '../ChatNotice.vue'

defineProps<{ notice: ChatHeaderNoticeItem | null }>()
</script>

<template>
  <Transition name="connection-banner" mode="out-in">
    <ChatNotice
      v-if="notice"
      :key="notice.key ?? `${notice.kind}:${notice.message}`"
      class="connection-banner"
      :kind="notice.kind"
      :message="notice.message"
      :data-testid="notice.testId"
    />
  </Transition>
</template>

<style scoped>
/* Over the messages, just below where they fade out under the title bar (24px,
   .chat-scroll-fade), so they show through its frost; it takes no room. */
.connection-banner {
  position: absolute;
  top: calc(100% + 28px);
  left: 50%;
  translate: -50% 0;
  max-width: calc(100% - 32px);
  border-radius: 999px;
  white-space: nowrap;
  pointer-events: none;
}
.connection-banner :deep(span) {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.connection-banner-enter-active,
.connection-banner-leave-active {
  transition:
    opacity var(--motion-fade-duration) var(--motion-fade),
    translate var(--motion-fade-duration) var(--motion-fade);
}
.connection-banner-enter-from,
.connection-banner-leave-to {
  opacity: 0;
  translate: -50% -4px;
}
@media (prefers-reduced-motion: reduce) {
  .connection-banner-enter-active,
  .connection-banner-leave-active {
    transition: none;
  }
}
</style>
