<script setup lang="ts">
import {
  ref,
  computed,
  inject,
  provide,
  watch,
  nextTick,
  onMounted,
  onUnmounted,
  shallowReactive,
  shallowRef,
  toRaw,
  toRef,
  watchEffect,
} from 'vue'
import {
  useVirtualizer,
  defaultRangeExtractor,
  type Range,
  type Virtualizer,
} from '@tanstack/vue-virtual'
import { Menu, Moon, Sun, Share2, Copy, Download, Loader2 } from '@/shared/icons'
import type { ImageAttachment, Message } from '@/features/chat'
import type { AvatarItem, ContinueOptions } from '@/features/chat/types'
import MessageBubble from './MessageBubble.vue'
import ChatMessageRow from './ChatMessageRow.vue'
import ShareCheckMark from './ShareCheckMark.vue'
import { EnterGroup } from './EnterGroup'
import MessageTimeSeparator from './MessageTimeSeparator.vue'
import { conversationLabels } from '@/features/chat/utils/conversationLabels'
import BackToBottomButton from './BackToBottomButton.vue'
import { useRenderedActivity } from './messageBubble/useRenderedActivity'
import { useConversationReadReceipt } from '@/features/chat/composables/useConversationReadReceipt'
import { backgroundTasksKey, useBackgroundTasks } from '@/features/chat/composables/backgroundTasks'
import { provideAskUserQuestion } from '@/features/chat/composables/askUserQuestion'
import { provideDisplaySequence } from './messageBubble/useDisplaySequence'
import { displaySources } from '@/features/chat/groupToolCallMessages'
import { canContinueBranch, supersededInterrupted } from '@/features/chat/utils/runContinuation'
import { provideRunActive } from './useToolAborted'
import { BUBBLE_ENTRANCE_MS } from './useFlowEnterMotion'
import { followLayout, holdFollow } from '@/shared/motion/followLayout'
import { layoutSpring } from '@/shared/motion/tokens'
import { useFloatingDock } from './useFloatingDock'
import ChatInput from './ChatInput.vue'
import ChatNotice from './ChatNotice.vue'
import QueuedTurns from './QueuedTurns.vue'
import DraftRouteHint from './DraftRouteHint.vue'
import EmptyGreeting from './emptyScreen/EmptyGreeting.vue'
import EmptyWatermark from './emptyScreen/EmptyWatermark.vue'
import type { NextRoute } from '@/features/provider'
import { useDraftHandoff, useQueuedHandoff } from './useQueuedHandoff'
import RunActivity from './RunActivity.vue'
import { revealCompactionDivider } from './compactionDividerMotion'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { goesOnAs, heldOn, shownOn, type Shown } from '@/features/chat/shownKey'
import { conversationDisplayMessages } from '@/features/chat/utils/conversationDisplayMessages'
import { turnBranches } from '@/features/chat/utils/turnBranches'
import ModelAvatar from './ModelAvatar.vue'
import ContextFootnote from './ContextFootnote.vue'
import { summarizeUsage } from '@/features/chat/usage'
import { extractConversationAvatars } from '@/features/chat/utils/responders'
import {
  copyConversationImage,
  createConversationImageFilename,
  downloadConversationImage,
  downloadErrorMessage,
  renderConversationImage,
  type ConversationImageExportError,
} from '@/features/chat/share/exportConversationImage'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { switchChannel } from '@/shared/api/chatApi'
import { RUN_TROUBLE } from './runTrouble'
import { isActiveTrouble, keepsWaitingDots } from '@/features/chat/composables/runTroubleState'
import { fetchModelRoute } from '@/features/provider/api/modelApi'
import { useModelCatalogStore } from '@/features/provider/stores/modelCatalogStore'
import { storeToRefs } from 'pinia'
import { useEventListener } from '@/shared/composables/useEventListener'
import { useMediaQuery } from '@/shared/composables/useMediaQuery'
import { useStickToBottom } from './messageBubble/useStickToBottom'
import { staggerBatchEntrance } from './batchEntrance'
import { provideRetainedStateStore, resetRetained } from './retainedState'
import { useHeldScrollOffset } from './useHeldScrollOffset'
import { useStallIndicator, useStallPill } from './useStallIndicator'
import { registerMessageRevealer } from './messageRevealer'
import MessageMenu from './messageMenu/MessageMenu.vue'
import MessageMenuHandle from './messageMenu/MessageMenuHandle.vue'
import type { MessageMenuAction, MessageMenuRequest } from './messageMenu/types'
import { useMessageMenuTrigger } from './messageMenu/useMessageMenuTrigger'
import type { SettingsSection } from '@/shared/composables/useDestinationNav'

const props = defineProps<{
  messages: Message[]
  loading?: boolean
  historyLoading?: boolean
  readingActive?: boolean
  conversationTitle?: string
  isStreaming?: boolean
  isRunning?: boolean
  sendDisabled?: boolean
  // Shown in the title until the conversation has a reply to draw its avatars from.
  pendingAvatars?: AvatarItem[]
  interactionBlocked?: boolean
  conversationId?: string | null
  // A new conversation's draft shown instead, its composer under its key; it has no title.
  draftKey?: string | null
  sessionId?: string
  fullBleed?: boolean
  // Target immersive (mobile) state. Unlike fullBleed it is NOT held during the
  // sidebar slide, so the chat frame (border/radius/shadow) can morph in sync with it.
  immersive?: boolean
  /** The model's context window in tokens; unknown leaves out the share of it used. */
  contextWindow?: number
  /** Where the next request goes, said where its bubble will land; given only while there is a draft. */
  route?: NextRoute | null
  /** A newer route for the draft is being checked (the model changed under it). */
  routeChecking?: boolean
}>()

const emit = defineEmits<{
  (e: 'send', payload: { text: string; attachments?: ImageAttachment[] }): void
  (e: 'regenerate', payload: { messageId: string }): void
  (
    e: 'edit-message',
    payload: { messageId: string; text: string; attachments?: ImageAttachment[] }
  ): void
  (e: 'switch-branch', sessionId: string): void
  (e: 'continue', options: ContinueOptions): void
  (e: 'open-settings', section: SettingsSection): void
  (e: 'stop'): void
  (e: 'back'): void
  (e: 'draft', hasDraft: boolean): void
}>()

const scrollAreaRef = ref<HTMLDivElement | null>(null)
const contentRef = ref<HTMLDivElement | null>(null)
// A send held until its 202 (a draft's, the view's a send went from) has its own bar.
const held = computed(() => heldOn(props.draftKey ?? props.conversationId))
// What the card shows, the draft or the entry and the view over it, as the scope every
// view-scoped state below keys on: a switch is a new scope; what goes on as the same
// screen (`goesOnAs`) keeps it.
const shown = computed<{ of: Shown; scope: number }>((previous) => {
  const of = shownOn(props.draftKey ?? props.conversationId)
  if (!previous) return { of, scope: 0 }
  if (previous.of === of) return previous
  return { of, scope: goesOnAs(previous.of, of) ? previous.scope : previous.scope + 1 }
})
const scope = computed(() => `shown:${shown.value.scope}`)
// Folds a reader opened survive their row unmounting; scoped to one conversation.
const retainedState = provideRetainedStateStore()
watch(scope, () => {
  retainedState.clear()
  heldOffset.reset()
})

// Track source objects: streaming may replace a temporary ID before the first paint.
const newMessages = ref<Map<Message, 'live' | 'batch' | 'pill' | 'draft'>>(new Map())
const isInitialLoad = ref(true)
// 追踪上一次显示的内容，用于区分切换和新消息
const previousScope = ref(scope.value)

// 黏底状态机：阈值在移动端放宽，与 ChatLayout 的 isMobile 断点一致；用直接 media
// query 而非 fullBleed，避免 sidebar 滑出动画期间阈值抖动。
const isMobile = useMediaQuery('(max-width: 767.98px)')
const headerClear = computed(() =>
  props.fullBleed ? 'calc(env(safe-area-inset-top) + 3rem)' : '3rem'
)
const isGenerating = computed(() => props.isRunning === true || props.isStreaming === true)
const chatStore = useChatStore()
// Rows name their model by key (live) or catalog id (history).
const { resolveModelKey: keyOf } = useModelCatalogStore()
// The entry whose own run, queue and tasks show here: none while a held send shows instead.
const shownEntry = computed(() => (held.value ? null : (props.conversationId ?? null)))
const runTiming = computed(
  () => (held.value ? held.value.timing : chatStore.runTiming(props.conversationId ?? null)) ?? null
)
const retryHintMessage = computed(() =>
  isGenerating.value ? props.messages.findLast((message) => message.retryHint) : undefined
)
const retryHint = computed(() => retryHintMessage.value?.retryHint ?? '')
// The last message on the branch, which a continue goes on from.
const branchTail = computed(() => props.messages.findLast((message) => !message.hidden))
// What a reply's trouble line asks for: switch now (to the next channel or the
// one picked), continue the stopped run (switching or not), or the channel settings.
// Its buttons act only on the run the composer could act on: one retrying
// now, or the stopped one the branch ends with while nothing runs.
provide(RUN_TROUBLE, {
  act: (action, message, channel) => {
    // A switch names the channel the user saw the run on: the run drops it once
    // it moved on from there.
    if (action === 'switch-now') {
      if (sessionId.value)
        void switchChannel(sessionId.value, {
          to: channel,
          from: message.trouble?.channelId,
        }).catch(() => {})
    } else if (action === 'open-channels') emit('open-settings', 'channels')
    else if (action === 'switch-continue') handleContinue({ switchChannel: true, channel })
    else handleContinue()
  },
  actionable: (message) => {
    const state = message.trouble?.state
    if (isActiveTrouble(message.trouble)) return isGenerating.value && !!sessionId.value
    const tail = branchTail.value
    return (
      state === 'stopped' &&
      canContinue.value &&
      !!tail &&
      displaySources(message).members.some((member) => toRaw(member) === toRaw(tail))
    )
  },
  channels: (message) =>
    message.model ? fetchModelRoute(keyOf(message.model) ?? message.model) : Promise.resolve([]),
})
// Stream recovery is not evidence that the device is offline.
const reconnecting = computed(() => isGenerating.value && !!runTiming.value?.reconnecting)
// A sent stop whose confirmation an outage holds up (a healthy stop says so in the dock).
const stopHeldUp = computed(() => !!runTiming.value?.stopping && reconnecting.value)
const isOffline = ref(navigator.onLine === false)
const syncNetworkStatus = () => {
  isOffline.value = navigator.onLine === false
}
useEventListener(window, 'online', syncNetworkStatus)
useEventListener(window, 'offline', syncNetworkStatus)
const {
  atBottom,
  arrivedBottom,
  smoothToBottom,
  cancelSmooth,
  pin,
  forceToBottom,
  start,
  observeContent,
  captureBottomAnchor,
} = useStickToBottom({
  scrollRef: scrollAreaRef,
  isGenerating,
  isMobile,
  // Into the room under the last line (the scroller's 28px bottom padding and the last
  // row's mb-2), leaving 12px of it above the dock.
  followRoom: 24,
  // The waiting dots stand under whatever grows above them: keep them still.
  followsGrowth: () =>
    !contentRef.value?.querySelector('.ai-bubble.waiting-state, [data-stall-indicator]'),
  followRows: () => contentRef.value?.querySelectorAll('[data-message-id]'),
})
const heldOffset = useHeldScrollOffset(scrollAreaRef)

