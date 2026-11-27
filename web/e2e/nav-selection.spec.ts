import { test, expect, type Page } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'

// The phone bar's current tab sits on the neutral selected surface, its icon and label centred
// in the 48px tab with the label's line box cut to 12px. Geometry and computed colour need a real
// browser; the rail shares the same class, which the component's unit test pins.

// The colour var(--selected-surface) computes to on this page.
const selectedSurface = (page: Page) =>
  page.evaluate(() => {
    const probe = document.createElement('div')
    probe.style.background = 'var(--selected-surface)'
    document.body.append(probe)
    const colour = getComputedStyle(probe).backgroundColor
    probe.remove()
    return colour
  })

test('the phone bar centres the current tab’s icon and label on the neutral surface', async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 800 })
  await installAgentApi(page)
  await page.goto('/chat')
  const tab = page.locator('nav button[aria-current="page"]')
  await expect(tab).toBeVisible()

  const geometry = await tab.evaluate((button) => {
    const box = button.getBoundingClientRect()
    const icon = button.querySelector('svg')!.getBoundingClientRect()
    const label = button.querySelector('span')!.getBoundingClientRect()
    return {
      above: icon.top - box.top,
      below: box.bottom - label.bottom,
      label: label.height,
      background: getComputedStyle(button).backgroundColor,
    }
  })
  expect(geometry.label).toBe(12)
  expect(geometry.above).toBe(6)
  expect(geometry.below).toBe(6)
  expect(geometry.background).toBe(await selectedSurface(page))
})
