<script setup lang="ts">
import {
  toolCallDisplayStatus,
  toolCallIndicatorStatus,
} from '@/features/chat/utils/toolCallDisplayStatus'
import { computed, ref, shallowRef, watch, useId } from 'vue'
import { useRouter } from 'vue-router'
import ToolCallDetailsTransition from './ToolCallDetailsTransition.vue'
import { useBubbleResizeMotion } from './useBubbleResizeMotion'
import { useToolGateReveal } from './useToolGateReveal'
import { useAskUserCard } from '@/features/chat/composables/useAskUserCard'
import { storeToRefs } from 'pinia'
import ToolCallHeader from './ToolCallHeader.vue'
import AgentSymbol from './AgentSymbol.vue'
import {
  ArrowUpRight,
  BookOpenText,
  LayoutList,
  CloudDownload,
  CloudUpload,
  FilePlus2,
  FileText,
  FolderSearch,
  FolderTree,
  Globe,
  Cloud,
  Keyboard,
  Laptop,
  Layers,
  Link,
  ListChecks,
  MessageQuestion,
  MessageSquare,
  PencilLine,
  Search,
  Server,
  Square,
  Terminal,
  Trash2,
  Zap,
} from '@/shared/icons'
import type { ToolCallState } from '@/features/chat/types'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { subagentBranchId } from './conversationListDisplay'
import { useMachineStore } from '@/features/machines/stores/machineStore'
import {
  cachedFormatValue,
  formatToolResult,
  isMultiline,
  isPlainObject,
  isCollapsible,
  parseToolCallPayload,
  parseToolResult,
} from './toolCallFormat'
import { useStreamingText } from './messageBubble/useStreamingText'
import { useDisplaySequence } from './messageBubble/useDisplaySequence'
import ToolCallTodoView from './ToolCallTodoView.vue'
import ToolCallCommandView from './ToolCallCommandView.vue'
import ToolCallStdinView from './ToolCallStdinView.vue'
import ToolCallReadView from './ToolCallReadView.vue'
import ToolCallImages from './ToolCallImages.vue'
import ToolCallWriteView from './ToolCallWriteView.vue'
import ToolCallEditView from './ToolCallEditView.vue'
import ToolCallGrepView from './ToolCallGrepView.vue'
import ToolCallGlobView from './ToolCallGlobView.vue'
import ToolCallListView from './ToolCallListView.vue'
import ToolCallWebFetchView from './ToolCallWebFetchView.vue'
import ToolCallWebSearchView from './ToolCallWebSearchView.vue'
import ToolCallCloudSyncView from './ToolCallCloudSyncView.vue'
import ToolCallEnvironmentView from './ToolCallEnvironmentView.vue'
import ToolCallEnvironmentListView from './ToolCallEnvironmentListView.vue'
import ToolCallSkillView from './ToolCallSkillView.vue'
import ToolCallCloudObjectView from './ToolCallCloudObjectView.vue'
import ToolCallAskUserView from './ToolCallAskUserView.vue'
import ToolCallGateView from './ToolCallGateView.vue'
import ToolCallAgentView from './ToolCallAgentView.vue'
import ToolCallRawView from './ToolCallRawView.vue'
import ToolCallFileDetails from './ToolCallFileDetails.vue'
import ToolCallSessionDetails from './sessionTools/ToolCallSessionDetails.vue'
import { useToolAutoDisclosure, type ToolAutoDetails } from './useToolAutoDisclosure'
import { provideRetainedScope, useRetainedRef } from './retainedState'
import ToolOutputNotice from './ToolOutputNotice.vue'
import BackgroundToolStatus from './BackgroundToolStatus.vue'
import {
  backgroundTaskId,
  backgroundTaskLabels,
  useBackgroundTask,
} from '@/features/chat/composables/backgroundTasks'
import { buildFriendlyToolView, cloudSyncPercent, getToolCallFailure } from './toolCallFriendly'
import { useToolAborted, useUnexecutedLabel } from './useToolAborted'

const props = defineProps<{
  toolCall: ToolCallState
  expandDetails?: boolean
  autoDetails?: ToolAutoDetails
  // When this tool call shares a bubble with others (merged view), wrap the
  // compact block in its own terminal frame (box-in-box). A lone tool call
  // leaves this false and uses the bubble surface directly.
  framed?: boolean
  animateInitialFileList?: boolean
}>()

