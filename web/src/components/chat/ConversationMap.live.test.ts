import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterAll, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import ConversationMap from './ConversationMap.vue'
import type { ConversationMapNode, LiveRun } from '@/features/chat/utils/conversationMapLayout'

const node = (id: string, parentId: string | null, live?: LiveRun): ConversationMapNode => ({
  id,
  parentId,
  summary: id.startsWith('live:') ? '生成中' : id,
  message: {
    id,
    conversationId: 'conversation',
    role: parentId ? 'assistant' : 'user',
    content: id.startsWith('live:') ? '' : id,
    timestamp: 1,
    status: live?.status === 'running' ? 'streaming' : 'sent',
  },
  live,
})
const run: LiveRun = { sessionId: 'session', runId: 'run', status: 'running' }
const placeholder = node('live:session:run', 'user-1', run)

// Reduced motion settles the zoom between chat and map at once; after it, motion is
// back on so data changes animate.
let reduceMotion = true
const slides: Array<{ id: string; keyframes: Keyframe[] }> = []
const frames = (count: number) =>
  new Promise<void>((resolve) => {
    let seen = 0
    const tick = () => (++seen === count ? resolve() : requestAnimationFrame(tick))
    requestAnimationFrame(tick)
  })
async function openMap(nodes: ConversationMapNode[], text?: () => string | undefined) {
  const wrapper = mount(ConversationMap, {
    props: { nodes, activeId: placeholder.id, liveText: text && (() => text()) },
    global: {
      plugins: [createPinia()],
      stubs: { ConversationMinimap: true, MdPreview: true },
    },
  })
  const vm = wrapper.vm as unknown as { open: (element: HTMLElement) => Promise<void> }
  reduceMotion = true
  await vm.open(document.createElement('div'))
  await frames(8)
  await wrapper.vm.$nextTick()
  reduceMotion = false
  slides.length = 0
  return wrapper
}
/** Set new data and let the map settle what changed on screen. */
async function update(w: VueWrapper, props: Record<string, unknown>) {
  await w.setProps(props)
  await w.vm.$nextTick()
}
const selected = (w: VueWrapper) =>
  w.find('[data-map-node].is-selected').attributes('data-map-node')
const camera = (w: VueWrapper) => w.find('.map-grid pattern').attributes('patternTransform')

