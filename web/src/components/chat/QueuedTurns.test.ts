import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import QueuedTurns from './QueuedTurns.vue'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { chatActionsKey, type ChatActions } from '@/features/chat/composables/chatActions'
import { FLOW_EASING, MOTION } from '@/shared/motion/tokens'
import { sizeImage } from '@/test/imageSize'

const inbox = vi.hoisted(() => ({
  setDelivery: vi.fn(async () => {}),
  withdraw: vi.fn(async () => {}),
  retry: vi.fn(async () => {}),
  reconcile: vi.fn(async () => {}),
}))
vi.mock('@/features/chat/composables/sessionInbox', () => ({ useSessionInbox: () => inbox }))

describe('queued turns in the conversation', () => {
  it('renders nothing while nothing is queued', () => {
    const w = mount(QueuedTurns, { props: { conversationId: 'q-none', delivered: () => false } })
    expect(w.find('[aria-label="排队消息"]').isVisible()).toBe(false)
    w.unmount()
  })

  it('shows queued-turn-meta only when image params exist or frozen model/mode differs from active draft', async () => {
    const store = useChatStore()
    store.addQueuedInput('q-meta', {
      localId: 'plain-same',
      text: 'plain follow-up',
      status: 'queued',
      deliver: 'next_call',
      model: 'claude-sonnet',
      agent: { kind: 'temporary', chat: false, model: 'claude-sonnet' },
    })
    store.addQueuedInput('q-meta', {
      localId: 'with-params',
      text: 'draw a tree',
      status: 'queued',
      deliver: 'run_end',
      model: 'claude-sonnet',
      imageParams: { aspect_ratio: '16:9', quality: 'high' },
      agent: { kind: 'temporary', chat: false, model: 'claude-sonnet' },
    })
    store.addQueuedInput('q-meta', {
      localId: 'diff-model',
      text: 'other model turn',
      status: 'queued',
      deliver: 'next_call',
      model: 'gpt-image',
      agent: { kind: 'temporary', chat: false, model: 'gpt-image' },
    })
    store.addQueuedInput('q-meta', {
      localId: 'diff-mode',
      text: 'chat mode turn',
      status: 'queued',
      deliver: 'next_call',
      model: 'claude-sonnet',
      agent: { kind: 'temporary', chat: true, model: 'claude-sonnet' },
    })

    const w = mount(QueuedTurns, {
      props: {
        conversationId: 'q-meta',
        delivered: () => false,
        activeModel: 'claude-sonnet',
        activeMode: 'agent',
      },
    })
    await flushPromises()

    const metas = w.findAll('[data-testid="queued-turn-meta"]').map((el) => el.text())
    expect(metas).toEqual(['claude-sonnet · 16:9 · high', 'gpt-image', 'Chat · claude-sonnet'])

    // Switching the active composer model to gpt-image hides the matching gpt-image turn's meta
    // and surfaces the plain claude-sonnet turn's frozen model instead.
    await w.setProps({ activeModel: 'gpt-image' })
    const updatedMetas = w.findAll('[data-testid="queued-turn-meta"]').map((el) => el.text())
    expect(updatedMetas).toEqual([
      'claude-sonnet',
      'claude-sonnet · 16:9 · high',
      'Chat · claude-sonnet',
    ])
    w.unmount()
  })

  it('animates the first and subsequent queued bubbles without replaying on acknowledgement', async () => {
    const store = useChatStore()
    const wrapper = mount(QueuedTurns, {
      props: { conversationId: 'q-entry', delivered: () => false },
      global: { stubs: { 'transition-group': false } },
      // Attached: jsdom only resolves styles (the section's v-show) in the document.
      attachTo: document.body,
    })
    for (const localId of ['first', 'second']) {
      store.addQueuedInput('q-entry', {
        localId,
        text: localId,
        status: 'sending',
        deliver: 'next_call',
      })
      await flushPromises()
      const bubble = wrapper.findAll('.queued-turn-bubble').at(-1)!
      expect(wrapper.get('[aria-label="排队消息"]').isVisible()).toBe(true)
      expect(bubble.classes()).toContain('user-bubble-animate')
      await bubble.trigger('animationend')
      expect(bubble.classes()).not.toContain('user-bubble-animate')
      store.queuedInputs['q-entry']!.at(-1)!.status = 'queued'
      await wrapper.vm.$nextTick()
      expect(bubble.classes()).not.toContain('user-bubble-animate')
    }
    wrapper.unmount()
  })

  it('keeps the entrance through a status change before it ends (sending → queued)', async () => {
    const store = useChatStore()
    const wrapper = mount(QueuedTurns, {
      props: { conversationId: 'q-ack', delivered: () => false },
      global: { stubs: { 'transition-group': false } },
    })
    store.addQueuedInput('q-ack', {
      localId: 'a',
      text: 'a',
      status: 'sending',
      deliver: 'next_call',
    })
    await flushPromises()
    const bubble = wrapper.get('.queued-turn-bubble')
    expect(bubble.classes()).toEqual(expect.arrayContaining(['opacity-60', 'user-bubble-animate']))
    // Acknowledged mid-entrance: the dimming lifts, the entrance plays on.
    store.queuedInputs['q-ack']![0]!.status = 'queued'
    await flushPromises()
    expect(bubble.classes()).not.toContain('opacity-60')
    expect(bubble.classes()).toContain('user-bubble-animate')
    await bubble.trigger('animationend')
    expect(bubble.classes()).not.toContain('user-bubble-animate')
    wrapper.unmount()
  })

  it('does not animate restored queued bubbles or new bubbles with reduced motion', async () => {
    vi.mocked(window.matchMedia).mockReturnValue({
      matches: true,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    } as unknown as MediaQueryList)
    const store = useChatStore()
    store.addQueuedInput('q-restored', {
      localId: 'restored',
      text: 'restored',
      status: 'queued',
      deliver: 'next_call',
    })
    const wrapper = mount(QueuedTurns, {
      props: { conversationId: 'q-restored', delivered: () => false },
      global: { stubs: { 'transition-group': false } },
    })
    expect(wrapper.find('.user-bubble-animate').exists()).toBe(false)
    store.addQueuedInput('q-restored', {
      localId: 'new',
      text: 'new',
      status: 'sending',
      deliver: 'next_call',
    })
    await wrapper.vm.$nextTick()
    expect(wrapper.findAll('.queued-turn-bubble')).toHaveLength(2)
    expect(wrapper.find('.user-bubble-animate').exists()).toBe(false)
    wrapper.unmount()
  })

  it('lists queued turns as bubbles and withdraws only settled ones', () => {
    const store = useChatStore()
    store.addQueuedInput('q-list', {
      localId: 'a',
      text: 'queued one',
      status: 'queued',
      inboxId: 1,
      deliver: 'next_call',
    })
    store.addQueuedInput('q-list', {
      localId: 'b',
      text: 'in flight',
      status: 'sending',
      deliver: 'next_call',
    })
    const w = mount(QueuedTurns, { props: { conversationId: 'q-list', delivered: () => false } })
    const items = w.findAll('[aria-label="排队消息"] li')
    expect(items.map((li) => li.find('.queued-turn-bubble').text())).toEqual([
      'queued one',
      'in flight',
    ])
    const withdraw = w.findAll<HTMLButtonElement>('[aria-label="撤回排队消息"]')
    expect(withdraw.map((b) => b.element.disabled)).toEqual([false, true])
    w.unmount()
  })

  it('keeps a turn delivered while away looking as it was, with nothing left to do', () => {
    const store = useChatStore()
    store.addQueuedInput('q-delivered', {
      localId: 'd',
      text: 'sent while offline',
      status: 'delivered',
      inboxId: 3,
      deliver: 'next_call',
    })
    const w = mount(QueuedTurns, {
      props: { conversationId: 'q-delivered', delivered: () => false },
    })
    // Unchanged until its real turn takes over: no new label, not dimmed.
    expect(w.find('[role="status"]').text()).toBe('下一步送达')
    expect(w.find('.queued-turn-bubble').classes()).not.toContain('opacity-60')
    const buttons = w.findAll<HTMLButtonElement>('li button')
    expect(buttons.length).toBeGreaterThan(0)
    expect(buttons.every((b) => b.element.disabled)).toBe(true)
    w.unmount()
  })

  it('offers send now and defer-to-run-end per queued turn', () => {
    const store = useChatStore()
    store.addQueuedInput('q-mode', {
      localId: 'a',
      text: 'next call',
      status: 'queued',
      inboxId: 1,
      deliver: 'next_call',
    })
    store.addQueuedInput('q-mode', {
      localId: 'b',
      text: 'deferred',
      status: 'queued',
      inboxId: 2,
      deliver: 'run_end',
    })
    store.addQueuedInput('q-mode', {
      localId: 'c',
      text: 'changing',
      status: 'queued',
      inboxId: 3,
      deliver: 'next_call',
      changing: 'now',
    })
    const w = mount(QueuedTurns, { props: { conversationId: 'q-mode', delivered: () => false } })
    const items = w.findAll('[aria-label="排队消息"] li')
    expect(items.map((li) => li.text())).toEqual([
      expect.stringContaining('下一步送达'),
      expect.stringContaining('本轮结束后发送'),
      expect.stringContaining('立即发送中'),
    ])
    const now = w.findAll<HTMLButtonElement>('[aria-label="立即发送排队消息"]')
    expect(now.map((b) => b.element.disabled)).toEqual([false, false, true])
    const defer = w.findAll<HTMLButtonElement>('[aria-label="本轮结束后发送"]')
    expect(defer.map((b) => b.attributes('aria-pressed'))).toEqual(['false', 'true', 'false'])
    expect(defer[2]!.element.disabled).toBe(true)
    w.unmount()
  })

  it('keeps the delivery controls of a turn the server runs isolated in place, disabled', () => {
    const store = useChatStore()
    store.addQueuedInput('q-isolated', {
      localId: 'image',
      text: 'draw a cat',
      status: 'queued',
      inboxId: 1,
      deliver: 'run_end',
      isolated: true,
    })
    store.addQueuedInput('q-isolated', {
      localId: 'text',
      text: 'then summarize',
      status: 'queued',
      inboxId: 2,
      deliver: 'next_call',
    })
    const w = mount(QueuedTurns, {
      props: { conversationId: 'q-isolated', delivered: () => false },
    })
    const enabled = (li: ReturnType<typeof w.find>, selector: string) =>
      li.get(selector).attributes('disabled') === undefined
    const controls = w.findAll('[aria-label="排队消息"] li').map((li) => ({
      label: li.get('[role="status"]').text(),
      sendNow: enabled(li, '[aria-label="立即发送排队消息"]'),
      deliveryToggle: enabled(li, 'button[aria-label="本轮结束后发送"]'),
      withdraw: enabled(li, '[aria-label="撤回排队消息"]'),
    }))
    expect(controls).toEqual([
      { label: '本轮结束后发送', sendNow: false, deliveryToggle: false, withdraw: true },
      { label: '下一步送达', sendNow: true, deliveryToggle: true, withdraw: true },
    ])
    w.unmount()
  })

  it('veils send now in place while a pure-image run is active, and offers it once the run ends', async () => {
    const store = useChatStore()
    store.addQueuedInput('q-image-run', {
      localId: 'next',
      text: 'next call',
      status: 'queued',
      inboxId: 1,
      deliver: 'next_call',
    })
    store.addQueuedInput('q-image-run', {
      localId: 'end',
      text: 'deferred',
      status: 'queued',
      inboxId: 2,
      deliver: 'run_end',
    })
    store.addQueuedInput('q-image-run', {
      localId: 'image',
      text: 'draw a cat',
      status: 'queued',
      inboxId: 3,
      deliver: 'run_end',
      isolated: true,
    })
    const w = mount(QueuedTurns, {
      props: { conversationId: 'q-image-run', delivered: () => false, hideSendNow: true },
    })
    const controls = () =>
      w.findAll('[aria-label="排队消息"] li').map((li) => {
        const now = li.get<HTMLButtonElement>('[aria-label="立即发送排队消息"]')
        const withdraw = li.get<HTMLButtonElement>('[aria-label="撤回排队消息"]')
        return {
          sendNow: !now.element.disabled,
          reason: now.attributes('title'),
          withdraw: !withdraw.element.disabled,
        }
      })
    const imageRun = '生图运行中途无法送达，本轮结束后发送'
    const isolated = '生图消息单独运行，本轮结束后发送'
    expect(controls()).toEqual([
      { sendNow: false, reason: imageRun, withdraw: true },
      { sendNow: false, reason: imageRun, withdraw: true },
      { sendNow: false, reason: isolated, withdraw: true },
    ])

    await w.setProps({ hideSendNow: false })
    const offered = '立即发送：正在运行的工具转到后台继续跑'
    expect(controls()).toEqual([
      { sendNow: true, reason: offered, withdraw: true },
      { sendNow: true, reason: offered, withdraw: true },
      { sendNow: false, reason: isolated, withdraw: true },
    ])
    w.unmount()
  })

  it('shows queued images without text', () => {
    const store = useChatStore()
    store.addQueuedInput('q-image', {
      localId: 'a',
      text: '',
      attachments: [{ mimeType: 'image/png', data: 'AA==' }],
      status: 'queued',
      inboxId: 1,
      deliver: 'next_call',
    })
    const w = mount(QueuedTurns, { props: { conversationId: 'q-image', delivered: () => false } })
    expect(w.findAll('li img')).toHaveLength(1)
    expect(w.find('.queued-turn-bubble').exists()).toBe(false)
    w.unmount()
  })

  it('shows a placeholder, never an empty data: link, for a queued picture with no link or bytes', () => {
    const store = useChatStore()
    store.addQueuedInput('q-unsigned', {
      localId: 'a',
      text: 'look',
      attachments: [{ mimeType: 'image/png', data: '', s3Key: 'u/a.png' }],
      status: 'queued',
      inboxId: 1,
      deliver: 'next_call',
    })
    const w = mount(QueuedTurns, {
      props: { conversationId: 'q-unsigned', delivered: () => false },
    })
    expect(w.find('li img').exists()).toBe(false)
    expect(w.find('li [data-testid="queued-image-missing"]').exists()).toBe(true)
    w.unmount()
  })

  it('shows a queued picture smaller than its tile at its own size, a larger one filling it', async () => {
    const store = useChatStore()
    store.addQueuedInput('q-small-image', {
      localId: 'a',
      text: '',
      attachments: [
        { mimeType: 'image/png', data: 'AA==' },
        { mimeType: 'image/png', data: 'BB==' },
      ],
      status: 'queued',
      inboxId: 1,
      deliver: 'next_call',
    })
    const w = mount(QueuedTurns, {
      props: { conversationId: 'q-small-image', delivered: () => false },
    })
    const icon = w.get('li img:first-child')
    const photo = w.get('li img:last-child')
    sizeImage(icon.element, [20, 20], [48, 48])
    sizeImage(photo.element, [1024, 768], [48, 48])
    await icon.trigger('load')
    await photo.trigger('load')
    expect(icon.classes()).toContain('object-none')
    expect(photo.classes()).toContain('object-cover')
    w.unmount()
  })

  it("drives the chat shell's provided action instance, and only it", async () => {
    const store = useChatStore()
    store.addQueuedInput('q-actions', {
      localId: 'a',
      text: 'queued',
      status: 'queued',
      inboxId: 1,
      deliver: 'next_call',
    })
    store.addQueuedInput('q-actions', {
      localId: 'b',
      submissionId: 'b',
      text: 'unsure',
      status: 'uncertain',
      deliver: 'next_call',
    })
    store.inboxErrors['q-actions'] = '暂时无法确认排队状态，请重试'
    const actions = {
      setQueuedDelivery: vi.fn(async () => {}),
      withdrawQueued: vi.fn(),
      retryQueued: vi.fn(),
      reconcileQueue: vi.fn(),
    }
    const w = mount(QueuedTurns, {
      props: { conversationId: 'q-actions', delivered: () => false },
      global: { provide: { [chatActionsKey as symbol]: actions as unknown as ChatActions } },
    })
    await w.get('[aria-label="立即发送排队消息"]').trigger('click')
    await w.get('[aria-label="本轮结束后发送"]').trigger('click')
    await w.get('[role="alert"] button').trigger('click')
    await w.get('[aria-label="确认排队消息状态"]').trigger('click')
    await w.get('[aria-label="撤回排队消息"]').trigger('click')
    expect(actions.setQueuedDelivery.mock.calls).toEqual([
      ['q-actions', 'a', 'now'],
      ['q-actions', 'a', 'run_end'],
    ])
    expect(actions.reconcileQueue.mock.calls).toEqual([['q-actions']])
    expect(actions.retryQueued.mock.calls).toEqual([['q-actions', 'b']])
    expect(actions.withdrawQueued.mock.calls).toEqual([['q-actions', 'a']])
    w.unmount()
  })

  it('acts on the inbox directly, unrecorded, when no chat shell provides actions', async () => {
    const store = useChatStore()
    store.addQueuedInput('q-bare', {
      localId: 'a',
      text: 'queued',
      status: 'queued',
      inboxId: 1,
      deliver: 'next_call',
    })
    store.addQueuedInput('q-bare', {
      localId: 'b',
      submissionId: 'b',
      text: 'unsure',
      status: 'uncertain',
      deliver: 'next_call',
    })
    store.inboxErrors['q-bare'] = '暂时无法确认排队状态，请重试'
    const w = mount(QueuedTurns, { props: { conversationId: 'q-bare', delivered: () => false } })
    await w.get('[aria-label="立即发送排队消息"]').trigger('click')
    await w.get('[role="alert"] button').trigger('click')
    await w.get('[aria-label="确认排队消息状态"]').trigger('click')
    await w.get('[aria-label="撤回排队消息"]').trigger('click')
    expect(inbox.setDelivery.mock.calls).toEqual([['q-bare', 'a', 'now']])
    expect(inbox.reconcile.mock.calls).toEqual([['q-bare']])
    expect(inbox.retry.mock.calls).toEqual([['q-bare', 'b']])
    expect(inbox.withdraw.mock.calls).toEqual([['q-bare', 'a']])
    w.unmount()
  })

  // Delivered is asked of the conversation's data, not the DOM: under a virtualized
  // list the turn's row may not be mounted. Delivered, the real bubble takes over and
  // the queued one just goes; withdrawn, it drops back into the composer.
  it.each([
    [true, undefined, 0],
    [false, undefined, 1],
    // The inbox settled it delivered, but this conversation never showed its turn.
    [false, 'delivered' as const, 0],
  ])(
    'a leaving queued turn, delivered=%s, settled=%s, drops into the composer %i time(s)',
    async (delivered, settled, ghosts) => {
      vi.mocked(window.matchMedia).mockReturnValue({
        matches: false,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      } as unknown as MediaQueryList)
      const animate = vi.fn(() => ({ finished: new Promise(() => {}), cancel: vi.fn() }))
      Object.assign(HTMLElement.prototype, { animate })
      const host = document.createElement('div')
      host.className = 'chat-main-content'
      host.innerHTML = '<div data-keyboard-composer><textarea></textarea></div>'
      const list = host.appendChild(document.createElement('div'))
      document.body.append(host)
      const store = useChatStore()
      store.addQueuedInput('q-leave', {
        localId: 'leaving',
        text: 'leaving',
        status: 'queued',
        inboxId: 7,
        deliver: 'next_call',
      })
      const isDelivered = vi.fn(() => delivered)
      const w = mount(QueuedTurns, {
        props: { conversationId: 'q-leave', delivered: isDelivered },
        attachTo: list,
        global: { stubs: { 'transition-group': false } },
      })
      if (settled) store.settleInbox('q-leave', 7, settled)
      store.removeQueuedInput('q-leave', 'leaving')
      await w.vm.$nextTick()
      expect(isDelivered).toHaveBeenCalledWith(7)
      const dropped = document.body.querySelectorAll(
        ':scope > .queued-turn-bubble[aria-hidden="true"]'
      )
      expect(dropped.length).toBe(ghosts)
      // Every way out closes the turn's space rather than dropping it in one frame;
      // only a delivered one is empty while it closes (its real bubble took over).
      const row = w.get<HTMLElement>('[data-queued-inbox-id="7"]').element
      expect(row.dataset.flowLeaving).toBe('true')
      expect(row.style.visibility).toBe(delivered ? 'hidden' : '')
      w.unmount()
      dropped.forEach((ghost) => ghost.remove())
      host.remove()
      delete (HTMLElement.prototype as { animate?: unknown }).animate
    }
  )

  describe('the section opens and closes as one continuous height', () => {
    // Frames by hand, as in springAnimate.test.ts: each frame runs the pending
    // callbacks at the next 60Hz tick, with performance.now on the same clock.
    let now = 0
    let pending: FrameRequestCallback[] = []
    const frame = () => {
      now += 1000 / 60
      const run = pending
      pending = []
      for (const cb of run) cb(now)
    }
    type Leaving = { el: HTMLElement; frames: Keyframe[]; options: KeyframeAnimationOptions }
    let animations: Array<Leaving & { finish: () => void }> = []
    let resize: () => void = () => {}
    const stubMotion = (reduced = false) => {
      now = 0
      pending = []
      animations = []
      vi.mocked(window.matchMedia).mockReturnValue({
        matches: reduced,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      } as unknown as MediaQueryList)
      vi.spyOn(performance, 'now').mockImplementation(() => now)
      vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => pending.push(cb))
      vi.stubGlobal('cancelAnimationFrame', () => {})
      vi.stubGlobal(
        'ResizeObserver',
        class {
          constructor(callback: () => void) {
            const previous = resize
            resize = () => {
              previous()
              callback()
            }
          }
          observe() {}
          disconnect() {}
        }
      )
      Object.assign(HTMLElement.prototype, {
        animate(this: HTMLElement, frames: Keyframe[], options: KeyframeAnimationOptions) {
          let finish = () => {}
          const finished = new Promise<void>((resolve) => (finish = resolve))
          animations.push({ el: this, frames, options, finish })
          return { finished, cancel: vi.fn() }
        },
      })
    }
    afterEach(() => {
      delete (HTMLElement.prototype as { animate?: unknown }).animate
      resize = () => {}
      vi.unstubAllGlobals()
    })
    const queue = (conversationId: string, ...ids: number[]) => {
      const store = useChatStore()
      for (const id of ids)
        store.addQueuedInput(conversationId, {
          localId: `t${id}`,
          text: `turn ${id}`,
          status: 'queued',
          inboxId: id,
          deliver: 'next_call',
        })
      return store
    }
    const mountSection = (conversationId: string, delivered: (id: number) => boolean) =>
      mount(QueuedTurns, {
        props: { conversationId, delivered },
        attachTo: document.body,
        global: { stubs: { transition: false, 'transition-group': false } },
      })
    const section = (w: ReturnType<typeof mountSection>) =>
      w.get<HTMLElement>('[aria-label="排队消息"]').element
    const header = (w: ReturnType<typeof mountSection>) =>
      section(w).firstElementChild as HTMLElement
    const closing = (el: Element) => animations.find((a) => a.el === el)
    const closesOnLayout = (a: Leaving | undefined) => {
      expect(a?.frames.at(-1)).toMatchObject({ height: '0px' })
      expect(a?.options).toMatchObject({
        duration: MOTION.layout.duration,
        easing: FLOW_EASING.layout,
      })
    }

    it('delivering the last turn closes its space, the dashed header and the tint together', async () => {
      stubMotion()
      const store = queue('q-last', 1)
      const w = mountSection('q-last', () => true)
      const row = w.get<HTMLElement>('[data-queued-inbox-id="1"]').element
      const head = header(w)
      ;(head.firstElementChild as HTMLElement).style.height = '25px'

      store.removeQueuedInput('q-last', 't1')
      await w.vm.$nextTick()

      // Nothing leaves the layout in this frame: the delivered turn's space and the
      // header close on the layout spring, from the same frame and for the same time
      // as the real row opening above, so the conversation's height moves on.
      expect(row.isConnected).toBe(true)
      expect(row.style.visibility).toBe('hidden')
      closesOnLayout(closing(row))
      // The header closes on the layout spring from its full height, clipped.
      expect(head.style.overflow).toBe('clip')
      frame()
      expect(parseFloat(head.style.height)).toBeGreaterThan(25 * (5 / 6))
      // The tint reaches the bottom of the scroll area whatever the height: it fades.
      const tint = closing(section(w))
      expect(tint?.frames).toEqual([{ opacity: 1 }, { opacity: 0 }])
      expect(tint?.options).toMatchObject({ duration: MOTION.layout.duration, fill: 'forwards' })
      expect(section(w).style.display).not.toBe('none')

      for (let i = 0; i < 40; i++) frame()
      for (const a of animations) a.finish()
      await flushPromises()
      expect(row.isConnected).toBe(false)
      expect(head.style.height).toBe('0px')
      expect(section(w).style.display).toBe('none')
      w.unmount()
    })

    it('delivering one of several turns closes only its own space', async () => {
      stubMotion()
      const store = queue('q-some', 1, 2)
      const w = mountSection('q-some', (id) => id === 1)
      const row = w.get<HTMLElement>('[data-queued-inbox-id="1"]').element

      store.removeQueuedInput('q-some', 't1')
      await w.vm.$nextTick()

      closesOnLayout(closing(row))
      expect(row.style.visibility).toBe('hidden')
      expect(closing(header(w))).toBeUndefined()
      expect(closing(section(w))).toBeUndefined()
      for (const a of animations) a.finish()
      await flushPromises()
      expect(row.isConnected).toBe(false)
      expect(w.findAll('[data-queued-inbox-id]')).toHaveLength(1)
      expect(section(w).style.display).not.toBe('none')
      w.unmount()
    })

    it('withdrawing the last turn closes the section the same way', async () => {
      stubMotion()
      const store = queue('q-withdraw-last', 4)
      const w = mountSection('q-withdraw-last', () => false)
      const head = header(w)
      ;(head.firstElementChild as HTMLElement).style.height = '25px'

      store.removeQueuedInput('q-withdraw-last', 't4')
      await w.vm.$nextTick()

      closesOnLayout(closing(w.get('[data-queued-inbox-id="4"]').element))
      // From rest the spring holds its first frame where it is, then closes.
      frame()
      frame()
      expect(parseFloat(head.style.height)).toBeLessThan(25)
      expect(closing(section(w))?.frames).toEqual([{ opacity: 1 }, { opacity: 0 }])
      for (const a of animations) a.finish()
      await flushPromises()
      expect(section(w).style.display).toBe('none')
      w.unmount()
    })

    it('the first queued turn opens with the header: no frame steps', async () => {
      stubMotion()
      const w = mountSection('q-first', () => false)
      expect(section(w).style.display).toBe('none')

      const head = header(w)
      ;(head.firstElementChild as HTMLElement).style.height = '25px'
      queue('q-first', 1)
      await w.vm.$nextTick()
      const row = w.get<HTMLElement>('[data-queued-inbox-id="1"]').element
      // Both start closed, then open on the layout spring toward their content.
      expect(head.style.height).toBe('0px')
      expect(row.style.height).toBe('0px')
      expect(closing(section(w))?.frames).toEqual([{ opacity: 0 }, { opacity: 1 }])
      ;(row.firstElementChild as HTMLElement).style.height = '74px'
      resize()
      // At rest the inline height is cleared: the box is its content's height.
      const height = (el: HTMLElement, natural: number) =>
        el.style.height ? parseFloat(el.style.height) : natural
      const totals: number[] = []
      for (let i = 0; i < 40; i++) {
        frame()
        totals.push(height(head, 25) + height(row, 74))
      }
      const steps = totals.slice(1).map((total, i) => total - totals[i]!)
      // Nothing jumps in, and it never overshoots.
      expect(steps.find((step) => step > 0)!).toBeLessThan(99 / 6)
      expect(Math.max(...steps)).toBeLessThan(99 / 4)
      expect(Math.max(...totals)).toBeLessThanOrEqual(99.25)
      expect(totals.at(-1)).toBe(99)
      w.unmount()
    })

    it('a turn queued while the section closes turns the header and tint back from where they are', async () => {
      stubMotion()
      const store = queue('q-again', 1)
      const w = mountSection('q-again', () => true)
      const head = header(w)
      ;(head.firstElementChild as HTMLElement).style.height = '25px'
      store.removeQueuedInput('q-again', 't1')
      await w.vm.$nextTick()
      for (let i = 0; i < 6; i++) frame()
      const closingAt = parseFloat(head.style.height)
      expect(closingAt).toBeGreaterThan(0)
      expect(closingAt).toBeLessThan(25)

      queue('q-again', 2)
      await w.vm.$nextTick()
      // The header is the same element, carrying on from its height (no frame drops it).
      expect(header(w)).toBe(head)
      frame()
      const next = parseFloat(head.style.height)
      expect(Math.abs(next - closingAt)).toBeLessThan(25 / 4)
      for (let i = 0; i < 40; i++) frame()
      expect(head.style.height).toBe('')
      // The tint turns back from the opacity it reached, not from 0.
      const back = animations.filter((a) => a.el === section(w)).at(-1)
      expect(back?.frames.at(-1)).toEqual({ opacity: 1 })
      w.unmount()
    })

    it('reduced motion: delivery and the section exit take effect at once', async () => {
      stubMotion(true)
      const store = queue('q-reduced', 1)
      const w = mountSection('q-reduced', () => true)
      store.removeQueuedInput('q-reduced', 't1')
      await flushPromises()
      expect(animations).toHaveLength(0)
      expect(w.find('[data-queued-inbox-id="1"]').exists()).toBe(false)
      expect(section(w).style.display).toBe('none')
      w.unmount()
    })
  })
})