provideRetainedScope(`tc:${props.toolCall.id}`)
const { toolCallCompact } = storeToRefs(usePreferenceStore())

const displayStatus = computed(() => toolCallDisplayStatus(props.toolCall))
const aborted = useToolAborted(() => [props.toolCall])
const unexecutedLabel = useUnexecutedLabel(() => [props.toolCall])
const indicatorStatus = computed(() => toolCallIndicatorStatus(props.toolCall))
const statusDotClass = computed(() => {
  switch (indicatorStatus.value) {
    case 'running':
      return 'bg-lamp-run tool-status-running'
    case 'waiting':
      return 'bg-primary'
    case 'done':
      return 'bg-lamp-ok'
    case 'error':
      return 'bg-lamp-err'
    default:
      return ''
  }
})

const parsedArgs = computed(() => parseToolCallPayload(props.toolCall, 'args'))
const parsedResult = computed(() => parseToolCallPayload(props.toolCall, 'result'))
const taskId = computed(() => backgroundTaskId(props.toolCall))
// A backgrounded call keeps its own view; its state is the task's, not the receipt's.
const backgroundTask = useBackgroundTask(() => taskId.value)
const headerStatus = computed(() => {
  if (!taskId.value) return indicatorStatus.value
  if (backgroundTask.running.value) return 'running'
  return backgroundTask.task.value?.status === 'completed' ? 'done' : 'error'
})
// A server-written prompt (e.g. mount approval on use_environment) gates the
// call: the gate opens under the call's own view (useToolGateReveal), and its
// text comes only from the server event, never from the model's arguments.
const gatePrompt = computed(() => props.toolCall.meta?.askUser?.prompt)
// One prompt protocol (presence, countdown, answer) per call, owned here so it
// starts when the prompt arrives and survives its view being swapped (handoff,
// raw toggle). The views only render it.
const askUserCard = useAskUserCard({
  toolCallId: computed(() => props.toolCall.id),
  askUser: computed(() => props.toolCall.meta?.askUser),
})
// A decided gate ends the call's open phase: it folds together with the gate,
// instead of the result reopening it until a successor arrives.
const detailsMode = computed(() =>
  props.autoDetails === 'expanded' && gatePrompt.value && !askUserCard.pending.value
    ? 'collapsed'
    : props.autoDetails
)
const {
  expanded: detailsExpanded,
  visible: autoDetailsVisible,
  toggle: toggleAutoDetails,
  managed: autoDetailsManaged,
  liveContent,
  afterLeave: afterDetailsLeave,
} = useToolAutoDisclosure(() => detailsMode.value)
// argsComplete = the input channel is view-complete. Drives the output reveal
// (template v-if). Synced from the composable's contentComplete; a tool whose
// args were already final at mount starts complete.
const argsComplete = ref(props.toolCall.status !== 'running')
const toolRoot = ref<HTMLElement | null>(null)
const { showGate } = useToolGateReveal(
  () => !!gatePrompt.value,
  () => props.toolCall.meta?.askUser?.status === 'pending',
  argsComplete
)
// Merged calls frame each call; a gated one's frame holds the call and its gate.
const gateFramed = computed(() => !!props.framed && !!gatePrompt.value)
const viewFramed = computed(() => !!props.framed && !gatePrompt.value)
const resolvedFriendlyView = computed(() =>
  taskId.value
    ? // The result is only the receipt and progress stopped at the handoff; the real
      // output reaches the model in a task notification. Show the input alone.
      buildFriendlyToolView(props.toolCall.name, parsedArgs.value, undefined)
    : buildFriendlyToolView(
        props.toolCall.name,
        parsedArgs.value,
        props.toolCall.meta?.toolOutput
          ? parseToolResult(props.toolCall.meta.toolOutput.preview)
          : parsedResult.value,
        {
          status: displayStatus.value,
          resultAvailable: props.toolCall.result !== undefined,
          errorAvailable: !!props.toolCall.error,
          webFetchMeta: props.toolCall.meta?.webFetch,
          progress: props.toolCall.meta?.progress,
          subagentMeta: props.toolCall.meta?.subagent,
          gated: !!gatePrompt.value,
        }
      )
)
// A malformed final result must not unmount the outgoing friendly content mid-fold.
const lastFriendlyView = shallowRef(resolvedFriendlyView.value)
watch(resolvedFriendlyView, (view) => {
  if (view) lastFriendlyView.value = view
})
const friendlyView = computed(
  () => resolvedFriendlyView.value ?? (liveContent.value ? lastFriendlyView.value : null)
)
const todoView = computed(() =>
  friendlyView.value?.kind === 'todo-write' ? friendlyView.value : null
)
const commandView = computed(() =>
  friendlyView.value?.kind === 'command' ? friendlyView.value : null
)
const stdinView = computed(() => (friendlyView.value?.kind === 'stdin' ? friendlyView.value : null))
const readView = computed(() => (friendlyView.value?.kind === 'read' ? friendlyView.value : null))
const writeView = computed(() => (friendlyView.value?.kind === 'write' ? friendlyView.value : null))
const editView = computed(() => (friendlyView.value?.kind === 'edit' ? friendlyView.value : null))
const grepView = computed(() => (friendlyView.value?.kind === 'grep' ? friendlyView.value : null))
const globView = computed(() => (friendlyView.value?.kind === 'glob' ? friendlyView.value : null))
const listView = computed(() => (friendlyView.value?.kind === 'list' ? friendlyView.value : null))
const webFetchView = computed(() =>
  friendlyView.value?.kind === 'web-fetch' ? friendlyView.value : null
)
const webSearchView = computed(() =>
  friendlyView.value?.kind === 'web-search' ? friendlyView.value : null
)
const cloudSyncView = computed(() =>
  friendlyView.value?.kind === 'cloud-sync' ? friendlyView.value : null
)
const environmentView = computed(() =>
  friendlyView.value?.kind === 'environment' ? friendlyView.value : null
)
const machineStore = useMachineStore()
// Before the result names it, a machine target is named from the paired machine list.
const environmentLabel = computed(() => {
  const env = environmentView.value
  if (!env) return ''
  const paired = env.isMachine
    ? machineStore.machines.find((m) => m.id === env.environmentId)?.name
    : ''
  return env.info?.name || paired || env.environmentId
})
const environmentListView = computed(() =>
  friendlyView.value?.kind === 'environment-list' ? friendlyView.value : null
)
const skillView = computed(() => (friendlyView.value?.kind === 'skill' ? friendlyView.value : null))
const cloudObjectView = computed(() =>
  friendlyView.value?.kind === 'cloud-object' ? friendlyView.value : null
)
const taskStopView = computed(() =>
  friendlyView.value?.kind === 'task-stop' ? friendlyView.value : null
)
// The stopped task by its tool and outcome; only its id is known before the result.
const taskStopLabel = computed(() => {
  const stop = taskStopView.value
  if (!stop) return ''
  if (!stop.status) return stop.shortId
  const status =
    stop.status === 'running' && stop.cancelRequested
      ? '正在停止'
      : backgroundTaskLabels[stop.status]
  return [stop.tool, status].filter(Boolean).join(' · ')
})
// Never for a server prompt: its wording renders only in the gate.
const askUserView = computed(() =>
  friendlyView.value?.kind === 'ask-user' && !gatePrompt.value ? friendlyView.value : null
)
// A pending question must stay visible: it is waiting on the user.
const askUserPending = computed(
  () => !!askUserView.value && props.toolCall.meta?.askUser?.status === 'pending'
)
const agentView = computed(() => (friendlyView.value?.kind === 'agent' ? friendlyView.value : null))
const sessionView = computed(() =>
  friendlyView.value?.kind === 'session' ? friendlyView.value : null
)
const showRawDetails = useRetainedRef('raw', () => false)
// A background failure belongs to this task; its original result is only a receipt.
// Keep that error visible beside the raw receipt as well.
const backgroundError = computed(() => backgroundTask.task.value?.failure_reason || '')
const failureText = computed(
  () =>
    backgroundError.value ||
    getToolCallFailure(props.toolCall, friendlyView.value ? parsedResult.value : undefined)
)
const detailsId = useId()
// A backgrounded search has only its query, already in the header, unless it limits domains.
const webSearchHasDetails = computed(() => {
  const search = webSearchView.value
  if (!search) return false
  return !taskId.value || search.allowedDomains.length + search.blockedDomains.length > 0
})
const hasDetails = computed(
  () =>
    !!(
      (props.autoDetails !== undefined && (readView.value || writeView.value || editView.value)) ||
      sessionView.value?.rows.length ||
      todoView.value ||
      commandView.value ||
      stdinView.value ||
      grepView.value ||
      globView.value ||
      listView.value ||
      webFetchView.value ||
      webSearchHasDetails.value ||
      cloudSyncView.value ||
      environmentView.value?.info ||
      environmentListView.value?.hasResult ||
      skillView.value?.hasBundle ||
      (cloudObjectView.value?.hasResult && cloudObjectView.value.action !== 'delete') ||
      askUserView.value ||
      agentView.value
    )
)
const canToggleDetails = computed(
  () =>
    hasDetails.value &&
    !props.expandDetails &&
    detailsMode.value !== 'expanded' &&
    !askUserPending.value
)
const detailsVisible = computed(
  () => props.expandDetails || autoDetailsVisible.value || askUserPending.value
)
// The file's own pane is open: its hover preview would only repeat it.
const fileDetailsOpen = computed(
  () => detailsVisible.value && !showRawDetails.value && autoDetailsManaged.value
)
const isSingleLine = computed(
  () => !showRawDetails.value && (!hasDetails.value || !detailsVisible.value) && !failureText.value
)
useBubbleResizeMotion(toolRoot, [
  () => showGate.value,
  // The gate collapses to one line once answered.
  () => showGate.value && askUserCard.pending.value,
  () => (!autoDetailsManaged.value ? showRawDetails.value : undefined),
  () => (!autoDetailsManaged.value ? detailsVisible.value : undefined),
])
const toggleRaw = () => {
  showRawDetails.value = !showRawDetails.value
  if (showRawDetails.value && props.autoDetails !== undefined) detailsExpanded.value = true
}
const toggleDetails = () => {
  if (canToggleDetails.value) toggleAutoDetails()
}
watch(
  () => props.toolCall.id,
  () => {
    detailsExpanded.value = false
    showRawDetails.value = false
  }
)
// Leave the answered card open so the settled choices stay in view.
watch(
  askUserPending,
  (pending) => {
    if (pending) detailsExpanded.value = true
  },
  { immediate: true }
)
const headerInlineQuery = computed(
  () =>
    sessionView.value?.context ||
    commandView.value?.description ||
    commandView.value?.command ||
    stdinView.value?.shortId ||
    webSearchView.value?.query.trim() ||
    grepView.value?.pattern ||
    globView.value?.pattern ||
    listView.value?.path ||
    webFetchView.value?.url ||
    cloudSyncView.value?.source ||
    environmentLabel.value ||
    environmentListView.value?.environmentId ||
    (environmentListView.value?.allSessions ? '全部会话' : '') ||
    skillView.value?.name ||
    cloudObjectView.value?.path ||
    taskStopLabel.value ||
    (askUserView.value?.questions.length === 1 ? askUserView.value.questions[0]?.question : '') ||
    agentView.value?.description ||
    ''
)
const headerProgress = computed(() => {
  if (displayStatus.value !== 'running') return null
  return cloudSyncPercent(cloudSyncView.value?.progress)
})
const AGENT_ENDINGS: Record<string, string> = {
  max_iterations: '达到步数上限',
  cancelled: '已取消',
  error: '出错',
}
// While running: the step in progress, one past the rounds ended. In the background
// they come from its task, the call's own progress having stopped at the handoff.
// Once ended: the tool call succeeds even when its sub-agent did not, so the header says so.
const headerAgentRound = computed(() => {
  const agent = agentView.value
  if (!agent) return ''
  if (taskId.value)
    return backgroundTask.running.value
      ? `第 ${(backgroundTask.task.value?.rounds ?? 0) + 1} 步`
      : ''
  if (displayStatus.value === 'running') return `第 ${agent.round + 1} 步`
  return AGENT_ENDINGS[agent.status] ?? ''
})
const headerAgentWarn = computed(() => !!agentView.value && agentView.value.status in AGENT_ENDINGS)
const router = useRouter()
const { conversations, activeConversationId, activities } = storeToRefs(useChatStore())
const agentChild = computed(() => {
  if (!agentView.value) return ''
  const treeId = conversations.value.find((c) => c.id === activeConversationId.value)?.treeId
  return subagentBranchId(
    { id: props.toolCall.id, treeId, continuedSessionId: agentView.value.continuedSessionId },
    conversations.value
  )
})
// The old call's result stays fixed; the session and current task describe later work.
const agentContinuation = computed(() => {
  const child = agentChild.value
  if (props.toolCall.status === 'running') return ''
  const current = backgroundTask.context?.tasks.value.find(
    (task) => task.session_id === child && task.tool === 'Agent' && task.status === 'running'
  )
  if (current && current.id !== taskId.value) return '子代理继续运行中'
  const activity = activities.value[child]
  if (activity?.running && !backgroundTask.running.value) return '子代理继续运行中'
  return agentView.value?.backgroundWorkPending ? '本轮结束时仍有后台工作' : ''
})
const openAgentChild = () => {
  if (agentChild.value) void router.push({ name: 'conversation', params: { id: agentChild.value } })
}
const hasArgs = computed(() => parsedArgs.value !== undefined && parsedArgs.value !== '')
const hasResult = computed(() => parsedResult.value !== undefined && parsedResult.value !== '')

