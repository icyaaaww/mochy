import { describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createRouter, createWebHistory } from 'vue-router'
import { pageOfRoute, splitSheet, useSettingsNav } from './useSettingsNav'

// Web history: going up reads the entry the page was opened from, as the app's router keeps it.
async function setup(start: string) {
  window.history.replaceState(null, '', '/')
  const Noop = { render: () => h('div') }
  const router = createRouter({
    history: createWebHistory(),
    routes: [{ path: '/chat/settings/:section?/:sub*', name: 'settings', component: Noop }],
  })
  await router.push(start)
  let nav!: ReturnType<typeof useSettingsNav>
  mount(
    defineComponent({
      setup() {
        nav = useSettingsNav()
        return () => h('div')
      },
    }),
    { global: { plugins: [router] } }
  )
  return { router, nav }
}

describe('useSettingsNav', () => {
  it('opens a page below the current one, within the section', async () => {
    const { router, nav } = await setup('/chat/settings/channels')
    await nav.open(['p-1', 'models'])
    expect(router.currentRoute.value.path).toBe('/chat/settings/channels/p-1/models')
    expect(nav.sub.value).toEqual(['p-1', 'models'])
  })

  // A channel's model sheet by address: an ID with a slash stays one segment.
  it('opens a sheet by address and keeps it there while open', async () => {
    const { router, nav } = await setup('/chat/settings/channels/p-1')
    await nav.open(['p-1', 'binding', 'x-ai/grok-5'])
    expect(router.currentRoute.value.path).toBe('/chat/settings/channels/p-1/binding/x-ai%2Fgrok-5')
    expect(nav.sub.value).toEqual(['p-1'])
    expect(nav.sheet.value).toEqual(['binding', 'x-ai/grok-5'])
  })

  it('closes the sheet back to the page’s address in the same history entry', async () => {
    const { router, nav } = await setup('/chat/settings/channels')
    await nav.open(['p-1', 'binding', 'x-ai/grok-5'])
    nav.closeSheet()
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/chat/settings/channels/p-1')
    expect(nav.sheet.value).toEqual([])
    // Up from the page still steps back to the list it was opened from.
    expect(router.options.history.state.back).toBe('/chat/settings/channels')
  })

  it('goes up from a page with a sheet open to the page’s parent', async () => {
    const { router, nav } = await setup('/chat/settings/display')
    await router.push('/chat/settings/agents/a-1/model')
    nav.up()
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/chat/settings/agents')
  })

  // Back from a page its parent opened: a step back, so no forward entry is left behind.
  it('goes up by stepping back when the parent opened the page', async () => {
    const { router, nav } = await setup('/chat/settings/channels')
    await nav.open(['new'])
    // history.back() lands on the next popstate.
    const landed = new Promise<void>((done) => {
      const stop = router.afterEach(() => (stop(), done()))
    })
    nav.up()
    await landed
    expect(router.currentRoute.value.path).toBe('/chat/settings/channels')
    expect(router.options.history.state.forward).toBe('/chat/settings/channels/new')
  })

  // Reached by a link: the parent takes its place.
  it('goes up by replacing the page when it was not opened from its parent', async () => {
    const { router, nav } = await setup('/chat/settings/display')
    await router.push('/chat/settings/channels/p-1/models')
    nav.up()
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/chat/settings/channels/p-1')
    expect(router.options.history.state.back).toBe('/chat/settings/display')
  })

  it('has nothing above the section’s own page', async () => {
    const { router, nav } = await setup('/chat/settings/channels')
    nav.up()
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/chat/settings/channels')
  })
})

describe('splitSheet', () => {
  it('takes a channel’s model sheet and an Agent’s model picker off the page', () => {
    expect(splitSheet('channels', ['p', 'binding', 'a/b'])).toEqual({
      page: ['p'],
      sheet: ['binding', 'a/b'],
    })
    expect(splitSheet('agents', ['a', 'model'])).toEqual({ page: ['a'], sheet: ['model'] })
  })

  it('leaves every other path a page', () => {
    expect(splitSheet('channels', ['p', 'models'])).toEqual({ page: ['p', 'models'], sheet: [] })
    expect(splitSheet('channels', ['p', 'binding'])).toEqual({ page: ['p', 'binding'], sheet: [] })
    expect(splitSheet('models', ['m', 'model'])).toEqual({ page: ['m', 'model'], sheet: [] })
    expect(splitSheet('agents', ['new', 'model'])).toEqual({ page: ['new', 'model'], sheet: [] })
    expect(splitSheet('channels', [])).toEqual({ page: [], sheet: [] })
  })

  it('names the same page with or without its sheet', () => {
    const at = (section: string, sub: string[]) =>
      pageOfRoute({ name: 'settings', path: '', params: { section, sub } })
    expect(at('channels', ['p', 'binding', 'x'])).toBe(at('channels', ['p']))
    expect(at('agents', ['a', 'model'])).toBe(at('agents', ['a']))
    expect(at('channels', ['p', 'models'])).not.toBe(at('channels', ['p']))
    expect(pageOfRoute({ name: 'chat', path: '/chat', params: {} })).toBe('/chat')
  })
})
