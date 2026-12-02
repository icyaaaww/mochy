import { createPinia } from 'pinia'
import { createApp, defineComponent, h } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import {
  provideChatActionsSlot,
  recordChatActions,
  replayChatAction,
  type ShellActions,
} from '@/features/experience/actions'

// A recording keeps a send as its action's arguments; every recording, whichever shape
// the send had when it was made, replays as the one send the person made.
describe('replaying a send', () => {
  it('replays a send as the one send it was, from a recording of either shape', async () => {
    const sendMessage = vi.fn(async () => {})
    const source = { sendMessage, stopStreaming: vi.fn() } as unknown as ShellActions
    const app = createApp(
      defineComponent({
        setup() {
          recordChatActions(source)
          return () => h('div')
        },
      })
    )
    app.use(createPinia())
    const slot = provideChatActionsSlot(app)
    app.mount(document.createElement('div'))

    const image = { mimeType: 'image/png', data: '', s3Key: 'u/a.png' }
    const send = { text: 'hi', model: 'm1', attachments: [image], mode: 'agent', imageModel: 'g' }
    await replayChatAction(slot, 'sendMessage', [send])
    // Recorded while a send took its fields one by one, the image settings last.
    const old = ['hi', 'm1', undefined, [image], undefined, undefined, undefined, 'agent']
    await replayChatAction(slot, 'sendMessage', [...old, { imageModel: 'g' }])

    expect(sendMessage).toHaveBeenCalledTimes(2)
    for (const [call] of sendMessage.mock.calls as unknown as [unknown][])
      expect(call).toMatchObject(send)
    app.unmount()
  })
})
