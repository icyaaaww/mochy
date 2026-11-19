import { beforeEach, describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useUiStore } from '@/shared/stores/uiStore'

describe('useUiStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('会更新布局相关状态', () => {
    const store = useUiStore()
    store.setNavButtonExpanded(true)

    expect(store.isNavButtonExpanded).toBe(true)
  })
})
