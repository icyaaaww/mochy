<script setup lang="ts">
import { computed, ref } from 'vue'
import { storeToRefs } from 'pinia'
import { ChevronDown, ChevronUp } from '@/shared/icons'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import type { FriendlyCommandView } from './toolCallFriendly'
import { useRetainedRef } from './retainedState'
import { useHeightFold } from './useHeightFold'
import { useAppendedFade } from './useAppendedFade'

const props = defineProps<{
  command: FriendlyCommandView
  isRunning?: boolean
  flushMode?: 'bubble' | 'term'
}>()

const { secondaryLongContentAutoCollapse } = storeToRefs(usePreferenceStore())
// Restored folds render through the classes alone.
const commandExpanded = useRetainedRef(
  'command:expanded',
  () => !secondaryLongContentAutoCollapse.value
)
const commandContentEl = ref<HTMLElement>()
const outputExpanded = useRetainedRef(
  'command:output-expanded',
  () => !secondaryLongContentAutoCollapse.value
)
const outputContentEl = ref<HTMLElement>()
const commandFold = useHeightFold(commandContentEl)
const outputFold = useHeightFold(outputContentEl)
// The command streaming in and its output growing fade in where they grow.
const shownCommand = useAppendedFade(() => props.command.command)
const shownOutput = useAppendedFade(() => props.command.output ?? '')

const commandComment = computed(() => (props.command.workdir ? `# ${props.command.workdir}` : ''))
// Exit 0 is the quiet default; a running session shows on the background status instead.
const failedExitCode = computed(() =>
  props.command.exited && props.command.exitCode !== '0' ? props.command.exitCode : ''
)

const commandCollapsible = computed(() => props.command.command.split(/\r?\n/).length > 3)

const outputCollapsible = computed(() => {
  if (!props.command.output) return false
  return props.command.output.split(/\r?\n/).length > 3 || props.command.output.length > 300
})

const commandCollapsed = computed(() => commandCollapsible.value && !commandExpanded.value)
const commandClipped = computed(() => commandCollapsed.value || commandFold.moving.value)
const outputCollapsed = computed(() => outputCollapsible.value && !outputExpanded.value)
const outputBottomPinned = computed(() => outputCollapsed.value || outputFold.moving.value)

// The edge fade belongs to the folded state: it comes in as the block folds and goes
// as it opens, with the height, instead of switching at the start of the motion.
const fadeMask = (direction: string, solid: number, openness: number | undefined, on: boolean) => {
  const edge = openness === undefined ? (on ? 0 : 1) : openness
  if (edge >= 1) return {}
  const mask = `linear-gradient(${direction}, black ${solid}%, rgb(0 0 0 / ${+edge.toFixed(3)}) 100%)`
  return { maskImage: mask, WebkitMaskImage: mask }
}
const commandMask = computed(() =>
  fadeMask('to bottom', 68, commandFold.openness.value, commandCollapsed.value)
)
const outputMask = computed(() =>
  fadeMask('to top', 52, outputFold.openness.value, outputCollapsed.value)
)

const toggleCommand = () =>
  commandFold.toggle(() => (commandExpanded.value = !commandExpanded.value))
const toggleOutput = () => outputFold.toggle(() => (outputExpanded.value = !outputExpanded.value))
</script>

<template>
  <div class="mt-1 space-y-1.5">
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
      <div
        v-if="commandComment"
        class="mb-1 whitespace-pre-wrap text-ink-3 [overflow-wrap:anywhere]"
        v-text="commandComment"
      />
      <div :class="[commandCollapsible ? 'relative' : '']">
        <div
          ref="commandContentEl"
          :class="[
            commandCollapsed ? 'max-h-[3.4rem]' : '',
            commandClipped ? 'overflow-hidden' : '',
          ]"
          :style="commandMask"
        >
          <div class="flex min-w-0 items-start gap-1.5">
            <span class="shrink-0 text-primary">$</span>
            <span
              v-if="command.command"
              :class="['min-w-0 flex-1 whitespace-pre-wrap', commandCollapsible ? 'pr-14' : '']"
              >{{ shownCommand.base
              }}<span v-for="run in shownCommand.runs" :key="run.key" class="tool-append-fade">{{
                run.text
              }}</span></span
            >
            <span v-else class="text-meta text-ink-2">正在读取命令...</span>
          </div>
        </div>
        <button
          v-if="commandCollapsible"
          type="button"
          class="absolute bottom-0 right-0 z-10 flex h-[1.2rem] cursor-pointer items-center gap-0.5 rounded-sm bg-fill-1 pl-1 pr-0.5 text-xs leading-none text-ink-3 hover:text-ink-soft"
          :aria-expanded="commandExpanded"
          :aria-label="commandExpanded ? '收起命令' : '展开完整命令'"
          :title="commandExpanded ? '收起命令' : '展开完整命令'"
          @click="toggleCommand"
        >
          <ChevronDown v-if="!commandExpanded" class="h-3.5 w-3.5" />
          <ChevronUp v-else class="h-3.5 w-3.5" />
          {{ commandExpanded ? '收起' : '展开' }}
        </button>
      </div>
      <div
        v-if="command.output"
        aria-hidden="true"
        class="mx-4 my-1.5 h-px bg-gradient-to-r from-transparent via-edge to-transparent"
      />
      <div v-if="command.output" :class="[outputCollapsible ? 'relative mt-1' : 'mt-1']">
        <div
          ref="outputContentEl"
          :class="[
            outputCollapsed ? 'max-h-[2.9rem]' : '',
            outputBottomPinned ? 'flex flex-col justify-end overflow-hidden' : '',
          ]"
          :style="outputMask"
        >
          <pre
            :class="[
              'shrink-0 whitespace-pre-wrap text-ink-soft',
              outputCollapsible ? 'pr-14' : '',
            ]">{{ shownOutput.base }}<span v-for="run in shownOutput.runs" :key="run.key" class="tool-append-fade">{{ run.text }}</span></pre>
        </div>
        <button
          v-if="outputCollapsible"
          type="button"
          class="absolute right-0 top-0 z-10 flex h-[1.2rem] cursor-pointer items-center gap-0.5 rounded-sm bg-fill-1 pl-1 pr-0.5 text-xs leading-none text-ink-3 hover:text-ink-soft"
          :aria-expanded="outputExpanded"
          :aria-label="outputExpanded ? '收起命令输出' : '展开完整输出'"
          :title="outputExpanded ? '收起命令输出' : '展开完整输出'"
          @click="toggleOutput"
        >
          <ChevronUp v-if="!outputExpanded" class="h-3.5 w-3.5" />
          <ChevronDown v-else class="h-3.5 w-3.5" />
          {{ outputExpanded ? '收起' : '展开' }}
        </button>
      </div>
      <div v-else-if="isRunning" class="mt-1 text-meta text-ink-2">等待输出...</div>
      <div v-if="failedExitCode" class="mt-1 text-meta text-ink-2">
        已退出 · 退出码 {{ failedExitCode }}
      </div>
      <div
        v-if="command.savedPath"
        class="mt-1 whitespace-pre-wrap text-ink-3 [overflow-wrap:anywhere]"
        v-text="`完整输出已保存：${command.savedPath}`"
      />
      <div
        v-for="(note, index) in command.notes"
        :key="index"
        class="mt-1 whitespace-pre-wrap text-ink-3 [overflow-wrap:anywhere]"
        v-text="note"
      />
    </div>
  </div>
</template>
