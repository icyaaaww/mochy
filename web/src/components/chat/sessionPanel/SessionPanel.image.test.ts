import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

vi.mock('@/features/machines/api/machineApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/machines/api/machineApi')>()),
  fetchMachines: vi.fn().mockResolvedValue([]),
  fetchSessionMachine: vi.fn().mockResolvedValue({ machine_id: '' }),
  putSessionMachine: vi.fn(),
  fetchDefaultMachine: vi.fn().mockResolvedValue({ machine_id: '' }),
  putDefaultMachine: vi.fn(),
}))

import SessionPanel from './SessionPanel.vue'
import { summarizeUsage } from '@/features/chat/usage'
import type { DraftConfig } from '@/features/agent/sessionTypes'
import { draft as makeDraft } from './testSupport'

let wrapper: VueWrapper | undefined

beforeEach(() => {
  setActivePinia(createPinia())
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

const openToolsSection = async (w: VueWrapper) => {
  const tile = w.findAll('button[aria-expanded]').find((b) => b.text().includes('能力'))
  expect(tile).toBeDefined()
  await tile!.trigger('click')
  await flushPromises()
}

describe('SessionPanel image tool model selector', () => {
  it('shows compact image model picker when image tool group is enabled and emits select-image-model', async () => {
    let model: DraftConfig = makeDraft({ tools: ['web', 'image'] })
    wrapper = mount(SessionPanel, {
      attachTo: document.body,
      props: {
        layout: 'drawer',
        open: true,
        conversationId: 'thread-img',
        mode: 'agent',
        tools: [
          { id: 'web', name: '联网搜索', description: '' },
          { id: 'image', name: '生成与查看图片', description: '' },
        ],
        skills: [],
        usage: summarizeUsage([], 128_000),
        canShare: false,
        manageLabel: '管理 Agent',
        running: [],
        ended: [],
        monitors: { active: [], ended: [] },
        imageModels: [
          { id: 'gpt-image', name: 'GPT Image' },
          { id: 'nano-banana', name: 'Nano Banana' },
        ],
        selectedImageModel: 'gpt-image',
        draft: model,
        onUpdateTools: (nextTools: string[]) => {
          model = { ...model, tools: nextTools }
          void wrapper?.setProps({ draft: model })
        },
        onUpdateSkills: (nextSkills: string[]) => {
          model = { ...model, skills: nextSkills }
          void wrapper?.setProps({ draft: model })
        },
      },
    })
    await flushPromises()

    await openToolsSection(wrapper)

    const trigger = wrapper.get('[data-testid="session-image-model-trigger"]')
    expect(trigger.text()).toContain('画图模型 · GPT Image')

    await trigger.trigger('click')
    await flushPromises()

    const nanoOption = wrapper.get('[data-image-model="nano-banana"]')
    await nanoOption.trigger('click')
    expect(wrapper.emitted('select-image-model')).toEqual([['nano-banana']])

    // Reopen picker and explicitly clear image model selection.
    await trigger.trigger('click')
    await flushPromises()
    const clearOption = wrapper.get('[data-image-model=""]')
    await clearOption.trigger('click')
    expect(wrapper.emitted('select-image-model')?.[1]).toEqual([''])
  })

  it('hides the image model picker while the image tool group is turned off', async () => {
    const model: DraftConfig = makeDraft({ tools: ['web'] })
    wrapper = mount(SessionPanel, {
      attachTo: document.body,
      props: {
        layout: 'drawer',
        open: true,
        conversationId: 'thread-no-img',
        mode: 'agent',
        tools: [
          { id: 'web', name: '联网搜索', description: '' },
          { id: 'image', name: '生成与查看图片', description: '' },
        ],
        skills: [],
        usage: summarizeUsage([], 128_000),
        canShare: false,
        manageLabel: '管理 Agent',
        running: [],
        ended: [],
        monitors: { active: [], ended: [] },
        imageModels: [{ id: 'gpt-image', name: 'GPT Image' }],
        selectedImageModel: 'gpt-image',
        draft: model,
      },
    })
    await flushPromises()

    await openToolsSection(wrapper)

    expect(wrapper.find('[data-testid="session-image-model"]').exists()).toBe(false)
  })
})
