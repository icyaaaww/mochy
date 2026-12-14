import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import { useMachineStore } from '@/features/machines/stores/machineStore'
import ToolCallBubble from './ToolCallBubble.vue'
import ToolCallEnvironmentView from './ToolCallEnvironmentView.vue'
import type { FriendlyEnvironmentInfo } from './environmentTools/environmentToolView'
import type { ToolCallState } from '@/features/chat/types'

function view(info: Partial<FriendlyEnvironmentInfo> = {}): FriendlyEnvironmentInfo {
  return {
    id: 'm-1',
    isMachine: true,
    name: 'MacBook Pro',
    platform: 'darwin/arm64',
    workDir: '/Users/me',
    state: '',
    ...info,
  }
}

const mountView = (info: FriendlyEnvironmentInfo) =>
  mount(ToolCallEnvironmentView, { props: { info } })

describe('ToolCallEnvironmentView', () => {
  it('shows a machine with its platform and working directory', () => {
    const wrapper = mountView(view())
    expect(wrapper.find('[data-icon="laptop"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('我的电脑')
    expect(wrapper.text()).toContain('darwin/arm64')
    expect(wrapper.text()).toContain('/Users/me')
  })

  it('shows a container with its image', () => {
    const wrapper = mountView(
      view({ isMachine: false, name: '', platform: 'alpine:3.20', workDir: '/w' })
    )
    expect(wrapper.find('[data-icon="server"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('容器')
    expect(wrapper.text()).toContain('alpine:3.20')
    expect(wrapper.text()).toContain('/w')
  })

  it('omits missing platform and working directory', () => {
    const wrapper = mountView(view({ platform: '', workDir: '' }))
    expect(wrapper.text()).toBe('我的电脑')
    expect(wrapper.find('[data-icon="folder"]').exists()).toBe(false)
  })
})

describe('ToolCallBubble use_environment', () => {
  const mountBubble = (toolCall: ToolCallState, expandDetails = false) =>
    mount(ToolCallBubble, {
      props: { toolCall, expandDetails },
      global: { plugins: [createPinia()] },
    })
  const header = (wrapper: ReturnType<typeof mountBubble>) => wrapper.get('.tool-header')

  it('names the target machine id on one line while the switch runs', () => {
    const wrapper = mountBubble({
      id: 'e1',
      name: 'use_environment',
      args: { environment_id: 'm-1' },
      status: 'running',
    })
    expect(header(wrapper).text()).toContain('切换环境')
    expect(header(wrapper).text()).toContain('m-1')
    expect(header(wrapper).find('[data-icon="laptop"]').exists()).toBe(true)
    expect(wrapper.find('.tool-friendly--single-line').exists()).toBe(true)
    expect(wrapper.find('.tool-disclosure').exists()).toBe(false)
  })

  it('names a paired machine from the machine list before the result', () => {
    const pinia = createPinia()
    setActivePinia(pinia)
    useMachineStore().machines = [
      {
        id: 'm-1',
        name: 'MacBook Pro',
        os: 'darwin',
        arch: 'arm64',
        hostname: 'mbp.local',
        fingerprint: '',
        client_version: '',
        online: true,
        created_at: '',
        last_seen_at: null,
      },
    ]
    const wrapper = mount(ToolCallBubble, {
      props: {
        toolCall: {
          id: 'e1',
          name: 'use_environment',
          args: { environment_id: 'm-1' },
          status: 'running',
        },
      },
      global: { plugins: [pinia] },
    })
    expect(header(wrapper).text()).toContain('MacBook Pro')
    expect(header(wrapper).text()).not.toContain('m-1')
  })

  it('names the machine once switched and lists it in the details', () => {
    const wrapper = mountBubble(
      {
        id: 'e1',
        name: 'use_environment',
        args: { environment_id: 'm-1' },
        status: 'done',
        result: JSON.stringify({
          environment_id: 'm-1',
          info: {
            ID: 'm-1',
            Kind: 'user_machine',
            WorkDir: '/Users/me',
            Meta: { name: 'MacBook Pro', os: 'darwin', arch: 'arm64' },
          },
        }),
      },
      true
    )
    expect(header(wrapper).text()).toContain('MacBook Pro')
    expect(header(wrapper).text()).not.toContain('m-1')
    expect(wrapper.get('.tool-details').text()).toContain('darwin/arm64')
    expect(wrapper.get('.tool-details').text()).toContain('/Users/me')
  })

  it('offers the details behind a disclosure when not auto-expanded', () => {
    const wrapper = mountBubble({
      id: 'e1',
      name: 'use_environment',
      args: {},
      status: 'done',
      result: JSON.stringify({
        environment_id: 'c-7f3a',
        info: { ID: 'c-7f3a', Kind: 'container', WorkDir: '/workspace', Meta: {} },
      }),
    })
    expect(header(wrapper).text()).toContain('c-7f3a')
    expect(header(wrapper).find('[data-icon="server"]').exists()).toBe(true)
    expect(wrapper.find('.tool-disclosure').exists()).toBe(true)
  })

  it('keeps its header and shows the error of a failed switch on its own', () => {
    const wrapper = mountBubble(
      {
        id: 'e1',
        name: 'use_environment',
        args: { environment_id: 'm-1' },
        status: 'done',
        result: JSON.stringify({ error: 'the user declined' }),
      },
      false
    )
    expect(header(wrapper).attributes('data-status')).toBe('error')
    expect(header(wrapper).text()).toContain('切换环境')
    expect(header(wrapper).text()).toContain('m-1')
    expect(wrapper.find('[data-tool-details]').exists()).toBe(false)
    const alert = wrapper.get('[role="alert"]')
    expect(alert.text()).toBe('the user declined')
    expect(wrapper.get('[aria-expanded]').attributes('aria-controls')).toBe(alert.attributes('id'))
  })
})
