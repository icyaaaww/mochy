<script setup lang="ts">
import {
  toolCallDisplayStatus,
  toolCallIndicatorStatus,
} from '@/features/chat/utils/toolCallDisplayStatus'
import { computed, ref, useId } from 'vue'
import { storeToRefs } from 'pinia'
import ToolCallHeader from './ToolCallHeader.vue'
import { useToolAborted, useUnexecutedLabel } from './useToolAborted'
import ToolCallDetailsTransition from './ToolCallDetailsTransition.vue'
import ToolCallFileDetails from './ToolCallFileDetails.vue'
import { useToolAutoDisclosure, type ToolAutoDetails } from './useToolAutoDisclosure'
import { provideRetainedScope } from '../retainedState'
import { useBubbleResizeMotion } from '../useBubbleResizeMotion'
import { FilePlus2, FileText, PencilLine } from '@/shared/icons'
import type { ToolCallState } from '@/features/chat/types'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import {
  cachedFormatValue,
  formatToolResult,
  isCollapsible,
  isMultiline,
  isPlainObject,
  parseToolCallPayload,
  parseToolResult,
} from './toolCallFormat'
import {
  buildFriendlyToolView,
  getToolCallFailure,
  type FriendlyEditView,
  type FriendlyReadView,
  type FriendlyToolView,
  type FriendlyWriteView,
} from './toolCallFriendly'
import ToolCallEditView from './ToolCallEditView.vue'
import ToolCallFileListTransition from './ToolCallFileListTransition.vue'
import ToolCallImages from './ToolCallImages.vue'
import ToolCallRawView from './ToolCallRawView.vue'
import ToolCallReadFileView from './ToolCallReadFileView.vue'
import ToolCallWriteFileView from './ToolCallWriteFileView.vue'
import ToolOutputNotice from './ToolOutputNotice.vue'
import ToolCallFailureBar from './toolFailure/ToolCallFailureBar.vue'
import { resolveImageItems } from '@/features/chat/mappers/displayMetadata'
import { injectToolImageRepeats, shownToolImages } from '../image/turnToolImageDedup'

export type FileGroupKind = 'read' | 'write' | 'edit'
type FriendlyFileView = FriendlyReadView | FriendlyWriteView | FriendlyEditView

const HEADER_LABELS: Record<FileGroupKind, string> = {
  read: '读取文件',
  write: '写入文件',
  edit: '编辑文件',
}

function isMatchingFileView(
  view: FriendlyToolView | null,
  kind: FileGroupKind
): view is FriendlyFileView {
  return view?.kind === kind
}

const props = defineProps<{
  kind: FileGroupKind
  toolCalls: ToolCallState[]
  autoDetails?: ToolAutoDetails
  autoExpandedToolIds?: ReadonlySet<string>
  animateInitialFileList?: boolean
  sourceMessageId?: (toolCall: ToolCallState) => string
}>()

// A group grows by appending calls, so its first call names it for its whole life.
provideRetainedScope(`tcg:${props.toolCalls[0]?.id}`)
const { toolCallCompact } = storeToRefs(usePreferenceStore())
const toolRoot = ref<HTMLElement | null>(null)
const detailsId = useId()
const {
  visible: detailsVisible,
  toggle: toggleDetails,
  managed: autoDetailsManaged,
} = useToolAutoDisclosure(() => props.autoDetails, true)
useBubbleResizeMotion(toolRoot, [
  () => (!autoDetailsManaged.value ? detailsVisible.value : undefined),
])

const headerLabel = computed(() => HEADER_LABELS[props.kind])

// A file's content is open in place (tap to expand if folded): no hover preview.
const fileDetailsOpen = (id: string) =>
  autoDetailsManaged.value &&
  (!!props.autoExpandedToolIds?.has(id) ||
    (props.autoDetails === 'collapsed' && detailsVisible.value))

