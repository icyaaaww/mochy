<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'

const props = defineProps<{
  value: number
  sign?: '+' | '-'
  tone: 'added' | 'removed' | 'neutral'
  animate?: boolean
  bidirectional?: boolean
  direction?: 'up' | 'down'
}>()

const FLIP_DURATION_MS = 300
const DIGIT_STAGGER_MS = 0

interface DigitSlot {
  id: string
  index: number
  visibleChar: string
  targetChar: string
  flipping: boolean
}

const displayValue = ref(props.value)
const targetValue = ref(props.value)
const pendingValue = ref(props.value)
const flipVersion = ref(0)
const isFlipping = ref(false)
const canDrainQueuedFlip = ref(false)
let settleTimer: ReturnType<typeof setTimeout> | null = null

function clearSettleTimer() {
  if (!settleTimer) return
  clearTimeout(settleTimer)
  settleTimer = null
}

function commitValue(value: number) {
  clearSettleTimer()
  displayValue.value = value
  targetValue.value = value
  pendingValue.value = value
  isFlipping.value = false
  canDrainQueuedFlip.value = false
}

function settleCurrentFlip() {
  const settledValue = targetValue.value
  const shouldDrainQueuedFlip = canDrainQueuedFlip.value
  canDrainQueuedFlip.value = false
  settleTimer = null
  displayValue.value = settledValue
  targetValue.value = settledValue
  isFlipping.value = false

  const nextValue = pendingValue.value
  if (
    (props.bidirectional ? nextValue !== settledValue : nextValue > settledValue) &&
    (props.animate === true || shouldDrainQueuedFlip)
  ) {
    startFlip(nextValue)
    return
  }

  if (nextValue !== settledValue) {
    commitValue(nextValue)
  }
}

function startFlip(value: number) {
  clearSettleTimer()
  targetValue.value = value
  isFlipping.value = true
  flipVersion.value += 1

  const width = Math.max(String(displayValue.value).length, String(value).length)
  settleTimer = setTimeout(
    settleCurrentFlip,
    FLIP_DURATION_MS + Math.max(0, width - 1) * DIGIT_STAGGER_MS
  )
}

watch(
  () => [props.value, props.animate] as const,
  ([value, animate]) => {
    if (value === targetValue.value && value === displayValue.value) return

    pendingValue.value = value
    const shouldFlip =
      animate === true &&
      (props.bidirectional ? value !== displayValue.value : value > displayValue.value)
    if (!shouldFlip) {
      if (isFlipping.value) return
      commitValue(value)
      return
    }

    if (isFlipping.value) {
      canDrainQueuedFlip.value = props.bidirectional
        ? value !== targetValue.value
        : value > targetValue.value
      return
    }
    startFlip(value)
  }
)

onBeforeUnmount(clearSettleTimer)

const toneClass = computed(() =>
  props.tone === 'neutral' ? '' : props.tone === 'added' ? 'text-emerald-500' : 'text-destructive'
)

const digits = computed<DigitSlot[]>(() => {
  const visible = String(displayValue.value)
  const target = String(targetValue.value)
  const width = Math.max(visible.length, target.length)
  const visibleDigits = visible.padStart(width, ' ')
  const targetDigits = target.padStart(width, ' ')

  return Array.from(visibleDigits).map((visibleChar, index) => {
    const targetChar = targetDigits[index] ?? ' '
    const flipping = isFlipping.value && visibleChar !== targetChar && /\d/.test(targetChar)
    return {
      id: `${index}-${visibleChar}-${targetChar}-${flipping ? flipVersion.value : 'steady'}`,
      index,
      visibleChar,
      targetChar,
      flipping,
    }
  })
})
</script>

<template>
  <span
    class="tool-call-flip-count inline-flex items-center font-mono tabular-nums leading-none"
    :class="[toneClass, { 'tool-call-flip-count--up': direction === 'up' }]"
    :data-tool-call-flip-count="tone"
    :data-value="value"
    :data-visible-value="displayValue"
    :aria-label="`${sign ?? ''}${value}`"
    role="text"
  >
    <span aria-hidden="true">{{ sign }}</span>
    <span class="tool-call-flip-count__digits" aria-hidden="true">
      <span
        v-for="digit in digits"
        :key="digit.id"
        class="tool-call-flip-count__digit"
        :class="{ 'tool-call-flip-count__digit--flipping': digit.flipping }"
        :style="{ '--digit-flip-delay': `${digit.index * DIGIT_STAGGER_MS}ms` }"
        :data-tool-call-flip-digit="tone"
        :data-digit="digit.visibleChar"
        :data-target-digit="digit.targetChar"
        :data-flipping="digit.flipping ? 'true' : 'false'"
      >
        <span
          class="tool-call-flip-count__digit-track"
          :class="{ 'tool-call-flip-count__digit-track--flipping': digit.flipping }"
        >
          <span
            v-if="digit.flipping"
            class="tool-call-flip-count__digit-item tool-call-flip-count__digit-item--next"
          >
            {{ digit.targetChar }}
          </span>
          <span class="tool-call-flip-count__digit-item tool-call-flip-count__digit-item--current">
            {{ digit.visibleChar }}
          </span>
        </span>
      </span>
    </span>
  </span>
</template>

<style scoped>
.tool-call-flip-count {
  --digit-next-offset: -100%;
  --digit-reel-offset: 100%;
}

.tool-call-flip-count--up {
  --digit-next-offset: 100%;
  --digit-reel-offset: -100%;
}

.tool-call-flip-count__digits {
  display: inline-flex;
  align-items: center;
}

.tool-call-flip-count__digit {
  position: relative;
  display: inline-grid;
  min-width: 0.62em;
  height: 1em;
  place-items: center;
  overflow: hidden;
  white-space: pre;
  border-radius: 0.12rem;
}

.tool-call-flip-count__digit-track {
  display: grid;
  width: 100%;
  height: 1em;
  place-items: center;
  transform: translate3d(0, 0, 0);
  transform-origin: center center;
  will-change: transform;
}

.tool-call-flip-count__digit-item {
  grid-area: 1 / 1;
  line-height: 1;
}

.tool-call-flip-count__digit-item--next {
  transform: translate3d(0, var(--digit-next-offset), 0);
}

.tool-call-flip-count__digit-track--flipping {
  animation: tool-call-count-reel 300ms cubic-bezier(0.25, 0.1, 0.25, 1) both;
  animation-delay: var(--digit-flip-delay);
}

@keyframes tool-call-count-reel {
  0% {
    transform: translate3d(0, 0, 0);
  }

  100% {
    transform: translate3d(0, var(--digit-reel-offset), 0);
  }
}

@media (prefers-reduced-motion: reduce) {
  .tool-call-flip-count__digit-track--flipping {
    animation: none;
  }
}
</style>
