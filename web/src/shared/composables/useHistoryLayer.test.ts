import { describe, expect, it, vi } from 'vitest'
import { defineComponent, h, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createRouter, createMemoryHistory, type Router } from 'vue-router'
import { useHistoryLayer } from './useHistoryLayer'

// Real router: a raw router.back() stands in for the OS edge swipe.
// `closesAll: false` closes one of two things, so the overlay stays open.
async function setup(initiallyOpen = false, closesAll = true) {
  const Noop = { render: () => h('div') }
  const router: Router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/chat', name: 'chat', component: Noop },
      { path: '/chat/c/:id', name: 'conversation', component: Noop },
    ],
  })
  await router.push('/chat')
  await router.push('/chat/c/1?tab=files')
  await router.isReady()
  const open = ref(initiallyOpen)
  const close = vi.fn(() => {
    if (closesAll) open.value = false
  })
  const Host = defineComponent({
    setup() {
      useHistoryLayer('preview', open, close)
      return () => h('div')
    },
  })
  const wrapper = mount(Host, { global: { plugins: [router] } })
  await flushPromises()
  const onLayer = () => router.options.history.state?.preview === true
  return { router, open, close, wrapper, onLayer }
}

describe('useHistoryLayer', () => {
  it('takes a history entry on the same URL while open', async () => {
    const { router, open, onLayer } = await setup()
    expect(onLayer()).toBe(false)
    open.value = true
    await flushPromises()
    expect(onLayer()).toBe(true)
    expect(router.currentRoute.value.fullPath).toBe('/chat/c/1?tab=files')
  })

  it('closes on back and leaves the page beneath where it was', async () => {
    const { router, open, close, onLayer } = await setup()
    open.value = true
    await flushPromises()
    router.back()
    await flushPromises()
    expect(close).toHaveBeenCalledTimes(1)
    expect(onLayer()).toBe(false)
    expect(router.currentRoute.value.fullPath).toBe('/chat/c/1?tab=files')

    // The next back moves the page as before.
    router.back()
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/chat')
    expect(close).toHaveBeenCalledTimes(1)
  })

  it('gives the entry back when closed in-app, so back is never a dead step', async () => {
    const { router, open, close, onLayer } = await setup()
    open.value = true
    await flushPromises()
    open.value = false
    await flushPromises()
    expect(onLayer()).toBe(false)
    expect(router.currentRoute.value.fullPath).toBe('/chat/c/1?tab=files')
    expect(close).not.toHaveBeenCalled()

    router.back()
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/chat')
  })

  it('takes the entry again when back leaves the overlay open with something else', async () => {
    const { router, open, close, onLayer } = await setup(false, false)
    open.value = true
    await flushPromises()
    router.back()
    await flushPromises()
    expect(close).toHaveBeenCalledTimes(1)
    expect(onLayer()).toBe(true)
    expect(router.currentRoute.value.fullPath).toBe('/chat/c/1?tab=files')

    open.value = false
    await flushPromises()
    router.back()
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/chat')
  })

  it('closes when navigation goes anywhere else', async () => {
    const { router, open, close } = await setup()
    open.value = true
    await flushPromises()
    await router.push('/chat/c/2')
    await flushPromises()
    expect(close).toHaveBeenCalledTimes(1)
  })

  it('takes the entry for an overlay that is already open', async () => {
    const { onLayer } = await setup(true)
    expect(onLayer()).toBe(true)
  })

  it('leaves history alone while closed', async () => {
    const { router, close } = await setup()
    router.back()
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/chat')
    expect(close).not.toHaveBeenCalled()
  })

  it('stops closing after unmount', async () => {
    const { router, open, close, wrapper } = await setup()
    open.value = true
    await flushPromises()
    wrapper.unmount()
    router.back()
    await flushPromises()
    expect(close).not.toHaveBeenCalled()
  })
})