const argEntries = computed(() => {
  const d = parsedArgs.value
  return isPlainObject(d) ? Object.entries(d) : null
})

// E1 副标题：短标量参数挤在标题下一行（· 分隔），复杂值降级为折叠块
const inlineArgs = computed(
  () => argEntries.value?.filter(([, v]) => !isMultiline(v) && !isCollapsible(v)) ?? null
)
const blockArgs = computed(
  () => argEntries.value?.filter(([, v]) => isMultiline(v) || isCollapsible(v)) ?? null
)
// 非对象入参且为简单标量时，直接作为副标题文本
const inlineScalarArg = computed(() =>
  !argEntries.value &&
  hasArgs.value &&
  !isMultiline(parsedArgs.value) &&
  !isCollapsible(parsedArgs.value)
    ? cachedFormatValue(parsedArgs.value)
    : null
)

// Typewriter for the inline args subtitle. The args JSON streams in delta-by-
// delta; partial-json already turns each prefix into a structured object whose
// field VALUES only grow (and new fields only append at the end), so the flat
// "key val · key2 val2" rendering is a monotonically-growing string — exactly
// what useStreamingText needs. We feed that one string through a single smoothing
// channel per ToolCallBubble, so multiple concurrent tool calls each animate on
// their own RAF without a shared scheduler. Block/complex args render structured
// below and are NOT part of this typewriter. The faint key/value opacity nuance
// is traded for a plain smoothed line (the "中等" granularity) so the streaming
// and final renders are identical — no representation swap, no end-of-stream snap.
const inlineArgsText = computed(() => {
  if (inlineScalarArg.value !== null) return inlineScalarArg.value
  const entries = inlineArgs.value
  if (!entries?.length) return ''
  return entries.map(([key, val]) => `${key} ${cachedFormatValue(val)}`).join(' · ')
})