// Merge toggle (independent of the compact/classic style): when on, a run of
// consecutive tool-call messages + the first following text reply collapse into
// one bubble. Purely presentational — never mutates source messages.
const {
  mergeToolCalls,
  autoExpandStreamingTools,
  secondaryLongContentAutoCollapse,
  isDark,
  hideTimestamp,
  headerFade,
} = storeToRefs(usePreferenceStore())
const sourceRenderKeys = new WeakMap<Message, number>()
let nextRenderKey = 0
const messageRenderKeys = computed(() => {
  const keys = new Map<string, number>()
  for (const message of props.messages) {
    let key = sourceRenderKeys.get(message)
    if (key === undefined) {
      key = nextRenderKey++
      sourceRenderKeys.set(message, key)
    }
    keys.set(message.id, key)
  }
  return keys
})
const activity = computed(() =>
  shownEntry.value ? chatStore.activities[shownEntry.value] : undefined
)
const sessionId = computed(
  () => props.sessionId ?? [...props.messages].reverse().find((m) => m.sessionId)?.sessionId
)
// This branch's last run as the server reports it, once nothing generates here.
const lastRunStatus = computed(() => {
  const run = activity.value?.latest_run
  if (!run || isGenerating.value || run.session_id !== sessionId.value) return undefined
  return run.status
})
const terminalNotices: Record<string, string> = {
  failed: '本轮运行失败',
  cancelled: '本轮已停止',
  interrupted: '本轮运行已中断',
}
const terminalNotice = computed(() => terminalNotices[lastRunStatus.value ?? ''] ?? '')
// Runs are unique per conversation tree, so a run on another branch counts too.
const runActive = computed(() => isGenerating.value || activity.value?.running === true)
provideRunActive(runActive)
// The branch on screen did not end normally and nothing runs: offer to continue it.
// A view over the entry (a map node, an edit, a retry) is not the session a request would use.
const canContinue = computed(
  () =>
    !runActive.value &&
    !props.sendDisabled &&
    !props.historyLoading &&
    !!sessionId.value &&
    !!props.conversationId &&
    !chatStore.showsView(props.conversationId) &&
    canContinueBranch(props.messages)
)

// Display sequencing (docs/design/stream-display-sequencing.md): only the live
// tail queues. History and a conversation switch show as they are; a round
// replay is held until its backlog is in, then shows as one batch; a stop or
// failure snaps everything to its latest state.
const replayHeld = computed(() => chatStore.isReplayHeld(shownEntry.value))
const stopRequested = ref(false)
watch(
  () => props.isStreaming === true,
  (streaming) => {
    if (streaming) stopRequested.value = false
  },
  { flush: 'sync' }
)
const handleStop = () => {
  stopRequested.value = true
  emit('stop')
}
// Steps first seen before the post-render sync of a switch are that conversation's history.
const sequenceScope = ref(scope.value)
watch(scope, (now) => (sequenceScope.value = now), { flush: 'post' })
// Stopped / failed: everything jumps to its latest state.
const sequenceSnap = computed(
  () =>
    stopRequested.value ||
    (!isGenerating.value && (!!terminalNotice.value || props.messages.at(-1)?.status === 'error'))
)
// The reply that arrived while the stall dots showed. When it opens a row of its
// own, that row takes their place.
const pillClaim = shallowRef<Message | null>(null)
// The turn a send from a draft appends opens from the draft's dots.
const draftHandoff = useDraftHandoff()
// The claimed reply starts a row of its own (it may instead join the last one): the
// dots wait for that row and it takes their place.
const opensOwnRow = () => {
  const claim = pillClaim.value
  return (
    !!claim && groupedRows.value.some((row) => toRaw(displaySources(row).members[0]!) === claim)
  )
}
const stallPill = useStallPill({
  opensOwnRow,
  onRelease: () => {
    pillClaim.value = null
    // What played is output: the next dots wait a full stall delay after it.
    resetStall()
  },
})
const sequence = provideDisplaySequence({
  messages: toRef(props, 'messages'),
  renderKey: (message) => messageRenderKeys.value.get(message.id),
  live: computed(() => props.isStreaming === true),
  baseline: computed(
    () => !!props.historyLoading || isInitialLoad.value || sequenceScope.value !== scope.value
  ),
  snap: sequenceSnap,
  hold: replayHeld,
  autoCollapseReasoning: secondaryLongContentAutoCollapse,
  autoExpandTools: autoExpandStreamingTools,
  paused: stallPill.frozen,
})

// A new source enters (pop-in + follow) when it first reaches the screen, which
// for a queued step is its reveal, not its arrival.
// Reactive so the reveal watcher below re-tracks newly appended sources.
const awaitingEntry = shallowReactive(new Set<Message>())
// Sources appended after the conversation loaded. Their rows stay mounted and are
// the only ones new to a reader; history arrives complete.
const liveSources = shallowReactive(new Set<Message>())
// 'batch': revealed as one batch (a hold release, or steps behind one already final).
// 'pill': the first assistant row revealed while the stall dots show; it opens from them.
// 'draft': the turn just sent from a draft whose dots showed; it opens from them.
const markNew = (message: Message, kind: 'live' | 'batch' | 'pill' | 'draft') => {
  const raw = toRaw(message)
  newMessages.value.set(raw, kind)
  setTimeout(() => newMessages.value.delete(raw), BUBBLE_ENTRANCE_MS)
}
const promoteEntered = () => {
  const entered: Message[] = []
  // Bubbles entering together pop in a little apart; the one opening from the dots
  // morphs out of them in place instead.
  const staggered = new Set<Message>()
  for (const message of awaitingEntry) {
    if (!props.messages.includes(message)) {
      awaitingEntry.delete(message)
      if (pillClaim.value === toRaw(message)) stallPill.release()
    } else if (sequence.visible(message)) {
      awaitingEntry.delete(message)
      // The row opening from the dots is in their place already; the rest of a batch
      // still lands together after it.
      const takesOver =
        stallPill.phase.value === 'live' && pillClaim.value === toRaw(message) && opensOwnRow()
      // Before this patch renders: the dots must not trail the row that replaced them.
      if (takesOver) stallPill.release()
      const batched = !takesOver && sequence.batched(message)
      const fromDraft = draftHandoff.isHandoff(message)
      markNew(message, takesOver ? 'pill' : fromDraft ? 'draft' : batched ? 'batch' : 'live')
      entered.push(message)
      if (!takesOver && !fromDraft) staggered.add(toRaw(message))
    }
  }
  if (!entered.length) return
  nextTick(() => {
    if (staggered.size > 1) staggerEntrance(staggered)
    // 新气泡同样遵守跟随和手势门控，后续布局变化由 ResizeObserver 跟进。
    pin({ requireGenerating: false })
  })
}
watch(
  () => [...awaitingEntry].map(sequence.visible).join(),
  () => promoteEntered(),
  { flush: 'pre' }
)

// A batch lays its rows out at once in their final state: the rows do not grow in,
// the view follows the whole batch at once. Rows entering together, a batch's or
// live ones, play their bubbles' entrances staggered over the visible rows.
const entersWithBatch = (msg: Message) =>
  displaySources(msg).members.some((member) => newMessages.value.get(toRaw(member)) === 'batch')
const staggerEntrance = (entering: ReadonlySet<Message>) => {
  const scroller = scrollAreaRef.value
  if (!scroller || showSharePreview.value) return
  const byId = new Map(displayMessages.value.map((message) => [message.id, message]))
  const rows = [
    ...(contentRef.value?.querySelectorAll<HTMLElement>(
      '.chat-share-message-row[data-message-id]'
    ) ?? []),
  ].filter((el) => {
    const message = byId.get(el.dataset.messageId ?? '')
    return (
      !!message && displaySources(message).members.some((member) => entering.has(toRaw(member)))
    )
  })
  // Pinned, the view is about to follow to the bottom: the entering rows are there.
  const top = atBottom.value ? scroller.scrollHeight - scroller.clientHeight : scroller.scrollTop
  staggerBatchEntrance(rows, scroller, { top, bottom: top + scroller.clientHeight })
}

// 上一次已知的消息条数。注意：sendMessage 用 .push() 追加（数组引用不变），
// 所以必须监听 length，监听引用会漏掉发言/收消息这类同数组追加。
let previousLength = 0
let wasHydratingHistory = !!props.historyLoading

watch(
  // 复合信号：显示的内容（切换）+ 条数（push 追加）。两者任一变化都触发。
  () => [scope.value, props.messages.length, props.historyLoading] as const,
  ([currentScope]) => {
    const newLen = props.messages.length
    const oldLen = previousLength
    previousLength = newLen

    // History can arrive after the conversation id (network or deferred entry).
    // Treat that first batch as hydration, never as freshly sent messages.
    const hydratingHistory = wasHydratingHistory || !!props.historyLoading
    wasHydratingHistory = !!props.historyLoading
    if (isInitialLoad.value || hydratingHistory) {
      newMessages.value.clear()
      awaitingEntry.clear()
      liveSources.clear()
      stallPill.release()
      const entering = isInitialLoad.value || oldLen === 0 || previousScope.value !== currentScope
      previousScope.value = currentScope
      if (entering) {
        cancelSmooth()
        nextTick(() => forceToBottom())
      }
      return
    }

    // 检测是否切换了显示的内容
    const isSwitchingConversation = currentScope !== previousScope.value
    previousScope.value = currentScope

    // 如果是切换对话，不触发动画
    if (isSwitchingConversation) {
      cancelSmooth()
      newMessages.value.clear()
      awaitingEntry.clear()
      liveSources.clear()
      stallPill.release()
      nextTick(() => forceToBottom()) // 落底并跟随到内容布局稳定
      return
    }

    // Animate every appended source, including messages delivered in one batch.
    if (newLen > oldLen) {
      for (const message of props.messages.slice(oldLen)) {
        awaitingEntry.add(message)
        liveSources.add(toRaw(message))
        // The first reply arriving while the dots show opens from them when it starts
        // a row of its own.
        if (
          stallPill.visible.value &&
          !pillClaim.value &&
          message.role === 'assistant' &&
          !message.hidden
        )
          pillClaim.value = toRaw(message)
        draftHandoff.claim(message)
      }
      promoteEntered()
    }
  },
  { flush: 'pre' }
)

// 流式 content 增长时重新黏底。pin() 内部已做门控 + RAF 合并，
// 每 tick 调用很廉价，且永远不会与上滑的用户对抗。
watch(
  () => {
    const lastMsg = props.messages[props.messages.length - 1]
    return lastMsg?.status === 'streaming' ? lastMsg.content : null
  },
  (newContent) => {
    if (newContent !== null) pin()
  }
)

// 判断消息是否为新消息（合并气泡的任一来源刚进场即算）
const isNewMessage = (msg: Message) =>
  displaySources(msg).members.some((member) => newMessages.value.has(toRaw(member)))

onMounted(() => {
  previousLength = props.messages.length // 基线：避免首次 append 误判全部为新消息
  // 先同步落底再 start()：start 立即测量，若此时仍在顶部，首帧会渲染出"回到底部"按钮再淡出。
  forceToBottom() // 落底并跟随到内容布局稳定
  start() // 内部挂载 scroll 监听
  heldOffset.start()
  // 监听内容尺寸变化（mermaid/图片延迟渲染、非流式时块展开）以重新黏底。
  observeContent(contentRef.value)
  measureContentOffset()
  // 初次加载完成后标记为非初始状态
  nextTick(() => {
    isInitialLoad.value = false
  })
})

// The line that says where the draft goes. A send hands its place to the bubble.
const draftRouteRef = ref<InstanceType<typeof DraftRouteHint> | null>(null)
const handleSend = (payload: { text: string; attachments?: ImageAttachment[] }) => {
  draftHandoff.sent(draftRouteRef.value?.handOff())
  emit('send', payload)
}
const handleRetry = (messageId: string) => emit('regenerate', { messageId })
const handleContinue = (options: ContinueOptions = {}) => emit('continue', options)

const editingMessageId = ref<string | null>(null)
// The row being edited opens the composer in its place, holding the message; it is
// kept here, by row, for what is dropped on the card.
const editingInputs = new Map<string, ChatInputExpose>()
const holdEditingInput = (messageId: string, composer: ChatInputExpose | null) => {
  if (composer) editingInputs.set(messageId, composer)
  else editingInputs.delete(messageId)
}

