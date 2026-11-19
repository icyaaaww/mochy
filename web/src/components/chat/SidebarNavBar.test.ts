import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import SidebarNavBar from './SidebarNavBar.vue'

const views = ['conversations', 'cloud-space', 'containers'] as const

describe('SidebarNavBar selection', () => {
  it.each(['vertical', 'horizontal'] as const)(
    'uses filled artwork only for the current destination (%s)',
    async (orientation) => {
      const wrapper = mount(SidebarNavBar, {
        props: { orientation, activeView: 'conversations' },
      })
      for (let index = 0; index < 4; index++) {
        await wrapper.setProps({
          activeView: views[index] ?? 'conversations',
          settingsActive: index === 3,
        })
        const buttons = wrapper.findAll('button')
        buttons.forEach((button, buttonIndex) => {
          expect(button.find('svg path[fill="currentColor"]').exists()).toBe(buttonIndex === index)
          expect(button.attributes('aria-current')).toBe(buttonIndex === index ? 'page' : undefined)
        })
      }
      wrapper.unmount()
    }
  )

  it('keeps the mobile glass base and the desktop selection backgrounds', async () => {
    const mobile = mount(SidebarNavBar, {
      props: { orientation: 'horizontal', activeView: 'cloud-space' },
    })
    expect(mobile.get('nav').classes()).toContain('workspace-popover')
    expect(mobile.find('.bg-tint-nav').exists()).toBe(false)
    expect(mobile.find('.mobile-tab-indicator').exists()).toBe(false)
    const desktop = mount(SidebarNavBar, { props: { activeView: 'cloud-space' } })
    expect(desktop.get('.nav-slide').classes()).not.toContain('is-away')
    expect(desktop.get('.nav-slide').classes()).toContain('bg-tint-nav')
    // Settings takes the tint: the section highlight fades out instead of vanishing.
    await desktop.setProps({ settingsActive: true })
    expect(desktop.get('.nav-slide').classes()).toContain('is-away')
    expect((desktop.get('.nav-slide').element as HTMLElement).style.display).not.toBe('none')
    expect(desktop.get('button[title="设置"]').classes()).toContain('bg-tint-nav')
    mobile.unmount()
    desktop.unmount()
  })
})