// Output text (compact mode): the formatted result blob, also typewriter-smoothed
// on the composable's second channel. Tool results arrive as one big blob (not a
// token stream), so this channel runs in BUDGET mode — it drains the whole text
// within OUTPUT_BUDGET ms regardless of size (a huge blob is still capped by
// MAX_CHARS_PER_FRAME), guaranteeing it never drags on.
const OUTPUT_BUDGET = 500
const outputText = computed(() => (hasResult.value ? formatToolResult(parsedResult.value) : ''))

const isArgsStreaming = computed(() => props.toolCall.status === 'running')

// Display sequencing: the bubble only mounts once its step is revealed, so the
// channels need no gate of their own beyond input-before-output. Both jump to
// their full text when the step fast-forwards (a successor arrived).
const sequence = useDisplaySequence()
const fastForward = () => sequence?.tool(props.toolCall.id).fastForward === true

const stream = useStreamingText({
  rawContent: inlineArgsText,
  rawReasoning: outputText,
  isStreaming: isArgsStreaming,
  content: {
    // The result is the input's successor: once it arrives, show the rest of the args.
    finish: () => hasResult.value || fastForward(),
    rawSettled: () => props.toolCall.status !== 'running',
  },
  reasoning: {
    gate: () => argsComplete.value,
    finish: fastForward,
    budgetMs: OUTPUT_BUDGET,
    rawSettled: () => props.toolCall.status !== 'running',
  },
})
const displayInlineArgs = stream.displayContent
const displayOutput = stream.displayReasoning
watch(stream.contentComplete, (v) => (argsComplete.value = v), { immediate: true })
</script>

