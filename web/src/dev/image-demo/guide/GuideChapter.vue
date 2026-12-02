<script setup lang="ts">
import { computed } from 'vue'
import { ArrowUpRight, ChevronRight, Monitor, Zap } from '@/shared/icons'
import { actionLabel, type GuideAction, type GuideChapter } from './types'
import { BUTTON } from './ui'

const props = defineProps<{
  chapter: GuideChapter
  number: number
  open: boolean
  done: Set<string>
  ready: boolean
}>()
const emit = defineEmits<{
  toggle: []
  mark: [ids: string[], done: boolean]
  act: [action: GuideAction]
}>()

const ids = computed(() => props.chapter.items.map((item) => item.id))
const doneCount = computed(() => ids.value.filter((id) => props.done.has(id)).length)
const allDone = computed(() => doneCount.value === ids.value.length)
const someDone = computed(() => doneCount.value > 0 && !allDone.value)

const headingId = computed(() => `chapter-${props.chapter.id}`)
const bodyId = computed(() => `chapter-${props.chapter.id}-body`)
const iconOf = (action: GuideAction) =>
  action.kind === 'open' ? ArrowUpRight : action.kind === 'fault' ? Zap : Monitor
// Width switches act on the guide itself, so they work before the app is ready.
const needsFrame = (action: GuideAction) => action.kind !== 'device'
</script>

<template>
  <section :aria-labelledby="headingId" class="rounded-xl border border-border/70">
    <h2 :id="headingId" class="text-sm font-medium text-ink">
      <button
        type="button"
        class="flex w-full items-center gap-2 rounded-xl px-3 py-2 text-left hover:bg-fill-1"
        :aria-expanded="open"
        :aria-controls="bodyId"
        @click="emit('toggle')"
      >
        <ChevronRight
          class="h-4 w-4 shrink-0 text-ink-3 transition-transform motion-reduce:transition-none"
          :class="open && 'rotate-90'"
          aria-hidden="true"
        />
        <span class="min-w-0 flex-1">{{ number }}. {{ chapter.title }}</span>
        <span class="shrink-0 text-meta tabular-nums text-ink-3">
          <span class="sr-only">已看</span>{{ doneCount }}/{{ ids.length }}
        </span>
      </button>
    </h2>
    <div v-if="open" :id="bodyId" class="border-t border-border/60 px-3 pt-2 pb-3">
      <label class="flex w-fit items-center gap-2 py-1 text-xs text-ink-2">
        <input
          type="checkbox"
          class="accent-accent-color"
          :checked="allDone"
          :indeterminate="someDone"
          @change="emit('mark', ids, !allDone)"
        />
        整章看完
      </label>
      <ol class="mt-2 flex flex-col gap-3">
        <li v-for="item in chapter.items" :key="item.id">
          <article
            :aria-labelledby="`item-${item.id}`"
            class="rounded-lg border border-border/60 p-3"
          >
            <div class="flex items-start gap-2">
              <h3
                :id="`item-${item.id}`"
                class="min-w-0 flex-1 text-sm font-medium"
                :class="done.has(item.id) ? 'text-ink-2' : 'text-ink'"
              >
                {{ item.name }}
              </h3>
              <label class="flex shrink-0 items-center gap-1 text-xs text-ink-3">
                <input
                  type="checkbox"
                  class="accent-accent-color"
                  :checked="done.has(item.id)"
                  :aria-label="`看完：${item.name}`"
                  @change="emit('mark', [item.id], !done.has(item.id))"
                />
                <span aria-hidden="true">看完</span>
              </label>
            </div>
            <p class="mt-1 text-xs text-ink-2">
              <span class="font-medium text-ink-soft">相对 main：</span>{{ item.change }}
            </p>
            <p class="mt-2 text-xs font-medium text-ink-soft">怎么看</p>
            <ol class="mt-1 flex list-decimal flex-col gap-1 pl-4 text-xs text-ink-2">
              <li v-for="(step, index) in item.steps" :key="index">{{ step }}</li>
            </ol>
            <p v-if="item.note" class="mt-2 text-xs text-warn-ink">注意：{{ item.note }}</p>
            <div v-if="item.actions?.length" class="mt-2 flex flex-wrap gap-1">
              <button
                v-for="(action, index) in item.actions"
                :key="index"
                type="button"
                :class="BUTTON"
                :disabled="needsFrame(action) && !ready"
                @click="emit('act', action)"
              >
                <component :is="iconOf(action)" class="h-4 w-4" aria-hidden="true" />
                {{ actionLabel(action) }}
              </button>
            </div>
          </article>
        </li>
      </ol>
    </div>
  </section>
</template>
