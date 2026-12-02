import { mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick, ref } from 'vue'
import ChatImages from './ChatImages.vue'
import { provideLatestTurn, provideMessageTurn } from './imageFold'
import type { TurnRow } from '@/features/chat/utils/turns'
import { provideRetainedRow, provideRetainedStateStore } from '../retainedState'

// Whether a change of the fold may play is the component's to say; the motion itself
// is useImageFoldMotion's (its own tests). Keep the options it is given.
const motion = vi.hoisted(() => ({ mayPlay: (): boolean => false }))
vi.mock('./useImageFoldMotion', async () => {
  const { ref: vueRef } = await import('vue')
  return {
    useImageFoldMotion: (options: { mayPlay: () => boolean }) => {
      motion.mayPlay = options.mayPlay
      return { moving: vueRef(false) }
    },
  }
})

let wrapper: VueWrapper | undefined
afterEach(() => wrapper?.unmount())

const pictures = Array.from({ length: 4 }, (_, i) => ({
  src: `https://signed.example.test/${i}.png`,
}))

describe('ChatImages: which folds play', () => {
  it("plays the reader's own fold and unfold", async () => {
    wrapper = mount(ChatImages, { props: { items: pictures } })
    await wrapper.get('[data-testid="chat-image-toggle"]').trigger('click')
    expect(motion.mayPlay()).toBe(true)
    await wrapper.get('[data-testid="chat-image-toggle"]').trigger('click')
    expect(motion.mayPlay()).toBe(true)
  })

  it.each([
    ['plays', true],
    ['lands at once', false],
  ])(
    '%s the fold a new turn makes, as the reader did or did not watch it begin',
    async (_, live) => {
      const rows = ref<TurnRow[]>([
        { id: 'u1', role: 'user' },
        { id: 'a1', role: 'assistant' },
      ])
      const Row = defineComponent({
        setup() {
          provideRetainedRow('a1')
          provideMessageTurn(() => 'a1')
          return () => h(ChatImages, { items: pictures })
        },
      })
      wrapper = mount(
        defineComponent({
          setup() {
            provideRetainedStateStore()
            provideLatestTurn(
              () => rows.value,
              (row) => live && row.id === 'u2'
            )
            return () => h(Row)
          },
        })
      )
      expect(wrapper.find('[data-testid="chat-image-pile"]').exists()).toBe(false)

      rows.value = [...rows.value, { id: 'u2', role: 'user' }]
      await nextTick()
      expect(wrapper.find('[data-testid="chat-image-pile"]').exists()).toBe(true)
      expect(motion.mayPlay()).toBe(live)
    }
  )
})
