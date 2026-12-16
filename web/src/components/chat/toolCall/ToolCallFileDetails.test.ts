import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, describe, expect, it } from 'vitest'
import { nextTick } from 'vue'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { installRafClock, type RafClock } from '@/test/rafClock'
import ToolCallFileDetails from './ToolCallFileDetails.vue'
import ToolCallFileGroupBubble from './ToolCallFileGroupBubble.vue'
import ToolCallWriteFileView from './ToolCallWriteFileView.vue'
import { buildFriendlyToolView, type FriendlyWriteView } from './toolCallFriendly'

// Requirements: the open pane lays a file tool out as its hover preview does. An edit
// is a diff: removed lines on red with "-", added lines on green with "+". Read and
// Write content is numbered lines. With no file text yet it shows the formatted args;
// before any args stream in it renders empty, without throwing.
type View = NonNullable<ReturnType<typeof buildFriendlyToolView>>
const view = (name: string, args: unknown, result?: unknown) =>
  buildFriendlyToolView(name, args, result) as Extract<View, { kind: 'read' | 'write' | 'edit' }>
const writeView = (args: unknown) => buildFriendlyToolView('Write', args) as FriendlyWriteView
let mounted: VueWrapper | undefined
let rafClock: RafClock | undefined
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  rafClock?.restore()
  rafClock = undefined
})

function setupRafClock() {
  const clock = installRafClock()
  rafClock = clock
  const step = async (ms = 16) => {
    clock.flushFrame(ms)
    await nextTick()
  }
  const drain = async (maxFrames = 200) => {
    clock.drain(maxFrames)
    await nextTick()
  }
  return { step, drain, pendingCount: () => clock.rafQueue.size }
}

const mountDetails = (
  name: string,
  args: unknown,
  result?: unknown,
  extraProps: Record<string, unknown> = {}
) => {
  const pinia = createPinia()
  setActivePinia(pinia)
  mounted = mount(ToolCallFileDetails, {
    props: { view: view(name, args, result), args, ...extraProps },
    global: {
      plugins: [pinia],
      stubs: { ToolCallDetailsTransition: { template: '<div><slot /></div>' } },
    },
  })
  return mounted
}
const pane = (wrapper: ReturnType<typeof mountDetails>) => wrapper.get('[data-tool-file-details]')
const cells = (row: Element) => [...row.children].map((cell) => cell.textContent?.trim())
// [side, sign, text] for each diff row, in order (handles 2-col compact and 3-col numbered rows).
const diffRows = (wrapper: ReturnType<typeof mountDetails>) =>
  wrapper.findAll('[data-diff]').flatMap((group) =>
    [...group.element.children].map((row) => {
      const cols = cells(row)
      return [group.attributes('data-diff'), cols[cols.length - 2], cols[cols.length - 1]]
    })
  )
// [number, text] for each numbered line, in order.
const numberedRows = (wrapper: ReturnType<typeof mountDetails>) =>
  pane(wrapper)
    .findAll('[data-file-line]')
    .map((span) => cells(span.element))

