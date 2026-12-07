<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, toRef, watch } from 'vue'
import { MessageSquare, ImagePlus, MapPinned, Loader2 } from '@/shared/icons'
import { sha256Hex } from '@/shared/lib/sha256'
import { lazyComponent } from '@/shared/lib/lazyComponent'
import SubagentParentLink from './SubagentParentLink.vue'
import ChatCard from './ChatCard.vue'
import type ConversationMap from './ConversationMap.vue'
import { fetchConversationTree } from '@/features/chat/api/chatApi'
import {
  addLiveRunPlaceholders,
  liveRun,
  loadConversationTree,
  type ConversationTree,
  type ConversationTreeTarget,
} from '@/features/chat/utils/conversationTree'
import { conversationMapOwner } from '@/features/chat/utils/collapseConversationTools'
import {
  isLivePlaceholder,
  type ConversationMapNode,
} from '@/features/chat/utils/conversationMapLayout'
import type { ConversationMapAction } from '@/features/chat/utils/conversationMapActions'
import { conversationDisplayMessages } from '@/features/chat/utils/conversationDisplayMessages'
import { displaySources } from '@/features/chat/groupToolCallMessages'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { summarizeUsage } from '@/features/chat/usage'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { goesOnAs, shownOn } from '@/features/chat/shownKey'

import AgentSymbol from './AgentSymbol.vue'
import type { HeaderNotice } from './notice/ChatHeaderNotice.vue'
import ComposerResponder from './agent/ComposerResponder.vue'
import ThinkingControl from './agent/ThinkingControl.vue'
import ImageParamsControl from './image/ImageParamsControl.vue'
import { useAgentComposerImage } from './image/useAgentComposerImage'
import { provideBranchAttachments } from './image/branchAttachments'
import { provideToolImageRepeats } from './image/turnToolImageDedup'
import {
  provideImageReference,
  useImageReference,
} from '@/features/chat/composables/useImageReference'
import type SaveAgentDialogType from './agent/SaveAgentDialog.vue'
import SessionCapsule from './sessionPanel/SessionCapsule.vue'
import SessionPanel from './sessionPanel/SessionPanel.vue'
import type { SaveTargetSnapshot, WorkMode } from '@/features/agent/sessionTypes'
import { useSessionResources } from './sessionPanel/useSessionResources'
import type { SessionResource } from './sessionPanel/sessionResources'
import { useAgentSession } from '@/features/agent/composables/useAgentSession'
import { agentConflictMessage, apiErrorCode } from '@/features/agent/api/agentApi'
import { useAgentStore } from '@/features/agent/stores/agentStore'
import { useModelManagement } from '@/features/chat'
import { useModelWorld } from '@/features/settings/models/useModelWorld'
import { firstUsableModel } from '@/features/settings/models/modelRules'
import { injectChatActions } from '@/features/chat/composables/chatActions'
import { isPureImageModel } from '@/shared/models/imageCapabilities'
import { settingsEntry } from '@/features/settings/settingsEntry'
import {
  useModelCatalogStore,
  useModelRoute,
  useModelThinking,
  useProviderStore,
} from '@/features/provider'
import { isApiClientError } from '@/shared/api/errors'
import type { Message, ImageAttachment, Conversation, ContinueOptions } from '@/features/chat/types'
import type { NativeAgentSelection } from '@/shared/types'
import type { SettingsSection } from '@/shared/composables/useDestinationNav'

