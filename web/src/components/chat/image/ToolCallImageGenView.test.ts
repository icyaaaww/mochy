import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ToolCallBubble from '../ToolCallBubble.vue'
import ToolCallImageGenView from './ToolCallImageGenView.vue'
import { SESSION_TOOLS_ACTION_KEY, type SessionToolsActionHost } from './imageLightboxContext'
import type { ToolCallState } from '@/features/chat/types'

let wrapper: VueWrapper | undefined

beforeEach(() => {
  setActivePinia(createPinia())
})

afterEach(() => {
  wrapper?.unmount()
})

describe('ToolCallImageGenView and ToolCallBubble image tools', () => {
  it('renders prompt, params, reference images, and revised_prompt inside details', () => {
    wrapper = mount(ToolCallImageGenView, {
      props: {
        view: {
          kind: 'image-gen',
          displayName: '生成图片',
          prompt: 'minimalist desk lamp',
          modelName: 'GPT Image',
          params: { aspect_ratio: '16:9', quality: 'high' },
          referenceImages: ['attachment:/msg-1/0'],
          revisedPrompt: 'warm studio lighting desk lamp',
          needsModelConfig: false,
        },
      },
    })

    expect(wrapper.text()).toContain('minimalist desk lamp')
    expect(wrapper.text()).toContain('16:9 · high')
    expect(wrapper.text()).toContain('attachment:/msg-1/0')
    expect(wrapper.text()).toContain('warm studio lighting desk lamp')
  })

  it('shows 1-line header and full-size ChatImages outside collapse in standalone and merged modes', async () => {
    const tc: ToolCallState = {
      id: 'tc-gen-1',
      name: 'generate_image',
      status: 'done',
      args: JSON.stringify({ prompt: 'a sunset over mountains', aspect_ratio: '16:9' }),
      result: JSON.stringify({ ok: true }),
      imageItems: [
        {
          src: 'https://signed.example.test/sunset.png',
          s3Key: 'images/generated/sunset.png',
          mimeType: 'image/png',
          ref: 'attachment:/tool-1/0',
        },
      ],
      meta: {
        imageGen: {
          model: 'gpt-image',
          model_name: 'GPT Image',
          params: { aspect_ratio: '16:9' },
          revised_prompt: 'vivid alpine sunset',
        },
      },
    }

    for (const framed of [false, true]) {
      wrapper?.unmount()
      wrapper = mount(ToolCallBubble, {
        props: { toolCall: tc, framed, detailsMode: 'collapsed' },
      })

      expect(wrapper.text()).toContain('生成图片')
      expect(wrapper.text()).toContain('GPT Image')

      // Full-size images must be mounted and visible even while details are collapsed.
      const imagesWrap = wrapper.get('[data-testid="tool-image-gen-images"]')
      expect(imagesWrap.find('[data-testid="chat-image-list"]').exists()).toBe(true)
      expect(imagesWrap.find('img').attributes('src')).toBe(
        'https://signed.example.test/sunset.png'
      )
    }
  })

  it('renders pick-image-model action only when the result says another model fixes it, never from the text', async () => {
    const openImageModelPicker = vi.fn()
    const host: SessionToolsActionHost = { openImageModelPicker }

    const configErrTc: ToolCallState = {
      id: 'tc-gen-err',
      name: 'generate_image',
      status: 'error',
      args: JSON.stringify({ prompt: 'draw a logo' }),
      error: 'no image generation model is configured for this run',
      meta: { imageGen: { needs_model: true } },
    }

    wrapper = mount(ToolCallBubble, {
      props: { toolCall: configErrTc },
      global: {
        provide: { [SESSION_TOOLS_ACTION_KEY as symbol]: host },
      },
    })

    const btn = wrapper.get('[data-testid="pick-image-model-action"]')
    expect(btn.text()).toBe('选择画图模型')
    await btn.trigger('click')
    expect(openImageModelPicker).toHaveBeenCalledOnce()

    wrapper.unmount()
    const safetyErrTc: ToolCallState = {
      id: 'tc-gen-safety',
      name: 'generate_image',
      status: 'error',
      args: JSON.stringify({ prompt: 'blocked prompt' }),
      // Text that reads like a model-choice failure is not the signal.
      error: '内容未通过安全审核; ask the user to pick an image model',
    }
    wrapper = mount(ToolCallBubble, {
      props: { toolCall: safetyErrTc },
      global: {
        provide: { [SESSION_TOOLS_ACTION_KEY as symbol]: host },
      },
    })
    expect(wrapper.find('[data-testid="pick-image-model-action"]').exists()).toBe(false)
  })
})
