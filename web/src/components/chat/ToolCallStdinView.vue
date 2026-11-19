<script setup lang="ts">
import type { FriendlyStdinView } from './toolCallFriendly'

defineProps<{
  stdin: FriendlyStdinView
  isRunning?: boolean
  flushMode?: 'bubble' | 'term'
}>()
</script>

<template>
  <div class="mt-1">
    <div
      :class="[
        'bg-fill-1 py-1.5 font-mono text-xs leading-relaxed text-ink-soft [overflow-wrap:anywhere]',
        flushMode === 'bubble'
          ? '-mx-4 rounded-md px-4'
          : flushMode === 'term'
            ? '-mx-3 rounded-md px-3'
            : 'rounded-md px-2.5',
      ]"
    >
      <div v-if="stdin.hasInput" class="flex min-w-0 items-start gap-1.5">
        <span class="shrink-0 text-primary" aria-hidden="true">›</span>
        <span class="sr-only">输入</span>
        <span class="min-w-0 flex-1 whitespace-pre-wrap" v-text="stdin.input" />
      </div>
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
        v-text="stdin.output"
      />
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
