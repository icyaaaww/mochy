<script setup lang="ts">
import { computed } from 'vue'
import { formatImageParamsSummary } from '@/shared/models/imageCapabilities'
import type { FriendlyImageGenView } from './imageToolView'
import ToolStreamText from '../toolStream/ToolStreamText.vue'

const props = defineProps<{
  view: FriendlyImageGenView
  argsStreaming?: boolean
}>()

const paramSummary = computed(() => formatImageParamsSummary(props.view.params))
</script>

<template>
  <div class="tool-image-gen-details space-y-2 pt-2 text-xs text-ink-soft">
    <div v-if="view.prompt">
      <div class="text-meta text-ink-3">提示词</div>
      <p class="mt-0.5 whitespace-pre-wrap break-words leading-relaxed text-ink">
        <ToolStreamText :text="view.prompt" :streaming="argsStreaming" />
      </p>
    </div>

    <div v-if="paramSummary">
      <div class="text-meta text-ink-3">参数</div>
      <p class="mt-0.5 font-mono text-meta text-ink-soft">{{ paramSummary }}</p>
    </div>

    <div v-if="view.referenceImages.length">
      <div class="text-meta text-ink-3">参考图</div>
      <ul class="mt-0.5 space-y-0.5">
        <li
          v-for="(refItem, idx) in view.referenceImages"
          :key="idx"
          class="truncate font-mono text-meta text-ink-2"
        >
          {{ refItem }}
        </li>
      </ul>
    </div>

    <div v-if="view.revisedPrompt">
      <div class="text-meta text-ink-3">模型改写提示词</div>
      <p class="mt-0.5 whitespace-pre-wrap break-words leading-relaxed text-ink-2">
        {{ view.revisedPrompt }}
      </p>
    </div>
  </div>
</template>
