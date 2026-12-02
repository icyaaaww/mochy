import { describe, expect, it } from 'vitest'
import type ChatInput from '../ChatInput.vue'
import { useCardComposers } from './cardComposers'

type Composer = InstanceType<typeof ChatInput>
const composer = (name: string) => ({ name }) as unknown as Composer

describe('useCardComposers', () => {
  it('hands a picture to the main composer while nothing is edited', () => {
    const c = useCardComposers()
    const main = composer('main')
    c.main.value = main
    expect(c.active()).toBe(main)
  })

  it('hands it to the composer of the row being edited', () => {
    const c = useCardComposers()
    c.main.value = composer('main')
    const editor = composer('editor')
    c.editingId.value = 'm1'
    c.holdEditor('m1', editor)
    expect(c.active()).toBe(editor)
  })

  it('hands it to nothing while the edited row has not opened its composer yet', () => {
    const c = useCardComposers()
    c.main.value = composer('main')
    c.editingId.value = 'm1'
    expect(c.active()).toBeNull()
  })

  it('stops holding a row composer once it is handed back, and returns to the main one after the edit', () => {
    const c = useCardComposers()
    const main = composer('main')
    c.main.value = main
    c.editingId.value = 'm1'
    c.holdEditor('m1', composer('editor'))
    c.holdEditor('m1', null)
    expect(c.active()).toBeNull()
    c.editingId.value = null
    expect(c.active()).toBe(main)
  })
})
