import { describe, expect, it } from 'vitest'
import { defineComponent, h, nextTick, reactive } from 'vue'
import { mount } from '@vue/test-utils'
import {
  collectBranchAttachments,
  injectBranchAttachments,
  provideBranchAttachments,
  type BranchAttachments,
} from './branchAttachments'
import type { Message } from '@/features/chat/types'

const message = (id: string, fields: Partial<Message>): Message => ({
  id,
  conversationId: 'b1',
  role: 'assistant',
  content: '',
  timestamp: 1,
  ...fields,
})

describe('collectBranchAttachments', () => {
  it("indexes users', replies' and tool results' images by their server reference", () => {
    const byRef = collectBranchAttachments([
      message('u', {
        role: 'user',
        attachments: [
          {
            mimeType: 'image/png',
            data: '',
            url: 'https://s/u.png',
            s3Key: 'k/u',
            ref: 'attachment:/u/0',
          },
          { mimeType: 'image/jpeg', data: 'AAAA', ref: 'attachment:/u/1' },
        ],
      }),
      message('a', {
        imageItems: [{ src: 'https://s/a.png', ref: 'attachment:/a/0', originKey: 'o-a' }],
      }),
      message('t', {
        tool_calls: [
          {
            id: 'c1',
            name: 'Read',
            status: 'done',
            imageItems: [
              {
                src: 'https://s/t.png',
                ref: 'attachment:/t/0',
                sourceRef: 'attachment:/a/0',
              },
            ],
          },
        ],
      }),
    ])
    expect([...byRef.keys()]).toEqual([
      'attachment:/u/0',
      'attachment:/u/1',
      'attachment:/a/0',
      'attachment:/t/0',
    ])
    expect(byRef.get('attachment:/u/0')).toEqual({
      src: 'https://s/u.png',
      mimeType: 'image/png',
      s3Key: 'k/u',
      ref: 'attachment:/u/0',
    })
    expect(byRef.get('attachment:/u/1')?.src).toBe('data:image/jpeg;base64,AAAA')
    expect(byRef.get('attachment:/t/0')?.sourceRef).toBe('attachment:/a/0')
  })

  it('leaves out an image without a reference or without anything to show', () => {
    const byRef = collectBranchAttachments([
      message('a', {
        imageItems: [
          { src: 'https://s/inline.png' },
          { src: '', s3Key: 'k/unsigned', ref: 'attachment:/a/1' },
        ],
      }),
    ])
    expect(byRef.size).toBe(0)
  })

  it('keeps the latest copy of a reference, whose link is the freshest', () => {
    const byRef = collectBranchAttachments([
      message('a', { imageItems: [{ src: 'https://s/old', ref: 'attachment:/a/0' }] }),
      message('a2', { imageItems: [{ src: 'https://s/new', ref: 'attachment:/a/0' }] }),
    ])
    expect(byRef.get('attachment:/a/0')?.src).toBe('https://s/new')
  })

  it('is empty for no messages', () => {
    expect(collectBranchAttachments([]).size).toBe(0)
  })
})

describe('provideBranchAttachments', () => {
  it('gives descendants the index, following the messages as they change', async () => {
    const messages = reactive<Message[]>([])
    let seen: { value: BranchAttachments } | undefined
    const Child = defineComponent({
      setup() {
        seen = injectBranchAttachments()
        return () => h('span')
      },
    })
    const Parent = defineComponent({
      setup() {
        provideBranchAttachments(() => messages)
        return () => h(Child)
      },
    })
    const wrapper = mount(Parent)
    expect(seen?.value.size).toBe(0)
    messages.push(message('a', { imageItems: [{ src: 'https://s/a', ref: 'attachment:/a/0' }] }))
    await nextTick()
    expect(seen?.value.get('attachment:/a/0')?.src).toBe('https://s/a')
    wrapper.unmount()
  })

  it('gives an empty index where no conversation provides one', () => {
    let seen: { value: BranchAttachments } | undefined
    const Lone = defineComponent({
      setup() {
        seen = injectBranchAttachments()
        return () => h('span')
      },
    })
    mount(Lone).unmount()
    expect(seen?.value.size).toBe(0)
  })
})
