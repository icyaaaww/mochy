import { afterEach, describe, expect, it } from 'vitest'
import { defineComponent, h, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { useUnsavedGuard } from './useUnsavedGuard'
import { answer, request } from './ui/confirm'

// A settings page with edits not yet saved asks before it is left, however it is left.
async function setup(start = '/chat/settings/channels/p1') {
  const dirty = ref(true)
  const Noop = { render: () => h('div') }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/chat', component: Noop },
      { path: '/chat/settings/:section?/:sub*', name: 'settings', component: Noop },
    ],
  })
  await router.push('/chat/settings/channels')
  await router.push(start)
  const Page = defineComponent({
    setup() {
      useUnsavedGuard(() => dirty.value)
      return () => h('div')
    },
  })
  const wrapper = mount(Page, { global: { plugins: [router] } })
  return { router, dirty, wrapper }
}

describe('useUnsavedGuard', () => {
  afterEach(() => answer(false))

  it('asks before leaving with unsaved edits, and stays when the edits are kept', async () => {
    const { router } = await setup()
    const going = router.push('/chat/settings/display')
    await flushPromises()
    expect(request.value?.title).toBe('放弃未保存的修改？')
    answer(false)
    await going
    expect(router.currentRoute.value.path).toBe('/chat/settings/channels/p1')
  })

  it('leaves once the edits are dropped', async () => {
    const { router } = await setup()
    const going = router.push('/chat')
    await flushPromises()
    answer(true)
    await going
    expect(router.currentRoute.value.path).toBe('/chat')
  })

  it('asks on the way back too, and the history stays where it was when kept', async () => {
    const { router } = await setup()
    router.back()
    await flushPromises()
    expect(request.value).not.toBeNull()
    answer(false)
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/chat/settings/channels/p1')
  })

  it('lets a navigation that keeps the page (its own query) pass without asking', async () => {
    const { router } = await setup()
    await router.push({ path: '/chat/settings/channels/p1', query: { binding: 'x' } })
    expect(request.value).toBeNull()
    expect(router.currentRoute.value.query.binding).toBe('x')
  })

  it('lets a sheet on the page open and close by address without asking', async () => {
    const { router } = await setup()
    await router.push('/chat/settings/channels/p1/binding/x')
    expect(request.value).toBeNull()
    await router.replace('/chat/settings/channels/p1')
    expect(request.value).toBeNull()
    expect(router.currentRoute.value.path).toBe('/chat/settings/channels/p1')
  })

  it('asks when leaving from the page’s sheet address too', async () => {
    const { router } = await setup('/chat/settings/channels/p1/binding/x')
    const going = router.push('/chat/settings/channels/p1/models')
    await flushPromises()
    expect(request.value?.title).toBe('放弃未保存的修改？')
    answer(false)
    await going
    expect(router.currentRoute.value.path).toBe('/chat/settings/channels/p1/binding/x')
  })

  it('does not ask once nothing is unsaved', async () => {
    const { router, dirty } = await setup()
    dirty.value = false
    await router.push('/chat/settings/display')
    expect(request.value).toBeNull()
    expect(router.currentRoute.value.path).toBe('/chat/settings/display')
  })

  it('stops guarding once the page is gone', async () => {
    const { router, wrapper } = await setup()
    wrapper.unmount()
    await router.push('/chat')
    expect(request.value).toBeNull()
    expect(router.currentRoute.value.path).toBe('/chat')
  })
})
