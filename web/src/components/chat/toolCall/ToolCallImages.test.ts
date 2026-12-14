import { mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ToolCallImages from './ToolCallImages.vue'
import { IMAGE_LIGHTBOX_KEY, type ImageLightboxHost } from '../image/imageLightboxContext'
import { sizeImage } from '@/test/imageSize'

let wrapper: VueWrapper | undefined
afterEach(() => wrapper?.unmount())

const expiredTiles = (w: VueWrapper) => w.findAll('button').filter((b) => b.text() === '加载失败')

describe('ToolCallImages', () => {
  it('shows the 加载失败 tile when a link fails to load, still opening the lightbox, and the image again once re-signed', async () => {
    const open = vi.fn()
    const host = { open } as unknown as ImageLightboxHost
    wrapper = mount(ToolCallImages, {
      props: { images: ['https://s3.example.test/a.png?sig=old'], label: 'sketch.png' },
      global: { provide: { [IMAGE_LIGHTBOX_KEY as symbol]: host } },
    })
    expect(wrapper.find('img').exists()).toBe(true)
    expect(expiredTiles(wrapper)).toHaveLength(0)

    await wrapper.get('img').trigger('error')
    expect(wrapper.find('img').exists()).toBe(false)
    expect(expiredTiles(wrapper)).toHaveLength(1)

    await wrapper.get('button').trigger('click')
    expect(open).toHaveBeenCalledWith(expect.objectContaining({ index: 0, source: 'tool_read' }))

    await wrapper.setProps({ images: ['https://s3.example.test/a.png?sig=new'] })
    expect(wrapper.get('img').attributes('src')).toBe('https://s3.example.test/a.png?sig=new')
    expect(expiredTiles(wrapper)).toHaveLength(0)
  })

  it('shows the 加载失败 tile when the server sent no link', () => {
    wrapper = mount(ToolCallImages, {
      props: { images: [''], imageItems: [{ src: '' }], label: 'sketch.png' },
    })
    expect(wrapper.find('img').exists()).toBe(false)
    expect(expiredTiles(wrapper)).toHaveLength(1)
  })

  const loadSized = async (natural: [number, number], shown: [number, number]) => {
    const w = mount(ToolCallImages, {
      props: { images: ['https://s3.example.test/picture.png'], label: 'picture.png' },
    })
    wrapper = w
    const img = w.get('img')
    sizeImage(img.element, natural, shown)
    await img.trigger('load')
    return { img, frame: w.get('button') }
  }

  it('shows a picture shorter than its frame at its own size instead of scaling it up', async () => {
    const { img, frame } = await loadSized([64, 64], [118, 118])
    expect(img.classes()).toContain('is-small')
    expect(frame.classes()).toContain('is-small')
  })

  it("shows a narrow picture the frame's minimum width would stretch at its own size too", async () => {
    const { img } = await loadSized([30, 200], [64, 118])
    expect(img.classes()).toContain('is-small')
  })

  it('keeps a picture larger than its frame filling it', async () => {
    const { img } = await loadSized([600, 800], [89, 118])
    expect(img.classes()).not.toContain('is-small')
  })
})
