import { useAgentStore } from '@/features/agent/stores/agentStore'
import { useModelCatalogStore } from '@/features/provider/stores/modelCatalogStore'
import { machineMountHooks } from '@/features/chat/composables/machineMountHooks'
import { DEMO_CONVERSATION_ID, isEphemeralConversationId } from '@/shared/utils/conversationId'
import { randomUUID } from '@/shared/utils/randomUUID'
import { runActorName } from '@/features/chat/utils/runActorName'
import type { ConversationTreeTarget } from '@/features/chat/utils/conversationTree'
import { serializeChatSettings } from '@/features/agent/serializeChatSettings'
import type { RuntimeAgentConfig, ChatRunSettings, WorkMode } from '@/features/agent/types'
import { reactive, watch, onScopeDispose } from 'vue'
import { storeToRefs } from 'pinia'
import {
  streamChatMessage,
  streamSessionEvents,
  fetchBranchLeaf,
  setSessionPinned,
  deleteSession,
  fetchSessionMessages,
  fetchPendingQuestions,
  cancelRun,
  cancelRunAdmission,
} from '@/features/chat/api/chatApi'
import { useChatStore } from '@/features/chat/stores/chatStore'
import type {
  ContinueOptions,
  Conversation,
  ImageAttachment,
  LocalRunTiming,
  Message,
  ToolCallState,
  User,
} from '@/features/chat/types'
import { mapSessionMessages, markContextStart } from '@/features/chat/mappers/sessionMappers'
import { reconcileMessageList, sameValue } from '../utils/reconcileMessages'
import { fetchActivity, setConversationRead } from '@/features/chat/api/activityApi'
import { readFollowedEntries, writeFollowedEntries } from '@/features/chat/followedEntriesStorage'
import {
  readLastConversationMessages,
  writeLastConversationMessages,
} from '@/features/chat/lastConversationCache'
import { applyAskUserState, parseAskUserEvent } from '@/features/chat/mappers/displayMetadata'
import { forgetSettledQuestion } from '@/features/chat/questionRecoveryStorage'
import { announceQuestion } from '@/features/chat/attentionNotification'
import { normalizeApiError, isApiClientError } from '@/shared/api/errors'
import { sleep } from '@/shared/api/request'
import { MAX_RECONNECT_DELAY_MS } from './useConversationActivity'
import {
  readConversationListCache,
  writeConversationListCache,
} from '@/features/chat/conversationListCache'
import { debounce } from '@/shared/lib/debounce'
import { extractConversationAvatars } from '@/features/chat/utils/responders'
import { lastTextPreview, previewMessage } from '@/features/chat/utils/conversationPreview'
import type { ActivityRun, AgUiEvent, RunAgentInput } from '@/shared/types'
import { attachRunStop } from '@/features/chat/utils/runStop'
import {
  createAgUiStreamHandler,
  type StreamHandler,
} from '@/features/chat/composables/agUiStreamHandler'
import {
  createStreamCursor,
  cursorSignature,
  hasCursorGap,
  hasLiveBacklog,
  nextResumeFrom,
  recordStreamCursor,
  resetStreamCursor,
  type ResumeFrom,
} from '@/features/chat/composables/streamCursor'
import { useSessionInbox } from '@/features/chat/composables/sessionInbox'
import type { ThinkingLevel } from '@/features/agent/thinking'

export type { Conversation, ImageAttachment, Message, ToolCallState, User }

const isAbortLikeError = (error: unknown): boolean => {
  if (error instanceof Error && error.name === 'AbortError') {
    return true
  }
  return isApiClientError(error) && error.kind === 'abort'
}

// A dropped stream worth reconnecting: not a user abort, not a definitive server reply.
const isRetryableDrop = (error: unknown): boolean =>
  !isAbortLikeError(error) && (isApiClientError(error) ? error.retryable : true)

// A history load: `loaded` shows the authoritative list (a skipped load counts);
// `unreachable` failed in transport, a retry may succeed; `discarded` does not apply
// (superseded, the entry deleted or refused), a retry changes nothing.
type HistoryLoad = 'loaded' | 'unreachable' | 'discarded'

const runPhase = (stepName: string, active: boolean): LocalRunTiming['phase'] =>
  active && stepName === 'context_compaction' ? 'compacting' : undefined

// Resolves after ms, or as soon as signal aborts (so a stale reconnect loop exits
// immediately when the user leaves instead of finalizing late over a newer stream),
// or as soon as the browser is back online: the next attempt need not wait it out.
const reconnectDelay = (ms: number, signal: AbortSignal) => sleep(ms, signal).catch(() => {})

// Mock 对话内容 - 用于展示思考、Markdown 和 tool call 渲染能力
const MARKDOWN_DEMO_CONTENT = `# 前端展示能力综合演示

这个默认会话把思考过程、Markdown 渲染和当前已有的 tool call 展示放在同一个 session 里，方便一次性检查聊天页的主要展示能力。

---

## 1. 基础文本格式

这是普通文本。**这是粗体**，*这是斜体*，***这是粗斜体***。

~~这是删除线文本~~，这是\`行内代码\`。

> 这是一段引用文字。
> 引用可以有多行。

---

## 2. 列表

### 无序列表
- 苹果
- 香蕉
  - 小香蕉
  - 大香蕉
- 橙子

### 有序列表
1. 第一步：准备材料
2. 第二步：开始制作
3. 第三步：完成

---

## 3. 代码块

\`\`\`javascript
function quickSort(arr) {
  if (arr.length <= 1) return arr;
  const pivot = arr[Math.floor(arr.length / 2)];
  const left = arr.filter(x => x < pivot);
  const middle = arr.filter(x => x === pivot);
  const right = arr.filter(x => x > pivot);
  return [...quickSort(left), ...middle, ...quickSort(right)];
}
\`\`\`

---

## 4. 表格

| 功能 | 状态 | 优先级 |
|:-----|:----:|-------:|
| 代码高亮 | ✅ 完成 | 高 |
| Mermaid 图表 | ✅ 完成 | 高 |

---

## 5. Mermaid 图表

\`\`\`mermaid
flowchart TD
    A[开始] --> B{用户登录?}
    B -->|是| C[显示主页]
    B -->|否| D[显示登录页]
    C --> E[结束]
\`\`\`

**演示完毕！**`

const REASONING_DEMO_THINKING = `用户想检查前端默认展示会话，我先把可见能力拆开确认。

**需求拆解：**
- 默认展示会话从两个合并成一个
- 这个会话必须同时覆盖思考区和 Markdown 正文
- 当前已有的友好 tool call 类型都要能直接看到

**数据约束：**
- assistant 消息可以同时携带 content、reasoning_content 和 tool_calls
- 演示会话不需要后端 session id
- tool call 只要提供已完成的 args/result，就能走现有渲染路径`

const DEMO_TOOL_CALLS: ToolCallState[] = [
  {
    id: 'demo-tool-todo',
    name: 'TodoWrite',
    args: {
      todos: [
        { content: '确认默认展示会话入口', status: 'completed' },
        { content: '合并思考和 Markdown 演示', status: 'completed' },
        { content: '补齐所有 tool call 样例', status: 'in_progress' },
      ],
    },
    status: 'done',
    result: '计划已更新',
  },
  {
    id: 'demo-tool-exec',
    name: 'exec_command',
    args: {
      cmd: 'bun run test -- src/components/chat/toolCallFriendly.test.ts',
      workdir: '/workspace/eino-flow-ui',
    },
    status: 'done',
    result:
      'Wall time: 2.4180 seconds\nProcess exited with code 0\nOutput:\nsrc/components/chat/toolCallFriendly.test.ts passed\nsrc/components/chat/MessageBubble.layout.test.ts passed\n7 tests passed\n',
  },
  {
    id: 'demo-tool-read',
    name: 'Read',
    args: {
      file_path: '/workspace/src/components/chat/toolCallFriendly.ts',
      offset: 120,
      limit: 4,
    },
    status: 'done',
    result: JSON.stringify({
      type: 'text',
      file_path: '/workspace/src/components/chat/toolCallFriendly.ts',
      content:
        '120\tfunction normalizeGrepMode(value: string): FriendlyGrepMode {\n' +
        "121\t  if (value === 'content' || value === 'count') return value\n" +
        "122\t  return 'files_with_matches'\n" +
        '123\t}',
      num_lines: 4,
      start_line: 120,
      total_lines: 389,
    }),
  },
  {
    id: 'demo-tool-write',
    name: 'Write',
    args: {
      file_path: '/workspace/src/components/chat/ToolCallWriteView.vue',
      content:
        '<script setup lang="ts">\n' +
        "import type { FriendlyWriteView } from './toolCallFriendly'\n" +
        '</script>\n',
    },
    status: 'done',
    result: 'Created ToolCallWriteView.vue',
  },
  {
    id: 'demo-tool-edit',
    name: 'Edit',
    args: {
      file_path: '/workspace/src/components/chat/ToolCallBubble.vue',
      line_number: 246,
      old_string: '<Search v-else class="h-3 w-3 shrink-0 text-primary" />',
      new_string: '<PencilLine v-else class="h-3 w-3 shrink-0 text-primary" />',
    },
    status: 'done',
    result: 'Applied 1 edit to ToolCallBubble.vue',
  },
  {
    id: 'demo-tool-multiedit',
    name: 'MultiEdit',
    args: {
      file_path: '/workspace/src/components/chat/MessageBubble.vue',
      edits: [
        {
          line_number: 72,
          old_string: 'const readView = computed(() => null)',
          new_string:
            'const readView = computed(() => null)\nconst editView = computed(() => null)',
        },
        {
          line_number: 246,
          old_string: '<Search v-else />',
          new_string: '<PencilLine v-else />',
          replace_all: true,
        },
      ],
    },
    status: 'done',
    result: 'Applied 2 edits to MessageBubble.vue',
  },
  {
    id: 'demo-tool-grep',
    name: 'Grep',
    args: {
      pattern: 'friendlyView',
      path: 'src/components/chat',
      glob: '*.{ts,vue}',
      output_mode: 'content',
      context: 2,
      head_limit: 20,
    },
    status: 'done',
    result: JSON.stringify({
      mode: 'content',
      numFiles: 2,
      numLines: 6,
      filenames: [
        'src/components/chat/ToolCallBubble.vue',
        'src/components/chat/toolCallFriendly.ts',
      ],
      content:
        'src/components/chat/ToolCallBubble.vue-52-const parsedArgs = computed(() => parseToolPayload(props.toolCall.args))\n' +
        'src/components/chat/ToolCallBubble.vue:54:const friendlyView = computed(() =>\n' +
        'src/components/chat/ToolCallBubble.vue-55-  buildFriendlyToolView(props.toolCall.name, parsedArgs.value, parsedResult.value)\n' +
        '--\n' +
        'src/components/chat/toolCallFriendly.ts:1296:export function buildFriendlyToolView(\n' +
        'src/components/chat/toolCallFriendly.ts-1304-  if (isTodoWriteTool(toolName)) {',
      appliedLimit: 20,
    }),
  },
  {
    id: 'demo-tool-glob',
    name: 'Glob',
    args: {
      pattern: 'src/components/chat/**/*.vue',
      path: '/workspace',
    },
    status: 'done',
    result: JSON.stringify({
      files: [
        'src/components/chat/ToolCallBubble.vue',
        'src/components/chat/ToolCallGrepView.vue',
        'src/components/chat/ToolCallGlobView.vue',
      ],
      numFiles: 3,
    }),
  },
  {
    id: 'demo-tool-ls',
    name: 'LS',
    args: {
      path: '/workspace/src/components/chat',
      ignore: ['node_modules', 'dist'],
    },
    status: 'done',
    result: JSON.stringify({
      entries: [
        { name: 'messageBubble', path: 'messageBubble/', type: 'directory' },
        { name: 'ToolCallBubble.vue', path: 'ToolCallBubble.vue', type: 'file' },
        { name: 'ToolCallWebFetchView.vue', path: 'ToolCallWebFetchView.vue', type: 'file' },
      ],
      entryCount: 3,
    }),
  },
  {
    id: 'demo-tool-webfetch',
    name: 'WebFetch',
    args: {
      url: 'https://www.cloudwego.io/docs/eino/',
    },
    status: 'done',
    result:
      'Eino is a Go framework for building LLM applications, with composable components and graph orchestration.',
    meta: {
      webFetch: {
        title: 'CloudWeGo Eino',
        url: 'https://www.cloudwego.io/docs/eino/',
        host: 'www.cloudwego.io',
        favicon: 'https://www.cloudwego.io/favicons/favicon-16x16.png',
      },
    },
  },
  {
    id: 'demo-tool-websearch',
    name: 'WebSearch',
    args: {
      query: 'Eino framework docs',
      allowed_domains: ['cloudwego.io'],
    },
    status: 'done',
    result:
      'Web search results for query: "Eino framework docs"\n\n' +
      'Links: [{"title":"Eino overview","url":"https://www.cloudwego.io/docs/eino/","snippet":"Eino is a Go framework for building LLM applications."},{"title":"Eino quick start","url":"https://www.cloudwego.io/docs/eino/getting_started/quick_start/","snippet":"Build your first Eino graph and run it locally."}]\n\n' +
      'REMINDER: You MUST include the sources above in your response to the user using markdown hyperlinks.',
  },
]

