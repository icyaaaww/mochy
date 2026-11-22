import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import DraftRouteHint from './DraftRouteHint.vue'
import type { NextRoute, RouteHop } from '@/features/provider'

const hop = (name: string, available: boolean, extra: Partial<RouteHop> = {}): RouteHop => ({
  providerId: name,
  providerName: name,
  executionMode: 'machine',
  available,
  ...extra,
})
const direct: NextRoute = { via: hop('work · 百炼', true), skipped: [] }
const detour: NextRoute = {
  via: hop('AiHubMix', true, { executionMode: 'server' }),
  skipped: [hop('work · 百炼', false, { reason: 'machine_unavailable' })],
}
const stuck: NextRoute = { skipped: [hop('work · 百炼', false, { reason: 'machine_unavailable' })] }

let wrapper: ReturnType<typeof mount<typeof DraftRouteHint>> | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})
const setup = (route: NextRoute | null) => (wrapper = mount(DraftRouteHint, { props: { route } }))
const root = (w: NonNullable<typeof wrapper>) => w.get('[data-testid="draft-route-hint"]')
const words = (w: NonNullable<typeof wrapper>) => w.get('p').text()
const isOpen = (w: NonNullable<typeof wrapper>) => root(w).classes('is-open')
// The line's own announcement; the dots are only shown.
const status = (w: NonNullable<typeof wrapper>) => w.get('.sr-only[role="status"]')
const pill = (w: NonNullable<typeof wrapper>) => w.get('.draft-route-pill')