const startEdit = (messageId: string) => {
  if (props.messages.some((m) => m.id === messageId && m.role === 'user'))
    editingMessageId.value = messageId
}

const cancelEdit = () => {
  editingMessageId.value = null
}

watch(scope, cancelEdit)

const confirmEdit = (payload: { text: string; attachments?: ImageAttachment[] }) => {
  const messageId = editingMessageId.value
  if (!messageId || props.sendDisabled) return
  emit('edit-message', { messageId, ...payload, text: payload.text.trim() })
  cancelEdit()
}

// A notice delivered inside a run does not split its assistant reply.
const turnNeighbor = (messages: Message[], idx: number, direction: -1 | 1) => {
  let next = idx + direction
  while (messages[next]?.hidden && messages[next]?.continuesRun) next += direction
  return next
}
// Tools continue the assistant's preceding explanation; the conclusion gets 8px. A round
// that thinks first opens on its thought, not its tools: that gets 8px too.
const followedByTool = (messages: Message[], idx: number) => {
  const next = messages[turnNeighbor(messages, idx, 1)]
  return (
    messages[idx]?.role === 'assistant' &&
    next?.role === 'assistant' &&
    !!next.tool_calls?.length &&
    !next.reasoning_content?.trim() &&
    !next.compactedAbove
  )
}
const isAssistantRunEnd = (idx: number) =>
  displayMessages.value[idx]?.role === 'assistant' &&
  displayMessages.value[turnNeighbor(displayMessages.value, idx, 1)]?.role !== 'assistant'

// Every row reads its turn's switcher; one pass over the messages finds them all.
const branchesByTurn = computed(() => turnBranches(props.messages))
const branchForMessage = (msg: Message, idx: number) => {
  if (msg.role === 'user') return msg.branch
  if (msg.role !== 'assistant' || !isAssistantRunEnd(idx)) return undefined
  return branchesByTurn.value.get(msg.id)
}

// Generation does not block edit/retry of finished turns (reserved behavior: a retry
// there runs as another branch); the turn still being written has nothing to retry yet.
// A parent that cannot send blocks both.
const canRetryMessage = (msg: Message, idx: number) =>
  !props.sendDisabled &&
  msg.role === 'assistant' &&
  isAssistantRunEnd(idx) &&
  !(
    isGenerating.value &&
    turnNeighbor(displayMessages.value, idx, 1) === displayMessages.value.length
  )

const canEditMessage = (msg: Message) => !props.sendDisabled && msg.role === 'user' && !msg.hidden

interface ChatInputExpose {
  setText: (text: string, attachments?: ImageAttachment[]) => void
  openImagePicker: () => void
  addImageFiles: (files: File[]) => Promise<void>
  focus: () => void
}

const chatInputRef = ref<ChatInputExpose | null>(null)
const dockRef = ref<HTMLElement | null>(null)
const scrollViewportRef = ref<HTMLElement | null>(null)
useFloatingDock(
  dockRef,
  scrollViewportRef,
  () => dockRef.value?.querySelector<HTMLElement>('[data-keyboard-composer]'),
  // The reserved space changed under a pinned conversation; keep its last line clear.
  () => pin({ requireGenerating: false })
)
defineExpose({
  setComposerText: (text: string, attachments?: ImageAttachment[]) =>
    chatInputRef.value?.setText(text, attachments),
  /** Opens the share preview with every message chosen; while it is open, nothing. */
  startShare: () => {
    if (!showSharePreview.value) toggleSharePreview()
  },
  /** There is a message to share. */
  canShare: () => hasShareMessages.value,
})
const isDragOverCard = ref(false)

const triggerImageUpload = () => {
  chatInputRef.value?.openImagePicker()
}

const handleCardDragOver = (event: DragEvent) => {
  if (!event.dataTransfer?.types.includes('Files')) return
  event.preventDefault()
  isDragOverCard.value = true
}

const handleCardDragLeave = (event: DragEvent) => {
  if (!event.currentTarget) return
  const currentTarget = event.currentTarget as HTMLElement
  const relatedTarget = event.relatedTarget as Node | null
  if (!relatedTarget || !currentTarget.contains(relatedTarget)) isDragOverCard.value = false
}

const handleCardDrop = async (event: DragEvent) => {
  if (!event.dataTransfer?.types.includes('Files')) return
  event.preventDefault()
  isDragOverCard.value = false

  const files = Array.from(event.dataTransfer?.files || [])
  if (files.length === 0) return
  const target = editingMessageId.value
    ? editingInputs.get(editingMessageId.value)
    : chatInputRef.value
  await target?.addImageFiles(files)
}

// Streaming replaces a temporary message ID when TEXT_MESSAGE_START arrives.
// Keep the mounted bubble (and its reasoning disclosure) attached to the source
// object. Grouped display messages inherit the first source message's key.
// A new row opens at its full height at once and pushes what came before it up: one
// relayout, a re-pin, and the content above carried from where it was painted on the
// layout spring (followLayout), on the compositor. Growing the row frame by frame
// would relayout, re-measure and re-pin the conversation on every frame instead.
const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)')
const opensRow = (el: Element) =>
  !reducedMotion.matches && (el as HTMLElement).dataset.flowEnter !== 'false'
// Before the row is inserted, while the list is still where it was read from.
const beforeOpenRow = (el: Element) => {
  if (opensRow(el)) holdBottomAcrossPatch()
}
const openRow = (el: Element) => {
  if (opensRow(el)) carryOpened(() => draftRouteRef.value?.settle())
}
// Re-pins over what just opened at the bottom, carrying the content above from where it
// was painted. `settle` closes what the opening replaces in the same layout.
const carryOpened = (settle?: () => void) => {
  const content = contentRef.value
  const restore = takeBottomHold()
  if (!restore || !content) return
  // Measured without the motion still running from a row just before (it extends the
  // scroll range); followLayout paints it back in this same task.
  const painted = holdFollow(content)
  const before = content.getBoundingClientRect().top
  settle?.()
  // The row's frame is a heavy one: the content follows on the compositor, not here.
  restore(false)
  followLayout(content, content.getBoundingClientRect().top - before, painted, {
    afterPaint: true,
    spring: layoutSpring,
  })
}
// The draft's line opens like a row: the conversation above moves up for it on the
// layout spring, its dots appearing in their place.
const beforeDraftOpens = () => {
  if (!reducedMotion.matches) holdBottomAcrossPatch()
}
// A delivered queued turn moves up from its placeholder instead of entering fresh.
const queuedInputs = computed(() =>
  shownEntry.value ? chatStore.shownQueuedInputs(shownEntry.value) : []
)
const queuedHandoff = useQueuedHandoff(contentRef, queuedInputs)
// The handoff measures the bubble before the re-pin moves the content under it.
const enterMessage = (el: Element) => {
  queuedHandoff.play(el as HTMLElement)
  openRow(el)
}
const enterCompactionDivider = (el: Element) => {
  openRow(el)
  revealCompactionDivider(el)
}
// Only the first source opens from stall dots; merged sources join the existing row.
const opensFromPill = (msg: Message) =>
  newMessages.value.get(toRaw(displaySources(msg).members[0]!)) === 'pill'
// Replies open from stall dots; sent turns open from draft dots.
const opensFromDots = (msg: Message) => {
  const kind = newMessages.value.get(toRaw(displaySources(msg).members[0]!))
  return kind === 'pill' || kind === 'draft'
}
// A handed-off bubble moves instead of popping; its row still opens like any other.
const popsIn = (msg: Message) =>
  isNewMessage(msg) && !queuedHandoff.isHandoff(msg) && !opensFromDots(msg)

const superseded = computed(() => supersededInterrupted(props.messages))
const conversationUsage = computed(() => summarizeUsage(props.messages, props.contextWindow))
const groupedRows = computed(() =>
  conversationDisplayMessages(props.messages, mergeToolCalls.value, superseded.value, keyOf)
)
const displayMessages = computed(() =>
  groupedRows.value.filter((message) => displaySources(message).members.some(sequence.visible))
)
const displayLabels = computed(() =>
  conversationLabels(displayMessages.value, superseded.value, keyOf)
)
const shareLabels = computed(() =>
  conversationLabels(selectedShareMessages.value, superseded.value, keyOf)
)
const supersededRunHeads = computed(() => {
  let head: string | undefined
  return displayMessages.value.map((message) => {
    const folded = displaySources(message).members.every((m) => superseded.value.has(m))
    head = folded ? (head ?? message.id) : undefined
    return head
  })
})
const expandedSuperseded = ref(new Set<string>())
const toggleSuperseded = (head: string) => {
  const next = new Set(expandedSuperseded.value)
  if (!next.delete(head)) next.add(head)
  expandedSuperseded.value = next
}
const supersededFolded = (idx: number) => {
  const head = supersededRunHeads.value[idx]
  return !!head && !expandedSuperseded.value.has(head)
}

// Virtual rows stay in normal flow between spacers, preserving entry and bottom-paint offsets.
const rowKey = (msg: Message) => String(messageRenderKeys.value.get(msg.id))
const isLiveRow = (msg: Message) =>
  displaySources(msg).members.some((member) => liveSources.has(toRaw(member)))
const holdsAskUser = (msg: Message) =>
  displaySources(msg).members.some((member) =>
    member.tool_calls?.some((tc) => tc.meta?.askUser?.status === 'pending')
  )
const mountedRowKeys = computed(() =>
  virtualizer.value.getVirtualItems().map((item) => String(item.key))
)
const liveRowKeys = computed(() => displayMessages.value.filter(isLiveRow).map(rowKey))
// The setting re-derives a settled row's reasoning fold over the reader's choice. A
// mounted row does that itself (MessageBubble); this reaches the unmounted ones,
// all settled: a row still thinking stays mounted.
watch(secondaryLongContentAutoCollapse, () =>
  resetRetained(retainedState, 'reasoning:reader', null, new Set(mountedRowKeys.value))
)
const {
  count: newBubbleCount,
  completed: unseenCompletion,
  update: updateRenderedActivity,
  pending: bubblesPending,
  stillRendering,
} = useRenderedActivity({
  conversationId: toRef(props, 'conversationId'),
  sessionId,
  activity,
  arrivedBottom,
  generating: isGenerating,
  hydrating: computed(() => !!props.historyLoading || isInitialLoad.value),
  renderKeys: computed(() => displayMessages.value.map(rowKey)),
  mountedKeys: mountedRowKeys,
  liveKeys: liveRowKeys,
  displayPreference: mergeToolCalls,
})
// Mounted wherever the reader is, only while it matters: the latest row, rows still
// entering (their entrance and a queued hand-off run on the mounted element), rows
// still typing out, and open questions, whose unmount would report the reader away.
// Once settled they unmount like history, so a long session stays bounded.
const pinnedRowIndexes = computed(() =>
  displayMessages.value.flatMap((msg, index) =>
    index === displayMessages.value.length - 1 ||
    isNewMessage(msg) ||
    holdsAskUser(msg) ||
    msg.id === editingMessageId.value ||
    stillRendering(rowKey(msg))
      ? [index]
      : []
  )
)
const withPinnedRows = (indexes: number[], count: number) =>
  [...new Set([...indexes, ...pinnedRowIndexes.value])]
    .filter((index) => index < count)
    .sort((a, b) => a - b)
// Measured heights by message id. A history reload hands over new message objects,
// so new render keys, and the virtualizer forgets their sizes; estimating from the
// height that id last measured keeps the list from changing length under the reader.
const measuredHeights = new Map<string, number>()
type ChatVirtualizer = Virtualizer<HTMLDivElement, Element>
const viewportHeight = (instance: ChatVirtualizer) =>
  (instance.scrollRect ?? instance.options.initialRect).height