defineOptions({ inheritAttrs: false })
const props = withDefaults(
  defineProps<{
    messages: Message[]
    loading?: boolean
    historyLoading?: boolean
    conversationTitle?: string
    isStreaming?: boolean
    isRunning?: boolean
    conversationId?: string | null
    /** A draft shown instead of a conversation. */
    draftKey?: string | null
    conversation?: Conversation
    fullBleed?: boolean
    immersive?: boolean
    configurationActive?: boolean
    /** Whether the server is reachable, as the account feed last saw it. */
    connected?: boolean
  }>(),
  { configurationActive: true, connected: true }
)
const emit = defineEmits<{
  'map-target': [target: ConversationTreeTarget]
  'switch-branch': [sessionId: string]
  stop: []
  back: []
  'open-settings': [section: SettingsSection, ...sub: string[]]
  send: [
    payload: { text: string; attachments?: ImageAttachment[]; selection: NativeAgentSelection },
  ]
  regenerate: [payload: { messageId: string; selection: NativeAgentSelection }]
  continue: [payload: ContinueOptions & { selection: NativeAgentSelection }]
  'edit-message': [
    payload: {
      messageId: string
      text: string
      attachments?: ImageAttachment[]
      selection: NativeAgentSelection
    },
  ]
}>()
const card = ref<InstanceType<typeof ChatCard>>()
const showTopNotice = (message: string, kind: 'error' | 'success' = 'success') => {
  card.value?.showNotice({ kind, message })
}
const clearTopNotice = () => {
  card.value?.clearNotice()
}
const surface = ref<HTMLElement>()
const map = ref<InstanceType<typeof ConversationMap>>()
// The map's code loads with its first tree, not with the app.
const mapView = lazyComponent(() => import('./ConversationMap.vue'))
const MapView = mapView.component
const preferences = usePreferenceStore()
const catalog = useModelCatalogStore()
const tree = shallowRef<ConversationTree>({ nodes: [], targets: {} })
const mapOpen = ref(false),
  mapTarget = ref(false),
  composerVisible = ref(true)
const mapLoading = ref(false),
  mapError = ref('')
const mapVersion = ref(0)
let loadVersion = 0
let mapLoadController: AbortController | undefined
// The persisted tree as last loaded; the map shows it with the runs projected on.
let persistedTree: ConversationTree | undefined
let mapSync: Promise<void> | undefined
let mapSyncQueued = false
let mapSyncTimer: ReturnType<typeof setTimeout> | undefined
onBeforeUnmount(stopMapSync)
let pendingRetry: string | undefined
// The newest message on screen; while its reply streams (including when merged
// into a persisted tool bubble) or before its node lands in the map, the branch's
// live placeholder stands in for it.
const mapActiveMessageId = computed(() => {
  const latest = conversationDisplayMessages(
    props.messages,
    preferences.mergeToolCalls,
    undefined,
    catalog.resolveModelKey
  ).at(-1)
  if (!latest) return ''
  const streaming = displaySources(latest).members.some((member) => member.status === 'streaming')
  if (!streaming && tree.value.targets[latest.id]) return latest.id
  const session = props.conversation?.sessionId || props.conversationId
  return (
    tree.value.nodes.find((node) => node.live?.sessionId === session && isLivePlaceholder(node.id))
      ?.id ?? latest.id
  )
})
const mapActiveId = computed(() => conversationMapOwner(tree.value.nodes, mapActiveMessageId.value))
const chatStore = useChatStore()
// Messages the map already has as nodes, by the id the stream gave them.
const mapPersistedMessages = computed(() => {
  const ids = new Set<string>()
  const visit = (node: ConversationMapNode) => {
    if (node.message.sourceMessageId) ids.add(node.message.sourceMessageId)
    for (const member of [...(node.stack ?? []), ...(node.work?.nodes ?? [])]) visit(member)
  }
  for (const node of tree.value.nodes) visit(node)
  return ids
})
/** A branch's reply as it streams, where this client runs or follows it: the
 * message still being written, once those before it have their own map nodes. */
function mapLiveText(sessionId: string) {
  const entry = chatStore.conversations.find(
    (conversation) => (conversation.sessionId || conversation.id) === sessionId
  )
  const list = entry && chatStore.messages[entry.id]
  if (!list) return undefined
  const turn = list.slice(list.findLastIndex((message) => message.role === 'user') + 1)
  if (!turn.some((message) => message.status === 'streaming')) return undefined
  const saved = mapPersistedMessages.value
  return turn
    .filter((message) => message.role === 'assistant' && message.content)
    .filter((message) => !message.sourceMessageId || !saved.has(message.sourceMessageId))
    .at(-1)?.content
}
const mapTreeId = computed(
  () =>
    props.conversation?.treeId ||
    chatStore.treeIdOf(props.conversationId) ||
    props.conversationId ||
    ''
)
const mapBranches = computed(() => chatStore.treeActivities[mapTreeId.value]?.branches ?? [])
// A finished run keeps its state on the map briefly, but only a run this map saw
// running: every branch reports its last run, however long ago it ended.
const LIVE_END_HOLD_MS = 3000
const seenRunning = new Set<string>()
const runEndedAt = new Map<string, number>()
function projectMapTree() {
  if (!persistedTree) return
  const now = Date.now()
  const shown = mapBranches.value.filter((branch) => {
    const run = liveRun(branch)
    if (!run) return false
    if (run.status === 'running') {
      seenRunning.add(run.run_id)
      return true
    }
    if (!seenRunning.has(run.run_id)) return false
    const ended = runEndedAt.get(run.run_id) ?? now
    runEndedAt.set(run.run_id, ended)
    return now - ended < LIVE_END_HOLD_MS
  })
  tree.value = addLiveRunPlaceholders(persistedTree, shown, props.conversationId || '')
}
// While a run is on the map, poll too: an activity event may be late or lost.
// A held end state also needs the next refresh to let it go.
const mapLive = () =>
  props.isRunning ||
  props.isStreaming ||
  mapBranches.value.some((branch) => branch.running) ||
  [...runEndedAt.values()].some((ended) => Date.now() - ended < LIVE_END_HOLD_MS)

