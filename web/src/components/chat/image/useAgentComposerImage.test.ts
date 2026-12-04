import { ref } from 'vue'
import { describe, expect, it } from 'vitest'
import { useAgentComposerImage } from './useAgentComposerImage'
import type { ModelCapabilityLike } from '@/shared/models/imageCapabilities'

type TestModel = { id: string; name: string } & ModelCapabilityLike

const models = ref<TestModel[]>([
  { id: 'chat-text', name: 'Chat Text', modalities: { in: ['text', 'image'], out: ['text'] } },
  {
    id: 'img-edit',
    name: 'Image Edit',
    modalities: { in: ['text', 'image'], out: ['image'] },
    supportsTools: false,
  },
  {
    id: 'img-t2i',
    name: 'Text to Image',
    modalities: { in: ['text'], out: ['image'] },
    supportsTools: false,
  },
])

describe('useAgentComposerImage placeholders', () => {
  it('uses concise placeholders for pure-image models and undefined for text models', () => {
    const activeModelId = ref('chat-text')
    const composer = useAgentComposerImage({ models, activeModelId: () => activeModelId.value })

    expect(composer.placeholder.value).toBeUndefined()

    activeModelId.value = 'img-edit'
    expect(composer.placeholder.value).toBe('描述想画的画面')

    composer.attachmentCount.value = 1
    expect(composer.placeholder.value).toBe('描述如何修改或参考这些图片')

    composer.attachmentCount.value = 0
    activeModelId.value = 'img-t2i'
    expect(composer.placeholder.value).toBe('描述想画的画面')
  })
})
