import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, describe, expect, it } from 'vitest'
import { nextTick } from 'vue'
import ToolCallBubble from './ToolCallBubble.vue'
import ToolCallFileGroupBubble from './ToolCallFileGroupBubble.vue'
import ToolCallReadFileView from './ToolCallReadFileView.vue'
import { buildFriendlyToolView, type FriendlyReadView } from './toolCallFriendly'
import type { ToolCallState } from '@/features/chat/types'

const src = 'https://s3.example.com/u/1/shot.png?signed=1'
const imageResult = 'Read image: /tmp/shot.png (8x8, 69B)'

const read = (id: string, overrides: Partial<ToolCallState> = {}): ToolCallState => ({
  id,
  name: 'Read',
  status: 'done',
  args: { file_path: `/tmp/${id}.png` },
  result: imageResult,
  images: [src],
  ...overrides,
})

function readView(result: string): FriendlyReadView {
  const view = buildFriendlyToolView('Read', { file_path: '/tmp/shot.png' }, result, {
    status: 'done',
    resultAvailable: true,
  })
  if (view?.kind !== 'read') throw new Error('not a read view')
  return view
}

let mounted: { unmount: () => void } | undefined
afterEach(() => {
  mounted?.unmount()
  document.body.innerHTML = ''
})

const shownImages = () =>
  [...document.body.querySelectorAll<HTMLImageElement>('.generated-image')].map((img) =>
    img.getAttribute('src')
  )

describe('a Read of an image', () => {
  it('shows its image in the card, collapsed or not', () => {
    setActivePinia(createPinia())
    mounted = mount(ToolCallBubble, {
      props: { toolCall: read('shot'), autoDetails: 'collapsed' },
      attachTo: document.body,
    })
    expect(shownImages()).toEqual([src])
    const img = document.body.querySelector('.generated-image')
    expect(img?.getAttribute('alt')).toBe('/tmp/shot.png 预览')
    expect(img?.closest('.generated-image-frame')).not.toBeNull()
  })

  it('shows each image of a group of Reads under its own row', () => {
    setActivePinia(createPinia())
    mounted = mount(ToolCallFileGroupBubble, {
      props: {
        kind: 'read',
        toolCalls: [read('a'), read('b', { images: undefined, result: '1\tx' })],
        autoDetails: 'collapsed',
      },
      attachTo: document.body,
    })
    expect(shownImages()).toEqual([src])
  })

  it.each(['row', 'inline'] as const)('has no text preview to hover (%s)', async (variant) => {
    const wrapper = mount(ToolCallReadFileView, {
      props: { read: readView(imageResult), images: [src], variant },
      attachTo: document.body,
    })
    mounted = wrapper
    expect(wrapper.find('[role="button"]').exists()).toBe(false)
  })
})

describe('a Read whose images are not shown in its row', () => {
  it.each(['row', 'inline'] as const)(
    'still has no text preview to hover when it carries images (%s)',
    (variant) => {
      const wrapper = mount(ToolCallReadFileView, {
        props: { read: readView(imageResult), hasImages: true, variant },
        attachTo: document.body,
      })
      mounted = wrapper
      expect(wrapper.find('[role="button"]').exists()).toBe(false)
    }
  )

  it('keeps the text preview when it carries no images', () => {
    const wrapper = mount(ToolCallReadFileView, {
      props: { read: readView('1\tconst a = 1'), hasImages: false, variant: 'row' },
      attachTo: document.body,
    })
    mounted = wrapper
    expect(wrapper.find('[role="button"]').exists()).toBe(true)
  })
})

describe.each(['row', 'inline'] as const)('a text Read (%s)', (variant) => {
  it('keeps its line preview and shows no image', async () => {
    const wrapper = mount(ToolCallReadFileView, {
      props: { read: readView('1\tconst a = 1'), variant },
      attachTo: document.body,
    })
    mounted = wrapper
    await wrapper.get('[role="button"]').trigger('mouseenter')
    await nextTick()
    await nextTick()
    expect(document.body.querySelector('img')).toBeNull()
    expect(document.body.textContent).toContain('const a = 1')
  })
})
