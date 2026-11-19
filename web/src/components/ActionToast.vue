<script setup lang="ts">
import { onBeforeUnmount, watch } from 'vue'
import { X } from '@/shared/icons'

const message = defineModel<string>('message', { default: '' })
const props = withDefaults(defineProps<{ duration?: number }>(), { duration: 2500 })
let timer: ReturnType<typeof setTimeout> | undefined
const pause = () => clearTimeout(timer)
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
      class="action-toast-position pointer-events-none fixed inset-x-0 z-[100] flex justify-center px-4"
    >
      <Transition name="action-toast" appear>
        <div
          v-if="message"
          role="alert"
          aria-atomic="true"
          class="action-toast-card pointer-events-auto flex w-max max-w-full items-center gap-2 rounded-xl px-3 py-2.5 text-ink"
          @mouseenter="pause"
          @mouseleave="scheduleDismiss"
          @focusin="pause"
          @focusout="scheduleDismiss"
        >
          <button
            type="button"
            aria-label="关闭提示"
            class="relative flex h-4 w-4 shrink-0 items-center justify-center rounded text-destructive after:absolute after:-inset-2 hover:opacity-70"
            @click="dismiss"
          >
            <X class="h-4 w-4" :stroke-width="2" aria-hidden="true" />
          </button>
          <p class="min-w-0 text-sm">{{ message }}</p>
        </div>
      </Transition>
    </div>
  </Teleport>
</template>

<style scoped>
/* Match the live model picker's translucent, window-lit material, with a red tint.
   Keep the toast borderless: no native border, rim pseudo-element or inset outline. */
.action-toast-card {
  background-color: color-mix(
    in srgb,
    hsl(var(--background) / 0.32) 88%,
    hsl(var(--destructive) / 0.32)
  );
  background-image:
    url('../assets/textures/material-dither.svg'),
    radial-gradient(ellipse 85% 85% at 0% 0%, rgb(255 255 255 / 0.08), rgb(0 0 0 / 0.025) 85%);
  background-size:
    128px 128px,
    100vw 100vh;
  background-attachment: scroll, fixed;
  border: 0;
  box-shadow:
    0 2px 3px rgb(25 20 38 / 0.035),
    0 7px 20px -8px rgb(25 20 38 / 0.12);
  -webkit-backdrop-filter: blur(8px);
  backdrop-filter: blur(8px);
}
:global(html.dark) .action-toast-card {
  box-shadow:
    0 2px 3px rgb(0 0 0 / 0.1),
    0 8px 22px -8px rgb(0 0 0 / 0.28);
}
.action-toast-position {
  top: max(1rem, env(safe-area-inset-top));
}
.action-toast-enter-active {
  transition:
    transform 240ms cubic-bezier(0.2, 0, 0.2, 1),
    opacity 200ms ease;
}
.action-toast-leave-active {
  transition:
    transform 180ms ease-in,
    opacity 180ms ease-in;
}
.action-toast-enter-from,
.action-toast-leave-to {
  opacity: 0;
  transform: translateY(calc(-100% - max(1rem, env(safe-area-inset-top))));
}
@media (prefers-reduced-motion: reduce) {
  .action-toast-enter-active,
  .action-toast-leave-active {
    transition: none;
  }
}
</style>
