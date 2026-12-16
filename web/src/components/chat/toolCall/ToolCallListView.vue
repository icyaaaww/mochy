<script setup lang="ts">
import { computed } from 'vue'
import { FileText, FolderOpen } from '@/shared/icons'
import type { FriendlyListView } from './toolCallFriendly'
import ToolCallFileListTransition from './ToolCallFileListTransition.vue'
import { useToolCallFileListAnimation } from './useToolCallFileListAnimation'
import ToolStreamText from '../toolStream/ToolStreamText.vue'

const props = defineProps<{
  list: FriendlyListView
  isRunning?: boolean
  argsStreaming?: boolean
  animateInitialFileList?: boolean
}>()

const MAX_VISIBLE_ENTRIES = 10

const visibleEntries = computed(() => props.list.entries.slice(0, MAX_VISIBLE_ENTRIES))
const totalEntryCount = computed(() => Math.max(props.list.entryCount, props.list.entries.length))
const hiddenEntryCount = computed(() =>
  Math.max(0, totalEntryCount.value - visibleEntries.value.length)
)
const fileListAnimation = useToolCallFileListAnimation({
  itemCount: computed(() => visibleEntries.value.length),
  isRunning: computed(() => props.isRunning),
  appear: computed(() => props.animateInitialFileList),
})

const resultSummary = computed(() => {
  if (props.isRunning && !props.list.path) return '正在读取目录...'
  if (props.isRunning && props.list.entries.length === 0) return '正在列出目录...'
  if (props.list.noEntries) return '目录为空'
  return ''
})
const listFooterSummary = computed(() => {
  const total = props.list.summary || `共 ${totalEntryCount.value} 项`
  return hiddenEntryCount.value > 0 ? `...+${hiddenEntryCount.value}，${total}` : total
})

function entryIndent(depth: number): string {
  return `${Math.min(Math.max(depth, 0), 4) * 10 + 2}px`
}
</script>

<template>
  <div class="mt-2 space-y-0.5 text-xs">
    <div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-ink-2">
      <span class="font-mono text-ink-soft [overflow-wrap:anywhere]">
        <ToolStreamText v-if="list.path" :text="list.path" :streaming="argsStreaming" />
        <template v-else>正在读取 path...</template>
      </span>
    </div>

    <div
      v-if="list.ignore.length"
      class="flex min-w-0 flex-wrap items-center gap-1 text-meta text-ink-3"
    >
      <span>忽略</span>
      <span
        v-for="item in list.ignore"
        :key="item"
        class="rounded-sm bg-fill-1 px-1 py-0.5 font-mono text-ink-3"
      >
        {{ item }}
      </span>
    </div>

    <div v-if="resultSummary" class="flex min-w-0 items-center gap-1.5 text-meta text-ink-3">
      <span>{{ resultSummary }}</span>
    </div>

    <div v-if="list.noEntries" class="py-1 text-meta text-ink-3">这个目录没有可显示的条目。</div>

    <ToolCallFileListTransition
      v-else
      class="space-y-0"
      :is-running="isRunning"
      :animate="fileListAnimation.shouldAnimate.value"
      :appear="fileListAnimation.shouldAppear.value"
      @settled="fileListAnimation.settled"
    >
      <div
        v-for="entry in visibleEntries"
        :key="entry.id"
        class="mt-1 flex min-w-0 items-center gap-1.5 rounded-sm py-0 pr-0.5 font-mono text-xs leading-4 text-ink-soft transition-colors hover:bg-fill-1"
        :style="{ paddingLeft: entryIndent(entry.depth) }"
      >
        <FolderOpen
          v-if="entry.isDirectory"
          class="h-3 w-3 shrink-0 text-ink-3"
          aria-hidden="true"
        />
        <FileText v-else class="h-3 w-3 shrink-0 text-ink-3" aria-hidden="true" />
        <span class="truncate">{{ entry.path }}</span>
        <span
          v-if="entry.size"
          class="ml-auto shrink-0 pl-2 font-sans text-meta tabular-nums text-ink-2"
        >
          {{ entry.size }}
        </span>
      </div>
    </ToolCallFileListTransition>

    <div
      v-if="!list.noEntries && visibleEntries.length > 0"
      class="mt-0.5 px-0.5 text-meta text-ink-3"
    >
      {{ listFooterSummary }}
    </div>
  </div>
</template>
