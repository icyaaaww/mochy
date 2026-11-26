<template>
  <Teleport to="body">
    <!-- A confirmation sits above whatever dialog asked for it, whichever mounted first. -->
    <Transition name="dialog-backdrop">
      <div
        v-if="isOpen"
        class="dialog-scrim fixed inset-0 backdrop-blur-sm flex items-end md:items-center md:justify-center md:p-4"
        :class="role === 'alertdialog' ? 'z-[60]' : 'z-50'"
        @click.self="close"
        @keydown.escape.prevent="close"
        @keydown.tab="trapTab"
      >
        <Transition name="dialog-content">
          <div
            v-if="isOpen"
            ref="panelRef"
            :role="role"
            aria-modal="true"
            :aria-labelledby="label ? undefined : (labelledby ?? headingId)"
            :aria-label="label"
            tabindex="-1"
            :class="[
              'dialog-panel workspace-popover relative w-full overflow-hidden flex flex-col rounded-t-xl md:rounded-xl outline-none',
              maxWidth,
              containerClass,
            ]"
          >
            <!-- Mobile drag indicator -->
            <div class="md:hidden flex justify-center pt-2 pb-0.5">
              <div class="w-10 h-1 bg-fill-2 rounded-full"></div>
            </div>

            <slot />
          </div>
        </Transition>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup lang="ts">
import { ref, watch, nextTick, useId } from 'vue'

const props = withDefaults(
  defineProps<{
    isOpen: boolean
    maxWidth?: string
    containerClass?: string
    /** Id of the element that names the dialog; defaults to the first heading inside it. */
    labelledby?: string
    /** A name for a dialog with no visible title; wins over labelledby. */
    label?: string
    role?: 'dialog' | 'alertdialog'
  }>(),
  {
    maxWidth: 'md:max-w-xl',
    containerClass: '',
    labelledby: undefined,
    label: undefined,
    role: 'dialog',
  }
)

const emit = defineEmits<{
  (e: 'close'): void
}>()

const panelRef = ref<HTMLElement | null>(null)
const headingId = ref<string>()
const fallbackId = useId()

const close = () => {
  emit('close')
}

// Focus goes into the dialog when it opens and back to what opened it when it closes,
// however it closes. The panel itself takes focus: focusing its first field would raise
// the on-screen keyboard over a sheet that only opened.
let opener: HTMLElement | null = null
watch(
  () => props.isOpen,
  (open) => {
    if (open) {
      opener = document.activeElement as HTMLElement | null
      return
    }
    const el = opener
    opener = null
    nextTick(() => {
      if (el?.isConnected) el.focus({ preventScroll: true })
    })
  },
  { immediate: true }
)
watch(panelRef, (el) => {
  if (!el) return
  if (!props.labelledby && !props.label) {
    const heading = el.querySelector('h1, h2, h3, h4, h5, h6')
    if (heading && !heading.id) heading.id = fallbackId
    headingId.value = heading?.id
  }
  nextTick(() => el.focus({ preventScroll: true }))
})

// Tab and Shift+Tab cycle inside the dialog.
const tabbables = (panel: HTMLElement) =>
  [
    ...panel.querySelectorAll<HTMLElement>(
      'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]'
    ),
  ].filter((el) => el.tabIndex >= 0 && !el.closest('[inert]') && el.getClientRects().length > 0)
const trapTab = (e: KeyboardEvent) => {
  const panel = panelRef.value
  if (!panel) return
  const items = tabbables(panel)
  const first = items[0]
  const last = items[items.length - 1]
  const active = document.activeElement
  if (!first || !last) {
    e.preventDefault()
    panel.focus()
  } else if (e.shiftKey && (active === first || active === panel)) {
    e.preventDefault()
    last.focus()
  } else if (!e.shiftKey && active === last) {
    e.preventDefault()
    first.focus()
  }
}
</script>

<style scoped>
.dialog-scrim {
  background-color: hsl(var(--dialog-backdrop) / var(--dialog-backdrop-op));
}

.dialog-backdrop-enter-active,
.dialog-backdrop-leave-active {
  transition: all 0.4s cubic-bezier(0.19, 1, 0.22, 1);
}
.dialog-backdrop-enter-from,
.dialog-backdrop-leave-to {
  opacity: 0;
  backdrop-filter: blur(0px);
}

@media (max-width: 767.98px) {
  /* The bottom sheet's content stays clear of the home indicator. */
  .dialog-panel {
    padding-bottom: max(20px, env(safe-area-inset-bottom));
  }
  .dialog-content-enter-active,
  .dialog-content-leave-active {
    transition: all 0.35s cubic-bezier(0.19, 1, 0.22, 1);
  }
  .dialog-content-enter-from,
  .dialog-content-leave-to {
    opacity: 0;
    transform: translateY(100%);
  }
}

@media (min-width: 768px) {
  .dialog-content-enter-active,
  .dialog-content-leave-active {
    transition: all 0.5s cubic-bezier(0.34, 1.56, 0.64, 1);
  }
  .dialog-content-enter-from {
    opacity: 0;
    transform: scale(0.9) translateY(-30px);
  }
  .dialog-content-leave-to {
    opacity: 0;
    transform: scale(0.95) translateY(20px);
  }
}
</style>
