import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { computed, defineComponent, h, nextTick, toRef, type PropType } from 'vue'
import { askUserKey, type AskUserTransport } from '@/features/chat/composables/askUserQuestion'
import { useAskUserCard } from '@/features/chat/composables/useAskUserCard'
import type { AskUserMeta, ToolCallState } from '@/features/chat/types'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { installRafClock, type RafClock } from '@/test/rafClock'
import { provideRetainedRow, provideRetainedStateStore } from '../retainedState'
import { STREAM_REVEAL_DURATION } from '../messageBubble/useSmoothStreamPresentation'
import ToolCallImageGenView from '../image/ToolCallImageGenView.vue'
import ToolCallAgentView from '../toolCall/ToolCallAgentView.vue'
import ToolCallAskUserView from '../toolCall/ToolCallAskUserView.vue'
import ToolCallBubble from '../toolCall/ToolCallBubble.vue'
import ToolCallCloudSyncView from '../toolCall/ToolCallCloudSyncView.vue'
import ToolCallCommandView from '../toolCall/ToolCallCommandView.vue'
import ToolCallGlobView from '../toolCall/ToolCallGlobView.vue'
import ToolCallGrepView from '../toolCall/ToolCallGrepView.vue'
import ToolCallListView from '../toolCall/ToolCallListView.vue'
import ToolCallRawView from '../toolCall/ToolCallRawView.vue'
import ToolCallSection from '../toolCall/ToolCallSection.vue'
import ToolCallStdinView from '../toolCall/ToolCallStdinView.vue'
import ToolCallTodoView from '../toolCall/ToolCallTodoView.vue'
import ToolCallWebFetchView from '../toolCall/ToolCallWebFetchView.vue'
import ToolCallWebSearchView from '../toolCall/ToolCallWebSearchView.vue'
import ToolCallMonitorDetails from '../toolCall/monitorTools/ToolCallMonitorDetails.vue'
import { buildMonitorToolView } from '../toolCall/monitorTools/monitorToolView'
import ToolCallSessionDetails from '../toolCall/sessionTools/ToolCallSessionDetails.vue'
import { buildSessionToolView } from '../toolCall/sessionTools/sessionToolView'
import type {
  FriendlyAgentView,
  FriendlyAskUserView,
  FriendlyCommandView,
  FriendlyStdinView,
} from '../toolCall/toolCallFriendly'

let clock: RafClock
let mounted: VueWrapper | undefined
let pinia: ReturnType<typeof createPinia>

const flushFrame = async (deltaMs = 16) => {
  clock.flushFrame(deltaMs)
  await nextTick()
}

const drainFrames = async (maxFrames = 300) => {
  let count = 0
  while (clock.rafQueue.size > 0 && count++ < maxFrames) {
    await flushFrame(16)
  }
}

beforeEach(() => {
  pinia = createPinia()
  setActivePinia(pinia)
  clock = installRafClock()
})

afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  clock.restore()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

