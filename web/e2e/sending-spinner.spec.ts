import { test, expect, type Page } from './fixtures/cdp'
import { gate, installAgentApi } from './fixtures/agent-api'

// The user bubble's 送达中 spinner must not take width from the bubble: on a phone a
// long message keeps its width and line breaks while the spinner comes and goes (#152).

const longText = '这是一条在手机上会换好几行的长消息，用来确认转圈出现时不会挤压气泡。'.repeat(4)
// The sent bubble, not the draft hint's dots below it, which wear a user bubble's surface.
const bubble = (p: Page) => p.locator('[data-message-surface="user"]').last()
// Layout size, not the bounding box: the entrance animation scales the bubble.
const size = (p: Page) =>
  bubble(p).evaluate((el: HTMLElement) => ({ width: el.offsetWidth, height: el.offsetHeight }))

test('the sending spinner leaves a long user bubble untouched on mobile', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 800 })
  const api = await installAgentApi(page)
  await page.goto('/chat/c/tree-a')
  await expect(page.getByTestId('responder')).toBeVisible()
  api.runGate = gate()
  await page.getByRole('textbox', { name: '消息', exact: true }).fill(longText)
  await page.getByRole('button', { name: '发送消息', exact: true }).click()

  const spinner = page.getByRole('status', { name: '送达中' })
  await expect(spinner).toBeVisible()
  const sending = await size(page)
  expect(sending.height).toBeGreaterThan(60) // really wraps
  // Once the entrance settles: fully on screen, left of the bubble, clear of it.
  await bubble(page).evaluate((el) =>
    Promise.all(
      el
        .closest('.message-surface-group')!
        .getAnimations({ subtree: true })
        .filter((a) => a.effect?.getTiming().iterations !== Infinity)
        .map((a) => a.finished)
    )
  )
  const spin = (await spinner.boundingBox())!
  const box = (await bubble(page).boundingBox())!
  expect(spin.x).toBeGreaterThanOrEqual(0)
  expect(spin.x + spin.width).toBeLessThanOrEqual(box.x)

  api.runGate.release()
  await expect(spinner).toBeHidden()
  expect(await size(page)).toEqual(sending)
})
