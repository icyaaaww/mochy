import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { defineComponent, h, ref, type Ref } from 'vue'
import {
  provideRetainedRow,
  provideRetainedScope,
  provideRetainedStateStore,
  resetRetained,
  useRetainedRef,
} from './retainedState'

function render(setup: () => void) {
  const Leaf = defineComponent({ setup: () => (setup(), () => null) })
  let store: Map<string, Ref<unknown>> | undefined
  mount(
    defineComponent({
      setup() {
        store = provideRetainedStateStore()
        return () => h(Leaf)
      },
    })
  )
  return store!
}

describe('retainedState', () => {
  it('keys a ref by the row its own component opens', () => {
    const store = render(() => {
      provideRetainedRow('a')
      useRetainedRef('fold', () => true)
    })
    expect([...store.keys()]).toEqual(['row:a/fold'])
  })

  it('nests scopes under the row in the same component', () => {
    const store = render(() => {
      provideRetainedRow('a')
      provideRetainedScope('tc:1')
      useRetainedRef('fold', () => true)
    })
    expect([...store.keys()]).toEqual(['row:a/tc:1/fold'])
  })

  it('stays a local ref without a scope', () => {
    const store = render(() => {
      expect(useRetainedRef('fold', () => 1).value).toBe(1)
    })
    expect(store.size).toBe(0)
  })

  // The share export renders bubbles under the card's store but outside any row.
  it('outside a row, a nested scope keeps its parts local', () => {
    const store = render(() => {
      provideRetainedScope('tc:1')
      expect(useRetainedRef('fold', () => 1).value).toBe(1)
    })
    expect(store.size).toBe(0)
  })

  it('resets one name in every row but the skipped ones, leaving other names', () => {
    const store = render(() => {})
    for (const row of ['a', 'b']) {
      store.set(`row:${row}/reader`, ref(true))
      store.set(`row:${row}/tc:1/reader`, ref(false))
      store.set(`row:${row}/fold`, ref(true))
    }
    resetRetained(store, 'reader', null, new Set(['b']))
    expect(Object.fromEntries([...store].map(([key, kept]) => [key, kept.value]))).toEqual({
      'row:a/reader': null,
      'row:a/tc:1/reader': null,
      'row:a/fold': true,
      'row:b/reader': true,
      'row:b/tc:1/reader': false,
      'row:b/fold': true,
    })
  })
})
