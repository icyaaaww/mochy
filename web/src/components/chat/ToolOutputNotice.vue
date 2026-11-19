<script setup lang="ts">
import type { ToolOutputMeta } from '@/features/chat/types'
import { useFilePreviewStore } from '@/features/file-preview'

const props = defineProps<{ output: ToolOutputMeta }>()

function openSavedOutput() {
  const { path, environment_id: environmentId, saved_bytes: size } = props.output
  if (!path || !environmentId) return
  void useFilePreviewStore().open({
    source: 'container',
    id: `${environmentId}:${path}`,
    containerId: environmentId,
    name: path.split('/').pop() || 'tool-output.txt',
    path,
    size,
    contentType: 'text/plain',
    previewKind: 'text',
    previewable: true,
  })
}
</script>

<template>
  <div class="mt-2 min-w-0 rounded-md bg-fill-1 px-3 py-2 text-xs text-ink-2">
    <template v-if="output.path && output.environment_id && !output.error">
      <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span
          >{{ output.complete ? '完整结果已保存' : '仅保存部分结果' }} ·
          {{ output.saved_bytes.toLocaleString() }} 字节</span
        >
        <button
          type="button"
          class="text-primary underline underline-offset-2"
          @click="openSavedOutput"
        >
          查看保存内容
        </button>
      </div>
      <p class="mt-1 break-all">{{ output.path }}</p>
      <p v-if="!output.complete" class="mt-1">已达到保存上限，或来源结果已截断。</p>
    </template>
    <p v-else>结果过长，保存未成功；当前仅显示预览。请缩小查询范围后重试。</p>
  </div>
</template>
