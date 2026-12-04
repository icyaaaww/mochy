import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import ChatHeaderNotice from './ChatHeaderNotice.vue'
import ChatNotice, { type ChatNoticeKind } from '../ChatNotice.vue'

describe('ChatHeaderNotice', () => {
  it('renders nothing when notice is null', () => {
    const w = mount(ChatHeaderNotice, { props: { notice: null } })
    expect(w.findComponent(ChatNotice).exists()).toBe(false)
    w.unmount()
  })

  it.each([
    { kind: 'error' as ChatNoticeKind, role: 'alert', message: '复制失败' },
    { kind: 'connection' as ChatNoticeKind, role: 'status', message: '网络已断开' },
    { kind: 'success' as ChatNoticeKind, role: 'status', message: '已复制' },
    { kind: 'warning' as ChatNoticeKind, role: 'status', message: '将重建上下文缓存' },
  ])('renders $kind notice with role=$role', ({ kind, role, message }) => {
    const w = mount(ChatHeaderNotice, {
      props: { notice: { kind, message } },
    })
    const notice = w.getComponent(ChatNotice)
    expect(notice.props('kind')).toBe(kind)
    expect(notice.attributes('role')).toBe(role)
    expect(notice.text()).toBe(message)
    w.unmount()
  })

  it('swaps and clears notices cleanly with only one capsule in the DOM at a time', async () => {
    const w = mount(ChatHeaderNotice, {
      props: {
        notice: {
          kind: 'warning',
          message: '提示词已变更，下次发送将重建上下文缓存',
        },
      },
    })
    const capsules = () => w.findAll('[role="status"], [role="alert"]')
    expect(capsules()).toHaveLength(1)
    expect(capsules()[0]!.text()).toBe('提示词已变更，下次发送将重建上下文缓存')

    await w.setProps({
      notice: {
        kind: 'success',
        message: '已复制',
      },
    })
    // out-in transition never mounts two translucent capsules at once.
    expect(capsules().length).toBeLessThanOrEqual(1)
    await vi.waitFor(() => {
      expect(capsules()).toHaveLength(1)
      expect(capsules()[0]!.text()).toBe('已复制')
      expect(w.getComponent(ChatNotice).props('kind')).toBe('success')
    })

    await w.setProps({ notice: null })
    await vi.waitFor(() => expect(capsules()).toHaveLength(0))
    w.unmount()
  })
})
