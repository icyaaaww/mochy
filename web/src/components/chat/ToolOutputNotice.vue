<script setup lang="ts">
import { computed } from 'vue'
import { AlertCircle, ChevronRight, FileText } from '@/shared/icons'
import type { ToolOutputMeta } from '@/features/chat/types'
import { useFilePreviewStore } from '@/features/file-preview'

const props = withDefaults(
  defineProps<{
    output: ToolOutputMeta
    /** Standalone bordered card (workspace pane); default melts seamlessly into a tool bubble. */
    framed?: boolean
  }>(),
  { framed: false }
)

const canOpen = computed(() =>
  Boolean(props.output.path && props.output.environment_id && !props.output.error)
)

const fileName = computed(() => props.output.path?.split('/').pop() || 'tool-output.txt')

const formattedSize = computed(() => {
  const bytes = props.output.saved_bytes
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes >= 100 * 1024 ? 0 : 1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
})

function openSavedOutput() {
  const { path, environment_id: environmentId, saved_bytes: size } = props.output
  if (!path || !environmentId) return
  void useFilePreviewStore().open({
    source: 'container',
    id: `${environmentId}:${path}`,
    containerId: environmentId,
    name: fileName.value,
    path,
    size,
    contentType: 'text/plain',
    previewKind: 'text',
    previewable: true,
  })
}
</script>

<template>
  <button
    v-if="canOpen"
    type="button"
    :class="
      framed
        ? 'group mt-2 flex w-full min-w-0 cursor-pointer items-center gap-3 rounded-lg border border-line bg-fill-1 px-3 py-2 text-left transition-colors duration-(--motion-fade-duration) ease-fade hover:bg-fill-2 active:bg-fill-2 motion-reduce:transition-none'
        : 'group -mx-1.5 mt-1.5 flex w-[calc(100%+0.75rem)] min-w-0 cursor-pointer items-center gap-2 rounded-md px-1.5 py-1.5 text-left transition-colors duration-(--motion-fade-duration) ease-fade hover:bg-fill-1 active:bg-fill-2 motion-reduce:transition-none'
    "
    :aria-label="`${output.complete ? '完整结果已保存' : '仅保存部分结果'}，查看保存内容：${fileName}（${formattedSize}）`"
    @click="openSavedOutput"
  >
    <span
      v-if="framed"
      class="grid h-8 w-8 shrink-0 place-items-center rounded-md border border-line bg-(--surface-subtle) text-ink-2 transition-colors duration-(--motion-fade-duration) ease-fade group-hover:text-ink motion-reduce:transition-none"
      aria-hidden="true"
    >
      <FileText class="h-4 w-4" />
    </span>
    <FileText
      v-else
      class="h-4 w-4 shrink-0 text-ink-3 transition-colors duration-(--motion-fade-duration) ease-fade group-hover:text-ink-2 motion-reduce:transition-none"
      aria-hidden="true"
    />
    <span class="min-w-0 flex-1">
      <span class="flex min-w-0 items-baseline gap-2">
        <span class="truncate text-xs font-medium text-ink">
          {{ output.complete ? '完整结果已保存' : '仅保存部分结果' }}
        </span>
        <span
          class="shrink-0 font-mono text-meta text-ink-3 tabular-nums"
          :title="`${output.saved_bytes.toLocaleString()} 字节`"
        >
          {{ formattedSize }}
        </span>
      </span>
      <span class="mt-0.5 block truncate font-mono text-meta text-ink-3" :title="output.path">
        {{ output.path }}
      </span>
    </span>
    <span
      class="inline-flex shrink-0 items-center gap-1 text-xs font-medium text-ink-2 transition-colors duration-(--motion-fade-duration) ease-fade group-hover:text-ink motion-reduce:transition-none"
      aria-hidden="true"
    >
      <span>查看</span>
      <ChevronRight
        class="h-3.5 w-3.5 text-ink-3 transition-transform duration-(--motion-fade-duration) ease-fade group-hover:translate-x-0.5 group-hover:text-ink motion-reduce:transition-none motion-reduce:group-hover:translate-x-0"
      />
    </span>
  </button>

  <div
    v-else
    role="status"
    :class="
      framed
        ? 'tool-output-failed mt-2 flex items-start gap-2 rounded-lg bg-warn-soft px-3 py-2 text-xs leading-5 text-warn-ink'
        : 'tool-output-failed mt-1.5 flex items-start gap-2 rounded-md bg-warn-soft px-2.5 py-1.5 text-xs leading-relaxed text-warn-ink'
    "
  >
    <AlertCircle class="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
    <span class="min-w-0 flex-1">结果过长，保存未成功，当前仅显示预览</span>
  </div>
</template>

<style scoped>
@media (forced-colors: active) {
  .tool-output-failed {
    border: 1px solid CanvasText;
  }
}
</style>
