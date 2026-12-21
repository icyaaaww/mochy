<script setup lang="ts">
import { onBeforeUnmount, watch } from 'vue'
import ChatNotice, { type ChatNoticeKind } from '../ChatNotice.vue'

const message = defineModel<string>('message', { default: '' })
const props = withDefaults(defineProps<{ kind?: ChatNoticeKind; duration?: number }>(), {
  kind: 'error',
  duration: 2500,
})

let timer: ReturnType<typeof setTimeout> | undefined
const pause = () => {
  clearTimeout(timer)
  timer = undefined
}
const dismiss = () => {
  pause()
  message.value = ''
}
const scheduleDismiss = () => {
  pause()
  if (message.value) timer = setTimeout(dismiss, props.duration)
}

watch(message, scheduleDismiss, { immediate: true })
onBeforeUnmount(pause)
</script>

<template>
  <Teleport to="body">
    <div
      class="viewport-notice-host pointer-events-none fixed inset-x-0 z-[100] flex justify-center px-4"
    >
      <Transition name="viewport-notice" mode="out-in" appear>
        <ChatNotice
          v-if="message"
          :key="`${kind}:${message}`"
          class="pointer-events-auto"
          :kind="kind"
          :message="message"
          @mouseenter="pause"
          @mouseleave="scheduleDismiss"
        />
      </Transition>
    </div>
  </Teleport>
</template>

<style scoped>
.viewport-notice-host {
  top: max(1rem, env(safe-area-inset-top));
}
.viewport-notice-enter-active,
.viewport-notice-leave-active {
  transition:
    opacity var(--motion-fade-duration) var(--motion-fade),
    translate var(--motion-fade-duration) var(--motion-fade);
}
.viewport-notice-enter-from,
.viewport-notice-leave-to {
  opacity: 0;
  translate: 0 -6px;
}
@media (prefers-reduced-motion: reduce) {
  .viewport-notice-enter-active,
  .viewport-notice-leave-active {
    transition: none;
  }
}
</style>