// The reader's position, read from the scroller: the virtualizer hears it only from
// scroll events, and does not know a hand-over the current patch is completing. A
// range computed from either stale offset mounts the wrong rows. Until the scroller
// lays out, the virtualizer's opening offset (the far end) stands in.
const viewportTop = (instance: ChatVirtualizer) => {
  const scroller = scrollAreaRef.value
  if (scroller?.clientHeight) return heldOffset.viewTop(scroller)
  return Math.min(
    instance.scrollOffset ?? 0,
    Math.max(0, instance.getTotalSize() + instance.options.scrollMargin - viewportHeight(instance))
  )
}
// Rows this far beyond the viewport stay mounted, so scrolling meets measured rows.
// Not in the first frame: nobody scrolls before it shows, and the rows it would add
// are placed by estimated heights, most of them unmounted again once measured.
const overscanViewports = ref(0)
onMounted(() => requestAnimationFrame(() => setTimeout(() => (overscanViewports.value = 1.5))))
// Where the rows begin inside the scroller. The virtualizer judges "above the
// viewport" from it, so it follows what sits before the rows: the empty-history
// placeholder, and the padding of share mode and of the header clearance.
const contentOffset = ref(0)
const measureContentOffset = () => {
  const scroller = scrollAreaRef.value
  const content = contentRef.value
  if (!scroller || !content) return
  contentOffset.value =
    content.getBoundingClientRect().top - scroller.getBoundingClientRect().top + scroller.scrollTop
}
// Keep what the reader sees in place when a row above it changes size. A row's
// first measurement replaces an estimate nobody saw: hold it whenever the row starts
// above the viewport, so a row mounting at the top while scrolling up grows upward.
// A measured row that changes later (a block opening) behaves like native anchoring:
// only one wholly above the viewport is held. A reader pinned to the bottom is kept
// there by useStickToBottom instead, and the last row grows below the reader.
const holdAboveReader = (index: number, size: number, instance: ChatVirtualizer) => {
  const item = instance.measurementsCache[index]
  const scroller = scrollAreaRef.value
  if (!item || !scroller || atBottom.value || index === instance.options.count - 1) return
  const first = !instance.itemSizeCache.has(item.key)
  const delta = size - (instance.itemSizeCache.get(item.key) ?? item.size)
  const top = heldOffset.viewTop(scroller)
  if (delta && (first ? item.start < top : item.end <= top)) heldOffset.hold(delta)
}
// The rows' box never shrinks within a patch (virtualHeight), but once the measured
// heights come in below their estimates the list really is shorter, and the next
// patch shrinks it. A row measured during that patch reads layout early: the browser
// clamps a pinned reader up from the bottom before any observer can re-pin, and the
// clamp's scroll event reads as the reader leaving. Hold the pin across the patch,
// once per flush (useStickToBottom's anchor for synchronous layout, as a tool uses).
let bottomAnchorRestore: ReturnType<typeof captureBottomAnchor> | undefined
const holdBottomAcrossPatch = () => {
  if (bottomAnchorRestore || !atBottom.value) return
  bottomAnchorRestore = captureBottomAnchor()
  void nextTick(() => takeBottomHold()?.())
}
/** This patch's held pin, taken once: by an opening row in its own task, else after. */
const takeBottomHold = () => {
  const restore = bottomAnchorRestore
  bottomAnchorRestore = undefined
  return restore
}
// The one place a row is measured: by its ResizeObserver, and once at mount below.
const measureRowSize = (el: Element, _entry: unknown, instance: ChatVirtualizer) => {
  const size = (el as HTMLElement).offsetHeight
  const index = Number((el as HTMLElement).dataset.index)
  const msg = displayMessages.value[index]
  if (msg) measuredHeights.set(msg.id, size)
  holdAboveReader(index, size, instance)
  return size
}
// Read by rangeExtractor, which the virtualizer also calls while it is being built.
let virtualizerInstance: ChatVirtualizer | undefined
// The virtualizer reads it once, before it measures the scroller. Read here, not in the
// options: they recompute during patches, where reading it forces a layout.
const initialRect = { width: 0, height: typeof window === 'undefined' ? 0 : window.innerHeight }
const virtualizer = useVirtualizer(
  computed(() => {
    // Read here: a new range extractor is what makes the virtualizer recompute.
    const overscan = overscanViewports.value
    return {
      count: displayMessages.value.length,
      getScrollElement: () => scrollAreaRef.value,
      estimateSize: (index: number) => {
        const msg = displayMessages.value[index]
        return (msg && measuredHeights.get(msg.id)) ?? 160
      },
      measureElement: measureRowSize,
      overscan: 0,
      // Rows start where the content does, less what the top spacer holds back.
      scrollMargin: contentOffset.value - heldOffset.held.value,
      // The first render, before the scroller is measured, opens on the latest rows;
      // forceToBottom then settles on the real bottom.
      initialOffset: 1e9,
      initialRect,
      getItemKey: (index: number) => {
        const msg = displayMessages.value[index]
        return msg ? rowKey(msg) : index
      },
      rangeExtractor: (range: Range) => {
        // Called while the virtualizer is being built, before `virtualizer` exists.
        const instance = virtualizerInstance
        if (!instance) return withPinnedRows(defaultRangeExtractor(range), range.count)
        const viewport = viewportHeight(instance)
        const top = viewportTop(instance) - viewport * overscan
        const bottom = viewportTop(instance) + viewport * (1 + overscan)
        // The range is computed from the measurements just passed in; read them as is.
        // Its bounds come from the virtualizer's own offset: start there, settle on ours.
        const items = instance.measurementsCache
        const last = range.count - 1
        let start = Math.min(range.startIndex, last)
        while (start > 0 && (items[start - 1]?.end ?? 0) > top) start--
        while (start < last && (items[start]?.end ?? Infinity) <= top) start++
        let end = Math.max(range.endIndex, start)
        while (end < last && (items[end + 1]?.start ?? Infinity) < bottom) end++
        while (end > start && (items[end]?.start ?? 0) >= bottom) end--
        return withPinnedRows(
          defaultRangeExtractor({ ...range, startIndex: start, endIndex: end }),
          range.count
        )
      },
    }
  })
)
virtualizerInstance = virtualizer.value
// The size changes it would compensate with scrollTop are held above instead.
virtualizer.value.shouldAdjustScrollPositionOnItemSizeChange = () => false
type VirtualRow =
  | { kind: 'row'; msg: Message; idx: number; key: string }
  | { kind: 'gap'; key: string; height: number }
// Spacers stand in for unmounted rows above, between pinned rows, and below. The
// rows start where the content does: the top spacer comes out short by what is held.
const virtualRows = computed<VirtualRow[]>(() => {
  const items = virtualizer.value.getVirtualItems()
  const rows: VirtualRow[] = []
  let end = contentOffset.value
  for (const item of items) {
    const msg = displayMessages.value[item.index]
    if (!msg) continue
    if (item.start > end)
      rows.push({ kind: 'gap', key: `gap:${item.key}`, height: item.start - end })
    rows.push({ kind: 'row', msg, idx: item.index, key: String(item.key) })
    end = item.end
  }
  const total = virtualizer.value.getTotalSize() + virtualizer.value.options.scrollMargin
  if (total > end) rows.push({ kind: 'gap', key: 'gap:end', height: total - end })
  return rows
})
// The top spacer stands for the unmounted rows above the first mounted one and cannot
// hold back more than they measure. Checked before each render: as history's start
// mounts, the excess moves into scrollTop in that same patch.
watchEffect(() => {
  const first = virtualizer.value.getVirtualItems()[0]
  heldOffset.clamp(first ? first.start - virtualizer.value.options.scrollMargin : 0)
})
// Measuring a mounted row reads layout while the patch that mounted it is still
// running, its spacers still sized from estimates. The rows' box never shrinks below
// the list's height then, so that read cannot find the scroller momentarily shorter
// and clamp the reader's position. (A list that really got shorter: see above.)
const virtualHeight = computed(() => virtualizer.value.getTotalSize() - heldOffset.held.value)
// While scrolling, the virtualizer leaves a freshly mounted row to its ResizeObserver,
// a frame later: that frame paints the rows below shifted by the row's estimate
// error. Measure each row's first appearance now, so its correction lands in this frame.
const measureRow = (el: unknown) => {
  if (!(el instanceof HTMLElement)) return
  holdBottomAcrossPatch()
  const instance = virtualizer.value
  instance.measureElement(el)
  const index = Number(el.dataset.index)
  const key = instance.measurementsCache[index]?.key
  if (key !== undefined && !instance.itemSizeCache.has(key))
    instance.resizeItem(index, measureRowSize(el, undefined, instance))
}
// Lets a caller holding only a message id (the replay frame) bring its row into view.
const unregisterRevealer = registerMessageRevealer((match) => {
  const index = displayMessages.value.findIndex((msg) =>
    displaySources(msg).members.some((member) => match(member.id))
  )
  if (index < 0) return false
  virtualizer.value.scrollToIndex(index, { align: 'center' })
  return true
})
onUnmounted(unregisterRevealer)

// A revealed tool step stays open until it completes (its successor arrives);
// a gated call folds itself once its gate is decided (ToolCallBubble).
const autoExpandedToolIds = computed(() =>
  autoExpandStreamingTools.value ? sequence.openToolIds.value : undefined
)

// Header expand panel
const showSharePreview = ref(false)
// The rows' offset in the scroller moves with these; re-measure after they render.
watch(
  () => [props.messages.length === 0, showSharePreview.value, headerClear.value],
  () => nextTick(measureContentOffset),
  { flush: 'post' }
)
// The host may already hold the conversation's tasks (its session panel lists them).
const backgroundTasks =
  inject(backgroundTasksKey, undefined) ?? useBackgroundTasks(toRef(props, 'conversationId'))
// A running background task takes the notice over the run's terminal status.
const backgroundNotice = computed(
  () => !isGenerating.value && !!shownEntry.value && backgroundTasks.running.value
)
const runNotice = computed(() =>
  backgroundNotice.value ? '后台任务仍在运行' : terminalNotice.value
)
// The timing row's symbol reports the run, but not as ended while its work goes on.
const symbolRunStatus = computed(() => (backgroundNotice.value ? undefined : lastRunStatus.value))
provideAskUserQuestion(toRef(props, 'conversationId'))
// An open confirmation or question holds the run; reading history must not hide that.
const awaitingUser = computed(() =>
  props.messages.some((m) => m.tool_calls?.some((tc) => tc.meta?.askUser?.status === 'pending'))
)
// Waiting dots after the reply once the connected stream shows nothing new.
const messageListRef = ref<{ $el: Element } | null>(null)
// Gone at once: a stop, an error, a dropped stream, or nothing live to show them on.
const stallSnap = computed(
  () =>
    sequenceSnap.value ||
    reconnecting.value ||
    replayHeld.value ||
    !!props.historyLoading ||
    showSharePreview.value
)
// Never shown while the reader is asked something or the dock says why it waits
// (retry, compaction). Arriving while they show, that is the run's next output:
// they leave like for any other.
const stallBlocked = computed(() => {
  const hint = retryHintMessage.value
  return (
    (!!hint && !keepsWaitingDots(hint)) ||
    runTiming.value?.phase === 'compacting' ||
    awaitingUser.value
  )
})
const stallArmed = computed(
  () => props.isStreaming === true && !stallSnap.value && !stallBlocked.value
)
const {
  stalled,
  changes: outputChanges,
  reset: resetStall,
} = useStallIndicator({
  root: computed(() => messageListRef.value?.$el ?? null),
  armed: stallArmed,
})
// A text reply whose stream is still open will type more: its own cursor says so.
// Only a stream known to be open counts; an unknown end (a reconnect that missed
// TEXT_MESSAGE_END) still gets the dots.
const rowHasTools = (msg: Message) =>
  !!msg.tool_calls?.length || displaySources(msg).members.some((m) => m.tool_calls?.length)
