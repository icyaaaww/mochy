<script setup lang="ts">
import { computed, ref } from 'vue'
import { ChevronRight } from '@/shared/icons'
import { describeBody } from './jsonLines'
import type { LoggedRequest } from './useFrameBridge'

const props = defineProps<{ requests: LoggedRequest[] }>()
const emit = defineEmits<{ clear: [] }>()

const open = ref(false)
const entries = computed(() =>
  props.requests.map((request) => ({
    ...request,
    view: request.body === undefined ? undefined : describeBody(request.body),
  }))
)
</script>

<template>
  <section aria-labelledby="guide-request-log" class="flex min-h-0 flex-col">
    <div class="flex items-center gap-2">
      <h2 id="guide-request-log" class="min-w-0 flex-1 text-sm font-medium text-ink">
        <button
          type="button"
          class="flex w-full items-center gap-2 rounded-md py-1 text-left"
          aria-controls="guide-request-list"
          :aria-expanded="open"
          @click="open = !open"
        >
          <ChevronRight
            class="h-4 w-4 shrink-0 text-ink-3 transition-transform motion-reduce:transition-none"
            :class="open && 'rotate-90'"
            aria-hidden="true"
          />
          请求记录
          <span class="text-meta tabular-nums text-ink-3">{{ requests.length }}</span>
        </button>
      </h2>
      <button
        v-if="open && requests.length"
        type="button"
        class="rounded-md px-2 py-1 text-xs text-ink-3 hover:bg-fill-1 hover:text-ink"
        @click="emit('clear')"
      >
        清空记录
      </button>
    </div>
    <div v-if="open" id="guide-request-list" class="mt-1 min-h-0 overflow-y-auto">
      <p class="text-meta text-ink-3">
        应用发给模拟后端的写请求和跟随的运行事件流（断线重连时带 Last-Event-ID），新的在上，最多 50
        条；高亮的是和画图有关的字段。
      </p>
      <p v-if="!requests.length" class="mt-2 text-xs text-ink-3">还没有请求。</p>
      <ol v-else class="mt-2 flex flex-col gap-1">
        <li
          v-for="entry in entries"
          :key="entry.id"
          class="rounded-md border border-border/60 text-xs"
        >
          <details v-if="entry.view" class="group">
            <summary
              class="flex cursor-pointer list-none flex-col gap-1 px-2 py-1 [&::-webkit-details-marker]:hidden"
            >
              <span class="flex min-w-0 items-center gap-2">
                <ChevronRight
                  class="h-3 w-3 shrink-0 text-ink-3 group-open:rotate-90"
                  aria-hidden="true"
                />
                <span class="shrink-0 tabular-nums text-ink-3">{{ entry.at }}</span>
                <span class="shrink-0 font-medium text-ink">{{ entry.method }}</span>
                <span class="min-w-0 truncate font-mono text-ink-soft" :title="entry.path">
                  {{ entry.path }}
                </span>
              </span>
              <span v-if="entry.view.marks.length" class="flex flex-wrap gap-1 pl-5">
                <span
                  v-for="mark in entry.view.marks"
                  :key="mark"
                  class="rounded-sm bg-accent-fill-1 px-1 font-mono text-meta text-accent-ink"
                >
                  {{ mark }}
                </span>
              </span>
            </summary>
            <pre
              class="overflow-x-auto border-t border-border/60 px-2 py-1 font-mono text-meta text-ink-2"
            ><code><span
              v-for="(line, index) in entry.view.lines"
              :key="index"
              class="block"
              :class="line.hot && 'bg-accent-fill-1 text-accent-ink'"
            >{{ line.text }}</span></code></pre>
          </details>
          <p v-else class="flex min-w-0 items-center gap-2 px-2 py-1 pl-7">
            <span class="shrink-0 tabular-nums text-ink-3">{{ entry.at }}</span>
            <span class="shrink-0 font-medium text-ink">{{ entry.method }}</span>
            <span class="min-w-0 truncate font-mono text-ink-soft" :title="entry.path">
              {{ entry.path }}
            </span>
          </p>
        </li>
      </ol>
    </div>
  </section>
</template>
