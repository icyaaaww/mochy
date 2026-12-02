import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, describe, expect, it } from 'vitest'
import ToolCallReadFileView from './ToolCallReadFileView.vue'
import { buildFriendlyToolView, type FriendlyReadView } from './toolCallFriendly'

function readOf(filePath: string): FriendlyReadView {
  const view = buildFriendlyToolView('Read', { file_path: filePath }, '1\tbody', {
    status: 'done',
    resultAvailable: true,
  })
  if (view?.kind !== 'read') throw new Error('not a read view')
  return view
}

let mounted: { unmount: () => void } | undefined
afterEach(() => {
  mounted?.unmount()
  document.body.innerHTML = ''
})

describe('a Read of a space reference', () => {
  it('names the file by its decoded name, and the root as written', () => {
    setActivePinia(createPinia())
    for (const [filePath, name] of [
      ['space:/docs/c%23100%25.md', 'c#100%.md'],
      ['space:/.agents/skills/pdf/SKILL.md', 'SKILL.md'],
      ['space:/', 'space:/'],
    ] as const) {
      const wrapper = mount(ToolCallReadFileView, {
        props: { read: readOf(filePath), variant: 'inline' },
        attachTo: document.body,
      })
      mounted = wrapper
      expect(wrapper.find(`[title="${filePath}"]`).text()).toBe(name)
      wrapper.unmount()
      mounted = undefined
    }
  })
})
