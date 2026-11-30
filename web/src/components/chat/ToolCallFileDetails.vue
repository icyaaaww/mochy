<script setup lang="ts">
import { computed } from 'vue'
import ToolCallDetailsTransition from './ToolCallDetailsTransition.vue'
import ToolCallEditDiff from './ToolCallEditDiff.vue'
import ToolCallFileLines from './ToolCallFileLines.vue'
import ToolInnerFold from './toolFold/ToolInnerFold.vue'
import { useInnerFold } from './useToolAutoDisclosure'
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
    /** Distinguishes files inside a group that shares one retained scope. */
    retainName?: string
    /** True while the call's arguments are still streaming in. */
    argsStreaming?: boolean
  }>(),
  { expanded: true, argsStreaming: false }
)
const edits = computed(() => (props.view.kind === 'edit' ? props.view.edits : []))
const lines = computed(() => (props.view.kind === 'edit' ? [] : props.view.lines))
// Until the file text arrives the pane shows the args; before any stream in, nothing.
const fallback = computed(() => cachedFormatValue(props.args) || '')
// Lines and args arriving while the pane is on screen fade in where it grows.
const shownFallback = useAppendedFade(() => fallback.value)
const open = useInnerFold(props.retainName ? `file:${props.retainName}` : 'file')
const editRetainName = computed(() => (props.retainName ? `edit:${props.retainName}` : 'edit'))
// Long enough to fold: more than three lines or 300 characters, as a command's output.
const collapsible = computed(() => {
  const texts = lines.value.length ? lines.value.map((line) => line.text) : [fallback.value]
  const count = lines.value.length || fallback.value.split('\n').length
  return count > 3 || texts.join('\n').length > 300
})
// Folded to two lines and an optical half of the third (2.75 rows clears top leading and
// the bottom fade, matching command output): a line cut through says there is more, where
// a fold on a whole line reads as the end.
const foldedHeight = computed(() =>
  lines.value.length ? 'calc(0.25rem + 2.75 * 1.25rem)' : 'calc(0.375rem + 2.75 * 1.21875rem)'
)
</script>

<template>
  <div>
    <ToolCallDetailsTransition flow>
      <div v-show="expanded" class="mt-1" data-tool-file-details>
        <ToolCallEditDiff
          v-if="edits.length"
          :edits="edits"
          foldable
          :retain-name="editRetainName"
          :streaming="argsStreaming"
        />
        <ToolInnerFold
          v-else
          v-model:open="open"
          :collapsible="collapsible"
          :folded-height="foldedHeight"
        >
          <div v-if="lines.length" class="tool-code-well py-1">
            <ToolCallFileLines :lines="lines" fade-new />
          </div>
          <pre
            v-else
            class="tool-code-well whitespace-pre-wrap break-words px-2.5 py-1.5 pr-[var(--fold-reserve,0.625rem)] font-mono text-xs leading-relaxed text-ink-soft [overflow-wrap:anywhere]">{{ shownFallback.base
            }}<span v-for="run in shownFallback.runs" :key="run.key" class="tool-append-fade">{{
              run.text
            }}</span></pre>
        </ToolInnerFold>
      </div>
    </ToolCallDetailsTransition>
  </div>
</template>
