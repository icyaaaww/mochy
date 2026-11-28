import { describe, expect, it } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { RECORDED_DRAFT_KEY, recordedPath } from './recordedDraft'

// A new conversation's draft key never leaves this client: a recorded turn names the draft's
// address by the recorded key, which a replay opens as its draft; other addresses as they are.
describe('the address a recorded turn starts from', () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/chat', name: 'chat', component: {} },
      { path: '/chat/c/:id', name: 'conversation', component: {} },
      { path: '/chat/draft/:key', name: 'draft', component: {} },
    ],
  })

  it('names a draft by the recorded key, keeping the rest of its address', async () => {
    await router.push('/chat/draft/0b9a7c1e-key?from=list#end')
    expect(recordedPath(router)).toBe(`/chat/draft/${RECORDED_DRAFT_KEY}?from=list#end`)
    expect(recordedPath(router)).not.toContain('0b9a7c1e-key')
  })

  it('keeps any other address as it is', async () => {
    await router.push('/chat/c/s1?from=list')
    expect(recordedPath(router)).toBe('/chat/c/s1?from=list')
    await router.push('/chat')
    expect(recordedPath(router)).toBe('/chat')
  })
})
