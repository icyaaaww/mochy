<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue'
import { MdPreview } from 'md-editor-v3'
import { markdownIcons } from '@/shared/icons/markdownIcons'
import 'md-editor-v3/lib/preview.css'
import { useTheme } from '@/shared/composables/useTheme'
import { sanitizeMarkdownHtml } from '@/shared/lib/markdownSanitizer'
import type { FriendlyAgentView } from './toolCallFriendly'
import ToolCallDetailsTransition from './ToolCallDetailsTransition.vue'
import ToolCallFailureBar from './toolFailure/ToolCallFailureBar.vue'
import { useHeightFold } from './useHeightFold'
import { useInnerFold } from './useToolAutoDisclosure'
import ToolStreamText from '../toolStream/ToolStreamText.vue'

const props = defineProps<{
  agent: FriendlyAgentView
  isRunning?: boolean
  argsStreaming?: boolean
}>()

const tags = computed(() =>
  [props.agent.agentName || props.agent.agentId, props.agent.fork ? '继承上下文' : ''].filter(
    Boolean
  )
)

// The final message reads as the sub-agent's reply; its status is in the bubble header.
const { isDark } = useTheme()
const markdownTheme = computed(() => (isDark.value ? 'dark' : 'light'))
const previewId = `agent-result-${useId()}`
// The task prompt opens under its note like the tool's own details.
const promptOpen = useInnerFold('agent:prompt', () => false)
const promptId = useId()
// Long results fold to a few lines; the full text is one tap away.
const resultBox = ref<HTMLElement>()
const resultOpen = useInnerFold('agent:result', () => false)
const resultOverflows = ref(false)
const resultFold = useHeightFold(resultBox)
const toggleResult = () => resultFold.toggle(() => (resultOpen.value = !resultOpen.value))
// The fade at the folded edge follows the height, in as it folds and out as it opens.
const resultMask = computed(() => {
  const openness = resultFold.openness.value
  if (openness === undefined || !resultOverflows.value) return undefined
  const mask = `linear-gradient(to bottom, #000 calc(100% - 3rem), rgb(0 0 0 / ${+openness.toFixed(3)}))`
  return { maskImage: mask, WebkitMaskImage: mask }
})
// Markdown renders after mount, so measure whenever the content settles.
const measure = new ResizeObserver(() => {
  const box = resultBox.value
  if (box && !resultOpen.value) resultOverflows.value = box.scrollHeight > box.clientHeight + 1
})
watch(resultBox, (box, old) => {
  if (old) measure.unobserve(old)
  if (box) {
    measure.observe(box)
    if (box.firstElementChild) measure.observe(box.firstElementChild)
  }
})
onBeforeUnmount(() => measure.disconnect())
</script>

<template>
  <div class="mt-2 space-y-2 text-xs">
    <div>
      <button
        type="button"
        class="flex cursor-pointer items-center gap-1.5 text-ink-3 hover:text-ink"
        :aria-expanded="promptOpen"
        :aria-controls="promptId"
        data-agent-prompt-toggle
        @click="promptOpen = !promptOpen"
      >
        <span>{{ agent.continuedSessionId ? '消息内容' : '任务说明' }}</span>
        <span
          v-for="tag in tags"
          :key="tag"
          class="shrink-0 rounded-sm bg-fill-1 px-1.5 py-0.5 text-meta leading-none"
        >
          {{ tag }}
        </span>
      </button>
      <ToolCallDetailsTransition flow>
        <div v-if="promptOpen" :id="promptId" class="flow-root">
          <p
            class="mt-1 whitespace-pre-wrap rounded-sm bg-fill-1 px-2 py-1 leading-relaxed text-ink-3 [overflow-wrap:anywhere]"
          >
            <ToolStreamText :text="agent.prompt" :streaming="argsStreaming" />
          </p>
        </div>
      </ToolCallDetailsTransition>
    </div>

    <ToolCallFailureBar v-if="agent.error && !isRunning" :text="agent.error" expanded />

    <div
      v-if="agent.result && !isRunning"
      ref="resultBox"
      class="agent-result border-l-2 border-line pl-3 text-sm"
      :class="{
        'agent-result--folded': !resultOpen,
        'agent-result--fade': !resultOpen && resultOverflows && !resultFold.moving.value,
      }"
      :style="resultMask"
    >
      <MdPreview
        :editor-id="previewId"
        :model-value="agent.result"
        :sanitize="sanitizeMarkdownHtml"
        :theme="markdownTheme"
        language="zh-CN"
        :show-code-row-number="false"
        code-theme="github"
        preview-theme="default"
        :custom-icon="markdownIcons"
        :code-foldable="false"
      />
    </div>
    <button
      v-if="agent.result && !isRunning && (resultOverflows || resultOpen)"
      type="button"
      class="text-ink-3 hover:text-ink"
      :aria-expanded="resultOpen"
      @click="toggleResult"
    >
      {{ resultOpen ? '收起' : '展开全文' }}
    </button>
  </div>
</template>

<style scoped>
.agent-result--folded {
  max-height: 12rem;
  overflow: hidden;
}
.agent-result--fade {
  mask-image: linear-gradient(to bottom, #000 calc(100% - 3rem), transparent);
}
.agent-result :deep(.md-editor) {
  background: transparent;
}
.agent-result :deep(.md-editor-preview) {
  font-size: inherit;
  padding: 0;
}
</style>
