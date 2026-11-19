<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'

type Variant = { key: string; title: string; note: string }
const variants: Variant[] = [
  { key: 'legacy', title: '原版', note: 'step-end 硬开关：亮半拍，瞬间全灭半拍' },
  { key: 'current', title: '现版', note: '停留后缓缓暗下，再缓缓亮回' },
]

const stage = ref<HTMLElement>()
const speed = ref(1)
const playing = ref(true)
const dark = ref(true)
const time = ref(0)
// Sampled from the real CSS animations, so the curves never drift from the styles.
const curves = ref<Record<string, { duration: number; path: string; mean: number }>>({})
const groups: Record<string, Animation[]> = {}
let frame = 0
let previous = 0

const W = 320
const H = 72
const sample = (animation: Animation, target: Element) => {
  const duration = Number(animation.effect?.getTiming().duration) || 1000
  const points: string[] = []
  let sum = 0
  const steps = 160
  for (let i = 0; i <= steps; i++) {
    // Step-end jumps land exactly on a sample; read just before it to draw the edge.
    animation.currentTime = Math.min((i / steps) * duration, duration - 0.01)
    const opacity = Number(getComputedStyle(target).opacity)
    if (i < steps) sum += opacity
    points.push(`${((i / steps) * W).toFixed(1)},${((1 - opacity) * (H - 8) + 4).toFixed(1)}`)
  }
  return { duration, path: `M${points.join('L')}`, mean: sum / steps }
}
const render = () => {
  for (const list of Object.values(groups))
    for (const animation of list) animation.currentTime = time.value
}
const tick = (now: number) => {
  const delta = previous ? Math.min(now - previous, 80) : 0
  previous = now
  if (playing.value) {
    time.value += delta * speed.value
    render()
  }
  frame = requestAnimationFrame(tick)
}
const curve = (key: string) => curves.value[key]
const playhead = (key: string) => {
  const duration = curves.value[key]?.duration ?? 1000
  return ((time.value % duration) / duration) * W
}
const restart = () => {
  time.value = 0
  render()
  playing.value = true
}
const toggleTheme = () => {
  dark.value = !dark.value
  document.documentElement.classList.toggle('dark', dark.value)
}

onMounted(async () => {
  await nextTick()
  const next: typeof curves.value = {}
  for (const { key } of variants) {
    const inks = stage.value?.querySelectorAll(`[data-variant="${key}"] .stream-cursor-ink`) ?? []
    groups[key] = []
    for (const ink of inks) {
      for (const animation of ink.getAnimations()) {
        animation.pause()
        groups[key].push(animation)
      }
    }
    const [first] = groups[key]
    if (first && inks[0]) next[key] = sample(first, inks[0])
  }
  curves.value = next
  render()
  frame = requestAnimationFrame(tick)
})
onBeforeUnmount(() => {
  cancelAnimationFrame(frame)
  Object.values(groups).forEach((list) => list.forEach((animation) => animation.cancel()))
})
</script>

<template>
  <main class="preview-page">
    <header>
      <div>
        <div class="eyebrow">MOTION STUDY · CURSOR BLINK</div>
        <h1>光标闪烁，前后对比。</h1>
        <p class="intro">两侧同一时钟驱动，曲线取自真实 CSS 动画的不透明度。</p>
      </div>
      <button class="theme-button" @click="toggleTheme">{{ dark ? '浅色' : '深色' }}</button>
    </header>

    <section ref="stage" class="compare-grid" aria-label="光标闪烁对比">
      <article
        v-for="variant in variants"
        :key="variant.key"
        class="sample-card"
        :data-variant="variant.key"
      >
        <div class="sample-label">
          <span>{{ variant.title }}</span>
          <span v-if="curve(variant.key)"
            >{{ Math.round(curve(variant.key)?.duration ?? 0) }} ms · 平均亮度
            {{ Math.round((curve(variant.key)?.mean ?? 0) * 100) }}%</span
          >
        </div>
        <div class="sample-bubble">
          <p>
            这段回复正在等待下一个字<span
              class="stream-cursor preview-cursor"
              :class="variant.key"
              aria-hidden="true"
              ><span class="stream-cursor-ink"
            /></span>
          </p>
        </div>
        <div class="zoom-frame">
          <p class="zoom-cursor">
            &#8203;<span
              class="stream-cursor preview-cursor"
              :class="variant.key"
              aria-hidden="true"
              ><span class="stream-cursor-ink"
            /></span>
          </p>
        </div>
        <svg
          class="curve"
          :viewBox="`0 0 ${W} ${H}`"
          role="img"
          :aria-label="`${variant.title}一个周期内的不透明度曲线`"
        >
          <line class="axis" x1="0" :y1="H - 4" :x2="W" :y2="H - 4" />
          <path v-if="curve(variant.key)" :d="curve(variant.key)?.path" />
          <line
            class="playhead"
            :x1="playhead(variant.key)"
            y1="0"
            :x2="playhead(variant.key)"
            :y2="H"
          />
        </svg>
        <p class="sample-note">{{ variant.note }}</p>
      </article>
    </section>

    <section class="controls" aria-label="播放控制">
      <button class="primary-button" @click="playing = !playing">
        {{ playing ? '暂停' : '播放' }}
      </button>
      <button @click="restart">从头播放</button>
      <label
        >速度
        <select v-model="speed" aria-label="播放速度">
          <option :value="1">1× 正常</option>
          <option :value="0.5">0.5×</option>
          <option :value="0.25">0.25× 慢放</option>
        </select></label
      >
    </section>
    <footer>
      出字时两版都常亮、不闪；闪烁只出现在出字停下之后。停滞超过 0.8 秒会换成品牌色呼吸，两版相同。
    </footer>
  </main>
