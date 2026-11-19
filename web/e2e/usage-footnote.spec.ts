import { expect, test } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'

const usage = {
  prompt_tokens: 40_000,
  completion_tokens: 2_000,
  prompt_token_details: { cached_tokens: 30_000 },
}
const history = [
  { id: 1, role: 'user', content: 'Question', created_at: '2026-10-13T00:00:00Z' },
  {
    id: 2,
    parent_id: 1,
    role: 'assistant',
    content: 'Answer',
    model: 'model-a',
    mode: 'agent',
    response_meta: { usage },
    created_at: '2026-10-13T00:00:01Z',
  },
]

test('the usage line sits beside the timer and leaves with it for the map', async ({ page }) => {
  await installAgentApi(page)
  await page.route('**/api/v1/sessions/tree-a', (route) =>
    route.request().method() === 'GET'
      ? route.fulfill({ json: { messages: history } })
      : route.fallback()
  )
  await page.route('**/api/v1/sessions/tree-a/tree', (route) =>
    route.fulfill({ json: { messages: history.map((m) => ({ ...m, session_id: 'tree-a' })) } })
  )
  await page.goto('/chat/c/tree-a')

  const line = page.getByTestId('context-footnote')
  await expect(line).toBeVisible()
  await expect(line).toHaveAttribute('title', '上下文已用 42k，缓存命中 75%')
  // It fades through its glass (the words and the blur under them), not its own opacity.
  const item = line.locator('.footnote-item').first()
  const opacity = () => item.evaluate((el) => Number(getComputedStyle(el).opacity))

  await page.locator('[data-map-toggle]').click()
  await expect(page.locator('.conversation-map-host.composer-hidden')).toHaveCount(1)
  await expect.poll(opacity).toBe(0)
  await expect(line).toHaveCSS('pointer-events', 'none')

  await page.locator('[data-map-toggle]').click()
  await expect(page.locator('.conversation-map-host.composer-hidden')).toHaveCount(0)
  await expect.poll(opacity).toBe(1)
})
