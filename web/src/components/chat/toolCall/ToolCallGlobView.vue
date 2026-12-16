<script setup lang="ts">
import { computed } from 'vue'
import { FileText } from '@/shared/icons'
import type { FriendlyGlobView } from './toolCallFriendly'
import ToolCallFileListTransition from './ToolCallFileListTransition.vue'
import { useToolCallFileListAnimation } from './useToolCallFileListAnimation'
import ToolStreamText from '../toolStream/ToolStreamText.vue'

const props = defineProps<{
  glob: FriendlyGlobView
  isRunning?: boolean
  argsStreaming?: boolean
  animateInitialFileList?: boolean
}>()

const MAX_VISIBLE_FILES = 8

const visibleFiles = computed(() => props.glob.files.slice(0, MAX_VISIBLE_FILES))
const hiddenFileCount = computed(() =>
  Math.max(0, props.glob.fileCount - visibleFiles.value.length)
)
const fileListAnimation = useToolCallFileListAnimation({
  itemCount: computed(() => visibleFiles.value.length),
  isRunning: computed(() => props.isRunning),
  appear: computed(() => props.animateInitialFileList),
})

const resultSummary = computed(() => {
  if (props.isRunning && !props.glob.pattern) return '正在读取匹配条件...'
  if (props.isRunning && props.glob.files.length === 0) return '正在查找...'
  if (props.glob.noMatches) return '没有找到文件'
  return `找到 ${props.glob.fileCount} 个文件`
})
</script>

<template>
  <div class="mt-2 space-y-0.5 text-xs">
    <div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-ink-2">
      <span class="font-mono text-ink-soft [overflow-wrap:anywhere]">
        <ToolStreamText v-if="glob.pattern" :text="glob.pattern" :streaming="argsStreaming" />
        <template v-else>正在读取 pattern...</template>
      </span>
      <span class="text-ink-3">in</span>
      <span class="font-mono text-ink-2 [overflow-wrap:anywhere]">
        <ToolStreamText v-if="glob.path" :text="glob.path" :streaming="argsStreaming" />
        <template v-else>当前工作目录</template>
      </span>
    </div>

    <div class="flex min-w-0 items-center gap-1 text-meta text-ink-3">
      <span>{{ resultSummary }}</span>
    </div>

    <div v-if="glob.noMatches" class="py-1 text-meta text-ink-3">没有匹配的文件。</div>

    <div v-else>
      <ToolCallFileListTransition
        class="space-y-0"
        :is-running="isRunning"
        :animate="fileListAnimation.shouldAnimate.value"
        :appear="fileListAnimation.shouldAppear.value"
        @settled="fileListAnimation.settled"
      >
        <div
          v-for="file in visibleFiles"
          :key="file.id"
          class="mt-1 flex min-w-0 items-center gap-1.5 rounded-sm px-0.5 py-0 font-mono text-xs leading-4 text-ink-soft transition-colors hover:bg-fill-1"
        >
          <FileText class="h-3 w-3 shrink-0 text-ink-3" aria-hidden="true" />
          <span class="truncate">{{ file.path }}</span>
        </div>
      </ToolCallFileListTransition>

      <div v-if="hiddenFileCount > 0" class="mt-1 px-0.5 text-meta text-ink-3">
        另有 {{ hiddenFileCount }} 个文件
      </div>
    </div>
  </div>
</template>
