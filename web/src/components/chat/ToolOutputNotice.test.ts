import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { ToolOutputMeta } from '@/features/chat/types'
import ToolOutputNotice from './ToolOutputNotice.vue'

const { open } = vi.hoisted(() => ({ open: vi.fn() }))
vi.mock('@/features/file-preview', () => ({ useFilePreviewStore: () => ({ open }) }))

const output: ToolOutputMeta = {
  path: '/tmp/tool-results/session/call.txt',
  environment_id: 'sandbox-original',
  original_bytes: 40000,
  saved_bytes: 40000,
  complete: true,
  preview: '正文预览',
}

describe('ToolOutputNotice', () => {
  beforeEach(() => open.mockReset())
  it('opens the saved file in its original container', async () => {
    const wrapper = mount(ToolOutputNotice, { props: { output } })
    expect(wrapper.text()).toContain('完整结果已保存')
    await wrapper.get('button').trigger('click')
    expect(open).toHaveBeenCalledWith(
      expect.objectContaining({
        source: 'container',
        containerId: 'sandbox-original',
        path: output.path,
        size: 40000,
        previewKind: 'text',
      })
    )
  })
  it('distinguishes partial saves and failed saves without offering broken links', () => {
    const partial = mount(ToolOutputNotice, { props: { output: { ...output, complete: false } } })
    expect(partial.text()).toContain('仅保存部分结果')
    const failed = mount(ToolOutputNotice, {
      props: { output: { ...output, path: undefined, error: 'disk full' } },
    })
    expect(failed.text()).toContain('保存未成功')
    expect(failed.find('button').exists()).toBe(false)
  })
})
