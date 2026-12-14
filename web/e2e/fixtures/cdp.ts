import { test as base, chromium, expect, type Page } from '@playwright/test'

// Run against an isolated Chrome started by Bash with --remote-debugging-port.
// Each test still receives a fresh context; never attach to the user's browser profile.
export const test = base.extend({
  page: async ({ page }, use) => {
    const errors: string[] = []
    page.on('pageerror', (error) => errors.push(error.message))
    await use(page)
    expect(errors, 'uncaught browser errors').toEqual([])
  },
  browser: [
    async ({}, use) => {
      const endpoint = process.env.E2E_CDP_URL
      const browser = endpoint ? await chromium.connectOverCDP(endpoint) : await chromium.launch()
      await use(browser)
      // The shell owns a CDP browser; only close browsers launched by this fixture.
      if (!endpoint) await browser.close()
    },
    { scope: 'worker' },
  ],
})
export { expect }

export type { Page }

// Chromium reports undelivered resize notifications to window without a Playwright
// pageerror. Read the events from the document these interactions stayed in.
export async function recordWindowErrors(page: Page) {
  type WindowWithErrors = typeof window & { __windowErrors: string[] }
  await page.addInitScript(() => {
    const errors: string[] = []
    ;(window as WindowWithErrors).__windowErrors = errors
    window.addEventListener('error', (event) => errors.push(event.message))
  })
  return () => page.evaluate(() => (window as WindowWithErrors).__windowErrors)
}
