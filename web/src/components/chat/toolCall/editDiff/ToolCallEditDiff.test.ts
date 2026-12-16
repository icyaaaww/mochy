import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, describe, expect, it } from 'vitest'
import { h, nextTick, ref } from 'vue'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { installRafClock, type RafClock } from '@/test/rafClock'
import ToolCallEditDiff from '../ToolCallEditDiff.vue'
import ToolCallEditView from '../ToolCallEditView.vue'
import type { FriendlyEditItem, FriendlyEditView } from '../toolCallFriendly'
import { provideRetainedRow, provideRetainedStateStore } from '../../retainedState'
import {
  provideToolInnerFoldExpand,
  useToolAutoDisclosure,
  type ToolAutoDetails,
} from '../useToolAutoDisclosure'
import { splitEditStrings } from './editDiff'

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
  return { step, drain }
}

function makeEdit(
  oldText: string,
  newText: string,
  opts: { index?: number; startLine?: number; replaceAll?: boolean } = {}
): FriendlyEditItem {
  const index = opts.index ?? 1
  const startLine = opts.startLine ?? 0
  const { oldLines, newLines } = splitEditStrings(oldText, newText)
  const build = (lines: string[], side: string) =>
    lines.map((text, i) => ({
      id: `${index}-${side}-${i}-${text}`,
      lineNumber: startLine > 0 ? String(startLine + i) : '',
      text,
    }))
  return {
    id: `e-${index}`,
    index,
    startLine,
    oldString: oldText,
    newString: newText,
    oldLines: build(oldLines, 'old'),
    newLines: build(newLines, 'new'),
    oldPreview: '',
    newPreview: '',
    summary: '',
    replaceAll: opts.replaceAll ?? false,
  }
}

const rowCells = (row: Element) => [...row.children].map((cell) => cell.textContent?.trim() ?? '')
const diffRows = (wrapper: VueWrapper) =>
  wrapper.findAll('[data-diff]').flatMap((band) =>
    [...band.element.children].map((row) => {
      const cells = rowCells(row)
      return [band.attributes('data-diff'), ...cells]
    })
  )