<template>
  <div ref="toolRoot" :class="{ 'tool-term': gateFramed }">
    <template v-if="friendlyView">
      <div
        class="tool-friendly"
        :class="{ 'tool-term': viewFramed, 'tool-friendly--single-line': isSingleLine }"
      >
        <ToolCallHeader
          :status="headerStatus"
          :background="!!taskId"
          :aborted="aborted"
          :unexecuted-label="unexecutedLabel"
          :raw="showRawDetails"
          :can-toggle-details="canToggleDetails"
          :expanded="detailsVisible"
          :details-id="detailsId"
          @toggle-raw="toggleRaw"
          @toggle-details="toggleDetails"
        >
          <ListChecks
            v-if="friendlyView.kind === 'todo-write'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <Terminal
            v-else-if="friendlyView.kind === 'command'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <Square v-else-if="stdinView?.action === 'stop'" class="h-3 w-3 shrink-0 text-primary" />
          <Keyboard
            v-else-if="friendlyView.kind === 'stdin'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <FileText
            v-else-if="friendlyView.kind === 'read'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <FilePlus2
            v-else-if="friendlyView.kind === 'write'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <PencilLine
            v-else-if="friendlyView.kind === 'edit'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <FolderSearch
            v-else-if="friendlyView.kind === 'glob'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <FolderTree
            v-else-if="friendlyView.kind === 'list'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <Globe
            v-else-if="friendlyView.kind === 'web-fetch'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <CloudDownload
            v-else-if="cloudSyncView?.direction === 'pull'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <CloudUpload v-else-if="cloudSyncView" class="h-3 w-3 shrink-0 text-primary" />
          <Laptop v-else-if="environmentView?.isMachine" class="h-3 w-3 shrink-0 text-primary" />
          <Server v-else-if="environmentView" class="h-3 w-3 shrink-0 text-primary" />
          <Layers v-else-if="environmentListView" class="h-3 w-3 shrink-0 text-primary" />
          <Zap v-else-if="skillView" class="h-3 w-3 shrink-0 text-primary" />
          <Link
            v-else-if="cloudObjectView?.action === 'link'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <Trash2
            v-else-if="cloudObjectView?.action === 'delete'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <Cloud v-else-if="cloudObjectView" class="h-3 w-3 shrink-0 text-primary" />
          <Square v-else-if="taskStopView" class="h-3 w-3 shrink-0 text-primary" />
          <MessageQuestion v-else-if="askUserView" class="h-3 w-3 shrink-0 text-primary" />
          <AgentSymbol v-else-if="agentView" :size="12" class="shrink-0 text-primary" />
          <LayoutList
            v-else-if="sessionView?.tool === 'ListSessions'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <BookOpenText
            v-else-if="sessionView?.tool === 'ReadSession'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <MessageSquare
            v-else-if="sessionView?.tool === 'SendMessage'"
            class="h-3 w-3 shrink-0 text-primary"
          />
          <Search v-else class="h-3 w-3 shrink-0 text-primary" />
          <span class="shrink-0 text-xs font-medium leading-tight text-ink">
            {{ friendlyView.displayName }}
          </span>
          <span
            v-if="headerInlineQuery"
            :title="sessionView?.context"
            class="min-w-0 flex-1 truncate text-xs leading-tight text-ink-2"
          >
            {{ headerInlineQuery }}
          </span>
          <span v-if="sessionView?.outcome" class="shrink-0 text-meta tabular-nums text-ink-3">
            {{ sessionView.outcome }}
          </span>
          <span
            v-if="headerProgress !== null"
            class="shrink-0 rounded-sm bg-fill-1 px-1.5 py-0.5 text-meta font-medium tabular-nums leading-none text-ink-2"
          >
            {{ headerProgress }}%
          </span>
          <span
            v-if="headerAgentRound"
            class="shrink-0 rounded-sm px-1.5 py-0.5 text-meta font-medium tabular-nums leading-none"
            :class="
              headerAgentWarn && displayStatus !== 'running'
                ? agentView?.status === 'error'
                  ? 'bg-danger-soft text-danger-ink'
                  : 'bg-warn-soft text-warn-ink'
                : 'bg-fill-1 text-ink-3'
            "
          >
            {{ headerAgentRound }}
          </span>
          <span v-if="agentContinuation" class="text-meta leading-tight text-ink-3">
            {{ agentContinuation }}
          </span>
          <BackgroundToolStatus v-if="taskId" :task-id="taskId" />
          <button
            v-if="agentChild"
            type="button"
            data-open-subagent
            class="tool-header-action shrink-0"
            data-share-ui="true"
            aria-label="打开子会话"
            title="打开子会话"
            @click.stop="openAgentChild"
          >
            <ArrowUpRight class="h-3 w-3" />
          </button>
          <ToolCallReadView
            v-if="readView"
            :read="readView"
            :is-running="displayStatus === 'running'"
            :images="toolCall.images"
            :preview-disabled="fileDetailsOpen"
          />
          <ToolCallWriteView
            v-if="writeView"
            :write="writeView"
            :is-running="displayStatus === 'running'"
            :preview-disabled="fileDetailsOpen"
          />
          <ToolCallEditView
            v-if="editView"
            :edit="editView"
            :is-running="displayStatus === 'running'"
            variant="inline"
            :preview-disabled="fileDetailsOpen"
          />
        </ToolCallHeader>
        <ToolCallImages
          v-if="readView && toolCall.images?.length"
          :images="toolCall.images"
          :label="readView.filePath"
        />
        <ToolCallDetailsTransition
          :flow="autoDetailsManaged"
          :content-key="showRawDetails"
          @after-leave="afterDetailsLeave"
        >
          <div
            v-show="detailsVisible || (autoDetails === undefined && showRawDetails)"
            :id="detailsId"
            :class="['tool-details', showRawDetails && 'tool-raw-content']"
          >
            <template v-if="!showRawDetails">
              <ToolCallFileDetails
                v-if="autoDetailsManaged && (readView || writeView || editView)"
                :view="(readView || writeView || editView)!"
                :args="parsedArgs"
              />
              <ToolCallSessionDetails v-else-if="sessionView" :view="sessionView" />
              <ToolCallTodoView
                v-else-if="todoView"
                :todos="todoView.todos"
                :is-streaming="toolCall.status === 'running'"
              />
              <ToolCallCommandView
                v-else-if="commandView"
                :command="commandView"
                :is-running="displayStatus === 'running'"
                :flush-mode="framed ? 'term' : 'bubble'"
              />
              <ToolCallStdinView
                v-else-if="stdinView"
                :stdin="stdinView"
                :is-running="displayStatus === 'running'"
                :flush-mode="framed ? 'term' : 'bubble'"
              />
              <ToolCallGrepView
                v-else-if="grepView"
                :grep="grepView"
                :is-running="displayStatus === 'running'"
                :animate-initial-file-list="animateInitialFileList"
              />
              <ToolCallGlobView
                v-else-if="globView"
                :glob="globView"
                :is-running="displayStatus === 'running'"
                :animate-initial-file-list="animateInitialFileList"
              />
              <ToolCallListView
                v-else-if="listView"
                :list="listView"
                :is-running="displayStatus === 'running'"
                :animate-initial-file-list="animateInitialFileList"
              />
              <ToolCallWebFetchView
                v-else-if="webFetchView"
                :web-fetch="webFetchView"
                :is-running="displayStatus === 'running'"
              />
              <ToolCallWebSearchView
                v-else-if="webSearchView && webSearchHasDetails"
                :web-search="webSearchView"
                :is-running="displayStatus === 'running'"
                :animate-initial-file-list="animateInitialFileList"
              />
              <ToolCallCloudSyncView
                v-else-if="cloudSyncView"
                :sync="cloudSyncView"
                :is-running="displayStatus === 'running'"
              />
              <ToolCallEnvironmentView
                v-else-if="environmentView?.info"
                :info="environmentView.info"
              />
              <ToolCallEnvironmentListView
                v-else-if="environmentListView?.hasResult"
                :list="environmentListView"
              />
              <ToolCallSkillView v-else-if="skillView?.hasBundle" :skill="skillView" />
              <ToolCallCloudObjectView
                v-else-if="cloudObjectView?.hasResult && cloudObjectView.action !== 'delete'"
                :object="cloudObjectView"
              />
              <ToolCallAskUserView
                v-else-if="askUserView"
                :view="askUserView"
                :card="askUserCard"
              />
              <ToolCallAgentView
                v-else-if="agentView"
                :agent="agentView"
                :is-running="displayStatus === 'running'"
              />
            </template>
            <ToolCallRawView
              v-else
              :tool-call="toolCall"
              :framed="false"
              :tool-call-compact="toolCallCompact"
              :status-dot-class="statusDotClass"
              :parsed-args="parsedArgs"
              :parsed-result="parsedResult"
              :has-args="hasArgs"
              :has-result="hasResult"
              :block-args="blockArgs"
              :display-inline-args="liveContent ? inlineArgsText : displayInlineArgs"
              :display-output="liveContent ? formatToolResult(parsedResult) : displayOutput"
              :args-complete="liveContent || argsComplete"
            />
          </div>
        </ToolCallDetailsTransition>
        <div
          v-if="failureText && (!showRawDetails || backgroundError)"
          class="mt-2 rounded-md bg-destructive/10 px-3 py-2 text-xs leading-relaxed text-destructive/85"
        >
          {{ failureText }}
        </div>
      </div>
    </template>

    <template v-else>
      <ToolCallHeader
        v-if="autoDetails !== undefined"
        :status="headerStatus"
        :background="!!taskId"
        :aborted="aborted"
        :unexecuted-label="unexecutedLabel"
        :raw="false"
        :can-toggle-raw="false"
        :can-toggle-details="detailsMode !== 'expanded' && !expandDetails"
        :expanded="detailsVisible"
        :details-id="detailsId"
        @toggle-details="toggleAutoDetails"
      >
        <Terminal class="h-3 w-3 shrink-0 text-primary" />
        <span class="truncate text-xs font-medium">{{ toolCall.name }}</span>
      </ToolCallHeader>
      <ToolCallDetailsTransition :flow="autoDetailsManaged" @after-leave="afterDetailsLeave">
        <div
          v-show="autoDetails === undefined || detailsVisible"
          :id="detailsId"
          class="tool-details"
        >
          <ToolCallRawView
            :tool-call="toolCall"
            :framed="viewFramed"
            :tool-call-compact="toolCallCompact"
            :status-dot-class="statusDotClass"
            :parsed-args="parsedArgs"
            :parsed-result="parsedResult"
            :has-args="hasArgs"
            :has-result="hasResult"
            :block-args="blockArgs"
            :display-inline-args="liveContent ? inlineArgsText : displayInlineArgs"
            :display-output="liveContent ? formatToolResult(parsedResult) : displayOutput"
            :args-complete="liveContent || argsComplete"
          />
        </div>
      </ToolCallDetailsTransition>
    </template>
    <!-- Arrives with the result metadata; opens and follows its text like a disclosure. -->
    <ToolCallDetailsTransition flow>
      <ToolOutputNotice v-if="toolCall.meta?.toolOutput" :output="toolCall.meta.toolOutput" />
    </ToolCallDetailsTransition>
    <Transition name="tool-gate">
      <ToolCallGateView v-if="gatePrompt && showGate" :prompt="gatePrompt" :card="askUserCard" />
    </Transition>
  </div>
