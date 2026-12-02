<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ChevronDown } from '@/shared/icons'
import GuideChapter from './GuideChapter.vue'
import GuideControls from './GuideControls.vue'
import RequestLog from './RequestLog.vue'
import { composerChapters } from './chaptersComposer'
import { moreChapters, unseenChanges } from './chaptersMore'
import { resultChapters } from './chaptersResults'
import { forgetSelection, useDoneItems } from './progress'
import { DEVICES, type DeviceId, type GuideAction } from './types'
import { useFrameBridge } from './useFrameBridge'

const chapters = [...composerChapters, ...resultChapters, ...moreChapters]
const itemCount = chapters.reduce((sum, chapter) => sum + chapter.items.length, 0)

const frame = ref<HTMLIFrameElement | null>(null)
const dark = ref(window.matchMedia?.('(prefers-color-scheme: dark)').matches ?? false)
const device = ref<DeviceId>('auto')
const frameWidth = ref(0)
const guideOpen = ref(true)
const openChapters = ref(new Set(chapters.slice(0, 1).map((chapter) => chapter.id)))
const { done, setDone } = useDoneItems()

// The frame boots with its own theme; the guide's choice wins once it is listening.
const bridge = useFrameBridge(frame, () => bridge.send({ type: 'demo:theme', dark: dark.value }))
const { mounted, ready, route, fault, requests } = bridge

const deviceWidth = computed(() => DEVICES.find((d) => d.value === device.value)?.width)
const doneCount = computed(
  () => chapters.flatMap((c) => c.items).filter((item) => done.value.has(item.id)).length
)

watch(
  dark,
  (value) => {
    document.documentElement.classList.toggle('dark', value)
    bridge.send({ type: 'demo:theme', dark: value })
  },
  { immediate: true }
)

const observer = new ResizeObserver(([entry]) => {
  if (entry) frameWidth.value = Math.round(entry.contentRect.width)
})
watch(frame, (el, old) => {
  if (old) observer.unobserve(old)
  if (el) observer.observe(el)
})
onBeforeUnmount(() => observer.disconnect())

function toggleChapter(id: string) {
  const next = new Set(openChapters.value)
  if (!next.delete(id)) next.add(id)
  openChapters.value = next
}

function act(action: GuideAction) {
  if (action.kind === 'open') bridge.send({ type: 'demo:open', path: action.path })
  else if (action.kind === 'fault') bridge.send({ type: 'demo:fault', fault: action.fault })
  else device.value = action.device
}
</script>

<template>
  <main class="flex h-full flex-col text-ink lg:flex-row">
    <section
      aria-labelledby="guide-title"
      class="flex shrink-0 flex-col border-b border-border/70 lg:h-full lg:w-100 lg:border-r lg:border-b-0"
    >
      <header class="flex shrink-0 flex-col gap-1 px-4 py-3">
        <div class="flex items-center gap-2">
          <h1 id="guide-title" class="text-base font-medium">生图演示</h1>
          <span class="text-meta tabular-nums text-ink-3">
            已看 {{ doneCount }}/{{ itemCount }}
          </span>
          <button
            type="button"
            class="ml-auto flex items-center gap-1 rounded-md px-2 py-1 text-xs text-ink-2 hover:bg-fill-1 lg:hidden"
            aria-controls="guide-body"
            :aria-expanded="guideOpen"
            @click="guideOpen = !guideOpen"
          >
            {{ guideOpen ? '收起说明' : '展开说明' }}
            <ChevronDown
              class="h-4 w-4 transition-transform motion-reduce:transition-none"
              :class="guideOpen && 'rotate-180'"
              aria-hidden="true"
            />
          </button>
        </div>
        <p class="flex min-w-0 items-center gap-2 text-xs">
          <span
            class="h-2 w-2 shrink-0 rounded-full"
            :class="ready ? 'bg-lamp-ok' : 'bg-lamp-warn'"
            aria-hidden="true"
          />
          <span role="status" class="shrink-0 text-ink-2">
            {{ ready ? '应用已就绪' : '应用加载中…' }}
          </span>
          <span class="shrink-0 text-ink-3" aria-hidden="true">·</span>
          <span class="sr-only">当前路由</span>
          <code class="min-w-0 truncate font-mono text-meta text-ink-3" :title="route">
            {{ route || '—' }}
          </code>
        </p>
      </header>

      <div
        id="guide-body"
        class="max-h-[55dvh] min-h-0 flex-col overflow-y-auto lg:max-h-none lg:flex-1 lg:overflow-hidden"
        :class="guideOpen ? 'flex' : 'hidden lg:flex'"
      >
        <!-- relative: sr-only text is absolutely positioned; without a containing block here
             it escapes the scroll clip up to the fixed #app, which then scrolls on focus. -->
        <div class="relative flex flex-col gap-3 px-4 pb-3 lg:min-h-0 lg:flex-1 lg:overflow-y-auto">
          <p class="text-xs text-ink-2">
            右边是真实的聊天应用，后端是模拟的。按章节逐项看：每项写了相对 main
            的变化和怎么看，按钮会直接打开对应会话、设定下一次生成的结果或切换宽度。
          </p>
          <GuideControls
            :ready="ready"
            :fault="fault"
            :device="device"
            :frame-width="frameWidth"
            :dark="dark"
            @open="act({ kind: 'open', path: $event })"
            @fault="act({ kind: 'fault', fault: $event })"
            @device="device = $event"
            @theme="dark = !dark"
            @restart="bridge.restart()"
            @reload="bridge.send({ type: 'demo:reload' })"
            @clear-memory="bridge.restart(forgetSelection)"
          />
          <div class="flex flex-col gap-2 border-t border-border/60 pt-3">
            <GuideChapter
              v-for="(chapter, index) in chapters"
              :key="chapter.id"
              :chapter="chapter"
              :number="index + 1"
              :open="openChapters.has(chapter.id)"
              :done="done"
              :ready="ready"
              @toggle="toggleChapter(chapter.id)"
              @mark="setDone"
              @act="act"
            />
            <section aria-labelledby="guide-unseen" class="rounded-xl border border-border/70 p-3">
              <h2 id="guide-unseen" class="text-sm font-medium">演示里看不到的改动</h2>
              <ul class="mt-2 flex list-disc flex-col gap-1 pl-4 text-xs text-ink-2">
                <li v-for="(change, index) in unseenChanges" :key="index">{{ change }}</li>
              </ul>
            </section>
          </div>
        </div>

        <div class="flex shrink-0 flex-col border-t border-border/60 px-4 py-2 lg:max-h-[50%]">
          <RequestLog :requests="requests" @clear="bridge.clearRequests()" />
        </div>
      </div>
    </section>

    <!-- A chosen width is kept even when the column is narrower (the column scrolls instead),
         so the app lays out at exactly that width; mx-auto centres it without clipping. -->
    <section
      aria-label="应用"
      class="flex min-h-0 min-w-0 flex-1 overflow-x-auto"
      :class="deviceWidth && 'p-4'"
    >
      <iframe
        v-if="mounted"
        ref="frame"
        src="/image-demo-frame.html"
        title="生图演示应用"
        class="mx-auto h-full shrink-0"
        :class="deviceWidth ? 'rounded-xl shadow-1 ring-1 ring-border/70' : 'w-full'"
        :style="deviceWidth ? { width: `${deviceWidth}px` } : undefined"
      />
    </section>
  </main>
</template>
