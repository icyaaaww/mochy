import { devices } from '@playwright/test'
import type { Locator } from '@playwright/test'
import { test, expect, type Page } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'

// An empty conversation on a phone: the keyboard slides the composer up to the greeting,
// and the greeting and the watermark hold still; the first message grows in clear of the
// greeting, which starts fading in the bubble's frame. A small phone is the tight case.
// The keyboard handling runs on touch devices only.
const { defaultBrowserType: _engine, ...phone } = devices['iPhone SE (3rd gen)']
test.use(phone)
const PHONE = phone.viewport
const KEYBOARD = 260
const TITLE = '有什么想完成的？'

// visualViewport as a keyboard drives it: the layout viewport keeps its height
// (interactive-widget=resizes-visual), the visual one loses the keyboard's.
const keyboardViewport = () => {
  const target = new EventTarget()
  let keyboard = 0
  Object.defineProperty(window, 'visualViewport', {
    configurable: true,
    value: {
      get width() {
        return innerWidth
      },
      get height() {
        return innerHeight - keyboard
      },
      offsetTop: 0,
      offsetLeft: 0,
      pageTop: 0,
      pageLeft: 0,
      scale: 1,
      addEventListener: target.addEventListener.bind(target),
      removeEventListener: target.removeEventListener.bind(target),
      dispatchEvent: target.dispatchEvent.bind(target),
    },
  })
  ;(window as unknown as { setKeyboard: (px: number) => void }).setKeyboard = (px) => {
    keyboard = px
    target.dispatchEvent(new Event('resize'))
  }
}

async function openDraft(page: Page) {
  await page.addInitScript(keyboardViewport)
  await installAgentApi(page)
  await page.goto('/chat')
  await page.getByRole('button', { name: '新建对话' }).first().click()
  await expect(page.getByText(TITLE)).toBeVisible()
  await expect(page.getByTestId('empty-watermark')).toBeAttached()
  // The draft slides in over the list; measure once it has landed.
  await expect(page.getByTestId('conversation-history-loading')).toHaveCount(0)
  await expect.poll(() => still(page)).toBe(true)
}

// Whether the title is where it was two frames ago.
const still = (page: Page) =>
  page.getByText(TITLE).evaluate(
    (heading) =>
      new Promise<boolean>((resolve) => {
        const before = heading.getBoundingClientRect()
        requestAnimationFrame(() =>
          requestAnimationFrame(() => {
            const after = heading.getBoundingClientRect()
            resolve(before.x === after.x && before.y === after.y)
          })
        )
      })
  )

async function boxOf(locator: Locator) {
  const box = await locator.boundingBox()
  if (!box) throw new Error('not laid out')
  return box
}

// Moves the keyboard and returns the title's top in every frame until the composer
// settles above it.
const moveKeyboard = (page: Page, px: number) =>
  page.getByText(TITLE).evaluate(async (heading, px) => {
    const dock = document.querySelector<HTMLElement>('[data-keyboard-dock]')
    if (!dock) throw new Error('no composer')
    const tops: number[] = []
    let settled = false
    const sample = () => {
      tops.push(heading.getBoundingClientRect().top)
      if (!settled) requestAnimationFrame(sample)
    }
    ;(window as unknown as { setKeyboard: (px: number) => void }).setKeyboard(px)
    requestAnimationFrame(sample)
    await Promise.all(dock.getAnimations().map((a) => a.finished))
    await new Promise((resolve) => requestAnimationFrame(resolve))
    settled = true
    return tops
  }, px)

// Sends what the composer holds and counts the greeting's and watermark's fades running in
// the frame the first bubble enters the page.
async function sendCountingFades(page: Page) {
  const fades = page.evaluate(
    () =>
      new Promise<number>((resolve) => {
        const observer = new MutationObserver(() => {
          if (!document.querySelector('[data-message-surface="user"]')) return
          observer.disconnect()
          resolve(
            document
              .getAnimations()
              .filter((a) => (a as CSSAnimation).animationName?.startsWith('chat-empty-leave'))
              .length
          )
        })
        observer.observe(document.body, { childList: true, subtree: true })
      })
  )
  await page.getByRole('button', { name: '发送消息', exact: true }).click()
  return fades
}

test('on a phone, the keyboard leaves the greeting and the watermark where they are', async ({
  page,
}) => {
  await openDraft(page)
  const title = await boxOf(page.getByText(TITLE))
  const mark = await boxOf(page.getByTestId('empty-watermark'))

  const opening = await moveKeyboard(page, KEYBOARD)
  expect(opening.length).toBeGreaterThan(2)
  expect(new Set(opening)).toEqual(new Set([title.y]))
  expect(await boxOf(page.getByTestId('empty-watermark'))).toEqual(mark)
  // The composer sits on the keyboard. The watermark now hangs past the shrunk pane; the
  // window around it gets no scroll range from that for iOS to reveal into.
  const dock = await boxOf(page.locator('[data-keyboard-dock]'))
  expect(dock.y + dock.height).toBeLessThanOrEqual(PHONE.height - KEYBOARD + 0.5)
  const scrollRange = await page.getByTestId('empty-watermark').evaluate((mark) => {
    let el = mark.parentElement
    while (el && !/hidden|auto|scroll/.test(getComputedStyle(el).overflowY)) el = el.parentElement
    return el ? el.scrollHeight - el.clientHeight : 0
  })
  expect(scrollRange).toBe(0)

  const closing = await moveKeyboard(page, 0)
  expect(new Set(closing)).toEqual(new Set([title.y]))
  expect(await boxOf(page.getByTestId('empty-watermark'))).toEqual(mark)
})

test('a first message sent over the keyboard grows in clear of the greeting, which fades from its frame', async ({
  page,
}) => {
  await openDraft(page)
  await page.getByRole('textbox', { name: '消息', exact: true }).fill('帮我整理一下这周的会议纪要')
  await moveKeyboard(page, KEYBOARD)
  const title = await boxOf(page.getByText(TITLE))

  // The moment the bubble is in the page, the greeting's and watermark's fade has begun.
  expect(await sendCountingFades(page)).toBe(2)

  const bubble = page.locator('[data-message-surface="user"]').last()
  await bubble.evaluate((el) =>
    Promise.all(
      (el.closest('.message-surface-group') ?? el)
        .getAnimations({ subtree: true })
        .filter((a) => a.effect?.getTiming().iterations !== Infinity)
        .map((a) => a.finished)
    )
  )
  const grown = await boxOf(bubble)
  expect(grown.y + grown.height).toBeLessThan(title.y)
  await expect(page.getByText(TITLE)).toHaveCount(0)
  await expect(page.getByTestId('empty-watermark')).toHaveCount(0)
})

test('under reduced motion, the first message takes the greeting away at once', async ({
  page,
}) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await openDraft(page)
  await page.getByRole('textbox', { name: '消息', exact: true }).fill('帮我整理一下这周的会议纪要')
  expect(await sendCountingFades(page)).toBe(0)
  await expect(page.getByText(TITLE)).toHaveCount(0)
  await expect(page.getByTestId('empty-watermark')).toHaveCount(0)
})
