import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import type { AvatarItem } from '@/features/chat/types'
import AgentIcon from './AgentIcon.vue'
import AgentSymbol from './AgentSymbol.vue'
import ModelAvatar from './ModelAvatar.vue'

const agent = (id: string): AvatarItem => ({ type: 'agent', id, modelId: 'gpt-4o' })
const model = (id: string): AvatarItem => ({ type: 'model', id })
const states = (wrapper: ReturnType<typeof mount>) =>
  wrapper.findAllComponents(AgentIcon).map((icon) => icon.props('state'))

describe('ModelAvatar run state', () => {
  it.each(['working', 'done', 'failed'] as const)(
    'forwards %s to a single Agent avatar',
    (state) => {
      const wrapper = mount(ModelAvatar, { props: { avatars: [agent('a')], state } })
      expect(states(wrapper)).toEqual([state])
    }
  )

  it('keeps Agent cells in a group at rest whatever the run state', () => {
    const wrapper = mount(ModelAvatar, {
      props: { avatars: [agent('a'), model('m'), agent('b')], state: 'done' },
    })
    expect(states(wrapper)).toEqual(['rest', 'rest'])
  })

  it('keeps Agent avatars still when the conversation is idle', () => {
    const wrapper = mount(ModelAvatar, { props: { avatars: [agent('a'), agent('b')] } })
    expect(states(wrapper)).toEqual(['rest', 'rest'])
  })

  it('fits compact grid Agent cells into their 12px cell', () => {
    const wrapper = mount(ModelAvatar, {
      props: { avatars: [agent('a'), { type: 'agent', id: 'b' }, model('m')], size: 'md' },
    })
    expect(wrapper.findAllComponents(AgentIcon)).toHaveLength(0)
    // the recognized Agent model is its logo, the unrecognized model its initial
    expect(wrapper.findAll('img')).toHaveLength(1)
    expect(wrapper.findAll('.agent-initial').map((c) => c.text())).toEqual(['M'])
    expect(wrapper.findAllComponents(AgentSymbol).map((s) => s.props('size'))).toEqual([10])
    wrapper.findAll('.grid > div').forEach((cell) => expect(cell.classes()).toContain('w-[12px]'))
  })

  // The title avatar is 28px; the compact sidebar keeps its 24px avatar and 12px cells; the
  // message sender is the composer pill's 20px circle.
  it.each([
    ['md', 'w-6', 'w-[12px]', 'md'],
    ['title', 'w-7', 'w-[14px]', 'title'],
    ['message', 'w-5', 'w-[10px]', 'sm'],
  ] as const)('sizes the %s avatar in every form', (size, box, cell, agentSize) => {
    const grid = mount(ModelAvatar, { props: { avatars: [model('a'), model('b')], size } })
    expect(grid.find('div').classes()).toContain(box)
    grid.findAll('.grid > div').forEach((c) => expect(c.classes()).toContain(cell))
    expect(
      mount(ModelAvatar, { props: { avatars: [], size } })
        .find('div')
        .classes()
    ).toContain(box)
    // A bare model and an Agent are one circle: same component, same size.
    for (const single of [agent('a'), model('a')])
      expect(
        mount(ModelAvatar, { props: { avatars: [single], size } })
          .findComponent(AgentIcon)
          .props('size')
      ).toBe(agentSize)
  })

  it('marks only an Agent, and lets its model fill the circle', () => {
    const bare = mount(ModelAvatar, { props: { avatars: [model('gpt-4o')] } }).findComponent(
      AgentIcon
    )
    expect(bare.props()).toMatchObject({ modelId: 'gpt-4o', mark: false })
    const marked = mount(ModelAvatar, { props: { avatars: [agent('a')] } }).findComponent(AgentIcon)
    expect(marked.props()).toMatchObject({ modelId: 'gpt-4o', mark: true })
  })

  it('draws no border on any model image', () => {
    for (const avatars of [[model('a')], [model('a'), model('b')], [agent('a'), model('b')]]) {
      const wrapper = mount(ModelAvatar, { props: { avatars } })
      wrapper.findAll('img').forEach((img) => {
        let el: Element | null = img.element
        while (el && el !== wrapper.element.parentElement) {
          expect(el.className).not.toMatch(/(^|\s)border(\s|-)/)
          el = el.parentElement
        }
      })
    }
  })

  it('keeps the full Agent avatar with corner mark in the standard grid, at the cell size', () => {
    const wrapper = mount(ModelAvatar, { props: { avatars: [agent('a'), model('m')], size: 'sm' } })
    const icons = wrapper.findAllComponents(AgentIcon)
    expect(icons).toHaveLength(1)
    expect(icons[0]!.find('.agent-mark').exists()).toBe(true)
    // the Agent cell is no larger than the 18px model cell beside it
    expect(icons[0]!.props('size')).toBe('xs')
    wrapper.findAll('.grid > div').forEach((c) => expect(c.classes()).toContain('w-[18px]'))
  })

  it('shows no Agent symbol on a plain model or an empty avatar', () => {
    for (const avatars of [[model('m')], []]) {
      const wrapper = mount(ModelAvatar, { props: { avatars, state: 'working' } })
      expect(wrapper.find('.agent-mark').exists()).toBe(false)
      expect(wrapper.findComponent(AgentSymbol).exists()).toBe(false)
    }
  })

  it('gives an unrecognized model in a grid cell its initial, not a broken image', () => {
    const wrapper = mount(ModelAvatar, {
      props: { avatars: [model('gpt-4o'), model('mistral-large')], size: 'md' },
    })
    const cells = wrapper.findAll('.grid > div')
    expect(cells[0]!.find('img').exists()).toBe(true)
    expect(cells[1]!.find('img').exists()).toBe(false)
    expect(cells[1]!.get('.agent-initial').text()).toBe('M')
  })
})
