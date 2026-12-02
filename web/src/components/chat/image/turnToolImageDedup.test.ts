import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { defineComponent, h, ref } from 'vue'
import type { Message, ToolCallState } from '@/features/chat/types'
import type { MessageImageItem } from '@/shared/models/imageCapabilities'
import {
  injectToolImageRepeats,
  provideToolImageRepeats,
  shownToolImages,
  turnToolImageRepeats,
  type ToolImageRepeats,
} from './turnToolImageDedup'

const item = (originKey?: string, ref = `attachment:/n/${originKey}`): MessageImageItem => ({
  src: `https://signed.example.test/${originKey ?? 'none'}.png`,
  ref,
  ...(originKey ? { originKey } : {}),
})

const tool = (id: string, ...imageItems: MessageImageItem[]): ToolCallState => ({
  id,
  name: 'Read',
  status: 'done',
  imageItems,
})

let seq = 0
const user = (overrides: Partial<Message> = {}): Message => ({
  id: `u${++seq}`,
  conversationId: 'c',
  role: 'user',
  content: 'hi',
  timestamp: seq,
  ...overrides,
})
const reply = (tools: ToolCallState[], overrides: Partial<Message> = {}): Message => ({
  id: `a${++seq}`,
  conversationId: 'c',
  role: 'assistant',
  content: '',
  timestamp: seq,
  tool_calls: tools,
  ...overrides,
})

const asObject = (repeats: ToolImageRepeats) =>
  Object.fromEntries([...repeats].map(([id, keys]) => [id, [...keys]]))

describe('turnToolImageRepeats', () => {
  it('keeps a picture on the first tool of the turn and marks later tools as repeating it', () => {
    const repeats = turnToolImageRepeats([
      user(),
      reply([tool('gen', item('key:a'), item('key:b'))]),
      reply([tool('read', item('key:a'))]),
    ])
    expect(asObject(repeats)).toEqual({ read: ['key:a'] })
  })

  it('counts tools in order across the replies and tool calls of one turn', () => {
    const repeats = turnToolImageRepeats([
      user(),
      reply([tool('t1', item('key:a')), tool('t2', item('key:a'), item('key:b'))]),
      reply([tool('t3', item('key:b'), item('key:c'))]),
    ])
    expect(asObject(repeats)).toEqual({ t2: ['key:a'], t3: ['key:b'] })
  })

  it('never treats an image without the server origin key as a repeat', () => {
    const same = 'attachment:/n/0'
    const repeats = turnToolImageRepeats([
      user(),
      reply([tool('t1', item(undefined, same)), tool('t2', item(undefined, same))]),
    ])
    expect(repeats.size).toBe(0)
  })

  it('keeps turns apart', () => {
    const repeats = turnToolImageRepeats([
      user(),
      reply([tool('t1', item('key:a'))]),
      user(),
      reply([tool('t2', item('key:a'))]),
    ])
    expect(repeats.size).toBe(0)
  })

  it('treats a notice delivered inside the run as part of its turn', () => {
    const repeats = turnToolImageRepeats([
      user(),
      reply([tool('t1', item('key:a'))]),
      user({ hidden: true, notice: true, continuesRun: true }),
      reply([tool('t2', item('key:a'))]),
    ])
    expect(asObject(repeats)).toEqual({ t2: ['key:a'] })
  })

  it('never turns an earlier tool into a repeat when a later one appears', () => {
    const turn = [user(), reply([tool('t1', item('key:a'))])]
    expect(turnToolImageRepeats(turn).has('t1')).toBe(false)
    const grown = turnToolImageRepeats([...turn, reply([tool('t2', item('key:a'))])])
    expect(grown.has('t1')).toBe(false)
    expect(asObject(grown)).toEqual({ t2: ['key:a'] })
  })

  it('leaves a reply’s own images and the user’s attachments out', () => {
    const body = item('key:a')
    const repeats = turnToolImageRepeats([
      user({
        attachments: [{ mimeType: 'image/png', data: '', ref: 'attachment:/u/0', s3Key: 'a' }],
      }),
      reply([], { imageItems: [body] }),
      reply([tool('t1', item('key:a'))]),
    ])
    expect(repeats.size).toBe(0)
  })

  it('keeps a tool that shows one picture twice whole, and the same call seen twice', () => {
    const call = tool('t1', item('key:a'), item('key:a'))
    const repeats = turnToolImageRepeats([user(), reply([call]), reply([call])])
    expect(repeats.size).toBe(0)
  })

  it('lets nothing in a superseded attempt claim a picture', () => {
    const repeats = turnToolImageRepeats([
      user(),
      reply([tool('old', item('key:a'))], { superseded: true }),
      reply([tool('new', item('key:a'))]),
    ])
    expect(repeats.size).toBe(0)
  })

  it('is empty for no messages', () => {
    expect(turnToolImageRepeats([]).size).toBe(0)
  })
})

describe('shownToolImages', () => {
  const a = item('key:a')
  const b = item('key:b')
  const bare = item(undefined)

  it('leaves out only the repeated pictures', () => {
    expect(shownToolImages([a, b, bare], new Set(['key:a']))).toEqual([b, bare])
  })

  it('shows every picture when nothing repeats', () => {
    const items = [a, b]
    expect(shownToolImages(items, undefined)).toBe(items)
    expect(shownToolImages(items, new Set())).toBe(items)
  })

  it('can leave none', () => {
    expect(shownToolImages([a], new Set(['key:a']))).toEqual([])
  })
})

describe('provide and inject', () => {
  const probe = (seen: { value?: ToolImageRepeats }) =>
    defineComponent({
      setup() {
        const repeats = injectToolImageRepeats()
        return () => {
          seen.value = repeats.value
          return h('i')
        }
      },
    })

  it('is empty where no conversation provides it', () => {
    const seen: { value?: ToolImageRepeats } = {}
    mount(probe(seen)).unmount()
    expect(seen.value?.size).toBe(0)
  })

  it('follows the provided messages as they grow', async () => {
    const seen: { value?: ToolImageRepeats } = {}
    const messages = ref<Message[]>([user(), reply([tool('t1', item('key:a'))])])
    const Child = probe(seen)
    const wrapper = mount(
      defineComponent({
        setup() {
          provideToolImageRepeats(() => messages.value)
          return () => h(Child)
        },
      })
    )
    expect(seen.value?.size).toBe(0)
    messages.value = [...messages.value, reply([tool('t2', item('key:a'))])]
    await wrapper.vm.$nextTick()
    expect(seen.value && asObject(seen.value)).toEqual({ t2: ['key:a'] })
    wrapper.unmount()
  })
})
