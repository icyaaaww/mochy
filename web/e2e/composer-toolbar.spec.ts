import type { Page } from '@playwright/test'
import { test, expect } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'

// The composer toolbar is one row at every width: only the model pill truncates, and the
// keyboard hints go first when the chat window narrows. It holds the model pill, the
// thinking button and the image button; capabilities and the computer live in the session panel.

async function open(page: Page) {
  await installAgentApi(page)
  await page.route('**/api/models', (r) =>
    r.fulfill({
      json: [
        {
          id: 'model-a',
          key: 'model-a',
          name: 'DeepSeek V4.1 Flash',
          description: '',
          position: 0,
          version: 1,
          priority: { enabled: false },
          thinking_levels: ['off', 'low', 'medium', 'high', 'xhigh', 'max'],
        },
      ],
    })
  )
  await page.goto('/chat/c/tree-a')
  await expect(page.getByTestId('responder')).toBeEnabled()
}

// Overlapping control pairs, the spread of their vertical centres, and how far the model
// pill's chevron sits inside the pill (negative = pushed out).
const geometry = (page: Page) =>
  page.evaluate(() => {
    const rects = [
      '[data-testid=responder]',
      '[data-testid=thinking]',
      '[aria-label=上传图片]',
      '[aria-label=发送消息]',
    ].map((s) => document.querySelector(s)!.getBoundingClientRect())
    let overlaps = 0
    rects.forEach((a, i) =>
      rects.slice(i + 1).forEach((b) => {
        const x = Math.min(a.right, b.right) - Math.max(a.left, b.left)
        const y = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top)
        if (x > 0.5 && y > 0.5) overlaps++
      })
    )
    const centres = rects.map((r) => r.top + r.height / 2)
    const thumb = document.querySelector('[data-testid=responder]')!
    const pill = thumb.parentElement!.getBoundingClientRect()
    const chevron = thumb.querySelector('.chevron')!.getBoundingClientRect()
    const rowSpread = Math.max(...centres) - Math.min(...centres)
    const chevronInset = pill.right - chevron.right
    // The raw numbers ride along so a failing poll shows them in its diff.
    return {
      clear: overlaps === 0,
      oneRow: rowSpread <= 2,
      chevronInside: chevronInset >= 5,
      overlaps,
      rowSpread: Math.round(rowSpread),
      chevronInset: Math.round(chevronInset),
    }
  })

test('one row without overlap at every width', async ({ page }) => {
  await open(page)
  // Both sides of each tier edge (chat window 360 / 608 / 738), where a tier is tightest.
  // A phone's chat window is the viewport; on desktop 608 and 738 fall at 796 and 1114.
  const edges = [359, 360, 607, 608, 737, 738, 795, 796, 1113, 1114]
  for (const width of [320, 375, 390, 440, 768, 1024, 1280, 1440, ...edges]) {
    await page.setViewportSize({ width, height: 800 })
    // Polls through the pill width transition.
    await expect
      .poll(() => geometry(page), { message: `${width}px` })
      .toMatchObject({ clear: true, oneRow: true, chevronInside: true })
  }
})

test('the hints step out as the chat window narrows; the model pill keeps its chevron', async ({
  page,
}) => {
  await open(page)
  const hints = page.locator('.chat-input-shortcut')
  const chevron = page.getByTestId('responder').locator('.chevron')

  // Wide desktop: the full row.
  await page.setViewportSize({ width: 1440, height: 800 })
  await expect(hints).toBeVisible()

  // Small desktop window: the hints go first.
  await page.setViewportSize({ width: 1024, height: 800 })
  await expect(hints).toBeHidden()

  // Phone down to the narrowest: the controls stay, the model pill keeps its chevron.
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 800 })
    await expect(page.getByTestId('thinking')).toBeVisible()
    await expect(page.getByRole('button', { name: '上传图片', exact: true })).toBeVisible()
    await expect(chevron).toBeVisible()
  }
  await expect(page.getByTestId('capabilities')).toHaveCount(0)
  await expect(page.getByTestId('machine-mount')).toHaveCount(0)
})