describe('ToolCallFileDetails', () => {
  it('shows an edit as a diff: removed lines red with "-", added lines green with "+"', () => {
    const wrapper = mountDetails('Edit', {
      file_path: '/a.ts',
      old_string: 'one\ntwo',
      new_string: 'uno',
    })
    expect(diffRows(wrapper)).toEqual([
      ['old', '-', 'one'],
      ['old', '-', 'two'],
      ['new', '+', 'uno'],
    ])
    expect(wrapper.get('[data-diff="old"]').classes()).toContain('bg-danger-soft')
    expect(wrapper.get('[data-diff="new"]').classes()).toContain('bg-ok-soft')
  })

  it('shows every edit of a multi-edit, and only the side an edit has', () => {
    const wrapper = mountDetails('MultiEdit', {
      file_path: '/a.ts',
      edits: [
        { old_string: 'a', new_string: 'b' },
        { old_string: '', new_string: 'inserted' },
      ],
    })
    expect(diffRows(wrapper)).toEqual([
      ['old', '-', 'a'],
      ['new', '+', 'b'],
      ['new', '+', 'inserted'],
    ])
  })

  it('shows the edit while its new text is still streaming in', () => {
    const wrapper = mountDetails('Edit', { file_path: '/a.ts', old_string: 'a' })
    expect(diffRows(wrapper)).toEqual([['old', '-', 'a']])
  })

  it('shows written content as numbered lines', () => {
    const wrapper = mountDetails('Write', { file_path: '/a.ts', content: 'line 1\nline 2\n' })
    expect(numberedRows(wrapper)).toEqual([
      ['1', 'line 1'],
      ['2', 'line 2'],
    ])
    expect(wrapper.find('[data-diff]').exists()).toBe(false)
  })

  it('shows read content as numbered lines', () => {
    const wrapper = mountDetails('Read', { file_path: '/a.ts' }, '3\tc\n4\td')
    expect(numberedRows(wrapper)).toEqual([
      ['3', 'c'],
      ['4', 'd'],
    ])
  })

  it.each([
    ['Read', { file_path: '/a.ts' }],
    ['Write', { file_path: '/a.ts' }],
    ['Edit', { file_path: '/a.ts' }],
  ])('%s falls back to the formatted args while there is no file text', (name, args) => {
    expect(pane(mountDetails(name, args)).text()).toBe(JSON.stringify(args, null, 2))
  })

  it('renders empty before any args have streamed in', () => {
    expect(pane(mountDetails('Read', undefined)).text()).toBe('')
  })

  it('hides the pane when not expanded', async () => {
    const wrapper = mountDetails('Edit', { file_path: '/a.ts', old_string: 'a', new_string: 'b' })
    await wrapper.setProps({ expanded: false })
    expect((pane(wrapper).element as HTMLElement).style.display).toBe('none')
  })

  it('folds long Read content by default and expands it on click', async () => {
    const longRead = Array.from({ length: 8 }, (_, i) => `${i + 1}\tline ${i + 1}`).join('\n')
    const wrapper = mountDetails('Read', { file_path: '/a.ts' }, longRead)
    expect(wrapper.get('[data-fold-pin]').attributes('data-fold-pin')).toBe('top')
    const toggle = wrapper.get('[aria-label="展开全部内容"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    await toggle.trigger('click')
    expect(wrapper.get('[aria-label="收起内容"]').attributes('aria-expanded')).toBe('true')
  })

  it('pins long Write content to bottom and toggles expand/collapse cleanly', async () => {
    const longWrite = Array.from({ length: 8 }, (_, i) => `line ${i + 1}`).join('\n')
    const wrapper = mountDetails('Write', { file_path: '/a.ts', content: longWrite })
    expect(wrapper.get('[data-fold-pin]').attributes('data-fold-pin')).toBe('bottom')
    const toggle = wrapper.get('[aria-label="展开全部内容"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    await toggle.trigger('click')
    expect(wrapper.get('[aria-label="收起内容"]').attributes('aria-expanded')).toBe('true')
    await wrapper.get('[aria-label="收起内容"]').trigger('click')
    expect(wrapper.get('[aria-label="展开全部内容"]').attributes('aria-expanded')).toBe('false')
  })

  it('keeps Write row DOM nodes intact across intra-line appends and settles fades after 180ms', async () => {
    const clock = setupRafClock()
    const firstArgs = { file_path: '/a.ts', content: 'const ' }
    const wrapper = mountDetails('Write', firstArgs, undefined, { argsStreaming: true })

    const firstRowEl = wrapper.get('[data-file-line]').element
    expect(firstRowEl.children[1]?.textContent).toBe('const ')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)

    const secondArgs = { file_path: '/a.ts', content: 'const value = 1\nnext()' }
    await wrapper.setProps({ view: view('Write', secondArgs), args: secondArgs })

    // Paced on rAF: not yet released synchronously.
    expect(wrapper.get('[data-file-line]').element.children[1]?.textContent).toBe('const ')

    // Step frames until the appended chars release and enter an active fade (0 < opacity < 1).
    let sawActiveFade = false
    for (let i = 0; i < 20; i++) {
      await clock.step(16)
      const activeOps = wrapper
        .findAll('[data-stream-fade]')
        .map((span) => Number((span.element as HTMLElement).style.opacity))
        .filter((op) => op > 0 && op < 1)
      if (activeOps.length > 0) {
        sawActiveFade = true
        break
      }
    }
    expect(sawActiveFade).toBe(true)

    const rows = wrapper.findAll('[data-file-line]')
    expect(rows[0]?.element).toBe(firstRowEl)

    // Line 1 gutter never fades on intra-line appends; settled prefix stays bare text.
    const gutter1 = rows[0]?.element.children[0] as HTMLElement | undefined
    expect(gutter1?.style.opacity).toBe('')

    // Drain until line 2 appears and verify its gutter fades before settling.
    let sawLine2Fade = false
    for (let i = 0; i < 60 && clock.pendingCount() > 0; i++) {
      await clock.step(16)
      const currentRows = wrapper.findAll('[data-file-line]')
      if (currentRows.length > 1) {
        const gutter2 = currentRows[1]?.element.children[0] as HTMLElement | undefined
        if (gutter2 && gutter2.style.opacity !== '') {
          const op = Number(gutter2.style.opacity)
          expect(op).toBeGreaterThanOrEqual(0)
          expect(op).toBeLessThan(1)
          if (op > 0) sawLine2Fade = true
        }
      }
      if (sawLine2Fade && currentRows[1]?.element.textContent?.includes('next()')) break
    }
    expect(sawLine2Fade).toBe(true)

    await clock.drain()
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)
    expect(numberedRows(wrapper)).toEqual([
      ['1', 'const value = 1'],
      ['2', 'next()'],
    ])
    expect(wrapper.findAll('[data-file-line]')[0]?.element).toBe(firstRowEl)
    const settledGutter2 = wrapper.findAll('[data-file-line]')[1]?.element.children[0] as
      | HTMLElement
      | undefined
    expect(settledGutter2?.style.opacity).toBe('')
  })

  it.each(['Write', 'Edit'])(
    'does not flash raw JSON for %s while argsStreaming is true without file text',
    (name) => {
      const wrapper = mountDetails(name, { file_path: '/a.ts' }, undefined, { argsStreaming: true })
      expect(pane(wrapper).find('pre').exists()).toBe(false)
      expect(pane(wrapper).text()).toBe('')
    }
  )

  it('passes argsStreaming to ToolCallFileDetails for grouped Write calls', async () => {
    const clock = setupRafClock()
    setActivePinia(createPinia())
    const wrapper = (mounted = mount(ToolCallFileGroupBubble, {
      props: {
        kind: 'write',
        toolCalls: [
          {
            id: 'w1',
            name: 'Write',
            status: 'running',
            args: { file_path: '/workspace/a.ts' },
          },
        ],
        autoDetails: 'expanded',
        autoExpandedToolIds: new Set(['w1']),
      },
      global: {
        stubs: { ToolCallDetailsTransition: { template: '<div><slot /></div>' } },
      },
    }))

    const details = wrapper.getComponent(ToolCallFileDetails)
    expect(details.props('argsStreaming')).toBe(true)
    expect(wrapper.get('[data-tool-file-details]').find('pre').exists()).toBe(false)

    await wrapper.setProps({
      toolCalls: [
        {
          id: 'w1',
          name: 'Write',
          status: 'running',
          args: { file_path: '/workspace/a.ts', content: 'line 1\nline 2\nline 3\nline 4' },
        },
      ],
    })
    await clock.drain()
    expect(wrapper.get('[data-fold-pin]').attributes('data-fold-pin')).toBe('bottom')
    expect(wrapper.findAll('[data-file-line]')).toHaveLength(4)
  })

  it('auto-scrolls Write floating hover preview to bottom while streaming unless user scrolled up', async () => {
    const clock = setupRafClock()
    const initial = writeView({ file_path: '/a.ts', content: 'line 1\nline 2' })
    const wrapper = (mounted = mount(ToolCallWriteFileView, {
      attachTo: document.body,
      props: {
        write: initial,
        variant: 'row',
        isRunning: true,
        argsStreaming: true,
      },
      global: {
        stubs: { Teleport: false, ToolCallPreviewTransition: { template: '<div><slot /></div>' } },
      },
    }))

    await wrapper.get('[aria-label="/a.ts 预览"]').trigger('mouseenter')
    await nextTick()
    await nextTick()

    const body = document.body.querySelector('[data-file-line]')?.parentElement as HTMLElement
    expect(body).toBeTruthy()
    const clientHeight = 100
    let scrollTop = 300
    Object.defineProperty(body, 'scrollHeight', {
      configurable: true,
      get: () => {
        const lineCount = body.querySelectorAll('[data-file-line]').length
        if (lineCount >= 5) return 600
        if (lineCount >= 3) return 500
        return 400
      },
    })
    Object.defineProperty(body, 'clientHeight', { configurable: true, get: () => clientHeight })
    Object.defineProperty(body, 'scrollTop', {
      configurable: true,
      get: () => scrollTop,
      set: (v: number) => {
        scrollTop = v
      },
    })

    await wrapper.setProps({
      write: writeView({ file_path: '/a.ts', content: 'line 1\nline 2\nline 3\nline 4' }),
    })
    await clock.drain()
    await nextTick()
    expect(scrollTop).toBe(500)

    // Simulate user scrolling up (> 24px from bottom).
    scrollTop = 10
    await wrapper.setProps({
      write: writeView({
        file_path: '/a.ts',
        content: 'line 1\nline 2\nline 3\nline 4\nline 5',
      }),
    })
    await clock.drain()
    await nextTick()
    expect(scrollTop).toBe(10)
  })

  it('keeps Write hover preview pinned to bottom while draining after argsStreaming flips to false', async () => {
    const clock = setupRafClock()
    const wrapper = (mounted = mount(ToolCallWriteFileView, {
      attachTo: document.body,
      props: {
        write: writeView({ file_path: '/a.ts', content: 'line 1\nline 2' }),
        variant: 'row',
        isRunning: true,
        argsStreaming: true,
      },
      global: {
        stubs: { Teleport: false, ToolCallPreviewTransition: { template: '<div><slot /></div>' } },
      },
    }))

    await wrapper.get('[aria-label="/a.ts 预览"]').trigger('mouseenter')
    await nextTick()
    await nextTick()

    const body = document.body.querySelector('[data-file-line]')?.parentElement as HTMLElement
    expect(body).toBeTruthy()
    const clientHeight = 100
    let scrollTop = 300
    Object.defineProperty(body, 'scrollHeight', {
      configurable: true,
      get: () => (body.querySelectorAll('[data-file-line]').length >= 3 ? 520 : 400),
    })
    Object.defineProperty(body, 'clientHeight', { configurable: true, get: () => clientHeight })
    Object.defineProperty(body, 'scrollTop', {
      configurable: true,
      get: () => scrollTop,
      set: (v: number) => {
        scrollTop = v
      },
    })

    await wrapper.setProps({
      write: writeView({
        file_path: '/a.ts',
        content: 'line 1\nline 2\nline 3\nline 4\nline 5\nline 6',
      }),
    })
    await clock.step(16)
    expect(body.querySelectorAll('[data-file-line]').length).toBeLessThan(6)

    // argsStreaming flips to false mid-drain while queued tail is still pending.
    await wrapper.setProps({ argsStreaming: false, isRunning: false })
    await clock.drain()
    await nextTick()
    expect(body.querySelectorAll('[data-file-line]')).toHaveLength(6)
    expect(scrollTop).toBe(520)
  })

  it('streams raw fallback arguments smoothly inside ToolCallFileGroupBubble', async () => {
    const clock = setupRafClock()
    setActivePinia(createPinia())
    usePreferenceStore().toolCallCompact = true
    const doneRawFallback = {
      id: 'r0',
      name: 'Read',
      status: 'done' as const,
      args: {},
      result: 'unexpected',
    }
    const wrapper = (mounted = mount(ToolCallFileGroupBubble, {
      props: {
        kind: 'read',
        toolCalls: [
          doneRawFallback,
          {
            id: 'r1',
            name: 'Read',
            status: 'running',
            args: { custom: 'alpha' },
          },
        ],
        autoDetails: 'expanded',
        autoExpandedToolIds: new Set(['r0', 'r1']),
      },
      global: {
        stubs: { ToolCallDetailsTransition: { template: '<div><slot /></div>' } },
      },
    }))

    expect(wrapper.text()).toContain('alpha')
    await wrapper.setProps({
      toolCalls: [
        doneRawFallback,
        {
          id: 'r1',
          name: 'Read',
          status: 'running',
          args: { custom: 'alpha beta gamma' },
        },
      ],
    })
    // Paced on rAF: does not dump full string synchronously.
    expect(wrapper.text()).not.toContain('gamma')

    await clock.drain()
    expect(wrapper.text()).toContain('alpha beta gamma')
  })
})