describe('streaming text optimization across tool views', () => {
  it('paces Command input on rAF while keeping Command output synchronous with inline fade', async () => {
    const makeCommand = (cmd: string, output = '', workdir = ''): FriendlyCommandView => ({
      kind: 'command',
      displayName: '运行命令',
      description: '',
      command: cmd,
      workdir,
      notes: [],
      exited: false,
      exitCode: '',
      output,
      savedPath: '',
    })

    const wrapper = mount(ToolCallCommandView, {
      props: {
        command: makeCommand('echo ', '', '/repo'),
        isRunning: true,
        argsStreaming: true,
      },
      global: { plugins: [pinia] },
    })
    mounted = wrapper

    await wrapper.setProps({
      command: makeCommand(
        'echo streaming command argument payload',
        '',
        '/repo/packages/frontend-web'
      ),
    })
    expect(wrapper.text()).not.toContain('argument payload')
    expect(wrapper.text()).not.toContain('frontend-web')

    await flushFrame(16)
    expect(wrapper.findAll('[data-stream-fade]').length).toBeGreaterThan(0)

    await drainFrames()
    expect(wrapper.text()).toContain('echo streaming command argument payload')
    expect(wrapper.text()).toContain('# /repo/packages/frontend-web')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)

    await wrapper.setProps({
      command: makeCommand(
        'echo streaming command argument payload',
        'first line\n',
        '/repo/packages/frontend-web'
      ),
      argsStreaming: false,
    })
    expect(wrapper.get('pre').element.textContent).toBe('first line\n')

    await wrapper.setProps({
      command: makeCommand('echo streaming command argument payload', 'first line\nlatest output'),
    })
    // Output uses pace: false so DOM text updates synchronously without waiting for rAF.
    expect(wrapper.get('pre').text()).toContain('latest output')
    const fadeSpans = wrapper.findAll('pre [data-stream-fade]')
    expect(fadeSpans).toHaveLength(1)
    expect(fadeSpans[0]?.text()).toBe('latest output')
    expect((fadeSpans[0]?.element as HTMLElement).style.opacity).toBe('0')

    await flushFrame(STREAM_REVEAL_DURATION + 16)
    expect(wrapper.findAll('pre [data-stream-fade]')).toHaveLength(0)
  })

  it('paces Stdin input on rAF and updates Stdin output synchronously with inline fade', async () => {
    const makeStdin = (input: string, output = ''): FriendlyStdinView => ({
      kind: 'stdin',
      displayName: '向后台命令输入',
      action: 'write',
      sessionId: 'sess-1',
      shortId: 's1',
      hasInput: true,
      input,
      exited: false,
      exitCode: '',
      output,
      savedPath: '',
    })

    const wrapper = mount(ToolCallStdinView, {
      props: {
        stdin: makeStdin('run '),
        isRunning: true,
        argsStreaming: true,
      },
      global: { plugins: [pinia] },
    })
    mounted = wrapper

    await wrapper.setProps({
      stdin: makeStdin('run interactive stdin payload line'),
    })
    expect(wrapper.text()).not.toContain('payload line')

    await drainFrames()
    expect(wrapper.text()).toContain('run interactive stdin payload line')

    await wrapper.setProps({
      stdin: makeStdin('run interactive stdin payload line', 'prompt> '),
      argsStreaming: false,
    })
    expect(wrapper.get('pre').element.textContent).toBe('prompt> ')

    await wrapper.setProps({
      stdin: makeStdin('run interactive stdin payload line', 'prompt> ok'),
    })
    expect(wrapper.get('pre').text()).toBe('prompt> ok')
    expect(wrapper.findAll('pre [data-stream-fade]')).toHaveLength(1)

    await flushFrame(STREAM_REVEAL_DURATION + 16)
    expect(wrapper.findAll('pre [data-stream-fade]')).toHaveLength(0)
  })

  it('paces TodoWrite item content while streaming', async () => {
    const wrapper = mount(ToolCallTodoView, {
      props: {
        todos: [{ id: '1', content: 'Check ', status: 'in_progress' }],
        isStreaming: true,
      },
    })
    mounted = wrapper

    await wrapper.setProps({
      todos: [
        { id: '1', content: 'Check every streaming tool bubble carefully', status: 'in_progress' },
      ],
    })
    expect(wrapper.text()).not.toContain('carefully')

    await drainFrames()
    expect(wrapper.text()).toContain('Check every streaming tool bubble carefully')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)
  })

  it('keeps AskUserQuestion option <input> DOM identity stable across streaming opt.label deltas', async () => {
    const makeView = (overrides?: {
      header?: string
      question?: string
      label?: string
      description?: string
      preview?: string
    }): FriendlyAskUserView => ({
      kind: 'ask-user',
      displayName: '提问',
      questions: [
        {
          header: overrides?.header ?? 'DB',
          question: overrides?.question ?? 'Which',
          multiSelect: false,
          options: [
            {
              label: overrides?.label ?? 'Post',
              description: overrides?.description ?? 'Rel',
              preview: overrides?.preview ?? 'SELECT',
            },
          ],
        },
      ],
    })

    const ctx: AskUserTransport = {
      conversationId: 'c1',
      answer: vi.fn(async () => 'accepted' as const),
      presence: vi.fn(async () => {}),
    }

    const CardHost = defineComponent({
      props: {
        view: { type: Object as PropType<FriendlyAskUserView>, required: true },
        askUser: { type: Object as PropType<AskUserMeta>, required: true },
        argsStreaming: { type: Boolean, default: true },
      },
      setup(props) {
        const card = useAskUserCard({
          toolCallId: computed(() => 'ask-1'),
          askUser: toRef(props, 'askUser'),
        })
        return () =>
          h(ToolCallAskUserView, {
            view: props.view,
            card,
            argsStreaming: props.argsStreaming,
          })
      },
    })

    const wrapper = mount(CardHost, {
      props: {
        view: makeView(),
        askUser: { status: 'pending', expiresAt: Date.now() + 30_000, timeoutMs: 30_000 },
        argsStreaming: true,
      },
      global: {
        stubs: { transition: true },
        provide: { [askUserKey as symbol]: { bind: () => ctx } },
      },
      attachTo: document.body,
    })
    mounted = wrapper

    const inputEl = wrapper.get('input[type="radio"]').element as HTMLInputElement
    const labelEl = inputEl.closest('label')
    await wrapper.get('input[type="radio"]').setValue()

    await wrapper.setProps({
      view: makeView({
        header: 'DB engine',
        question: 'Which database engine?',
        label: 'PostgreSQL 17',
        description: 'Relational SQL database',
        preview: 'SELECT version();',
      }),
    })

    // Keying options by index prevents label/input remounting while opt.label streams.
    expect(wrapper.get('input[type="radio"]').element).toBe(inputEl)
    expect(wrapper.get('input[type="radio"]').element.closest('label')).toBe(labelEl)
    expect(wrapper.text()).not.toContain('PostgreSQL 17')

    await drainFrames()
    expect(wrapper.get('input[type="radio"]').element).toBe(inputEl)
    expect(wrapper.text()).toContain('DB engine')
    expect(wrapper.text()).toContain('Which database engine?')
    expect(wrapper.text()).toContain('PostgreSQL 17')
    expect(wrapper.text()).toContain('Relational SQL database')

    // Re-select with the final label to verify preview text also paces via ToolStreamText.
    await wrapper.get('input[type="radio"]').setValue()
    expect(wrapper.get('pre').text()).toBe('SELECT version();')
    await wrapper.setProps({
      view: makeView({
        header: 'DB engine',
        question: 'Which database engine?',
        label: 'PostgreSQL 17',
        description: 'Relational SQL database',
        preview: 'SELECT version(); SELECT now();',
      }),
    })
    expect(wrapper.get('pre').text()).not.toContain('SELECT now();')
    await drainFrames()
    expect(wrapper.get('pre').text()).toBe('SELECT version(); SELECT now();')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)
  })

  it('paces SendMessage summary and message rows while streaming', async () => {
    const wrapper = mount(ToolCallSessionDetails, {
      props: {
        view: buildSessionToolView(
          'SendMessage',
          { to: 'worker', summary: 'Sum', message: 'Hi' },
          {}
        )!,
        argsStreaming: true,
      },
      global: {
        plugins: [pinia],
        stubs: { ToolCallDetailsTransition: { inheritAttrs: false, template: '<slot />' } },
      },
    })
    mounted = wrapper

    await wrapper.setProps({
      view: buildSessionToolView(
        'SendMessage',
        {
          to: 'worker',
          summary: 'Summary of progress',
          message: 'Hi team, here is the full message',
        },
        {}
      )!,
    })
    expect(wrapper.text()).not.toContain('Summary of progress')
    expect(wrapper.text()).not.toContain('full message')

    await drainFrames()
    expect(wrapper.text()).toContain('Summary of progress')
    expect(wrapper.text()).toContain('Hi team, here is the full message')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)
  })

  it('paces Monitor prompt and command rows while streaming', async () => {
    const wrapper = mount(ToolCallMonitorDetails, {
      props: {
        view: buildMonitorToolView(
          'Monitor',
          { prompt: 'Watch', command: 'tail', interval_ms: 600_000 },
          {},
          false,
          false
        )!,
        argsStreaming: true,
      },
      global: { plugins: [pinia] },
    })
    mounted = wrapper

    await wrapper.setProps({
      view: buildMonitorToolView(
        'Monitor',
        {
          prompt: 'Watch deployment health continuously',
          command: 'tail -n 20 /var/log/app.log',
          interval_ms: 600_000,
        },
        {},
        false,
        false
      )!,
    })
    expect(wrapper.text()).not.toContain('continuously')
    expect(wrapper.text()).not.toContain('/var/log/app.log')

    await drainFrames()
    expect(wrapper.text()).toContain('Watch deployment health continuously')
    expect(wrapper.text()).toContain('tail -n 20 /var/log/app.log')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)
  })

  it('paces Agent prompt text while streaming', async () => {
    const makeAgent = (prompt: string): FriendlyAgentView => ({
      kind: 'agent',
      displayName: '子 Agent',
      description: 'Inspect',
      prompt,
      agentId: '',
      fork: false,
      continuedSessionId: '',
      backgroundWorkPending: false,
      status: 'running',
      round: 0,
      agentName: '',
      result: '',
      error: '',
    })

    const wrapper = mount(ToolCallAgentView, {
      props: { agent: makeAgent('Scan'), isRunning: true, argsStreaming: true },
      global: { plugins: [pinia] },
    })
    mounted = wrapper

    await wrapper.get('[data-agent-prompt-toggle]').trigger('click')
    expect(wrapper.text()).toContain('Scan')

    await wrapper.setProps({
      agent: makeAgent('Scan all configuration files and report findings'),
    })
    expect(wrapper.text()).not.toContain('report findings')

    await drainFrames()
    expect(wrapper.text()).toContain('Scan all configuration files and report findings')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)
  })

  it('paces ImageGen prompt text while streaming', async () => {
    const wrapper = mount(ToolCallImageGenView, {
      props: {
        view: {
          kind: 'image-gen',
          displayName: '生成图片',
          prompt: 'Draw a',
          modelName: 'Image Model',
          params: {},
          referenceImages: [],
          revisedPrompt: '',
        },
        argsStreaming: true,
      },
    })
    mounted = wrapper

    await wrapper.setProps({
      view: {
        kind: 'image-gen',
        displayName: '生成图片',
        prompt: 'Draw a serene mountain lake at dawn',
        modelName: 'Image Model',
        params: {},
        referenceImages: [],
        revisedPrompt: '',
      },
    })
    expect(wrapper.text()).not.toContain('at dawn')

    await drainFrames()
    expect(wrapper.text()).toContain('Draw a serene mountain lake at dawn')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)
  })

  it('uses typewriter pacing in auto-expanded ToolCallBubble raw fallback and header query', async () => {
    usePreferenceStore().toolCallCompact = true

    const rawCall: ToolCallState = {
      id: 'raw-1',
      name: 'custom_unrecognized_tool',
      status: 'running',
      args: '{"query":"alpha',
    }

    const wrapper = mount(ToolCallBubble, {
      props: { toolCall: rawCall, autoDetails: 'expanded' },
      global: {
        plugins: [pinia],
        stubs: { ToolCallDetailsTransition: { template: '<div><slot /></div>' } },
      },
    })
    mounted = wrapper

    expect(wrapper.get('[data-tool-details]').text()).toContain('query alpha')

    await wrapper.setProps({
      toolCall: {
        ...rawCall,
        args: '{"query":"alpha beta gamma delta epsilon"}',
      },
    })
    // Even while autoDetails === 'expanded' (liveContent true), raw fallback must not dump full inlineArgsText synchronously.
    expect(wrapper.get('[data-tool-details]').text()).not.toContain('delta epsilon')

    await drainFrames()
    expect(wrapper.get('[data-tool-details]').text()).toContain(
      'query alpha beta gamma delta epsilon'
    )

    // Also verify headerInlineQuery paces smoothly during streaming.
    const cmdCall: ToolCallState = {
      id: 'cmd-1',
      name: 'Bash',
      status: 'running',
      args: '{"description":"List',
    }
    await wrapper.setProps({ toolCall: cmdCall })
    expect(wrapper.text()).toContain('List')

    await wrapper.setProps({
      toolCall: {
        ...cmdCall,
        args: '{"description":"List all repository markdown files"}',
      },
    })
    expect(wrapper.text()).not.toContain('markdown files')

    await drainFrames()
    expect(wrapper.text()).toContain('List all repository markdown files')
  })

  it('paces Grep, Glob, List, and WebFetch non-placeholder query fields while streaming', async () => {
    const grep = mount(ToolCallGrepView, {
      props: {
        grep: {
          kind: 'grep',
          displayName: '搜索关键词',
          pattern: 'use',
          path: 'src/',
          mode: 'files_with_matches',
          glob: '',
          type: '',
          caseInsensitive: false,
          multiline: false,
          headLimit: '',
          offset: '',
          numFiles: 0,
          numMatches: 0,
          filenames: [],
          contentMatches: [],
          countEntries: [],
          noMatches: false,
        },
        isRunning: true,
        argsStreaming: true,
      },
      global: { plugins: [pinia] },
    })
    await grep.setProps({
      grep: {
        ...grep.props('grep'),
        pattern: 'useToolStreamText',
        path: 'src/components/chat',
        glob: '*.vue',
      },
    })
    await drainFrames()
    const filterChip = grep.findAll('span').find((s) => s.text() === '*.vue')
    expect(filterChip).toBeDefined()
    const filterEl = filterChip?.element

    await grep.setProps({
      grep: {
        ...grep.props('grep'),
        glob: '*.vue,*.ts,*.tsx',
      },
    })
    // Filter chip stays mounted (keyed by index) and paces appended characters.
    expect(grep.findAll('span').find((s) => s.text().startsWith('*.vue'))?.element).toBe(filterEl)
    expect(grep.text()).not.toContain('*.tsx')
    await drainFrames()
    expect(grep.text()).toContain('*.vue,*.ts,*.tsx')
    expect(grep.text()).toContain('src/components/chat')
    grep.unmount()

    const glob = mount(ToolCallGlobView, {
      props: {
        glob: {
          kind: 'glob',
          displayName: '查找文件',
          pattern: 'src/',
          path: 'web',
          fileCount: 0,
          files: [],
          noMatches: false,
        },
        isRunning: true,
        argsStreaming: true,
      },
      global: { plugins: [pinia] },
    })
    await glob.setProps({
      glob: {
        ...glob.props('glob'),
        pattern: 'src/components/chat/**/*.test.ts',
        path: 'web/src/components',
      },
    })
    expect(glob.text()).not.toContain('**/*.test.ts')
    await drainFrames()
    expect(glob.text()).toContain('src/components/chat/**/*.test.ts')
    expect(glob.text()).toContain('web/src/components')
    glob.unmount()

    const list = mount(ToolCallListView, {
      props: {
        list: {
          kind: 'list',
          displayName: '列出目录',
          path: '/app',
          ignore: [],
          entries: [],
          entryCount: 0,
          summary: '',
          noEntries: false,
        },
        isRunning: true,
        argsStreaming: true,
      },
      global: { plugins: [pinia] },
    })
    await list.setProps({
      list: {
        ...list.props('list'),
        path: '/app/web/src/components',
      },
    })
    expect(list.text()).not.toContain('/components')
    await drainFrames()
    expect(list.text()).toContain('/app/web/src/components')
    list.unmount()

    const webFetch = mount(ToolCallWebFetchView, {
      props: {
        webFetch: {
          kind: 'web-fetch',
          displayName: '访问网页',
          url: 'https://example.com',
          host: 'example.com',
          prompt: 'Summarize',
          title: '',
          favicon: '',
          content: '',
          excerpt: '',
          noContent: false,
        },
        isRunning: true,
        argsStreaming: true,
      },
      global: { plugins: [pinia] },
    })
    await webFetch.setProps({
      webFetch: {
        ...webFetch.props('webFetch'),
        prompt: 'Summarize the migration guide',
      },
    })
    expect(webFetch.text()).not.toContain('migration guide')
    await drainFrames()
    expect(webFetch.text()).toContain('Summarize the migration guide')
    webFetch.unmount()
  })

  it('paces WebSearch domains, CloudSync source/target, and drains queued tails when streaming ends', async () => {
    const webSearch = mount(ToolCallWebSearchView, {
      props: {
        webSearch: {
          kind: 'web-search',
          displayName: '搜索网页',
          query: 'eino',
          allowedDomains: ['docs'],
          blockedDomains: ['spam'],
          resultCount: 0,
          results: [],
          noResults: false,
        },
        isRunning: true,
        argsStreaming: true,
      },
      global: { plugins: [pinia] },
    })
    const allowEl = webSearch.findAll('span').find((s) => s.text() === '/docs/')?.element
    expect(allowEl).toBeDefined()

    await webSearch.setProps({
      webSearch: {
        ...webSearch.props('webSearch'),
        allowedDomains: ['docs.cloudwego.io'],
        blockedDomains: ['spam.example.com'],
      },
    })
    expect(webSearch.findAll('span').find((s) => s.text().startsWith('/docs'))?.element).toBe(
      allowEl
    )
    expect(webSearch.text()).not.toContain('cloudwego')
    expect(webSearch.text()).not.toContain('example')

    // Flipping argsStreaming to false must drain the queued domain tail on the spring instead of dumping immediately.
    await webSearch.setProps({ argsStreaming: false, isRunning: false })
    expect(webSearch.text()).not.toContain('cloudwego\\.io')
    await drainFrames()
    expect(webSearch.text()).toContain('/docs\\.cloudwego\\.io/')
    expect(webSearch.text()).toContain('!/spam\\.example\\.com/')
    webSearch.unmount()

    const cloudSync = mount(ToolCallCloudSyncView, {
      props: {
        sync: {
          kind: 'cloud-sync',
          displayName: '推送到云端',
          direction: 'push',
          source: '/local/src',
          target: 'space://proj',
          files: [],
          newCount: 0,
          updatedCount: 0,
          unchangedCount: 0,
          errorCount: 0,
          createdEnvironment: false,
          hasResult: false,
        },
        isRunning: true,
        argsStreaming: true,
      },
      global: { plugins: [pinia] },
    })
    await cloudSync.setProps({
      sync: {
        ...cloudSync.props('sync'),
        source: '/local/src/components/chat',
        target: 'space://proj/web/chat',
      },
    })
    expect(cloudSync.text()).not.toContain('/components/chat')
    expect(cloudSync.text()).not.toContain('/web/chat')
    await drainFrames()
    expect(cloudSync.text()).toContain('/local/src/components/chat')
    expect(cloudSync.text()).toContain('space://proj/web/chat')
    cloudSync.unmount()
  })

  it('supports self-streamable ToolCallRawView and recursive nested JSON arg streaming', async () => {
    const initialCall: ToolCallState = {
      id: 'self-raw-1',
      name: 'nested_custom_tool',
      status: 'running',
      args: '{"config":{"prompt":"Write',
    }

    const SelfHost = defineComponent({
      props: {
        toolCall: { type: Object as PropType<ToolCallState>, required: true },
        compact: { type: Boolean, default: true },
      },
      setup(props) {
        provideRetainedStateStore()
        provideRetainedRow('row-raw')
        return () =>
          h(ToolCallRawView, {
            toolCall: props.toolCall,
            toolCallCompact: props.compact,
            status: 'running',
          })
      },
    })

    const wrapper = mount(SelfHost, {
      props: { toolCall: initialCall, compact: true },
      global: { plugins: [pinia] },
    })
    mounted = wrapper

    expect(wrapper.text()).toContain('Write')

    await wrapper.setProps({
      toolCall: {
        ...initialCall,
        args: '{"config":{"prompt":"Write a recursive streaming test"},"steps":["Step one',
      },
    })
    // Leaf field inside nested object paces instead of snapping on trailing "}".
    expect(wrapper.text()).not.toContain('recursive streaming test')

    await drainFrames()
    expect(wrapper.text()).toContain('Write a recursive streaming test')
    expect(wrapper.text()).toContain('[0]')
    expect(wrapper.text()).toContain('Step one')

    // Classic mode ToolCallSection also recurses into nested objects/arrays without snapping on trailing braces.
    const section = mount(ToolCallSection, {
      props: {
        label: 'Input',
        data: { nested: { message: 'Alpha' } },
        streaming: true,
      },
      global: { plugins: [pinia] },
    })
    await section.setProps({
      data: { nested: { message: 'Alpha beta gamma delta' } },
    })
    expect(section.text()).not.toContain('gamma delta')
    await drainFrames()
    expect(section.text()).toContain('Alpha beta gamma delta')
    section.unmount()
  })
})
