import { nextTick, ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import { reloadWhenIdle } from './serviceWorkerUpdate'

describe('service worker update', () => {
  it('reloads immediately when idle', () => {
    const reload = vi.fn()
    reloadWhenIdle(() => false, reload)
    expect(reload).toHaveBeenCalledOnce()
  })

  it('keeps the update pending while an executor serves another tab', async () => {
    const streaming = ref(false)
    const executorRequests = ref(1)
    const reload = vi.fn()
    reloadWhenIdle(() => streaming.value || executorRequests.value > 0, reload)
    await nextTick()
    expect(reload).not.toHaveBeenCalled()
    streaming.value = true
    executorRequests.value = 0
    await nextTick()
    expect(reload).not.toHaveBeenCalled()
    streaming.value = false
    await nextTick()
    expect(reload).toHaveBeenCalledOnce()
    streaming.value = true
    await nextTick()
    streaming.value = false
    await nextTick()
    expect(reload).toHaveBeenCalledOnce()
  })
})