// 本地演示数据
const LOCAL_DEMO_CONVERSATIONS: Conversation[] = [
  {
    id: DEMO_CONVERSATION_ID,
    title: '前端展示综合演示',
    updatedAt: Date.now() - 500,
    unreadCount: 0,
    avatars: [{ type: 'model', id: 'Claude-3.5-Sonnet' }],
  },
]

// Re-exported for existing callers; the definition is shared so other features
// can use it without importing chat.
export { isEphemeralConversationId }

const LOCAL_DEMO_MESSAGES: Record<string, Message[]> = {
  [DEMO_CONVERSATION_ID]: [
    {
      id: 'demo-user-1',
      conversationId: DEMO_CONVERSATION_ID,
      role: 'user',
      content: '请展示思考过程、Markdown 渲染和所有已有 tool call 的前端效果',
      timestamp: Date.now() - 30000,
      status: 'sent',
    },
    ...DEMO_TOOL_CALLS.map<Message>((toolCall, index) => ({
      id: `demo-tool-message-${toolCall.id}`,
      conversationId: DEMO_CONVERSATION_ID,
      role: 'assistant',
      content: '',
      ...(index === 0
        ? {
            reasoning_content: REASONING_DEMO_THINKING,
            reasoningStatus: 'done' as const,
          }
        : {}),
      timestamp: Date.now() - (29000 - index),
      status: 'sent',
      model: 'Claude-3.5-Sonnet',
      tool_calls: [{ ...toolCall }],
    })),
    {
      id: 'demo-assistant-1',
      conversationId: DEMO_CONVERSATION_ID,
      role: 'assistant',
      content: MARKDOWN_DEMO_CONTENT,
      timestamp: Date.now() - 28000,
      status: 'sent',
      model: 'Claude-3.5-Sonnet',
    },
  ],
}

const createLocalDemoConversations = (): Conversation[] =>
  LOCAL_DEMO_CONVERSATIONS.map((conversation) => ({ ...conversation }))

const createLocalDemoMessages = (): Record<string, Message[]> =>
  Object.fromEntries(
    Object.entries(LOCAL_DEMO_MESSAGES).map(([conversationId, messageList]) => [
      conversationId,
      messageList.map((message) => ({
        ...message,
        images: message.images ? [...message.images] : undefined,
        attachments: message.attachments?.map((attachment) => ({ ...attachment })),
        tool_calls: message.tool_calls?.map((toolCall) => ({ ...toolCall })),
      })),
    ])
  )

const currentUser: User = {
  id: 'u1',
  name: 'Me',
  avatar: 'https://api.dicebear.com/7.x/avataaars/svg?seed=Felix',
}

// Seed the list from the last-known backend sessions so a cold start renders the
// real list instantly instead of flashing empty until the network responds.
const seedConversationsFromCache = (): Conversation[] => {
  const cached = readConversationListCache()
  return cached ? [...cached, ...createLocalDemoConversations()] : []
}