// A row leaves out the pictures an earlier tool of its turn shows, unless its file
// details are open: those show every picture.
const imageRepeats = injectToolImageRepeats()
const rowImages = (toolCall: ToolCallState) => {
  const all = resolveImageItems(toolCall.images, toolCall.imageItems)
  const shown = fileDetailsOpen(toolCall.id)
    ? all
    : shownToolImages(all, imageRepeats.value.get(toolCall.id))
  return { all, shown, repeated: all.length - shown.length }
}

const groupOutputBadge = computed(() => {
  const outputs = props.toolCalls
    .map((toolCall) => toolCall.meta?.toolOutput)
    .filter((output): output is NonNullable<typeof output> => !!output)
  if (!outputs.length) return null
  const failed = outputs.some((output) => !output.path || !output.environment_id || !!output.error)
  return failed ? { label: '转存失败', warn: true } : { label: '已转存', warn: false }
})

const parsedEntries = computed(() =>
  props.toolCalls.map((toolCall, index) => {
    const parsedArgs = parseToolCallPayload(toolCall, 'args')
    const parsedResult = parseToolCallPayload(toolCall, 'result')
    const failure = getToolCallFailure(toolCall, parsedResult)
    const messageId = props.sourceMessageId?.(toolCall)
    const rowKey = `${messageId ?? ''}:${toolCall.id}:${index}`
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
      messageId,
      rowKey,
      parsedArgs,
      parsedResult,
      failure,
      status: toolCallIndicatorStatus(toolCall, failure),
      argsStreaming: toolCall.status === 'running' && !toolCall.awaitingResult,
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
    const view = buildFriendlyToolView(
      entry.toolCall.name,
      entry.parsedArgs,
      entry.toolCall.meta?.toolOutput
        ? parseToolResult(entry.toolCall.meta.toolOutput.preview)
        : entry.parsedResult,
      {
        status: toolCallDisplayStatus(entry.toolCall),
        resultAvailable: entry.toolCall.result !== undefined,
        errorAvailable: !!entry.toolCall.error,
      }
    )
    return isMatchingFileView(view, props.kind)
      ? {
          id: entry.toolCall.id,
          rowKey: entry.rowKey,
          messageId: entry.messageId,
          toolCall: entry.toolCall,
          parsedArgs: entry.parsedArgs,
          argsStreaming: entry.argsStreaming,
          view,
          images: rowImages(entry.toolCall),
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
    .filter((entry) => entry.failure)
    .map((entry) => ({ key: `${entry.rowKey}-error`, text: entry.failure }))
)

const aborted = useToolAborted(() => props.toolCalls)
const unexecutedLabel = useUnexecutedLabel(() => props.toolCalls)
const groupStatus = computed<ToolCallState['status']>(() => {
  if (parsedEntries.value.some((entry) => entry.status === 'error')) return 'error'
  return hasRunningToolCall.value ? 'running' : 'done'
})
</script>

<template>
  <div ref="toolRoot" class="tool-friendly">
    <ToolCallHeader
      v-if="canShowFriendly || autoDetails !== undefined"
      :status="groupStatus"
      :aborted="aborted"
      :unexecuted-label="unexecutedLabel"
      :can-toggle-details="autoDetails === 'collapsed'"
      :expanded="detailsVisible"
      :details-id="detailsId"
      @toggle-details="toggleDetails"
    >
      <FileText v-if="kind === 'read'" class="h-3 w-3 shrink-0 text-primary" />
      <FilePlus2 v-else-if="kind === 'write'" class="h-3 w-3 shrink-0 text-primary" />
      <PencilLine v-else class="h-3 w-3 shrink-0 text-primary" />
      <span class="shrink-0 text-xs font-medium leading-tight text-ink">{{ headerLabel }}</span>
      <span
        v-if="groupOutputBadge && !detailsVisible"
        class="shrink-0 rounded-sm px-1.5 py-0.5 text-meta font-medium leading-none"
        :class="groupOutputBadge.warn ? 'bg-warn-soft text-warn-ink' : 'bg-fill-1 text-ink-3'"
      >
        {{ groupOutputBadge.label }}
      </span>
    </ToolCallHeader>
    <ToolCallFailureBar
      v-for="failure in failures"
      :key="failure.key"
      :text="failure.text"
      :expanded="detailsVisible"
      :class="detailsVisible ? 'mt-2' : 'mt-1.5'"
    />
    <ToolCallDetailsTransition :flow="autoDetailsManaged">
      <div v-show="detailsVisible" :id="detailsId" class="tool-details" data-tool-details>
        <template v-if="canShowFriendly">
          <ToolCallFileListTransition
            class="space-y-0"
            :is-running="hasRunningToolCall"
            :appear="animateInitialFileList"
          >
            <div
              v-for="entry in visibleFriendlyEntries"
              :key="entry.rowKey"
              :data-tool-ids="entry.id"
              :data-tool-message-id="entry.messageId"
              class="min-w-0"
            >
              <ToolCallReadFileView
                v-if="entry.view.kind === 'read'"
                :read="entry.view"
                :is-running="toolCallDisplayStatus(entry.toolCall) === 'running'"
                :images="entry.toolCall.images"
                :has-images="!!(entry.toolCall.images?.length || entry.toolCall.imageItems?.length)"
                variant="row"
                :preview-disabled="fileDetailsOpen(entry.id)"
              />
              <ToolCallWriteFileView
                v-else-if="entry.view.kind === 'write'"
                :write="entry.view"
                :is-running="toolCallDisplayStatus(entry.toolCall) === 'running'"
                variant="row"
                :preview-disabled="fileDetailsOpen(entry.id)"
              />
              <ToolCallEditView
                v-else
                :edit="entry.view"
                :is-running="toolCallDisplayStatus(entry.toolCall) === 'running'"
                :args-streaming="entry.argsStreaming"
                :preview-disabled="fileDetailsOpen(entry.id)"
              />
              <ToolCallImages
                v-if="entry.view.kind === 'read' && entry.images.all.length"
                :images="entry.images.shown.map((item) => item.src)"
                :image-items="entry.images.shown"
                :repeated="entry.images.repeated"
                :label="entry.view.filePath"
              />
              <ToolCallFileDetails
                v-if="autoDetailsManaged"
                :view="entry.view"
                :args="entry.parsedArgs"
                :expanded="fileDetailsOpen(entry.id)"
                :retain-name="entry.rowKey"
                :args-streaming="kind === 'edit' && entry.argsStreaming"
              />
              <ToolOutputNotice
                v-if="
                  entry.toolCall.meta?.toolOutput &&
                  (!autoDetailsManaged || fileDetailsOpen(entry.id))
                "
                :output="entry.toolCall.meta.toolOutput"
              />
            </div>
          </ToolCallFileListTransition>
        </template>

        <div v-else class="mt-1.5 space-y-2">
          <ToolCallDetailsTransition
            v-for="entry in parsedEntries"
            :key="entry.rowKey"
            :flow="autoDetailsManaged"
          >
            <div
              v-show="
                autoDetails === undefined ||
                !!autoExpandedToolIds?.has(entry.toolCall.id) ||
                (autoDetails === 'collapsed' && detailsVisible)
              "
              :data-tool-ids="entry.toolCall.id"
              :data-tool-message-id="entry.messageId"
            >
              <ToolCallRawView
                :tool-call="entry.toolCall"
                :framed="false"
                :tool-call-compact="toolCallCompact"
                :status="entry.status"
                :parsed-args="entry.parsedArgs"
                :parsed-result="entry.parsedResult"
                :has-args="entry.hasArgs"
                :has-result="entry.hasResult"
                :block-args="entry.blockArgs"
                :display-inline-args="entry.displayInlineArgs"
                :display-output="entry.displayOutput"
                :args-complete="true"
              />
              <ToolOutputNotice
                v-if="entry.toolCall.meta?.toolOutput"
                :output="entry.toolCall.meta.toolOutput"
              />
            </div>
          </ToolCallDetailsTransition>
        </div>
      </div>
    </ToolCallDetailsTransition>
  </div>
</template>