const typingUnfinished = (msg: Message | undefined) => {
  if (!msg || rowHasTools(msg)) return false
  const body = displaySources(msg).content
  return (
    body.status === 'streaming' &&
    (body.reasoningStatus === 'thinking' ||
      (!!body.content?.trim() && body.contentStreamEnded === false))
  )
}
// The reply's round ended (TEXT_MESSAGE_END comes once the whole round is out, its
// tool calls included) and it called no tool: the model is done, what remains is
// the run closing. A row it ends is not waiting for anything more.
const finalAnswer = (msg: Message | undefined) => {
  if (!msg) return false
  const body = displaySources(msg).content
  const round = body.sourceMessageId
  if (body.contentStreamEnded !== true || !round || !body.content?.trim()) return false
  return !props.messages.some((m) => m.sourceMessageId === round && m.tool_calls?.length)
}
// A reply still waiting for its first token shows its own dots.
const placeholder = (msg: Message) =>
  msg.status === 'streaming' && !rowHasTools(msg) && !msg.content?.trim() && !msg.images?.length
const stallEligible = computed(() => {
  const last = displayMessages.value.at(-1)
  return (
    !!last &&
    last.role === 'assistant' &&
    !last.hidden &&
    !placeholder(last) &&
    !typingUnfinished(last) &&
    !finalAnswer(last)
  )
})
watch(
  () => stallArmed.value && stalled.value && stallEligible.value,
  (stall) => stall && stallPill.show()
)
// Once up, the dots stay on the row they trail until they leave.
const stallsAt = (idx: number) =>
  stallPill.visible.value &&
  idx === displayMessages.value.length - 1 &&
  displayMessages.value[idx]?.role === 'assistant'
// The screen changing under the dots is output they were waiting for: they fold into
// the bubble above as it plays.
watch(outputChanges, () => stallPill.depart())
// The run ending, or the dock saying why it waits: the dots go once shown long enough.
watch(
  () => props.isStreaming === true && !stallBlocked.value,
  (going) => !going && stallPill.depart()
)
// A stop, an error, a dropped stream; or a turn of the reader's own landing below
// them (it shows at once, and the dots only trail the last row).
watch(
  () =>
    stallSnap.value ||
    (stallPill.visible.value && displayMessages.value.at(-1)?.role !== 'assistant'),
  (gone) => gone && stallPill.release(),
  { flush: 'sync' }
)
// Typing that just finished starts the wait over: the dots follow a full stall delay
// after the cursor leaves, not at once.
watch(
  () => typingUnfinished(displayMessages.value.at(-1)),
  (unfinished, was) => {
    if (was && !unfinished) resetStall()
  }
)
// The dots change their row's height. Measure it in that frame: its ResizeObserver
// reports a frame later, which paints the rows below off by the dots' height once.
const pillRow = computed(() => {
  const last = displayMessages.value.length - 1
  return stallsAt(last) ? last : -1
})
watch(
  pillRow,
  (index, previous) => {
    for (const idx of [previous, index]) {
      const el = contentRef.value?.querySelector<HTMLElement>(
        `.chat-share-message-row[data-index="${idx}"]`
      )
      if (!el) continue
      holdBottomAcrossPatch()
      virtualizer.value.resizeItem(idx, measureRowSize(el, undefined, virtualizer.value))
    }
  },
  { flush: 'post' }
)
useConversationReadReceipt({
  conversationId: toRef(props, 'conversationId'),
  sessionId,
  activity,
  arrivedBottom,
  generating: isGenerating,
  enabled: computed(
    () => props.readingActive !== false && !props.interactionBlocked && !showSharePreview.value
  ),
  hydrating: computed(() => !!props.historyLoading || isInitialLoad.value),
  messages: toRef(props, 'messages'),
  bubblesPending,
  renderPending: sequence.pending,
})
type ShareExportState = 'idle' | 'rendering' | 'copied' | 'downloaded' | 'error'
type ShareSaveState = ShareExportState | 'shared'
type ShareExportTheme = 'light' | 'dark'
const shareSelectedIds = ref<Set<string>>(new Set())
const shareExportAreaRef = ref<HTMLElement | null>(null)
const shareExportState = ref<ShareSaveState>('idle')
const shareErrorMessage = ref('')
const isShareExporting = ref(false)
const shareExportTheme = ref<ShareExportTheme>('light')
const shareExportThemeClass = computed(() => `chat-share-theme-${shareExportTheme.value}`)
// The retries on the way (retrying, recovered, a switch) are left out unless asked
// for; how a reply stopped is its outcome and always shows.
const shareShowRetries = ref(false)
const hasShareRetries = computed(() =>
  displayMessages.value.some((m) => m.trouble && m.trouble.state !== 'stopped')
)

const selectedShareMessages = computed(() =>
  displayMessages.value.filter((message) => shareSelectedIds.value.has(message.id))
)
const shareCropDummyMessage = computed<Message>(() => ({
  id: `share-crop-dummy-${props.conversationId ?? 'chat'}`,
  conversationId: props.conversationId ?? 'share-export',
  role: 'user',
  content: 'Share calibration message',
  timestamp: selectedShareMessages.value[0]?.timestamp ?? Date.now(),
  status: 'sent',
}))
const hasShareMessages = computed(() => displayMessages.value.length > 0)
const selectedShareCount = computed(() => selectedShareMessages.value.length)
const allShareSelected = computed(
  () => hasShareMessages.value && selectedShareCount.value === displayMessages.value.length
)
const canExportShareImage = computed(
  () => selectedShareCount.value > 0 && shareExportState.value !== 'rendering'
)
const shareStatusText = computed(() => {
  if (shareExportState.value === 'rendering') return '正在生成 JPG...'
  if (shareExportState.value === 'copied') return 'JPG 已复制到剪贴板'
  if (shareExportState.value === 'downloaded') return 'JPG 已开始下载'
  if (shareExportState.value === 'shared') return '已打开系统保存面板'
  if (shareExportState.value === 'error') return shareErrorMessage.value
  if (!hasShareMessages.value) return '没有可分享的消息'

  const summary = `已选择 ${selectedShareCount.value} / ${displayMessages.value.length} 条`
  return props.isStreaming ? `${summary} · 当前会使用已经显示的内容` : summary
})

const resetShareStatus = () => {
  shareExportState.value = 'idle'
  shareErrorMessage.value = ''
}

const setShareExportTheme = (theme: ShareExportTheme) => {
  shareExportTheme.value = theme
  resetShareStatus()
}

const setAllShareMessagesSelected = (selected: boolean) => {
  shareSelectedIds.value = selected
    ? new Set(displayMessages.value.map((message) => message.id))
    : new Set()
  resetShareStatus()
}

const toggleShareRetries = () => {
  shareShowRetries.value = !shareShowRetries.value
  resetShareStatus()
}

const toggleShareMessage = (messageId: string) => {
  const next = new Set(shareSelectedIds.value)
  if (!next.delete(messageId)) next.add(messageId)
  shareSelectedIds.value = next
  resetShareStatus()
}

const mapShareExportError = (error: ConversationImageExportError): string => {
  switch (error) {
    case 'empty-selection':
      return '请至少选择一条消息'
    case 'clipboard-unsupported':
      return '当前浏览器不支持复制 JPG 图片，请使用下载'
    case 'clipboard-write-failed':
      return '复制失败，请使用下载'
    case 'render-failed':
    default:
      return '生成 JPG 失败，请稍后重试'
  }
}

const createShareImageBlob = async (): Promise<Blob | null> => {
  shareExportState.value = 'rendering'
  shareErrorMessage.value = ''
  isShareExporting.value = true
  await nextTick()

  // The card paints itself with --background; the surrounding mat (and the crop's top
  // filler strip) is painted by this single backgroundColor, so it uses the greyer
  // --muted family to read as the faint backdrop the card floats on.
  const exportRoot = shareExportAreaRef.value
  const exportStyle = exportRoot
    ? getComputedStyle(exportRoot)
    : getComputedStyle(document.documentElement)
  const mat = exportStyle.getPropertyValue('--muted')
  const result = await renderConversationImage(shareExportAreaRef.value, {
    backgroundColor: mat.trim() ? `hsl(${mat})` : '#ffffff',
    pixelRatio: 4,
    quality: 0.95,
  })
  isShareExporting.value = false

  if (!result.ok || !result.blob) {
    shareExportState.value = 'error'
    shareErrorMessage.value = mapShareExportError(result.ok ? 'render-failed' : result.error)
    return null
  }

  return result.blob
}

const handleShareDownload = async () => {
  if (!canExportShareImage.value) return
  const blob = await createShareImageBlob()
  if (!blob) return

  const result = await downloadConversationImage(blob, createConversationImageFilename())
  if (!result.ok) {
    shareExportState.value = 'error'
    shareErrorMessage.value = downloadErrorMessage(result.error)
    return
  }

  shareExportState.value = result.method === 'file-share' ? 'shared' : 'downloaded'
}

const handleShareCopy = async () => {
  if (!canExportShareImage.value) return
  const blob = await createShareImageBlob()
  if (!blob) return

  const result = await copyConversationImage(blob)
  if (!result.ok) {
    shareExportState.value = 'error'
    shareErrorMessage.value = mapShareExportError(result.error)
    return
  }

  shareExportState.value = 'copied'
}

const toggleSharePreview = () => {
  if (showSharePreview.value) {
    showSharePreview.value = false
    resetShareStatus()
    return
  }
  if (!hasShareMessages.value) return
  openSharePreview(displayMessages.value.map((message) => message.id))
}

// From a message's menu: the preview opens with that message alone chosen.
const openSharePreview = (messageIds: string[]) => {
  shareExportTheme.value = isDark.value ? 'dark' : 'light'
  shareShowRetries.value = false
  shareSelectedIds.value = new Set(messageIds)
  resetShareStatus()
  showSharePreview.value = true
}

watch(
  () => displayMessages.value.map((message) => message.id),
  (messageIds, previousMessageIds) => {
    if (!showSharePreview.value) return

    const availableIds = new Set(messageIds)
    const previousIds = new Set(previousMessageIds)
    const nextSelectedIds = new Set<string>()
    for (const id of shareSelectedIds.value) {
      if (availableIds.has(id)) nextSelectedIds.add(id)
    }
    for (const id of messageIds) {
      // Only newly arrived messages are selected automatically. A refresh or
      // streaming update must preserve messages the user explicitly excluded.
      if (!previousIds.has(id)) nextSelectedIds.add(id)
    }
    shareSelectedIds.value = nextSelectedIds
    resetShareStatus()
  },
  { deep: false }
)

// Conversation avatars for header (agent or model)
const conversationModels = computed(() => extractConversationAvatars(props.messages, keyOf))
const titleAvatars = computed(() =>
  conversationModels.value.length ? conversationModels.value : (props.pendingAvatars ?? [])
)

// A message's menu (right click, long press, the menu key): what its buttons used to do.
const messageMenu = shallowRef<MessageMenuRequest | null>(null)
// How a copy went, said for a moment in the pill under the title bar (where 网络已断开 shows).
const copyResult = ref<'copied' | 'failed' | null>(null)
let copyResultTimer: ReturnType<typeof setTimeout> | undefined
const showCopyResult = (result: 'copied' | 'failed') => {
  clearTimeout(copyResultTimer)
  copyResult.value = result
  copyResultTimer = setTimeout(() => (copyResult.value = null), 1500)
}
onUnmounted(() => clearTimeout(copyResultTimer))
const closeMessageMenu = () => {
  messageMenu.value = null
}
const messageMenuEnabled = () => !showSharePreview.value && !props.interactionBlocked
// A mouse that hovers finds the menu by the ⋯ beside the bubble under it.
const hasHoverPointer = useMediaQuery('(hover: hover) and (pointer: fine)')
const openMessageMenu = (request: MessageMenuRequest) => (messageMenu.value = request)
useMessageMenuTrigger(scrollAreaRef, messageMenuEnabled, openMessageMenu)
watch(() => [scope.value, showSharePreview.value, props.interactionBlocked], closeMessageMenu)

