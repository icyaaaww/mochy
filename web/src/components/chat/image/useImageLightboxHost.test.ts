import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h, nextTick } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import { useImageLightboxHost } from './useImageLightboxHost'
import { injectImageLightbox, type ImageLightboxRequest } from './imageLightboxContext'

// Each render of the lightbox records whether it was open, so a test can tell an opening
// (closed, then open: its enter transition plays) from a mount that is open at once.
const renders = vi.hoisted(() => [] as boolean[])
vi.mock('./ImageLightbox.vue', async () => {
  const { defineComponent } = await import('vue')
  return {
    default: defineComponent({
      props: { open: Boolean, index: Number },
      emits: ['close', 'update:index'],
      setup(props) {
        return () => {
          renders.push(props.open)
          return null
        }
      },
    }),
  }
})

const request: ImageLightboxRequest = {
  items: [{ src: 'https://img.example.test/a.png' }, { src: 'https://img.example.test/b.png' }],
  index: 1,
  source: 'assistant',
}

function mountHost() {
  let host!: ReturnType<typeof useImageLightboxHost>
  let opener: ReturnType<typeof injectImageLightbox>
  const Child = defineComponent({
    setup() {
      opener = injectImageLightbox()
      return () => null
    },
  })
  const wrapper = mount(
    defineComponent({
      setup() {
        host = useImageLightboxHost()
        return () => [
          h(Child),
          host.lightbox.value ? h(host.lightbox.value, host.lightboxBindings.value) : null,
        ]
      },
    })
  )
  return { wrapper, host: () => host, open: (r: ImageLightboxRequest) => opener!.open(r) }
}

const settle = async () => {
  await vi.dynamicImportSettled()
  await flushPromises()
}

describe('useImageLightboxHost', () => {
  it('loads no lightbox until a picture is opened', async () => {
    renders.length = 0
    const { host } = mountHost()
    await settle()
    expect(host().lightbox.value).toBeNull()
    expect(renders).toEqual([])
  })

  it('opens nothing and loads nothing for a request without pictures', async () => {
    renders.length = 0
    const { host, open } = mountHost()
    open({ ...request, items: [] })
    await settle()
    expect(host().lightbox.value).toBeNull()
  })

  it('mounts the lightbox closed on its first opening, then opens it', async () => {
    renders.length = 0
    const { host, open } = mountHost()
    open(request)
    await settle()
    expect(renders[0]).toBe(false)
    expect(renders.at(-1)).toBe(true)
    expect(host().lightboxBindings.value).toMatchObject({ open: true, index: 1 })
  })

  it('opens at once when it is already loaded, and closes through its own event', async () => {
    const { wrapper, host, open } = mountHost()
    open(request)
    await settle()
    const lightbox = wrapper.findComponent(host().lightbox.value!)
    lightbox.vm.$emit('close')
    await nextTick()
    expect(host().lightboxBindings.value.open).toBe(false)

    open({ ...request, index: 0 })
    expect(host().lightboxBindings.value).toMatchObject({ open: true, index: 0 })
    lightbox.vm.$emit('update:index', 1)
    expect(host().lightboxBindings.value.index).toBe(1)
  })
})
