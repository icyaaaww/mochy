<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { MOTION } from '@/shared/motion/tokens'
import { ChevronRight, Code2 } from '@/shared/icons'
import type { ToolCallIndicatorStatus } from '@/features/chat/utils/toolCallDisplayStatus'
import BackgroundLayersIcon from './BackgroundLayersIcon.vue'

const props = withDefaults(
  defineProps<{
    status: ToolCallIndicatorStatus
    raw: boolean
    canToggleRaw?: boolean
    canToggleDetails?: boolean
    expanded?: boolean
    detailsId?: string
    background?: boolean
    // Ended without a result: the run stopped before the tool reported back.
    aborted?: boolean
    unexecutedLabel?: string
  }>(),
  { canToggleRaw: true, background: false, aborted: false }
)
const emit = defineEmits<{ toggleRaw: []; toggleDetails: [] }>()
// A failure already explains itself.
const showAborted = computed(
  () => !!props.unexecutedLabel || (props.aborted && props.status !== 'error')
)
const statusLabel = computed(
  () =>
    props.unexecutedLabel ??
    (showAborted.value
      ? '已中止'
      : { done: '已完成', running: '运行中', error: '失败', waiting: '等待你回应' }[props.status])
)

// A running tick breathes; when the call ends the breath stops wherever it is. Ease
// from that frame to the tick at rest instead of jumping there.
const tick = ref<HTMLElement>()
const media = window.matchMedia('(prefers-reduced-motion: reduce)')
watch(
  () => (showAborted.value ? 'aborted' : props.status),
  async (now, before) => {
    const el = tick.value
    if (before !== 'running' || now === 'running' || !el || media.matches || !el.animate) return
    const style = getComputedStyle(el)
    const from = { transform: style.transform, opacity: style.opacity }
    const glow = getComputedStyle(el, '::after').opacity
    await nextTick()
    if (tick.value !== el) return
    const timing = { duration: MOTION.fade.duration, easing: MOTION.fade.easing }
    el.animate([from, { transform: 'none', opacity: getComputedStyle(el).opacity }], timing)
    // Where an animation cannot target a pseudo-element the glow just goes out.
    if (typeof KeyframeEffect !== 'undefined' && 'pseudoElement' in KeyframeEffect.prototype)
      el.animate([{ opacity: glow }, { opacity: 0 }], { ...timing, pseudoElement: '::after' })
  },
  { flush: 'pre' }
)
</script>

<template>
  <div
    class="tool-header"
    :data-status="showAborted ? 'aborted' : status"
    :data-background="background || undefined"
  >
    <div class="tool-header-main">
      <span
        class="tool-status-slot"
        :class="{ 'tool-status-slot--background': background }"
        :aria-label="background ? `后台${statusLabel}` : undefined"
        :role="background ? 'img' : undefined"
      >
        <Transition name="tool-status-mode">
          <BackgroundLayersIcon
            v-if="background"
            key="background"
            class="tool-background-icon"
            :animated="status === 'running' && !showAborted"
          />
          <span
            v-else
            key="foreground"
            ref="tick"
            class="tool-status-tick"
            :title="statusLabel"
            role="img"
            :aria-label="statusLabel"
          />
        </Transition>
      </span>
      <div class="tool-header-summary"><slot /></div>
    </div>
    <div class="tool-header-actions">
      <span v-if="showAborted" class="tool-header-time">{{ statusLabel }}</span>
      <button
        v-if="canToggleRaw !== false"
        type="button"
        class="tool-header-action"
        data-share-ui="true"
        :aria-label="raw ? '查看易读视图' : '查看原始数据'"
        :title="raw ? '查看易读视图' : '查看原始数据'"
        :aria-pressed="raw"
        @click="emit('toggleRaw')"
      >
        <Code2 class="h-3 w-3" />
      </button>
      <!-- Reserve the slot while viewing raw data, without adding a raw collapse. -->
      <span v-if="canToggleDetails" class="tool-disclosure-slot" data-share-ui="true">
        <button
          v-if="!raw"
          type="button"
          class="tool-header-action tool-disclosure"
          :aria-label="expanded ? '收起工具详情' : '展开工具详情'"
          :title="expanded ? '收起工具详情' : '展开工具详情'"
          :aria-expanded="!!expanded"
          :aria-controls="detailsId"
          @click="emit('toggleDetails')"
        >
          <ChevronRight
            class="h-3 w-3 transition-transform duration-(--motion-layout-duration) ease-layout"
            :class="expanded && 'rotate-90'"
          />
        </button>
      </span>
    </div>
  </div>
</template>
