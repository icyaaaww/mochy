import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

const hostApi = vi.hoisted(() => ({
  getHostUi: vi.fn(),
  notifyOnHost: vi.fn(),
  requestHostNotifications: vi.fn(),
  openOnHost: vi.fn(),
  saveOnHost: vi.fn(),
}))
vi.mock('@/shared/api/hostUiApi', () => hostApi)

import SettingsPanel from './SettingsPanel.vue'
import { hostUi } from '@/shared/services/hostUi'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { settingsRouter } from '@/components/settings/agents/agentPages.testkit'

// The browser's notification permission, as the 系统通知 switch sees it.
const browser = {
  permission: 'default' as NotificationPermission,
  requestPermission: vi.fn<() => Promise<NotificationPermission>>(),
}

const mountFeatures = async () => {
  const pinia = createPinia()
  setActivePinia(pinia)
  const store = usePreferenceStore()
  const router = await settingsRouter('/chat/settings/features')
  const wrapper = mount(SettingsPanel, {
    props: { section: 'features' },
    global: {
      plugins: [pinia, router],
      // Render enter/leave synchronously; the motion itself is CSS only.
      stubs: { transition: true },
    },
  })
  await flushPromises()
  const toggle = () => wrapper.get('[role="switch"][aria-label="系统通知"]')
  const alert = () => wrapper.find('[role="alert"]')
  return { wrapper, store, toggle, alert }
}

beforeEach(() => {
  browser.permission = 'default'
  hostApi.getHostUi.mockReset()
  vi.stubGlobal('Notification', {
    get permission() {
      return browser.permission
    },
    requestPermission: browser.requestPermission,
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  hostUi.available = false
  hostUi.notifications = 'default'
  localStorage.clear()
})

it('is off until turned on', async () => {
  const { wrapper, toggle } = await mountFeatures()
  try {
    expect(toggle().attributes('aria-checked')).toBe('false')
    expect(wrapper.text()).toContain('任务完成、提问或请求授权时通知你')
  } finally {
    wrapper.unmount()
  }
})

it('asks the browser when turned on, and is on once allowed', async () => {
  browser.requestPermission.mockImplementation(async () => (browser.permission = 'granted'))
  const { wrapper, store, toggle, alert } = await mountFeatures()
  try {
    await toggle().trigger('click')
    await flushPromises()
    expect(browser.requestPermission).toHaveBeenCalledTimes(1)
    expect(store.systemNotifications).toBe(true)
    expect(toggle().attributes('aria-checked')).toBe('true')
    expect(alert().exists()).toBe(false)

    await toggle().trigger('click')
    await flushPromises()
    expect(store.systemNotifications).toBe(false)
    expect(toggle().attributes('aria-checked')).toBe('false')
  } finally {
    wrapper.unmount()
  }
})

// A permission request the test answers by hand.
const pendingRequest = () => {
  let answer: (p: NotificationPermission) => void = () => {}
  browser.requestPermission.mockImplementation(
    () =>
      new Promise((resolve) => {
        answer = (p) => {
          browser.permission = p
          resolve(p)
        }
      })
  )
  return (p: NotificationPermission) => answer(p)
}

it('stands on and busy while the system asks, shows the grant, then closes on its own', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  const answer = pendingRequest()
  const { wrapper, store, toggle } = await mountFeatures()
  const card = () => wrapper.find('[role="status"]')
  try {
    await toggle().trigger('click')
    await flushPromises()
    expect(toggle().attributes('aria-checked')).toBe('true')
    expect(toggle().attributes('aria-busy')).toBe('true')
    expect(card().text()).toContain('请在系统窗口里点「允许」')
    expect(store.systemNotifications).toBe(false)

    answer('granted')
    await flushPromises()
    expect(card().text()).toContain('通知已开启')
    expect(toggle().attributes('aria-checked')).toBe('true')
    expect(toggle().attributes('aria-busy')).toBe('false')
    expect(store.systemNotifications).toBe(true)

    await vi.advanceTimersByTimeAsync(1300)
    await flushPromises()
    expect(card().exists()).toBe(false)
    expect(toggle().attributes('aria-checked')).toBe('true')
  } finally {
    wrapper.unmount()
    vi.useRealTimers()
  }
})

it('springs back when the system refuses while asking', async () => {
  const answer = pendingRequest()
  const { wrapper, store, toggle, alert } = await mountFeatures()
  try {
    await toggle().trigger('click')
    await flushPromises()
    answer('denied')
    await flushPromises()
    expect(toggle().attributes('aria-checked')).toBe('false')
    expect(wrapper.find('[role="status"]').exists()).toBe(false)
    expect(store.systemNotifications).toBe(false)
    expect(alert().text()).toBe('浏览器未允许通知，请在浏览器的网站设置里允许')
  } finally {
    wrapper.unmount()
  }
})

it('closes the prompt without a refusal when the browser prompt is closed without a choice', async () => {
  const answer = pendingRequest()
  const { wrapper, store, toggle, alert } = await mountFeatures()
  try {
    await toggle().trigger('click')
    await flushPromises()
    answer('default')
    await flushPromises()
    expect(toggle().attributes('aria-checked')).toBe('false')
    expect(wrapper.find('[role="status"]').exists()).toBe(false)
    expect(store.systemNotifications).toBe(false)
    expect(alert().exists()).toBe(false)

    // The browser still asks, so the next press asks again.
    pendingRequest()
    await toggle().trigger('click')
    await flushPromises()
    expect(browser.requestPermission).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[role="status"]').text()).toContain('请在系统窗口里点「允许」')
  } finally {
    wrapper.unmount()
  }
})

// A host access request the test fails by hand.
const pendingHostRequest = () => {
  let fail: (error: Error) => void = () => {}
  hostApi.requestHostNotifications.mockImplementation(
    () => new Promise((_, reject) => (fail = reject))
  )
  return (error: Error) => fail(error)
}

it('springs back and says so when asking the host fails', async () => {
  hostUi.available = true
  hostUi.notifications = 'default'
  const fail = pendingHostRequest()
  const { wrapper, store, toggle, alert } = await mountFeatures()
  try {
    await toggle().trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="status"]').text()).toContain('请在系统窗口里点「允许」')

    fail(new Error('Request failed with status code 500'))
    await flushPromises()
    expect(toggle().attributes('aria-checked')).toBe('false')
    expect(toggle().attributes('aria-busy')).toBe('false')
    expect(wrapper.find('[role="status"]').exists()).toBe(false)
    expect(store.systemNotifications).toBe(false)
    expect(alert().text()).toBe('请求通知权限失败，请重试')
  } finally {
    wrapper.unmount()
  }
})

