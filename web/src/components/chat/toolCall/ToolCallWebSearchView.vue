<script setup lang="ts">
import { computed } from 'vue'
import { useInnerFold, useToolInnerFoldForceOpen } from './useToolAutoDisclosure'
import ToolInnerFold from './toolFold/ToolInnerFold.vue'
import ToolCallFavicon from './ToolCallFavicon.vue'
import ToolCallFileListTransition from './ToolCallFileListTransition.vue'
import type { FriendlyWebSearchView } from './toolCallFriendly'
import { useToolCallFileListAnimation } from './useToolCallFileListAnimation'
import ToolStreamText from '../toolStream/ToolStreamText.vue'

const props = defineProps<{
  webSearch: FriendlyWebSearchView
  isRunning?: boolean
  argsStreaming?: boolean
  animateInitialFileList?: boolean
}>()

// Every result the client has, folded like any long inner content: four rows whole
// and an optical half of the fifth (0.75rem clears top leading + bottom fade). Each row
// is 0.25rem apart and 1rem tall.
const FOLDED_ROWS = 4
const FOLDED_HEIGHT = 'calc(4 * 1.25rem + 0.25rem + 0.75rem)'
const open = useInnerFold('websearch')
const forceOpen = useToolInnerFoldForceOpen()
const foldable = computed(() => props.webSearch.results.length > FOLDED_ROWS)
const shownResults = (restingFolded: boolean) =>
  restingFolded ? props.webSearch.results.slice(0, FOLDED_ROWS + 1) : props.webSearch.results
// What the summary counts as more: the rows not shown whole.
const hiddenResultCount = computed(() =>
  Math.max(
    0,
    props.webSearch.resultCount -
      (foldable.value && !open.value && !forceOpen.value
        ? FOLDED_ROWS
        : props.webSearch.results.length)
  )
)
const resultListAnimation = useToolCallFileListAnimation({
  itemCount: computed(() => props.webSearch.results.length),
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

function escapeDomainPattern(domain: string): string {
  return domain.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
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
          v-for="(domain, di) in webSearch.allowedDomains"
          :key="`allow-${di}`"
          class="rounded-sm bg-fill-1 px-1 py-0.5 font-mono text-ink-3"
          >/<ToolStreamText :text="escapeDomainPattern(domain)" :streaming="argsStreaming" />/</span
        >
      </template>
      <template v-if="webSearch.blockedDomains.length">
        <span
          v-for="(domain, di) in webSearch.blockedDomains"
          :key="`block-${di}`"
          class="rounded-sm bg-fill-1 px-1 py-0.5 font-mono text-ink-3"
          >!/<ToolStreamText
            :text="escapeDomainPattern(domain)"
            :streaming="argsStreaming"
          />/</span
        >
      </template>
    </div>

    <div v-if="resultSummary" class="flex min-w-0 items-center gap-1.5 text-meta text-ink-3">
      <span>{{ resultSummary }}</span>
      <span v-if="hiddenResultCount > 0" class="text-ink-3"> · +{{ hiddenResultCount }} </span>
    </div>

    <div v-if="webSearch.noResults" class="py-1 text-meta text-ink-3">没有可显示的搜索结果。</div>

    <ToolInnerFold
      v-else
      v-slot="{ restingFolded }"
      v-model:open="open"
      :collapsible="foldable"
      :folded-height="FOLDED_HEIGHT"
      toggle="below"
    >
      <ToolCallFileListTransition
        class="space-y-0"
        :is-running="isRunning"
        :animate="resultListAnimation.shouldAnimate.value"
        :appear="resultListAnimation.shouldAppear.value"
        @settled="resultListAnimation.settled"
      >
        <a
          v-for="result in shownResults(restingFolded)"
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
    </ToolInnerFold>
  </div>
</template>
