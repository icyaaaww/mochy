import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ChatViewportNotice from './ChatViewportNotice.vue'
import ChatNotice from '../ChatNotice.vue'

describe('ChatViewportNotice', () => {
  afterEach(() => {
    vi.useRealTimers()
    document.body.innerHTML = ''
  })

  it('renders nothing when message is empty', () => {
    const w = mount(ChatViewportNotice, {
      props: { message: '' },
      attachTo: document.body,
    })
    expect(w.findComponent(ChatNotice).exists()).toBe(false)
    w.unmount()
  })

  it('teleports a ChatNotice capsule into document.body and clears it after duration', async () => {
    vi.useFakeTimers()
    const w = mount(ChatViewportNotice, {
      props: { message: '操作失败，请重试', duration: 2500 },
      attachTo: document.body,
    })

    const alert = document.body.querySelector('[role="alert"]')
    expect(alert?.textContent).toBe('操作失败，请重试')

    await vi.advanceTimersByTimeAsync(2499)
    expect(w.emitted('update:message')).toBeUndefined()

    await vi.advanceTimersByTimeAsync(1)
    expect(w.emitted('update:message')).toEqual([['']])
    w.unmount()
  })

  it('pauses auto-dismiss while hovered and resumes on mouseleave', async () => {
    vi.useFakeTimers()
    const w = mount(ChatViewportNotice, {
      props: { message: '操作失败，请重试', duration: 1000 },
      attachTo: document.body,
    })

    const notice = w.getComponent(ChatNotice)
    await notice.trigger('mouseenter')
    await vi.advanceTimersByTimeAsync(2000)
    expect(w.emitted('update:message')).toBeUndefined()

    await notice.trigger('mouseleave')
    await vi.advanceTimersByTimeAsync(1000)
    expect(w.emitted('update:message')).toEqual([['']])
    w.unmount()
  })
})