/** One tree request at a time; a refresh asked for meanwhile runs once after it. */
function syncMap(): Promise<void> {
  clearTimeout(mapSyncTimer)
  mapSyncTimer = undefined
  if (mapSync) {
    mapSyncQueued = true
    return mapSync
  }
  if (!props.conversationId) return Promise.resolve()
  const version = ++loadVersion
  const sync = loadMapTree(props.conversationId, version).then(() => {
    if (mapSync === sync) mapSync = undefined
    if (version !== loadVersion) return
    if (mapSyncQueued) scheduleMapSync(80)
    else if (mapLive()) scheduleMapSync(1000)
  })
  mapSync = sync
  return sync
}
async function loadMapTree(conversationId: string, version: number) {
  const controller = (mapLoadController = new AbortController())
  try {
    const loaded = await loadConversationTree(
      conversationId,
      props.conversation?.sessionId || conversationId,
      (id) => fetchConversationTree(id, controller.signal),
      { mergeTools: preferences.mergeToolCalls }
    )
    if (version !== loadVersion) return
    persistedTree = loaded
    projectMapTree()
    mapError.value = ''
  } catch (error) {
    if (version !== loadVersion || (error instanceof DOMException && error.name === 'AbortError'))
      return
    // An open map keeps what it shows and retries; a first load waits for a click.
    if (mapOpen.value) {
      mapError.value = '地图同步失败，将自动重试'
      scheduleMapSync(1000)
    } else {
      mapError.value = '地图加载失败，点击重试'
      showTopNotice('地图加载失败，点击重试', 'error')
    }
  }
}
function scheduleMapSync(delay: number) {
  if (!mapOpen.value) return
  mapSyncQueued = false
  clearTimeout(mapSyncTimer)
  mapSyncTimer = setTimeout(() => void syncMap(), delay)
}
function stopMapSync() {
  clearTimeout(mapSyncTimer)
  mapSyncTimer = undefined
  mapSyncQueued = false
  mapSync = undefined
  loadVersion++
  mapLoadController?.abort()
  mapError.value = ''
}

watch(
  () => chatStore.treeActivities[mapTreeId.value]?.version,
  () => {
    if (!mapOpen.value) return
    projectMapTree()
    scheduleMapSync(80)
  }
)
watch(
  () => props.isRunning || props.isStreaming,
  () => scheduleMapSync(0)
)
watch(mapOpen, (open) => {
  if (!open) stopMapSync()
})