const menuIndex = computed(() => {
  const id = messageMenu.value?.messageId
  return id ? displayMessages.value.findIndex((m) => m.id === id) : -1
})
// The message gone (a branch switched, the list reloaded): so is its menu.
watch(menuIndex, (idx) => {
  if (idx < 0 && messageMenu.value) closeMessageMenu()
})
// Retry acts on a reply's run: from any of its bubbles, the run's last one is retried.
const retryTarget = (idx: number) => {
  const rows = displayMessages.value
  let end = idx
  while (rows[end]?.role === 'assistant' && !isAssistantRunEnd(end))
    end = turnNeighbor(rows, end, 1)
  const msg = rows[end]
  return msg && canRetryMessage(msg, end) ? msg : undefined
}
const messageMenuActions = computed<MessageMenuAction[]>(() => {
  const request = messageMenu.value
  const msg = displayMessages.value[menuIndex.value]
  if (!request || !msg) return []
  const actions: MessageMenuAction[] = []
  if (msg.content.trim()) actions.push('copy')
  if (msg.role === 'assistant' && retryTarget(menuIndex.value)) actions.push('retry')
  if (canEditMessage(msg)) actions.push('edit')
  actions.push('share')
  return actions
})
// Written within the press, as Safari requires; no clipboard (an http page) fails too.
const copy = (text: string) =>
  (navigator.clipboard?.writeText(text) ?? Promise.reject()).then(
    () => showCopyResult('copied'),
    () => showCopyResult('failed')
  )
const chooseMenuAction = (action: MessageMenuAction) => {
  const request = messageMenu.value
  const msg = displayMessages.value[menuIndex.value]
  if (!request || !msg) return
  const retry = action === 'retry' ? retryTarget(menuIndex.value) : undefined
  closeMessageMenu()
  if (action === 'copy') copy(request.selection || msg.content)
  else if (retry) handleRetry(retry.id)
  else if (action === 'edit') startEdit(msg.id)
  else if (action === 'share') openSharePreview([msg.id])
}
</script>