</template>

<style scoped src="../../components/chat/messageBubble/styles/animations.css"></style>
<style scoped>
.preview-page {
  max-width: 1040px;
  padding: 64px 28px 32px;
  margin: auto;
  color: hsl(var(--foreground));
}
header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 20px;
  margin-bottom: 36px;
}
.eyebrow {
  font-size: 11px;
  letter-spacing: 2px;
  color: hsl(var(--muted-foreground));
  margin-bottom: 12px;
}
h1 {
  font-size: 32px;
  font-weight: 550;
  letter-spacing: -1px;
  margin: 0;
}
.intro {
  font-size: 14px;
  color: hsl(var(--muted-foreground));
  margin-top: 12px;
}
button,
select {
  border: 1px solid hsl(var(--border));
  border-radius: 8px;
  padding: 8px 12px;
  font-size: 13px;
  color: inherit;
  background: hsl(var(--background));
  cursor: pointer;
}
button:hover {
  background: hsl(var(--muted));
}
button:focus-visible,
select:focus-visible {
  outline: 2px solid hsl(var(--primary));
  outline-offset: 2px;
}
.compare-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
}
.sample-card {
  display: flex;
  flex-direction: column;
  gap: 16px;
  border: 1px solid hsl(var(--border));
  border-radius: 20px;
  padding: 24px;
  background: hsl(var(--card));
}
.sample-label {
  display: flex;
  justify-content: space-between;
  font-size: 12px;
  color: hsl(var(--muted-foreground));
  font-variant-numeric: tabular-nums;
}
.sample-label span:first-child {
  color: hsl(var(--foreground));
  font-weight: 550;
}
.sample-bubble {
  align-self: flex-start;
  padding: 12px 16px;
  border-radius: 12px 12px 12px 4px;
  background: hsl(var(--muted));
  font-size: 14px;
  line-height: 1.6;
}
.sample-bubble p,
.zoom-cursor {
  margin: 0;
}
.zoom-frame {
  display: grid;
  place-items: center;
  min-height: 160px;
}
/* 8× drawn at its real size; scaling a 1× layer would blur it in WebKit. */
.zoom-cursor {
  font-size: 112px;
  line-height: 1;
}
.zoom-cursor .stream-cursor {
  --cursor-radius: 8px;
  width: 16px;
}
/* The chat positions its cursor absolutely; here it sits inline after text. */
.stream-cursor.preview-cursor {
  position: relative;
  display: inline-block;
  height: 1em;
  margin-left: 2px;
  vertical-align: text-bottom;
}
/* The original blink, verbatim, for comparison. */
.legacy .stream-cursor-ink {
  animation: legacy-blink 1s step-end infinite;
}
@keyframes legacy-blink {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0;
  }
}
.curve {
  width: 100%;
  height: 72px;
  overflow: visible;
}
.curve path {
  fill: none;
  stroke: hsl(var(--primary));
  stroke-width: 2;
  stroke-linejoin: round;
}
.curve .axis {
  stroke: hsl(var(--border));
}
.curve .playhead {
  stroke: hsl(var(--foreground) / 0.5);
  stroke-width: 1;
}
.sample-note {
  color: hsl(var(--muted-foreground));
  font-size: 12px;
  margin: 0;
}
.controls {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 20px;
  padding: 20px;
  border: 1px solid hsl(var(--border));
  border-radius: 16px;
  font-size: 12px;
}
.controls label {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-left: auto;
}
.primary-button {
  background: hsl(var(--primary));
  border-color: transparent;
  color: hsl(var(--primary-foreground));
  min-width: 72px;
}
.primary-button:hover {
  background: hsl(var(--primary) / 0.85);
}
footer {
  color: hsl(var(--muted-foreground));
  font-size: 12px;
  line-height: 1.7;
  margin-top: 20px;
}
@media (max-width: 640px) {
  .preview-page {
    padding: 32px 16px;
  }
  h1 {
    font-size: 26px;
  }
  .compare-grid {
    grid-template-columns: 1fr;
  }
}
</style>
