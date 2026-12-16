<script setup lang="ts">
import { computed } from 'vue'
import type { FriendlyStdinView } from './toolCallFriendly'
import ToolInnerFold from './toolFold/ToolInnerFold.vue'
import { useInnerFold } from './useToolAutoDisclosure'
import ToolStreamText from '../toolStream/ToolStreamText.vue'

const props = defineProps<{
  stdin: FriendlyStdinView
  isRunning?: boolean
  argsStreaming?: boolean
  flushMode?: 'bubble' | 'term'
}>()

const inputOpen = useInnerFold('stdin:input')
// Same threshold as file details and command output: >3 lines (escapeStdin maps newlines to ⏎) or >300 chars.
const inputCollapsible = computed(
  () => props.stdin.input.split(/\r?\n|⏎/).length > 3 || props.stdin.input.length > 300
)
const INPUT_FOLDED_HEIGHT = 'calc(2.75 * 1.21875rem)'
</script>

<template>
  <div class="mt-1">
    <div
      :class="[
        'tool-code-well py-1.5 font-mono text-xs leading-relaxed text-ink-soft [overflow-wrap:anywhere]',
        flushMode === 'bubble' ? '-mx-4 px-4' : flushMode === 'term' ? '-mx-3 px-3' : 'px-2.5',
      ]"
    >
      <ToolInnerFold
        v-if="stdin.hasInput"
        v-model:open="inputOpen"
        :collapsible="inputCollapsible"
        :folded-height="INPUT_FOLDED_HEIGHT"
      >
        <div class="flex min-w-0 items-start gap-1.5">
          <span class="shrink-0 text-primary" aria-hidden="true">›</span>
          <span class="sr-only">输入</span>
          <span class="min-w-0 flex-1 whitespace-pre-wrap pr-[var(--fold-reserve,0px)]"
            ><ToolStreamText
              :text="stdin.input"
              :streaming="argsStreaming && !stdin.output && !stdin.exited"
          /></span>
        </div>
      </ToolInnerFold>
      <div
        v-if="stdin.hasInput && (stdin.output || stdin.exited)"
        aria-hidden="true"
        class="mx-4 my-1.5 h-px bg-gradient-to-r from-transparent via-edge to-transparent"
      />
      <pre
        v-if="stdin.output"
        tabindex="0"
        aria-label="命令输出"
        class="max-h-64 overflow-y-auto whitespace-pre-wrap text-ink-soft"
      ><ToolStreamText :text="stdin.output" :pace="false"
      /></pre>
      <div v-if="stdin.exited" class="mt-1 text-meta text-ink-2">
        已退出 · 退出码 {{ stdin.exitCode }}
      </div>
      <div v-else-if="isRunning && !stdin.output" class="text-meta text-ink-2">等待输出...</div>
      <div v-else-if="!stdin.output && !stdin.hasInput" class="text-meta text-ink-3">
        暂无新输出
      </div>
      <div
        v-if="stdin.savedPath"
        class="mt-1 whitespace-pre-wrap text-ink-3 [overflow-wrap:anywhere]"
        v-text="`完整输出已保存：${stdin.savedPath}`"
      />
    </div>
  </div>
</template>
