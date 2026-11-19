import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import SettingsPanel from './SettingsPanel.vue'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'

// The browser's notification permission, as the 浏览器通知 switch sees it.
const browser = {
  permission: 'default' as NotificationPermission,
  requestPermission: vi.fn<() => Promise<NotificationPermission>>(),
}

const mountFeatures = async () => {
  const pinia = createPinia()
  setActivePinia(pinia)
  const store = usePreferenceStore()
  const wrapper = mount(SettingsPanel, {
    props: { section: 'features' },
    global: { plugins: [pinia] },
  })
  await flushPromises()
  const toggle = () => wrapper.get('[role="switch"][aria-label="浏览器通知"]')
  const alert = () => wrapper.find('[role="alert"]')
  return { wrapper, store, toggle, alert }
}

beforeEach(() => {
  browser.permission = 'default'
  vi.stubGlobal('Notification', {
    get permission() {
      return browser.permission
    },
    requestPermission: browser.requestPermission,
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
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
