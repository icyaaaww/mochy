import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, type Ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createRouter, createMemoryHistory, type Router } from 'vue-router'
import { backInApp, useNativeTraversal } from './useNativeTraversal'

// Real router: a raw router.back()/forward() stands in for the OS edge swipe, since
// both reach the app only as a history pop it did not start.
async function setup(callers = 1) {
  const Noop = { render: () => h('div') }
  const router: Router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/chat', name: 'chat', component: Noop },
      { path: '/chat/settings/:section?', name: 'settings', component: Noop },
    ],
  })
  await router.push('/chat/settings')
  await router.isReady()
  const natives: Readonly<Ref<boolean>>[] = []
  const Host = defineComponent({
    setup() {
      natives.push(useNativeTraversal())
      return () => h('div')
    },
  })
  for (let i = 0; i < callers; i++) mount(Host, { global: { plugins: [router] } })
  await router.push('/chat/settings/display')
  const [native] = natives as [Readonly<Ref<boolean>>]
  return { router, native, natives }
}

let frames: FrameRequestCallback[] = []
const paint = () => {
  for (let i = 0; i < 2; i++) frames.splice(0).forEach((frame) => frame(0))
}

describe('useNativeTraversal', () => {
  beforeEach(() => {
    frames = []
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation((callback) => {
      frames.push(callback)
      return frames.length
    })
  })
  afterEach(() => vi.restoreAllMocks())

  it('stays off for in-app pushes', async () => {
    const { native } = await setup()
    expect(native.value).toBe(false)
  })

  it('flags a back or forward pop the app did not start for its first paint only', async () => {
    const { router, native } = await setup()
    router.back()
    await flushPromises()
    expect(router.currentRoute.value.params.section).toBe('')
    expect(native.value).toBe(true)
    paint()
    expect(native.value).toBe(false)

    router.forward()
    await flushPromises()
    expect(router.currentRoute.value.params.section).toBe('display')
    expect(native.value).toBe(true)
    paint()
    expect(native.value).toBe(false)
  })

  it('treats the in-app back as animated', async () => {
    const { router, native } = await setup()
    backInApp(router)
    await flushPromises()
    expect(router.currentRoute.value.params.section).toBe('')
    expect(native.value).toBe(false)
  })

  it('classifies once per router however many components read it', async () => {
    const { router, natives } = await setup(2)
    backInApp(router)
    await flushPromises()
    expect(natives.map((native) => native.value)).toEqual([false, false])
    router.forward()
    await flushPromises()
    expect(natives.map((native) => native.value)).toEqual([true, true])
  })
})
