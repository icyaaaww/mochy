import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import ToolCallFileDetails from './ToolCallFileDetails.vue'
import { buildFriendlyToolView } from './toolCallFriendly'

// Requirements: the open pane lays a file tool out as its hover preview does. An edit
// is a diff: removed lines on red with "-", added lines on green with "+". Read and
// Write content is numbered lines. With no file text yet it shows the formatted args;
// before any args stream in it renders empty, without throwing.
type View = NonNullable<ReturnType<typeof buildFriendlyToolView>>
const view = (name: string, args: unknown, result?: unknown) =>
  buildFriendlyToolView(name, args, result) as Extract<View, { kind: 'read' | 'write' | 'edit' }>
const mountDetails = (name: string, args: unknown, result?: unknown) => {
  const pinia = createPinia()
  setActivePinia(pinia)
  return mount(ToolCallFileDetails, {
    props: { view: view(name, args, result), args },
    global: {
      plugins: [pinia],
      stubs: { ToolCallDetailsTransition: { template: '<div><slot /></div>' } },
    },
  })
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
    .findAll('span')
    .filter((span) => span.element.children.length === 2)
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
    const toggle = wrapper.get('[aria-label="展开全部内容"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    await toggle.trigger('click')
    expect(wrapper.get('[aria-label="收起内容"]').attributes('aria-expanded')).toBe('true')
  })
})
