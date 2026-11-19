import { test, expect } from './fixtures/cdp'

test.describe('Smoke Tests', () => {
  test('app loads successfully', async ({ page }) => {
    await page.goto('/')
    await expect(page).toHaveTitle('Mochy')
  })
})