describe('DraftRouteHint: where the draft will go, at its bubble’s place', () => {
  it('nothing to send: closed and silent', () => {
    const w = setup(null)
    expect(isOpen(w)).toBe(false)
    expect(status(w).text()).toBe('')
    expect(w.get('p').attributes('aria-hidden')).toBe('true')
  })

  it('the first channel carries it: names it, no reason to hover for', () => {
    const w = setup(direct)
    expect(isOpen(w)).toBe(true)
    expect(words(w)).toBe('将使用 work · 百炼')
    expect(w.get('p').attributes('title')).toBeUndefined()
    expect(status(w).text()).toBe('将使用 work · 百炼')
  })

  it('the first channel is out: says it will switch, as the reply later says it did', () => {
    const w = setup(detour)
    expect(words(w)).toBe('将从 work · 百炼 切换到 AiHubMix')
    // The hover gives the reason; the line already says where it goes.
    expect(w.get('p').attributes('title')).toBe('work · 百炼 电脑离线或客户端过旧')
  })

  it('no channel can carry it: says so', () => {
    const w = setup(stuck)
    expect(words(w)).toBe('work · 百炼 不可用，当前模型没有可用渠道')
    expect(w.get('p').attributes('title')).toBe('work · 百炼 电脑离线或客户端过旧')
  })

  it('the default channel, when it is the one: named like any other', () => {
    const w = setup({
      via: hop('默认渠道', true, { providerId: '', executionMode: 'server' }),
      skipped: [],
    })
    expect(words(w)).toBe('将使用 默认渠道')
  })

  it('a cleared draft closes it, keeping its words while it folds away', async () => {
    const w = setup(direct)
    await w.setProps({ route: null })
    expect(isOpen(w)).toBe(false)
    expect(root(w).classes('is-handed-off')).toBe(false)
    expect(words(w)).toBe('将使用 work · 百炼')
    expect(status(w).text()).toBe('')
  })

  it('a send hands its place to the bubble: closes as handed off', async () => {
    const w = setup(direct)
    w.vm.handOff()
    await w.setProps({ route: null })
    expect(isOpen(w)).toBe(false)
    expect(root(w).classes('is-handed-off')).toBe(true)
  })

  it('the next draft opens it fresh, no longer handed off', async () => {
    const w = setup(direct)
    w.vm.handOff()
    await w.setProps({ route: null })
    await w.setProps({ route: direct })
    expect(isOpen(w)).toBe(true)
    expect(root(w).classes('is-handed-off')).toBe(false)
  })

  it('the sent bubble opens in its place: it closes in that same layout, then opens again on the next draft', async () => {
    const w = setup(direct)
    const fold = w.get('.draft-route-fold').element as HTMLElement
    // Not handed off: a row opening elsewhere leaves it to its own fold.
    w.vm.settle()
    expect(fold.style.gridTemplateRows).toBe('')
    w.vm.handOff()
    w.vm.settle()
    // Closed at once, with no fold of its own, even before its route is cleared.
    expect(fold.style.gridTemplateRows).toBe('0fr')
    expect(fold.style.transition).toBe('none')
    await w.setProps({ route: null })
    await w.setProps({ route: direct })
    // The next draft opens it on its own fold again.
    expect(fold.style.gridTemplateRows).toBe('')
    expect(fold.style.transition).toBe('')
  })

  it('another model under the same draft: keeps its place while its route is checked', async () => {
    const w = setup(direct)
    await w.setProps({ route: null, checking: true })
    expect(isOpen(w)).toBe(true)
    expect(root(w).classes('is-holding')).toBe(true)
    await w.setProps({ route: stuck, checking: false })
    expect(isOpen(w)).toBe(true)
    expect(root(w).classes('is-holding')).toBe(false)
    expect(words(w)).toBe('work · 百炼 不可用，当前模型没有可用渠道')
  })

  it('the check comes back with nothing to say (it failed): closes then', async () => {
    const w = setup(direct)
    await w.setProps({ route: null, checking: true })
    expect(isOpen(w)).toBe(true)
    await w.setProps({ checking: false })
    expect(isOpen(w)).toBe(false)
  })

  it('a first check never opens it on its own: nothing shows before there is a route', async () => {
    const w = setup(null)
    await w.setProps({ checking: true })
    expect(isOpen(w)).toBe(false)
  })

  it('the dots above the words wear the user bubble, its tail at the bottom right, and are not read out', () => {
    const w = setup(direct)
    expect(pill(w).classes()).toEqual(
      expect.arrayContaining(['message-bubble-surface--user', 'rounded-br-sm'])
    )
    expect(pill(w).attributes('aria-hidden')).toBe('true')
    expect(pill(w).find('.typing-dots').exists()).toBe(true)
  })

  it('a send hands over the room the line takes when its dots show: the bubble opens there', async () => {
    const shown = setup(direct)
    expect(shown.vm.handOff()).toBeDefined()
    shown.unmount()
    const closed = setup(null)
    expect(closed.vm.handOff()).toBeUndefined()
  })

  it('while the route is checked the words go, the dots stay: the draft is still there', async () => {
    const w = setup(direct)
    await w.setProps({ route: null, checking: true })
    expect(root(w).classes()).toEqual(expect.arrayContaining(['is-open', 'is-holding']))
    expect(root(w).classes('is-handed-off')).toBe(false)
  })

  it('a send during the check does not keep it open', async () => {
    const w = setup(direct)
    await w.setProps({ route: null, checking: true })
    w.vm.handOff()
    await w.setProps({ checking: false })
    expect(isOpen(w)).toBe(false)
    expect(root(w).classes('is-handed-off')).toBe(true)
  })

  it('sticky fallback channel with no skipped hop says it will stay within the cache window', () => {
    const w = setup({
      via: hop('AiHubMix', true, { executionMode: 'server', sticky: true }),
      skipped: [],
    })
    expect(words(w)).toBe('将沿用 AiHubMix（缓存期内）')
    expect(status(w).text()).toBe('将沿用 AiHubMix（缓存期内）')
  })

  it('skipped hop ahead of a sticky channel still describes the switch', () => {
    const w = setup({
      via: hop('AiHubMix', true, { executionMode: 'server', sticky: true }),
      skipped: [hop('work · 百炼', false, { reason: 'machine_unavailable' })],
    })
    expect(words(w)).toBe('将从 work · 百炼 切换到 AiHubMix')
  })
})
