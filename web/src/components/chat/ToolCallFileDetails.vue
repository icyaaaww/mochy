<script setup lang="ts">
import { computed } from 'vue'
import ToolCallDetailsTransition from './ToolCallDetailsTransition.vue'
import ToolCallEditDiff from './ToolCallEditDiff.vue'
import ToolCallFileLines from './ToolCallFileLines.vue'
import { cachedFormatValue } from './toolCallFormat'
import { useAppendedFade } from './useAppendedFade'
import type { FriendlyEditView, FriendlyReadView, FriendlyWriteView } from './toolCallFriendly'

// The owner has already parsed the args and built the view; this lays it out as its
// hover preview does, so the open pane and the preview read the same.
const props = withDefaults(
  defineProps<{
    view: FriendlyReadView | FriendlyWriteView | FriendlyEditView
    args: unknown
    expanded?: boolean
  }>(),
  { expanded: true }
)
const edits = computed(() => (props.view.kind === 'edit' ? props.view.edits : []))
const lines = computed(() => (props.view.kind === 'edit' ? [] : props.view.lines))
// Until the file text arrives the pane shows the args; before any stream in, nothing.
const fallback = computed(() => cachedFormatValue(props.args) || '')
// Lines and args arriving while the pane is on screen fade in where it grows.
const shownFallback = useAppendedFade(() => fallback.value)
</script>

<template>
  <div>
    <ToolCallDetailsTransition flow>
      <div v-show="expanded" class="mt-1" data-tool-file-details>
        <ToolCallEditDiff v-if="edits.length" :edits="edits" />
        <div v-else-if="lines.length" class="rounded-md bg-fill-1 py-1">
          <ToolCallFileLines :lines="lines" fade-new />
        </div>
        <pre
          v-else
          class="whitespace-pre-wrap break-words rounded-md bg-fill-1 px-2.5 py-1.5 font-mono text-xs leading-relaxed text-ink-soft [overflow-wrap:anywhere]">{{ shownFallback.base
          }}<span v-for="run in shownFallback.runs" :key="run.key" class="tool-append-fade">{{
            run.text
          }}</span></pre>
      </div>
    </ToolCallDetailsTransition>
  </div>
</template>
