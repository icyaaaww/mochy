import { test as base, chromium, expect } from '@playwright/test'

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

export type { Page } from '@playwright/test'
