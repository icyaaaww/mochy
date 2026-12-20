import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { describe, expect, it } from 'vitest'
import { useChatStore } from '@/features/chat/stores/chatStore'
import type { CloudFile } from '@/features/cloud-space'
import FileSpaceEntryRow from './FileSpaceEntryRow.vue'
import FileSpaceTreeBranch from './FileSpaceTreeBranch.vue'

const name = '2dcc99fe-fdef-4e31-9318-e775eb229841'
const folder: CloudFile = {
  name,
  path: 'Uploads/' + name + '/',
  id: 'entry',
  is_dir: true,
  size: 0,
  content_type: '',
  created_at: '',
}
const mountRow = (entry: CloudFile) =>
  mount(FileSpaceEntryRow, { props: { entry, selected: false, menuOpen: false } })

describe('upload directory labels', () => {
  it('uses the page title outside the window and updates both views while retaining the copy target', async () => {
    const entry = { ...folder, session_tree: 'tree', session_title: '旧标题', session_version: 2 }
    const row = mountRow(entry)
    const tree = mount(FileSpaceTreeBranch, {
      props: {
        folder: entry,
        depth: 1,
        activePath: '',
        expandedPaths: {},
        childrenByPath: {},
        showHidden: false,
      },
    })
    expect(row.text()).toContain('旧标题')
    expect(row.text()).toContain(name)
    const chat = useChatStore()
    const branch = {
      session_id: 'b',
      tree_id: 'tree',
      title: '分支',
      last_message: '',
      pinned: false,
      updated_at: '',
      running: false,
      has_unread: false,
      unread_runs: [],
    }
    chat.treeActivities.tree = { version: 1, branches: [branch] }
    await nextTick()
    expect(row.text()).toContain('旧标题')
    expect(tree.text()).toContain('旧标题')
    chat.treeActivities.tree = {
      version: 3,
      branches: [branch, { ...branch, session_id: 'main', primary: true, title: '新标题' }],
    }
    await nextTick()
    expect(row.text()).toContain('新标题')
    expect(tree.text()).toContain('新标题')
    expect(tree.text()).not.toContain(name)
    await row.setProps({ menuOpen: true })
    const copy = row.findAll('[role="menuitem"]').find((b) => b.text() === '复制真实路径')
    await copy?.trigger('click')
    expect(row.emitted('copyPath')).toEqual([[entry]])
    expect(entry.path).toBe('Uploads/' + name + '/')
    chat.treeActivities.tree = { version: 4, deleted: true, branches: [] }
    await nextTick()
    expect(row.text()).not.toContain('新标题')
    expect(row.text()).not.toContain('旧标题')
    expect(row.text()).toContain(name)
    row.unmount()
    tree.unmount()
  })
  it('distinguishes two conversations with the same name and preserves legacy Unicode names', () => {
    const first = mountRow({ ...folder, session_tree: 'a', session_title: '同名' })
    const legacy = '资料📁abcdefg'
    const second = mountRow({
      ...folder,
      id: 'other',
      name: legacy,
      path: 'Uploads/' + legacy + '/',
      session_tree: 'b',
      session_title: '同名',
    })
    expect(first.text()).toContain('同名')
    expect(second.text()).toContain('同名')
    expect(first.text()).toContain(name)
    const subtitle = second.findAll('[title]').find((node) => node.attributes('title') === legacy)
    expect(subtitle?.text()).toBe(legacy)
    expect(subtitle?.element.childElementCount).toBe(0)
    first.unmount()
    second.unmount()
  })
  it('does not infer a conversation from a UUID or a title alone', () => {
    const row = mountRow({ ...folder, session_title: '无关联' })
    expect(row.text()).toContain(name)
    expect(row.text()).not.toContain('无关联')
    row.unmount()
  })
})
