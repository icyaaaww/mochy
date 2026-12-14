<script setup lang="ts">
import ToolCallPreviewTransition from './ToolCallPreviewTransition.vue'
import { computed } from 'vue'
import { FileText } from '@/shared/icons'
import type { FriendlyEditView } from './toolCallFriendly'
import ToolCallEditDiff from './ToolCallEditDiff.vue'
import ToolCallFileListTransition from './ToolCallFileListTransition.vue'
import ToolCallFlipCount from '../ToolCallFlipCount.vue'
import { useToolCallFloatingPreview } from './useToolCallFloatingPreview'
import { displayFilePath } from './toolFilePath'
import { countTrimmedEditLines } from './editDiff/editDiff'

const props = withDefaults(
  defineProps<{
    edit: FriendlyEditView
    isRunning?: boolean
    argsStreaming?: boolean
    animateInitialFileList?: boolean
    variant?: 'inline' | 'row'
    // The diff is open in place: hovering the file must not repeat it.
    previewDisabled?: boolean
  }>(),
  {
    argsStreaming: false,
    variant: 'row',
  }
)

const {
  previewOpen,
  setPreviewTriggerRef,
  setPreviewBodyRef,
  previewStyle,
  previewBodyMaxHeight,
  previewCanScroll,
  showPreview,
  hidePreview,
} = useToolCallFloatingPreview({ maxWidthPx: 704, disabled: () => props.previewDisabled })

const displayPath = computed(() => {
  const path = props.edit.filePath || props.edit.fileName
  if (!path) return '正在编辑文件...'

  return displayFilePath(path)
})

const lineCounts = computed(() =>
  countTrimmedEditLines(props.edit.edits, { trimSuffix: !props.argsStreaming })
)
const addedLineCount = computed(() => lineCounts.value.added)
const removedLineCount = computed(() => lineCounts.value.removed)
</script>

<template>
  <span
    v-if="variant === 'inline'"
    :ref="setPreviewTriggerRef"
    :role="edit.edits.length ? 'button' : undefined"
    :tabindex="edit.edits.length ? 0 : undefined"
    :aria-label="edit.edits.length ? `${displayPath} diff 预览` : undefined"
    class="relative inline-flex min-w-0 shrink-0 items-center gap-1.5 text-xs text-ink-2 outline-none"
    :class="
      edit.edits.length ? 'cursor-default rounded-sm transition-colors hover:text-ink-soft' : ''
    "
    @mouseenter="showPreview"
    @mouseleave="hidePreview"
    @focus="showPreview"
    @blur="hidePreview"
  >
    <span
      class="min-w-0 max-w-44 truncate font-mono text-ink-2"
      :title="edit.filePath || undefined"
    >
      {{ displayPath }}
    </span>
    <span
      v-if="edit.edits.length"
      class="flex shrink-0 items-center gap-1 font-mono text-xs leading-tight"
    >
      <ToolCallFlipCount sign="+" tone="added" :value="addedLineCount" :animate="isRunning" />
      <ToolCallFlipCount sign="-" tone="removed" :value="removedLineCount" :animate="isRunning" />
    </span>
  </span>

  <template v-else>
    <ToolCallFileListTransition
      class="contents"
      :is-running="isRunning"
      :appear="animateInitialFileList"
    >
      <div
        v-if="edit.edits.length"
        :key="displayPath"
        :ref="setPreviewTriggerRef"
        class="relative mt-1 flex min-w-0 items-center gap-3 rounded-sm px-0.5 py-0 text-xs transition-colors hover:bg-fill-1"
        role="button"
        tabindex="0"
        :aria-label="`${displayPath} diff 预览`"
        @mouseenter="showPreview"
        @mouseleave="hidePreview"
        @focus="showPreview"
        @blur="hidePreview"
      >
        <span class="flex min-w-0 flex-1 items-center gap-1.5">
          <FileText class="h-3 w-3 shrink-0 text-ink-3" aria-hidden="true" />
          <span class="min-w-0 truncate font-mono text-xs leading-4 text-ink-soft">
            {{ displayPath }}
          </span>
        </span>
        <span class="flex shrink-0 items-center gap-1 font-mono text-xs leading-4">
          <ToolCallFlipCount sign="+" tone="added" :value="addedLineCount" :animate="isRunning" />
          <ToolCallFlipCount
            sign="-"
            tone="removed"
            :value="removedLineCount"
            :animate="isRunning"
          />
        </span>
      </div>
    </ToolCallFileListTransition>
    <div v-if="!edit.edits.length" class="mt-0.5 text-meta text-ink-3">正在解析编辑内容...</div>
  </template>

  <Teleport to="body">
    <ToolCallPreviewTransition>
      <div
        v-if="previewOpen"
        :class="[
          'fixed z-50 overflow-hidden rounded-md border border-edge bg-popover text-ink shadow-2',
          previewCanScroll ? 'pointer-events-auto' : 'pointer-events-none',
        ]"
        :style="previewStyle"
        @mouseenter="showPreview"
        @mouseleave="hidePreview"
      >
        <div class="truncate px-2.5 pb-1 pt-1.5 font-mono text-xs text-ink-2">
          {{ displayPath }}
        </div>
        <div
          :ref="setPreviewBodyRef"
          class="overflow-auto p-1.5 pt-0.5"
          :style="{ maxHeight: `${previewBodyMaxHeight}px` }"
        >
          <ToolCallEditDiff :edits="edit.edits" :streaming="argsStreaming" />
        </div>
      </div>
    </ToolCallPreviewTransition>
  </Teleport>
</template>
