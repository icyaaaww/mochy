import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import SaveAgentDialog from './SaveAgentDialog.vue'
import AgentIcon from '../AgentIcon.vue'

describe('save dialog completion', () => {
  beforeEach(() => {
    HTMLDialogElement.prototype.close = vi.fn()
    HTMLDialogElement.prototype.showModal = vi.fn()
  })
  it('allows programmatic completion while stale saving props still block user dismissal', async () => {
    const w = mount(SaveAgentDialog, {
      props: {
        config: { model: 'model-a', thinking: 'high', instruction: '', tools: [], skills: [] },
        currentName: 'Agent',
        isSaved: false,
        modified: false,
        models: [],
        tools: [],
        saving: true,
        error: '',
      },
    })
    await w.get('[aria-label="关闭保存"]').trigger('click')
    expect(HTMLDialogElement.prototype.close).not.toHaveBeenCalled()
    w.vm.close()
    expect(HTMLDialogElement.prototype.close).toHaveBeenCalledTimes(1)
    w.unmount()
  })

  // The summary's model is the same circle as every other model avatar, not a hand-drawn image.
  it('draws the summary model as the shared model avatar, unmarked', () => {
    const w = mount(SaveAgentDialog, {
      props: {
        config: { model: 'model-a', thinking: 'high', instruction: '', tools: [], skills: [] },
        currentName: 'Agent',
        isSaved: false,
        modified: false,
        models: [],
        tools: [],
        saving: false,
        error: '',
      },
    })
    const avatar = w.get('.config-summary').getComponent(AgentIcon)
    expect(avatar.props()).toMatchObject({ modelId: 'model-a', size: 'sm', mark: false })
    w.unmount()
  })
})
