import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const hostApi = vi.hoisted(() => ({ openOnHost: vi.fn(), getHostUi: vi.fn() }))
vi.mock('@/shared/api/hostUiApi', () => hostApi)

import { installExternalLinks, prepareExternalWindow } from './externalLinks'
import { hostUi } from './hostUi'

let newTab = true
let uninstall = () => {}
const open = vi.fn()

beforeEach(() => {
  newTab = true
  hostUi.available = false
  hostApi.openOnHost.mockReset().mockResolvedValue(undefined)
  open.mockReset()
  vi.stubGlobal('open', open)
  uninstall = installExternalLinks(document, () => newTab)
})

afterEach(() => {
  uninstall()
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

// click follows a link with attrs; it reports whether the page's own
// navigation was stopped.
const click = (href: string, attrs: Record<string, string> = {}, init: MouseEventInit = {}) => {
  const a = document.createElement('a')
  a.href = href
  for (const [k, v] of Object.entries(attrs)) a.setAttribute(k, v)
  const span = document.createElement('span')
  a.appendChild(span)
  document.body.appendChild(a)
  const event = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0, ...init })
  span.dispatchEvent(event)
  return event.defaultPrevented
}

describe('in a browser', () => {
  it('opens a link to another site in a new tab instead of replacing the page', () => {
    expect(click('https://example.com/docs')).toBe(true)
    expect(open).toHaveBeenCalledWith('https://example.com/docs', '_blank', 'noopener,noreferrer')
  })

  it('leaves it in place when the person turned new tabs off', () => {
    newTab = false
    expect(click('https://example.com/docs')).toBe(false)
    expect(open).not.toHaveBeenCalled()
  })

  it('leaves alone what the browser already opens elsewhere', () => {
    expect(click('https://example.com', { target: '_blank' })).toBe(false)
    expect(click('https://example.com', {}, { metaKey: true })).toBe(false)
    expect(click('https://example.com', {}, { ctrlKey: true })).toBe(false)
    expect(click('https://example.com', {}, { button: 1 })).toBe(false)
    expect(open).not.toHaveBeenCalled()
  })

  it('leaves alone links of this page, downloads and other schemes', () => {
    expect(click(`${window.location.origin}/chat/c/1`)).toBe(false)
    expect(click('/settings')).toBe(false)
    expect(click('/settings', { target: '_blank' })).toBe(false)
    expect(click('https://cdn.example.com/f.zip', { download: '' })).toBe(false)
    expect(click('mailto:a@example.com')).toBe(false)
    expect(open).not.toHaveBeenCalled()
  })

  it('leaves alone a click another handler already took', () => {
    const a = document.createElement('a')
    a.href = 'https://example.com'
    a.addEventListener('click', (e) => e.preventDefault())
    document.body.appendChild(a)
    a.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
    expect(open).not.toHaveBeenCalled()
  })
})

describe("on the screen of the server's own host", () => {
  beforeEach(() => {
    hostUi.available = true
  })

  it("opens every link to another site in the host's browser, new tabs off or not", async () => {
    newTab = false
    expect(click('https://example.com/a')).toBe(true)
    expect(click('https://example.com/b', { target: '_blank' })).toBe(true)
    expect(click('https://example.com/c', {}, { metaKey: true })).toBe(true)
    expect(hostApi.openOnHost.mock.calls.map((c) => c[0])).toEqual([
      'https://example.com/a',
      'https://example.com/b',
      'https://example.com/c',
    ])
    expect(open).not.toHaveBeenCalled()
  })

  it('opens a link of this page that asks for a new window, which the window cannot make', () => {
    expect(click('/blob/report.pdf?sig=1', { target: '_blank' })).toBe(true)
    expect(hostApi.openOnHost).toHaveBeenCalledWith(
      `${window.location.origin}/blob/report.pdf?sig=1`
    )
    expect(open).not.toHaveBeenCalled()
  })

  it('still leaves links of this page and downloads alone', () => {
    expect(click('/chat/c/1')).toBe(false)
    expect(click('https://cdn.example.com/f.zip', { download: 'f.zip' })).toBe(false)
    expect(hostApi.openOnHost).not.toHaveBeenCalled()
  })

  it('keeps the page when the host fails to open the link', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    hostApi.openOnHost.mockRejectedValue(new Error('down'))
    expect(click('https://example.com')).toBe(true)
    await vi.waitFor(() => expect(warn).toHaveBeenCalled())
    warn.mockRestore()
  })
})

describe('prepareExternalWindow', () => {
  it('reserves a blank tab synchronously in a browser, clears opener, navigates or closes on error', async () => {
    const popup = {
      opener: window,
      closed: false,
      location: { href: '' },
      close: vi.fn(),
    }
    open.mockReturnValueOnce(popup)

    const handle = prepareExternalWindow()
    expect(open).toHaveBeenCalledWith('', '_blank')
    expect(popup.opener).toBeNull()

    await handle.navigate('https://pv1.preview.example/_mochy_preview_auth?ticket=t1')
    expect(popup.location.href).toBe('https://pv1.preview.example/_mochy_preview_auth?ticket=t1')

    handle.close()
    expect(popup.close).toHaveBeenCalledTimes(1)
  })

  it('delegates directly to hostUi on Desktop without opening a blank browser window', async () => {
    hostUi.available = true
    const handle = prepareExternalWindow()
    expect(open).not.toHaveBeenCalled()

    await handle.navigate('http://pv1.localhost:8080/_mochy_preview_auth?ticket=t2')
    expect(hostApi.openOnHost).toHaveBeenCalledWith(
      'http://pv1.localhost:8080/_mochy_preview_auth?ticket=t2'
    )
  })
})
