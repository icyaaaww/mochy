<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { springValue } from '@/shared/motion/springValue'
import ConversationMapPointer from './ConversationMapPointer.vue'

// A running reply on the map, written by an agent's pointer the way Stitch builds a
// screen. With the reply's text (where this client streams it) each new piece
// resolves from a blur and the pointer glides on to its end. Without text (another
// client's run, or before the first token) the pointer drags out a line's box, the
// line fills in, and it moves to the next. Reading the text through `text` keeps
// each chunk re-rendering only this card, not the map.
const props = defineProps<{
  sessionId: string
  liveText?: (sessionId: string) => string | undefined
}>()
// Where the pointer was as the card stops writing, for the map to see it off.
const emit = defineEmits<{ leave: [tip: DOMRect] }>()
const TAIL = 160
const MAX_FRESH = 8
const reducedMotion = () => matchMedia('(prefers-reduced-motion: reduce)').matches

const full = computed(() => props.liveText?.(props.sessionId)?.replace(/\s+/g, ' ').trim() || '')
// Ink that has resolved, and the pieces still resolving, in order. A card that
// mounts mid-reply starts with what is already written.
const settled = ref(full.value)
const fresh = shallowRef<Array<{ key: number; text: string }>>([])
let nextKey = 0
const shown = computed(() => settled.value.slice(-TAIL))
watch(full, (next, previous) => {
  if (!next || !previous || !next.startsWith(previous)) {
    settled.value = next
    fresh.value = []
    return
  }
  const piece = next.slice(previous.length)
  if (!piece) return
  if (reducedMotion()) {
    settled.value += piece
    return
  }
  const pieces = [...fresh.value, { key: nextKey++, text: piece }]
  const overflow = pieces.splice(0, Math.max(0, pieces.length - MAX_FRESH))
  settled.value += overflow.map((p) => p.text).join('')
  fresh.value = pieces
})
/** A piece resolved: it and everything before it join the settled ink. */
function resolve(key: number) {
  const index = fresh.value.findIndex((piece) => piece.key === key)
  if (index < 0) return
  settled.value += fresh.value
    .slice(0, index + 1)
    .map((piece) => piece.text)
    .join('')
  fresh.value = fresh.value.slice(index + 1)
}

// The pen rocks while the pointer moves and settles half a second after it stops.
const STILL_AFTER = 500
// Two independent sources: the springs that place it, and the skeleton's keyframes.
const springMoving = ref(false)
const traceMoving = ref(false)
const rocking = computed(() => springMoving.value || traceMoving.value)
let stillTimer: ReturnType<typeof setTimeout> | undefined
function nudge() {
  springMoving.value = true
  clearTimeout(stillTimer)
  stillTimer = setTimeout(() => (springMoving.value = false), STILL_AFTER)
}
// The skeleton's cycle, bound to its CSS as --cycle. The pointer rests at the end
// of the last line from 56.1% of it until 92% (map-pen-trace); its rests at each
// line's end last under STILL_AFTER, so it rocks through them.
const CYCLE = 3600
const REST = [0.561 * CYCLE + STILL_AFTER, 0.92 * CYCLE] as const
let traceTimer: ReturnType<typeof setTimeout> | undefined
function followTrace() {
  clearTimeout(traceTimer)
  const trace = pen.value?.getAnimations?.()[0]
  if (typeof trace?.currentTime !== 'number') {
    traceMoving.value = true
    return
  }
  const at = trace.currentTime % CYCLE
  const resting = at >= REST[0] && at < REST[1]
  traceMoving.value = !resting
  const next = resting ? REST[1] : at < REST[0] ? REST[0] : CYCLE + REST[0]
  traceTimer = setTimeout(followTrace, next - at + 16)
}

// The pointer's tip glides to the end of the ink on the layout spring.
const root = ref<HTMLElement>()
const pen = ref<HTMLElement>()
const end = ref<HTMLElement>()
let x = 0,
  y = 0,
  placed = false
