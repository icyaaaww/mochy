<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ArrowRight, FileText } from '@/shared/icons'
import { cloudSyncPercent, type FriendlyCloudSyncView } from './toolCallFriendly'
import { formatBytes } from './toolCallFormat'
import ToolStreamText from '../toolStream/ToolStreamText.vue'

const props = defineProps<{
  sync: FriendlyCloudSyncView
  isRunning?: boolean
  argsStreaming?: boolean
}>()

const MAX_VISIBLE_FILES = 8

const progress = computed(() => (props.isRunning ? props.sync.progress : undefined))
const percent = computed(() => cloudSyncPercent(progress.value))
const progressLabel = computed(() => {
  const p = progress.value
  if (!p) return ''
  const files = p.total > 0 ? `${p.done} / ${p.total} 个文件` : `${p.done} 个文件`
  const bytes =
    p.total_bytes > 0 ? ` · ${formatBytes(p.bytes)} / ${formatBytes(p.total_bytes)}` : ''
  return files + bytes
})

// Progress lands every 300ms (backend cloud_progress.go). Each value is where the
// transfer will be one interval on: the fill heads there at the speed that covers
// the gap in one interval, so a steady transfer moves at one steady speed across
// events instead of rushing and stopping at each. It slides (translateX), so the
// rounded end keeps its shape and nothing is laid out per frame.
const PROGRESS_INTERVAL_MS = 300
const fill = ref<HTMLElement>()
const media = window.matchMedia('(prefers-reduced-motion: reduce)')
let shown: number | undefined
let target = 0
let rate = 0
let last: number | undefined
let frame: number | undefined
const paint = () => {
  if (fill.value && shown !== undefined) fill.value.style.transform = `translateX(${shown - 100}%)`
}
const step = (now: number) => {
  frame = undefined
  if (shown === undefined) return
  shown = Math.min(target, shown + rate * (now - (last ?? now)))
  last = now
  paint()
  if (shown < target) frame = requestAnimationFrame(step)
  else last = undefined
}
// A fill element appearing (mounted, remounted for a new transfer) is shown at its
// value at once; later values on the same element are moved toward.
let paintedOn: HTMLElement | undefined
const follow = () => {
  const el = fill.value
  const value = percent.value
  if (!el || value === null) return
  // Shown first, or going back: it is where it is.
  if (el !== paintedOn || shown === undefined || value < shown || media.matches) {
    paintedOn = el
    shown = target = value
    paint()
    return
  }
  target = value
  rate = (target - shown) / PROGRESS_INTERVAL_MS
  frame ??= requestAnimationFrame(step)
}
onMounted(follow)
watch([fill, percent], follow, { flush: 'post' })
onBeforeUnmount(() => {
  if (frame !== undefined) cancelAnimationFrame(frame)
})

const transferredCount = computed(() => props.sync.newCount + props.sync.updatedCount)
const summary = computed(() => {
  if (props.isRunning) {
    if (progress.value) {
      if (props.sync.direction === 'copy') return '正在复制...'
      return props.sync.direction === 'pull' ? '正在拉取...' : '正在推送...'
    }
    return '正在比对文件...'
  }
  if (!props.sync.hasResult) return ''
  const parts: string[] = []
  if (props.sync.newCount) parts.push(`新增 ${props.sync.newCount}`)
  if (props.sync.updatedCount) parts.push(`更新 ${props.sync.updatedCount}`)
  if (props.sync.unchangedCount) parts.push(`未变 ${props.sync.unchangedCount}`)
  if (props.sync.errorCount) parts.push(`失败 ${props.sync.errorCount}`)
  if (parts.length === 0) return '没有需要同步的文件'
  if (transferredCount.value === 0 && !props.sync.errorCount)
    return `全部已是最新 · 未变 ${props.sync.unchangedCount}`
  return parts.join(' · ')
})

const visibleFiles = computed(() => props.sync.files.slice(0, MAX_VISIBLE_FILES))
const hiddenFileCount = computed(() =>
  Math.max(0, transferredCount.value - visibleFiles.value.length)
)
</script>

<template>
  <div class="mt-2 space-y-1.5 text-xs">
    <div class="flex min-w-0 items-center gap-1.5 font-mono text-ink-3">
      <span class="min-w-0 truncate text-ink-soft" :title="sync.source">
        <ToolStreamText v-if="sync.source" :text="sync.source" :streaming="argsStreaming" />
        <template v-else>正在读取路径...</template>
      </span>
      <ArrowRight class="h-3 w-3 shrink-0 text-ink-3" aria-hidden="true" />
      <span class="min-w-0 truncate text-ink-soft" :title="sync.target">
        <ToolStreamText v-if="sync.target" :text="sync.target" :streaming="argsStreaming" />
      </span>
    </div>

    <div v-if="progress" class="space-y-1">
      <div
        class="cloud-sync-track"
        role="progressbar"
        :aria-label="sync.displayName"
        aria-valuemin="0"
        aria-valuemax="100"
        :aria-valuenow="percent ?? undefined"
        :aria-valuetext="progressLabel"
      >
        <div v-if="percent === null" class="cloud-sync-fill cloud-sync-fill--indeterminate" />
        <div v-else ref="fill" class="cloud-sync-fill" />
      </div>
      <div class="flex items-center justify-between gap-3 text-xs text-ink-3">
        <span class="tabular-nums">{{ progressLabel }}</span>
        <span v-if="percent !== null" class="shrink-0 tabular-nums">{{ percent }}%</span>
      </div>
    </div>

    <div
      v-if="summary"
      class="text-meta"
      :class="!isRunning && sync.errorCount > 0 ? 'text-destructive/85' : 'text-ink-3'"
    >
      {{ summary }}
      <span v-if="sync.createdEnvironment" class="text-ink-3">· 已自动创建环境</span>
    </div>

    <ul v-if="!isRunning && visibleFiles.length" class="space-y-0.5">
      <li
        v-for="file in visibleFiles"
        :key="file"
        class="flex min-w-0 items-center gap-1.5 px-0.5 text-ink-soft"
      >
        <FileText class="h-3 w-3 shrink-0 text-ink-3" aria-hidden="true" />
        <span class="min-w-0 truncate font-mono leading-4" :title="file">{{ file }}</span>
      </li>
      <li v-if="hiddenFileCount" class="px-0.5 text-meta text-ink-3">
        还有 {{ hiddenFileCount }} 个文件
      </li>
    </ul>
  </div>
</template>

<style scoped>
.cloud-sync-track {
  position: relative;
  height: 4px;
  overflow: hidden;
  border-radius: 999px;
  background: var(--fill-1);
}
.cloud-sync-fill {
  height: 100%;
  border-radius: inherit;
  background: var(--tool-status-running);
  transform: translateX(-100%);
}
.cloud-sync-fill--indeterminate {
  width: 32%;
  animation: cloud-sync-sweep 1.2s ease-in-out infinite;
}
@keyframes cloud-sync-sweep {
  from {
    transform: translateX(-100%);
  }
  to {
    transform: translateX(320%);
  }
}
@media (prefers-reduced-motion: reduce) {
  .cloud-sync-fill--indeterminate {
    animation: none;
    transform: none;
    width: 100%;
    opacity: 0.4;
  }
}
</style>