describe('ToolCallEditDiff', () => {
  it('trims common leading/trailing lines, keeps 1 context line each side, and omits empty line-number gutters', () => {
    const edit = makeEdit(
      '} catch (error) {\n  lastError = error\n  await sleep(ms)\n}',
      '} catch (error) {\n  lastError = error\n  if (done) break\n  await sleep(ms)\n}'
    )
    // Hover preview mode (foldable=false) works without Pinia.
    const wrapper = (mounted = mount(ToolCallEditDiff, { props: { edits: [edit] } }))

    expect(diffRows(wrapper)).toEqual([
      ['context', '', 'lastError = error'],
      ['new', '+', 'if (done) break'],
      ['context', '', 'await sleep(ms)'],
    ])
    expect(wrapper.find('[data-diff="old"]').exists()).toBe(false)
    expect(wrapper.find('button').exists()).toBe(false)
  })

  it('keeps line numbers when legacy MultiEdit provides startLine', () => {
    const edit = makeEdit('a\nb\nc', 'a\nb1\nb2\nc', { startLine: 10 })
    const wrapper = (mounted = mount(ToolCallEditDiff, { props: { edits: [edit] } }))

    expect(diffRows(wrapper)).toEqual([
      ['context', '10', '', 'a'],
      ['old', '11', '-', 'b'],
      ['new', '11', '+', 'b1'],
      ['new', '12', '+', 'b2'],
      ['context', '13', '', 'c'],
    ])
  })

  it('highlights inline changed spans on small paired edits and renders replace_all chip', () => {
    const edit = makeEdit('const limit = 3', 'const limit = 4', { replaceAll: true })
    const wrapper = (mounted = mount(ToolCallEditDiff, { props: { edits: [edit] } }))

    expect(wrapper.get('[data-diff-replace-all]').text()).toBe('全部替换')
    expect(wrapper.findAll('[data-diff-inline]').map((el) => el.text())).toEqual(['3', '4'])
  })

  it('does not fold 4-line edits (1-line replace with before and after context)', () => {
    setActivePinia(createPinia())
    const edit = makeEdit('top\nctx1\noldLine\nctx2\nbot', 'top\nctx1\nnewLine\nctx2\nbot')
    const wrapper = (mounted = mount(ToolCallEditDiff, {
      props: { edits: [edit], foldable: true },
    }))

    expect(wrapper.get('[data-diff-fold]').attributes('data-diff-fold')).toBe('none')
    expect(wrapper.get('[data-folded]').attributes('data-folded')).toBe('false')
    expect(wrapper.find('button').exists()).toBe(false)
  })

  it('folds >4-line one-sided edits in single mode under one button', async () => {
    setActivePinia(createPinia())
    const edit = makeEdit('a\nz', 'a\n1\n2\n3\n4\n5\nz')
    const wrapper = (mounted = mount(ToolCallEditDiff, {
      props: { edits: [edit], foldable: true },
    }))

    const host = wrapper.get('[data-diff-fold]')
    expect(host.attributes('data-diff-fold')).toBe('single')
    expect(host.attributes('data-folded')).toBe('true')

    const toggles = wrapper.findAll('button')
    expect(toggles).toHaveLength(1)
    const toggleBtn = wrapper.get('button')
    expect(toggleBtn.attributes('aria-expanded')).toBe('false')
    expect(toggleBtn.attributes('data-share-ui')).toBe('true')
    expect(toggleBtn.text()).toBe('展开（共 7 行）')

    await toggleBtn.trigger('click')
    await nextTick()
    expect(host.attributes('data-folded')).toBe('false')
    expect(wrapper.get('button').attributes('aria-expanded')).toBe('true')
    expect(wrapper.get('button').text()).toBe('收起')

    await wrapper.get('button').trigger('click')
    await nextTick()
    expect(host.attributes('data-folded')).toBe('true')
    expect(wrapper.get('button').attributes('aria-expanded')).toBe('false')
  })

  it('uses paired mode for two-sided >4-line refactors with ONE toggle expanding/collapsing both bands together', async () => {
    setActivePinia(createPinia())
    const edit = makeEdit(
      'lead0\nctx\nr1\nr2\nr3\nr4\nr5\nr6\ntail\ntail2',
      'lead0\nctx\na1\na2\na3\na4\na5\na6\ntail\ntail2'
    )
    const wrapper = (mounted = mount(ToolCallEditDiff, {
      props: { edits: [edit], foldable: true },
    }))

    const host = wrapper.get('[data-diff-fold]')
    expect(host.attributes('data-diff-fold')).toBe('paired')
    expect(host.attributes('data-folded')).toBe('true')
    expect(wrapper.find('[data-diff="old"]').exists()).toBe(true)
    expect(wrapper.find('[data-diff="new"]').exists()).toBe(true)

    expect(wrapper.findAll('button')).toHaveLength(1)
    const toggleBtn = wrapper.get('button')
    expect(toggleBtn.text()).toBe('展开（共 14 行）')

    await toggleBtn.trigger('click')
    await nextTick()
    expect(host.attributes('data-folded')).toBe('false')
    expect(wrapper.get('button').text()).toBe('收起')

    await wrapper.get('button').trigger('click')
    await nextTick()
    expect(host.attributes('data-folded')).toBe('true')
    expect(wrapper.get('button').text()).toBe('展开（共 14 行）')
  })

  it('compresses a long wrapped 1-line addition in paired mode alongside the removed band', async () => {
    setActivePinia(createPinia())
    const longAdded = 'x'.repeat(220)
    const edit = makeEdit('ctx\nr1\nr2\nr3\nr4\nend', `ctx\n${longAdded}\nend`)
    const wrapper = (mounted = mount(ToolCallEditDiff, {
      props: { edits: [edit], foldable: true },
    }))

    expect(wrapper.get('[data-diff-fold]').attributes('data-diff-fold')).toBe('paired')
    expect(
      (wrapper.get('[data-diff="old"]').element as HTMLElement).style.getPropertyValue(
        '--edit-fold-h'
      )
    ).toBe('2.1875rem')
    expect(
      (wrapper.get('[data-diff="new"]').element as HTMLElement).style.getPropertyValue(
        '--edit-fold-h'
      )
    ).toBe('2.1875rem')

    await wrapper.get('button').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-folded]').attributes('data-folded')).toBe('false')
  })

  it('renders all MultiEdit hunks in one well under a single toggle', async () => {
    setActivePinia(createPinia())
    const edits = [
      makeEdit('a\nold1\nb', 'a\nnew1\nb', { index: 1 }),
      makeEdit('c\nold2\nd', 'c\nnew2\nd', { index: 2 }),
    ]
    const wrapper = (mounted = mount(ToolCallEditDiff, { props: { edits, foldable: true } }))

    expect(wrapper.findAll('[data-edit-hunk]')).toHaveLength(2)
    expect(wrapper.findAll('button')).toHaveLength(1)
    expect(wrapper.get('button').text()).toBe('展开（共 8 行）')
  })

  it('disables suffix trimming while args are streaming', async () => {
    const edit = makeEdit('fn() {\n  old()\n}', 'fn() {\n}')
    const wrapper = (mounted = mount(ToolCallEditDiff, {
      props: { edits: [edit], streaming: true },
    }))
    expect(diffRows(wrapper)).toEqual([
      ['context', '', 'fn() {'],
      ['old', '-', 'old()'],
      ['old', '-', '}'],
      ['new', '+', '}'],
    ])

    await wrapper.setProps({ streaming: false })
    expect(diffRows(wrapper)).toEqual([
      ['context', '', 'fn() {'],
      ['old', '-', 'old()'],
      ['context', '', '}'],
    ])
  })

  it('collapses back to folded when the outer tool disclosure closes and reopens', async () => {
    setActivePinia(createPinia())
    const edit = makeEdit('ctx\nr1\nr2\nr3\nr4\nend', 'ctx\na1\na2\na3\na4\nend')
    const mode = ref<ToolAutoDetails>('expanded')

    const Outer = {
      setup() {
        const disclosure = useToolAutoDisclosure(() => mode.value)
        return () =>
          h('div', [
            h(
              'button',
              { 'data-outer-toggle': '', onClick: disclosure.toggle },
              disclosure.visible.value ? 'close-outer' : 'open-outer'
            ),
            disclosure.visible.value
              ? h(ToolCallEditDiff, { edits: [edit], foldable: true, retainName: 'edit-1' })
              : null,
          ])
      },
    }

    const wrapper = (mounted = mount({
      setup() {
        provideRetainedStateStore()
        provideRetainedRow('row-1')
        return () => h(Outer)
      },
    }))

    // Starts folded inside auto-expanded outer disclosure.
    expect(wrapper.get('[data-folded]').attributes('data-folded')).toBe('true')

    // Reader manually expands the inner diff.
    await wrapper.get('[aria-expanded]').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-folded]').attributes('data-folded')).toBe('false')

    // Outer auto-collapses, then reader reopens outer: inner diff folds back.
    mode.value = 'collapsed'
    await nextTick()
    await wrapper.get('[data-outer-toggle]').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-folded]').attributes('data-folded')).toBe('true')
  })

  it('starts open when secondaryLongContentAutoCollapse preference is false', () => {
    setActivePinia(createPinia())
    usePreferenceStore().secondaryLongContentAutoCollapse = false
    const edit = makeEdit('ctx\nr1\nr2\nr3\nr4\nend', 'ctx\na1\na2\na3\na4\nend')
    const wrapper = (mounted = mount(ToolCallEditDiff, {
      props: { edits: [edit], foldable: true },
    }))

    expect(wrapper.get('[data-folded]').attributes('data-folded')).toBe('false')
    expect(wrapper.get('button').text()).toBe('收起')
  })

  it('forces unfolded and hides the toggle during share export', () => {
    setActivePinia(createPinia())
    const edit = makeEdit('ctx\nr1\nr2\nr3\nr4\nend', 'ctx\na1\na2\na3\na4\nend')
    const wrapper = (mounted = mount({
      setup() {
        provideToolInnerFoldExpand(() => true)
        return () => h(ToolCallEditDiff, { edits: [edit], foldable: true })
      },
    }))

    expect(wrapper.get('[data-folded]').attributes('data-folded')).toBe('false')
    expect(wrapper.find('button').exists()).toBe(false)
  })

  it('paces and fades streaming old_string and new_string appends smoothly inside diff lines', async () => {
    const clock = setupRafClock()
    const wrapper = (mounted = mount(ToolCallEditDiff, {
      props: {
        edits: [makeEdit('const limit = 3', 'const limit = ')],
        streaming: true,
      },
    }))

    const newRowEl = wrapper.get('[data-diff="new"]').element.children[0] as HTMLElement
    expect(newRowEl.textContent).toContain('const limit = ')
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)

    await wrapper.setProps({
      edits: [makeEdit('const limit = 3', 'const limit = 42')],
      streaming: true,
    })

    // Paced on rAF: does not jump synchronously to "42".
    expect(wrapper.get('[data-diff="new"]').text()).not.toContain('42')

    let sawActiveFade = false
    for (let i = 0; i < 20; i++) {
      await clock.step(16)
      const ops = wrapper
        .findAll('[data-diff="new"] [data-stream-fade]')
        .map((span) => Number((span.element as HTMLElement).style.opacity))
        .filter((op) => op > 0 && op < 1)
      if (ops.length > 0) {
        sawActiveFade = true
        break
      }
    }
    expect(sawActiveFade).toBe(true)
    expect(wrapper.get('[data-diff="new"]').element.children[0]).toBe(newRowEl)

    await clock.drain()
    expect(wrapper.findAll('[data-stream-fade]')).toHaveLength(0)
    expect(wrapper.get('[data-diff="new"]').element.children[0]).toBe(newRowEl)
    expect(wrapper.findAll('[data-diff-inline]').map((el) => el.text())).toEqual(['3', '42'])
  })

  it('offsets fading runs accurately past trimmed prefix context in multi-line edits', async () => {
    const clock = setupRafClock()
    const wrapper = (mounted = mount(ToolCallEditDiff, {
      props: {
        edits: [makeEdit('ctx1\nctx2\noldVal', 'ctx1\nctx2\nnew')],
        streaming: true,
      },
    }))

    await wrapper.setProps({
      edits: [makeEdit('ctx1\nctx2\noldVal', 'ctx1\nctx2\nnewVal\nextraLine')],
      streaming: true,
    })

    let sawAddedFade = false
    for (let i = 0; i < 20; i++) {
      await clock.step(16)
      expect(wrapper.findAll('[data-diff="context"] [data-stream-fade]')).toHaveLength(0)
      const addedOps = wrapper
        .findAll('[data-diff="new"] [data-stream-fade]')
        .map((span) => Number((span.element as HTMLElement).style.opacity))
        .filter((op) => op > 0 && op < 1)
      if (addedOps.length > 0) {
        sawAddedFade = true
        break
      }
    }
    expect(sawAddedFade).toBe(true)

    await clock.drain()
    expect(diffRows(wrapper)).toEqual([
      ['context', '', 'ctx2'],
      ['old', '-', 'oldVal'],
      ['new', '+', 'newVal'],
      ['new', '+', 'extraLine'],
    ])
  })
})

