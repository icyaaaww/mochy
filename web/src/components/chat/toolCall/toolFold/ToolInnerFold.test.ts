import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import type { ToolCallState } from '@/features/chat/types'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import ToolCallBubble from '../ToolCallBubble.vue'

let mounted: VueWrapper | undefined
afterEach(() => {
  mounted?.unmount()
  mounted = undefined
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

function mountBubble(
  toolCall: ToolCallState,
  props: Record<string, unknown> = {},
  prepare?: () => void
) {
  const pinia = createPinia()
  setActivePinia(pinia)
  prepare?.()
  mounted = mount(ToolCallBubble, {
    attachTo: document.body,
    props: { toolCall, autoDetails: 'collapsed', ...props },
    global: {
      plugins: [pinia],
      stubs: { ToolCallDetailsTransition: { template: '<slot />' } },
    },
  })
  return mounted
}

const disclosure = (wrapper: VueWrapper) =>
  wrapper.get('[aria-label="展开工具详情"], [aria-label="收起工具详情"]')

const searchCall = (count: number): ToolCallState => ({
  id: 'ws-1',
  name: 'WebSearch',
  status: 'done',
  args: JSON.stringify({ query: 'backoff' }),
  result:
    'Web search results for query: "backoff"\n\nLinks: ' +
    JSON.stringify(
      Array.from({ length: count }, (_, i) => ({
        title: `Hit ${i + 1}`,
        url: `https://example.com/${i + 1}`,
        snippet: `Snippet ${i + 1}`,
      }))
    ),
})

const grepCall = (count: number): ToolCallState => ({
  id: 'gr-1',
  name: 'Grep',
  status: 'done',
  args: JSON.stringify({ pattern: 'retry', path: 'src' }),
  result:
    `Found ${count} files\n` +
    Array.from({ length: count }, (_, i) => `src/f${i + 1}.ts`).join('\n'),
})

const stdinCall = (lines: number): ToolCallState => ({
  id: 'st-1',
  name: 'write_stdin',
  status: 'done',
  args: JSON.stringify({
    session_id: 's-1',
    chars: Array.from({ length: lines }, (_, i) => `input line ${i + 1}`).join('\n'),
  }),
  result: 'Wall time: 0.01 seconds\nOutput:\nok\n',
})

const writeCall = (lines: number): ToolCallState => ({
  id: 'wr-1',
  name: 'Write',
  status: 'done',
  args: JSON.stringify({
    file_path: '/workspace/out.ts',
    content: Array.from({ length: lines }, (_, i) => `const line${i + 1} = ${i + 1}`).join('\n'),
  }),
  result: 'ok',
})

const readCall = (lines: number): ToolCallState => ({
  id: 'rd-1',
  name: 'Read',
  status: 'done',
  args: JSON.stringify({ file_path: '/workspace/in.ts' }),
  result: Array.from({ length: lines }, (_, i) => `${i + 1}\tconst line${i + 1} = ${i + 1}`).join(
    '\n'
  ),
})

describe('ToolInnerFold across tool views', () => {
  it('folds WebSearch past 4 results, expands all, and collapses again on outer reopen', async () => {
    const wrapper = mountBubble(searchCall(8))
    await disclosure(wrapper).trigger('click')

    // Resting folded mounts only 5 rows (4 whole + half of 5th) and shows "+4".
    expect(wrapper.findAll('a[href]')).toHaveLength(5)
    expect(wrapper.text()).toContain('+4')
    const toggle = wrapper.get('[aria-label="展开全部内容"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(toggle.attributes('data-share-ui')).toBe('true')

    await toggle.trigger('click')
    expect(wrapper.findAll('a[href]')).toHaveLength(8)
    expect(wrapper.text()).not.toContain('+4')
    expect(wrapper.get('[aria-label="收起内容"]').attributes('aria-expanded')).toBe('true')

    // Outer close + reopen resets the inner fold back to collapsed.
    await disclosure(wrapper).trigger('click')
    await disclosure(wrapper).trigger('click')
    expect(wrapper.get('[aria-label="展开全部内容"]').attributes('aria-expanded')).toBe('false')
    expect(wrapper.findAll('a[href]')).toHaveLength(5)
  })

  it('keeps WebSearch rows mounted while the closing height spring is in flight', async () => {
    let now = 0
    const pending: Array<(t: number) => void> = []
    vi.spyOn(performance, 'now').mockImplementation(() => now)
    vi.stubGlobal('requestAnimationFrame', (cb: (t: number) => void) => pending.push(cb))
    vi.stubGlobal('cancelAnimationFrame', () => {
      pending.length = 0
    })
    vi.stubGlobal('matchMedia', () => ({
      matches: false,
      addEventListener() {},
      removeEventListener() {},
    }))
    // jsdom reports 0px boxes, which settles the spring synchronously; give the fold body
    // distinct open vs folded heights so the height spring actually runs across frames.
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
      this: HTMLElement
    ) {
      const toggle = this.parentElement?.querySelector('[aria-expanded]')
      const height = toggle ? (toggle.getAttribute('aria-expanded') === 'true' ? 200 : 80) : 0
      return {
        x: 0,
        y: 0,
        top: 0,
        left: 0,
        bottom: height,
        right: 400,
        width: 400,
        height,
        toJSON: () => ({}),
      }
    })

    const wrapper = mountBubble(searchCall(8))
    await disclosure(wrapper).trigger('click')
    await wrapper.get('[aria-label="展开全部内容"]').trigger('click')
    // Drain opening spring.
    for (let i = 0; i < 60; i++) {
      now += 16.67
      for (const cb of pending.splice(0)) cb(now)
    }
    expect(wrapper.findAll('a[href]')).toHaveLength(8)

    // Start closing: rows 6..8 stay mounted across nextTick while the spring runs.
    await wrapper.get('[aria-label="收起内容"]').trigger('click')
    await nextTick()
    expect(wrapper.findAll('a[href]')).toHaveLength(8)

    // Once the spring rests, extra rows unmount cleanly.
    for (let i = 0; i < 60; i++) {
      now += 16.67
      for (const cb of pending.splice(0)) cb(now)
    }
    await nextTick()
    expect(wrapper.findAll('a[href]')).toHaveLength(5)
  })

  it('folds Grep results past 4 rows and resets on outer reopen', async () => {
    const wrapper = mountBubble(grepCall(7))
    await disclosure(wrapper).trigger('click')

    expect(wrapper.text()).toContain('src/f5.ts')
    expect(wrapper.text()).not.toContain('src/f6.ts')
    await wrapper.get('[aria-label="展开全部内容"]').trigger('click')
    expect(wrapper.text()).toContain('src/f7.ts')

    await disclosure(wrapper).trigger('click')
    await disclosure(wrapper).trigger('click')
    expect(wrapper.get('[aria-label="展开全部内容"]').attributes('aria-expanded')).toBe('false')
    expect(wrapper.text()).not.toContain('src/f6.ts')
  })

  it('folds long write_stdin input and resets on outer reopen', async () => {
    const wrapper = mountBubble(stdinCall(6))
    await disclosure(wrapper).trigger('click')

    const toggle = wrapper.get('[aria-label="展开全部内容"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    await toggle.trigger('click')
    expect(wrapper.get('[aria-label="收起内容"]').attributes('aria-expanded')).toBe('true')

    await disclosure(wrapper).trigger('click')
    await disclosure(wrapper).trigger('click')
    expect(wrapper.get('[aria-label="展开全部内容"]').attributes('aria-expanded')).toBe('false')
  })

  it('never re-expands a reader-folded block on outer reopen when preference is always-expand', async () => {
    const wrapper = mountBubble(searchCall(7), {}, () => {
      usePreferenceStore().secondaryLongContentAutoCollapse = false
    })
    await disclosure(wrapper).trigger('click')

    expect(wrapper.findAll('a[href]')).toHaveLength(7)
    await wrapper.get('[aria-label="收起内容"]').trigger('click')
    expect(wrapper.get('[aria-label="展开全部内容"]').attributes('aria-expanded')).toBe('false')

    await disclosure(wrapper).trigger('click')
    await disclosure(wrapper).trigger('click')
    expect(wrapper.get('[aria-label="展开全部内容"]').attributes('aria-expanded')).toBe('false')
  })

  it('expands new inner folds and omits toggles during share export', () => {
    const wrapper = mountBubble(grepCall(7), { autoDetails: undefined, expandDetails: true })
    expect(wrapper.text()).toContain('src/f7.ts')
    expect(wrapper.find('[aria-label="展开全部内容"]').exists()).toBe(false)
    expect(wrapper.find('[aria-label="收起内容"]').exists()).toBe(false)
  })

  it('pins long Write folds to bottom, Read folds to top, and toggles/resets cleanly', async () => {
    const writeWrapper = mountBubble(writeCall(8))
    await disclosure(writeWrapper).trigger('click')
    expect(writeWrapper.get('[data-fold-pin]').attributes('data-fold-pin')).toBe('bottom')
    const writeToggle = writeWrapper.get('[aria-label="展开全部内容"]')
    expect(writeToggle.attributes('aria-expanded')).toBe('false')
    await writeToggle.trigger('click')
    expect(writeWrapper.get('[aria-label="收起内容"]').attributes('aria-expanded')).toBe('true')
    await disclosure(writeWrapper).trigger('click')
    await disclosure(writeWrapper).trigger('click')
    expect(writeWrapper.get('[aria-label="展开全部内容"]').attributes('aria-expanded')).toBe(
      'false'
    )
    writeWrapper.unmount()

    const readWrapper = mountBubble(readCall(8))
    await disclosure(readWrapper).trigger('click')
    expect(readWrapper.get('[data-fold-pin]').attributes('data-fold-pin')).toBe('top')
  })
})
