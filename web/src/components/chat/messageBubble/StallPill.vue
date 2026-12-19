<script setup lang="ts">
import StreamWaitingDots from '../StreamWaitingDots.vue'
import { useFlowEnterMotion } from '../useFlowEnterMotion'
import { MOTION } from '@/shared/motion/tokens'

const props = defineProps<{
  visible?: boolean
  handedOff?: boolean
}>()

// The stall dots open their space like a row (they pop in on their own, unclipped).
// Every other way they go, they fold up into the row above: their space closes as
// they shrink and fade toward its bottom edge, on the layout spring, while the output
// that took them away plays.
const stallEntry = useFlowEnterMotion()
const leaveStallPill = (element: Element, done: () => void) => {
  const el = element as HTMLElement
  stallEntry.cancel(el)
  if (props.handedOff || !el.animate || matchMedia('(prefers-reduced-motion: reduce)').matches)
    return done()
  el.style.overflow = 'clip'
  el.animate(
    [
      { height: `${el.offsetHeight}px`, opacity: 1, transform: 'translateY(0) scale(1)' },
      { height: '0px', opacity: 0, transform: 'translateY(-4px) scale(0.6)' },
    ],
    { duration: MOTION.layout.duration, easing: MOTION.layout.easing, fill: 'forwards' }
  ).finished.then(done, done)
}
</script>

<template>
  <Transition
    :css="false"
    @before-enter="stallEntry.beforeEnter"
    @enter="stallEntry.enter"
    @enter-cancelled="stallEntry.cancel"
    @leave="leaveStallPill"
  >
    <div v-if="visible" :data-stall-indicator="true" class="stall-pill-row flow-root w-full">
      <div
        class="stall-pill relative mt-2 rounded-lg rounded-tl-sm border text-sm shadow-bubble message-bubble-surface message-bubble-surface--assistant"
      >
        <StreamWaitingDots />
      </div>
    </div>
  </Transition>
</template>

<style scoped>
.stall-pill-row {
  transform-origin: top left;
}

.stall-pill {
  width: max-content;
  padding: 10px 12px;
  overflow: hidden;
  animation:
    stall-pill-pop var(--motion-pop-duration) var(--motion-flow-pop) backwards,
    message-surface-fade var(--motion-fade-duration) var(--motion-flow-fade) backwards;
}

@keyframes stall-pill-pop {
  from {
    transform: scale(0.85);
  }
}

@keyframes message-surface-fade {
  from {
    opacity: 0;
  }
}

@media (prefers-reduced-motion: reduce) {
  .stall-pill {
    animation: none;
  }
}
</style>