describe('ToolCallEditView trimmed header counts', () => {
  it('displays trimmed real changed line counts instead of raw context-inflated counts', () => {
    const view: FriendlyEditView = {
      kind: 'edit',
      displayName: '编辑文件',
      filePath: '/workspace/src/retry.ts',
      fileName: 'retry.ts',
      editCount: 1,
      edits: [
        makeEdit(
          '} catch (error) {\n  lastError = error\n  await sleep(ms)\n}',
          '} catch (error) {\n  lastError = error\n  if (done) break\n  await sleep(ms)\n}'
        ),
      ],
      resultSummary: '',
    }

    const wrapper = (mounted = mount(ToolCallEditView, {
      props: { edit: view, variant: 'inline' },
    }))

    expect(wrapper.get('[data-tool-call-flip-count="added"]').attributes('data-value')).toBe('1')
    expect(wrapper.get('[data-tool-call-flip-count="removed"]').attributes('data-value')).toBe('0')
  })

  it('keeps header counts aligned with ToolCallEditDiff while args are streaming', async () => {
    const view: FriendlyEditView = {
      kind: 'edit',
      displayName: '编辑文件',
      filePath: '/workspace/src/fn.ts',
      fileName: 'fn.ts',
      editCount: 1,
      edits: [makeEdit('fn() {\n  old()\n}', 'fn() {\n}')],
      resultSummary: '',
    }

    const wrapper = (mounted = mount(ToolCallEditView, {
      props: { edit: view, variant: 'inline', argsStreaming: true },
    }))

    expect(wrapper.get('[data-tool-call-flip-count="added"]').attributes('data-value')).toBe('1')
    expect(wrapper.get('[data-tool-call-flip-count="removed"]').attributes('data-value')).toBe('2')

    await wrapper.setProps({ argsStreaming: false })
    expect(wrapper.get('[data-tool-call-flip-count="added"]').attributes('data-value')).toBe('0')
    expect(wrapper.get('[data-tool-call-flip-count="removed"]').attributes('data-value')).toBe('1')
  })

  it('pins Edit hover preview scroll to bottom while streaming unless user scrolled up', async () => {
    const clock = setupRafClock()
    const makeView = (newText: string): FriendlyEditView => ({
      kind: 'edit',
      displayName: '编辑文件',
      filePath: '/workspace/src/edit.ts',
      fileName: 'edit.ts',
      editCount: 1,
      edits: [makeEdit('a\nb', newText)],
      resultSummary: '',
    })

    const wrapper = (mounted = mount(ToolCallEditView, {
      attachTo: document.body,
      props: {
        edit: makeView('a\nb1'),
        variant: 'row',
        isRunning: true,
        argsStreaming: true,
      },
      global: {
        stubs: { Teleport: false, ToolCallPreviewTransition: { template: '<div><slot /></div>' } },
      },
    }))

    await wrapper.get('[aria-label="src/edit.ts diff 预览"]').trigger('mouseenter')
    await nextTick()
    await nextTick()

    const diffHost = document.body.querySelector('[data-diff-fold]')
    const body = diffHost?.parentElement as HTMLElement
    expect(body).toBeTruthy()
    const clientHeight = 100
    let scrollTop = 300
    Object.defineProperty(body, 'scrollHeight', {
      configurable: true,
      get: () => {
        const newBand = body.querySelector('[data-diff="new"]')
        const rows = newBand ? newBand.children.length : 0
        if (rows >= 3) return 600
        if (rows >= 2) return 500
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

    await wrapper.setProps({ edit: makeView('a\nb1\nb2') })
    await clock.drain()
    await nextTick()
    expect(scrollTop).toBe(500)

    scrollTop = 10
    await wrapper.setProps({ edit: makeView('a\nb1\nb2\nb3') })
    await clock.drain()
    await nextTick()
    expect(scrollTop).toBe(10)
  })

  it('keeps Edit hover preview pinned to bottom while draining after argsStreaming flips to false', async () => {
    const clock = setupRafClock()
    const makeView = (newText: string): FriendlyEditView => ({
      kind: 'edit',
      displayName: '编辑文件',
      filePath: '/workspace/src/edit.ts',
      fileName: 'edit.ts',
      editCount: 1,
      edits: [makeEdit('a\nb', newText)],
      resultSummary: '',
    })

    const wrapper = (mounted = mount(ToolCallEditView, {
      attachTo: document.body,
      props: {
        edit: makeView('a\nb1'),
        variant: 'row',
        isRunning: true,
        argsStreaming: true,
      },
      global: {
        stubs: { Teleport: false, ToolCallPreviewTransition: { template: '<div><slot /></div>' } },
      },
    }))

    await wrapper.get('[aria-label="src/edit.ts diff 预览"]').trigger('mouseenter')
    await nextTick()
    await nextTick()

    const diffHost = document.body.querySelector('[data-diff-fold]')
    const body = diffHost?.parentElement as HTMLElement
    expect(body).toBeTruthy()
    const clientHeight = 100
    let scrollTop = 300
    Object.defineProperty(body, 'scrollHeight', {
      configurable: true,
      get: () => {
        const newBand = body.querySelector('[data-diff="new"]')
        const rows = newBand ? newBand.children.length : 0
        return rows >= 3 ? 540 : 400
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

    await wrapper.setProps({ edit: makeView('a\nb1\nb2\nb3\nb4') })
    await clock.step(16)
    expect(body.querySelector('[data-diff="new"]')?.textContent).not.toContain('b4')

    await wrapper.setProps({ argsStreaming: false, isRunning: false })
    await clock.drain()
    await nextTick()
    expect(body.querySelector('[data-diff="new"]')?.textContent).toContain('b4')
    expect(scrollTop).toBe(540)
  })
})