</template>

<style>
/* Inner frame for merged tool calls; status is carried by the shared header. */
.tool-term {
  border-radius: 8px;
  border: 1px solid var(--edge);
  background: hsl(var(--background));
  padding: 9px 12px;
}

/* The gate opening under its call; the bubble's resize motion grows the height. */
.tool-gate-enter-active {
  transition:
    opacity var(--motion-fade-duration) var(--motion-fade),
    transform var(--motion-layout-duration) var(--motion-layout);
}
.tool-gate-enter-from {
  opacity: 0;
  transform: translateY(4px);
}
@media (prefers-reduced-motion: reduce) {
  .tool-gate-enter-active {
    transition: none;
  }
}
/* divider between the tool's args/result, inside the shared AI bubble */
.tool-term-divider {
  border-top: 1px solid var(--line);
}

/* Blinking caret trailing the args typewriter, shown only while the input is
 * still typing (argsComplete false). The args subtitle is a plain text span (not
 * markdown), so it can't reuse MessageBubble's MdPreview ::after caret — this is
 * a real inline element appended after the last char. Self-contained keyframe so
 * it doesn't couple to the scoped cursor-blink in animations.css. */
.tool-args-cursor {
  display: inline-block;
  width: 2px;
  height: 0.9em;
  margin-left: 1px;
  vertical-align: text-bottom;
  background-color: hsl(var(--muted-foreground) / 0.6);
  animation: tool-args-cursor-blink 1s step-end infinite;
}

@keyframes tool-args-cursor-blink {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0;
  }
}
</style>