<template>
  <!-- The shared material paints the edge without a native border. Radius and
       shadow morph between desktop and immersive mode with the sidebar slide. -->
  <div
    class="workspace-material workspace-material-under chat-frame h-full min-h-0 flex flex-col overflow-hidden relative border"
    :class="[
      { 'chat-frame--dragover': isDragOverCard },
      immersive ? 'chat-frame--immersive' : 'chat-frame--panel',
      showSharePreview ? 'chat-frame--sharing' : '',
      showSharePreview ? shareExportThemeClass : '',
    ]"
    @dragover="handleCardDragOver"
    @dragleave="handleCardDragLeave"
    @drop="handleCardDrop"
  >
    <div
      class="chat-window-core relative min-h-0 flex flex-1 flex-col overflow-hidden"
      :class="[
        showSharePreview ? 'chat-window-core--sharing' : '',
        isShareExporting ? 'is-share-exporting' : '',
        showSharePreview ? shareExportThemeClass : '',
      ]"
    >
      <!-- Header: floats over the messages so content scrolls through behind the
         translucent controls. Fully transparent strip; only controls carry backing. -->
      <div
        class="chat-header-shell absolute top-0 inset-x-0 z-30 pointer-events-none"
        :style="fullBleed ? { paddingTop: 'env(safe-area-inset-top)' } : undefined"
      >
        <!-- Title bar -->
        <div
          class="chat-header-bar relative flex items-center justify-between gap-2 px-2 md:px-3 h-12 [&>*]:pointer-events-auto"
        >
          <!-- Glass only where messages pass under the bar: with the fade there is nothing. -->
          <div
            v-if="!headerFade"
            aria-hidden="true"
            class="chat-header-backdrop"
            :class="{ 'chat-header-backdrop--full-bleed': fullBleed }"
          />
          <div class="relative flex items-center gap-2 min-w-0">
            <button
              class="chat-list-toggle header-chip md:hidden grid place-items-center w-11 h-11 rounded-full text-ink-2 hover:text-ink hover:bg-fill-1 transition-colors duration-150 shrink-0"
              aria-label="打开对话列表"
              @click="emit('back')"
            >
              <Menu class="w-5 h-5" />
            </button>
            <div
              v-if="!draftKey"
              data-header-title
              class="header-chip flex items-center gap-1.5 min-w-0 h-9 pl-1 pr-3 rounded-full"
            >
              <ModelAvatar :avatars="titleAvatars" size="title" class="shrink-0" />
              <h3
                data-testid="conversation-title"
                class="chat-title-text font-medium text-sm truncate text-ink"
              >
                {{ conversationTitle || 'Chat' }}
              </h3>
            </div>
          </div>

          <div class="relative flex items-center gap-1 text-ink-2">
            <slot name="header-actions" />
            <!-- Sharing starts from the host's session panel; this is its way out. -->
            <button
              v-if="showSharePreview"
              class="header-chip grid place-items-center w-11 h-11 rounded-full transition-colors duration-150 text-primary bg-accent-fill-1"
              aria-label="退出截图分享"
              title="退出截图分享"
              @click.stop="toggleSharePreview"
            >
              <Share2 class="w-5 h-5" />
            </button>
          </div>
          <Transition name="connection-banner">
            <ChatNotice
              v-if="isOffline || stopHeldUp"
              key="connection"
              class="connection-banner"
              kind="connection"
              :message="stopHeldUp ? '正在等待服务恢复并确认停止…' : '网络已断开，请检查网络连接'"
            />
            <ChatNotice
              v-else-if="copyResult"
              :key="copyResult"
              class="connection-banner"
              :kind="copyResult === 'copied' ? 'success' : 'error'"
              :message="copyResult === 'copied' ? '已复制' : '复制失败'"
              data-testid="message-copy-result"
            />
          </Transition>
        </div>
      </div>

      <!-- Main Content -->
      <div
        class="chat-main-content flex-1 min-h-0 flex flex-col overflow-visible relative z-20"
        :inert="interactionBlocked"
        :aria-hidden="interactionBlocked || undefined"
      >
        <!-- Scroll viewport + back-to-bottom button share a positioning context so the button
           anchors to its bottom edge. It clips, without scrolling, what hangs past the pane. -->
        <div ref="scrollViewportRef" class="relative flex-1 min-h-0 flex flex-col overflow-clip">
          <Transition name="chat-empty">
            <EmptyWatermark v-if="messages.length === 0 && !historyLoading">
              <slot name="empty-watermark" />
            </EmptyWatermark>
          </Transition>
          <!-- Messages Area — the header and composer both float over it. Padding
             clears them; the same 24px fade dissolves messages at both edges. -->
          <div
            ref="scrollAreaRef"
            data-keyboard-scroll
            class="flex-1 min-h-0 overflow-y-auto px-4 md:px-6"
            :class="
              showSharePreview ? 'pb-4' : ['chat-scroll-fade', { 'is-under-header': !headerFade }]
            "
            :style="{
              '--header-clear': headerClear,
              paddingTop: showSharePreview ? 'calc(var(--header-clear) + 0.5rem)' : undefined,
              // While pinned, useStickToBottom owns the scroll position; otherwise
              // the virtualizer compensates rows resized above the viewport.
              // Native anchoring on top would correct the same shift twice.
              overflowAnchor: 'none',
            }"
          >
            <!-- An empty conversation's spinner or greeting sits over the area, not in
               the flow: the first bubble, and the line saying where it goes, start at
               the top. The greeting fades as that bubble grows in. -->
            <div
              v-if="messages.length === 0 && historyLoading"
              class="chat-empty-overlay text-ink-3"
            >
              <Loader2
                data-testid="conversation-history-loading"
                class="w-6 h-6 animate-spin"
                role="status"
                aria-label="正在加载会话历史"
              />
            </div>
            <Transition name="chat-empty">
              <EmptyGreeting v-if="messages.length === 0 && !historyLoading">
                <slot name="empty-state" />
              </EmptyGreeting>
            </Transition>

            <!-- Single content wrapper: ResizeObserver tracks its height to re-pin
               on async growth (mermaid/images). space-y-6 lives here now. -->
            <!-- Contain the last bubble margin so the measured bottom includes all message spacing. -->
            <div
              ref="contentRef"
              data-keyboard-content
              class="relative mx-auto w-full max-w-[1440px] flow-root space-y-6"
              :class="showSharePreview ? shareExportThemeClass : ''"
            >
              <MessageMenuHandle
                v-if="hasHoverPointer"
                :root="scrollAreaRef"
                :enabled="messageMenuEnabled()"
                :menu-open="!!messageMenu"
                @open="openMessageMenu"
              />
              <EnterGroup
                ref="messageListRef"
                tag="div"
                :style="{ minHeight: `${virtualHeight}px` }"
                :css="false"
                @before-enter="beforeOpenRow"
                @enter="enterMessage"
              >
                <template v-for="row in virtualRows" :key="row.key">
                  <div
                    v-if="row.kind === 'gap'"
                    class="chat-virtual-gap"
                    aria-hidden="true"
                    data-flow-enter="false"
                    :style="{ height: `${row.height}px` }"
                  />
                  <!-- The list item: measured, entering, chosen for a share. An element, so
                     the row inside is skipped when its props are unchanged (ChatMessageRow). -->
                  <div
                    v-else
                    :ref="measureRow"
                    :data-index="row.idx"
                    class="chat-share-message-row flow-root"
                    :data-message-id="row.msg.id"
                    :data-inbox-id="row.msg.inboxId"
                    :data-flow-enter="
                      isNewMessage(row.msg) &&
                      !entersWithBatch(row.msg) &&
                      !opensFromPill(row.msg) &&
                      !showSharePreview
                    "
                    :class="
                      showSharePreview
                        ? 'grid grid-cols-[2rem_minmax(0,1fr)] gap-2 md:grid-cols-[2.25rem_minmax(0,1fr)]'
                        : ''
                    "
                    :data-share-selected="
                      !showSharePreview || shareSelectedIds.has(row.msg.id) ? 'true' : 'false'
                    "
                  >
                    <button
                      v-if="showSharePreview"
                      type="button"
                      :data-testid="`share-message-option-${row.msg.id}`"
                      class="chat-share-check-button mt-2 grid h-8 w-8 place-items-center rounded-md text-ink-2 hover:bg-fill-1 hover:text-ink"
                      :class="
                        shareSelectedIds.has(row.msg.id)
                          ? 'chat-share-check-button--selected text-primary'
                          : ''
                      "
                      :aria-pressed="shareSelectedIds.has(row.msg.id)"
                      :aria-label="
                        shareSelectedIds.has(row.msg.id) ? '取消选择此消息' : '选择此消息'
                      "
                      data-share-ui="true"
                      @click="toggleShareMessage(row.msg.id)"
                    >
                      <ShareCheckMark :checked="shareSelectedIds.has(row.msg.id)" />
                    </button>
                    <ChatMessageRow
                      :message="row.msg"
                      :row-key="row.key"
                      :sharing="showSharePreview"
                      :chosen="shareSelectedIds.has(row.msg.id)"
                      :share-theme="shareExportTheme"
                      :hide-retries="showSharePreview && !shareShowRetries"
                      :show-time-separator="!hideTimestamp && displayLabels[row.idx]?.showTime"
                      :heads-superseded="supersededRunHeads[row.idx] === row.msg.id"
                      :folded="supersededFolded(row.idx)"
                      :editing="editingMessageId === row.msg.id"
                      :send-disabled="sendDisabled"
                      :is-new="popsIn(row.msg)"
                      :auto-expanded-tool-ids="autoExpandedToolIds"
                      :hide-label="displayLabels[row.idx]?.hideLabel"
                      :followed-by-tool="followedByTool(displayMessages, row.idx)"
                      :branch-info="branchForMessage(row.msg, row.idx)"
                      :stalled="stallsAt(row.idx)"
                      :stall-handed-off="
                        !!displayMessages[row.idx + 1] &&
                        opensFromPill(displayMessages[row.idx + 1]!)
                      "
                      :from-pill="opensFromDots(row.msg)"
                      :hold-room="draftHandoff.roomOf(row.msg)"
                      @toggle-superseded="toggleSuperseded"
                      @divider-before-enter="beforeOpenRow"
                      @divider-enter="enterCompactionDivider"
                      @editor="holdEditingInput"
                      @confirm-edit="confirmEdit"
                      @cancel-edit="cancelEdit"
                      @render-state="updateRenderedActivity(row.key, $event)"
                      @branch="(sessionId) => emit('switch-branch', sessionId)"
                    />
                  </div>
                </template>

                <div
                  v-if="loading"
                  key="loading"
                  class="flex justify-start animate-in fade-in slide-in-from-bottom-2 duration-300"
                >
                  <div
                    class="message-bubble-surface message-bubble-surface--assistant shadow-bubble border rounded-lg rounded-tl-sm px-4 py-3 flex items-center gap-1"
                  >
                    <span
                      class="w-1.5 h-1.5 bg-foreground/40 rounded-full animate-bounce [animation-delay:-0.3s]"
                    ></span>
                    <span
                      class="w-1.5 h-1.5 bg-foreground/40 rounded-full animate-bounce [animation-delay:-0.15s]"
                    ></span>
                    <span class="w-1.5 h-1.5 bg-foreground/40 rounded-full animate-bounce"></span>
                  </div>
                </div>
              </EnterGroup>
              <!-- Queued turns rest below everything that is still arriving. -->
              <QueuedTurns
                v-if="shownEntry && !showSharePreview"
                :conversation-id="shownEntry"
                :delivered="(inboxId) => messages.some((message) => message.inboxId === inboxId)"
              />
              <!-- Where the next bubble lands: the channel it goes through. -->
              <DraftRouteHint
                v-if="!showSharePreview"
                :key="scope"
                ref="draftRouteRef"
                :route="route"
                :checking="routeChecking"
                @opening="beforeDraftOpens"
                @opened="carryOpened()"
              />
            </div>

            <div
              v-if="isShareExporting"
              class="chat-share-export-host"
              :class="shareExportThemeClass"
              aria-hidden="true"
            >
              <div
                ref="shareExportAreaRef"
                class="chat-share-export-root is-share-exporting chat-share-export-root--shadow-safe"
                :class="shareExportThemeClass"
                aria-hidden="true"
              >
                <!-- Rendered into the screenshot first, then cropped out. Kept for older Safari
                   builds, which can over-darken the box shadows they capture; exported bubbles
                   drop their shadow (a drop-shadow on their translucent fill shadowed the text). -->
                <div
                  class="chat-share-crop-dummies"
                  data-share-crop-before="true"
                  data-share-crop-bleed="16"
                >
                  <div class="chat-share-crop-dummy chat-share-message-row" data-role="user">
                    <MessageBubble
                      :message="shareCropDummyMessage"
                      :hide-actions="true"
                      :theme-override="shareExportTheme"
                    />
                  </div>
                  <div class="chat-share-card chat-share-card--dummy space-y-6"></div>
                </div>

                <div class="chat-share-card space-y-6">
                  <div class="chat-share-export-header">
                    <div
                      class="chat-share-export-title-chip flex h-9 min-w-0 items-center gap-1.5 rounded-full pl-1 pr-3"
                    >
                      <ModelAvatar :avatars="conversationModels" size="title" class="shrink-0" />
                      <h3 class="chat-title-text truncate text-sm font-medium text-ink">
                        {{ conversationTitle || 'Chat' }}
                      </h3>
                    </div>
                  </div>

                  <div
                    v-for="(msg, idx) in selectedShareMessages"
                    :key="messageRenderKeys.get(msg.id)"
                    class="chat-share-message-row"
                  >
                    <div>
                      <MessageTimeSeparator
                        v-if="!hideTimestamp && shareLabels[idx]?.showTime"
                        :timestamp="msg.timestamp"
                      />
                      <MessageBubble
                        :message="msg"
                        :is-new="false"
                        :hide-label="shareLabels[idx]?.hideLabel"
                        :followed-by-tool="followedByTool(selectedShareMessages, idx)"
                        :hide-actions="true"
                        :hide-retries="!shareShowRetries"
                        :theme-override="shareExportTheme"
                      />
                    </div>
                  </div>

                  <div
                    v-if="loading"
                    class="flex justify-start animate-in fade-in slide-in-from-bottom-2 duration-300"
                  >
                    <div
                      class="message-bubble-surface message-bubble-surface--assistant shadow-bubble border rounded-lg rounded-tl-sm px-4 py-3 flex items-center gap-1"
                    >
                      <span
                        class="w-1.5 h-1.5 bg-foreground/40 rounded-full animate-bounce [animation-delay:-0.3s]"
                      ></span>
                      <span
                        class="w-1.5 h-1.5 bg-foreground/40 rounded-full animate-bounce [animation-delay:-0.15s]"
                      ></span>
                      <span class="w-1.5 h-1.5 bg-foreground/40 rounded-full animate-bounce"></span>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>

          <!-- Back-to-bottom: floats at the viewport's bottom-center, shown only
             when scrolled away from the bottom. Slide-up + fade. -->
          <Transition
            enter-active-class="transition-[opacity,translate] ease-fade duration-(--motion-fade-duration)"
            enter-from-class="opacity-0 translate-y-2"
            enter-to-class="opacity-100 translate-y-0"
            leave-active-class="transition-[opacity,translate] ease-fade duration-(--motion-fade-duration)"
            leave-from-class="opacity-100 translate-y-0"
            leave-to-class="opacity-0 translate-y-2"
          >
            <BackToBottomButton
              v-if="!arrivedBottom && !showSharePreview"
              :count="newBubbleCount"
              :completed="unseenCompletion"
              :waiting="awaitingUser"
              @activate="smoothToBottom()"
            />
          </Transition>
        </div>

        <!-- Floating dock: timing row + composer over the conversation's bottom edge. -->
        <div v-if="!showSharePreview" ref="dockRef" data-keyboard-dock class="chat-dock">
          <!-- Usage on the left; the run's status takes the rest and truncates before it. -->
          <div class="chat-dock-row">
            <ContextFootnote :usage="conversationUsage" />
            <RunActivity
              class="min-w-0 flex-1"
              :scope="scope"
              :timing="runTiming"
              :retry-hint="retryHint"
              :hidden="interactionBlocked || historyLoading"
              :notice="runNotice"
              :run-status="symbolRunStatus"
              :waiting="awaitingUser"
            />
          </div>
          <slot name="composer-notice" />
          <ChatInput
            ref="chatInputRef"
            data-keyboard-composer
            class="pointer-events-auto"
            integrated
            :is-streaming="isStreaming"
            :can-stop="isGenerating"
            :resize-immediately="interactionBlocked"
            :send-disabled="sendDisabled"
            :show-upload-button="false"
            :enable-drop-zone="false"
            :composer-key="draftKey ?? conversationId"
            :can-continue="canContinue"
            @send="handleSend"
            @stop="handleStop"
            @continue="handleContinue()"
            @draft="emit('draft', $event)"
          >
            <template #toolbar>
              <slot name="composer-toolbar" :upload="triggerImageUpload" />
            </template>
          </ChatInput>
        </div>
      </div>
      <slot name="overlay" />
    </div>

    <footer
      v-if="showSharePreview"
      class="chat-share-shellbar shrink-0 px-2 pb-1 md:px-3"
      :class="shareExportThemeClass"
      data-share-ui="true"
    >
      <div class="flex flex-col gap-2 md:flex-row md:items-center md:justify-between">
        <div class="flex items-center gap-2">
          <button
            type="button"
            data-testid="share-toggle-all"
            class="chat-share-action-button chat-share-check-button flex h-9 items-center justify-center gap-2 rounded-lg border px-3 text-xs font-medium disabled:cursor-not-allowed disabled:opacity-50"
            :class="allShareSelected ? 'chat-share-check-button--selected' : ''"
            :disabled="!hasShareMessages"
            :aria-label="allShareSelected ? '取消全选消息' : '全选消息'"
            @click="setAllShareMessagesSelected(!allShareSelected)"
          >
            <ShareCheckMark :checked="allShareSelected" />
            {{ allShareSelected ? '取消全选' : '全选' }}
          </button>
          <button
            v-if="hasShareRetries"
            type="button"
            data-testid="share-toggle-retries"
            class="chat-share-action-button chat-share-check-button flex h-9 items-center justify-center gap-2 rounded-lg border px-3 text-xs font-medium"
            :class="shareShowRetries ? 'chat-share-check-button--selected' : ''"
            :aria-pressed="shareShowRetries"
            @click="toggleShareRetries"
          >
            <ShareCheckMark :checked="shareShowRetries" />
            重试信息
          </button>
          <div
            class="chat-share-theme-segment flex h-9 items-center rounded-lg border p-0.5"
            aria-label="截图主题"
          >
            <button
              type="button"
              data-testid="share-theme-light"
              class="chat-share-theme-button flex h-8 items-center justify-center gap-1.5 rounded-md px-2.5 text-xs font-medium text-ink-2 transition-colors duration-150 hover:text-ink"
              :class="shareExportTheme === 'light' ? 'chat-share-theme-button--active' : ''"
              :aria-pressed="shareExportTheme === 'light'"
              aria-label="截图使用白天模式"
              @click="setShareExportTheme('light')"
            >
              <Sun class="h-3.5 w-3.5" />
              白天
            </button>
            <button
              type="button"
              data-testid="share-theme-dark"
              class="chat-share-theme-button flex h-8 items-center justify-center gap-1.5 rounded-md px-2.5 text-xs font-medium text-ink-2 transition-colors duration-150 hover:text-ink"
              :class="shareExportTheme === 'dark' ? 'chat-share-theme-button--active' : ''"
              :aria-pressed="shareExportTheme === 'dark'"
              aria-label="截图使用夜间模式"
              @click="setShareExportTheme('dark')"
            >
              <Moon class="h-3.5 w-3.5" />
              夜间
            </button>
          </div>
        </div>

        <p
          class="min-h-5 flex-1 text-xs"
          :class="shareExportState === 'error' ? 'text-destructive' : 'text-ink-2'"
          role="status"
        >
          {{ shareStatusText }}
        </p>

        <div class="flex gap-2">
          <button
            type="button"
            data-testid="share-copy"
            class="chat-share-action-button flex h-9 items-center justify-center gap-2 rounded-lg border px-3 text-xs font-medium transition-colors duration-150 disabled:cursor-not-allowed disabled:opacity-50"
            :disabled="!canExportShareImage"
            @click="handleShareCopy"
          >
            <Loader2 v-if="shareExportState === 'rendering'" class="h-4 w-4 animate-spin" />
            <Copy v-else class="h-4 w-4" />
            复制 JPG
          </button>
          <button
            type="button"
            data-testid="share-download"
            class="chat-share-primary-button flex h-9 items-center justify-center gap-2 rounded-lg px-3 text-xs font-medium transition-colors duration-150 disabled:cursor-not-allowed disabled:opacity-50"
            :disabled="!canExportShareImage"
            @click="handleShareDownload"
          >
            <Loader2 v-if="shareExportState === 'rendering'" class="h-4 w-4 animate-spin" />
            <Download v-else class="h-4 w-4" />
            下载 JPG
          </button>
        </div>
      </div>
    </footer>

    <div
      v-if="isDragOverCard"
      class="pointer-events-none absolute z-[140] flex items-center justify-center border border-dashed border-primary/50 bg-accent-fill-1 text-sm text-primary"
      :class="fullBleed ? 'inset-0' : 'inset-2 rounded-lg'"
    >
      松开即可上传图片
    </div>

    <MessageMenu
      :request="messageMenu"
      :actions="messageMenuActions"
      @choose="chooseMenuAction"
      @close="closeMessageMenu"
    />
  </div>