export function useChat() {
  const chatStore = useChatStore()
  const agentStore = useAgentStore()
  const modelCatalogStore = useModelCatalogStore()
  // A run carries machineId only when the mount chip changed since the last
  // load/send, or for a new conversation, its owner's default; omitted means
  // "keep the conversation's current mount".
  const withMachineMount = (id: string, isNew = false): Pick<RunAgentInput, 'machineId'> => {
    const machineId = machineMountHooks()?.pendingMount(id, isNew)
    return machineId === undefined ? {} : { machineId }
  }
  const actorName = (actor: Pick<Message, 'mode' | 'agent' | 'agent_name' | 'model'>) =>
    runActorName(actor, agentStore.agents, modelCatalogStore.models)
  const mapAnchors = chatStore.continuationAnchors
  // A map can show a historical path, and the branch it is on, over an entry's
  // own message list without mutating its canonical session or instructions hash.
  const messageViews = reactive<Record<string, { messages: Message[]; sessionId: string }>>({})
  const needsHistoryReload = new Set<string>()
  let selectVersion = 0
  const {
    conversations,
    activities,
    messages,
    activeConversationId,
    isLoadingSessions,
    isLoadingMessages,
    isStreaming,
  } = storeToRefs(chatStore)
  const inbox = useSessionInbox()
  const refreshInbox = () => {
    const id = activeConversationId.value
    if (id && !isEphemeralConversationId(id) && !LOCAL_DEMO_MESSAGES[id]) void inbox.reconcile(id)
  }
  watch(activeConversationId, refreshInbox, { immediate: true })
  watch(
    () =>
      activeConversationId.value
        ? chatStore.activities[activeConversationId.value]?.version
        : undefined,
    refreshInbox
  )
  if (typeof window !== 'undefined') {
    window.addEventListener('online', refreshInbox)
    window.addEventListener('focus', refreshInbox)
    onScopeDispose(() => {
      window.removeEventListener('online', refreshInbox)
      window.removeEventListener('focus', refreshInbox)
    }, true)
  }

  // Seed the conversation list from cache (stale-while-revalidate) so a cold start
  // shows the real list immediately; loadSessions then revalidates against the backend.
  const seededConversations = seedConversationsFromCache()
  chatStore.hydrate(
    seededConversations.length ? seededConversations : createLocalDemoConversations(),
    createLocalDemoMessages()
  )

  // Mirror every backend-session change back to the cache so the next load starts warm.
  // Debounced + deep so all mutations (title/lastMessage/reorder) funnel through one place.
  const persistConversations = debounce((next: Conversation[]) => {
    writeConversationListCache(next)
  }, 300)
  watch(conversations, persistConversations, { deep: true })
  // Cancel any queued write on teardown so a logout (which clears the cache) can't be
  // undone by a pending debounce firing afterwards and re-seeding the next user's list.
  // failSilently: useChat runs inside component setup in production, but several
  // unit tests call it bare (no active scope) — don't warn there.
  onScopeDispose(() => persistConversations.cancel(), true)

  // Resume probes per entry: each entry follows its own run.
  const resumeControllers = new Map<string, AbortController>()
  const cancelResume = (id: string) => {
    resumeControllers.get(id)?.abort()
    resumeControllers.delete(id)
  }
  // A stream replaced by a newer one of the same entry: its abort is not an error.
  const detachedStreams = new WeakSet<AbortSignal>()

  const deletedConversationIds = chatStore.deletedConversationIds
  let disposed = false
  onScopeDispose(() => {
    disposed = true
    for (const controller of resumeControllers.values()) controller.abort()
    resumeControllers.clear()
  }, true)
  const pinConversation = (id: string, pinned: boolean) =>
    chatStore.pinEntry(id, pinned, () => setSessionPinned(id, pinned))

  const markConversationRead = async (id: string, read: boolean) => {
    const version = chatStore.activities[id]?.version
    const upTo = chatStore.activities[id]?.read_up_to ?? 0
    await setConversationRead(id, read, upTo)
    if (chatStore.activities[id]?.version === version) chatStore.setEntryRead(id, read)
  }

  // Opening an entry reads one the user marked unread.
  const readOpened = async (id: string) => {
    if (!chatStore.activities[id]?.marked_unread) return
    try {
      await markConversationRead(id, true)
    } catch (error) {
      console.warn(`Failed to mark conversation ${id} read:`, error)
    }
  }

  // Deleting an entry removes only that branch; the server stops its run.
  const deleteConversation = async (id: string) => {
    await deleteSession(id)
    cancelResume(id)
    delete messageViews[id]
    needsHistoryReload.delete(id)
    chatStore.removeConversation(id)
    // Persist immediately so a reload cannot resurrect the deleted row from cache.
    persistConversations.cancel()
    writeConversationListCache(conversations.value)
  }

  // 从后端加载条目列表：一次 activity 快照，按树带出全部条目。它与 activity feed 走同一条
  // 合并路径（按树版本单调），所以 feed 里更新的数据不会被这次较旧的响应覆盖。
  // Entries followed before a reload are followed again once the list shows they
  // still run; the open one is resumed by opening it.
  const followAgain = new Set(readFollowedEntries())
  watch(
    () => chatStore.streamingIds.filter((id) => !isEphemeralConversationId(id)),
    (ids) => writeFollowedEntries([...new Set([...ids, ...followAgain])])
  )
  const resumeFollowed = () => {
    const ids = [...followAgain]
    followAgain.clear()
    for (const id of ids) {
      if (!chatStore.activities[id]?.running || id === activeConversationId.value) continue
      void loadSessionMessages(id, { force: true }).then((load) => {
        if (load === 'loaded') void resumeSessionStream(id)
      })
    }
  }

  // The account's activity snapshot in flight, if any: an entry opened before it lands
  // learns from it whether its run may be going (see selectConversation).
  let activitySnapshot: Promise<unknown> = Promise.resolve()
  const loadSessions = async () => {
    isLoadingSessions.value = true
    const base = chatStore.treeVersions()
    try {
      const applied = fetchActivity().then((snapshot) => chatStore.applySnapshot(snapshot, base))
      activitySnapshot = applied.catch(() => {})
      await applied
      resumeFollowed()
      const demos = new Set(LOCAL_DEMO_CONVERSATIONS.map((d) => d.id))
      const remote = conversations.value.filter((c) => !demos.has(c.id))
      remote.sort((a, b) => b.updatedAt - a.updatedAt)
      conversations.value = [...remote, ...createLocalDemoConversations()]
      // One opened by the URL (a cold start, a link) was selected before its activity was known.
      if (activeConversationId.value) void readOpened(activeConversationId.value)
    } catch (error) {
      console.error('Failed to load sessions:', error)
    } finally {
      isLoadingSessions.value = false
    }
  }

  const historyVersions = new Map<string, number>()
  // Run state (read before the request) of the active entry's last applied load; one slot, so a cached entry left behind refetches.
  let activitySignature = ''
  const runSignature = (id: string, run?: ActivityRun) =>
    run ? `${id}:${run.run_id}:${run.status}:${run.session_id}` : ''
  // Loads overlap (opening a conversation also syncs its latest run). Loading lasts
  // until the last one settles: a superseded load must not end it while the newer
  // one is still out, or its history lands as freshly arrived messages. Only the
  // open entry's loads show: a background entry reloading must not flash its spinner.
  const historyLoadsInFlight = new Map<string, number>()
  const showHistoryLoading = () => {
    const id = activeConversationId.value
    isLoadingMessages.value = !!id && (historyLoadsInFlight.get(id) ?? 0) > 0
  }
  watch(activeConversationId, showHistoryLoading)
  const countHistoryLoad = (id: string, delta: number) => {
    const count = (historyLoadsInFlight.get(id) ?? 0) + delta
    if (count > 0) historyLoadsInFlight.set(id, count)
    else historyLoadsInFlight.delete(id)
    showHistoryLoading()
  }

  // 从后端加载指定会话的消息。
  const loadSessionMessages = async (
    conversationId: string,
    opts: {
      force?: boolean
      sessionId?: string
      isCurrent?: () => boolean
      streamSignal?: AbortSignal
    } = {}
  ): Promise<HistoryLoad> => {
    // 找到对应的 conversation 获取 sessionId
    const conv = conversations.value.find((c) => c.id === conversationId)
    const sessionId = opts.sessionId || conv?.sessionId || conversationId

    // 跳过本地会话、演示会话、或无 sessionId 的会话。A provisional branch entry has
    // nothing on the server until its run starts: the branch it stands on is not it.
    if (
      !sessionId ||
      LOCAL_DEMO_MESSAGES[conversationId] ||
      isEphemeralConversationId(conversationId)
    )
      return 'loaded'

    // 如果已经加载过，不再重复加载
    const existingMessages = messages.value[conversationId]
    if (!opts.force && existingMessages && existingMessages.length > 0) return 'loaded'

    // The entry's stream owns its in-progress content; a DB snapshot cannot replace it.
    const ownsSnapshot = () =>
      !chatStore.isConversationStreaming(conversationId) ||
      chatStore.streamSignal(conversationId) === opts.streamSignal
    if (!ownsSnapshot()) return 'discarded'
    const streamVersion = chatStore.getConversationStreamVersion(conversationId)
    const version = (historyVersions.get(conversationId) ?? 0) + 1
    historyVersions.set(conversationId, version)
    const selectedSession = conv?.sessionId
    const signature = runSignature(conversationId, chatStore.activities[conversationId]?.latest_run)
    const isCurrent = () =>
      !disposed &&
      historyVersions.get(conversationId) === version &&
      !deletedConversationIds.has(conversationId) &&
      ownsSnapshot() &&
      !opts.streamSignal?.aborted &&
      chatStore.getConversationStreamVersion(conversationId) === streamVersion &&
      conv?.sessionId === selectedSession &&
      (opts.isCurrent?.() ?? true)
    // A stream catching up on its own run (a resync after a gap) is no history load:
    // its new rows enter as the run's, with the replay batch, not as hydrated history.
    const hydrating = !opts.streamSignal
    if (hydrating) countHistoryLoad(conversationId, 1)
    try {
      const response = await fetchSessionMessages(sessionId)
      if (!isCurrent()) return 'discarded'
      needsHistoryReload.delete(conversationId)
      if (response.tree_id) {
        chatStore.recordBranchTree(conversationId, response.tree_id)
        if (sessionId !== conversationId) chatStore.recordBranchTree(sessionId, response.tree_id)
        const currentConv = conv ?? conversations.value.find((c) => c.id === conversationId)
        if (currentConv) currentConv.treeId = response.tree_id
      }
      chatStore.setInstructionsHash(conversationId, response.instructions_hash || undefined)
      inbox.settleFromHistory(conversationId, response.messages)
      void inbox.reconcile(conversationId)
      const loaded = mapSessionMessages(response.messages, conversationId)
      markContextStart(loaded, response.context_start)
      // A question in history carries its stored outcome. Read here, not from what the
      // reconcile changes: a reload equal to the shown list changes nothing.
      for (const tc of loaded.flatMap((m) => m.tool_calls ?? []))
        forgetSettledQuestion(conversationId, tc.id, tc.meta?.askUser?.status)
      // A historical view is independent from the canonical reload. Keep its
      // anchor until the user explicitly returns to the current branch.
      if (!messageViews[conversationId]) mapAnchors.delete(conversationId)
      // Reconcile against what's already displayed so unchanged bubbles keep their DOM
      // node (no remount → no markdown re-parse / scroll jump). A force-refresh of the
      // same DB state becomes a no-op diff instead of a full-list flash.
      messages.value[conversationId] = reconcileMessageList(
        messages.value[conversationId] || [],
        loaded,
        sessionId
      )
      if (activeConversationId.value === conversationId) activitySignature = signature
      // While a run streams here the feed's last run is an earlier one.
      if (!chatStore.isConversationStreaming(conversationId))
        attachRunStop(
          messages.value[conversationId]!,
          chatStore.activities[conversationId]?.latest_run,
          sessionId,
          conversationId
        )
      if (conv) {
        // The requested branch, even when its own messages are still empty.
        conv.sessionId = sessionId
        // The kept error follows the branch the reload resolved to.
        const kept = messages.value[conversationId]?.at(-1)?.runError
        if (kept) kept.sessionId = conv.sessionId
        const avatars = extractConversationAvatars(loaded)
        if (!sameValue(conv.avatars, avatars)) conv.avatars = avatars
      }
      // What a cold start reopens shows from here before its own history load returns.
      if (activeConversationId.value === conversationId)
        writeLastConversationMessages(conversationId, sessionId, loaded)
      return 'loaded'
    } catch (error) {
      if (!isCurrent()) return 'discarded'
      console.error(`Failed to load messages for session ${sessionId}:`, error)
      if (isApiClientError(error) && error.kind === 'forbidden') {
        messages.value[conversationId] = [
          {
            id: `forbidden-${conversationId}`,
            conversationId,
            role: 'assistant',
            content: '',
            errorText: '无权访问该会话',
            timestamp: Date.now(),
            status: 'error',
          },
        ]
      } else if (isApiClientError(error) && error.status === 404 && sessionId === conversationId) {
        // The entry itself was deleted elsewhere: drop it as a delete here does. The open
        // one goes back to the list. (Only its own branch: a historical node's branch can
        // be deleted on its own.)
        delete messageViews[conversationId]
        needsHistoryReload.delete(conversationId)
        chatStore.removeConversation(conversationId)
      } else {
        // Keep what is displayed: a failed refresh must not blank the conversation.
        messages.value[conversationId] ??= []
      }
      const retryable = isRetryableDrop(error)
      if (retryable) needsHistoryReload.add(conversationId)
      else needsHistoryReload.delete(conversationId)
      return retryable ? 'unreachable' : 'discarded'
    } finally {
      if (hydrating) countHistoryLoad(conversationId, -1)
    }
  }

  // Binds a live error to the branch on screen so a history reload keeps it there only.
  // The first tag wins: a transport failure after RUN_ERROR stays settled.
  const tagRunError = (conversationId: string, message: Message, settled: boolean) => {
    const conv = conversations.value.find((c) => c.id === conversationId)
    message.runError ??= { sessionId: conv?.sessionId || conversationId, settled }
  }

  // A transport failure ends the turn but keeps what it produced. The first reason wins.
  const failMessage = (conversationId: string, message: Message, errorText: string) => {
    message.status = 'error'
    message.errorText ||= errorText
    tagRunError(conversationId, message, false)
  }

  // Follows one run's SSE stream across connection drops — shared by a live send and a
  // page-load resume, so both keep the screen continuous through an outage.
  const createRunFollower = (
    handler: StreamHandler,
    getConversationId: () => string,
    // The streaming request it follows for; null until one owns the run.
    getRequestId: () => number | null,
    onApply?: () => void
  ) => {
    // Resume cursor: opaque native "gen.offset" (Last-Event-ID, exclusive).
    const cursor = createStreamCursor()
    let bound = false
    let boundRunId: string | undefined
    let dbHoldsEarlierRounds = false
    const applyEvent = (event: AgUiEvent, id?: string) => {
      onApply?.()
      if (event.type === 'RUN_STARTED') {
        bound = true
        boundRunId ??= event.runId
        const requestId = getRequestId()
        if (requestId !== null && event.startedAt) {
          chatStore.setRunStartedAt(requestId, Date.parse(event.startedAt))
        }
        if (requestId !== null && boundRunId) chatStore.bindRunId(requestId, boundRunId)
      }
      handler.handleEvent(event)
      announceQuestion(getConversationId(), event, handler)
      // The server ends the stream only once the run is over; the feed says so later.
      if ((event.type === 'RUN_FINISHED' || event.type === 'RUN_ERROR') && boundRunId)
        chatStore.endRun(getConversationId(), boundRunId)
      recordStreamCursor(cursor, id)
    }

    const setReconnecting = (on: boolean) => {
      const requestId = getRequestId()
      if (requestId !== null) chatStore.setRunReconnecting(requestId, on)
    }

    let replayHold: symbol | undefined
    const holdReplay = () => {
      replayHold = chatStore.holdReplay(getConversationId())
    }
    const releaseReplay = () => {
      chatStore.releaseReplay(replayHold)
      replayHold = undefined
    }

    const resumeOnce = async (
      threadId: string,
      signal: AbortSignal,
      from: ResumeFrom,
      onOpen?: () => void
    ): Promise<'done' | 'gap' | 'ended'> => {
      const attempt = new AbortController()
      const abortAttempt = () => {
        handler.setStreamConnected(false)
        attempt.abort()
      }
      signal.addEventListener('abort', abortAttempt, { once: true })
      const replay = from === 'round'
      if (replay) dbHoldsEarlierRounds = true
      holdReplay()
      let gap = false
      let ended = false
      try {
        await streamSessionEvents(
          threadId,
          {
            onOpen: () => {
              handler.setStreamConnected(true)
              setReconnecting(false)
              void inbox.reconcile(getConversationId())
              onOpen?.()
            },
            onEvent: (event, id) => {
              // Abort cannot retract events already parsed from the same read.
              if (attempt.signal.aborted) return
              if (event.type === 'CUSTOM' && event.name === 'replay_end') {
                releaseReplay()
                return
              }
              if (event.type === 'RUN_STARTED') {
                if (boundRunId && event.runId && event.runId !== boundRunId) {
                  ended = true
                  attempt.abort()
                  return
                }
                const roundGap =
                  from === 'round' &&
                  !!event.roundAfter &&
                  !messages.value[getConversationId()]?.some(
                    (m) => (m.sourceMessageId ?? m.id) === event.roundAfter
                  )
                if (roundGap || hasCursorGap(bound, from, event)) {
                  gap = true
                  attempt.abort()
                  return
                }
                if (!hasLiveBacklog(event)) releaseReplay()
                if (bound) return
              }
              applyEvent(event, id)
            },
            onDone: () => {
              if (!attempt.signal.aborted) handler.handleDone()
            },
          },
          attempt.signal,
          from
        )
      } catch (err) {
        if (!gap && !ended) throw err
      } finally {
        handler.setStreamConnected(false)
        signal.removeEventListener('abort', abortAttempt)
        if (!gap) releaseReplay()
      }
      return gap ? 'gap' : ended ? 'ended' : 'done'
    }

    type ReconnectOutcome = 'reconnected' | 'reloaded' | 'aborted' | 'failed'

    const reconnect = async (threadId: string, signal: AbortSignal): Promise<ReconnectOutcome> => {
      setReconnecting(true)
      try {
        return await follow(threadId, signal)
      } finally {
        setReconnecting(false)
        releaseReplay()
      }
    }
    const follow = async (threadId: string, signal: AbortSignal): Promise<ReconnectOutcome> => {
      let failures = 0
      while (!signal.aborted) {
        const from = nextResumeFrom(cursor, dbHoldsEarlierRounds)
        const before = cursorSignature(cursor)
        try {
          const result = await resumeOnce(threadId, signal, from)
          if (result === 'done') return 'reconnected'
          if (result === 'ended') break
          const load = await loadSessionMessages(getConversationId(), {
            force: true,
            streamSignal: signal,
          })
          if (load !== 'loaded') {
            releaseReplay()
            throw new Error('DB resync after stream gap failed')
          }
          handler.resetForNewStream('')
          resetStreamCursor(cursor)
          dbHoldsEarlierRounds = true
        } catch (retryError) {
          if (isAbortLikeError(retryError)) {
            handler.settleTrouble(false)
            return 'aborted'
          }
          if (!isRetryableDrop(retryError)) break
          setReconnecting(true)
          failures = before === cursorSignature(cursor) ? failures + 1 : 1
          console.warn(`SSE reconnect attempt ${failures} failed:`, retryError)
          await reconnectDelay(Math.min(500 * 2 ** (failures - 1), MAX_RECONNECT_DELAY_MS), signal)
        }
      }
      if (signal.aborted) {
        handler.settleTrouble(false)
        return 'aborted'
      }
      // loadSessionMessages reconciles in place and keeps the displayed list when it
      // fails, so the screen never blanks.
      const load = await loadSessionMessages(getConversationId(), {
        force: true,
        streamSignal: signal,
      })
      // The run ended without its last events: it finished unless the feed says otherwise.
      const run = chatStore.activities[getConversationId()]?.latest_run
      const failed = !!run && ['failed', 'cancelled', 'interrupted'].includes(run.status)
      handler.settleTrouble(load === 'loaded' && !failed)
      return load === 'loaded' ? 'reloaded' : 'failed'
    }

    return { applyEvent, resumeOnce, reconnect }
  }

  // 尝试续接仍在运行的 SSE 流（页面刷新后恢复）
  // Follows the run an entry's branch is writing. Each entry follows its own: an
  // entry left for another keeps its stream, so returning to it shows it live.
  // Resolves true when the probe failed in transport before any stream opened: only
  // a retry can tell whether the run is still there.
  const resumeSessionStream = async (conversationId: string): Promise<boolean> => {
    const owned = () => chatStore.isConversationStreaming(conversationId)
    if (owned() || disposed || deletedConversationIds.has(conversationId)) return false
    // 取消这个条目之前的 resume 探测
    cancelResume(conversationId)
    if (LOCAL_DEMO_MESSAGES[conversationId]) return false

    // 使用本地 controller，仅在 onOpen（HTTP 200 收到）后才提升到 store，
    // 避免"正在探测是否有活跃流"时就把条目标成流式中导致停止按钮闪烁
    const controller = new AbortController()
    resumeControllers.set(conversationId, controller)
    let requestId: number | null = null
    const finalize = () => {
      if (requestId !== null) chatStore.completeStreamingRequest(requestId)
    }
    // A run known to be in progress shows as working while its stream is probed.
    const lastAssistant = () =>
      [...(messages.value[conversationId] ?? [])].reverse().find((m) => m.role === 'assistant')
    const probeTiming = chatStore.activities[conversationId]?.running
      ? chatStore.beginRunProbe(conversationId, actorName(lastAssistant() ?? {}))
      : null

    const finalizeConv = () => {
      const conv = conversations.value.find((c) => c.id === conversationId)
      if (!conv) return
      const list = messages.value[conversationId]
      if (handler.findMsg()) {
        conv.lastMessage = (list && lastTextPreview(list)) ?? conv.lastMessage
        conv.updatedAt = Date.now()
      }
      if (list) {
        conv.avatars = extractConversationAvatars(list)
      }
    }

    const handler = createAgUiStreamHandler({
      getConversationId: () => conversationId,
      messagesMap: messages,
      onRunError: (msg) => tagRunError(conversationId, msg, true),
      onInboxDelivered: (entry, msg) => inbox.onDelivered(conversationId, entry, msg),
      onInboxWithdrawn: (entries) => inbox.onWithdrawn(conversationId, entries),
      onMachineMount: (machineId) =>
        machineMountHooks()?.applyServerMount(conversationId, machineId),
      onContextState: (hash) => chatStore.setInstructionsHash(conversationId, hash),
      onStep: (stepName, active) => {
        if (requestId !== null) chatStore.setRunPhase(requestId, runPhase(stepName, active))
      },
      onRunStarted: () => {
        if (requestId !== null) {
          chatStore.setRunActorName(
            requestId,
            actorName({
              model: handler.state.streamModel,
              agent: handler.state.streamAgent,
              agent_name: handler.state.streamAgentName,
              mode: handler.state.streamMode,
            })
          )
        }
      },
      onRunComplete: () => {
        finalizeConv()
        finalize()
        // Swap the streamed bubbles for their persisted versions (DB ids power
        // edit/branch actions); reconcile keeps everything else in place.
        void loadSessionMessages(conversationId, { force: true })
      },
    })

    const follower = createRunFollower(
      handler,
      () => conversationId,
      () => requestId
    )
    const adopt = () => {
      // A round streamed again after a resync reopens the stream it already owns.
      if (requestId !== null) return
      if (controller.signal.aborted || owned()) {
        controller.abort()
        return
      }
      requestId = chatStore.adoptStreamingRequest(
        controller,
        conversationId,
        actorName(lastAssistant() ?? {}),
        probeTiming ?? undefined
      ).requestId
    }
    // Only a drop of a stream that did open is an outage to follow through; a failed
    // probe (no active run, network down on load) keeps the loaded history as-is.
    const follow = async () => {
      try {
        // The DB history was just loaded and holds every round before the one in
        // progress, so only that round is streamed — nothing is shown twice. A round
        // that ended after that read is not in it yet: read again, then stream.
        while (
          (await follower.resumeOnce(conversationId, controller.signal, 'round', adopt)) === 'gap'
        ) {
          const load = await loadSessionMessages(conversationId, {
            force: true,
            streamSignal: controller.signal,
          })
          if (load !== 'loaded') throw new Error('DB resync before the round failed')
        }
      } catch (err) {
        if (requestId === null || handler.state.runClosed || !isRetryableDrop(err)) throw err
        if ((await follower.reconnect(conversationId, controller.signal)) === 'failed') throw err
      }
    }

    let unopened = false
    try {
      await follow()
    } catch (err) {
      unopened = requestId === null && isRetryableDrop(err)
      // abort 由这个条目的新请求或删除触发，新的流会接管消息，跳过清理
      if (!isAbortLikeError(err)) {
        console.warn('resumeSessionStream: no active run or network error', err)
        const list = messages.value[conversationId]
        if (list) {
          for (let i = list.length - 1; i >= 0; i--) {
            const m = list[i]!
            if (m.role !== 'assistant' || m.status !== 'streaming') continue
            if (!m.content && !m.tool_calls?.length) {
              list.splice(i, 1)
            } else {
              m.status = 'sent'
            }
          }
        }
      }
    } finally {
      if (resumeControllers.get(conversationId) === controller)
        resumeControllers.delete(conversationId)
      if (probeTiming) chatStore.endRunProbe(probeTiming)
      if (!handler.state.runClosed) finalize()
    }
    return unopened
  }

  // Questions still waiting on the user live only in the server's registry, so a
  // reopened conversation asks for them instead of trusting what it last showed
  // (a closed stream marks open cards cancelled).
  const restorePendingQuestions = async (conversationId: string) => {
    if (isEphemeralConversationId(conversationId) || LOCAL_DEMO_MESSAGES[conversationId]) return
    const toolCalls = () =>
      (messages.value[conversationId] ?? []).flatMap((m) => m.tool_calls ?? [])
    // A card the stream updated while the request was in flight is newer; keep it.
    const before = new Map(toolCalls().map((tc) => [tc.id, tc.meta?.askUser]))
    let payloads: unknown[]
    try {
      payloads = await fetchPendingQuestions(conversationId)
    } catch (error) {
      console.warn(`Failed to restore questions for ${conversationId}:`, error)
      return
    }
    if (disposed || deletedConversationIds.has(conversationId)) return
    const byId = new Map(toolCalls().map((tc) => [tc.id, tc]))
    for (const payload of payloads) {
      const parsed = parseAskUserEvent(payload)
      const tc = parsed && byId.get(parsed.toolCallId)
      if (!tc || tc.meta?.askUser !== before.get(tc.id)) continue
      applyAskUserState(tc, parsed.meta)
    }
  }

  // Shows the entry for sessionId, creating its row from the entry it was reached
  // from until the activity feed fills it in.
  const ensureEntry = (sessionId: string, fromId: string) => {
    if (conversations.value.some((c) => c.id === sessionId)) return
    const from: Partial<Conversation> = conversations.value.find((c) => c.id === fromId) ?? {}
    const treeId = from.treeId || chatStore.treeIdOf(fromId)
    if (treeId) chatStore.recordBranchTree(sessionId, treeId)
    conversations.value.unshift({
      id: sessionId,
      treeId,
      sessionId,
      title: from.title ?? 'New Chat',
      updatedAt: Date.now(),
      unreadCount: 0,
    })
  }

  // An entry left while it shows a historical node of the map shows its own branch
  // again when it is next opened, keeping its canonical messages and hash intact.
  const leaveNode = (id: string) => {
    // A provisional entry's anchor is where it branches, not a node it shows.
    if (!mapAnchors.has(id) || isEphemeralConversationId(id)) return
    mapAnchors.delete(id)
    delete messageViews[id]
    if (!chatStore.isConversationStreaming(id)) needsHistoryReload.add(id)
  }

  // Selecting an entry that streams here reuses its stream and displayed messages;
  // other entries keep streaming. A branch reached from another entry (`fromId`: a
  // branch switch) opens the entry the server resolves it to.
  const selectConversation = async (requested: string, fromId?: string) => {
    const selection = ++selectVersion
    let id = requested
    if (fromId) {
      try {
        id = await fetchBranchLeaf(requested)
      } catch (error) {
        console.warn(`Failed to open conversation ${requested}:`, error)
        return
      }
      // The user moved on or chose a newer map node while the entry was being resolved.
      if (selection !== selectVersion || activeConversationId.value !== fromId) return
      ensureEntry(id, fromId)
    }
    if (deletedConversationIds.has(id)) return
    // Only the shown entry gets a map node, so another with one was left without a selection
    // (the list, a new chat); each, like the one shown, gives way to its own branch now.
    for (const anchored of [...mapAnchors.keys()]) leaveNode(anchored)
    activeConversationId.value = id
    if (isEphemeralConversationId(id)) return
    // Switching back to an entry already in memory must make it the disk snapshot
    // too; it will not fetch history again unless a reload is pending.
    const displayed = messages.value[id]
    if (displayed && !needsHistoryReload.has(id)) {
      const conv = conversations.value.find((c) => c.id === id)
      writeLastConversationMessages(id, conv?.sessionId || id, displayed)
    }
    if (!chatStore.isConversationStreaming(id)) {
      if (!messages.value[id] || needsHistoryReload.has(id)) {
        // A cold start shows the last loaded history while it reloads.
        if (!messages.value[id]) {
          const conv = conversations.value.find((c) => c.id === id)
          const cached = readLastConversationMessages(id, conv?.sessionId || id)
          if (cached) {
            messages.value[id] = cached
            needsHistoryReload.add(id)
          }
        }
        const load = await loadSessionMessages(id, { force: true })
        if (load !== 'loaded' || activeConversationId.value !== id) return
        // A run is probed only while it may be going: an entry the activity feed knows
        // to be idle has no stream (the probe would be a 404), and the run it starts
        // later is followed by the activity sync. A cold start opens the entry before
        // the snapshot lands, so wait for the one in flight (loaded alongside history).
        if (!chatStore.activities[id]) await activitySnapshot
        if (activeConversationId.value !== id) return
        if (chatStore.activities[id]?.running !== false) void resumeSessionStream(id)
        void restorePendingQuestions(id)
      } else {
        void restorePendingQuestions(id)
      }
    }
    await readOpened(id)
  }

  let syncingActivity = false
  let activitySync: Promise<boolean> = Promise.resolve(false)
  let activitySyncPending = false
  // Brings the open entry's history up to its latest run, and follows a run still
  // in progress. Resolves whether a request failed in transport (a history load, or
  // the probe of the run's stream); a pass that found nothing to do is no failure.
  // Notifications received during a pass are coalesced into it, never dropped: every
  // caller shares the pass and its result. A newer run state invalidates the old
  // response.
  const syncActiveActivity = (): Promise<boolean> => {
    activitySyncPending = true
    if (!syncingActivity) activitySync = reconcileActiveActivity()
    return activitySync
  }
  const reconcileActiveActivity = async (): Promise<boolean> => {
    let failed = false
    let probe: Promise<boolean> | undefined
    // The pass ends with the loop, synchronously: a call after it starts another.
    syncingActivity = true
    try {
      while (activitySyncPending && !disposed) {
        activitySyncPending = false
        failed = false
        probe = undefined
        const id = activeConversationId.value
        if (!id || isEphemeralConversationId(id) || deletedConversationIds.has(id)) continue
        const activity = chatStore.activities[id]
        const run = activity?.latest_run
        if (!run || chatStore.isConversationStreaming(id)) continue
        if (
          !activity.running &&
          runSignature(id, run) === activitySignature &&
          !needsHistoryReload.has(id)
        )
          continue
        const conv = conversations.value.find((c) => c.id === id)
        if (conv?.sessionId && conv.sessionId !== run.session_id && messages.value[id]?.length)
          continue
        const isCurrent = () => {
          const current = chatStore.activities[id]?.latest_run
          return (
            activeConversationId.value === id &&
            current?.run_id === run.run_id &&
            current.status === run.status &&
            current.session_id === run.session_id
          )
        }
        const load = await loadSessionMessages(id, {
          force: true,
          sessionId: run.session_id,
          isCurrent,
        })
        if (!isCurrent()) {
          activitySyncPending = true
          continue
        }
        failed = load === 'unreachable'
        // The stream it opens, or its end, is the next event; a probe the server
        // refuses (no such run) waits for the activity to change.
        if (load === 'loaded' && activity.running && !chatStore.isConversationStreaming(id)) {
          probe = resumeSessionStream(id)
          void restorePendingQuestions(id)
        }
      }
    } finally {
      syncingActivity = false
    }
    return failed || ((await probe) ?? false)
  }

  type PendingAdmission = {
    runId: string
    controller: AbortController
    cancellation?: Promise<{ error?: unknown }>
  }
  const pendingAdmissions = new Map<number, PendingAdmission>()

  // 公共流式内核：beginStreamingRequest → handler → SSE 流式 → 错误/重连处理。
  // sendMessage 与 regenerateMessage 共用，差异只在调用前如何构造 runInput / 占位消息。
  // 普通发送不预建 assistant 占位；首个 SSE 事件到达后由 handler 创建，避免 Phase A
  // 里同时显示 user 送达中转圈和 assistant 三点等待态。regenerate 仍可传入已有占位。
  const executeStream = async (opts: {
    conversationId: string
    aiMessageId?: string
    anchorUserMsgId?: string // 本轮发送的 user 消息，首个 SSE 事件到达时翻为 'sent'
    runInput: RunAgentInput
    model?: string
    agent?: string
    titleSeed?: string // 仅当会话标题仍是 'New Chat' 时用于生成标题
    // A plain turn the server refuses because the branch is running (another tab, a
    // wake): it joins that run's inbox instead, as a send seen running here does.
    whenBusy?: () => Promise<void>
    // runInput fields still being read; the request goes out with them merged in. The
    // entry already runs meanwhile, so a stop or a newer stream ends the wait; nothing
    // reached the server yet, so there is no admission to cancel.
    lateInput?: Promise<Pick<RunAgentInput, 'machineId'>>
    // Runs when aborted before streamChatMessage dispatches (e.g. stopped during lateInput).
    onPreDispatchAbort?: () => void
  }) => {
    const { conversationId, aiMessageId, anchorUserMsgId, model, agent, titleSeed } = opts
    let { runInput } = opts

    const replaced = chatStore.streamSignal(conversationId)
    if (replaced) detachedStreams.add(replaced)
    const { requestId: streamRequestId, controller: abortController } =
      chatStore.beginStreamingRequest(
        conversationId,
        actorName({ model, agent, mode: runInput.forwardedProps?.mode as WorkMode | undefined })
      )
    const admission: PendingAdmission | undefined = runInput.runId
      ? { runId: runInput.runId, controller: abortController }
      : undefined
    const finalizeStreamRequest = () => {
      chatStore.completeStreamingRequest(streamRequestId)
    }

    // 本地条目（新会话、新开的枝）和内置演示会话都没有后端 session，需要等 RUN_STARTED 回传。
    // 重连按条目自己的 session 寻址，所以在那之前也无从重连。
    const isLocal = conversationId.startsWith('local_')
    const isDemoConversation = !!LOCAL_DEMO_MESSAGES[conversationId]
    const isEphemeralConversation = isLocal || isDemoConversation
    let streamConversationId = conversationId
    let reconnectThreadId: string | undefined = isEphemeralConversation ? undefined : conversationId
    // The local id is promoted to the branch's id once the server names it; its stream,
    // timing and hold move along, so the stop button stays attached.
    const promoteEphemeral = (sessionId: string, threadId?: string) => {
      if (!isEphemeralConversation) return
      const previousConversationId = streamConversationId
      streamConversationId = updateConversationInfo(streamConversationId, sessionId, threadId)
      chatStore.renameStreamingConversation(previousConversationId, streamConversationId)
    }

    const finalizeConversation = () => {
      const convIdx = conversations.value.findIndex((c) => c.id === streamConversationId)
      if (convIdx === -1) return
      const conv = conversations.value[convIdx]
      if (!conv) return

      const msgList = messages.value[streamConversationId]
      if (handler.findMsg()) {
        conv.lastMessage = (msgList && lastTextPreview(msgList)) ?? conv.lastMessage
        conv.updatedAt = Date.now()
      }

      if (msgList) {
        conv.avatars = extractConversationAvatars(msgList)
      }

      if (conv.title === 'New Chat' && titleSeed) {
        conv.title = titleSeed.length > 30 ? titleSeed.substring(0, 30) + '...' : titleSeed
      }
    }

    const handler = createAgUiStreamHandler({
      getConversationId: () => streamConversationId,
      messagesMap: messages,
      model,
      agent,
      mode: runInput.forwardedProps?.mode as WorkMode | undefined,
      initialAssistantMsgId: aiMessageId,
      onInboxDelivered: (entry, msg) => inbox.onDelivered(streamConversationId, entry, msg),
      onInboxWithdrawn: (entries) => inbox.onWithdrawn(streamConversationId, entries),
      onMachineMount: (machineId) =>
        machineMountHooks()?.applyServerMount(streamConversationId, machineId),
      onContextState: (hash) => chatStore.setInstructionsHash(streamConversationId, hash),
      onStep: (stepName, active) =>
        chatStore.setRunPhase(streamRequestId, runPhase(stepName, active)),
      onRunStarted: (event) => {
        // Admitted: a stop from here on cancels the run, not the admission.
        pendingAdmissions.delete(streamRequestId)
        chatStore.setRunReconnecting(streamRequestId, false)
        chatStore.setRunActorName(
          streamRequestId,
          actorName({
            model,
            agent: handler.state.streamAgent,
            agent_name: handler.state.streamAgentName,
            mode: handler.state.streamMode,
          })
        )
        if (event.sessionId) promoteEphemeral(event.sessionId, event.threadId)
        if (runInput.machineId !== undefined) {
          machineMountHooks()?.markSynced(streamConversationId, runInput.machineId)
        }
        if (event.sessionId) {
          reconnectThreadId = event.sessionId
          // Keep the anchor through rejected/aborted requests until the server
          // confirms the destination session exists.
          mapAnchors.delete(conversationId)
          mapAnchors.delete(streamConversationId)
          const conv = conversations.value.find((c) => c.id === streamConversationId)
          if (conv) conv.sessionId = event.sessionId
        }
      },
      onRunComplete: () => {
        clearCancelTimeout(streamConversationId)
        finalizeConversation()
        finalizeStreamRequest()
      },
      onRunError: (msg) => tagRunError(streamConversationId, msg, true),
    })

    // Phase A 结束：收到后端首个 SSE 事件(或任何终止)时，把锚定的 user 消息从
    // 'sending' 翻为 'sent'，收起气泡上的"送达中"转圈。一次性，且在所有出口兜底调用，
    // 确保转圈不会因流提前夭折而悬挂。
    const markUserSent = () => {
      const msgList = messages.value[streamConversationId]
      const userMsg = msgList?.find((m) => m.id === anchorUserMsgId)
      if (userMsg && userMsg.status === 'sending') userMsg.status = 'sent'
    }

    const follower = createRunFollower(
      handler,
      () => streamConversationId,
      () => streamRequestId,
      markUserSent
    )
    const { applyEvent } = follower

    let assistantFailureHandled = false
    // Set when the server refused the turn for a run on its branch: it joins that run.
    let joinBusy: (() => Promise<void>) | undefined
    let runStarted = false

    // The turn's assistant row: the streamed one, else an empty row so the outcome has a home.
    const assistantRow = (): Message | undefined => {
      const msg = handler.findMsg()
      if (msg) return msg
      const msgList = messages.value[streamConversationId]
      if (!msgList) return undefined
      msgList.push({
        id: `stream-fallback-${Date.now()}`,
        conversationId: streamConversationId,
        role: 'assistant',
        content: '',
        timestamp: Date.now(),
        model: handler.state.streamModel,
        agent: handler.state.streamAgent,
        agent_name: handler.state.streamAgentName,
        mode: handler.state.streamMode,
      })
      return msgList[msgList.length - 1]
    }

    const failAssistant = (errorText: string) => {
      const msg = assistantRow()
      if (!msg) return
      assistantFailureHandled = true
      failMessage(streamConversationId, msg, errorText)
    }

    const refreshPersistedBranch = async () => {
      if (isDemoConversation) return
      const conv = conversations.value.find((c) => c.id === streamConversationId)
      const sessionId = conv?.sessionId || runInput.sessionId
      if (!sessionId) return
      await loadSessionMessages(streamConversationId, { force: true, sessionId })
    }

    let dispatched = false
    try {
      if (opts.lateInput) {
        const { signal } = abortController
        let onAbort: (() => void) | undefined
        const aborted = new Promise<never>((_, reject) => {
          onAbort = () => reject(new DOMException('The operation was aborted.', 'AbortError'))
          if (signal.aborted) {
            onAbort()
            return
          }
          signal.addEventListener('abort', onAbort, { once: true })
        })
        try {
          runInput = { ...runInput, ...(await Promise.race([opts.lateInput, aborted])) }
        } finally {
          if (onAbort) signal.removeEventListener('abort', onAbort)
        }
      }
      dispatched = true
      if (admission) pendingAdmissions.set(streamRequestId, admission)
      // 使用流式 API
      await streamChatMessage(
        runInput,
        {
          onEvent: (event, id) => {
            if (
              opts.whenBusy &&
              !runStarted &&
              event.type === 'RUN_ERROR' &&
              event.code === 'RUN_ACTIVE'
            ) {
              joinBusy = opts.whenBusy
              return
            }
            if (event.type === 'RUN_STARTED') runStarted = true
            applyEvent(event, id)
          },
          onQueued: (turn) => {
            promoteEphemeral(turn.sessionId, turn.threadId)
            const list = messages.value[streamConversationId]
            const anchor = list?.findIndex((m) => m.id === anchorUserMsgId) ?? -1
            if (anchor >= 0) list?.splice(anchor, 1)
            inbox.accept(streamConversationId, turn)
            chatStore.setRunReconnecting(streamRequestId, false)
            handler.forceClose()
            finalizeStreamRequest()
          },
          onDone: handler.handleDone,
          onRetry: () => {
            chatStore.setRunReconnecting(streamRequestId, true)
          },
          onError: (error: string) => {
            handler.setStreamConnected(false)
            markUserSent()
            if (abortController.signal.aborted) return
            // May be recoverable: the outer catch decides whether to reconnect.
            if (reconnectThreadId && !handler.state.runClosed) return
            failAssistant(error)
            handler.forceClose()
            finalizeStreamRequest()
          },
        },
        abortController.signal
      )
      if (joinBusy) {
        // Nothing was written: the turn leaves the list and joins the queue.
        const list = messages.value[streamConversationId]
        const anchor = list?.findIndex((m) => m.id === anchorUserMsgId) ?? -1
        if (anchor >= 0) list?.splice(anchor, 1)
        handler.forceClose()
        finalizeStreamRequest()
        await joinBusy()
        return
      }
      if (handler.state.runClosed) {
        await refreshPersistedBranch()
      }
    } catch (error) {
      handler.setStreamConnected(false)
      if (admission?.cancellation) {
        const result = await admission.cancellation
        if (detachedStreams.has(abortController.signal)) return
        if (result.error) {
          const reason = normalizeApiError(result.error).message
          failAssistant('停止尚未确认：' + reason)
          handler.forceClose()
        } else {
          handler.closeStopped()
        }
        markUserSent()
        finalizeStreamRequest()
        return
      }
      // Attempt SSE reconnection only for recoverable (retryable) errors.
      // Non-retryable errors (4xx client errors like 400) should surface immediately.
      if (
        isRetryableDrop(error) &&
        reconnectThreadId &&
        !handler.state.runClosed &&
        !abortController.signal.aborted
      ) {
        const outcome = await follower.reconnect(reconnectThreadId, abortController.signal)
        if (outcome === 'reconnected') {
          await refreshPersistedBranch()
          return
        }
        // The run is gone but the DB already holds the authoritative answer, or the
        // user switched away (a newer stream owns the messages). Either way the state is
        // resolved — finalize quietly instead of falling through to append an error bubble
        // on top of the restored answer.
        if (outcome === 'reloaded' || outcome === 'aborted') {
          markUserSent()
          finalizeStreamRequest()
          return
        }
        // outcome === 'failed': the run is gone and the DB reload failed → surface the error.
      }

      if (isAbortLikeError(error) && detachedStreams.has(abortController.signal)) return
      if (isAbortLikeError(error) && !dispatched) {
        opts.onPreDispatchAbort?.()
        finalizeStreamRequest()
        return
      }

      console.error('Error sending message:', error)

      // 兜底：流在收到任何事件前就夭折/被中止，收起 user 气泡的"送达中"转圈
      markUserSent()

      // 更新所有未完成 AI 消息状态
      const msgList = messages.value[streamConversationId]
      const isAbort = isAbortLikeError(error)
      // Race guard: if abort was triggered by cancel API and stream handler
      // already processed RUN_ERROR(cancelled), skip client-side fallback
      const raced = isAbort && handler.state.runClosed
      if (msgList && !raced && isAbort) {
        // A client-side stop ends the same way as a cancelled run.
        handler.closeStopped()
      } else if (msgList && !raced) {
        const isForbidden = isApiClientError(error) && error.kind === 'forbidden'
        const errorText = isForbidden
          ? '无权执行此操作'
          : isApiClientError(error) && error.message
            ? error.message
            : '未知错误'

        let handledAssistant = assistantFailureHandled
        for (const m of msgList) {
          if (m.role !== 'assistant' || m.status !== 'streaming') continue
          handledAssistant = true
          failMessage(streamConversationId, m, errorText)
        }

        if (!handledAssistant) failAssistant(errorText)
        // Nothing runs on, as on onError: thinking, tools, a pending question and a
        // line still retrying all end here.
        handler.forceClose()
      }
      // 清理 AbortController
      finalizeStreamRequest()

      // 中止后以库为准（_incomplete 只来自历史），按钮由重载带出
      if (isAbort) await refreshPersistedBranch()
    } finally {
      pendingAdmissions.delete(streamRequestId)
    }
  }

  const buildRunInputContent = (text: string, attachments: ImageAttachment[]) => [
    ...(text.trim() ? [{ type: 'text' as const, text: text.trim() }] : []),
    ...attachments.map((attachment) =>
      attachment.s3Key
        ? { type: 's3_key' as const, s3Key: attachment.s3Key, mimeType: attachment.mimeType }
        : { type: 'binary' as const, mimeType: attachment.mimeType, data: attachment.data }
    ),
  ]

  const newRunId = () => `run_${randomUUID()}`

  // The tree and branch a run of this entry names.
  const runBranch = (id: string): { tree?: string; session?: string } => {
    const conv = conversations.value.find((c) => c.id === id)
    const session = messageViews[id]?.sessionId || conv?.sessionId || id
    return {
      tree: conv?.treeId || chatStore.treeIdOf(id) || chatStore.treeIdOf(session),
      session,
    }
  }
  const isUnbacked = chatStore.isUnbacked
  // A branch run (edit, retry, a send from a historical node) writes a new branch:
  // a new entry, shown with the path it continues while the run starts. The entry
  // it came from keeps its own path, and its run if it has one. Until the server
  // names the branch, the new entry stands on the branch it continues, at the
  // message it branches from (its anchor), so a send or retry after a rejected
  // or stopped start still branches there.
  const openBranch = (from: string, path: Message[], parent: number | null): string => {
    const source = conversations.value.find((c) => c.id === from)
    const { tree, session } = runBranch(from)
    const id = `local_${Date.now()}`
    mapAnchors.set(id, parent)
    conversations.value.unshift({
      id,
      treeId: tree,
      sessionId: session,
      title: source?.title ?? 'New Chat',
      lastMessage: lastTextPreview(path),
      updatedAt: Date.now(),
      unreadCount: 0,
      avatars: source?.avatars,
    })
    messages.value[id] = path.map((message) => ({ ...message, conversationId: id }))
    leaveNode(from)
    activeConversationId.value = id
    return id
  }
  // A node on the map shows its path as a view over the entry without mutating
  // its canonical branch or instructions hash; the next run continues from it as
  // a new branch (openBranch).
  const selectMapTarget = (conversationId: string, target: ConversationTreeTarget) => {
    const conv = conversations.value.find((c) => c.id === conversationId)
    if (!conv) return
    selectVersion++
    const path = target.messages.map((message) => ({ ...message }))
    mapAnchors.set(conversationId, target.anchor ?? null)
    messageViews[conversationId] = { messages: path, sessionId: target.sessionId }
  }

  /** What an entry shows: the map's historical view over it, else its messages. */
  const displayMessages = (conversationId: string): Message[] | undefined =>
    messageViews[conversationId]?.messages ?? messages.value[conversationId]

  // An entry the map anchored at a node runs as a new branch from there.
  const runTarget = (source: string) => {
    const conversationId =
      mapAnchors.has(source) && !isEphemeralConversationId(source)
        ? openBranch(source, displayMessages(source) ?? [], mapAnchors.get(source) ?? null)
        : source
    const anchor = mapAnchors.get(conversationId)
    return {
      conversationId,
      branchParams:
        anchor !== undefined
          ? { branchParentMessageId: anchor ?? undefined, branchFromRoot: anchor === null }
          : {},
    }
  }

  const sendMessage = async (
    text: string,
    model?: string,
    thinking?: ThinkingLevel,
    attachments?: ImageAttachment[],
    agent?: string,
    systemPrompt?: string,
    agentConfig?: RuntimeAgentConfig,
    mode?: WorkMode
  ) => {
    if (!activeConversationId.value) return
    const source = activeConversationId.value
    const normalizedText = text.trim()
    const safeAttachments = attachments ?? []
    // An anchored entry branches: from a historical node the turn opens a new
    // entry; a provisional entry starts its own branch.
    const anchored = mapAnchors.has(source)

    // A running conversation takes the turn at its next step instead of a new
    // run, and the stream (or resume probe) following that run keeps going.
    if (!anchored && chatStore.isConversationRunning(source)) {
      const conversationId = source
      if (isEphemeralConversationId(conversationId)) {
        // No backend thread to queue on until RUN_STARTED names it.
        chatStore.restoreToComposer(conversationId, text, safeAttachments)
        return
      }
      await inbox.queue(
        conversationId,
        conversationId,
        normalizedText,
        safeAttachments.map((attachment) => ({ ...attachment })),
        buildRunInputContent(normalizedText, safeAttachments)
      )
      return
    }

    const { conversationId, branchParams } = runTarget(source)
    // 取消可能存在的 resume 流，避免其 catch 清理误删 send 的占位消息
    cancelResume(conversationId)

    const attachmentCopies = safeAttachments.map((attachment) => ({ ...attachment }))

    const newMessage: Message = {
      id: Date.now().toString(),
      conversationId,
      role: 'user',
      content: normalizedText,
      inputText: normalizedText,
      attachments: attachmentCopies.length > 0 ? attachmentCopies : undefined,
      timestamp: Date.now(),
      status: 'sending',
      model,
    }

    // 添加用户消息
    if (!messages.value[conversationId]) {
      messages.value[conversationId] = []
    }
    messages.value[conversationId].push(newMessage)

    // 更新会话最后一条消息
    const convIndex = conversations.value.findIndex((c) => c.id === conversationId)
    const conv = convIndex !== -1 ? conversations.value[convIndex] : undefined
    const previousLastMessage = conv?.lastMessage
    const previousUpdatedAt = conv?.updatedAt
    if (conv) {
      conv.lastMessage = previewMessage(newMessage)
      conv.updatedAt = Date.now()
      // 移到顶部
      conversations.value.splice(convIndex, 1)
      conversations.value.unshift(conv)
    }

    // 用户消息保持 'sending'：从"发出"到"后端回传首个 SSE 事件"这段(Phase A，消息在路上 /
    // 后端预处理)用气泡上的淡灰转圈表达。executeStream 在收到首个事件时翻为 'sent'(并在
    // 终止/错误路径兜底翻转，避免转圈悬挂)。

    const runInputContent = buildRunInputContent(normalizedText, safeAttachments)

    const unbacked = isUnbacked(conversationId)
    // A new conversation starts on the owner's default machine; a read of it still in
    // flight is waited for inside the run, so a fast first send still mounts it.
    const defaultRead = unbacked ? machineMountHooks()?.ensureDefaultLoaded?.() : undefined
    const mount = () => withMachineMount(source, unbacked)
    const branch = runBranch(conversationId)
    const runInput: RunAgentInput = {
      // A branch run names the branch it was made from; the server opens the new one.
      threadId: unbacked ? undefined : branch.tree,
      sessionId: unbacked ? undefined : branch.session,
      runId: newRunId(),
      ...(defaultRead ? {} : mount()),
      ...branchParams,
      messages: [
        {
          id: newMessage.id,
          role: 'user',
          content: runInputContent,
        },
      ],
      forwardedProps: serializeChatSettings({
        model,
        thinking,
        agent,
        systemPrompt,
        agentConfig,
        mode,
      }),
    }
    await executeStream({
      conversationId,
      anchorUserMsgId: newMessage.id,
      runInput,
      lateInput: defaultRead?.then(mount),
      onPreDispatchAbort: () => {
        const list = messages.value[conversationId]
        const idx = list?.findIndex((m) => m.id === newMessage.id) ?? -1
        if (idx >= 0) list?.splice(idx, 1)
        const currentConv = conversations.value.find((c) => c.id === conversationId)
        if (currentConv && currentConv.lastMessage?.id === newMessage.id) {
          currentConv.lastMessage = list
            ? (lastTextPreview(list) ?? previousLastMessage)
            : previousLastMessage
          if (previousUpdatedAt !== undefined) currentConv.updatedAt = previousUpdatedAt
        }
        chatStore.restoreToComposer(
          conversationId,
          text,
          attachmentCopies.length > 0 ? attachmentCopies : undefined
        )
      },
      model,
      agent,
      titleSeed: normalizedText,
      // Only a turn on the entry's own branch has a run to join; a branch run opens its own.
      whenBusy:
        conversationId === source && !anchored && !isEphemeralConversationId(conversationId)
          ? () =>
              inbox.queue(
                conversationId,
                conversationId,
                normalizedText,
                attachmentCopies,
                runInputContent
              )
          : undefined,
    })
  }

  // 重新生成：对一段 assistant run 用「当前设置」创建新分支。调用方（ChatCard）负责读取
  // 当前选中的 model/agent/thinking/systemPrompt 并传入，本函数不感知 UI 状态。
  const regenerateMessage = async (
    conversationId: string,
    assistantMsgId: string,
    settings: ChatRunSettings
  ) => {
    const msgList = displayMessages(conversationId)
    if (!msgList) return

    const assistantIdx = msgList.findIndex((m) => m.id === assistantMsgId)
    if (assistantIdx < 0) return

    // 向上找最近的一条 user 消息作为重生成锚点
    let userIdx = -1
    for (let i = assistantIdx; i >= 0; i--) {
      if (msgList[i]!.role === 'user') {
        userIdx = i
        break
      }
    }
    if (userIdx < 0) return // 没有可继续的用户消息，放弃
    const userMsg = msgList[userIdx]!

    const { model, thinking, agent, systemPrompt, agentConfig, mode } = settings

    if (isUnbacked(conversationId) || !userMsg.dbId) {
      // 本地/演示会话从未落库，无法走后端 regenerate：删掉这条 user 及其之后的所有
      // 消息，用原内容走完整重发（sendMessage 会重新追加 user 消息 + 占位）。
      const text = userMsg.inputText ?? userMsg.content
      const attachments = userMsg.attachments?.map((a) => ({ ...a }))
      cancelResume(conversationId)
      msgList.splice(userIdx)
      activeConversationId.value = conversationId
      await sendMessage(text, model, thinking, attachments, agent, systemPrompt, agentConfig, mode)
      return
    }

    // 后端会话：重新生成写出一条新枝，作为新条目打开；原条目保持原样（在跑就继续跑）。
    const { tree: threadId, session: sessionId } = runBranch(conversationId)
    const branchId = openBranch(conversationId, msgList.slice(0, userIdx + 1), userMsg.dbId)

    const aiMessageId = (Date.now() + 1).toString()
    const aiMessage: Message = {
      id: aiMessageId,
      conversationId: branchId,
      role: 'assistant',
      content: '',
      reasoning_content: '',
      images: [],
      timestamp: Date.now(),
      status: 'streaming',
      model,
      agent,
    }
    messages.value[branchId]!.push(aiMessage)

    const runInput: RunAgentInput = {
      threadId,
      sessionId,
      runId: newRunId(),
      ...withMachineMount(conversationId),
      regenerate: true,
      branchParentMessageId: userMsg.dbId,
      // 后端会忽略此消息的落库，但 buildChatRequestFromRunInput 要求 messages 非空。
      messages: [
        {
          id: userMsg.id,
          role: 'user',
          content: [{ type: 'text' as const, text: userMsg.content }],
        },
      ],
      forwardedProps: serializeChatSettings({
        model,
        thinking,
        agent,
        systemPrompt,
        agentConfig,
        mode,
      }),
    }

    await executeStream({
      conversationId: branchId,
      aiMessageId,
      anchorUserMsgId: userMsg.id,
      runInput,
      model,
      agent,
    })
  }

  // 继续：不追加用户轮，后端从当前分支的历史直接发起下一次模型调用。
  // options: go on on another channel than the branch's last run called.
  const continueRun = async (
    conversationId: string,
    settings: ChatRunSettings,
    { switchChannel, channel }: ContinueOptions = {}
  ) => {
    const { conversationId: runConversationId, branchParams } = runTarget(conversationId)
    // The run writes its own entry's list, never a map view.
    const msgList = messages.value[runConversationId]
    if (!msgList) return
    const { model, agent } = settings

    cancelResume(runConversationId)

    const aiMessageId = Date.now().toString()
    msgList.push({
      id: aiMessageId,
      conversationId: runConversationId,
      role: 'assistant',
      content: '',
      reasoning_content: '',
      images: [],
      timestamp: Date.now(),
      status: 'streaming',
      model,
      agent,
    })

    await executeStream({
      conversationId: runConversationId,
      aiMessageId,
      // Continues the branch on screen, which is the entry unless the map shows a node.
      runInput: {
        threadId: runBranch(runConversationId).tree,
        sessionId: runBranch(runConversationId).session,
        runId: newRunId(),
        ...withMachineMount(runConversationId),
        continue: true,
        ...(switchChannel ? { switchChannel: true, ...(channel ? { channel } : {}) } : {}),
        ...branchParams,
        messages: [],
        forwardedProps: serializeChatSettings(settings),
      },
      model,
      agent,
    })
  }

  const editMessage = async (
    conversationId: string,
    userMsgId: string,
    nextText: string,
    settings: ChatRunSettings,
    nextAttachments?: ImageAttachment[]
  ) => {
    const msgList = displayMessages(conversationId)
    if (!msgList) return
    const userIdx = msgList.findIndex((m) => m.id === userMsgId && m.role === 'user')
    if (userIdx < 0) return
    const original = msgList[userIdx]
    if (!original) return
    const attachments = (nextAttachments ?? original.attachments)?.map((a) => ({ ...a })) ?? []
    const normalizedText = nextText.trim()
    if (!normalizedText && attachments.length === 0) return

    if (isUnbacked(conversationId) || (!original.dbId && original.parentDbId === undefined)) {
      cancelResume(conversationId)
      msgList.splice(userIdx)
      activeConversationId.value = conversationId
      await sendMessage(
        normalizedText,
        settings.model,
        settings.thinking,
        attachments,
        settings.agent,
        settings.systemPrompt,
        settings.agentConfig,
        settings.mode
      )
      return
    }

    const previousBranchOptions = original.branch?.options ?? []
    const optimisticBranchTotal = Math.max(
      original.branch?.total ?? 1,
      previousBranchOptions.length
    )
    const optimisticBranch = {
      current: optimisticBranchTotal + 1,
      total: optimisticBranchTotal + 1,
      options: [
        ...previousBranchOptions,
        {
          messageId: 0,
          sessionId: '',
        },
      ],
    }
    // 编辑写出一条新枝，作为新条目打开；原条目保持原样（在跑就继续跑）。
    const { tree: threadId, session: sessionId } = runBranch(conversationId)
    const branchId = openBranch(
      conversationId,
      msgList.slice(0, userIdx),
      original.parentDbId ?? null
    )
    const newMessage: Message = {
      id: `edit-${Date.now()}`,
      conversationId: branchId,
      role: 'user',
      content: normalizedText,
      inputText: normalizedText,
      attachments: attachments.length > 0 ? attachments : undefined,
      timestamp: Date.now(),
      status: 'sending',
      model: settings.model,
      branch: optimisticBranch,
    }
    messages.value[branchId]!.push(newMessage)

    const runInput: RunAgentInput = {
      threadId,
      sessionId,
      runId: newRunId(),
      ...withMachineMount(conversationId),
      branchParentMessageId: original.parentDbId,
      branchFromRoot: original.parentDbId === undefined,
      messages: [
        {
          id: newMessage.id,
          role: 'user',
          content: buildRunInputContent(normalizedText, attachments),
        },
      ],
      forwardedProps: serializeChatSettings(settings),
    }

    await executeStream({
      conversationId: branchId,
      anchorUserMsgId: newMessage.id,
      runInput,
      model: settings.model,
      agent: settings.agent,
      titleSeed: normalizedText,
    })
  }

  // Switching to another branch opens its entry: the branch itself when it is one,
  // else the newest entry continuing it.
  const switchMessageBranch = (conversationId: string, sessionId: string) =>
    selectConversation(sessionId, conversationId)

  // 每个条目各自的 cancel 超时句柄，流结束时清除
  const cancelTimeouts = new Map<string, ReturnType<typeof setTimeout>>()

  const clearCancelTimeout = (conversationId: string) => {
    const timeout = cancelTimeouts.get(conversationId)
    if (timeout !== undefined) clearTimeout(timeout)
    cancelTimeouts.delete(conversationId)
  }

  // Stops the run of one entry (the open one by default); other entries keep running.
  const stopStreaming = (conversationId = activeConversationId.value) => {
    if (!conversationId) return
    // A stop already sent stands: pressing again neither resends it nor pushes
    // its fallback back.
    if (chatStore.runTiming(conversationId)?.stopping) return
    const stopped = chatStore.streamRequestId(conversationId)
    const admission = stopped === undefined ? undefined : pendingAdmissions.get(stopped)
    if (stopped !== undefined && admission) {
      chatStore.setRunStopping(conversationId, true)
      chatStore.setRunReconnecting(stopped, false)
      admission.cancellation = cancelRunAdmission(admission.runId, () =>
        chatStore.setRunReconnecting(stopped, true)
      ).then(
        () => ({}),
        (error: unknown) => ({ error })
      )
      // End only the transport here. The indicator stays active until the durable receipt.
      admission.controller.abort()
      return
    }
    if (isEphemeralConversationId(conversationId)) {
      // No branch yet: the run has not started on the server.
      chatStore.abortStreamingRequest(conversationId)
      return
    }
    // The run shows as stopping at once, owned here or not (another device's, or one
    // a page load is still probing). Fire cancel API; a stream owned here falls back
    // to client abort on failure or if the SSE does not close within 5s. Both act
    // only on the stream being stopped: a run started on the entry meanwhile is not
    // cut off.
    chatStore.setRunStopping(conversationId, true)
    const abortStopped = () => {
      if (stopped !== undefined) chatStore.abortRequest(stopped)
    }
    cancelRun(conversationId).catch(() => {
      // Not stopped: the run goes on showing as it was (followed again, it is no
      // longer stopping); a stream owned here ends now.
      chatStore.setRunStopping(conversationId, false)
      abortStopped()
    })
    if (stopped === undefined) return
    clearCancelTimeout(conversationId)
    cancelTimeouts.set(
      conversationId,
      setTimeout(() => {
        cancelTimeouts.delete(conversationId)
        abortStopped()
      }, 5000)
    )
  }

  const createConversation = () => {
    // 本地临时 ID，仅用于前端 UI 状态管理，不发送给后端
    const localId = `local_${Date.now()}`
    const newConv: Conversation = {
      id: localId,
      title: 'New Chat',
      updatedAt: Date.now(),
      unreadCount: 0,
    }
    conversations.value.unshift(newConv)
    messages.value[localId] = []
    activeConversationId.value = localId
  }

  // 本地条目拿到后端为它开的枝后，改用这条枝的 session id。activity feed 可能已先把同一
  // 条目放进了列表，此时合并，保留当前对象。
  const updateConversationInfo = (oldId: string, sessionId: string, treeId?: string): string => {
    if (!oldId || !sessionId || oldId === sessionId) return oldId || sessionId

    const conv = conversations.value.find((c) => c.id === oldId)
    const existing = conversations.value.find((c) => c.id === sessionId)
    if (treeId) chatStore.recordBranchTree(sessionId, treeId)
    if (conv) {
      conv.id = sessionId
      conv.sessionId = sessionId
      conv.treeId = treeId ?? conv.treeId
      if (conv.treeId) chatStore.recordBranchTree(sessionId, conv.treeId)
      if (existing) {
        // The feed's row is the server's: its title, pin and grouping win, as in
        // applyTree; only what this tab's stream is still writing stays local.
        Object.assign(conv, existing, {
          updatedAt: Math.max(conv.updatedAt, existing.updatedAt),
          lastMessage: conv.lastMessage ?? existing.lastMessage,
        })
        conversations.value = conversations.value.filter((c) => c !== existing)
      }
    }

    if (messages.value[oldId]) {
      const seen = new Set<string>()
      messages.value[sessionId] = [...(messages.value[sessionId] ?? []), ...messages.value[oldId]]
        .filter((m) => !seen.has(m.id) && !!seen.add(m.id))
        .map((m) => Object.assign(m, { conversationId: sessionId }))
      delete messages.value[oldId]
    }
    const view = messageViews[oldId]
    if (view) {
      messageViews[sessionId] = {
        ...view,
        messages: view.messages.map((message) => ({ ...message, conversationId: sessionId })),
      }
      delete messageViews[oldId]
    }

    if (activeConversationId.value === oldId) activeConversationId.value = sessionId
    return sessionId
  }

  return {
    conversations,
    activities,
    messages,
    activeConversationId,
    currentUser,
    isLoadingSessions,
    isLoadingMessages,
    sendMessage,
    regenerateMessage,
    continueRun,
    editMessage,
    switchMessageBranch,
    selectMapTarget,
    displayMessages,
    createConversation,
    selectConversation,
    syncActiveActivity,
    loadSessions,
    pinConversation,
    markConversationRead,
    deleteConversation,
    loadSessionMessages,
    isStreaming,
    // Per-conversation streaming flag: the stop button must reflect the conversation
    // the user is *viewing*, not whichever one last triggered a stream.
    isConversationRunning: (conversationId: string | null) =>
      chatStore.isConversationRunning(conversationId),
    isConversationStreaming: (conversationId: string | null) =>
      chatStore.isConversationStreaming(conversationId),
    stopStreaming,
    withdrawQueuedMessage: inbox.withdraw,
  }
}
