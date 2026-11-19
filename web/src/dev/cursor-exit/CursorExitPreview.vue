<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { CURSOR_EXIT_DURATION } from '@/components/chat/messageBubble/useStreamCursor'

const stage = ref<HTMLElement>()
const time = ref(0)
const speed = ref(0.25)
const playing = ref(false)
const loop = ref(false)
const dark = ref(true)
const animations: Animation[] = []
let frame = 0
let previous = 0
let hold = 0
const duration = CURSOR_EXIT_DURATION
const cursorAttrs = {
  class: 'stream-cursor preview-cursor is-exiting',
  style: { '--cursor-exit-duration': `${duration}ms` },
  'aria-hidden': true,
}
const phase = computed(() =>
  time.value < 220
    ? '上沿下缩'
    : time.value < 616
      ? '一轮慢呼吸'
      : time.value < duration
        ? '缩小消失'
        : '已结束'
)
const render = () => {
  for (const animation of animations) animation.currentTime = time.value
}
const seek = (value: number) => {
  playing.value = false
  time.value = Math.max(0, Math.min(duration, value))
  render()
}
const replay = () => {
  time.value = 0
  hold = 0
  render()
  playing.value = true
}
const toggle = () => {
  if (time.value >= duration) replay()
  else playing.value = !playing.value
}
const tick = (now: number) => {
  const delta = previous ? Math.min(now - previous, 80) : 0
  previous = now
  if (playing.value) {
    if (time.value >= duration && loop.value) {
      hold += delta
      if (hold >= 650) {
        time.value = 0
        hold = 0
      }
    } else {
      time.value = Math.min(duration, time.value + delta * speed.value)
      if (time.value === duration && !loop.value) playing.value = false
    }
    render()
  }
  frame = requestAnimationFrame(tick)
}
const toggleTheme = () => {
  dark.value = !dark.value
  document.documentElement.classList.toggle('dark', dark.value)
}
onMounted(async () => {
  await nextTick()
  for (const animation of stage.value?.getAnimations({ subtree: true }) ?? []) {
    if (animation instanceof CSSAnimation && animation.animationName.startsWith('cursor-exit')) {
      animation.pause()
      animation.currentTime = 0
      animations.push(animation)
    }
  }
  frame = requestAnimationFrame(tick)
})
onBeforeUnmount(() => {
  cancelAnimationFrame(frame)
  animations.forEach((animation) => animation.cancel())
})
</script>

<template>
  <main class="preview-page">
    <header>
      <div>
        <div class="eyebrow">MOTION STUDY · {{ duration }} MS</div>
        <h1>光标，轻轻收尾。</h1>
        <p class="intro">下沿固定，变速收成小点，缓缓呼吸一轮后缩小消失。</p>
      </div>
      <button class="theme-button" data-action="theme" @click="toggleTheme">
        {{ dark ? '浅色' : '深色' }}
      </button>
    </header>

    <section ref="stage" class="preview-grid" aria-label="光标退出动画预览">
      <article class="sample-card context-card">
        <div class="sample-label"><span>聊天中的实际大小</span><span>1×</span></div>
        <div class="message-context">
          <div class="agent-label"><span class="agent-dot"></span> AI 助手</div>
          <div class="sample-bubble" data-preview="actual">
            <p>
              这段回复已经写完。<span v-bind="cursorAttrs"><span class="stream-cursor-ink" /></span>
            </p>
          </div>
        </div>
        <p class="sample-note">跟在最后一个字后，保持原有位置收尾。</p>
      </article>
      <article class="sample-card detail-card">
        <div class="sample-label"><span>放大观察</span><span>8×</span></div>
        <div class="zoom-frame">
          <div class="zoom-cursor" data-preview="detail">
            <p>
              &#8203;<span v-bind="cursorAttrs"><span class="stream-cursor-ink" /></span>
            </p>
          </div>
        </div>
        <p class="sample-note">{{ phase }}</p>
      </article>
    </section>

    <section class="controls" aria-label="播放控制">
      <div class="control-top">
        <div class="playback-buttons">
          <button class="primary-button" data-action="play" @click="toggle">
            {{ playing ? '暂停' : time >= duration ? '重播' : '播放' }}
          </button>
          <button data-action="replay" @click="replay">从头播放</button>
          <button data-action="frame" @click="seek(time + 1000 / 60)">下一帧</button>
        </div>
        <div class="options">
          <label
            >速度
            <select v-model="speed" aria-label="播放速度">
              <option :value="1">1× 正常</option>
              <option :value="0.5">0.5×</option>
              <option :value="0.25">0.25× 慢放</option>
              <option :value="0.1">0.1×</option>
            </select></label
          >
          <label class="loop-label"><input v-model="loop" type="checkbox" /> 循环</label>
        </div>
      </div>
      <div class="timeline-caption">
        <span>{{ phase }}</span
        ><output
          >{{ Math.round(time) }} <span>/ {{ duration }} ms</span></output
        >
      </div>
      <input
        class="timeline"
        type="range"
        min="0"
        :max="duration"
        step="1"
        :value="time"
        aria-label="动画进度"
        @input="seek(Number(($event.target as HTMLInputElement).value))"
      />
      <div class="phase-track">
        <button @click="seek(0)">01 上沿下缩</button
        ><button @click="seek(220)">02 一轮慢呼吸</button
        ><button @click="seek(616)">03 消失</button>
      </div>
    </section>
    <footer>拖动进度条可以停在任意一帧。两处预览同步播放，使用聊天气泡里的同一套动画。</footer>
  </main>