watch(
  () => props.conversationId,
  () => {
    stopMapSync()
    mapVersion.value++
    mapOpen.value = mapTarget.value = mapLoading.value = false
    composerVisible.value = true
    tree.value = { nodes: [], targets: {} }
    persistedTree = undefined
    seenRunning.clear()
    runEndedAt.clear()
    pendingRetry = undefined
    mapError.value = ''
  }
)
async function toggleMap() {
  if (!surface.value) return
  if (mapOpen.value) {
    map.value?.toggle(surface.value)
    return
  }
  if (mapLoading.value || !props.conversationId) return
  const conversationId = props.conversationId
  mapLoading.value = true
  mapError.value = ''
  clearTopNotice()
  persistedTree = undefined
  const [loaded] = await Promise.all([mapView.load().then(Boolean, () => false), syncMap()])
  if (conversationId !== props.conversationId) return
  mapLoading.value = false
  if (!loaded && !mapError.value) {
    mapError.value = '地图加载失败，点击重试'
    showTopNotice('地图加载失败，点击重试', 'error')
  }
  if (!loaded || !persistedTree) return
  await nextTick()
  if (surface.value) await map.value?.open(surface.value)
  // Open now: keep following the runs it shows.
  if (mapLive()) scheduleMapSync(1000)
}
function prepareMap(id: string, action?: ConversationMapAction) {
  pendingRetry = action?.type === 'retry' ? action.nodeId : undefined
  const source = action && tree.value.targets[action.nodeId]
  const target = tree.value.targets[id]
  // A node at a branch's tail opens that branch's entry; any other node, and a
  // retry or fork from any node, shows the node's path here, and the next run
  // continues from it as a new branch.
  if (action?.type === 'fork' && source) {
    const { messages: sourceMessages, ...sourceTarget } = source
    const original = sourceMessages.at(-1)
    if (!original) return
    emit('map-target', {
      ...sourceTarget,
      messages: sourceMessages.slice(0, -1),
      anchor: original.parentDbId,
      branch: true,
    })
    card.value?.setComposerText(action.text, original.attachments ?? [])
  } else if (target && !action && !target.branch) {
    emit('switch-branch', target.sessionId)
  } else if (target) {
    emit('map-target', target)
    if (action) card.value?.setComposerText('', [])
  }
}
function setMapTarget(open: boolean) {
  mapTarget.value = open
  if (open) pendingRetry = undefined
}
function mapClosed() {
  const id = pendingRetry
  pendingRetry = undefined
  const target = id && tree.value.targets[id]
  if (id && target && canSend()) {
    const { messages: targetMessages, ...sourceTarget } = target
    emit('map-target', { ...sourceTarget, messages: targetMessages })
    // A placeholder has no reply to replace: generate one after its persisted prefix.
    if (isLivePlaceholder(id)) return continueRun()
    // Restore the source bubble only for the existing retry handler; it removes it
    // synchronously and uses the same run settings as the conversation retry action.
    const messageId = targetMessages.find((m) => m.id === id)?.id ?? targetMessages.at(-1)?.id
    if (messageId) regenerate({ messageId })
  }
}
const { models } = useModelManagement()
const modelWorld = useModelWorld()
const agentStore = useAgentStore()
const {
  ready,
  loading: configurationLoading,
  loadError,
  mode,
  draft,
  activeId,
  activeSaved,
  effectiveInstruction,
  currentName,
  modified,
  instances,
  tools,
  skills,
  currentImageParams,
  effectiveImageModel,
  setImageModel,
  setField,
  switchMode,
  select,
  captureSaveSnapshot,
  save,
  resetCurrent,
  newSession,
  resume,
  settings,
  load,
} = useAgentSession(models, () => firstUsableModel(modelWorld.value))
const composerImage = useAgentComposerImage({ models, activeModelId: () => draft.value.model })
// One index of the branch's images serves the message views below and quoting.
const branchAttachments = provideBranchAttachments(() => props.messages)
// A tool shows a picture its turn already showed in an earlier tool as a one-line note.
provideToolImageRepeats(() => props.messages)
provideImageReference(
  useImageReference({
    target: () => card.value,
    maxImages: () => composerImage.maxImages.value,
    previewByRef: (ref) => branchAttachments.value.get(ref),
    onNotice: showTopNotice,
  })
)
function handleModeChange(nextMode: WorkMode) {
  const result = switchMode(nextMode)
  if (result.switchedModel) {
    showTopNotice(`已切换至 ${result.switchedModel.name} 进入 Agent 模式`, 'success')
  } else if (!result.ok) {
    showTopNotice('当前没有支持 Agent 模式的模型', 'error')
  }
}
function handleSelect(id: string) {
  const switched = select(id)
  if (switched) {
    showTopNotice(`已切换至 ${switched.name} 进入 Agent 模式`, 'success')
  }
}
// The save dialog loads on its first opening, not with the app.
const saveDialogLoader = lazyComponent(() => import('./agent/SaveAgentDialog.vue'))
const SaveAgentDialog = saveDialogLoader.component
const saveDialog = ref<InstanceType<typeof SaveAgentDialogType>>()
const saveSnapshot = shallowRef<SaveTargetSnapshot | null>(null)
const saveTargetDeleted = computed(
  () =>
    !!saveSnapshot.value?.targetId &&
    !agentStore.agents.some((a) => a.id === saveSnapshot.value!.targetId)
)
const saving = ref(false)
const saveError = ref('')
// Where what is being written would go. The default channel is named only once the
// user has channels of their own (enabled, keyed and bound, as a request resolves them).
const composerKey = () => props.draftKey ?? props.conversationId
const composerDraft = ref({ key: composerKey(), present: false })
const hasDraft = computed(
  () => composerDraft.value.key === composerKey() && composerDraft.value.present
)
const handleDraft = (present: boolean) => {
  composerDraft.value = { key: composerKey(), present }
}
const providers = useProviderStore()
const {
  route,
  checking,
  refresh: refreshRoute,
} = useModelRoute(
  () => draft.value.model,
  () => hasDraft.value,
  () => providers.providers.some((p) => p.enabled && p.hasApiKey && p.bindings.length > 0),
  () => props.conversation?.sessionId || props.conversationId || undefined
)
watch(
  () => props.isRunning || props.isStreaming,
  (busy, wasBusy) => {
    if (wasBusy && !busy && hasDraft.value) void refreshRoute()
  }
)
const draftRoute = computed(() => (hasDraft.value ? route.value : null))
const supportedThinking = useModelThinking(() => draft.value.model)
const routeChecking = computed(() => hasDraft.value && checking.value)
// What the responder pill shows over itself. A cached model list stands in while the
// catalog refreshes or fails to, so only an empty one holds the pill.
const responderState = computed(() => {
  const noCatalog = !models.value.length
  if (configurationLoading.value || (noCatalog && catalog.syncing)) return 'loading'
  if (loadError.value || (noCatalog && catalog.loadFailed)) return 'failed'
  return undefined
})
// Sending waits for the configuration and for a model still in the catalog.
const blocked = computed(
  () => !ready.value || !models.value.some((m) => m.id === draft.value.model)
)
// Non-blocking notice when switching presets, modes, or editing draft instructions on a
// branch with history will diverge from the active epoch's instructions and rebuild cache.
// Hidden while a view (a map node, an edit or a retry) shows over the branch, because the
// next send will fork a new branch.
const activeInstructionsHash = computed(() => {
  const id = props.conversationId
  if (!id || chatStore.showsView(id)) return ''
  return chatStore.instructionsHashes[id] ?? ''
})
const hasHistory = computed(() => props.messages.length > 0)
const draftInstructionsHash = computed(() => sha256Hex(effectiveInstruction.value))
const cacheRebuildNotice = computed<HeaderNotice | null>(() =>
  ready.value &&
  hasHistory.value &&
  activeInstructionsHash.value !== '' &&
  draftInstructionsHash.value !== activeInstructionsHash.value.toLowerCase()
    ? { kind: 'warning', message: '提示词已变更，下次发送将重建上下文缓存' }
    : null
)
const headerNotice = computed<HeaderNotice | null>(() =>
  mapOpen.value && mapError.value
    ? { kind: 'error', message: mapError.value }
    : cacheRebuildNotice.value
)
function retryConfiguration() {
  if (loadError.value) load()
  if (!models.value.length && catalog.loadFailed) catalog.loadFromApi()
}
// What failed while the server was unreachable loads again once it is back.
watch(
  () => props.connected,
  (connected) => connected && retryConfiguration()
)
// The window and effective compaction threshold of the model the next request goes to.
const activeCatalogModel = computed(() => models.value.find((m) => m.id === draft.value.model))
const contextWindow = computed(() => activeCatalogModel.value?.contextWindow)
const compactionThreshold = computed(
  () => activeCatalogModel.value?.effectiveCompactionThreshold || undefined
)
onMounted(load)
// Reopening a conversation continues with what it last used, so the title's history and the
// composer agree. Decided once per conversation, and never over a choice the user already made.
let restorePending = true
function startSession() {
  newSession()
  restorePending = true
  saveSnapshot.value = null
  saveDialog.value?.close()
}
watch(
  () => props.configurationActive,
  (active) => {
    if (active === false) startSession()
  }
)
watch(
  () =>
    [
      props.conversation ?? props.conversationId ?? props.draftKey,
      shownOn(props.draftKey ?? props.conversationId),
    ] as const,
  ([conversation, shown], [was, wasShown]) => {
    // What the card showed going on as the same screen (a held send as the branch its 202
    // named) is still the same session: what was chosen for it goes on.
    if (conversation === was || goesOnAs(wasShown, shown)) return
    startSession()
  }
)
const lastRun = computed(() =>
  props.messages.findLast((m) => m.role === 'assistant' && m.mode && !m.hidden)
)
watch(
  () => [ready.value, props.configurationActive, lastRun.value] as const,
  ([isReady, active, last]) => {
    if (!isReady || !active || !last || !restorePending) return
    restorePending = false
    resume({
      mode: last.mode!,
      agent: last.agent,
      model: last.speakerModel ?? last.model,
    })
  },
  // After startSession: a switch can deliver the conversation and its cached messages together.
  { immediate: true, flush: 'post' }
)
// Before the first reply there is no history to show; in Agent mode the title already names the
// form the conversation is about to take.
const pendingAvatars = computed(() =>
  mode.value === 'agent' ? [{ type: 'agent' as const, id: 'agent' }] : []
)
function canSend() {
  return !blocked.value
}
function run<T extends object>(payload: T) {
  restorePending = false
  return { ...payload, selection: settings() }
}
function send(payload: { text: string; attachments?: ImageAttachment[] }) {
  if (payload.text.trim() === '/compact' && !payload.attachments?.length) {
    void compactContext(false)
    return
  }
  if (canSend()) emit('send', run(payload))
}
function regenerate(payload: { messageId: string }) {
  if (canSend()) emit('regenerate', run({ messageId: payload.messageId }))
}
function continueRun(options: ContinueOptions = {}) {
  if (canSend()) emit('continue', run(options))
}
const hasCompactableTurn = computed(() => {
  const msgs = props.messages
  const start = msgs.findIndex((m) => m.compactedAbove)
  const startSource = start >= 0 ? (msgs[start]?.sourceMessageId ?? msgs[start]?.id) : undefined
  const slice = start >= 0 ? msgs.slice(start + 1) : msgs
  return slice.some(
    (m) =>
      m.role === 'assistant' &&
      m.status !== 'streaming' &&
      m.status !== 'error' &&
      !m.hidden &&
      !m.superseded &&
      (!startSource || (m.sourceMessageId ?? m.id) !== startSource)
  )
})
const canCompact = computed(
  () =>
    !!props.conversationId &&
    !props.isRunning &&
    !props.isStreaming &&
    !isPureImageModel(activeCatalogModel.value) &&
    hasCompactableTurn.value
)
const compacting = computed(() => {
  const convId = props.conversationId
  if (!convId || !props.isRunning) return false
  return chatStore.runTiming(convId)?.phase === 'compacting'
})
const chatActions = injectChatActions()
async function compactContext(fromPanel = false) {
  if (!props.conversationId) {
    showTopNotice('新对话暂无可压缩的上下文', 'error')
    return
  }
  if (props.isRunning || props.isStreaming) {
    showTopNotice('当前正在回复中，请稍后再压缩上下文', 'error')
    return
  }
  if (isPureImageModel(activeCatalogModel.value)) {
    showTopNotice('当前图片生成模型不支持上下文压缩', 'error')
    return
  }
  if (!hasCompactableTurn.value) {
    showTopNotice('当前没有可压缩的历史对话', 'error')
    return
  }
  if (fromPanel) panelOpen.value = false
  if (!chatActions) return
  const res = await chatActions.compactRun(props.conversationId, settings())
  if (!res.ok && res.error) {
    showTopNotice(res.error, 'error')
  }
}
function edit(payload: { messageId: string; text: string; attachments?: ImageAttachment[] }) {
  if (canSend()) emit('edit-message', run(payload))
}
async function openSave() {
  saveError.value = ''
  const snapshot = captureSaveSnapshot()
  saveSnapshot.value = snapshot
  await saveDialogLoader.load()
  await nextTick()
  if (saveSnapshot.value === snapshot) saveDialog.value?.open(snapshot)
}
function formatSaveError(err: unknown): string {
  const conflict = agentConflictMessage(err)
  if (conflict) return conflict
  if (isApiClientError(err) && (err.status === 404 || apiErrorCode(err) === 'preset_not_found')) {
    return '该 Agent 已被删除，无法更新。'
  }
  return err instanceof Error ? err.message : '保存失败，请重试。'
}
async function saveCurrent(name: string, update: boolean) {
  saving.value = true
  saveError.value = ''
  try {
    await save(name, update, saveSnapshot.value ?? undefined)
    saving.value = false
    saveSnapshot.value = null
    saveDialog.value?.close()
  } catch (e) {
    saveError.value = formatSaveError(e)
  } finally {
    saving.value = false
  }
}
const panelOpen = ref(false)
const thinkingOpen = ref(false)
const imageParamsOpen = ref(false)
watch(thinkingOpen, (open) => {
  if (open) imageParamsOpen.value = false
})
watch(imageParamsOpen, (open) => {
  if (open) thinkingOpen.value = false
})
watch([mode, () => draft.value.model], () => {
  thinkingOpen.value = false
  imageParamsOpen.value = false
})
const usage = computed(() =>
  summarizeUsage(props.messages, contextWindow.value, compactionThreshold.value)
)
// The branch's background tasks and sub-agents; the tool cards below read the same list.
const resources = useSessionResources({
  conversationId: toRef(props, 'conversationId'),
  conversation: toRef(props, 'conversation'),
  messages: toRef(props, 'messages'),
  open: panelOpen,
})
// ChatCard knows what it would share (hidden turns are not).
const canShare = computed(() => !!card.value?.canShare())
function shareFromPanel() {
  panelOpen.value = false
  card.value?.startShare()
}
function saveFromPanel() {
  panelOpen.value = false
  openSave()
}
function openFromPanel(item: SessionResource) {
  panelOpen.value = false
  resources.open(item)
}
// The menu's settings entry and the panel's 管理 open the page of what is in use.
const entry = computed(() =>
  settingsEntry({
    mode: mode.value,
    agent: activeSaved.value,
    model: draft.value.model,
    models: models.value,
  })
)
const openSettings = () => emit('open-settings', entry.value.section, ...entry.value.sub)
function manageFromPanel() {
  panelOpen.value = false
  openSettings()
}
</script>
<template>
  <div class="session-host">
    <div
      ref="surface"
      class="conversation-map-host"
      :class="{ 'has-map': mapOpen, 'composer-hidden': !composerVisible }"
    >
      <ChatCard
        ref="card"
        :interaction-blocked="mapOpen"
        :session-id="props.conversation?.sessionId"
        v-bind="{
          ...props,
          conversation: undefined,
          configurationActive: undefined,
          connected: undefined,
          ...$attrs,
        }"
        :send-disabled="blocked"
        :conversation-title="conversationTitle || '新对话'"
        :pending-avatars="pendingAvatars"
        :usage="usage"
        :route="draftRoute"
        :route-checking="routeChecking"
        :composer-placeholder="composerImage.placeholder.value"
        :composer-limits="composerImage.limits.value"
        :active-model="draft.model"
        :active-mode="mode"
        :header-notice="headerNotice"
        @draft="handleDraft"
        @attachments-count="composerImage.attachmentCount.value = $event"
        @send="send"
        @regenerate="regenerate"
        @continue="continueRun"
        @open-settings="emit('open-settings', $event)"
        @edit-message="edit"
        @switch-branch="emit('switch-branch', $event)"
        @stop="emit('stop')"
        @back="emit('back')"
      >
        <template #header-actions>
          <SubagentParentLink :conversation="conversation" />
          <button
            v-if="conversationId && (messages.length || tree.nodes.length)"
            data-map-toggle
            class="header-chip conversation-map-toggle"
            :disabled="mapLoading"
            :aria-expanded="mapTarget"
            :aria-label="mapTarget ? '返回对话' : '会话地图'"
            :title="mapError || '会话地图'"
            @click="toggleMap"
          >
            <Loader2 v-if="mapLoading" class="h-4 w-4 animate-spin" /><MapPinned
              v-else
              class="h-4 w-4"
            />
            <!-- Icon only, like the buttons beside it; words only for the way back. -->
            <span v-if="mapTarget">返回对话</span>
          </button>
          <SessionCapsule
            :conversation-id="conversationId"
            :running="resources.running.value.length"
            :open="panelOpen"
            @click.stop="panelOpen = !panelOpen"
          />
        </template>
        <template #overlay>
          <component
            :is="MapView"
            v-if="MapView"
            :key="mapVersion"
            ref="map"
            :nodes="tree.nodes"
            :retry-disabled="!canSend()"
            :active-id="mapActiveId"
            :active-message-id="mapActiveMessageId"
            :live-text="mapLiveText"
            @visibility="mapOpen = $event"
            @target="setMapTarget"
            @composer="composerVisible = $event"
            @prepare="prepareMap"
            @closed="mapClosed"
          />
        </template>
        <template #empty-state>
          <p class="text-display text-ink">
            {{ mode === 'agent' ? '有什么想完成的？' : '和当前模型聊聊' }}
          </p>
          <p class="mt-3 text-base text-ink-2">
            {{ mode === 'agent' ? '直接开始，需要时再调整能力。' : '只对话，不调用工具。' }}
          </p>
        </template>
        <template #empty-watermark>
          <component :is="mode === 'agent' ? AgentSymbol : MessageSquare" />
        </template>
        <template #composer-toolbar="{ upload }">
          <div class="flex items-center min-w-0 gap-1">
            <!-- One gap across the row, as when the model pill sat inside the controls. -->
            <div class="flex items-center min-w-0 gap-1">
              <!-- Outside the disabled fieldset: the veil's retry must stay clickable. -->
              <ComposerResponder
                :model="draft.model"
                :active-id="activeId"
                :current-name="currentName"
                :mode="mode"
                :modified="modified"
                :models="models"
                :instances="instances"
                :state="responderState"
                :settings-label="entry.label"
                @update:model="setField('model', $event)"
                @mode-change="handleModeChange"
                @select="handleSelect"
                @save="openSave"
                @reset="resetCurrent"
                @open-settings="openSettings"
                @retry="retryConfiguration"
              />
              <fieldset class="contents" :disabled="!ready">
                <ThinkingControl
                  v-if="composerImage.showThinking.value"
                  v-model:open="thinkingOpen"
                  :model-value="draft.thinking"
                  :supported="supportedThinking"
                  :model-name="composerImage.activeModel.value?.name"
                  @update:model-value="setField('thinking', $event)"
                />
                <ImageParamsControl
                  v-if="
                    composerImage.showImageParams.value && composerImage.imageCapabilities.value
                  "
                  v-model="currentImageParams"
                  v-model:open="imageParamsOpen"
                  :capabilities="composerImage.imageCapabilities.value"
                  :model-name="composerImage.activeModel.value?.name"
                />
              </fieldset>
            </div>
            <button
              class="p-1.5 rounded-md text-ink-2 hover:text-ink disabled:opacity-40"
              aria-label="上传图片"
              :title="composerImage.maxImages.value === 0 ? '当前模型不支持上传图片' : '上传图片'"
              :disabled="isRunning || isStreaming || composerImage.maxImages.value === 0"
              @click="upload"
            >
              <ImagePlus :size="16" />
            </button>
          </div>
        </template>
      </ChatCard>
    </div>
    <SessionPanel
      :draft="draft"
      :layout="preferences.sessionPanelLayout"
      :usage="usage"
      :can-compact="canCompact"
      :compacting="compacting"
      :running="resources.running.value"
      :ended="resources.ended.value"
      :monitors="resources.monitors.value"
      :can-share="canShare"
      :open="panelOpen"
      :conversation-id="conversationId"
      :mode="mode"
      :tools="tools"
      :skills="skills"
      :image-models="composerImage.imageModels.value"
      :selected-image-model="effectiveImageModel"
      :manage-label="entry.short"
      @close="panelOpen = false"
      @share="shareFromPanel"
      @save="saveFromPanel"
      @manage="manageFromPanel"
      @compact="compactContext(true)"
      @stop="resources.stop"
      @cancel-monitor="resources.cancelMonitor"
      @open="openFromPanel"
      @update-tools="setField('tools', $event)"
      @update-skills="setField('skills', $event)"
      @select-image-model="setImageModel"
    />
  </div>
  <component
    :is="SaveAgentDialog"
    v-if="SaveAgentDialog"
    ref="saveDialog"
    :target-deleted="saveTargetDeleted"
    :models="models"
    :tools="tools"
    :saving="saving"
    :error="saveError"
    @save="saveCurrent"
    @close="saveSnapshot = null"
  />
</template>

<style scoped src="./conversationMapHost.css"></style>

<style scoped>
.session-host {
  position: relative;
  display: flex;
  width: 100%;
  height: 100%;
  min-height: 0;
}
.session-host > .conversation-map-host {
  flex: 1;
  min-width: 0;
}
.conversation-map-toggle {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  border-radius: 22px;
  min-width: 44px;
  height: 44px;
  padding: 0 12px;
  font-size: 12px;
}
.conversation-map-toggle:hover {
  color: hsl(var(--primary));
  background: var(--accent-fill-1);
}

.conversation-map-toggle:disabled {
  opacity: 0.45;
}
@media (max-width: 600px) {
  .conversation-map-toggle {
    padding: 0 8px;
  }
  .conversation-map-toggle span {
    display: none;
  }
}
</style>