it('says nothing when asking the host fails after the wait was given up', async () => {
  hostUi.available = true
  hostUi.notifications = 'default'
  const fail = pendingHostRequest()
  const { wrapper, store, toggle, alert } = await mountFeatures()
  try {
    await toggle().trigger('click')
    await flushPromises()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()

    fail(new Error('Network Error'))
    await flushPromises()
    expect(toggle().attributes('aria-checked')).toBe('false')
    expect(wrapper.find('[role="status"]').exists()).toBe(false)
    expect(store.systemNotifications).toBe(false)
    expect(alert().exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

for (const [how, giveUp] of [
  ['a press outside it', () => document.body.dispatchEvent(new Event('pointerdown'))],
  ['Escape', () => document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))],
  ['a second press of the switch', null],
] as const) {
  it(`springs back on ${how} while asking, and stays off when the system answers later`, async () => {
    const answer = pendingRequest()
    const { wrapper, store, toggle } = await mountFeatures()
    try {
      // Chosen on before, while the system's access has since been reset.
      store.setSystemNotifications(true)
      await flushPromises()
      expect(toggle().attributes('aria-checked')).toBe('false')
      await toggle().trigger('click')
      await flushPromises()
      if (giveUp) giveUp()
      else await toggle().trigger('click')
      await flushPromises()
      expect(toggle().attributes('aria-checked')).toBe('false')
      expect(wrapper.find('[role="status"]').exists()).toBe(false)

      answer('granted')
      window.dispatchEvent(new Event('focus'))
      await flushPromises()
      expect(store.systemNotifications).toBe(false)
      expect(toggle().attributes('aria-checked')).toBe('false')
      expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })
}

it('asks without a prompt once the browser has answered before', async () => {
  browser.permission = 'granted'
  const { wrapper, toggle } = await mountFeatures()
  try {
    await toggle().trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="status"]').exists()).toBe(false)
    expect(toggle().attributes('aria-checked')).toBe('true')
  } finally {
    wrapper.unmount()
  }
})

it('stays off and says why when the browser refuses', async () => {
  browser.requestPermission.mockImplementation(async () => (browser.permission = 'denied'))
  const { wrapper, store, toggle, alert } = await mountFeatures()
  try {
    await toggle().trigger('click')
    await flushPromises()
    expect(store.systemNotifications).toBe(false)
    expect(toggle().attributes('aria-checked')).toBe('false')
    expect(alert().text()).toBe('浏览器未允许通知，请在浏览器的网站设置里允许')
  } finally {
    wrapper.unmount()
  }
})

it('does not ask again once the browser has refused', async () => {
  browser.permission = 'denied'
  const { wrapper, toggle, alert } = await mountFeatures()
  try {
    await toggle().trigger('click')
    await flushPromises()
    expect(browser.requestPermission).not.toHaveBeenCalled()
    expect(alert().text()).toBe('浏览器未允许通知，请在浏览器的网站设置里允许')
  } finally {
    wrapper.unmount()
  }
})

it('says when the browser has no notifications', async () => {
  vi.stubGlobal('Notification', undefined)
  const { wrapper, store, toggle, alert } = await mountFeatures()
  try {
    await toggle().trigger('click')
    await flushPromises()
    expect(store.systemNotifications).toBe(false)
    expect(alert().text()).toBe('这个浏览器不支持通知；iPhone 上需先添加到主屏幕')
  } finally {
    wrapper.unmount()
  }
})

it('reads off once the permission is withdrawn in the browser, on return to the page', async () => {
  browser.permission = 'granted'
  const { wrapper, store, toggle } = await mountFeatures()
  try {
    store.setSystemNotifications(true)
    await flushPromises()
    expect(toggle().attributes('aria-checked')).toBe('true')
    browser.permission = 'denied'
    window.dispatchEvent(new Event('focus'))
    await flushPromises()
    expect(toggle().attributes('aria-checked')).toBe('false')
  } finally {
    wrapper.unmount()
  }
})

it('tracks reactive hostUi updates and reloads desktop notification access on window focus', async () => {
  hostApi.getHostUi.mockResolvedValue({ available: true, notifications: 'granted' })
  const { wrapper, store, toggle } = await mountFeatures()
  try {
    store.setSystemNotifications(true)
    await flushPromises()
    expect(toggle().attributes('aria-checked')).toBe('false')

    // Async loadHostUi() finishes after SettingsPanel mounted.
    hostUi.available = true
    hostUi.notifications = 'denied'
    await flushPromises()
    expect(toggle().attributes('aria-checked')).toBe('false')

    // User grants permission in OS settings and returns to the desktop window.
    window.dispatchEvent(new Event('focus'))
    await flushPromises()
    expect(hostApi.getHostUi).toHaveBeenCalledTimes(1)
    expect(toggle().attributes('aria-checked')).toBe('true')
  } finally {
    wrapper.unmount()
  }
})

it('invalidates a pending permission request on unmount so a late grant cannot override a reopened panel', async () => {
  const pinia = createPinia()
  setActivePinia(pinia)
  const store = usePreferenceStore()
  const mountOnSharedPinia = async () => {
    const router = await settingsRouter('/chat/settings/features')
    const wrapper = mount(SettingsPanel, {
      props: { section: 'features' },
      global: {
        plugins: [pinia, router],
        stubs: { transition: true },
      },
    })
    await flushPromises()
    return {
      wrapper,
      toggle: () => wrapper.get('[role="switch"][aria-label="系统通知"]'),
    }
  }

  const answerFirst = pendingRequest()
  const first = await mountOnSharedPinia()
  await first.toggle().trigger('click')
  await flushPromises()
  expect(first.wrapper.find('[role="status"]').exists()).toBe(true)
  // Unmount directly (e.g. Browser Back) without firing a pointerdown or Escape dismissal.
  first.wrapper.unmount()

  pendingRequest()
  const second = await mountOnSharedPinia()
  try {
    await second.toggle().trigger('click')
    await flushPromises()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(store.systemNotifications).toBe(false)
    expect(second.toggle().attributes('aria-checked')).toBe('false')

    // The unmounted panel's permission request now resolves granted; it must be ignored.
    answerFirst('granted')
    await flushPromises()
    expect(store.systemNotifications).toBe(false)
    expect(second.toggle().attributes('aria-checked')).toBe('false')
  } finally {
    second.wrapper.unmount()
  }
})

it('clears the grant banner timer when unmounted before it expires', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  const clearSpy = vi.spyOn(globalThis, 'clearTimeout')
  const answer = pendingRequest()
  const { wrapper, toggle } = await mountFeatures()
  try {
    await toggle().trigger('click')
    await flushPromises()
    answer('granted')
    await flushPromises()
    expect(wrapper.find('[role="status"]').text()).toContain('通知已开启')

    clearSpy.mockClear()
    wrapper.unmount()
    expect(clearSpy).toHaveBeenCalled()
  } finally {
    vi.useRealTimers()
  }
})