</template>

<style scoped src="../../components/chat/messageBubble/styles/animations.css"></style>
<style scoped>
.preview-page {
  max-width: 1040px;
  padding: 64px 28px 32px;
  margin: auto;
  color: hsl(var(--foreground));
  font-family: inherit;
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
  border-radius: 9px;
  padding: 8px 13px;
  font-size: 13px;
  color: inherit;
  background: hsl(var(--background));
  cursor: pointer;
}
button:hover {
  background: hsl(var(--muted));
}
button:focus-visible,
select:focus-visible,
input:focus-visible {
  outline: 2px solid hsl(var(--primary));
  outline-offset: 3px;
}
.preview-grid {
  display: grid;
  grid-template-columns: 1.35fr 1fr;
  gap: 16px;
}
.sample-card {
  min-height: 300px;
  border: 1px solid hsl(var(--border));
  border-radius: 20px;
  padding: 23px;
  display: flex;
  flex-direction: column;
  background: hsl(var(--card));
}
.sample-label {
  display: flex;
  justify-content: space-between;
  font-size: 12px;
  color: hsl(var(--muted-foreground));
}
.message-context {
  flex: 1;
  display: flex;
  flex-direction: column;
  justify-content: center;
  align-items: flex-start;
}
.agent-label {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 9px;
  color: hsl(var(--muted-foreground));
  font-size: 11px;
}
.agent-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: hsl(var(--primary));
}
.sample-bubble {
  padding: 12px 17px;
  border-radius: 13px 13px 13px 5px;
  background: hsl(var(--muted));
  font-size: 14px;
  line-height: 1.6;
}
.sample-bubble p,
.zoom-cursor p {
  margin: 0;
}
/* The chat positions its cursor absolutely; here it sits inline after static text. */
.stream-cursor.preview-cursor {
  position: relative;
  display: inline-block;
  height: 1em;
  margin-left: 2px;
  vertical-align: text-bottom;
}
.sample-note {
  color: hsl(var(--muted-foreground));
  font-size: 12px;
  margin: 0;
}
.zoom-frame {
  flex: 1;
  display: grid;
  place-items: center;
  min-height: 205px;
}
/* Draw the 8× cursor at its real size. Scaling a 1× cursor with transform lets
 * WebKit stretch the animated layer's small bitmap, which blurs its edges. */
.zoom-cursor {
  font-size: 112px;
  line-height: 1;
}
.zoom-cursor .stream-cursor {
  --cursor-dot: 16px;
  --cursor-radius: 8px;
  width: 16px;
}
.controls {
  margin-top: 20px;
  padding: 22px;
  border: 1px solid hsl(var(--border));
  border-radius: 16px;
}
.control-top,
.options,
.playback-buttons {
  display: flex;
  align-items: center;
  gap: 9px;
}
.control-top {
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 16px;
}
.options {
  gap: 18px;
  font-size: 12px;
}
.options label {
  display: flex;
  align-items: center;
  gap: 7px;
}
.loop-label input {
  accent-color: hsl(var(--primary));
}
.primary-button {
  background: hsl(var(--primary));
  border-color: transparent;
  color: hsl(var(--primary-foreground));
  min-width: 70px;
}
.primary-button:hover {
  background: hsl(var(--primary) / 0.85);
}
.timeline-caption {
  display: flex;
  justify-content: space-between;
  margin: 28px 0 12px;
  font-size: 13px;
}
output {
  font-variant-numeric: tabular-nums;
}
output span {
  color: hsl(var(--muted-foreground));
}
.phase-track {
  display: grid;
  grid-template-columns: 220fr 396fr 132fr;
  margin-top: 12px;
}
.phase-track button {
  border: 0;
  border-radius: 0;
  border-left: 1px solid hsl(var(--border));
  background: transparent;
  color: hsl(var(--muted-foreground));
  text-align: left;
  font-size: 11px;
  padding: 0 8px;
}
.timeline {
  display: block;
  width: 100%;
  accent-color: hsl(var(--primary));
  cursor: ew-resize;
}
footer {
  color: hsl(var(--muted-foreground));
  font-size: 12px;
  line-height: 1.7;
  margin-top: 20px;
}
@media (max-width: 600px) {
  .preview-page {
    padding: 30px 18px;
  }
  h1 {
    font-size: 26px;
  }
  .preview-grid {
    grid-template-columns: 1fr;
  }
  .sample-card {
    min-height: 230px;
    padding: 20px;
  }
  .zoom-frame {
    min-height: 170px;
  }
  .controls {
    padding: 17px;
  }
  header {
    margin-bottom: 24px;
  }
  .options {
    width: 100%;
    justify-content: space-between;
  }
}
</style>