const paint = () => {
  if (pen.value) pen.value.style.transform = `translate(${x}px, ${y}px)`
}
const springX = springValue((v) => ((x = v), paint(), nudge()), { motion: 'layout' })
const springY = springValue((v) => ((y = v), paint(), nudge()), { motion: 'layout' })
// Switching between text and skeleton lines (a reply's next message starts with
// none) moves where the pointer is placed at once; it is carried over the gap.
const carry = ref<HTMLElement>()
const carried = { x: 0, y: 0 }
const carryAxis = (axis: 'x' | 'y') =>
  springValue(
    (v) => {
      carried[axis] = v
      carry.value?.style.setProperty(`--carry-${axis}`, `${v}px`)
      nudge()
    },
    { motion: 'layout' }
  )
const carryX = carryAxis('x'),
  carryY = carryAxis('y')
/** Carry the pointer from `offset` back to where it is placed, from this frame on. */
function carryFrom(offset: { x: number; y: number }) {
  carry.value?.style.setProperty('--carry-x', `${offset.x}px`)
  carry.value?.style.setProperty('--carry-y', `${offset.y}px`)
  carryX.to(0, { from: offset.x })
  carryY.to(0, { from: offset.y })
}
function follow() {
  const marker = end.value
  if (!marker || !pen.value) return
  // The tip rests on the last glyph's lower right, as Stitch's on what it just drew.
  const target = { x: marker.offsetLeft + 1, y: marker.offsetTop + marker.offsetHeight }
  if (!placed || reducedMotion()) {
    // The first glyphs: the pointer is put there; a switch from the skeleton is
    // carried there instead.
    placed = true
    springX.stop()
    springY.stop()
    x = target.x
    y = target.y
    paint()
    return
  }
  springX.to(target.x, { from: x })
  springY.to(target.y, { from: y })
}
watch([shown, fresh], () => void nextTick(follow), { flush: 'post' })
watch(
  () => !!full.value,
  (writing) => {
    // Read before the switch re-renders: where the pointer is on screen now.
    const was = carry.value?.getBoundingClientRect()
    placed = false
    springX.stop()
    springY.stop()
    clearTimeout(traceTimer)
    traceMoving.value = false
    void nextTick(() => {
      if (!pen.value || !carry.value) return
      if (writing) follow()
      else {
        pen.value.style.transform = ''
        followTrace()
      }
      if (!was || reducedMotion()) return
      const now = carry.value.getBoundingClientRect()
      carryFrom({ x: carried.x + was.left - now.left, y: carried.y + was.top - now.top })
    })
  }
)
let observer: ResizeObserver | undefined
onMounted(() => {
  if (full.value) void nextTick(follow)
  else followTrace()
  // Zooming the map re-wraps the text under the pointer.
  observer = new ResizeObserver(() => full.value && follow())
  if (root.value) observer.observe(root.value)
})
onBeforeUnmount(() => {
  const tip = carry.value?.getBoundingClientRect()
  if (tip) emit('leave', tip)
  observer?.disconnect()
  clearTimeout(stillTimer)
  clearTimeout(traceTimer)
  for (const spring of [springX, springY, carryX, carryY]) spring.stop()
})
</script>

<template>
  <div ref="root" class="map-live-writing" :style="{ '--cycle': `${CYCLE}ms` }" aria-hidden="true">
    <div v-if="full" class="map-live-page">
      <p class="map-live-text">
        {{ shown
        }}<span
          v-for="piece in fresh"
          :key="piece.key"
          class="map-live-ink"
          @animationend="resolve(piece.key)"
          >{{ piece.text }}</span
        ><span ref="end" class="map-live-end" />
      </p>
    </div>
    <div v-else class="map-live-skeleton">
      <span v-for="line in 3" :key="line" class="map-live-row" :data-line="line">
        <span class="map-live-bar" /><span class="map-live-box" />
      </span>
    </div>
    <span ref="pen" class="map-live-pen" :class="{ 'is-tracing': !full }">
      <span ref="carry" class="map-live-carry"
        ><ConversationMapPointer class="map-live-pointer" :rocking="rocking"
      /></span>
    </span>
  </div>
