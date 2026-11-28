import { DEMO_CONVERSATION_ID } from '@/shared/utils/conversationId'
import type { Conversation, Message, ToolCallState } from './types'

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
export const LOCAL_DEMO_CONVERSATIONS: Conversation[] = [
  {
    id: DEMO_CONVERSATION_ID,
    title: '前端展示综合演示',
    updatedAt: Date.now() - 500,
    unreadCount: 0,
    avatars: [{ type: 'model', id: 'Claude-3.5-Sonnet' }],
  },
]

export const LOCAL_DEMO_MESSAGES: Record<string, Message[]> = {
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

export const createLocalDemoConversations = (): Conversation[] =>
  LOCAL_DEMO_CONVERSATIONS.map((conversation) => ({ ...conversation }))

export const createLocalDemoMessages = (): Record<string, Message[]> =>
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
