import { nextTick, reactive } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import type { Message, ToolCallState } from '@/features/chat/types'
import { useToolSourceStore } from '@/features/chat/stores/toolSourceStore'
import ToolSourcePane from './ToolSourcePane.vue'

function makeMessage(id: string, toolCalls: ToolCallState[]): Message {
  return {
    id,
    conversationId: 'conv-1',
    role: 'assistant',
    content: '',
    timestamp: 1,
    tool_calls: toolCalls,
  }
}

function makeCall(overrides: Partial<ToolCallState> = {}): ToolCallState {
  return {
    id: 'call-1',
    name: 'Write',
    args: '{"file_path": "/workspace/a.ts", "content": "line 1\\nline 2"}',
    result: 'File created successfully',
    status: 'done',
    ...overrides,
  }
}

describe('ToolSourcePane', () => {
  it('renders a single call with its identity, format rules, and no multi-call tablist', async () => {
    const call = makeCall()
    const store = useToolSourceStore()
    store.open({ anchorId: 'm-1', ids: [call.id], keyboard: false })

    const wrapper = mount(ToolSourcePane, {
      props: { messages: [makeMessage('m-1', [call])] },
    })
    await nextTick()

    expect(wrapper.get('h2').text()).toBe('工具原文')
    expect(wrapper.find('[role="tablist"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="tool-source-counter"]').exists()).toBe(false)
    expect(wrapper.find('footer').exists()).toBe(false)
    expect(wrapper.get('h3').text()).toBe('Write')
    expect(wrapper.get('[data-testid="tool-source-call-id"]').text()).toBe('call-1')
    expect(wrapper.text()).toContain('已完成')
    expect(wrapper.get('section[aria-label="输入"]').text()).toContain('JSON · 空格')
    expect(wrapper.text()).not.toContain('原文是一行')
    expect(wrapper.text()).not.toContain('屏幕文字均取自原文')
    expect(wrapper.text()).toContain('line 1')
    expect(wrapper.text()).toContain('File created successfully')
  })

  it('switches between multiple calls by click and keyboard roving arrows, resetting on reopen', async () => {
    const calls = [
      makeCall({ id: 'c-1', name: 'Read', args: '{"path":"a.ts"}', result: '1\talpha' }),
      makeCall({ id: 'c-2', name: 'Write', args: '{"path":"b.ts"}', result: 'ok' }),
      makeCall({ id: 'c-3', name: 'exec_command', args: '{"cmd":"ls"}', result: 'a.ts' }),
    ]
    const store = useToolSourceStore()
    store.open({ anchorId: 'm-1', ids: ['c-1', 'c-2', 'c-3'], keyboard: false })

    const wrapper = mount(ToolSourcePane, {
      attachTo: document.body,
      props: { messages: [makeMessage('m-1', calls)] },
    })
    await nextTick()

    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs).toHaveLength(3)
    expect(wrapper.get('[data-testid="tool-source-counter"]').text()).toBe('1 / 3')
    expect(wrapper.get('h3').text()).toBe('Read')

    await tabs[1]?.trigger('click')
    expect(wrapper.get('[data-testid="tool-source-counter"]').text()).toBe('2 / 3')
    expect(wrapper.get('h3').text()).toBe('Write')
    expect(tabs[1]?.attributes('aria-selected')).toBe('true')
    expect(tabs[0]?.attributes('tabindex')).toBe('-1')
    expect(tabs[1]?.attributes('tabindex')).toBe('0')

    // ArrowRight moves to tab 3; ArrowRight again wraps to tab 1; End jumps to tab 3.
    const tablist = wrapper.get('[role="tablist"]')
    await tablist.trigger('keydown', { key: 'ArrowRight' })
    expect(wrapper.get('h3').text()).toBe('exec_command')
    await tablist.trigger('keydown', { key: 'ArrowRight' })
    expect(wrapper.get('h3').text()).toBe('Read')
    await tablist.trigger('keydown', { key: 'End' })
    expect(wrapper.get('h3').text()).toBe('exec_command')

    // Opening a new request resets activeIndex back to 0.
    store.open({ anchorId: 'm-1', ids: ['c-1', 'c-2'], keyboard: false })
    await nextTick()
    expect(wrapper.get('[data-testid="tool-source-counter"]').text()).toBe('1 / 2')
    expect(wrapper.get('h3').text()).toBe('Read')
    wrapper.unmount()
  })

  it('shows all lifecycle statuses accurately, including aborted, waiting, notExecuted, and error', async () => {
    const cases: Array<{
      name: string
      call: ToolCallState
      runActive?: boolean
      expectedStatus: string
      expectedBody: string
    }> = [
      {
        name: 'running',
        call: makeCall({ id: 's-run', status: 'running', result: undefined }),
        runActive: true,
        expectedStatus: '运行中',
        expectedBody: '等待结果…',
      },
      {
        name: 'waiting',
        call: makeCall({
          id: 's-wait',
          status: 'running',
          result: undefined,
          meta: { askUser: { status: 'pending' } },
        }),
        runActive: true,
        expectedStatus: '等待你回应',
        expectedBody: '等待回应…',
      },
      {
        name: 'aborted',
        call: makeCall({ id: 's-abort', status: 'running', result: undefined }),
        runActive: false,
        expectedStatus: '已中止',
        expectedBody: '没有结果',
      },
      {
        name: 'abortedPendingAskUser',
        call: makeCall({
          id: 's-abort-ask',
          status: 'running',
          result: undefined,
          meta: { askUser: { status: 'pending' } },
        }),
        runActive: false,
        expectedStatus: '已中止',
        expectedBody: '没有结果',
      },
      {
        name: 'notExecuted',
        call: makeCall({ id: 's-skip', status: 'done', notExecuted: true, result: undefined }),
        runActive: false,
        expectedStatus: '未执行',
        expectedBody: '调用未执行',
      },
      {
        name: 'notExecutedUnfinishedArgs',
        call: makeCall({
          id: 's-skip-partial',
          status: 'done',
          args: '{"path":',
          notExecuted: true,
          result: undefined,
        }),
        runActive: false,
        expectedStatus: '未执行 · 参数未完成',
        expectedBody: '调用未执行',
      },
      {
        name: 'errorResult',
        call: makeCall({ id: 's-err', status: 'done', result: '{"error":"permission denied"}' }),
        runActive: false,
        expectedStatus: '失败',
        expectedBody: '"error":"permission denied"',
      },
      {
        name: 'transportError',
        call: makeCall({
          id: 's-terr',
          status: 'error',
          error: 'container unreachable',
          result: undefined,
        }),
        runActive: false,
        expectedStatus: '失败',
        expectedBody: 'container unreachable',
      },
      {
        name: 'errorStatusWithoutMessageOrJsonError',
        call: makeCall({
          id: 's-err-plain',
          status: 'error',
          error: undefined,
          result: 'plain exit failure',
        }),
        runActive: false,
        expectedStatus: '失败',
        expectedBody: 'plain exit failure',
      },
      {
        name: 'errorStatusWithoutResultOrMessage',
        call: makeCall({
          id: 's-err-empty',
          status: 'error',
          error: '',
          result: undefined,
        }),
        runActive: false,
        expectedStatus: '失败',
        expectedBody: '没有结果',
      },
    ]

    for (const tc of cases) {
      const store = useToolSourceStore()
      store.open({ anchorId: 'm-1', ids: [tc.call.id], keyboard: false })
      const wrapper = mount(ToolSourcePane, {
        props: { messages: [makeMessage('m-1', [tc.call])], runActive: tc.runActive },
      })
      await nextTick()
      expect(wrapper.text(), tc.name).toContain(tc.expectedStatus)
      expect(wrapper.text(), tc.name).toContain(tc.expectedBody)
      if (tc.name === 'abortedPendingAskUser') {
        expect(wrapper.text()).not.toContain('等待你回应')
      }
      if (tc.call.error) {
        expect(wrapper.get('[role="alert"]').text()).toContain(tc.call.error)
      }
      wrapper.unmount()
    }
  })

  it('copies the exact raw string and reports copy success and failure', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    })

    const rawArgs = '{"file_path":"/a.ts","content":"a\\nb"}'
    const rawResult = '1\tline one'
    const call = makeCall({ id: 'c-copy', name: 'Read', args: rawArgs, result: rawResult })
    const store = useToolSourceStore()
    store.open({ anchorId: 'm-1', ids: [call.id], keyboard: false })

    const wrapper = mount(ToolSourcePane, {
      props: { messages: [makeMessage('m-1', [call])] },
    })
    await nextTick()

    const copyInput = wrapper.get('button[aria-label="复制输入原文"]')
    await copyInput.trigger('click')
    await nextTick()
    expect(writeText).toHaveBeenCalledWith(rawArgs)
    expect(copyInput.text()).toContain('已复制')

    writeText.mockRejectedValueOnce(new Error('denied'))
    const copyOutput = wrapper.get('button[aria-label="复制输出原文"]')
    await copyOutput.trigger('click')
    await nextTick()
    expect(writeText).toHaveBeenCalledWith(rawResult)
    expect(copyOutput.text()).toContain('复制失败')
  })

  it('handles missing args, empty strings, re-encoded object args, WebSearch multiline snippets, images, and saved output notice', async () => {
    const call = makeCall({
      id: 'c-rich',
      name: 'WebSearch',
      args: { query: 'backoff' },
      result: 'Links: [{"title":"Doc","snippet":"first\\nsecond"}]',
      images: ['data:image/png;base64,AAA', 'data:image/png;base64,BBB'],
      meta: {
        toolOutput: {
          path: '/tmp/out.txt',
          environment_id: 'env-1',
          original_bytes: 50000,
          saved_bytes: 50000,
          complete: true,
          preview: '...',
        },
      },
    })
    const emptyCall = makeCall({ id: 'c-empty', name: 'Ping', args: undefined, result: '' })
    const store = useToolSourceStore()
    store.open({ anchorId: 'm-1', ids: [call.id, emptyCall.id], keyboard: false })

    const wrapper = mount(ToolSourcePane, {
      props: { messages: [makeMessage('m-1', [call, emptyCall])] },
    })
    await nextTick()

    const reencoded = wrapper.get('span[title="参数为对象，已按 JSON 重新编码"]')
    expect(reencoded.text()).toBe('已重编码')
    expect(wrapper.text()).not.toContain('不是原文')
    expect(wrapper.text()).toContain('first')
    expect(wrapper.text()).toContain('second')
    const imagesSection = wrapper.get('section[aria-label="图片"]')
    expect(imagesSection.text()).toContain('2 张')
    expect(imagesSection.text()).not.toContain('模型可见')
    const savedNotice = wrapper.get('button[aria-label*="查看保存内容"]')
    expect(savedNotice.text()).toContain('完整结果已保存')
    expect(savedNotice.text()).toContain('/tmp/out.txt')

    await wrapper.findAll('[role="tab"]')[1]?.trigger('click')
    expect(wrapper.text()).toContain('没有收到参数')
    expect(wrapper.find('button[aria-label="复制输入原文"]').exists()).toBe(false)
    expect(wrapper.find('button[aria-label="复制输出原文"]').exists()).toBe(true)
  })

  it('toggles the structured 显示约定 legend drawer from the header button without a bottom footer', async () => {
    const call = makeCall()
    const store = useToolSourceStore()
    store.open({ anchorId: 'm-1', ids: [call.id], keyboard: false })

    const wrapper = mount(ToolSourcePane, {
      props: { messages: [makeMessage('m-1', [call])] },
    })
    await nextTick()

    expect(wrapper.find('footer').exists()).toBe(false)
    const headerToggle = wrapper.get('button[aria-label="显示约定"]')
    expect(headerToggle.attributes('aria-expanded')).toBe('false')
    expect(wrapper.text()).not.toContain('JSON.stringify')

    await headerToggle.trigger('click')
    expect(headerToggle.attributes('aria-expanded')).toBe('true')
    expect(wrapper.text()).toContain('JSON.stringify')
    expect(wrapper.text()).toContain('Read / –')
    expect(wrapper.text()).toContain('Read 编号行原文为编号 + 制表符 + 正文；– 为无编号行')
    expect(wrapper.text()).toContain('JSON / · 空格')
    expect(wrapper.text()).toContain('紧凑单行或冒号逗号后各一空格；复制始终取精确原文')
    expect(wrapper.text()).not.toContain('屏幕上的字均取自原文')

    await headerToggle.trigger('click')
    expect(headerToggle.attributes('aria-expanded')).toBe('false')
  })

  it('consumes Escape, restores keyboard focus on close, marks closing inert, and follows live stream updates without resetting scroll', async () => {
    const trigger = document.createElement('button')
    document.body.appendChild(trigger)
    trigger.focus()

    const call = reactive(
      makeCall({ id: 'c-live', status: 'running', args: '{"a":"hello', result: undefined })
    )
    const store = useToolSourceStore()
    store.open({ anchorId: 'm-1', ids: [call.id], keyboard: true })

    const outerKeydown = vi.fn()
    const host = document.createElement('div')
    host.addEventListener('keydown', outerKeydown)
    document.body.appendChild(host)

    const wrapper = mount(ToolSourcePane, {
      attachTo: host,
      props: { messages: [makeMessage('m-1', [call])], runActive: true, closing: false },
    })
    await nextTick()

    const aside = wrapper.get('aside')
    expect(aside.attributes('inert')).toBeUndefined()

    const region = wrapper.get('[role="region"]')
    expect(document.activeElement).toBe(region.element)

    // Mutate call in place during streaming: scrollTop stays untouched.
    region.element.scrollTop = 180
    call.args = '{"a":"hello world"}'
    call.status = 'done'
    call.result = 'finished'
    await nextTick()
    expect(wrapper.text()).toContain('hello world')
    expect(wrapper.text()).toContain('finished')
    expect(region.element.scrollTop).toBe(180)

    // Escape closes and does not bubble to outer listeners.
    await aside.trigger('keydown', { key: 'Escape' })
    expect(wrapper.emitted('close')).toHaveLength(1)
    expect(outerKeydown).not.toHaveBeenCalled()

    // Closing flag applies aria-hidden and inert, and immediately restores keyboard focus.
    await wrapper.setProps({ closing: true })
    expect(aside.attributes('aria-hidden')).toBe('true')
    expect(aside.attributes()).toHaveProperty('inert')
    expect(document.activeElement).toBe(trigger)

    store.close()
    await nextTick()
    wrapper.unmount()
    host.remove()
    trigger.remove()
  })

  it('encodes compact vs spaced JSON in the single-line chip without subtitle notes', async () => {
    const compactCall = makeCall({ id: 'c-compact', args: '{"a":1,"b":2}' })
    const spacedCall = makeCall({ id: 'c-spaced', args: '{"a": 1, "b": 2}' })
    const multilineCall = makeCall({ id: 'c-multi', args: '{\n  "a": 1\n}' })
    const store = useToolSourceStore()
    store.open({
      anchorId: 'm-1',
      ids: [compactCall.id, spacedCall.id, multilineCall.id],
      keyboard: false,
    })

    const wrapper = mount(ToolSourcePane, {
      props: { messages: [makeMessage('m-1', [compactCall, spacedCall, multilineCall])] },
    })
    await nextTick()

    const inputSection = () => wrapper.get('section[aria-label="输入"]').text()
    expect(inputSection()).toContain('JSON')
    expect(inputSection()).not.toContain('JSON · 空格')
    expect(inputSection()).not.toContain('原文是一行')

    const tabs = wrapper.findAll('[role="tab"]')
    await tabs[1]?.trigger('click')
    expect(inputSection()).toContain('JSON · 空格')
    expect(inputSection()).not.toContain('原文是一行')

    await tabs[2]?.trigger('click')
    expect(inputSection()).toContain('文本')
    expect(inputSection()).not.toContain('含非常规空白')
    expect(inputSection()).not.toContain('不是完整的 JSON')
  })

  it('restores keyboard focus when unmounted immediately by a v-if host', async () => {
    const trigger = document.createElement('button')
    document.body.appendChild(trigger)
    trigger.focus()

    const call = makeCall({ id: 'c-unmount' })
    const store = useToolSourceStore()
    store.open({ anchorId: 'm-1', ids: [call.id], keyboard: true })

    const wrapper = mount(ToolSourcePane, {
      attachTo: document.body,
      props: { messages: [makeMessage('m-1', [call])] },
    })
    await nextTick()

    expect(document.activeElement).toBe(wrapper.get('[role="region"]').element)

    // Simulate ChatLayout's v-if="toolSourceRequest" unmounting the pane on close.
    wrapper.unmount()
    expect(document.activeElement).toBe(trigger)

    trigger.remove()
  })

  it('prefers the anchor message when two messages in the same turn reuse a call ID', async () => {
    const first = makeCall({
      id: 'dup-1',
      name: 'Read',
      args: '{"path":"first.ts"}',
      result: '1\ta',
    })
    const second = makeCall({
      id: 'dup-1',
      name: 'Write',
      args: '{"path":"second.ts"}',
      result: 'written',
    })
    const messages = [makeMessage('m-1', [first]), makeMessage('m-2', [second])]
    const store = useToolSourceStore()
    store.open({ anchorId: 'm-2', ids: ['dup-1'], keyboard: false })

    const wrapper = mount(ToolSourcePane, { props: { messages } })
    await nextTick()
    expect(wrapper.get('h3').text()).toBe('Write')
    expect(wrapper.text()).toContain('second.ts')

    store.open({ anchorId: 'm-1', ids: ['dup-1'], keyboard: false })
    await nextTick()
    expect(wrapper.get('h3').text()).toBe('Read')
    expect(wrapper.text()).toContain('first.ts')
  })

  it('disambiguates duplicate call IDs across merged messages via per-target messageId', async () => {
    const first = makeCall({
      id: 'same',
      name: 'Read',
      args: '{"path":"first.ts"}',
      result: '1\ta',
    })
    const second = makeCall({
      id: 'same',
      name: 'Read',
      args: '{"path":"second.ts"}',
      result: '1\tb',
    })
    const messages = [makeMessage('msg1', [first]), makeMessage('msg2', [second])]
    const store = useToolSourceStore()

    // Targeting the second message opens second.ts even when anchorId points to msg1.
    store.open({
      anchorId: 'msg1',
      ids: ['same'],
      targets: [{ id: 'same', messageId: 'msg2' }],
      keyboard: false,
    })
    const wrapper = mount(ToolSourcePane, { props: { messages } })
    await nextTick()
    expect(wrapper.find('[role="tablist"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('second.ts')
    expect(wrapper.text()).not.toContain('first.ts')

    // Opening the whole merged group with both targets renders both tabs in order.
    store.open({
      anchorId: 'msg1',
      ids: ['same', 'same'],
      targets: [
        { id: 'same', messageId: 'msg1' },
        { id: 'same', messageId: 'msg2' },
      ],
      keyboard: false,
    })
    await nextTick()
    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs).toHaveLength(2)
    expect(wrapper.get('[data-testid="tool-source-counter"]').text()).toBe('1 / 2')
    expect(wrapper.text()).toContain('first.ts')

    await tabs[1]?.trigger('click')
    expect(wrapper.get('[data-testid="tool-source-counter"]').text()).toBe('2 / 2')
    expect(wrapper.text()).toContain('second.ts')
    wrapper.unmount()
  })

  it('counts every image a Read result carries, one that failed to sign included', async () => {
    const call = makeCall({
      id: 'c-read',
      name: 'Read',
      args: '{"file_path": "attachment:/n1/0"}',
      result: 'Read image',
      images: ['https://s3.example.test/a.png'],
      imageItems: [
        { src: 'https://s3.example.test/a.png', ref: 'attachment:/t1/0' },
        { src: '', s3Key: 'u/o1/images/b.png', ref: 'attachment:/t1/1' },
      ],
    })
    const store = useToolSourceStore()
    store.open({ anchorId: 'm-r', ids: [call.id], keyboard: false })
    const wrapper = mount(ToolSourcePane, {
      props: { messages: [makeMessage('m-r', [call])] },
    })
    await nextTick()
    expect(wrapper.get('section[aria-label="图片"]').text()).toContain('2 张')
    wrapper.unmount()
  })
})