</template>

<style scoped>
.map-live-writing {
  --pen: hsl(var(--primary));
  --row: 14px;
  position: relative;
  width: 100%;
  min-height: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
}
/* The ink: its newest words at the bottom of the card, older ones fading above. */
.map-live-page {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  overflow: hidden;
  mask-image: linear-gradient(to bottom, transparent, #000 40%);
}
.map-live-text {
  margin: 0;
  overflow-wrap: anywhere;
  font-size: calc(14px - 2px * var(--map-detail-progress, 0));
  line-height: 1.6;
  color: var(--ink);
}
.map-live-ink {
  animation: map-ink-resolve 420ms var(--motion-fade) both;
}
.map-live-end {
  display: inline-block;
  width: 0;
  /* One glyph tall, so its box spans the last glyph. */
  height: 1em;
  vertical-align: -0.12em;
}
@keyframes map-ink-resolve {
  from {
    opacity: 0;
    filter: blur(4px);
  }
}

/* The agent's pointer: an arrow with a tag under its tip, hanging past the card. */
.map-live-pen {
  position: absolute;
  top: 0;
  left: 0;
  /* As wide as the card, so skeleton keyframes can place it by percentage. */
  width: 100%;
  height: 0;
  z-index: 1;
  pointer-events: none;
  will-change: transform;
}
/* Carried from the end of the text to the skeleton's first line. */
.map-live-carry {
  position: absolute;
  top: 0;
  left: 0;
  transform: translate(var(--carry-x, 0), var(--carry-y, 0));
}
/* It pops out of its tip as the card starts writing. */
.map-live-pointer {
  transform-origin: 0 0;
  animation: map-pointer-arrive var(--motion-pop-duration) var(--motion-pop) both;
}
@keyframes map-pointer-arrive {
  from {
    opacity: 0;
    transform: scale(0.3);
  }
}

/* Skeleton: the pointer drags out each line's box, the line resolves inside it and
   the box goes, then it moves on to the next. One line per 900ms of the cycle:
   drag 220ms, hold, resolve until 700ms, move on until 900ms. */
.map-live-skeleton {
  display: grid;
  grid-template-rows: repeat(3, var(--row));
  align-items: center;
  margin-top: 2px;
}
.map-live-row {
  position: relative;
  height: 6px;
}
.map-live-row[data-line='1'] {
  width: 100%;
}
.map-live-row[data-line='2'] {
  width: 82%;
}
.map-live-row[data-line='3'] {
  width: 56%;
}
.map-live-bar {
  position: absolute;
  inset: 0;
  border-radius: 3px;
  background: hsl(var(--muted-foreground) / 0.24);
  opacity: 0;
  animation: var(--cycle) var(--motion-fade) infinite both;
}
.map-live-box {
  position: absolute;
  inset: -3px;
  border: 1.5px solid var(--pen);
  border-radius: 5px;
  clip-path: inset(0 100% 0 0);
  opacity: 0;
  animation: var(--cycle) cubic-bezier(0.4, 0, 0.2, 1) infinite both;
}
[data-line='1'] .map-live-bar {
  animation-name: map-bar-1;
}
[data-line='2'] .map-live-bar {
  animation-name: map-bar-2;
}
[data-line='3'] .map-live-bar {
  animation-name: map-bar-3;
}
[data-line='1'] .map-live-box {
  animation-name: map-box-1;
}
[data-line='2'] .map-live-box {
  animation-name: map-box-2;
}
[data-line='3'] .map-live-box {
  animation-name: map-box-3;
}
.map-live-pen.is-tracing {
  animation: map-pen-trace var(--cycle) cubic-bezier(0.4, 0, 0.2, 1) infinite both;
}
/* Each line's box and bar: the loop's last frame is its first, and opacity and the
   box's clip never change at the same moment, so nothing shows across the seam
   even where the two run on different threads. */
@keyframes map-box-1 {
  0% {
    clip-path: inset(0 100% 0 0);
    opacity: 0;
  }
  0.5% {
    clip-path: inset(0 100% 0 0);
    opacity: 1;
  }
  6.1%,
  10% {
    clip-path: inset(0 0 0 0);
    opacity: 1;
  }
  19.4% {
    clip-path: inset(0 0 0 0);
    opacity: 0;
  }
  20%,
  100% {
    clip-path: inset(0 100% 0 0);
    opacity: 0;
  }
}
@keyframes map-box-2 {
  0%,
  25% {
    clip-path: inset(0 100% 0 0);
    opacity: 0;
  }
  25.5% {
    clip-path: inset(0 100% 0 0);
    opacity: 1;
  }
  31.1%,
  35% {
    clip-path: inset(0 0 0 0);
    opacity: 1;
  }
  44.4% {
    clip-path: inset(0 0 0 0);
    opacity: 0;
  }
  45%,
  100% {
    clip-path: inset(0 100% 0 0);
    opacity: 0;
  }
}
@keyframes map-box-3 {
  0%,
  50% {
    clip-path: inset(0 100% 0 0);
    opacity: 0;
  }
  50.5% {
    clip-path: inset(0 100% 0 0);
    opacity: 1;
  }
  56.1%,
  60% {
    clip-path: inset(0 0 0 0);
    opacity: 1;
  }
  69.4% {
    clip-path: inset(0 0 0 0);
    opacity: 0;
  }
  70%,
  100% {
    clip-path: inset(0 100% 0 0);
    opacity: 0;
  }
}
/* Written lines rest, then clear together while the pointer returns to the top. */
@keyframes map-bar-1 {
  0%,
  10% {
    opacity: 0;
    filter: blur(3px);
  }
  19.4%,
  83% {
    opacity: 1;
    filter: none;
  }
  92%,
  100% {
    opacity: 0;
    filter: blur(3px);
  }
}
@keyframes map-bar-2 {
  0%,
  35% {
    opacity: 0;
    filter: blur(3px);
  }
  44.4%,
  83% {
    opacity: 1;
    filter: none;
  }
  92%,
  100% {
    opacity: 0;
    filter: blur(3px);
  }
}
@keyframes map-bar-3 {
  0%,
  60% {
    opacity: 0;
    filter: blur(3px);
  }
  69.4%,
  83% {
    opacity: 1;
    filter: none;
  }
  92%,
  100% {
    opacity: 0;
    filter: blur(3px);
  }
}
/* The tip: each box's top-left to its bottom-right corner, then the next start. */
@keyframes map-pen-trace {
  0% {
    transform: translate(-3px, 0);
  }
  6.1%,
  19.4% {
    transform: translate(calc(100% + 3px), 9px);
  }
  25% {
    transform: translate(-3px, var(--row));
  }
  31.1%,
  44.4% {
    transform: translate(calc(82% + 3px), calc(var(--row) + 9px));
  }
  50% {
    transform: translate(-3px, calc(var(--row) * 2));
  }
  56.1%,
  92% {
    transform: translate(calc(56% + 3px), calc(var(--row) * 2 + 9px));
  }
  100% {
    transform: translate(-3px, 0);
  }
}

@media (prefers-reduced-motion: reduce) {
  .map-live-ink,
  .map-live-pointer,
  .map-live-bar,
  .map-live-box,
  .map-live-pen.is-tracing {
    animation: none;
  }
  .map-live-bar {
    opacity: 1;
  }
  .map-live-pen.is-tracing {
    transform: translate(calc(56% + 3px), calc(var(--row) * 2 + 9px));
  }
}
</style>