describe('ConversationMap live updates', () => {
  const descriptors = ['clientWidth', 'clientHeight'].map(
    (key) => [key, Object.getOwnPropertyDescriptor(HTMLElement.prototype, key)] as const
  )
  beforeAll(() => {
    for (const [key, size] of [
      ['clientWidth', 900],
      ['clientHeight', 650],
    ] as const)
      Object.defineProperty(HTMLElement.prototype, key, { configurable: true, get: () => size })
    HTMLElement.prototype.animate = function (this: HTMLElement, keyframes: Keyframe[]) {
      slides.push({
        id: this.querySelector<HTMLElement>('[data-map-node]')?.dataset.mapNode ?? '',
        keyframes,
      })
      return { cancel() {}, onfinish: null, oncancel: null } as unknown as Animation
    } as typeof HTMLElement.prototype.animate
  })
  // Reduced motion settles the zoom between chat and map at once.
  beforeEach(() => {
    // The config resets mocks before each test, so the layout stub goes here.
    // jsdom has no layout: a card is where its inline position puts it.
    const rect = HTMLElement.prototype.getBoundingClientRect
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
      this: HTMLElement
    ) {
      if (!this.classList.contains('map-node-group')) return rect.call(this)
      const at = (key: 'left' | 'top' | 'width' | 'height') => parseFloat(this.style[key]) || 0
      return new DOMRect(at('left'), at('top'), at('width'), at('height'))
    })
    vi.mocked(window.matchMedia).mockImplementation(
      (query: string) =>
        ({
          matches: query.includes('reduce') && reduceMotion,
          media: query,
          addEventListener: vi.fn(),
          removeEventListener: vi.fn(),
        }) as unknown as MediaQueryList
    )
  })
  afterAll(() => {
    for (const [key, descriptor] of descriptors)
      if (descriptor) Object.defineProperty(HTMLElement.prototype, key, descriptor)
  })

  it('writes a running placeholder on its card, on the map and the minimap', async () => {
    const w = await openMap([node('user-1', null), placeholder])
    const card = w.find(`[data-map-node="${placeholder.id}"]`)
    expect(card.find('.map-live-skeleton').exists()).toBe(true)
    expect(card.text()).not.toContain('进行中')
    expect(w.findComponent({ name: 'ConversationMinimap' }).props('nodes')).toEqual(
      expect.arrayContaining([expect.objectContaining({ id: placeholder.id, role: 'assistant' })])
    )
    w.unmount()
  })

  it('moves the selection to the reply that replaced its placeholder, camera unchanged', async () => {
    const w = await openMap([node('user-1', null), placeholder])
    expect(selected(w)).toBe(placeholder.id)
    const before = camera(w)
    await w.setProps({
      nodes: [node('user-1', null), node('reply-1', 'user-1', { ...run, status: 'succeeded' })],
    })
    expect(selected(w)).toBe('reply-1')
    expect(w.find(`[data-map-node="reply-1"]`).text()).toContain('已完成')
    expect(camera(w)).toBe(before)
    w.unmount()
  })

  it('falls back to the nearest remaining ancestor when the selected node goes away', async () => {
    const w = await openMap([node('user-1', null), node('reply-0', 'user-1'), placeholder])
    expect(selected(w)).toBe(placeholder.id)
    await w.setProps({ nodes: [node('user-1', null), node('reply-0', 'user-1')] })
    expect(selected(w)).toBe('user-1')
    w.unmount()
  })

  it('writes the streamed reply with the pen at its end, where this client holds it', async () => {
    const text = { value: '第一句' }
    const w = await openMap([node('user-1', null), placeholder], () => text.value)
    const card = () => w.find(`[data-map-node="${placeholder.id}"]`)
    expect(card().find('.map-live-text').text()).toBe('第一句')
    expect(card().find('.map-live-pen').exists()).toBe(true)
    expect(card().find('.map-live-skeleton').exists()).toBe(false)
    w.unmount()
  })

  it('draws a new node in from its parent, but not a reply that takes over its placeholder', async () => {
    const w = await openMap([node('user-1', null), placeholder])
    await update(w, {
      nodes: [node('user-1', null), placeholder, node('user-2', 'user-1')],
    })
    expect(w.find('[data-map-node="user-2"]').element.parentElement!.classList).toContain(
      'is-entering'
    )
    expect(w.find('[data-map-edge-enter="user-2"]').exists()).toBe(true)
    // The new edge is drawn by its overlay; the resting lines wait for it to land.
    expect(w.find('[data-map-edge-base="user-2"]').attributes('opacity')).toBe('0')

    await update(w, {
      nodes: [
        node('user-1', null),
        node('reply-1', 'user-1', { ...run, status: 'succeeded' }),
        node('user-2', 'user-1'),
      ],
    })
    const reply = w.find('[data-map-node="reply-1"]').element.parentElement!.classList
    expect(reply).toContain('is-replacing')
    expect(reply).not.toContain('is-entering')
    expect(w.find('[data-map-edge-enter="reply-1"]').exists()).toBe(false)
    w.unmount()
  })

  it('moves a writing card on, pointer and all, as its reply saves a first message', async () => {
    const w = await openMap([node('user-1', null), placeholder])
    const was = w.find(`[data-map-node="${placeholder.id}"]`).element.parentElement!.style.top
    // The reply's first message is saved under the question; the run writes on below it.
    await update(w, {
      nodes: [
        node('user-1', null),
        node('reply-1', 'user-1'),
        { ...placeholder, parentId: 'reply-1' },
      ],
    })
    const card = w.find(`[data-map-node="${placeholder.id}"]`)
    expect(card.element.parentElement!.style.top).not.toBe(was)
    // The same card, still writing: it slides from where it was rather than reappearing.
    expect(card.find('.map-live-pen').exists()).toBe(true)
    expect(card.element.parentElement!.classList).not.toContain('is-entering')
    const slide = slides.find((s) => s.id === placeholder.id)
    expect(slide?.keyframes[0]?.transform).toMatch(/^translate\(-?[\d.]+px, -?[\d.]+px\)$/)
    expect(slide?.keyframes[0]?.transform).not.toBe('translate(0px, 0px)')
    expect(w.find(`[data-map-edge-enter="${placeholder.id}"]`).classes()).toContain('is-moving')
    // The saved message takes over the spot it left: its content fades in, no pop.
    const reply = w.find('[data-map-node="reply-1"]').element.parentElement!.classList
    expect(reply).toContain('is-replacing')
    expect(reply).not.toContain('is-entering')
    w.unmount()
  })

  it('extends the highlighted path to a node the current branch grows', async () => {
    const w = await openMap([node('user-1', null), placeholder])
    await update(w, {
      nodes: [
        node('user-1', null),
        node('reply-1', 'user-1'),
        node('live:session:run-2', 'reply-1', { ...run, runId: 'run-2' }),
      ],
      activeId: 'live:session:run-2',
    })
    expect(w.find('[data-map-edge-fill="live:session:run-2"]').attributes('data-coverage')).toBe(
      '1'
    )
    w.unmount()
  })
})
