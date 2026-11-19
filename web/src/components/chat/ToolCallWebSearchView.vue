<script setup lang="ts">
import { computed } from 'vue'
import ToolCallFavicon from './ToolCallFavicon.vue'
import ToolCallFileListTransition from './ToolCallFileListTransition.vue'
import type { FriendlyWebSearchView } from './toolCallFriendly'
import { useToolCallFileListAnimation } from './useToolCallFileListAnimation'

const props = defineProps<{
  webSearch: FriendlyWebSearchView
  isRunning?: boolean
  animateInitialFileList?: boolean
}>()

const MAX_VISIBLE_RESULTS = 4

const visibleResults = computed(() => props.webSearch.results.slice(0, MAX_VISIBLE_RESULTS))
const hiddenResultCount = computed(() =>
  Math.max(0, props.webSearch.resultCount - visibleResults.value.length)
)
const resultListAnimation = useToolCallFileListAnimation({
  itemCount: computed(() => visibleResults.value.length),
  isRunning: computed(() => props.isRunning),
  appear: computed(() => props.animateInitialFileList),
})

const resultSummary = computed(() => {
  if (props.isRunning && !props.webSearch.query) return '正在读取搜索词...'
  if (props.isRunning && props.webSearch.results.length === 0) return '正在搜索...'
  if (props.webSearch.noResults) return '没有找到结果'
  // No result data, nothing to summarize.
  if (props.webSearch.resultCount === 0) return ''
  return `找到 ${props.webSearch.resultCount} 条结果`
})

function formatDomainPattern(domain: string, excluded = false): string {
  const escaped = domain.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return `${excluded ? '!' : ''}/${escaped}/`
}
</script>

<template>
  <div class="mt-2 space-y-1 text-xs">
    <div
      v-if="webSearch.allowedDomains.length || webSearch.blockedDomains.length"
      class="flex min-w-0 flex-wrap items-center gap-1 text-meta text-ink-3"
    >
      <template v-if="webSearch.allowedDomains.length">
        <span
          v-for="domain in webSearch.allowedDomains"
          :key="`allow-${domain}`"
          class="rounded-sm bg-fill-1 px-1 py-0.5 font-mono text-ink-3"
        >
          {{ formatDomainPattern(domain) }}
        </span>
      </template>
      <template v-if="webSearch.blockedDomains.length">
        <span
          v-for="domain in webSearch.blockedDomains"
          :key="`block-${domain}`"
          class="rounded-sm bg-fill-1 px-1 py-0.5 font-mono text-ink-3"
        >
          {{ formatDomainPattern(domain, true) }}
        </span>
      </template>
    </div>

    <div v-if="resultSummary" class="flex min-w-0 items-center gap-1.5 text-meta text-ink-3">
      <span>{{ resultSummary }}</span>
      <span v-if="hiddenResultCount > 0" class="text-ink-3"> · +{{ hiddenResultCount }} </span>
    </div>

    <div v-if="webSearch.noResults" class="py-1 text-meta text-ink-3">没有可显示的搜索结果。</div>

    <ToolCallFileListTransition
      v-else
      class="space-y-0"
      :is-running="isRunning"
      :animate="resultListAnimation.shouldAnimate.value"
      :appear="resultListAnimation.shouldAppear.value"
      @settled="resultListAnimation.settled"
    >
      <a
        v-for="result in visibleResults"
        :key="result.id"
        :href="result.url"
        target="_blank"
        rel="noreferrer"
        class="mt-1 flex min-w-0 items-center gap-1.5 rounded-sm py-0 pl-0.5 pr-0.5 text-xs leading-4 transition-colors hover:bg-fill-1"
      >
        <ToolCallFavicon
          :host="result.host"
          icon-class="h-3 w-3 shrink-0 rounded-[3px] object-contain"
          fallback-class="h-3 w-3 shrink-0 text-ink-3"
        />
        <span class="min-w-0 truncate">
          <span class="text-ink-soft">{{ result.title }}</span>
          <span v-if="result.snippet" class="text-ink-3"> · {{ result.snippet }} </span>
        </span>
      </a>
    </ToolCallFileListTransition>
  </div>
</template>