</template>

<style scoped>
/* The dock sizes change while the composer grows. Inherited, a change would restyle
   the whole transcript under the viewport; registered as not inherited, only the
   elements that read them take it, each from its parent. */
@property --dock-height {
  syntax: '<length>';
  inherits: false;
  initial-value: 0px;
}
@property --composer-height {
  syntax: '<length>';
  inherits: false;
  initial-value: 0px;
}
/* Over the messages, just below where they fade out under the title bar (24px,
   .chat-scroll-fade), so they show through its frost; it takes no room. */
.connection-banner {
  position: absolute;
  top: calc(100% + 28px);
  left: 50%;
  translate: -50% 0;
  max-width: calc(100% - 32px);
  border-radius: 999px;
  white-space: nowrap;
  pointer-events: none;
}
.connection-banner :deep(span) {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.connection-banner-enter-active,
.connection-banner-leave-active {
  transition:
    opacity var(--motion-fade-duration) var(--motion-fade),
    translate var(--motion-fade-duration) var(--motion-fade);
}
.connection-banner-enter-from,
.connection-banner-leave-to {
  opacity: 0;
  translate: -50% -4px;
}
@media (prefers-reduced-motion: reduce) {
  .connection-banner-enter-active,
  .connection-banner-leave-active {
    transition: none;
  }
}
/* The history spinner, centred between the header and the dock as the scroll area pads them. */
.chat-empty-overlay {
  --dock-height: inherit;
  position: absolute;
  inset: calc(var(--header-clear) + 24px) 0 calc(var(--dock-height, 0px) + 16px);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  pointer-events: none;
}
/* An animation starts in the first bubble's frame; a transition waits two for leave-to. */
.chat-empty-leave-active {
  animation: chat-empty-leave var(--motion-fade-duration) var(--motion-fade) both;
}
@keyframes chat-empty-leave {
  to {
    opacity: 0;
  }
}
/* Header and composer both float over the conversation. Messages clear the
   header, then fade in over 24px; at the bottom they rest above the dock and
   finish fading out where the composer begins, so its glass has content to show. */
.chat-scroll-fade {
  --dock-height: inherit;
  --composer-height: inherit;
  --fade-top: var(--header-clear);
  --fade-bottom: var(--composer-height, 0px);
  padding-top: calc(var(--header-clear) + 24px);
  /* 28px: growth may trail 24px into it (followRoom), and still clear the dock by 12. */
  padding-bottom: calc(var(--dock-height, 0px) + 28px);
  mask-image: linear-gradient(
    transparent var(--fade-top),
    #000 calc(var(--fade-top) + 24px),
    #000 calc(100% - var(--fade-bottom) - 24px),
    transparent calc(100% - var(--fade-bottom))
  );
}
/* Messages scroll on under the title bar, seen through its glass; only the composer
   edge still fades. The top fade then starts above the scroll area. */
.chat-scroll-fade.is-under-header {
  --fade-top: -24px;
}
.chat-dock {
  position: absolute;
  inset-inline: 0;
  bottom: 0;
  z-index: 1;
  margin-inline: auto;
  pointer-events: none;
}
/* The composer's own 16px margin plus 8px meets the column's 24px gutter. */
@media (min-width: 768px) {
  .chat-dock {
    max-width: calc(1440px + 48px);
    padding-inline: 8px;
  }
}
.chat-main-content [data-keyboard-bottom-button] {
  --dock-height: inherit;
  bottom: calc(var(--dock-height, 0px) + 8px);
}

/* CJK ink sits low in its line box; lift it to the 28px avatar's optical center. */
.chat-title-text {
  position: relative;
  top: -1px;
}

/* The header's glass: one strip across the whole bar, feathered along its bottom
 * edge only, so the title and every control read the same wherever they sit.
 * Without glass the strip is solid, in the colour of the surface beneath it. */
.chat-header-backdrop {
  position: absolute;
  inset: 0 0 -16px;
  pointer-events: none;
  background: var(--header-solid, var(--plate-solid));
  mask-image: linear-gradient(#000 calc(100% - 20px), transparent);
}
/* Full bleed, the bar sits below the status bar: the glass covers that too. */
.chat-header-backdrop--full-bleed {
  top: calc(-1 * env(safe-area-inset-top));
}
@supports ((backdrop-filter: blur(12px)) or (-webkit-backdrop-filter: blur(12px))) {
  .chat-header-backdrop {
    background: none;
    -webkit-backdrop-filter: var(--header-glass);
    backdrop-filter: var(--header-glass);
  }
}
@media (prefers-reduced-transparency: reduce), (forced-colors: active) {
  .chat-header-backdrop {
    background: var(--header-solid, var(--plate-solid));
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }
}

/* The material owns the edge. Radius and shadow morph between the desktop panel
   and mobile full-bleed look; background color handles the drag-over tint. */
.chat-frame {
  transition:
    background-color 200ms ease,
    border-color 300ms ease-in-out,
    border-radius 300ms ease-in-out,
    gap 220ms ease,
    padding 220ms ease,
    box-shadow 300ms ease-in-out;
}
.chat-frame--dragover {
  background-color: var(--accent-fill-1);
}
.chat-frame--panel {
  border-radius: var(--radius-2xl);
}
.chat-frame--immersive {
  border-color: transparent;
  border-radius: 0;
  box-shadow: none;
}
.chat-frame--sharing {
  gap: 0.5rem;
  padding: 0.5rem;
  color: var(--ink);
  background:
    linear-gradient(180deg, hsl(var(--background) / 0.16), transparent 38%), hsl(var(--muted));
}

.chat-window-core {
  border: 1px solid transparent;
  border-radius: inherit;
  transition:
    transform 220ms ease,
    border-color 220ms ease,
    border-radius 220ms ease,
    background-color 220ms ease,
    box-shadow 220ms ease;
  transform-origin: center center;
}

.chat-window-core--sharing {
  --share-card-radius: 0.75rem;
  border-color: var(--edge);
  border-radius: var(--share-card-radius);
  background-color: hsl(var(--background));
  box-shadow: var(--elev-1);
  transform: scale(0.985);
}

/* On this scaled, edged card Chrome paints the title bar's backdrop filter square past
   the rounded overflow (the panel clips it), so the strip carries the inner top radius. */
.chat-window-core--sharing .chat-header-backdrop {
  --header-solid: hsl(var(--background));
  border-radius: calc(var(--share-card-radius) - 1px) calc(var(--share-card-radius) - 1px) 0 0;
}

.chat-window-core.is-share-exporting {
  transition: none;
  transform: none;
}

.chat-share-shellbar {
  animation: share-shellbar-enter 180ms ease-out both;
  color: var(--ink);
}

.chat-share-action-button,
.chat-share-theme-segment {
  border-color: var(--edge);
  background: hsl(var(--background));
  color: var(--ink);
}

.chat-share-action-button {
  transition:
    background-color 150ms ease,
    border-color 150ms ease,
    color 150ms ease;
}

.chat-share-action-button:hover:not(:disabled) {
  background: var(--fill-1);
}

.chat-share-primary-button {
  background: hsl(var(--primary));
  color: hsl(var(--primary-foreground));
}

.chat-share-primary-button:hover:not(:disabled) {
  background: hsl(var(--primary) / 0.9);
}

.chat-share-check-button {
  transition:
    background-color 150ms ease,
    border-color 150ms ease,
    color 150ms ease;
}

.chat-share-theme-button--active {
  background: var(--accent-fill-1);
  color: hsl(var(--primary));
}

/* The palette for these scopes is declared in palette-default.css (and by the runtime
   preset); the Tailwind aliases are inline, so they follow it with no redeclaration. */
.chat-share-theme-light {
  color-scheme: light;
  --chip-feather-op: 0.7;
}

.chat-share-theme-dark {
  color-scheme: dark;
  --chip-feather-op: 0.28;
}

/* Export root = the gutter around the card. It stays transparent so the single
   backgroundColor passed to the renderer paints the faint-grey backdrop on every
   side (and the crop's top filler strip), keeping one source of truth for the mat. */
.chat-share-export-host {
  position: fixed;
  left: -10000px;
  top: 0;
  z-index: -1;
  width: min(100vw, 48rem);
  pointer-events: none;
}

.chat-share-export-root.is-share-exporting {
  box-sizing: border-box;
  overflow: visible;
  padding: 1.5rem;
}

/* Card surface: transparent passthrough normally, full chat-card chrome on export. */
.chat-share-card {
  box-sizing: border-box;
  position: relative;
  isolation: isolate;
}

.chat-share-export-root.is-share-exporting .chat-share-card {
  overflow: visible;
  padding: 1.25rem 1.5rem 1.5rem;
  border: 1px solid var(--edge);
  border-radius: 0.75rem;
  background: hsl(var(--background));
  box-shadow: none;
}

.chat-share-export-root--shadow-safe .chat-share-card {
  filter: drop-shadow(0 4px 6px rgb(0 0 0 / 0.1)) drop-shadow(0 2px 4px rgb(0 0 0 / 0.08));
}

.chat-share-export-root.is-share-exporting .chat-share-card::before {
  display: none;
}

.chat-share-card--dummy {
  min-height: 4rem;
}

.chat-share-export-root--shadow-safe .chat-share-card--dummy {
  filter: none;
}

.chat-share-export-header {
  display: flex;
}

.chat-share-export-root.is-share-exporting .chat-share-export-header {
  min-height: 3rem;
  align-items: center;
  justify-content: flex-start;
  margin: -0.25rem 0 -0.125rem;
}

.chat-share-export-title-chip {
  max-width: min(100%, 28rem);
  border: 1px solid var(--edge);
  background: hsl(var(--background));
  color: var(--ink);
  box-shadow: none;
  filter: drop-shadow(0 1px 2px hsl(var(--foreground) / 0.08));
}

.chat-share-export-title-chip::before {
  display: none;
}

.chat-share-export-root.is-share-exporting [data-share-ui='true'] {
  display: none;
}

.chat-share-export-root.is-share-exporting .chat-share-message-row {
  display: block;
  margin: -0.375rem -0.75rem;
  overflow: visible;
  padding: 0.375rem 0.75rem;
}

.chat-share-export-root--shadow-safe .chat-share-message-row :deep(.shadow-bubble) {
  box-shadow: none !important;
}

.chat-share-crop-dummies {
  margin-bottom: 1.5rem;
  pointer-events: none;
}

.chat-share-crop-dummy {
  margin-bottom: 1.5rem;
}

@keyframes share-shellbar-enter {
  from {
    opacity: 0;
    transform: translateY(6px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

@media (prefers-reduced-motion: reduce) {
  .chat-empty-leave-active,
  .chat-share-check-button,
  .chat-share-shellbar {
    animation: none;
    transition: none;
  }
}
/* The context footnote shares the timing row: left side, opposite the timer, so the
   composer keeps its own bottom gap and its corners stay with the frame's. Its text
   mirrors the timer's 20px inset (the line carries 8px of padding). */
.chat-dock-row {
  display: flex;
  align-items: center;
  padding-left: 12px;
}
.chat-dock-row :deep(.context-footnote) {
  flex-shrink: 0;
}
</style>
