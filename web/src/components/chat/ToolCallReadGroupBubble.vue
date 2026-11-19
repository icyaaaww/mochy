<script setup lang="ts">
import { toolCallDisplayStatus } from '@/features/chat/utils/toolCallDisplayStatus'
import { computed, ref, useId } from 'vue'
import { storeToRefs } from 'pinia'
import ToolCallHeader from './ToolCallHeader.vue'
import { useToolAborted, useUnexecutedLabel } from './useToolAborted'
import ToolCallDetailsTransition from './ToolCallDetailsTransition.vue'
import ToolCallFileDetails from './ToolCallFileDetails.vue'
import { useToolAutoDisclosure, type ToolAutoDetails } from './useToolAutoDisclosure'
import { provideRetainedScope, useRetainedRef } from './retainedState'
import { useBubbleResizeMotion } from './useBubbleResizeMotion'
import { FileText } from '@/shared/icons'
import type { ToolCallState } from '@/features/chat/types'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import {
  cachedFormatValue,
  formatToolResult,
  isCollapsible,
  isMultiline,
  isPlainObject,
  parseToolCallPayload,
} from './toolCallFormat'
import { buildFriendlyToolView, getToolCallFailure } from './toolCallFriendly'
import ToolCallRawView from './ToolCallRawView.vue'
import ToolCallFileListTransition from './ToolCallFileListTransition.vue'
import ToolCallReadFileView from './ToolCallReadFileView.vue'
import ToolCallImages from './ToolCallImages.vue'

const props = defineProps<{
  toolCalls: ToolCallState[]
  autoDetails?: ToolAutoDetails
  autoExpandedToolIds?: ReadonlySet<string>
  animateInitialFileList?: boolean
}>()

// A group grows by appending calls, so its first call names it for its whole life.
provideRetainedScope(`tcg:${props.toolCalls[0]?.id}`)
const { toolCallCompact } = storeToRefs(usePreferenceStore())
const toolRoot = ref<HTMLElement | null>(null)
const showRawDetails = useRetainedRef('raw', () => false)
const detailsId = useId()
const {
  expanded: manualDetailsExpanded,
  visible: detailsVisible,
  toggle: toggleDetails,
  managed: autoDetailsManaged,
} = useToolAutoDisclosure(() => props.autoDetails, true)
useBubbleResizeMotion(toolRoot, [
  () => (!autoDetailsManaged.value ? detailsVisible.value : undefined),
])
function toggleRaw() {
  showRawDetails.value = !showRawDetails.value
  if (showRawDetails.value) manualDetailsExpanded.value = true
}

// A file's own pane is open: its hover preview would only repeat it.
const fileDetailsOpen = (id: string) =>
  autoDetailsManaged.value &&
  (!!props.autoExpandedToolIds?.has(id) ||
    (props.autoDetails === 'collapsed' && detailsVisible.value))

const parsedEntries = computed(() =>
  props.toolCalls.map((toolCall) => {
    const parsedArgs = parseToolCallPayload(toolCall, 'args')
    const parsedResult = parseToolCallPayload(toolCall, 'result')
    const argEntries = isPlainObject(parsedArgs) ? Object.entries(parsedArgs) : null
    const inlineArgs =
      argEntries?.filter(([, value]) => !isMultiline(value) && !isCollapsible(value)) ?? null
    const blockArgs =
      argEntries?.filter(([, value]) => isMultiline(value) || isCollapsible(value)) ?? null
    const inlineScalarArg =
      !argEntries &&
      parsedArgs !== undefined &&
      !isMultiline(parsedArgs) &&
      !isCollapsible(parsedArgs)
        ? cachedFormatValue(parsedArgs)
        : null

    return {
      toolCall,
      parsedArgs,
      parsedResult,
      hasArgs: parsedArgs !== undefined && parsedArgs !== '',
      hasResult: parsedResult !== undefined && parsedResult !== '',
      blockArgs,
      displayInlineArgs:
        inlineScalarArg ??
        (inlineArgs?.map(([key, value]) => `${key} ${cachedFormatValue(value)}`).join(' · ') || ''),
      displayOutput:
        parsedResult !== undefined && parsedResult !== '' ? formatToolResult(parsedResult) : '',
    }
  })
)

const friendlyEntries = computed(() =>
  parsedEntries.value.map((entry) => {
    const view = buildFriendlyToolView(entry.toolCall.name, entry.parsedArgs, entry.parsedResult, {
      status: toolCallDisplayStatus(entry.toolCall),
      resultAvailable: entry.toolCall.result !== undefined,
      errorAvailable: !!entry.toolCall.error,
    })
    return view?.kind === 'read'
      ? {
          id: entry.toolCall.id,
          toolCall: entry.toolCall,
          parsedArgs: entry.parsedArgs,
          view,
        }
      : null
  })
)

