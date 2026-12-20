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

  it('puts the current destination on the neutral selected surface, on the phone bar and the desktop rail alike', async () => {
    const mobile = mount(SidebarNavBar, {
      props: { orientation: 'horizontal', activeView: 'cloud-space' },
    })
    expect(mobile.get('nav').classes()).toContain('workspace-popover')
    expect(mobile.find('.mobile-tab-indicator').exists()).toBe(false)
    // Only the current tab sits on the neutral selected fill; no tab takes an accent tint.
    for (const tab of mobile.findAll('button')) {
      const current = tab.attributes('aria-current') === 'page'
      expect(tab.classes().includes('bg-(--selected-surface)')).toBe(current)
      expect(tab.classes()).not.toContain('bg-accent-fill-1')
    }
    expect(mobile.findAll('button[aria-current="page"]')).toHaveLength(1)
    const desktop = mount(SidebarNavBar, { props: { activeView: 'cloud-space' } })
    const slide = () => desktop.get('[data-testid="nav-slide"]')
    expect(slide().classes()).not.toContain('is-away')
    expect(slide().classes()).toContain('bg-(--selected-surface)')
    expect(slide().classes()).not.toContain('bg-accent-fill-1')
    // Settings takes the selection: the section highlight fades out instead of vanishing.
    await desktop.setProps({ settingsActive: true })
    expect(slide().classes()).toContain('is-away')
    expect((slide().element as HTMLElement).style.display).not.toBe('none')
    expect(desktop.get('button[title="设置"]').classes()).toContain('bg-(--selected-surface)')
    mobile.unmount()
    desktop.unmount()
  })

  it('hides cloud space and containers when disabled and computes desktop indicator from visible items', async () => {
    const desktop = mount(SidebarNavBar, {
      props: {
        activeView: 'containers',
        showCloudSpace: false,
        showContainers: true,
      },
    })
    expect(desktop.findAll('button').map((b) => b.attributes('title'))).toEqual([
      '消息',
      '环境',
      '设置',
    ])
    // Containers is now index 1 (44px), not index 2 (88px).
    expect((desktop.get('[data-testid="nav-slide"]').element as HTMLElement).style.transform).toBe(
      'translateY(44px)'
    )

    // When both optional views are hidden (desktop without sandbox), only 消息 and 设置 remain.
    await desktop.setProps({ showCloudSpace: false, showContainers: false })
    expect(desktop.findAll('button').map((b) => b.attributes('title'))).toEqual(['消息', '设置'])
    // Hidden activeView clamps indicator safely to index 0 instead of negative offset.
    expect((desktop.get('[data-testid="nav-slide"]').element as HTMLElement).style.transform).toBe(
      'translateY(0px)'
    )
    desktop.unmount()
  })

  it('builds mobile tabs from visible items only', async () => {
    const mobile = mount(SidebarNavBar, {
      props: {
        orientation: 'horizontal',
        activeView: 'conversations',
        showCloudSpace: true,
        showContainers: false,
      },
    })
    expect(mobile.findAll('button').map((b) => b.text())).toEqual(['消息', '文件空间', '设置'])

    await mobile.setProps({ showCloudSpace: false, showContainers: false })
    expect(mobile.findAll('button').map((b) => b.text())).toEqual(['消息', '设置'])
    mobile.unmount()
  })
})
