import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import ToolCallBubble from './ToolCallBubble.vue'
import ToolCallCloudObjectView from './ToolCallCloudObjectView.vue'
import type { FriendlyCloudObjectView } from './toolCallFriendly'

function view(overrides: Partial<FriendlyCloudObjectView> = {}): FriendlyCloudObjectView {
  return {
    kind: 'cloud-object',
    displayName: '生成下载链接',
    action: 'link',
    path: '云端/a.pdf',
    url: 'https://bucket.r2.dev/a.pdf?sig=1',
    host: 'bucket.r2.dev',
    expiresInSeconds: 3600,
    size: 0,
    contentType: '',
    modTime: '',
    hasResult: true,
    ...overrides,
  }
}

const mountView = (object: FriendlyCloudObjectView) =>
  mount(ToolCallCloudObjectView, { props: { object } })

describe('ToolCallCloudObjectView', () => {
  it('opens a download link in a new tab and tells how long it lasts', () => {
    const wrapper = mountView(view())
    const link = wrapper.get('a')
    expect(link.attributes()).toMatchObject({
      href: 'https://bucket.r2.dev/a.pdf?sig=1',
      target: '_blank',
      rel: 'noopener noreferrer',
    })
    expect(link.text()).toContain('bucket.r2.dev')
    expect(link.get('.sr-only').text()).toBe('（在新标签页打开）')
    expect(wrapper.text()).toContain('1小时内有效')
  })

  it('omits the expiry when none is given', () => {
    expect(mountView(view({ expiresInSeconds: 0 })).text()).not.toContain('有效')
  })

  it('shows object info as one line', () => {
    const wrapper = mountView(
      view({
        action: 'info',
        displayName: '查看云端文件信息',
        url: '',
        host: '',
        size: 2048,
        contentType: 'text/plain',
        modTime: 'not a date',
      })
    )
    expect(wrapper.text()).toBe('2.0 KB · text/plain · not a date')
  })
})

describe('ToolCallBubble cloud objects', () => {
  const mountBubble = (name: string, result: unknown) =>
    mount(ToolCallBubble, {
      props: {
        toolCall: {
          id: 'o1',
          name,
          args: { s3_key: 'u/42/docs/a.pdf' },
          status: 'done',
          result: JSON.stringify(result),
        },
        expandDetails: true,
      },
      global: { plugins: [createPinia()] },
    })

  it('names the cloud path without the storage prefix', () => {
    const wrapper = mountBubble('get_download_url', {
      url: 'https://bucket.r2.dev/a.pdf',
      expires_in: 900,
    })
    const header = wrapper.get('.tool-header')
    expect(header.text()).toContain('生成下载链接')
    expect(header.text()).toContain('云端/docs/a.pdf')
    expect(header.text()).not.toContain('u/42')
    expect(header.find('[data-icon="link"]').exists()).toBe(true)
    expect(wrapper.get('.tool-details').text()).toContain('15分钟内有效')
  })

  it('keeps a successful delete on one line', () => {
    const wrapper = mountBubble('delete_object', { success: true })
    expect(wrapper.get('.tool-header').find('[data-icon="trash2"]').exists()).toBe(true)
    expect(wrapper.find('.tool-friendly--single-line').exists()).toBe(true)
  })

  it('keeps a failed delete on its header above the error', () => {
    const wrapper = mountBubble('delete_object', { error: 'access denied' })
    expect(wrapper.get('[data-status]').attributes('data-status')).toBe('error')
    expect(wrapper.get('.tool-header').text()).toContain('删除云端文件')
    expect(wrapper.find('[data-tool-details]').exists()).toBe(false)
    expect(wrapper.get('[role="alert"]').text()).toBe('access denied')
  })

  it('points aria-controls directly at the error bar on a collapsed failed delete', () => {
    const wrapper = mount(ToolCallBubble, {
      props: {
        toolCall: {
          id: 'o2',
          name: 'delete_object',
          args: { s3_key: 'u/42/docs/a.pdf' },
          status: 'done',
          result: JSON.stringify({ error: 'access denied' }),
        },
        autoDetails: 'collapsed',
      },
      global: { plugins: [createPinia()] },
    })
    expect(wrapper.find('[data-tool-details]').exists()).toBe(false)
    const alertId = wrapper.get('[role="alert"]').attributes('id')
    expect(alertId).toBeTruthy()
    expect(wrapper.get('[aria-expanded]').attributes('aria-controls')).toBe(alertId)
  })
})
