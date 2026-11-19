import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, describe, expect, it } from 'vitest'
import { nextTick, type Component } from 'vue'
import type { ToolCallState } from '@/features/chat/types'
import ToolCallBubble from './ToolCallBubble.vue'
import ToolCallEditGroupBubble from './ToolCallEditGroupBubble.vue'
import ToolCallReadGroupBubble from './ToolCallReadGroupBubble.vue'
import ToolCallWriteGroupBubble from './ToolCallWriteGroupBubble.vue'

// Requirements: while a file's content is open in place (streamed open, or reopened by
// the reader), hovering that file does not call up its floating preview. Once the
// content folds, hovering shows the preview again. Without automatic expansion
// (history), hovering works as before.
const groups: [string, Component][] = [
  ['Read', ToolCallReadGroupBubble],
  ['Write', ToolCallWriteGroupBubble],
  ['Edit', ToolCallEditGroupBubble],
]

const file = (name: string, id: string): ToolCallState => ({
  id,
  name,
  status: 'done',
  args: { file_path: `/workspace/${id}.ts`, content: 'x', old_string: 'a', new_string: 'b' },
  result: 'ok',
})

let mounted: VueWrapper | undefined
afterEach(() => mounted?.unmount())

function mountWith(component: Component, props: Record<string, unknown>) {
  setActivePinia(createPinia())
  mounted = mount(component, { props, attachTo: document.body })
  return mounted
}

const triggers = (wrapper: VueWrapper) => wrapper.findAll('[aria-label$="预览"]')
const popover = () => document.body.querySelector('.fixed.z-50')
const paneOpen = (wrapper: VueWrapper, index = 0) =>
  (wrapper.findAll('[data-tool-file-details]')[index]!.element as HTMLElement).style.display !==
  'none'

async function hover(wrapper: VueWrapper, index = 0) {
  await triggers(wrapper)[index]!.trigger('mouseenter')
  await nextTick()
  await nextTick()
}

describe.each(groups)('%s group', (name, group) => {
  it('shows no preview for a file streaming open, and shows it once the file folds', async () => {
    const wrapper = mountWith(group, {
      toolCalls: [file(name, 'f1')],
      autoDetails: 'expanded',
      autoExpandedToolIds: new Set(['f1']),
    })
    expect(paneOpen(wrapper)).toBe(true)
    await hover(wrapper)
    expect(popover()).toBeNull()

    await wrapper.setProps({ autoDetails: 'collapsed', autoExpandedToolIds: new Set() })
    expect(paneOpen(wrapper)).toBe(false)
    await hover(wrapper)
    expect(popover()).not.toBeNull()
  })

  it('gates each file by its own pane', async () => {
    const wrapper = mountWith(group, {
      toolCalls: [file(name, 'f1'), file(name, 'f2')],
      autoDetails: 'expanded',
      autoExpandedToolIds: new Set(['f2']),
    })
    expect([paneOpen(wrapper, 0), paneOpen(wrapper, 1)]).toEqual([false, true])
    await hover(wrapper, 1)
    expect(popover()).toBeNull()
    await hover(wrapper, 0)
    expect(popover()).not.toBeNull()
  })

  it('shows no preview while the reader has the folded group reopened', async () => {
    const wrapper = mountWith(group, { toolCalls: [file(name, 'f1')], autoDetails: 'collapsed' })
    await wrapper.get('[aria-expanded]').trigger('click')
    expect(paneOpen(wrapper)).toBe(true)
    await hover(wrapper)
    expect(popover()).toBeNull()
  })

  it('shows the preview on hover in history, without automatic expansion', async () => {
    const wrapper = mountWith(group, { toolCalls: [file(name, 'f1')] })
    await hover(wrapper)
    expect(popover()).not.toBeNull()
  })
})

describe.each(['Read', 'Write', 'Edit'])('a single %s', (name) => {
  it('shows no preview while its content is open, and shows it once folded', async () => {
    const wrapper = mountWith(ToolCallBubble, {
      toolCall: file(name, 'f1'),
      autoDetails: 'expanded',
    })
    expect(paneOpen(wrapper)).toBe(true)
    await hover(wrapper)
    expect(popover()).toBeNull()

    await wrapper.setProps({ autoDetails: 'collapsed' })
    await hover(wrapper)
    expect(popover()).not.toBeNull()
  })

  it('shows the preview on hover in history, without automatic expansion', async () => {
    const wrapper = mountWith(ToolCallBubble, { toolCall: file(name, 'f1') })
    await hover(wrapper)
    expect(popover()).not.toBeNull()
  })
})