const canShowFriendly = computed(
  () => friendlyEntries.value.length > 0 && friendlyEntries.value.every(Boolean)
)

const visibleFriendlyEntries = computed(() =>
  friendlyEntries.value.filter((entry): entry is NonNullable<typeof entry> => entry !== null)
)

const hasRunningToolCall = computed(() =>
  props.toolCalls.some((toolCall) => toolCallDisplayStatus(toolCall) === 'running')
)

const failures = computed(() =>
  parsedEntries.value
    .map((entry) => ({
      id: entry.toolCall.id,
      text: getToolCallFailure(entry.toolCall, entry.parsedResult),
    }))
    .filter((failure) => failure.text)
)

const aborted = useToolAborted(() => props.toolCalls)
const unexecutedLabel = useUnexecutedLabel(() => props.toolCalls)
const groupStatus = computed<ToolCallState['status']>(() => {
  if (props.toolCalls.some((tool) => tool.status === 'error')) return 'error'
  return hasRunningToolCall.value ? 'running' : 'done'
})

function statusDotClass(toolCall: ToolCallState): string {
  switch (toolCallDisplayStatus(toolCall)) {
    case 'running':
      return 'bg-lamp-run tool-status-running'
    case 'done':
      return 'bg-lamp-ok'
    case 'error':
      return 'bg-lamp-err'
    default:
      return ''
  }
}
</script>

<template>
  <div ref="toolRoot" class="tool-friendly">
    <ToolCallHeader
      v-if="canShowFriendly || autoDetails !== undefined"
      :status="groupStatus"
      :aborted="aborted"
      :unexecuted-label="unexecutedLabel"
      :raw="showRawDetails"
      :can-toggle-details="autoDetails === 'collapsed'"
      :expanded="detailsVisible"
      :details-id="detailsId"
      @toggle-details="toggleDetails"
      @toggle-raw="toggleRaw"
    >
      <FileText class="h-3 w-3 shrink-0 text-primary" />
      <span class="shrink-0 text-xs font-medium leading-tight text-ink">读取文件</span>
    </ToolCallHeader>
    <ToolCallDetailsTransition :flow="autoDetailsManaged" :content-key="showRawDetails">
      <div v-show="detailsVisible" :id="detailsId" class="tool-details">
        <template v-if="!showRawDetails && canShowFriendly">
          <ToolCallFileListTransition
            class="space-y-0"
            :is-running="hasRunningToolCall"
            :appear="animateInitialFileList"
          >
            <div v-for="entry in visibleFriendlyEntries" :key="entry.id" class="min-w-0">
              <ToolCallReadFileView
                :read="entry.view"
                :is-running="toolCallDisplayStatus(entry.toolCall) === 'running'"
                :images="entry.toolCall.images"
                variant="row"
                :preview-disabled="fileDetailsOpen(entry.id)"
              />
              <ToolCallImages
                v-if="entry.toolCall.images?.length"
                :images="entry.toolCall.images"
                :label="entry.view.filePath"
              />
              <ToolCallFileDetails
                v-if="autoDetailsManaged"
                :view="entry.view"
                :args="entry.parsedArgs"
                :expanded="fileDetailsOpen(entry.id)"
              />
            </div>
          </ToolCallFileListTransition>
        </template>

        <div v-else class="tool-raw-content space-y-2">
          <ToolCallDetailsTransition
            v-for="entry in parsedEntries"
            :key="entry.toolCall.id"
            :flow="autoDetailsManaged"
          >
            <div
              v-show="
                autoDetails === undefined ||
                !!autoExpandedToolIds?.has(entry.toolCall.id) ||
                (autoDetails === 'collapsed' && detailsVisible)
              "
            >
              <ToolCallRawView
                :tool-call="entry.toolCall"
                :framed="false"
                :tool-call-compact="toolCallCompact"
                :status-dot-class="statusDotClass(entry.toolCall)"
                :parsed-args="entry.parsedArgs"
                :parsed-result="entry.parsedResult"
                :has-args="entry.hasArgs"
                :has-result="entry.hasResult"
                :block-args="entry.blockArgs"
                :display-inline-args="entry.displayInlineArgs"
                :display-output="entry.displayOutput"
                :args-complete="true"
              />
            </div>
          </ToolCallDetailsTransition>
        </div>
      </div>
    </ToolCallDetailsTransition>
    <!-- Failures stay outside the disclosure, like a single tool's: collapsing hides details, not errors. -->
    <template v-if="!showRawDetails && canShowFriendly">
      <div
        v-for="failure in failures"
        :key="`${failure.id}-error`"
        class="mt-2 rounded-md bg-destructive/10 px-3 py-2 text-xs leading-relaxed text-destructive/85"
      >
        {{ failure.text }}
      </div>
    </template>
  </div>
</template>
